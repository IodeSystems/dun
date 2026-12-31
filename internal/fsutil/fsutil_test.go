package fsutil

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A held lock is waited for until ctx ends, then given up; released, it is
// taken.
func TestLockFileContext(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	unlock, err := LockFile(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond) // testlint:timer the deadline LockFileContext must honour is what is tested
	defer cancel()
	if _, err := LockFileContext(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("held: %v", err)
	}
	unlock()
	un2, err := LockFileContext(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	un2()
}

// A path through a symlink, existing or not, is spelled with the link
// resolved.
func TestCanonResolvesSymlinks(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(real, "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(real, "link")
	if err := os.Symlink(filepath.Join(real, "repo"), link); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		link:                                filepath.Join(real, "repo"),
		link + "/":                          filepath.Join(real, "repo"),
		filepath.Join(link, "gone", "x.go"): filepath.Join(real, "repo", "gone", "x.go"),
		filepath.Join(real, "repo", "..", "repo"): filepath.Join(real, "repo"),
	} {
		if got := Canon(in); got != want {
			t.Errorf("Canon(%q) = %q, want %q", in, got, want)
		}
	}
}

// A tree moves across filesystems (EXDEV) whole: files, modes, a symlink;
// the source is gone. /dev/shm (tmpfs) stands for the other disk.
func TestMoveAcrossFilesystems(t *testing.T) {
	src, err := os.MkdirTemp("/dev/shm", "dun-move-*")
	if err != nil {
		t.Skipf("no /dev/shm: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(src) })
	dst := filepath.Join(t.TempDir(), "moved")
	var a, b syscall.Stat_t
	if syscall.Stat(src, &a) != nil || syscall.Stat(filepath.Dir(dst), &b) != nil || a.Dev == b.Dev {
		t.Skip("/dev/shm and the temp dir are on one filesystem: no EXDEV to test")
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("skill"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../SKILL.md", filepath.Join(src, "sub", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, dst); !errors.Is(err, syscall.EXDEV) {
		t.Fatalf("a plain rename: %v, want EXDEV", err)
	}
	if err := Move(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source left: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "sub", "link")); err != nil || string(b) != "skill" {
		t.Fatalf("through the link: %q %v", b, err)
	}
	for p, want := range map[string]os.FileMode{"SKILL.md": 0o600, "sub": 0o750 | os.ModeDir, "sub/run.sh": 0o755} {
		st, err := os.Stat(filepath.Join(dst, p))
		if err != nil || st.Mode() != want {
			t.Errorf("%s: %v %v, want %v", p, st.Mode(), err, want)
		}
	}
	left, _ := os.ReadDir(filepath.Dir(dst))
	if len(left) != 1 {
		t.Errorf("staging left beside dst: %v", left)
	}
}
