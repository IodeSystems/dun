package project

import (
	"bytes"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo is a repo at base/name with one commit of its own: the message
// names the path, so two repos never share a root commit by accident.
func newRepo(t *testing.T, base, name string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "root of "+dir)
	return RealPath(dir)
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &b
}

// writeRegistry is an older dun's registry: path keys only.
func writeRegistry(t *testing.T, projects map[string]string) {
	t.Helper()
	if err := saveRegistry(&registry{Projects: projects}); err != nil {
		t.Fatal(err)
	}
}

func putState(t *testing.T, id string) {
	t.Helper()
	f := filepath.Join(dunHome(), "sessions", id, "s1.jsonl")
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A repo is found by its root commit, a plain directory by its path: the
// repo keeps its id when it moves, the plain directory does not.
func TestIdentity_RepoByRootCommitDirByPath(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	repo := newRepo(t, base, "app")
	plain := filepath.Join(base, "notes")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := Ensure(repo)
	if err != nil {
		t.Fatal(err)
	}
	q, err := Ensure(plain)
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := readRegistry()
	root := git(t, repo, "rev-list", "--max-parents=0", "HEAD")
	if reg.Keys[gitKey(root)] != p.ID {
		t.Fatalf("keys %v: want git:%s → %s", reg.Keys, root, p.ID)
	}
	if len(reg.Keys) != 1 || reg.Projects[RealPath(plain)] != q.ID {
		t.Fatalf("a plain directory is keyed by its path: %+v", reg)
	}

	moved := filepath.Join(base, "app-moved")
	if err := os.Rename(repo, moved); err != nil {
		t.Fatal(err)
	}
	rootCommits.Clear()
	if r := Resolve(moved); r == nil || r.ID != p.ID || r.Source != RealPath(moved) || r.OverlayDir != "" {
		t.Fatalf("Resolve(moved) = %+v, want %s at home", r, p.ID)
	}
	captureLog(t)
	got, err := Ensure(moved)
	if err != nil || got.ID != p.ID {
		t.Fatalf("Ensure(moved) = %+v %v, want %s", got, err, p.ID)
	}
	reg, _ = readRegistry()
	if _, still := reg.Projects[repo]; still || reg.Homes[p.ID] != RealPath(moved) {
		t.Errorf("the old home stays registered: %+v", reg)
	}
	if got.WorktreesDir() != filepath.Join(got.StateDir, "worktrees") {
		t.Errorf("the moved home's worktrees: %s", got.WorktreesDir())
	}

	movedPlain := filepath.Join(base, "notes-moved")
	if err := os.Rename(plain, movedPlain); err != nil {
		t.Fatal(err)
	}
	if Resolve(movedPlain) != nil {
		t.Error("a moved plain directory is a new one")
	}
}

// A registry from before keys: the first resolve adopts the path's id for
// the repo's key, says so once, and a second clone shares it with its own
// overlay and worktrees.
func TestIdentity_MigrationAdoptsPathIDOnce(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	repo := newRepo(t, base, "app")
	writeRegistry(t, map[string]string{repo: "app-abc123"})
	putState(t, "app-abc123")
	logs := captureLog(t)

	if r := Resolve(repo); r == nil || r.ID != "app-abc123" {
		t.Fatalf("Resolve = %+v, want the path's id", r)
	}
	if b, _ := os.ReadFile(registryFile()); strings.Contains(string(b), "git:") {
		t.Fatal("Resolve wrote the registry")
	}
	p, err := Ensure(repo)
	if err != nil || p.ID != "app-abc123" {
		t.Fatalf("Ensure = %+v %v", p, err)
	}
	if _, err := Ensure(repo); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), "is now found by its repo's root commit"); n != 1 {
		t.Fatalf("said %d times, want once:\n%s", n, logs)
	}

	clone := filepath.Join(base, "clone")
	git(t, base, "clone", "-q", repo, clone)
	clone = RealPath(clone)
	c, err := Ensure(clone)
	if err != nil || c.ID != p.ID {
		t.Fatalf("a clone resolves to %+v %v, want %s", c, err, p.ID)
	}
	if c.Source != repo || c.OverlayDir == "" || !strings.HasPrefix(c.WriteDir(), c.StateDir+"/overlays/") {
		t.Errorf("a second clone writes to its own overlay: %+v", c)
	}
	if c.WorktreesDir() == p.WorktreesDir() || !strings.HasPrefix(c.WorktreesDir(), c.OverlayDir) {
		t.Errorf("a second clone's worktrees: %s (home's %s)", c.WorktreesDir(), p.WorktreesDir())
	}
	if strings.Contains(logs.String(), "has state of its own") {
		t.Errorf("a clone with no state of its own warned:\n%s", logs)
	}
}

