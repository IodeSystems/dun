// Package testfixture finds the binaries tools/testfixtures made for the
// tests: this tree's dun, built, and the pinned real releases, fetched and
// verified (tools/testfixtures/releases.json). A test does not build a
// binary (Carl, 2026-12-11: "We should NOT build binaries in test. Running
// a binary for artifact conformance seems normal."): make test-build (and
// test, test-pkg, test-changed, test-pinned) make them beside go test, into
// $DUN_TEST_FIXTURES, and a test waits here for the one it runs.
//
// A fixture that is not there fails the test, saying to run make
// test-build; a release that could not be fetched because the environment
// is offline (DUN_TEST_OFFLINE=1) skips it instead (Release).
//
// The Skip variants (PathSkip, ReleaseSkip, ReleaseTarballSkip, CopySkip)
// are for a test whose fixture the environment provides rather than this
// tree's build: where the fixture is not there and nothing is building it,
// is stale and no build is running, or its build failed (.err), they skip
// the test saying what to run instead of failing it.
//
// go test caches a test's result on the files the test opened or stat'ed
// (their size and mtime). tools/testfixtures leaves a fixture and its .ok
// untouched when a rebuild is the same, so a test that found its fixture
// fresh looks at only those two files and its result stays cached; it
// looks at .building and .err only when the fixture is not fresh.
package testfixture

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// Env names the fixtures' directory. Unset, it is <module root>/tmp/testfixtures
// (make test-fixtures' default).
const Env = "DUN_TEST_FIXTURES"

// OfflineEnv=1 says the environment has no network: tools/testfixtures
// downloads nothing, and a test whose release is not cached skips.
const OfflineEnv = "DUN_TEST_OFFLINE"

// ReleaseName is the fixture of the pinned release version.
func ReleaseName(version string) string { return "dun-" + version }

// Release is the pinned real release version of dun for this platform
// (tools/testfixtures/releases.json), as tools/testfixtures fetched and
// verified it: the path of its binary, which is read-only (Copy it to run
// it where it writes beside itself). Offline (DUN_TEST_OFFLINE=1), a
// release that is not there skips the test; otherwise it fails it.
func Release(t testing.TB, version string) string {
	t.Helper()
	on := failMissing
	if os.Getenv(OfflineEnv) == "1" {
		on = skipOffline
	}
	return find(t, ReleaseName(version), on)
}

// ReleaseSkip is Release with the Skip semantics: a release that is not
// there and nothing is building it skips the test instead of failing it.
func ReleaseSkip(t testing.TB, version string) string {
	t.Helper()
	return find(t, ReleaseName(version), skipBuild)
}

// ReleaseTarball is the release's archive as published (its
// dun_GOOS_GOARCH.tar.gz), for a test that serves it.
func ReleaseTarball(t testing.TB, version string) string {
	t.Helper()
	Release(t, version)
	return Fact(t, ReleaseName(version), "tarball")
}

// Wait is how long a test waits for a fixture still being built: the
// whole fixture build under heavy load, with room. A deadline fails.
const Wait = 10 * time.Minute

// GoFact is the .ok fact naming the toolchain that built the fixture
// (go env GOVERSION). A fixture is fresh only for a test built by the
// same one (runtime.Version).
const GoFact = "go"

// Dir is the fixtures' directory.
func Dir(t testing.TB) string {
	t.Helper()
	if d := os.Getenv(Env); d != "" {
		return d
	}
	root, err := ModuleRoot()
	if err != nil {
		t.Fatalf("no test fixtures: %v (set %s, or run make test-build)", err, Env)
	}
	return filepath.Join(root, "tmp", "testfixtures")
}

// Path is the fixture name, built. A fresh fixture (its .ok newer than the
// module's Go source, and built by this test's toolchain) is answered at
// once. Otherwise it waits while tools/testfixtures is building
// (DIR/.building) for a fresh .ok, and fails t if the build failed (with
// its output), if there is no fixture and no build running, or if the
// fixture is stale and no build is running.
func Path(t testing.TB, name string) string {
	t.Helper()
	return find(t, name, failMissing)
}

// PathSkip is Path with the Skip semantics: a fixture that is not there
// and nothing is building it skips the test instead of failing it.
func PathSkip(t testing.TB, name string) string {
	t.Helper()
	return find(t, name, skipBuild)
}

// ReleaseTarballSkip is ReleaseTarball with ReleaseSkip's skip.
func ReleaseTarballSkip(t testing.TB, version string) string {
	t.Helper()
	name := ReleaseName(version)
	ReleaseSkip(t, version)
	return Fact(t, name, "tarball")
}

// onMissing is what find does when the fixture is not there and nothing
// is building it, is stale and no build is running, or its build left an
// .err: fail the test, skip it saying the environment is offline, or skip
// it saying what to run.
type onMissing int

const (
	failMissing onMissing = iota
	skipOffline
	skipBuild
)

