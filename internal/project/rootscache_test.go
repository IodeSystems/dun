package project

import (
	"os"
	"path/filepath"
	"testing"
)

// Roots keeps an answer only while git would give it again: a repo made
// inside a remembered directory, and a worktree removed and its path
// reused for a plain directory, are seen at once.
func TestRoots_CacheFollowsTheTree(t *testing.T) {
	base := RealPath(t.TempDir())
	repo := newRepo(t, base, "app")
	sub := filepath.Join(repo, "sub", "deeper")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for range 2 { // asked, then answered from the cache: the same
		if src, top := Roots(sub); src != repo || top != repo {
			t.Fatalf("Roots(sub) = %s, %s; want the repo %s", src, top, repo)
		}
	}

	// A nested repo between sub and the remembered top: git's nearest wins.
	nested := filepath.Join(repo, "sub")
	git(t, nested, "init", "-q")
	if src, top := Roots(sub); src != nested || top != nested {
		t.Fatalf("after a nested init: Roots(sub) = %s, %s; want %s", src, top, nested)
	}

	// A linked worktree: its source is the main checkout.
	git(t, repo, "worktree", "add", "-q", "--detach", filepath.Join(base, "wt"))
	wt := RealPath(filepath.Join(base, "wt"))
	for range 2 {
		if src, top := Roots(wt); src != repo || top != wt {
			t.Fatalf("Roots(worktree) = %s, %s; want %s, %s", src, top, repo, wt)
		}
	}
	// Removed, and a plain directory made at its path: not a repo.
	git(t, repo, "worktree", "remove", "--force", wt)
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if src, top := Roots(wt); src != wt || top != wt {
		t.Fatalf("a plain dir where the worktree was: Roots = %s, %s; want itself", src, top)
	}
}
