// Package testfixture finds the binaries tools/testfixtures built for the
// tests. A test does not build a binary (Carl, 2026-12-11: "We should NOT
// build binaries in test. Running a binary for artifact conformance seems
// normal."): make test, test-pkg, test-changed and test-pinned build them
// beside go test, into $DUN_TEST_FIXTURES, and a test waits here for the
// one it runs.
package testfixture

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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

// Wait is how long a test waits for a fixture still being built: the
// whole fixture build under heavy load, with room. A deadline fails.
const Wait = 10 * time.Minute

// Dir is the fixtures' directory.
func Dir(t testing.TB) string {
	t.Helper()
	if d := os.Getenv(Env); d != "" {
		return d
	}
	root, err := moduleRoot()
	if err != nil {
		t.Fatalf("no test fixtures: %v (set %s, or run make test-fixtures)", err, Env)
	}
	return filepath.Join(root, "tmp", "testfixtures")
}

// Path is the fixture name, built: it waits while tools/testfixtures is
// building (DIR/.building), and fails t if the build failed (with its
// output), if there is no fixture and no build running, or if the fixture
// is older than the module's Go source (built from another tree than the
// one under test).
func Path(t testing.TB, name string) string {
	t.Helper()
	dir := Dir(t)
	p := filepath.Join(dir, name)
	var failure string
	ok := func() bool {
		if b, err := os.ReadFile(p + ".err"); err == nil {
			failure = "test fixture " + name + " did not build:\n" + string(b)
			return true
		}
		if _, err := os.Stat(p + ".ok"); err == nil {
			return true
		}
		b, err := os.ReadFile(filepath.Join(dir, ".building"))
		if err != nil {
			if _, err := os.Stat(p + ".ok"); err == nil { // done between the two looks
				return true
			}
			failure = "no test fixture " + name + " in " + dir + ": run make test-fixtures" +
				" (make test-fixtures RACE=1 for the .race ones)"
			return true
		}
		// The build's pid, once it has started (make writes "starting"
		// first, so a test that begins before the build waits for it).
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
			if syscall.Kill(pid, 0) == syscall.ESRCH {
				if _, err := os.Stat(p + ".ok"); err == nil {
					return true
				}
				failure = "the test fixtures' build (pid " + strconv.Itoa(pid) + ") is gone and " + name +
					" is not in " + dir + ": run make test-fixtures"
				return true
			}
		}
		return false
	}
	testwait.Until(t, "test fixture "+name+" (tools/testfixtures, "+dir+")", Wait, ok)
	if failure != "" {
		t.Fatal(failure)
	}
	if newer := newerSource(p + ".ok"); newer != "" {
		t.Fatalf("test fixture %s is older than %s: it was built from another tree; run make test-fixtures", name, newer)
	}
	return p
}

// Fact is the value of key in the fixture's facts (its .ok: key=value
// lines the build wrote), "" if it has none.
func Fact(t testing.TB, name, key string) string {
	t.Helper()
	b, err := os.ReadFile(Path(t, name) + ".ok")
	if err != nil {
		t.Fatal(err)
	}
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
	src := Path(t, name)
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

func moduleRoot() (string, error) {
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

// source is the newest Go source file of the module (its .go files that
// are not tests, go.mod, go.sum), looked up once a test process.
var source struct {
	once sync.Once
	path string
	mod  time.Time
}

// newerSource names a Go source file of the module modified after the
// marker at ok, "" if none is (or the module cannot be found). A fixture
// built from this tree, as every one is, is stale once its source moves.
func newerSource(ok string) string {
	fi, err := os.Stat(ok)
	if err != nil {
		return ""
	}
	source.once.Do(func() {
		root, err := moduleRoot()
		if err != nil {
			return
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			n := d.Name()
			if d.IsDir() {
				if p != root && (strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "testdata" ||
					n == "node_modules" || n == "tmp" || n == "dist") {
					return filepath.SkipDir
				}
				if p != root {
					if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil { // another module
						return filepath.SkipDir
					}
				}
				return nil
			}
			if (strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go")) || n == "go.mod" || n == "go.sum" {
				if info, err := d.Info(); err == nil && info.ModTime().After(source.mod) {
					source.path, source.mod = p, info.ModTime()
				}
			}
			return nil
		})
	})
	if source.path != "" && source.mod.After(fi.ModTime()) {
		return source.path
	}
	return ""
}