// find is Path; on says what a missing-or-stale fixture does to t.
func find(t testing.TB, name string, on onMissing) string {
	t.Helper()
	dir := Dir(t)
	p := filepath.Join(dir, name)
	var failure string
	ok := func() bool {
		stale := ""
		if b, err := os.ReadFile(p + ".ok"); err == nil {
			if stale = staleness(p+".ok", b); stale == "" {
				return true
			}
		}
		if b, err := os.ReadFile(p + ".err"); err == nil {
			failure = "test fixture " + name + " is not ready:\n" + string(b)
			return true
		}
		notBuilding := func() bool {
			// Done between the looks?
			if b, err := os.ReadFile(p + ".ok"); err == nil && staleness(p+".ok", b) == "" {
				return true
			}
			if stale != "" {
				failure = "test fixture " + name + " is stale (" + stale + "): run make test-build"
			} else {
				failure = "no test fixture " + name + " in " + dir + ": run make test-build (or make test-fixtures)"
			}
			return true
		}
		b, err := os.ReadFile(filepath.Join(dir, ".building"))
		if err != nil {
			return notBuilding()
		}
		// The build's pid, once it has started (make writes "starting"
		// first, so a test that begins before the build waits for it).
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
			if syscall.Kill(pid, 0) == syscall.ESRCH {
				return notBuilding()
			}
		}
		return false
	}
	testwait.Until(t, "test fixture "+name+" (tools/testfixtures, "+dir+")", Wait, ok)
	if failure != "" {
		if on == failMissing {
			t.Fatal(failure)
		}
		if on == skipOffline {
			t.Skip(failure + " (" + OfflineEnv + "=1: skipped)")
		}
		t.Skip(failure)
	}
	return p
}

// staleness says why the fixture whose .ok (at ok, content b) is not
// fresh, "" when it is.
func staleness(ok string, b []byte) string {
	if v := fact(b, GoFact); v != runtime.Version() {
		return "built by " + orNone(v) + ", this test by " + runtime.Version()
	}
	fi, err := os.Stat(ok)
	if err != nil {
		return err.Error()
	}
	if src, mod := newestSource(); src != "" && mod.After(fi.ModTime()) {
		return "older than " + src
	}
	return ""
}

func orNone(s string) string {
	if s == "" {
		return "an unknown go"
	}
	return s
}

// Fact is the value of key in the fixture's facts (its .ok: key=value
// lines the build wrote), "" if it has none.
func Fact(t testing.TB, name, key string) string {
	t.Helper()
	b, err := os.ReadFile(Path(t, name) + ".ok")
	if err != nil {
		t.Fatal(err)
	}
	return fact(b, key)
}

func fact(b []byte, key string) string {
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && k == key {
			return v
		}
	}
	return ""
}

// Copy copies the fixture to dst (made executable, its directory made),
// for a test that writes beside its binary or over it.
func Copy(t testing.TB, name, dst string) string {
	t.Helper()
	return copyFixture(t, Path(t, name), dst)
}

// CopySkip is Copy with PathSkip's skip semantics: a fixture that is not
// there and nothing is building it skips the test instead of failing it.
func CopySkip(t testing.TB, name, dst string) string {
	t.Helper()
	return copyFixture(t, find(t, name, skipBuild), dst)
}

func copyFixture(t testing.TB, src, dst string) string {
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

// ModuleRoot is the nearest directory at or above the working directory
// whose go.mod is dun's.
func ModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && bytes.Contains(b, []byte("module github.com/iodesystems/dun\n")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", os.ErrNotExist
		}
		dir = parent
	}
}

// source is newestSource's answer, looked up once a process.
var source struct {
	once sync.Once
	path string
	mod  time.Time
}

func newestSource() (string, time.Time) {
	source.once.Do(func() {
		if root, err := ModuleRoot(); err == nil {
			source.path, source.mod = NewestSource(root)
		}
	})
	return source.path, source.mod
}

// NewestSource is the module's most recently modified Go source file
// (its .go files that are not tests, go.mod, go.sum) and its mtime; ""
// if there is none. A fixture whose .ok is older was built from another
// tree than this one.
//
// It reads directories and stats files through syscall, not the os
// package: go test records every file a test opens or stats through os
// and reruns the test when one changes, and this walk lists every
// directory of the module, whose entries (the repository's .git, an
// editor's swap file, tmp/) change all the time. What the walk finds
// changing is what makes the fixture stale; the fixture tool then
// rewrites its .ok, which the test does read through os, so a change
// that matters still reruns the test.
func NewestSource(root string) (string, time.Time) {
	var newest string
	var mod time.Time
	var walk func(dir string, top bool)
	walk = func(dir string, top bool) {
		names, err := readDirNames(dir)
		if err != nil {
			return
		}
		if !top {
			for _, n := range names {
				if n == "go.mod" { // another module
					return
				}
			}
		}
		for _, n := range names {
			p := dir + "/" + n
			var st syscall.Stat_t
			if syscall.Lstat(p, &st) != nil {
				continue
			}
			switch st.Mode & syscall.S_IFMT {
			case syscall.S_IFDIR:
				if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "testdata" ||
					n == "node_modules" || n == "tmp" || n == "dist" {
					continue
				}
				walk(p, false)
			case syscall.S_IFREG:
				if (strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go")) || n == "go.mod" || n == "go.sum" {
					if m := mtime(&st); m.After(mod) {
						newest, mod = p, m
					}
				}
			}
		}
	}
	walk(root, true)
	return newest, mod
}

// readDirNames lists dir's entries through syscall (NewestSource says why).
func readDirNames(dir string) ([]string, error) {
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	var names []string
	buf := make([]byte, 64<<10)
	for {
		n, err := syscall.ReadDirent(fd, buf)
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return names, nil
		}
		_, _, names = syscall.ParseDirent(buf[:n], -1, names)
	}
}
