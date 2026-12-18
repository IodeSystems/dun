// Package testfixture is the real pinned releases of dun the tests run as
// the old side of an upgrade, an adoption or a handshake (releases.json,
// releases.go). A test asks for one and gets it: fetched on demand, the
// first time on this machine, into the user's cache
// ($XDG_CACHE_HOME or ~/.cache, then dun/releases/<version>/), verified
// against the pins and the release key, and from then on read from there
// with no network. Packages and worktrees testing at once share the cache:
// a file lock per release serializes the fetch, and every file is written
// to a temp name and renamed into place.
//
// Nothing of this tree is here: what a test runs of this tree is its own
// test binary, as the program (docs/decisions.md "Tests need no prebuilt
// fixtures: the test binary is the binary"). Offline (DUN_TEST_OFFLINE=1),
// a release not cached skips the test, naming what is missing; any other
// failure to have it fails the test.
package testfixture

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/fsutil"
)

// Release is the pinned real release version of dun for this platform:
// the path of its binary in the cache, which is read-only (Copy it to run
// it where it writes beside itself).
func Release(t testing.TB, version string) string {
	t.Helper()
	bin, _ := cached(t, version)
	return bin
}

// ReleaseTarball is the release's archive as published (its
// dun_GOOS_GOARCH.tar.gz), for a test that serves it.
func ReleaseTarball(t testing.TB, version string) string {
	t.Helper()
	_, tgz := cached(t, version)
	return tgz
}

// fetched is each version's answer, looked up once a process.
var fetched sync.Map // version → *fetchOnce

type fetchOnce struct {
	once     sync.Once
	bin, tgz string
	err      error
}

func cached(t testing.TB, version string) (bin, tgz string) {
	t.Helper()
	v, _ := fetched.LoadOrStore(version, &fetchOnce{})
	f := v.(*fetchOnce)
	f.once.Do(func() { f.bin, f.tgz, f.err = fetch(version) })
	if f.err != nil {
		if off, ok := f.err.(*offlineError); ok {
			t.Skipf("release %s: %s", version, off.msg)
		}
		t.Fatalf("release %s: %v", version, f.err)
	}
	return f.bin, f.tgz
}

// fetch makes version ready in the cache under its lock.
func fetch(version string) (bin, tgz string, err error) {
	rs, keys, err := loadPins()
	if err != nil {
		return "", "", err
	}
	cache, err := userCache, userCacheErr
	if err != nil {
		return "", "", err
	}
	for _, r := range rs {
		if r.Version != version {
			continue
		}
		dir := filepath.Join(cache, r.Version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", "", err
		}
		unlock, err := fsutil.LockFile(filepath.Join(dir, ".lock"))
		if err != nil {
			return "", "", err
		}
		defer unlock()
		return fetchRelease(r, keys, dir, os.Getenv(OfflineEnv) == "1")
	}
	return "", "", &missingPin{version}
}

type missingPin struct{ version string }

func (e *missingPin) Error() string { return pinsFile + " pins no release " + e.version }

// Copy copies the file src to dst (made executable, its directory made),
// for a test that writes beside its binary or over it.
func Copy(t testing.TB, src, dst string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dst
}
