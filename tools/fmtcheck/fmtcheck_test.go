// Package fmtcheck keeps dun's tree gofmt-clean. go vet and go test do not
// look at formatting, so the suite is the enforcement point:
// TestTreeIsGofmtClean fails when any Go file drifts from gofmt. It formats
// in process with go/format (what gofmt runs), so no binary is run and no
// go tool (tools/testlint). With FMTCHECK_FILES set (tools/test-changed.sh
// sets it to the change's .go files) it checks only those files, so the
// dev's run is not failed by files the change did not touch.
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

// drift returns display if go/format would change the file at path (or if
// it does not parse), and "" if it is already gofmt-clean.
func drift(display, path string) (string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	got, err := format.Source(src)
	if err != nil {
		return display + " (does not parse: " + err.Error() + ")", nil
	}
	if !bytes.Equal(got, src) {
		return display, nil
	}
	return "", nil
}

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
		rel, _ := filepath.Rel(root, path)
		bad, err := drift(filepath.ToSlash(rel), path)
		if err != nil {
			return err
		}
		if bad != "" {
			out = append(out, bad)
		}
		return nil
	})
	return out, err
}

// unformattedListed lists the files in listed that go/format would change.
// Entries are resolved against root and are expected to be repo-root
// relative (as git reports them); absolute entries are used as given.
// Entries that are not .go files, are directories, or are no longer on
// disk (deleted files in a diff are not checkable) are skipped.
func unformattedListed(root string, listed []string) ([]string, error) {
	var out []string
	for _, entry := range listed {
		entry = strings.TrimSpace(entry)
		if entry == "" || !strings.HasSuffix(entry, ".go") {
			continue
		}
		path := entry
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, entry)
		}
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return out, err
		}
		if info.IsDir() {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = entry
		}
		bad, err := drift(filepath.ToSlash(rel), path)
		if err != nil {
			return out, err
		}
		if bad != "" {
			out = append(out, bad)
		}
	}
	return out, nil
}

// TestTreeIsGofmtClean is the guard: no Go file in the module needs gofmt.
// With FMTCHECK_FILES set it checks only the listed files instead of the
// whole tree; unset, it behaves as the whole-tree guard.
func TestTreeIsGofmtClean(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if listed, ok := os.LookupEnv("FMTCHECK_FILES"); ok {
		files, err := unformattedListed(root, strings.Fields(listed))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			t.Errorf("not gofmt-clean (gofmt -w it): %s", f)
		}
		return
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

// The scoped check lists only a listed misformatted file: a bad file
// outside the list, a missing entry and a non-.go entry are ignored, as
// is a listed clean file. A listed file that does not parse is named.
func TestScopedCheckFindsOnlyListedFiles(t *testing.T) {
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
	write("outside.go", "package planted\n\nfunc  Outside( ) int { return 2 }\n")
	write("clean.go", "package planted\n\nfunc F() int { return 1 }\n")
	write("broken.go", "package planted\n\nfunc Broken( {\n")
	write("notes.txt", "not go, and not formatted either\n")
	files, err := unformattedListed(dir, []string{"planted.go", "clean.go", "missing.go", "notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "planted.go" {
		t.Fatalf("listed %v, want [planted.go]", files)
	}
	files, err = unformattedListed(dir, []string{"broken.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || !strings.HasPrefix(files[0], "broken.go (does not parse:") {
		t.Fatalf("listed %v, want [broken.go (does not parse: ...)]", files)
	}
}
