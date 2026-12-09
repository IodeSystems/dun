package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The D4 guard: two worktrees of this project can run the suite at once and
// both pass. The suite is hermetic per worktree (TestMain moves HOME/DUN_HOME
// and the tool daemons to per-process temp dirs, DUN_REGISTRY=off, every HTTP
// server is httptest), so the property that can break is cross-contamination
// between two independent checkouts of the same commit, not a shared database
// or port.
//
// The repository the two worktrees come from is a FIXTURE: this checkout's
// files (tracked, and untracked but not ignored, so the guard tests the tree
// under test, edits included) copied into t.TempDir(), git init'd and
// committed there. The test never writes to the real repository. It used to
// `git worktree add` from the real checkout, which writes under the common
// gitdir: aw4's sandbox mounts that read-only, so the add failed in 0-80 ms
// on every full run there (i_1m9b53va88dee2bdmczjms, i_1m9bgf4ws3qdf8x47mcxqg),
// and the skip that replaced the failure meant D4 never ran at all
// (i_1m9bxn96ackf6m3me1zqs3). Reading the real checkout (git ls-files) needs
// no write.
//
// Each worktree runs a bounded subset (internal/dund) and both run AT ONCE;
// both must exit 0 and their runs must overlap. The bounded subset is the
// settled design (docs/notes/two-worktree-suite-guard.md): the full suite
// under concurrent load flakes the base suite's load-sensitive tests, and the
// property being guarded — two independent checkouts do not interfere — does
// not require the full suite. The same subset in both worktrees is what
// proves no cross-contamination.
//
// It asserts pass/fail and overlap only, never wall-clock: the guard exists
// for interference, and a scheduling-jitter timeout would flake the guard
// itself.
func TestTwoWorktreesRunTheSuiteAtOnceAndBothPass(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("two concurrent suite runs do not belong in CI")
	}
	if testing.Short() {
		t.Skip("runs a package's tests in two worktrees")
	}
	repo, head := d4FixtureRepo(t)

	dir := t.TempDir()
	trees := []string{filepath.Join(dir, "wt1"), filepath.Join(dir, "wt2")}
	for _, wt := range trees {
		d4Git(t, repo, "worktree", "add", "--detach", wt, head)
		t.Cleanup(func() { d4GitQuiet(repo, "worktree", "remove", "--force", wt) })
	}
	// Two trees, not two names for one: a file written in one is not in the
	// other, and each names its own gitdir inside the fixture.
	if err := os.WriteFile(filepath.Join(trees[0], "d4-probe"), []byte("wt1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(trees[1], "d4-probe")); err == nil {
		t.Fatalf("a file written in %s is visible in %s: one tree", trees[0], trees[1])
	}
	os.Remove(filepath.Join(trees[0], "d4-probe"))
	for _, wt := range trees {
		gd := strings.TrimSpace(d4Git(t, wt, "rev-parse", "--absolute-git-dir"))
		if !strings.HasPrefix(gd, repo+string(filepath.Separator)) {
			t.Fatalf("worktree %s's gitdir %s is not in the fixture %s", wt, gd, repo)
		}
	}

	// The bounded subset. internal/dund is ~6s wall, touches worktree and
	// registry code, and is hermetic (its TestMain isolates HOME/DUN_HOME).
	const subset = "./internal/dund/..."

	// The inner suites' wall budget. 4m is generous for a ~6s subset (plus a
	// first compile in a new directory) and stays under the 10-minute
	// per-package ceiling the landing check runs at, so this deadline — not
	// a package panic — ends a run going too slow.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	type run struct {
		out        []byte
		err        error
		start, end time.Time
	}
	runs := make([]run, len(trees))
	var wg sync.WaitGroup
	release := make(chan struct{})
	for i, wt := range trees {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := exec.CommandContext(ctx, "go", "test", "-p", "4", "-count=1", "-timeout", "4m", subset)
			c.Dir = wt
			c.Env = d4Env()
			<-release
			runs[i].start = time.Now()
			runs[i].out, runs[i].err = c.CombinedOutput()
			runs[i].end = time.Now()
		}()
	}
	close(release) // both start before either is waited on
	wg.Wait()

	if ctx.Err() != nil {
		t.Fatalf("two-worktree concurrent suite: timed out after 4m:\nwt1:\n%s\nwt2:\n%s", runs[0].out, runs[1].out)
	}
	for i, r := range runs {
		if r.err != nil {
			t.Errorf("two-worktree concurrent suite: worktree %d failed: %v\n%s", i+1, r.err, r.out)
		} else if !bytes.Contains(r.out, []byte("ok  \tgithub.com/iodesystems/dun/internal/dund")) {
			t.Errorf("worktree %d did not run internal/dund:\n%s", i+1, r.out)
		}
	}
	if !runs[0].start.Before(runs[1].end) || !runs[1].start.Before(runs[0].end) {
		t.Errorf("the two suites did not overlap: wt1 %v..%v, wt2 %v..%v",
			runs[0].start, runs[0].end, runs[1].start, runs[1].end)
	}
}

