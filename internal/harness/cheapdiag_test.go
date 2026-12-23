package harness

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeTmp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheapDiag(t *testing.T) {
	ctx := context.Background()

	// A broken .go file: gofmt -e prints its error lines on stderr, and
	// cheapDiag returns them, capped.
	broken := writeTmp(t, "broken.go", "package main\nfunc main() {\n\treturn\n")
	got := cheapDiag(ctx, broken)
	if len(got) == 0 {
		t.Fatalf("broken.go: no diagnostic lines; want gofmt -e's errors")
	}
	if len(got) > cheapDiagCap {
		t.Errorf("broken.go: %d lines; want at most %d", len(got), cheapDiagCap)
	}
	if !strings.Contains(strings.Join(got, "\n"), "broken.go") {
		t.Errorf("broken.go: lines do not name the file:\n%s", strings.Join(got, "\n"))
	}

	// A clean .go file: no diagnostic lines, and none of the formatted
	// source gofmt -e prints on success.
	clean := writeTmp(t, "clean.go", "package main\n\nfunc main() {}\n")
	if got := cheapDiag(ctx, clean); len(got) != 0 {
		t.Errorf("clean.go: %d lines; want none", len(got))
	}

	// A .js file with no node: the tool is absent, so no diagnostic lines.
	js := writeTmp(t, "broken.js", "function f( {\n")
	orig := cheapDiagLookPath
	cheapDiagLookPath = func(name string) (string, error) {
		if name == "node" {
			return "", errors.New("node: not found")
		}
		return orig(name)
	}
	defer func() { cheapDiagLookPath = orig }()
	if got := cheapDiag(ctx, js); len(got) != 0 {
		t.Errorf("broken.js, no node: %d lines; want none", len(got))
	}

	// An unknown extension: there is no cheap check, so no diagnostic lines.
	unknown := writeTmp(t, "thing.xyz", "definitely not valid\n")
	if got := cheapDiag(ctx, unknown); len(got) != 0 {
		t.Errorf("thing.xyz: %d lines; want none", len(got))
	}
}

// TestCheapDiagCap pins the cap itself: an error stream longer than the cap
// comes back at the cap, and a short one comes back whole.
func TestCheapDiagCap(t *testing.T) {
	parallel(t)
	long := make([]string, cheapDiagCap+3)
	for i := range long {
		long[i] = "line"
	}
	if got := capLines(long, cheapDiagCap); len(got) != cheapDiagCap {
		t.Errorf("capLines(%d, %d): %d; want %d", len(long), cheapDiagCap, len(got), cheapDiagCap)
	}
	short := []string{"a", "b"}
	if got := capLines(short, cheapDiagCap); len(got) != 2 {
		t.Errorf("capLines(2, %d): %d; want 2", cheapDiagCap, len(got))
	}
}

// guard: gofmt must exist in the test environment, which the broken/clean
// .go cases depend on.
func TestCheapDiagGoFmtPresent(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skipf("gofmt not installed: %v", err)
	}
}
