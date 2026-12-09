package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The resolution order: a group, then the repo's root commit, then the path.
func TestGroup_ResolutionOrder(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	repo := newRepo(t, base, "app")
	plain := plainDir(t, base, "notes")
	byRepo, _ := Ensure(repo)
	byPath, _ := Ensure(plain)
	reg, _ := readRegistry()
	if r := reg.resolve(repo); r.key != gitKey(git(t, repo, "rev-list", "--max-parents=0", "HEAD")) || r.id != byRepo.ID {
		t.Fatalf("a repo: %+v", r)
	}
	if r := reg.resolve(plain); r.key != "" || r.id != byPath.ID {
		t.Fatalf("a plain dir: %+v", r)
	}

	// The plain directory starts group g: the group takes its project.
	msg, err := Assign(plain, "g")
	if err != nil || !strings.Contains(msg, "is project "+byPath.ID) {
		t.Fatalf("Assign = %q %v", msg, err)
	}
	// The repo joins it: the group wins over its root commit.
	putState(t, byRepo.ID)
	msg, err = Assign(repo, "g")
	if err != nil || !strings.Contains(msg, "stays under "+byRepo.ID+", not merged") {
		t.Fatalf("Assign = %q %v", msg, err)
	}
	for _, d := range []string{repo, plain, filepath.Join(repo, ".")} {
		if p, err := Ensure(d); err != nil || p.ID != byPath.ID {
			t.Fatalf("Ensure(%s) = %+v %v, want the group's %s", d, p, err, byPath.ID)
		}
	}
	gs, _ := Groups()
	if len(gs) != 1 || gs[0].ID != byPath.ID || len(gs[0].Dirs) != 2 {
		t.Fatalf("Groups = %+v", gs)
	}

	// Cleared, the repo is found by its root commit again.
	if _, err := Assign(repo, ""); err != nil {
		t.Fatal(err)
	}
	if p, _ := Ensure(repo); p.ID != byRepo.ID {
		t.Fatalf("after --clear: %s, want %s", p.ID, byRepo.ID)
	}
	if _, err := Assign(repo, ""); err == nil {
		t.Error("clearing a directory in no group should fail")
	}
	if _, err := Assign(repo, "Bad Name"); err == nil {
		t.Error("a name that is not a slug should fail")
	}
}

// A group assigned to a directory covers what is below it.
func TestGroup_CoversSubdirectories(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	parent := plainDir(t, base, "work")
	a := plainDir(t, parent, "a")
	b := newRepo(t, parent, "b")
	if _, err := Assign(parent, "work"); err != nil {
		t.Fatal(err)
	}
	pa, _ := Ensure(a)
	pb, _ := Ensure(b)
	if pa.ID != pb.ID || !strings.HasPrefix(pa.ID, "work-") {
		t.Fatalf("a %s, b %s: want one work-… project", pa.ID, pb.ID)
	}
}

// A group on a part of a repo is a project of its own: the repo keeps its
// id, and its path record is untouched.
func TestGroup_MonorepoPart(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	mono := newRepo(t, base, "mono")
	part := plainDir(t, mono, "svc")
	whole, _ := Ensure(mono)
	putState(t, whole.ID)
	if _, err := Assign(part, "svc"); err != nil {
		t.Fatal(err)
	}
	p, err := Ensure(part)
	if err != nil || p.ID == whole.ID || !strings.HasPrefix(p.ID, "svc-") {
		t.Fatalf("Ensure(part) = %+v %v", p, err)
	}
	if q, _ := Ensure(mono); q.ID != whole.ID {
		t.Fatalf("the repo became %s, want %s", q.ID, whole.ID)
	}
	reg, _ := readRegistry()
	if reg.Projects[mono] != whole.ID {
		t.Errorf("the repo's path record changed: %v", reg.Projects)
	}
	if _, err := os.Stat(p.StateDir); err != nil {
		t.Error(err)
	}
}