// d4FixtureRepo copies this checkout's files into a new git repository in
// t.TempDir() and commits them, returning the repository and its HEAD.
//
// The files are what `git ls-files --cached --others --exclude-standard`
// lists in the module root: a read of the real repository, never a write
// (GIT_OPTIONAL_LOCKS=0 keeps even the index refresh off). .git is never
// copied, whatever it is: in a linked worktree it is a FILE naming the real
// gitdir, and copied, it makes the "fixture" the real repository (fleet-ops
// 3a32161: its fixture commits landed on the real branch).
func d4FixtureRepo(t *testing.T) (repo, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("no git on PATH; D4 is a promise about git worktrees: %v", err)
	}
	pkgDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(pkgDir, "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod at the module root %s: %v", root, err)
	}
	ls := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	ls.Dir = root
	ls.Env = append(d4Env(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	ls.Stderr = &stderr
	list, err := ls.Output()
	if err != nil {
		t.Fatalf("git ls-files in %s: %v\n%s", root, err, stderr.Bytes())
	}

	repo = filepath.Join(t.TempDir(), "repo")
	n := 0
	for _, rel := range strings.Split(string(list), "\x00") {
		if rel == "" || d4HasGitPart(rel) {
			continue
		}
		if d4CopyEntry(t, filepath.Join(root, rel), filepath.Join(repo, rel)) {
			n++
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "go.mod")); err != nil || n < 100 {
		t.Fatalf("the fixture has %d files and go.mod: %v", n, err)
	}

	d4Git(t, repo, "init", "-q")
	// The fixture is its own repository, not one found above it.
	if gd := strings.TrimSpace(d4Git(t, repo, "rev-parse", "--absolute-git-dir")); gd != filepath.Join(repo, ".git") {
		t.Fatalf("git in the fixture resolves to %s, not %s", gd, filepath.Join(repo, ".git"))
	}
	d4Git(t, repo, "add", "-A")
	d4Git(t, repo, "commit", "-q", "--no-verify", "-m", "d4 fixture")
	return repo, strings.TrimSpace(d4Git(t, repo, "rev-parse", "HEAD"))
}

// d4HasGitPart says a path has a .git component: never copied.
func d4HasGitPart(rel string) bool {
	for _, p := range strings.Split(filepath.ToSlash(rel), "/") {
		if p == ".git" {
			return true
		}
	}
	return false
}

// d4CopyEntry copies one listed file, a symlink as a symlink, keeping the
// executable bit. A path listed but gone (deleted, not yet staged) or a
// directory (a nested repository) is skipped: false.
func d4CopyEntry(t *testing.T, src, dst string) bool {
	t.Helper()
	fi, err := os.Lstat(src)
	if err != nil || fi.IsDir() {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, dst); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if !fi.Mode().IsRegular() {
		return false
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm()|0o200)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return true
}

// d4Env is the environment the fixture's git and go run in: no GIT_*
// variable from the caller (a GIT_DIR from a hook would aim every command at
// the real repository), no system or user git config (signing, hooks,
// templates), and a fixed identity for the commit.
func d4Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=d4", "GIT_AUTHOR_EMAIL=d4@localhost",
		"GIT_COMMITTER_NAME=d4", "GIT_COMMITTER_EMAIL=d4@localhost")
}

// d4Git runs git in dir with d4Env and answers its stdout.
func d4Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir, c.Env = dir, d4Env()
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, stderr.Bytes())
	}
	return string(out)
}

// d4GitQuiet is d4Git for a cleanup: errors ignored.
func d4GitQuiet(dir string, args ...string) {
	c := exec.Command("git", args...)
	c.Dir, c.Env = dir, d4Env()
	_ = c.Run()
}
