package testfixture

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeT records a Fatal or a Skip instead of ending the test.
type fakeT struct {
	testing.TB
	msg     string
	skipped bool
}

func (f *fakeT) Skip(args ...any) {
	f.msg, f.skipped = fmt.Sprint(args...), true
	panic(f)
}

func (f *fakeT) Helper() {}
func (f *fakeT) Fatal(args ...any) {
	f.msg = fmt.Sprint(args...)
	panic(f)
}
func (f *fakeT) Fatalf(format string, args ...any) {
	f.msg = fmt.Sprintf(format, args...)
	panic(f)
}

// path runs Path against dir and answers its path or its failure.
func path(t *testing.T, dir, name string) (p, failure string) {
	t.Setenv(Env, dir)
	ft := &fakeT{TB: t}
	defer func() {
		if r := recover(); r != nil {
			if r != ft {
				panic(r)
			}
			failure = ft.msg
		}
	}()
	return Path(ft, name), ""
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The states a fixture can be in, as a test meets them.
func TestPath(t *testing.T) {
	dir := t.TempDir()

	if _, f := path(t, dir, "x"); !strings.Contains(f, "no test fixture x") || !strings.Contains(f, "make test-build") {
		t.Errorf("nothing built: %q", f)
	}

	write(t, filepath.Join(dir, "x"), "bin")
	// Built by another toolchain: stale, and nothing is building it.
	write(t, filepath.Join(dir, "x.ok"), "proto=7\ngo=go0.1\n")
	if _, f := path(t, dir, "x"); !strings.Contains(f, "is stale") || !strings.Contains(f, "go0.1") {
		t.Errorf("another toolchain's: %q", f)
	}
	write(t, filepath.Join(dir, "x.ok"), "proto=7\ngo="+runtime.Version()+"\n")
	if p, f := path(t, dir, "x"); f != "" || p != filepath.Join(dir, "x") {
		t.Errorf("built: %q %q", p, f)
	}
	t.Setenv(Env, dir)
	if v := Fact(t, "x", "proto"); v != "7" {
		t.Errorf("fact: %q", v)
	}

	write(t, filepath.Join(dir, "y.err"), "go build: boom")
	if _, f := path(t, dir, "y"); !strings.Contains(f, "is not ready") || !strings.Contains(f, "boom") {
		t.Errorf("failed build: %q", f)
	}

	// A build whose process is gone: no wait for what it will never make.
	write(t, filepath.Join(dir, ".building"), "2147483646\n")
	if _, f := path(t, dir, "z"); !strings.Contains(f, "no test fixture z") {
		t.Errorf("dead build: %q", f)
	}

	// A fresh fixture is answered while a build runs (this process stands
	// in for it): the build leaves a fixture it rebuilt the same alone.
	write(t, filepath.Join(dir, ".building"), fmt.Sprintf("%d\n", os.Getpid()))
	if p, f := path(t, dir, "x"); f != "" || p != filepath.Join(dir, "x") {
		t.Errorf("fresh while building: %q %q", p, f)
	}
}

// A release that is not there fails the test, saying how to fetch it;
// offline (DUN_TEST_OFFLINE=1) it skips it. One that is there is its
// path, and its archive is a fact.
func TestRelease(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(Env, dir)
	try := func() (p string, ft *fakeT) {
		ft = &fakeT{TB: t}
		defer func() {
			if r := recover(); r != nil && r != ft {
				panic(r)
			}
		}()
		return Release(ft, "v0.1.0"), ft
	}
	t.Setenv(OfflineEnv, "")
	if _, ft := try(); ft.skipped || !strings.Contains(ft.msg, "no test fixture dun-v0.1.0") || !strings.Contains(ft.msg, "make test-build") {
		t.Errorf("online, missing: %+v", ft)
	}
	t.Setenv(OfflineEnv, "1")
	write(t, filepath.Join(dir, "dun-v0.1.0.err"), "not in the cache and DUN_TEST_OFFLINE=1")
	if _, ft := try(); !ft.skipped || !strings.Contains(ft.msg, "not in the cache") {
		t.Errorf("offline, missing: %+v", ft)
	}
	_ = os.Remove(filepath.Join(dir, "dun-v0.1.0.err"))
	write(t, filepath.Join(dir, "dun-v0.1.0"), "bin")
	write(t, filepath.Join(dir, "dun-v0.1.0.ok"), "tarball=/c/dun.tar.gz\ngo="+runtime.Version()+"\n")
	if p, ft := try(); ft.msg != "" || p != filepath.Join(dir, "dun-v0.1.0") {
		t.Errorf("there: %q %+v", p, ft)
	}
	if tb := ReleaseTarball(t, "v0.1.0"); tb != "/c/dun.tar.gz" {
		t.Errorf("tarball %q", tb)
	}
}

// The newest source: a .go file that is not a test, go.mod or go.sum; not
// in a nested module, testdata, tmp or a dot directory.
func TestNewestSource(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-time.Hour)
	for _, f := range []string{"go.mod", "a/a.go", "a/a_test.go", "a/testdata/x.go", "tmp/y.go", ".git/z.go", "sub/go.mod", "sub/s.go", "a/notes.md"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, p, "x")
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	newer := old.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(root, "a", "a.go"), newer, newer); err != nil {
		t.Fatal(err)
	}
	if p, m := NewestSource(root); p != filepath.Join(root, "a", "a.go") || !m.Equal(newer) {
		t.Errorf("newest: %s %v, want a/a.go %v", p, m, newer)
	}
	// Newer, but not source: the answer stays.
	now := time.Now()
	for _, f := range []string{"a/a_test.go", "a/testdata/x.go", "tmp/y.go", ".git/z.go", "sub/s.go", "a/notes.md"} {
		if err := os.Chtimes(filepath.Join(root, f), now, now); err != nil {
			t.Fatal(err)
		}
	}
	if p, _ := NewestSource(root); p != filepath.Join(root, "a", "a.go") {
		t.Errorf("newest after non-source edits: %s", p)
	}
}