// Two clones an older dun registered apart, both with state: neither is
// merged into the other. The second keeps its own id and is told how to
// move it; once its state is gone it joins the repo's.
func TestIdentity_RefusesToMergeTwoStates(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	a := newRepo(t, base, "a")
	b := filepath.Join(base, "b")
	git(t, base, "clone", "-q", a, b)
	b = RealPath(b)
	writeRegistry(t, map[string]string{a: "a-111111", b: "b-222222"})
	putState(t, "a-111111")
	putState(t, "b-222222")
	logs := captureLog(t)

	if p, err := Ensure(a); err != nil || p.ID != "a-111111" {
		t.Fatalf("Ensure(a) = %+v %v", p, err)
	}
	q, err := Ensure(b)
	if err != nil || q.ID != "b-222222" || q.OverlayDir != "" {
		t.Fatalf("Ensure(b) = %+v %v, want its own b-222222 at home", q, err)
	}
	if !strings.Contains(logs.String(), "has state of its own under b-222222") || !strings.Contains(logs.String(), "dun project relink") {
		t.Fatalf("not said:\n%s", logs)
	}
	reg, _ := readRegistry()
	root := git(t, a, "rev-list", "--max-parents=0", "HEAD")
	if reg.Keys[gitKey(root)] != "a-111111" || reg.Projects[b] != "b-222222" {
		t.Fatalf("registry %+v", reg)
	}

	if err := os.RemoveAll(filepath.Join(dunHome(), "sessions", "b-222222")); err != nil {
		t.Fatal(err)
	}
	if q, err := Ensure(b); err != nil || q.ID != "a-111111" {
		t.Fatalf("with no state of its own b joins the repo's: %+v %v", q, err)
	}
}

// The pinned note is said once per registry, not once per process: a fresh
// registry load with the process-local map cleared stays silent about the
// same note, a situation whose note text changes is said once like any
// other, and a directory that is not pinned says nothing and writes no
// said-mark.
func TestIdentity_PinnedNoteSaidOncePerRegistry(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	a := newRepo(t, base, "a")
	b := filepath.Join(base, "b")
	git(t, base, "clone", "-q", a, b)
	b = RealPath(b)
	writeRegistry(t, map[string]string{a: "a-111111", b: "b-222222"})
	putState(t, "a-111111")
	putState(t, "b-222222")

	// The first load: a adopts the repo's key, then b keeps its own id over
	// the repo's and is told about it — once, and the telling is persisted.
	logs := captureLog(t)
	if p, err := Ensure(a); err != nil || p.ID != "a-111111" {
		t.Fatalf("Ensure(a) = %+v %v", p, err)
	}
	if q, err := Ensure(b); err != nil || q.ID != "b-222222" {
		t.Fatalf("Ensure(b) = %+v %v", q, err)
	}
	if n := strings.Count(logs.String(), "has state of its own under b-222222"); n != 1 {
		t.Fatalf("the pinned note was said %d times, want once:\n%s", n, logs)
	}
	reg, _ := readRegistry()
	var marked int
	for k := range reg.Said {
		if strings.Contains(k, "has state of its own under b-222222") {
			marked++
		}
	}
	if marked != 1 {
		t.Fatalf("said marks %v: want b's pinned note marked", reg.Said)
	}

	// A fresh process's worth of state — the in-process fast path cleared,
	// the registry reloaded from disk — stays silent about the same note.
	// Without the persisted mark this says the note again: the test fails.
	said.Clear()
	logs = captureLog(t)
	if _, err := Ensure(b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "has state of its own") {
		t.Fatalf("the pinned note was said again on a fresh load:\n%s", logs)
	}

	// The situation changes: b's own id is a different one, so the note's ids
	// change with it and the new note is said once — then never again.
	reg, _ = readRegistry()
	reg.Projects[b] = "b-333333"
	if err := saveRegistry(reg); err != nil {
		t.Fatal(err)
	}
	putState(t, "b-333333")
	said.Clear()
	logs = captureLog(t)
	if _, err := Ensure(b); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), "has state of its own under b-333333"); n != 1 {
		t.Fatalf("the changed note was said %d times, want once:\n%s", n, logs)
	}
	said.Clear()
	logs = captureLog(t)
	if _, err := Ensure(b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "has state of its own") {
		t.Fatalf("the changed note was said again on a fresh load:\n%s", logs)
	}

	// Absence: a directory whose own id and its key's id agree is not
	// pinned. It says nothing and writes no said-mark of its own.
	d := newRepo(t, base, "d")
	reg, _ = readRegistry()
	reg.Projects[d] = "d-444444"
	reg.Keys[gitKey(git(t, d, "rev-list", "--max-parents=0", "HEAD"))] = "d-444444"
	reg.Homes["d-444444"] = d
	if err := saveRegistry(reg); err != nil {
		t.Fatal(err)
	}
	said.Clear()
	logs = captureLog(t)
	if p, err := Ensure(d); err != nil || p.ID != "d-444444" {
		t.Fatalf("Ensure(d) = %+v %v", p, err)
	}
	if logs.String() != "" {
		t.Errorf("an unpinned directory said %q", logs)
	}
	reg, _ = readRegistry()
	for k := range reg.Said {
		if strings.Contains(k, "d-444444") {
			t.Errorf("an unpinned directory wrote a said-mark for %q", k)
		}
	}
}
