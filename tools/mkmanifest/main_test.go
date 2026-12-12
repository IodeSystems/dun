package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/iodesystems/dun/internal/update"
)

// shimDir holds a built tools/testminisign binary, on PATH as `minisign` for
// every install.sh run: the sandbox has no minisign CLI, and the shim is the
// same verifier install-time code uses.
var shimDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "minisign-shim")
	if err != nil {
		fmt.Fprintln(os.Stderr, "shim dir:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "minisign")
	cmd := exec.Command("go", "build", "-o", bin, "./tools/testminisign")
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "build minisign shim: %v\n%s", err, out)
		os.Exit(1)
	}
	shimDir = dir
	os.Exit(m.Run())
}

// The release promise, end to end: mkmanifest puts dun-acp's archives in the
// manifest, the manifest is signed with minisign, and install.sh refuses to
// install unless that signature verifies — a valid signed manifest installs,
// a tampered or missing signature does not.
func TestDunAcpArchiveInManifestIsMinisignedAndInstallShVerifiesBeforeInstalling(t *testing.T) {
	plat := testPlat(t)
	repo := filepath.Join("..", "..")

	// A release's dist directory, as make dist leaves it: one dun archive and
	// one dun-acp archive for this platform.
	dist := t.TempDir()
	dunTB := tarGz(t, "dun", "#!/bin/sh\necho dun\n")
	acpTB := tarGz(t, "dun-acp", "#!/bin/sh\necho acp\n")
	writeFile(t, filepath.Join(dist, "dun_"+plat+".tar.gz"), dunTB)
	writeFile(t, filepath.Join(dist, "dun-acp_"+plat+".tar.gz"), acpTB)

	// mkmanifest over that dist.
	const version = "v0.1.0"
	base := "https://downloads.example/dun"
	out := filepath.Join(t.TempDir(), "dun-manifest.json")
	if err := run(version, dist, filepath.Join(repo, "release", "deps.json"), base,
		filepath.Join(t.TempDir(), "absent-key-next"), "test", out); err != nil {
		t.Fatalf("mkmanifest: %v", err)
	}

	// The manifest carries dun-acp's archive, hashed as the file on disk is.
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var m update.Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	acp, ok := m.Artifacts["dun-acp"]
	if !ok {
		t.Fatalf("the manifest has no dun-acp entry (artifacts: %v)", m.Artifacts)
	}
	f, ok := acp.Files[plat]
	if !ok {
		t.Fatalf("the dun-acp entry has no %s build", plat)
	}
	if want := hexSHA(acpTB); f.SHA256 != want || f.Size != int64(len(acpTB)) {
		t.Errorf("dun-acp %s: sha256 %s size %d, want %s %d", plat, f.SHA256, f.Size, want, len(acpTB))
	}
	if want := base + "/dun-acp_" + plat + ".tar.gz"; f.URL != want {
		t.Errorf("url %s, want %s", f.URL, want)
	}

	// Sign the manifest as tools/sign-release.sh does (the trusted comment
	// install.sh checks), and serve the release the way GitHub does.
	key := newTestKey(t)
	other := newTestKey(t) // a second release key: its signature must be refused
	good := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		files := map[string][]byte{
			"/dun-manifest.json":           body,
			"/dun-manifest.json.minisig":   []byte(update.Sign(key.priv, key.pub.ID, body, "dun "+version+" manifest")),
			"/dun_" + plat + ".tar.gz":     dunTB,
			"/dun-acp_" + plat + ".tar.gz": acpTB,
		}
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	})
	srvH := httptest.NewServer(good)
	t.Cleanup(srvH.Close)
	keyFile := filepath.Join(t.TempDir(), "minisign.pub")
	writeFile(t, keyFile, []byte("untrusted comment: test key\n"+key.pub.Line()+"\n"))

	// Positive: the signed manifest installs.
	dir := t.TempDir()
	if out, err := runInstall(t, srvH.URL, keyFile, dir); err != nil {
		t.Fatalf("install refused a valid signed release: %v\n%s", err, out)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "dun")); err != nil || !bytes.Contains(b, []byte("echo dun")) {
		t.Fatalf("installed dun: %q %v", b, err)
	}

	// Negative: each of these must refuse, and leave nothing installed.
	for _, c := range []struct {
		name string
		mut  func(http.ResponseWriter, *http.Request) bool // handled here; false = fall through to the good server
	}{
		{"wrong-key signature", func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/dun-manifest.json.minisig" {
				_, _ = w.Write([]byte(update.Sign(other.priv, other.pub.ID, body, "dun "+version+" manifest")))
				return true
			}
			return false
		}},
		{"missing signature", func(_ http.ResponseWriter, r *http.Request) bool {
			return r.URL.Path == "/dun-manifest.json.minisig"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.mut(w, r) {
					return
				}
				good.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			dir := t.TempDir()
			if out, err := runInstall(t, srv.URL, keyFile, dir); err == nil {
				t.Fatalf("installed despite a bad signature:\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "dun")); err == nil {
				t.Fatal("despite the refusal, a dun binary was installed")
			}
		})
	}

	// Negative: the manifest altered after signing must not install either —
	// the signature covers the exact bytes served.
	tampered := bytes.Replace(body, []byte(`"summary": "test"`), []byte(`"summary": "evil"`), 1)
	if bytes.Equal(tampered, body) {
		t.Fatal("the tamper did not apply")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dun-manifest.json" {
			_, _ = w.Write(tampered)
			return
		}
		good.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	dir = t.TempDir()
	if out, err := runInstall(t, srv.URL, keyFile, dir); err == nil {
		t.Fatalf("installed a tampered manifest:\n%s", out)
	}
}

func runInstall(t *testing.T, base, keyFile, dir string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join("..", "..", "site", "install.sh"))
	cmd.Env = append(os.Environ(),
		"PATH="+shimDir+":"+os.Getenv("PATH"),
		"DUN_BASE_URL="+base, "DUN_INSTALL_DIR="+dir, "DUN_MINISIGN_PUB="+keyFile)
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// testPlat is the platform name install.sh derives from uname, for the
// platform the tests run on; platforms dun does not release for skip.
func testPlat(t *testing.T) string {
	t.Helper()
	goos, goarch := runtime.GOOS, runtime.GOARCH
	if goos != "linux" && goos != "darwin" {
		t.Skipf("no release for %s", goos)
	}
	if goarch != "amd64" && goarch != "arm64" {
		t.Skipf("no release for %s", goarch)
	}
	return goos + "_" + goarch
}

func newTestKey(t *testing.T) testKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	if _, err := crand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	return testKey{update.PublicKey{ID: id, Key: pub}, priv}
}

type testKey struct {
	pub  update.PublicKey
	priv ed25519.PrivateKey
}

func tarGz(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func hexSHA(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
