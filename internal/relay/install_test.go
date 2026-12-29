package relay

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

// install.sh against a fake release signed with a throwaway key: it checks
// the manifest's signature (with minisign, and with openssl alone) before
// it installs anything, then the archive's sha256 and size against it.
// The fake dun-acp is a shell script that logs how it was run.

type fakeRelease struct {
	srv   *httptest.Server
	files map[string][]byte
	sha   string // the dun-acp archive's sha256
	pub   update.PublicKey
	priv  ed25519.PrivateKey
}

func newKeyPair(t *testing.T) (update.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var k update.PublicKey
	_, _ = rand.Read(k.ID[:])
	k.Key = pub
	return k, priv
}

// targz is an archive of name, body pairs.
func targz(t *testing.T, nameBody ...string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := 0; i+1 < len(nameBody); i += 2 {
		name, body := nameBody[i], nameBody[i+1]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func sum256(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// The build and commit the fake release names for dun-acp.
const fakeBuild, fakeCommit = "v0.20.0-rc.2", "1a2b3c4d5e6f"

// checkRecord: path is the install record update.WriteInstalled writes for
// want (its time aside, which must be recent and UTC), byte for byte, and
// mode 0644: the scripts' JSON and Go's are one format.
func checkRecord(t *testing.T, path string, want update.Installed) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no install record: %v", err)
	}
	var r update.Installed
	if err := json.Unmarshal(got, &r); err != nil || r.At.IsZero() || time.Since(r.At) > time.Hour || r.At.Location() != time.UTC {
		t.Fatalf("record %q: %v", got, err)
	}
	want.At = r.At
	ref := filepath.Join(t.TempDir(), "bin")
	if err := update.WriteInstalled(ref, want); err != nil {
		t.Fatal(err)
	}
	wantB, _ := os.ReadFile(update.InstalledFile(ref))
	if !bytes.Equal(got, wantB) {
		t.Fatalf("the script's record differs from update.WriteInstalled's:\n--- script\n%s--- Go\n%s", got, wantB)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("record mode: %v %v", fi, err)
	}
	if left, _ := filepath.Glob(path + ".tmp"); len(left) > 0 {
		t.Fatalf("temp file left: %v", left)
	}
}

const fakeACP = `#!/bin/sh
echo "$@" >> "$FAKE_ACP_LOG"
if [ "$1" = version ]; then echo "dun-acp v0.20.0"; fi
`

func newFakeRelease(t *testing.T, mut func(m *update.Manifest)) *fakeRelease {
	t.Helper()
	fr := &fakeRelease{files: map[string][]byte{}}
	fr.pub, fr.priv = newKeyPair(t)
	fr.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := fr.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(fr.srv.Close)
	plat := runtime.GOOS + "_" + runtime.GOARCH
	tb := targz(t, "dun-acp", fakeACP, "trust", "#!/bin/sh\n")
	other := targz(t, "dun", "not this one")
	fr.files["dun-acp_"+plat+".tar.gz"] = tb
	fr.sha = sum256(tb)
	sum := sum256
	// A promoted final: v0.20.0 ships dun-acp built as v0.20.0-rc.2.
	m := update.Manifest{Schema: update.Schema, Version: "v0.20.0", Published: time.Now().UTC().Format(time.RFC3339),
		Artifacts: map[string]update.Artifact{
			// dun's entry sorts first and has the same platform, its own
			// version and commit: the script must take dun-acp's.
			"dun":     {Version: "v0.20.0", Commit: "ffffffffffff", Files: map[string]update.File{plat: {URL: fr.srv.URL + "/dun_" + plat + ".tar.gz", SHA256: sum(other), Size: int64(len(other))}}},
			"dun-acp": {Version: fakeBuild, Commit: fakeCommit, Files: map[string]update.File{plat: {URL: fr.srv.URL + "/dun-acp_" + plat + ".tar.gz", SHA256: sum(tb), Size: int64(len(tb))}}},
			"raglit":  {Version: "v1.0.0", Files: map[string]update.File{plat: {URL: fr.srv.URL + "/raglit.tar.gz", SHA256: sum(other), Size: int64(len(other))}}},
		}}
	if mut != nil {
		mut(&m)
	}
	body, _ := json.MarshalIndent(m, "", "  ") // as tools/mkmanifest writes it
	fr.files["dun-manifest.json"] = append(body, '\n')
	fr.sign("dun v0.20.0 manifest")
	return fr
}

func (fr *fakeRelease) sign(trusted string) {
	fr.files["dun-manifest.json.minisig"] = []byte(update.Sign(fr.priv, fr.pub.ID, fr.files["dun-manifest.json"], trusted))
}

// pathWithout is a PATH holding every command of the system's but the ones
// named (as symlinks), to take a verifier away.
func pathWithout(t *testing.T, drop ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			n := e.Name()
			skip := false
			for _, x := range drop {
				skip = skip || n == x
			}
			if skip {
				continue
			}
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				continue // the first on PATH wins
			}
			_ = os.Symlink(filepath.Join(d, n), filepath.Join(dir, n))
		}
	}
	return dir
}

