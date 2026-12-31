package testfixture

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/release"
)

// The real dun releases the tests run as the old side of an upgrade
// (Carl, 2026-12-12: "old source just download an old release?" and "fake
// versions should again be the old versions"): releases.json pins each
// one's signed manifest and its archive for every platform (url, sha256,
// size, each computed from the downloaded file). For this platform, a
// release is fetched into the cache (cacheDir: the user's cache, as
// tools/pinned-tools.sh keeps the tools) and checked:
//
//   - the manifest and its .minisig are the pinned bytes, and the
//     signature verifies with release/minisign.pub (update.VerifyManifest:
//     "dun <version> manifest", the key a release build trusts);
//   - the manifest names the pinned archive for this platform (url,
//     sha256, size): the pin and the signed release agree;
//   - the archive is the pinned bytes; its dun is extracted beside it,
//     read-only (a test that writes beside it copies it).
//
// A release's gateway (ReleaseGateway) is its dun-acp archive as the
// verified manifest names it (url, sha256, size): the pinned, signed
// manifest pins it, so releases.json lists no dun-acp file.
//
// What is in the cache with the pinned sha256 is not downloaded again, so
// a cached release touches no network. DUN_TEST_OFFLINE=1 never touches it:
// a release not cached then skips the test that wanted it (Release).

// pinsFile names the pins in messages.
const pinsFile = "internal/testfixture/releases.json"

//go:embed releases.json
var pinsJSON []byte

type pins struct {
	Releases []pinnedRelease `json:"releases"`
}

type pinnedRelease struct {
	Version   string                `json:"version"`
	Manifest  pinnedFile            `json:"manifest"`
	Signature pinnedFile            `json:"signature"`
	Files     map[string]pinnedFile `json:"files"` // by platform (GOOS_GOARCH)
}

type pinnedFile struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// userCache is cacheDir as the process started: read at package init,
// before a TestMain points HOME (and so ~/.cache) at a temp dir, so every
// test package shares the user's one cache instead of downloading into
// its own.
var userCache, userCacheErr = cacheDir()

// cacheDir is where the releases are kept: $XDG_CACHE_HOME (else
// ~/.cache)/dun/releases, beside tools/pinned-tools.sh's dun/pinned.
func cacheDir() (string, error) {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "dun", "releases"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "dun", "releases"), nil
}

// loadPins is releases.json's releases and the keys a release build
// trusts (release/minisign.pub, release.RegistryKey).
func loadPins() ([]pinnedRelease, []update.PublicKey, error) {
	var ps pins
	if err := json.Unmarshal(pinsJSON, &ps); err != nil {
		return nil, nil, fmt.Errorf("%s: %v", pinsFile, err)
	}
	keys, err := update.ParseKeys(release.RegistryKey)
	if err != nil {
		return nil, nil, fmt.Errorf("release/minisign.pub: %v", err)
	}
	return ps.Releases, keys, nil
}

// OfflineEnv=1 says the environment has no network: nothing is
// downloaded, and a test whose release is not cached skips.
const OfflineEnv = "DUN_TEST_OFFLINE"

