package testfixture

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeT records a Fatal instead of ending the test.
type fakeT struct {
	testing.TB
	msg string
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

	if _, f := path(t, dir, "x"); !strings.Contains(f, "no test fixture x") || !strings.Contains(f, "make test-fixtures") {
		t.Errorf("nothing built: %q", f)
	}

	write(t, filepath.Join(dir, "x"), "bin")
	write(t, filepath.Join(dir, "x.ok"), "proto=7\n")
	if p, f := path(t, dir, "x"); f != "" || p != filepath.Join(dir, "x") {
		t.Errorf("built: %q %q", p, f)
	}
	t.Setenv(Env, dir)
	if v := Fact(t, "x", "proto"); v != "7" {
		t.Errorf("fact: %q", v)
	}

	write(t, filepath.Join(dir, "y.err"), "go build: boom")
	if _, f := path(t, dir, "y"); !strings.Contains(f, "did not build") || !strings.Contains(f, "boom") {
		t.Errorf("failed build: %q", f)
	}

	// A build whose process is gone: no wait for what it will never make.
	write(t, filepath.Join(dir, ".building"), "2147483646\n")
	if _, f := path(t, dir, "z"); !strings.Contains(f, "is gone") {
		t.Errorf("dead build: %q", f)
	}
}