type runResult struct {
	out    string
	err    error
	bin    string
	log    string
	exists bool
}

func runInstall(t *testing.T, script []byte, path string, args ...string) runResult {
	t.Helper()
	home := t.TempDir()
	sh := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(sh, script, 0o755); err != nil {
		t.Fatal(err)
	}
	logf := filepath.Join(home, "acp.log")
	cmd := exec.Command("sh", append([]string{sh, "--pair", "7-guitar-orbit-velvet", "--relay", "http://127.0.0.1:1", "--no-service"}, args...)...)
	cmd.Env = []string{"HOME=" + home, "PATH=" + path, "DUN_INSTALL_DIR=" + filepath.Join(home, "bin"), "FAKE_ACP_LOG=" + logf}
	out, err := cmd.CombinedOutput()
	r := runResult{out: string(out), err: err, bin: filepath.Join(home, "bin", "dun-acp")}
	if b, err := os.ReadFile(logf); err == nil {
		r.log = string(b)
	}
	_, statErr := os.Stat(r.bin)
	r.exists = statErr == nil
	return r
}

func TestInstallScript(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the install script end to end (about 3 s): not in -short")
	}
	for _, tool := range []string{"sh", "openssl", "tar", "awk", "od", "dd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	verifiers := map[string]string{"openssl": pathWithout(t, "minisign")}
	if _, err := exec.LookPath("minisign"); err == nil {
		verifiers["minisign"] = os.Getenv("PATH")
	} else {
		t.Log("no minisign on PATH: only the openssl path is tested")
	}
	for name, path := range verifiers {
		t.Run(name, func(t *testing.T) {
			fr := newFakeRelease(t, nil)
			script := InstallScript([]string{"not a key line!", fr.pub.Line()})
			r := runInstall(t, script, path, "--release-url", fr.srv.URL)
			if r.err != nil || !r.exists {
				t.Fatalf("install: %v\n%s", r.err, r.out)
			}
			if !strings.Contains(r.out, "signature verified ("+name+")") || !strings.Contains(r.out, "matches the signed manifest") {
				t.Fatalf("output:\n%s", r.out)
			}
			if !strings.Contains(r.log, "pair 7-guitar-orbit-velvet --relay http://127.0.0.1:1") {
				t.Fatalf("not paired: %q\n%s", r.log, r.out)
			}
			checkRecord(t, update.InstalledFile(r.bin), update.Installed{Release: "v0.20.0", Build: fakeBuild, Commit: fakeCommit, SHA256: fr.sha})
			if got := update.ReleaseOf(r.bin, fakeBuild, fakeCommit); got != "v0.20.0" {
				t.Fatalf("ReleaseOf = %q, want v0.20.0", got)
			}

			refuse := func(t *testing.T, script []byte, want string) {
				t.Helper()
				r := runInstall(t, script, path, "--release-url", fr.srv.URL)
				if _, err := os.Lstat(update.InstalledFile(r.bin)); err == nil {
					t.Errorf("a refused install wrote a record")
				}
				if r.err == nil || r.exists || r.log != "" || !strings.Contains(r.out, want) {
					t.Fatalf("want a refusal %q; err %v, installed %v, ran %q:\n%s", want, r.err, r.exists, r.log, r.out)
				}
			}
			good := fr.files["dun-manifest.json"]
			t.Run("another key", func(t *testing.T) {
				other, _ := newKeyPair(t)
				refuse(t, InstallScript([]string{other.Line()}), "does not verify")
			})
			t.Run("no key", func(t *testing.T) {
				refuse(t, InstallScript(nil), "carries no release key")
			})
			t.Run("tampered manifest", func(t *testing.T) {
				fr.files["dun-manifest.json"] = bytes.Replace(good, []byte(`"v1.0.0"`), []byte(`"v1.0.1"`), 1)
				defer func() { fr.files["dun-manifest.json"] = good }()
				refuse(t, script, "does not verify")
			})
			t.Run("unsigned", func(t *testing.T) {
				sig := fr.files["dun-manifest.json.minisig"]
				delete(fr.files, "dun-manifest.json.minisig")
				defer func() { fr.files["dun-manifest.json.minisig"] = sig }()
				refuse(t, script, "an unsigned release is not installed")
			})
			t.Run("another product's signature", func(t *testing.T) {
				sig := fr.files["dun-manifest.json.minisig"]
				fr.sign("para v0.20.0 manifest")
				defer func() { fr.files["dun-manifest.json.minisig"] = sig }()
				refuse(t, script, `not "dun v0.20.0 manifest"`)
			})
			t.Run("swapped archive", func(t *testing.T) {
				plat := runtime.GOOS + "_" + runtime.GOARCH
				a := fr.files["dun-acp_"+plat+".tar.gz"]
				evil := targz(t, "dun-acp", strings.Replace(fakeACP, "v0.20.0", "v6.6.6", 1))
				fr.files["dun-acp_"+plat+".tar.gz"] = evil
				defer func() { fr.files["dun-acp_"+plat+".tar.gz"] = a }()
				if len(evil) == len(a) {
					refuse(t, script, "sha256 mismatch")
				} else {
					refuse(t, script, "bytes, the signed manifest says")
				}
			})
		})
	}
	t.Run("no platform", func(t *testing.T) {
		fr := newFakeRelease(t, func(m *update.Manifest) { delete(m.Artifacts, "dun-acp") })
		r := runInstall(t, InstallScript([]string{fr.pub.Line()}), os.Getenv("PATH"), "--release-url", fr.srv.URL)
		if r.err == nil || r.exists || !strings.Contains(r.out, "lists no dun-acp for") {
			t.Fatalf("a release with no dun-acp: %v\n%s", r.err, r.out)
		}
		// dun-acp for other platforms only: raglit's entry for this one,
		// after it, is not taken.
		fr = newFakeRelease(t, func(m *update.Manifest) {
			a := m.Artifacts["dun-acp"]
			a.Files = map[string]update.File{"plan9_mips": a.Files[runtime.GOOS+"_"+runtime.GOARCH]}
			m.Artifacts["dun-acp"] = a
		})
		r = runInstall(t, InstallScript([]string{fr.pub.Line()}), os.Getenv("PATH"), "--release-url", fr.srv.URL)
		if r.err == nil || r.exists || !strings.Contains(r.out, "lists no dun-acp for") {
			t.Fatalf("a release with no dun-acp for this platform: %v\n%s", r.err, r.out)
		}
	})
	t.Run("--binary", func(t *testing.T) {
		bin := filepath.Join(t.TempDir(), "dun-acp")
		if err := os.WriteFile(bin, []byte(fakeACP), 0o755); err != nil {
			t.Fatal(err)
		}
		r := runInstall(t, InstallScript(nil), os.Getenv("PATH"), "--binary", bin)
		if r.err != nil || !r.exists || !strings.Contains(r.log, "pair 7-guitar-orbit-velvet") {
			t.Fatalf("--binary: %v\n%s", r.err, r.out)
		}
		// A local build has no record (nothing names its release).
		if _, err := os.Lstat(update.InstalledFile(r.bin)); err == nil {
			t.Fatal("--binary wrote a record")
		}
	})
}