// fetchRelease makes r's dun for this platform ready in dir (see the top
// of this file) and returns the binary and its archive.
func fetchRelease(r pinnedRelease, keys []update.PublicKey, dir string, offline bool) (bin, tgz string, err error) {
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	f, ok := r.Files[plat]
	if !ok {
		return "", "", fmt.Errorf("%s pins no %s archive for %s", pinsFile, r.Version, plat)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	m, err := verifiedManifest(r, keys, dir, offline)
	if err != nil {
		return "", "", err
	}
	mf, ok := m.Artifacts["dun"].Files[plat]
	if m.Version != r.Version || !ok || mf.URL != f.URL || mf.SHA256 != f.SHA256 || mf.Size != f.Size {
		return "", "", fmt.Errorf("%s's signed manifest (version %s) does not name the pinned %s archive: it says %+v, the pin %+v",
			r.Version, m.Version, plat, mf, f)
	}
	tgz = filepath.Join(dir, "dun_"+plat+".tar.gz")
	if _, err := fetchPinned(f, tgz, offline); err != nil {
		return "", "", err
	}
	bin = filepath.Join(dir, plat, "dun")
	from := bin + ".from" // the sha256 of the archive bin came from
	if b, err := os.ReadFile(from); err == nil && string(b) == f.SHA256 {
		if fi, err := os.Stat(bin); err == nil && fi.Mode().IsRegular() {
			return bin, tgz, nil
		}
	}
	if err := extract(tgz, "dun", bin); err != nil {
		return "", "", fmt.Errorf("%s: %v", tgz, err)
	}
	return bin, tgz, os.WriteFile(from, []byte(f.SHA256), 0o644)
}

// verifiedManifest is r's manifest, the pinned bytes, its signature
// verified with keys.
func verifiedManifest(r pinnedRelease, keys []update.PublicKey, dir string, offline bool) (*update.Manifest, error) {
	man, err := fetchPinned(r.Manifest, filepath.Join(dir, "dun-manifest.json"), offline)
	if err != nil {
		return nil, err
	}
	sig, err := fetchPinned(r.Signature, filepath.Join(dir, "dun-manifest.json.minisig"), offline)
	if err != nil {
		return nil, err
	}
	m, _, err := update.VerifyManifest(man, string(sig), keys)
	if err != nil {
		return nil, fmt.Errorf("%s's manifest: %v", r.Version, err)
	}
	if m.Version != r.Version {
		return nil, fmt.Errorf("%s's signed manifest says version %s", r.Version, m.Version)
	}
	return m, nil
}

// fetchGateway makes r's dun-acp for this platform ready in dir: the
// archive the verified manifest names, and its dun-acp beside it.
func fetchGateway(r pinnedRelease, keys []update.PublicKey, dir string, offline bool) (string, error) {
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	m, err := verifiedManifest(r, keys, dir, offline)
	if err != nil {
		return "", err
	}
	mf, ok := m.Artifacts["dun-acp"].Files[plat]
	if !ok {
		return "", fmt.Errorf("%s's manifest names no dun-acp for %s", r.Version, plat)
	}
	f := pinnedFile{URL: mf.URL, SHA256: mf.SHA256, Size: mf.Size}
	tgz := filepath.Join(dir, "dun-acp_"+plat+".tar.gz")
	if _, err := fetchPinned(f, tgz, offline); err != nil {
		return "", err
	}
	bin := filepath.Join(dir, plat, "dun-acp")
	from := bin + ".from"
	if b, err := os.ReadFile(from); err == nil && string(b) == f.SHA256 {
		if fi, err := os.Stat(bin); err == nil && fi.Mode().IsRegular() {
			return bin, nil
		}
	}
	if err := extract(tgz, "dun-acp", bin); err != nil {
		return "", fmt.Errorf("%s: %v", tgz, err)
	}
	return bin, os.WriteFile(from, []byte(f.SHA256), 0o644)
}

// fetchPinned answers the file at path when it is p's bytes, else
// downloads p.URL there and checks it is (never when offline).
func fetchPinned(p pinnedFile, path string, offline bool) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && matches(b, p) {
		return b, nil
	}
	if offline {
		return nil, &offlineError{fmt.Sprintf("%s is not in the cache (%s) and %s=1: nothing is downloaded", p.URL, path, OfflineEnv)}
	}
	b, err := download(p.URL)
	if err != nil {
		return nil, err
	}
	if !matches(b, p) {
		sum := sha256.Sum256(b)
		return nil, fmt.Errorf("%s: sha256 %x, %d bytes; %s pins %s, %d bytes", p.URL, sum, len(b), pinsFile, p.SHA256, p.Size)
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return nil, err
	}
	return b, os.Rename(tmp, path)
}

// offlineError is a release not cached, offline.
type offlineError struct{ msg string }

func (e *offlineError) Error() string { return e.msg }

func matches(b []byte, p pinnedFile) bool {
	sum := sha256.Sum256(b)
	return int64(len(b)) == p.Size && hex.EncodeToString(sum[:]) == p.SHA256
}

func download(url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 256<<20))
}

// extract writes the archive's file name to bin, read-only, atomically.
func extract(tgz, name, bin string) error {
	f, err := os.Open(tgz)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("no " + name + " in the archive")
		}
		if err != nil {
			return err
		}
		if h.Name != name || h.Typeflag != tar.TypeReg {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			return err
		}
		tmp := bin + ".part"
		_ = os.Remove(tmp)
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		if err := os.Chmod(tmp, 0o555); err != nil {
			return err
		}
		return os.Rename(tmp, bin)
	}
}
