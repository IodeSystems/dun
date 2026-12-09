package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// copyCheckout copies this checkout's module into dst: the files
// `git ls-files --cached --others --exclude-standard` lists at the module
// root (tracked, and untracked but not ignored, so a copy tests the tree
// under test, edits included). For a test that needs the tree somewhere of
// its own: a fixture repository (twotrees_test.go), a build with one
// constant changed (acp_crossbuild_test.go).
//
// Listing is a read of the real repository, never a write
// (GIT_OPTIONAL_LOCKS=0 keeps even the index refresh off), so it works
// where .git is read-only. .git is never copied, whatever it is: in a
// linked worktree it is a FILE naming the real gitdir, and copied, it makes
// the copy the real repository (fleet-ops 3a32161: its fixture commits
// landed on the real branch).
func copyCheckout(t *testing.T, dst string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("no git on PATH to list the checkout: %v", err)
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
	ls.Env = append(noGitEnv(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	ls.Stderr = &stderr
	list, err := ls.Output()
	if err != nil {
		t.Fatalf("git ls-files in %s: %v\n%s", root, err, stderr.Bytes())
	}
	n := 0
	for _, rel := range strings.Split(string(list), "\x00") {
		if rel == "" || hasGitPart(rel) {
			continue
		}
		if copyEntry(t, filepath.Join(root, rel), filepath.Join(dst, rel)) {
			n++
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "go.mod")); err != nil || n < 100 {
		t.Fatalf("the copy of the checkout has %d files and go.mod: %v", n, err)
	}
}

// noGitEnv is the environment without a GIT_* variable: a GIT_DIR or
// GIT_INDEX_FILE from a hook that runs the tests would aim git at the real
// repository.
func noGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

// hasGitPart says a path has a .git component: never copied.
func hasGitPart(rel string) bool {
	for _, p := range strings.Split(filepath.ToSlash(rel), "/") {
		if p == ".git" {
			return true
		}
	}
	return false
}

// copyEntry copies one listed file, a symlink as a symlink, keeping the
// executable bit. A path listed but gone (deleted, not yet staged) or a
// directory (a nested repository) is skipped: false.
func copyEntry(t *testing.T, src, dst string) bool {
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
