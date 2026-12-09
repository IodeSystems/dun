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
