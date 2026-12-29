package relay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

// site/install.sh (dun.iodesystems.com/install.sh, which installs dun)
// checks the release manifest's signature the way this package's
// install.sh (dun-acp's) does: the same shell functions, and the key
// release/minisign.pub holds, pinned in the script. Salvaged from
// aw4-clone-unlanded f11d6df4, which had it check only with the minisign
// CLI; this one takes openssl as well, as the relay's script does.

func siteScript(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "site", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var siteKeysLine = regexp.MustCompile(`(?m)^keys='([^']*)'$`)

// withKeys is the site script with its pinned keys replaced.
func withKeys(t *testing.T, script []byte, keys ...string) []byte {
	t.Helper()
	if !siteKeysLine.Match(script) {
		t.Fatal("site/install.sh has no keys='…' line")
	}
	return siteKeysLine.ReplaceAll(script, []byte("keys='"+strings.Join(keys, " ")+"'"))
}

func TestSiteInstallScriptPinsTheReleaseKey(t *testing.T) {
	pub, err := os.ReadFile(filepath.Join("..", "..", "release", "minisign.pub"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := update.ParseKeys(string(pub))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, k := range keys {
		want = append(want, k.Line())
	}
	m := siteKeysLine.FindSubmatch(siteScript(t))
	if m == nil || string(m[1]) != strings.Join(want, " ") {
		t.Fatalf("site/install.sh pins keys %q; release/minisign.pub holds %q", m, want)
	}
}

// The two scripts' signature checks are one check: a fix to one is a fix
// to both.
func TestSiteInstallScriptVerifiesAsTheRelayScriptDoes(t *testing.T) {
	part := func(s []byte) string {
		i := bytes.Index(s, []byte("# verify_minisign KEY FILE SIG"))
		j := bytes.Index(s, []byte("\nopenssl_ok() {"))
		if i < 0 || j < i {
			t.Fatal("no verify_minisign … openssl_ok in a script")
		}
		k := bytes.Index(s[j+1:], []byte("\n}\n"))
		return string(s[i : j+1+k+3])
	}
	if a, b := part(installScript), part(siteScript(t)); a != b {
		t.Fatalf("site/install.sh's signature check differs from internal/relay/install.sh's:\n--- relay\n%s\n--- site\n%s", a, b)
	}
}

func TestSiteInstallScript(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the install script end to end (about 3 s): not in -short")
	}
	for _, tool := range []string{"sh", "openssl", "tar", "awk", "od", "dd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	pub, priv := newKeyPair(t)
	plat := runtime.GOOS + "_" + runtime.GOARCH
	files := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	dun := targz(t, "dun", "#!/bin/sh\necho dun v0.20.0\n")
	acp := targz(t, "dun-acp", "#!/bin/sh\necho not this one\n")
	files["dun_"+plat+".tar.gz"] = dun
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	// A promoted final: the release v0.20.0 ships the bytes built as
	// v0.20.0-rc.2. dun-acp's entry has the same platform, a commit and a
	// version of its own after dun's: the script must take dun's.
	const build, commit = "v0.20.0-rc.2", "1a2b3c4d5e6f"
	manifest := func(commit string) []byte {
		m := update.Manifest{Schema: update.Schema, Version: "v0.20.0", Published: time.Now().UTC().Format(time.RFC3339),
			Artifacts: map[string]update.Artifact{
				"dun":     {Version: build, Commit: commit, Files: map[string]update.File{plat: {URL: srv.URL + "/dun_" + plat + ".tar.gz", SHA256: sum(dun), Size: int64(len(dun))}}},
				"dun-acp": {Version: "v0.20.0-rc.1", Commit: "ffffffffffff", Files: map[string]update.File{plat: {URL: srv.URL + "/dun-acp_" + plat + ".tar.gz", SHA256: sum(acp), Size: int64(len(acp))}}},
			}}
		body, _ := json.MarshalIndent(m, "", "  ") // as tools/mkmanifest writes it
		return append(body, '\n')
	}
	good := manifest(commit)
	files["dun-manifest.json"] = good
	sign := func(trusted string) {
		files["dun-manifest.json.minisig"] = []byte(update.Sign(priv, pub.ID, files["dun-manifest.json"], trusted))
	}
	sign("dun v0.20.0 manifest")
	goodSig := files["dun-manifest.json.minisig"]
	restore := func() {
		files["dun-manifest.json"], files["dun-manifest.json.minisig"], files["dun_"+plat+".tar.gz"] = good, goodSig, dun
	}

	var runIn func(t *testing.T, home string, script []byte, path string) (string, bool, string, error)
	run := func(t *testing.T, script []byte, path string) (string, bool, error) {
		t.Helper()
		out, installed, _, err := runIn(t, t.TempDir(), script, path)
		return out, installed, err
	}
	runIn = func(t *testing.T, home string, script []byte, path string) (string, bool, string, error) {
		t.Helper()
		sh := filepath.Join(t.TempDir(), "install.sh")
		if err := os.WriteFile(sh, script, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", sh)
		cmd.Env = []string{"HOME=" + home, "PATH=" + path, "DUN_INSTALL_DIR=" + filepath.Join(home, "bin"), "DUN_RELEASE_URL=" + srv.URL}
		out, err := cmd.CombinedOutput()
		bin := filepath.Join(home, "bin", "dun")
		_, statErr := os.Stat(bin)
		if err != nil {
			if _, ok := update.ReadInstalled(bin); ok {
				t.Errorf("a refused install wrote %s", update.InstalledFile(bin))
			}
		}
		return string(out), statErr == nil, bin, err
	}

	verifiers := map[string]string{"openssl": pathWithout(t, "minisign")}
	if _, err := exec.LookPath("minisign"); err == nil {
		verifiers["minisign"] = os.Getenv("PATH")
	} else {
		t.Log("no minisign on PATH: only the openssl path is tested")
	}
	script := withKeys(t, siteScript(t), pub.Line())
	for name, path := range verifiers {
		t.Run(name, func(t *testing.T) {
			out, installed, err := run(t, script, path)
			if err != nil || !installed || !strings.Contains(out, "signature verified ("+name+")") || !strings.Contains(out, "matches the signed manifest") {
				t.Fatalf("install: %v, installed %v\n%s", err, installed, out)
			}
			t.Run("install record", func(t *testing.T) {
				// The record is update.WriteInstalled's, byte for byte, and
				// names the release while dun is the rc's build. An install
				// before it (an older install.sh: a binary, no record) and an
				// older manifest (no commit) both work.
				defer restore()
				for _, c := range []string{commit, ""} {
					files["dun-manifest.json"] = manifest(c)
					sign("dun v0.20.0 manifest")
					home := t.TempDir()
					if err := os.MkdirAll(filepath.Join(home, "bin"), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(home, "bin", "dun"), []byte("#!/bin/sh\necho dun v0.19.0\n"), 0o755); err != nil {
						t.Fatal(err)
					}
					out, installed, bin, err := runIn(t, home, script, path)
					if err != nil || !installed {
						t.Fatalf("install: %v, installed %v\n%s", err, installed, out)
					}
					r, ok := update.ReadInstalled(bin)
					want := update.Installed{Release: "v0.20.0", Build: build, Commit: c, SHA256: sum(dun), At: r.At}
					if !ok || r != want || r.At.IsZero() || time.Since(r.At) > time.Hour || r.At.Location() != time.UTC {
						t.Fatalf("record %+v (ok %v), want %+v\n%s", r, ok, want, out)
					}
					if got := update.ReleaseOf(bin, build, c); got != "v0.20.0" {
						t.Fatalf("ReleaseOf = %q, want v0.20.0", got)
					}
					got, err := os.ReadFile(update.InstalledFile(bin))
					if err != nil {
						t.Fatal(err)
					}
					ref := filepath.Join(t.TempDir(), "dun")
					if err := update.WriteInstalled(ref, want); err != nil {
						t.Fatal(err)
					}
					wantB, _ := os.ReadFile(update.InstalledFile(ref))
					if !bytes.Equal(got, wantB) {
						t.Fatalf("install.sh's record differs from update.WriteInstalled's:\n--- install.sh\n%s--- Go\n%s", got, wantB)
					}
					if fi, err := os.Stat(update.InstalledFile(bin)); err != nil || fi.Mode().Perm() != 0o644 {
						t.Fatalf("record mode: %v %v", fi, err)
					}
					if left, _ := filepath.Glob(filepath.Join(home, "bin", "*.tmp")); len(left) > 0 {
						t.Fatalf("temp files left: %v", left)
					}
				}
			})
			refuse := func(t *testing.T, script []byte, want string) {
				t.Helper()
				defer restore()
				out, installed, err := run(t, script, path)
				if err == nil || installed || !strings.Contains(out, want) {
					t.Fatalf("want a refusal %q; err %v, installed %v:\n%s", want, err, installed, out)
				}
			}
			t.Run("the real key", func(t *testing.T) {
				// The script as shipped refuses a release the throwaway key signed.
				refuse(t, siteScript(t), "does not verify")
			})
			t.Run("no key", func(t *testing.T) {
				refuse(t, withKeys(t, siteScript(t)), "carries no release key")
			})
			t.Run("tampered manifest", func(t *testing.T) {
				files["dun-manifest.json"] = bytes.Replace(good, []byte(`"v0.20.0"`), []byte(`"v0.20.1"`), 1)
				refuse(t, script, "does not verify")
			})
			t.Run("unsigned", func(t *testing.T) {
				delete(files, "dun-manifest.json.minisig")
				refuse(t, script, "an unsigned release is not installed")
			})
			t.Run("another product's signature", func(t *testing.T) {
				sign("para v0.20.0 manifest")
				refuse(t, script, `not "dun v0.20.0 manifest"`)
			})
			t.Run("swapped archive", func(t *testing.T) {
				evil := targz(t, "dun", "#!/bin/sh\necho dun v6.6.6\n")
				files["dun_"+plat+".tar.gz"] = evil
				if len(evil) == len(dun) {
					refuse(t, script, "sha256 mismatch")
				} else {
					refuse(t, script, "bytes, the signed manifest says")
				}
			})
		})
	}
}
