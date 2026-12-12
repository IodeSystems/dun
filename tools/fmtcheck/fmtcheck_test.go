// Package fmtcheck keeps dun's tree gofmt-clean. go vet and go test do not
// look at formatting, so the suite is the enforcement point:
// TestTreeIsGofmtClean fails when any Go file drifts from gofmt. It formats
// in process with go/format (what gofmt runs), so no binary is run and no
// go tool (tools/testlint).
package fmtcheck

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unformatted lists the .go files under root that go/format would change,
// from root, skipping what testlint skips: testdata, node_modules, vendor,
// tmp and dot directories (.git, .claude/worktrees: other checkouts).
func unformatted(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if path != root && (strings.HasPrefix(n, ".") || n == "testdata" || n == "node_modules" || n == "tmp" || n == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		got, err := format.Source(src)
		if err != nil {
			out = append(out, filepath.ToSlash(rel)+" (does not parse: "+err.Error()+")")
			return nil
		}
		if !bytes.Equal(got, src) {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out, err
}

// TestTreeIsGofmtClean is the guard: no Go file in the module needs gofmt.
func TestTreeIsGofmtClean(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := unformatted(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		t.Errorf("not gofmt-clean (gofmt -w it): %s", f)
	}
}

// The guard can fail: a planted misformatted file is listed, a formatted
// one and one under a skipped directory are not.
func TestUnformattedFindsAPlantedFile(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, src string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("planted.go", "package planted\n\nfunc  DoubleSpace( ) int { return 1 }\n")
	write("clean.go", "package planted\n\nfunc F() int { return 1 }\n")
	write("vendor/x/x.go", "package x\nfunc  G( ) {}\n")
	write(".claude/worktrees/w/y.go", "package y\nfunc  H( ) {}\n")
	files, err := unformatted(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "planted.go" {
		t.Fatalf("listed %v, want [planted.go]", files)
	}
}
