package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The D9 guard: a fresh checkout is made offline-ready by `make setup`, and
// nothing about it needs the network. The spike that settled the mechanics
// (GOPROXY=off go mod vendor from the warm GOMODCACHE, ~3 s; vendor/ readable
// at relative paths; offline go get of a new module only at cached versions)
// is recorded in docs/dependencies.md, "Session offline readiness".
//
// TestSetupTargetDeclared: the target exists in the Makefile and is named
// in the docs. Remove the target and this fails. Running the target is not
// a test's to do (it runs the go tool, tools/testlint); the spike's test
// plan, testplans/st_1m9mz5nfy6han72fehazqv.md, runs it by hand.

// setupOfflineRepoRoot walks up from the test's cwd (cmd/dun) to the
// checkout's root.
func setupOfflineRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "Makefile")); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no checkout root (go.mod + Makefile) above " + dir)
		}
		dir = parent
	}
}

func TestSetupTargetDeclared(t *testing.T) {
	root := setupOfflineRepoRoot(t)
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^setup:`).Match(mk) {
		t.Fatal("the Makefile declares no setup target: a fresh checkout has no declared command to become offline-ready")
	}
	if !regexp.MustCompile(`(?m)^\.PHONY:.*\bsetup\b`).Match(mk) {
		t.Error("setup is not in .PHONY: a vendor/ directory on disk would shadow the target")
	}
	doc, err := os.ReadFile(filepath.Join(root, "docs", "dependencies.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "make setup") {
		t.Error("docs/dependencies.md never names `make setup`: the command exists but is not declared to anyone")
	}
}
