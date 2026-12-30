package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goSourceNames follows the go command's rules for what go test -list
// prints (gosrc.go): each case below is one rule, on a synthetic module.
// The listing of this module, and of this test's module without its
// wrong-signature funcs, were compared with `go test -vet=off ./... -list
// .*` when it replaced it (2026-12-30): the same lines, in order (5107
// for this module).
func TestGoSourceNames_TheGoCommandsRules(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("a/a.go", "package a\n")
	write("a/b_test.go", `package a

import "testing"

func TestB(t *testing.T)            {}
func BenchmarkB(b *testing.B)       {}
func TestMain(m *testing.M)         {} // runs the tests, is none
func Testify(t *testing.T)          {} // lower case after the prefix
func Test(t *testing.T)             {} // the bare prefix is a test
func Test_x(t *testing.T)           {}
func TestTwo(t *testing.T, n int)   {}
func TestResult(t *testing.T) error { return nil }
func TestNotPtr(t testing.T)        {}
func TestWrongType(b *testing.B)    {}
func FuzzB(f *testing.F)            {}

type s struct{}

func (s) TestMethod(t *testing.T) {}

func ExampleB() {
	// Output: b
}

func ExampleA() {
	// Output:
}

func ExampleNotRun() {}
`)
	write("a/a_test.go", `package a

import "testing"

func TestA(t *testing.T) {}
`)
	write("a/x_test.go", `package a_test

import "testing"

func TestX(t *testing.T) {}
`)
	write("a/ignored_test.go", `//go:build ignore

package a

import "testing"

func TestIgnored(t *testing.T) {}
`)
	write("a-b/c_test.go", "package ab\n\nimport \"testing\"\n\nfunc TestDash(t *testing.T) {}\n")
	write("a/sub/d_test.go", "package sub\n\nimport \"testing\"\n\nfunc TestSub(t *testing.T) {}\n")
	write("a/testdata/e_test.go", "package e\n\nimport \"testing\"\n\nfunc TestData(t *testing.T) {}\n")
	write("_skip/f_test.go", "package f\n\nimport \"testing\"\n\nfunc TestUnderscore(t *testing.T) {}\n")
	write(".hid/g_test.go", "package g\n\nimport \"testing\"\n\nfunc TestHidden(t *testing.T) {}\n")
	write("vendor/v/h_test.go", "package v\n\nimport \"testing\"\n\nfunc TestVendor(t *testing.T) {}\n")
	write("other/go.mod", "module example.com/other\n")
	write("other/i_test.go", "package other\n\nimport \"testing\"\n\nfunc TestOtherModule(t *testing.T) {}\n")
	write("nofiles/README", "no Go here\n")

	got, err := goSourceNames(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		// a: in-package files by name, then the external package; tests,
		// then benchmarks, fuzz tests, examples (in the file's order)
		"TestA", "TestB", "Test", "Test_x", "TestX",
		"BenchmarkB", "FuzzB", "ExampleB", "ExampleA",
		// the walk's order: a/sub before a-b
		"TestSub",
		"TestDash",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("goSourceNames =\n  %s\nwant\n  %s", strings.Join(got, " "), strings.Join(want, " "))
	}

	write("bad/bad_test.go", "package bad\n\nfunc TestBad( {\n")
	if _, err := goSourceNames(root); err == nil {
		t.Error("a test file that does not parse was listed, not failed")
	}
}
