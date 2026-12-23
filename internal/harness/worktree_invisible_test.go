package harness

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// The paths a tool dun runs to build or test writes, and where each lives.
// Enumerated from the sources that declare them: desk/vite.config.ts pins
// vite's and vitest's caches under desk/node_modules, a run rooted at the
// repo root (--root .) caches at the repo root's node_modules, and the
// Makefile's release and setup targets write dist/ and vendor/.
var generatedPaths = []string{
	"node_modules/.vitest-cache/",
	"node_modules/.vite/",
	"desk/node_modules/",
	"desk/dist/",
	"dist/",
	"vendor/",
}

// Source paths: git must still see these. desk/src/session.test.ts is the
// absence case that matters — *.test in .gitignore ignores compiled test
// binaries, and a vitest source file must not be caught by it.
var sourcePaths = []string{
	"desk/src/session.test.ts",
	"cmd/dun/main.go",
}

// TestGeneratedToolOutputIsWorktreeInvisible asks git itself — check-ignore,
// not a read of .gitignore, which a test would pass on a rule git never
// reads — that every generated path a build or test tool writes is invisible
// to git, and that a source path is not. Paths need not exist: check-ignore
// matches patterns against the pathname alone.
func TestGeneratedToolOutputIsWorktreeInvisible(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	// The test runs in its package directory; the checkout's root is where
	// git says the worktree is. Not a checkout at all: skip, not fail.
	top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skipf("not a git checkout: %v", err)
	}
	root := strings.TrimSpace(string(top))

	for _, p := range generatedPaths {
		if !checkIgnored(t, root, p) {
			t.Errorf("%s must be ignored by git", p)
		}
	}
	for _, p := range sourcePaths {
		if checkIgnored(t, root, p) {
			t.Errorf("%s must NOT be ignored: git has to see the sources", p)
		}
	}
}

// checkIgnored reports whether git excludes p. Exit 0 is "ignored", exit 1 is
// "not ignored"; anything else is a broken question, not an answer.
func checkIgnored(t *testing.T, root, p string) bool {
	t.Helper()
	cmd := exec.Command("git", "-C", root, "check-ignore", "--no-index", "-q", "--", p)
	err := cmd.Run()
	if err == nil {
		return true
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false
	}
	t.Fatalf("git check-ignore %s: %v", p, err)
	return false
}
