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

// A removed workspace (an agent's worktree, cleaned up) and a plain
// directory are resolved with no git run: dund's plan listing resolves
// every session's, every read. A git init in the plain one is seen at once.
func TestRoots_NoRepoRunsNoGit(t *testing.T) {
	base := RealPath(t.TempDir())
	if gitCould(base) {
		t.Skip("the temp dir is under a repo") // environment-dependent: TMPDIR inside a checkout
	}
	plain := filepath.Join(base, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := newRepo(t, base, "app")
	for _, d := range []string{filepath.Join(base, "removed"), plain, filepath.Join(repo, "removed")} {
		n := gitRuns.Load()
		if src, top := Roots(d); src != d || top != d {
			t.Fatalf("Roots(%s) = %s, %s; want itself", d, src, top)
		}
		if p := Resolve(d); p != nil {
			t.Fatalf("Resolve(%s) = %+v; want none", d, p)
		}
		if n := gitRuns.Load() - n; n != 0 {
			t.Fatalf("%s: %d git runs", d, n)
		}
	}
	git(t, plain, "init", "-q")
	n := gitRuns.Load()
	if src, top := Roots(plain); src != plain || top != plain || gitRuns.Load() == n {
		t.Fatalf("after git init: Roots = %s, %s, git asked: %v", src, top, gitRuns.Load() != n)
	}
}