func TestInstallScriptKeys(t *testing.T) {
	k, _ := newKeyPair(t)
	s := string(InstallScript([]string{k.Line(), "x'; rm -rf ~; '", ""}))
	if !strings.Contains(s, "keys='"+k.Line()+"'\n") {
		t.Fatalf("the key is not in the script")
	}
	if strings.Contains(s, "rm -rf ~") {
		t.Fatal("a line that is not a key got into the script")
	}
	if strings.Contains(string(InstallScript(nil)), "keys='__") {
		t.Fatal("the placeholder is left with no keys")
	}
}

func TestInfoReportsVersion(t *testing.T) {
	s := New(nil)
	s.Version, s.Release = "v0.20.0", true
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/relay/info", nil))
	var info struct {
		Version string `json:"version"`
		Release bool   `json:"release"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || info.Version != "v0.20.0" || !info.Release {
		t.Fatalf("%s %v", rec.Body, err)
	}
	// The newest release, from the app's check: the System dialog's "update available".
	if strings.Contains(rec.Body.String(), "latest") {
		t.Fatalf("latest with no check: %s", rec.Body)
	}
	s.Latest = func() string { return "v0.21.0" }
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/relay/info", nil))
	if !strings.Contains(rec.Body.String(), `"latest":"v0.21.0"`) {
		t.Fatalf("latest: %s", rec.Body)
	}
	s.ReleaseKeys = []string{"RWQabc"}
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/install.sh", nil))
	if !strings.Contains(rec.Body.String(), "keys='RWQabc'") {
		t.Fatal("/install.sh does not carry the relay's keys")
	}
}

// --move-home: the in-place move — the host keeps its pairing, so no code
// is given, and the elevation takes the folder to move to the user.
func TestInstallScriptMoveHome(t *testing.T) {
	bin := t.TempDir()
	logf := filepath.Join(t.TempDir(), "sudo.log")
	write := func(name, body string) string {
		p := filepath.Join(bin, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("sudo", `printf '%s\n' "$*" >> "`+logf+`"`)
	acp := write("dun-acp", `case "$1 $2" in "trust scripts") mkdir -p "$3" && : > "$3/trust-setup.sh" ;; "version "*) echo test ;; esac`)
	tr := write("trust", "")
	home := t.TempDir()
	sh := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(sh, InstallScript(nil), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{sh, "--relay", "http://127.0.0.1:1", "--no-service"}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH"), "DUN_INSTALL_DIR=" + filepath.Join(home, "bin")}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run("--binary", acp, "--trust", tr, "--user", "dun", "--move-home", "/home/carl/.config/dun-acp")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(logf)
	got := strings.TrimSpace(string(b))
	if strings.Count(got, "\n") != 0 {
		t.Fatalf("root asked more than once:\n%s", got)
	}
	if !strings.Contains(got, " --move-home /home/carl/.config/dun-acp -- serve --relay http://127.0.0.1:1") {
		t.Fatalf("sudo %q has no move", got)
	}
	if strings.Contains(got, "--pair") {
		t.Fatalf("the move pairs again: %s", got)
	}
	// A move beside a code is refused: the host keeps its pairing.
	if out, err := run("--binary", acp, "--trust", tr, "--user", "dun", "--pair", "7-x-y", "--move-home", "/home/carl/.config/dun-acp"); err == nil || !strings.Contains(out, "pairs nothing") {
		t.Fatalf("a move beside --pair: %v\n%s", err, out)
	}
	// A move without --user is refused: it moves to the separate user.
	if out, err := run("--binary", acp, "--move-home", "/home/carl/.config/dun-acp"); err == nil || !strings.Contains(out, "--user") {
		t.Fatalf("a move without --user: %v\n%s", err, out)
	}
}

// --user: the one elevation, asked once, with everything the setup needs;
// the build and trust handed over from the verified download (here a
// --binary for testing). Nothing is run as root: sudo is a shim.
func TestInstallScriptAsASeparateUser(t *testing.T) {
	bin := t.TempDir()
	logf := filepath.Join(t.TempDir(), "sudo.log")
	write := func(name, body string) string {
		p := filepath.Join(bin, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("sudo", `printf '%s\n' "$*" >> "`+logf+`"`)
	acp := write("dun-acp", `case "$1 $2" in "trust scripts") mkdir -p "$3" && : > "$3/trust-setup.sh" ;; "version "*) echo test ;; esac`)
	tr := write("trust", "")
	path := bin + ":" + os.Getenv("PATH")
	if r := runInstall(t, InstallScript(nil), path, "--binary", acp, "--user", "dun"); r.err == nil {
		t.Fatalf("--user with --binary and no --trust: %s", r.out)
	}
	for _, bad := range []string{"Dun", "root;x"} {
		if r := runInstall(t, InstallScript(nil), path, "--binary", acp, "--trust", tr, "--user", bad); r.err == nil {
			t.Fatalf("--user %q: %s", bad, r.out)
		}
	}
	r := runInstall(t, InstallScript(nil), path, "--binary", acp, "--trust", tr, "--user", "dun", "--name", "box")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.out)
	}
	b, _ := os.ReadFile(logf)
	got := strings.TrimSpace(string(b))
	if strings.Count(got, "\n") != 0 {
		t.Fatalf("root asked more than once:\n%s", got)
	}
	for _, w := range []string{"trust-setup.sh --person ", " --user dun --trust ", " --pair 7-guitar-orbit-velvet --relay http://127.0.0.1:1 --name box -- serve --relay http://127.0.0.1:1 --name box"} {
		if !strings.Contains(got, w) {
			t.Fatalf("sudo %q has no %q", got, w)
		}
	}
	if r.exists {
		t.Fatal("dun-acp was installed as the person too")
	}
}

// --user from a verified release hands root no install record: root reads
// no file the person or the user can write (a check then a copy in shell
// is a race a symbolic or hard link wins). dun-acp's first update check,
// as the user, writes it (update's TestNames_SeparateUserFirstCheckRecords).
func TestInstallScriptAsASeparateUserHandsOverNoRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the install script end to end: not in -short")
	}
	for _, tool := range []string{"sh", "openssl", "tar", "awk", "od", "dd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	fr := newFakeRelease(t, nil)
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "seen")
	// sudo sh trust-setup.sh … --dun-acp BIN …: note what is beside BIN.
	shim := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = --dun-acp ] && ls -a \"$(dirname \"$2\")\" > \"" + seen + "\"; shift; done\n"
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	// The release's dun-acp writes trust's scripts as the fake one does.
	plat := runtime.GOOS + "_" + runtime.GOARCH
	a := targz(t, "dun-acp", `#!/bin/sh
case "$1 $2" in "trust scripts") mkdir -p "$3" && : > "$3/trust-setup.sh" ;; esac
`, "trust", "#!/bin/sh\n")
	fr.files["dun-acp_"+plat+".tar.gz"] = a
	var m update.Manifest
	if err := json.Unmarshal(fr.files["dun-manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	art := m.Artifacts["dun-acp"]
	art.Files[plat] = update.File{URL: art.Files[plat].URL, SHA256: sum256(a), Size: int64(len(a))}
	m.Artifacts["dun-acp"] = art
	body, _ := json.MarshalIndent(m, "", "  ")
	fr.files["dun-manifest.json"] = append(body, '\n')
	fr.sign("dun v0.20.0 manifest")

	r := runInstall(t, InstallScript([]string{fr.pub.Line()}), bin+":"+pathWithout(t, "minisign"), "--release-url", fr.srv.URL, "--user", "dun")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.out)
	}
	b, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("trust-setup.sh not run: %v\n%s", err, r.out)
	}
	if !strings.Contains(string(b), "dun-acp\n") || strings.Contains(string(b), "release.json") {
		t.Fatalf("beside the handed-over build:\n%s", b)
	}
	if r.exists {
		t.Fatal("dun-acp was installed as the person too")
	}
}
