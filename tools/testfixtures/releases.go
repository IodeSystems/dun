package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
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

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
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
// What is in the cache with the pinned sha256 is not downloaded again, so
// a cached release touches no network. DUN_TEST_OFFLINE=1 never touches it:
// a release not cached is then a failed fixture, which a test skips
// (testfixture.Release).
//
// The fixture is DIR/dun-<version>, a symlink to the cached binary; its
// .ok says version= and tarball= (the archive, for a test that serves the
// release as published).

// pinsFile is the pins, relative to the module root.
const pinsFile = "tools/testfixtures/releases.json"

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

// releaseJobs is a job per pinned release.
func releaseJobs(root, cache string) ([]job, error) {
	b, err := os.ReadFile(filepath.Join(root, pinsFile))
	if err != nil {
		return nil, err
	}
	var ps pins
	if err := json.Unmarshal(b, &ps); err != nil {
		return nil, fmt.Errorf("%s: %v", pinsFile, err)
	}
	keyFile, err := os.ReadFile(filepath.Join(root, "release", "minisign.pub"))
	if err != nil {
		return nil, err
	}
	keys, err := update.ParseKeys(string(keyFile))
	if err != nil {
		return nil, fmt.Errorf("release/minisign.pub: %v", err)
	}
	offline := os.Getenv(testfixture.OfflineEnv) == "1"
	var js []job
	for _, r := range ps.Releases {
		js = append(js, job{names: []string{testfixture.ReleaseName(r.Version)}, do: func(b *builder, c *jobCtx) error {
			bin, tgz, err := fetchRelease(r, keys, filepath.Join(cache, r.Version), offline)
			if err != nil {
				return err
			}
			return c.doneLink(bin, "version="+r.Version, "tarball="+tgz)
		}})
	}
	return js, nil
}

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
	man, err := fetchPinned(r.Manifest, filepath.Join(dir, "dun-manifest.json"), offline)
	if err != nil {
		return "", "", err
	}
	sig, err := fetchPinned(r.Signature, filepath.Join(dir, "dun-manifest.json.minisig"), offline)
	if err != nil {
		return "", "", err
	}
	m, _, err := update.VerifyManifest(man, string(sig), keys)
	if err != nil {
		return "", "", fmt.Errorf("%s's manifest: %v", r.Version, err)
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
	if err := extractDun(tgz, bin); err != nil {
		return "", "", fmt.Errorf("%s: %v", tgz, err)
	}
	return bin, tgz, os.WriteFile(from, []byte(f.SHA256), 0o644)
}

// fetchPinned answers the file at path when it is p's bytes, else
// downloads p.URL there and checks it is (never when offline).
func fetchPinned(p pinnedFile, path string, offline bool) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && matches(b, p) {
		return b, nil
	}
	if offline {
		return nil, &offlineError{fmt.Sprintf("%s is not in the cache (%s) and %s=1: nothing is downloaded", p.URL, path, testfixture.OfflineEnv)}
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

// offlineError is a release not cached, offline: its fixture is not
// ready (the tests that need it skip), and the run does not fail for it.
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

// extractDun writes the archive's dun to bin, read-only, atomically.
func extractDun(tgz, bin string) error {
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
			return errors.New("no dun in the archive")
		}
		if err != nil {
			return err
		}
		if h.Name != "dun" || h.Typeflag != tar.TypeReg {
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

// doneLink puts the next fixture in place as a symlink to target, with
// facts, leaving a link to the same target with the same fresh .ok as it
// is (as done does a rebuild that came out the same).
func (c *jobCtx) doneLink(target string, facts ...string) error {
	name := c.j.names[c.next]
	dst := filepath.Join(c.b.dir, name)
	body := c.b.okBody(facts)
	_ = os.Remove(dst + ".err")
	if t, err := os.Readlink(dst); err == nil && t == target && c.b.freshOK(dst+".ok", body) {
		c.next++
		return nil
	}
	_ = os.Remove(dst + ".ok")
	tmp := dst + ".link"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	c.b.mark(name, ".ok", body)
	c.next++
	return nil
}
