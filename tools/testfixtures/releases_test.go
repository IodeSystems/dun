package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/internal/update/updatetest"
)

// fakeRelease publishes a signed release of "dun" (bin) on a server of its
// own and answers its pins, as releases.json would say them.
func fakeRelease(t *testing.T, bin []byte) (*updatetest.Server, updatetest.Key, pinnedRelease) {
	t.Helper()
	srv, key := updatetest.NewServer(), updatetest.NewKey()
	t.Cleanup(srv.Close)
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	body := updatetest.Release{Version: "v0.9.0", Platform: plat, Binaries: map[string][]byte{"dun": bin}}.Publish(srv, key)
	var m update.Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	f := m.Artifacts["dun"].Files[plat]
	pin := func(path string) pinnedFile {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		sum := sha256.Sum256(b)
		return pinnedFile{URL: srv.URL + path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(b))}
	}
	r := pinnedRelease{Version: "v0.9.0", Manifest: pin("/latest/dun-manifest.json"), Signature: pin("/latest/dun-manifest.json.minisig"),
		Files: map[string]pinnedFile{plat: {URL: f.URL, SHA256: f.SHA256, Size: f.Size}}}
	return srv, key, r
}

func hits(srv *updatetest.Server, r pinnedRelease) int {
	n := 0
	for _, f := range []pinnedFile{r.Manifest, r.Signature, r.Files[update.Platform(runtime.GOOS, runtime.GOARCH)]} {
		n += srv.Hits(strings.TrimPrefix(f.URL, srv.URL))
	}
	return n
}

// A pinned release is fetched, verified and extracted once; after that it
// is the cache's, offline too, with no request made.
func TestFetchRelease(t *testing.T) {
	srv, key, r := fakeRelease(t, []byte("the old dun"))
	dir := t.TempDir()
	before := hits(srv, r)
	bin, tgz, err := fetchRelease(r, []update.PublicKey{key.Pub}, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bin); string(b) != "the old dun" {
		t.Fatalf("extracted %q", b)
	}
	if fi, _ := os.Stat(bin); fi.Mode().Perm()&0o222 != 0 {
		t.Fatalf("the cached binary is writable: %v", fi.Mode())
	}
	if b, _ := os.ReadFile(tgz); !matches(b, r.Files[update.Platform(runtime.GOOS, runtime.GOARCH)]) {
		t.Fatal("the archive is not the pinned one")
	}
	fetched := hits(srv, r) - before
	if fetched != 3 {
		t.Fatalf("%d requests, want 3 (manifest, signature, archive)", fetched)
	}
	for _, offline := range []bool{false, true} {
		if bin2, _, err := fetchRelease(r, []update.PublicKey{key.Pub}, dir, offline); err != nil || bin2 != bin {
			t.Fatalf("cached (offline %v): %q %v", offline, bin2, err)
		}
	}
	if n := hits(srv, r) - before; n != fetched {
		t.Fatalf("the cached release made %d more requests", n-fetched)
	}
}

// What is refused: a manifest the release key did not sign, a pin the
// signed manifest does not name, bytes that are not the pin's; and
// offline, what is not cached is not fetched.
func TestFetchReleaseRefuses(t *testing.T) {
	_, key, r := fakeRelease(t, []byte("dun"))
	other := updatetest.NewKey()
	if _, _, err := fetchRelease(r, []update.PublicKey{other.Pub}, t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Errorf("another key: %v", err)
	}

	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	moved := r
	moved.Files = map[string]pinnedFile{plat: {URL: r.Files[plat].URL, SHA256: strings.Repeat("0", 64), Size: r.Files[plat].Size}}
	if _, _, err := fetchRelease(moved, []update.PublicKey{key.Pub}, t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "does not name the pinned") {
		t.Errorf("a pin the manifest does not name: %v", err)
	}

	bad := r
	bad.Manifest.SHA256 = strings.Repeat("1", 64)
	if _, _, err := fetchRelease(bad, []update.PublicKey{key.Pub}, t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("bytes that are not the pin's: %v", err)
	}

	var off *offlineError
	if _, _, err := fetchRelease(r, []update.PublicKey{key.Pub}, t.TempDir(), true); !errors.As(err, &off) {
		t.Errorf("offline, not cached: %v", err)
	}

	none := r
	none.Files = nil
	if _, _, err := fetchRelease(none, []update.PublicKey{key.Pub}, t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "pins no") {
		t.Errorf("no archive for this platform: %v", err)
	}
}

// releases.json: every pinned release has its manifest, its signature
// and an archive for each platform a release ships, each an https URL
// of the release with a sha256 and a size.
func TestPins(t *testing.T) {
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, pinsFile))
	if err != nil {
		t.Fatal(err)
	}
	var ps pins
	if err := json.Unmarshal(b, &ps); err != nil {
		t.Fatal(err)
	}
	if len(ps.Releases) == 0 {
		t.Fatal("no releases")
	}
	for _, r := range ps.Releases {
		base := "https://github.com/IodeSystems/dun/releases/download/" + r.Version + "/"
		check := func(what string, f pinnedFile, name string) {
			if f.URL != base+name || len(f.SHA256) != 64 || f.Size <= 0 {
				t.Errorf("%s %s: %+v", r.Version, what, f)
			}
		}
		check("manifest", r.Manifest, "dun-manifest.json")
		check("signature", r.Signature, "dun-manifest.json.minisig")
		for _, p := range []string{"linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"} {
			check(p, r.Files[p], "dun_"+p+".tar.gz")
		}
	}
}
