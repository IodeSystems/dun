// Package fmtcheck keeps dun's tree gofmt-clean. The machine gate runs
// go vet and go test, neither of which looks at formatting, so the
// suite is the deterministic enforcement point: TestTreeIsGofmtClean
// fails when any module file drifts from gofmt, and `make test` runs a
// gofmt -l gate of its own for the developer hitting it before hand-off.
package fmtcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// gofmtBin finds the gofmt that ships with the toolchain: GOROOT/bin
// first, then PATH. Returns "" when neither has one.
func gofmtBin(t *testing.T) string {
	t.Helper()
	if root := runtime.GOROOT(); root != "" {
		if p := filepath.Join(root, "bin", "gofmt"); fileExists(p) {
			return p
		}
	}
	if p, err := exec.LookPath("gofmt"); err == nil {
		return p
	}
	return ""
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// moduleRoot walks up from this package's directory (fmtcheck sits one
// level below the module root) to the directory holding go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("pwd: %v", err)
	}
	for {
		if fileExists(filepath.Join(dir, "go.mod")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod found above %s", dir)
		}
		dir = parent
	}
}

// listUnformatted runs gofmt -l over dir and returns the listed files.
func listUnformatted(t *testing.T, bin, dir string) []string {
	t.Helper()
	out, err := exec.Command(bin, "-l", dir).Output()
	if err != nil {
		t.Fatalf("gofmt -l %s: %v", dir, err)
	}
	var files []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files
}

// TestTreeIsGofmtClean is the guard: gofmt -l over the whole module
// lists nothing. The second half proves the guard can fail — a planted
// misformatted file in a temp dir IS listed — because a guard that
// cannot fail would pass on any tree, formatted or not.
func TestTreeIsGofmtClean(t *testing.T) {
	bin := gofmtBin(t)
	if bin == "" {
		t.Skip("gofmt not found (none in GOROOT/bin, none on PATH)")
	}
	root := moduleRoot(t)

	if files := listUnformatted(t, bin, root); len(files) > 0 {
		t.Errorf("gofmt -l lists %d unformatted file(s) under %s (run gofmt -w):", len(files), root)
		for _, f := range files {
			t.Errorf("  %s", f)
		}
	}

	dir := t.TempDir()
	plant := filepath.Join(dir, "planted.go")
	src := "package planted\n\nfunc  DoubleSpace( ) int { return 1 }\n"
	if err := os.WriteFile(plant, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if files := listUnformatted(t, bin, dir); len(files) != 1 || filepath.Base(files[0]) != "planted.go" {
		t.Errorf("can-fail proof: gofmt -l on the planted dir listed %v, want exactly [planted.go]", files)
	}
}
