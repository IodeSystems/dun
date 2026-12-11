package project

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fillStores puts a file in every store of id and returns their paths.
func fillStores(t *testing.T, id string) []string {
	t.Helper()
	var files []string
	for _, d := range Stores(id) {
		f := filepath.Join(d, "f")
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(id), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

func plainDir(t *testing.T, base, name string) string {
	t.Helper()
	d := filepath.Join(base, name)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	return RealPath(d)
}

// A moved plain directory is given its state back by its old path; a new
// id minted at the new path in the meantime, still empty, is given up. One
// that holds state is not merged.
func TestRelink_ToDirectory(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	old := plainDir(t, base, "old")
	p, err := Ensure(old)
	if err != nil {
		t.Fatal(err)
	}
	fillStores(t, p.ID)
	moved := filepath.Join(base, "moved")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	fresh, err := Ensure(moved) // a session there before the relink
	if err != nil || fresh.ID == p.ID {
		t.Fatalf("Ensure(moved) = %+v %v", fresh, err)
	}
	if os, _ := Orphans(); len(os) != 1 || os[0].ID != p.ID || os[0].Source != old {
		t.Fatalf("Orphans = %+v, want %s at %s", os, p.ID, old)
	}

	res, err := Relink(old, moved)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != p.ID || res.Dropped != fresh.ID {
		t.Errorf("result %+v", res)
	}
	if r := Resolve(moved); r == nil || r.ID != p.ID || r.OverlayDir != "" {
		t.Fatalf("Resolve(moved) = %+v, want %s", r, p.ID)
	}
	if exists(fresh.StateDir) || Find(fresh.ID) != nil {
		t.Error("the empty id is still there")
	}
	if os, _ := Orphans(); len(os) != 0 {
		t.Errorf("Orphans after relink = %+v", os)
	}

	// A target with state of its own is refused, and nothing changes.
	other := plainDir(t, base, "other")
	q, _ := Ensure(other)
	putState(t, q.ID)
	if _, err := Relink(p.ID, other); err == nil || !strings.Contains(err.Error(), "not merged") {
		t.Fatalf("Relink onto state = %v", err)
	}
	if r := Resolve(other); r == nil || r.ID != q.ID {
		t.Fatalf("a refused relink changed %s: %+v", other, r)
	}
}

// To an id, every store is renamed and the registry follows.
func TestRelink_ToIDMovesEveryStore(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := plainDir(t, t.TempDir(), "app")
	p, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	fillStores(t, p.ID)
	res, err := Relink(dir, "app-renamed")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != len(Stores(p.ID)) {
		t.Errorf("moved %v", res.Moved)
	}
	for i, d := range Stores("app-renamed") {
		if b, err := os.ReadFile(filepath.Join(d, "f")); err != nil || string(b) != p.ID {
			t.Errorf("store %d not moved: %v", i, err)
		}
		if exists(Stores(p.ID)[i]) {
			t.Errorf("store %d left at the old id", i)
		}
	}
	if r := Resolve(dir); r == nil || r.ID != "app-renamed" {
		t.Fatalf("Resolve = %+v", r)
	}
	if exists(journalFile()) {
		t.Error("journal left behind")
	}
	q, _ := Ensure(plainDir(t, t.TempDir(), "q"))
	putState(t, q.ID)
	if _, err := Relink("app-renamed", q.ID); err == nil {
		t.Error("relink onto an id with state must be refused")
	}
}

// A relink a crash cut short — journal written, one store renamed — is
// finished by the next dun to take the registry lock.
func TestRelink_CrashIsFinishedByTheNextEnsure(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := plainDir(t, t.TempDir(), "app")
	p, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	fillStores(t, p.ID)
	b, _ := json.Marshal(journal{From: p.ID, To: "app-new"})
	if err := os.WriteFile(journalFile(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(Stores(p.ID)[1], Stores("app-new")[1]); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	got, err := Ensure(dir)
	if err != nil || got.ID != "app-new" {
		t.Fatalf("Ensure = %+v %v, want app-new", got, err)
	}
	for i, d := range Stores("app-new") {
		if !exists(filepath.Join(d, "f")) || exists(Stores(p.ID)[i]) {
			t.Errorf("store %d not finished", i)
		}
	}
	if exists(journalFile()) || !strings.Contains(logs.String(), "finished an interrupted relink") {
		t.Errorf("journal %v, log %q", exists(journalFile()), logs)
	}
}

// writeSessionMeta puts a session meta sidecar under id's sessions store,
// verbatim, and returns its path.
func writeSessionMeta(t *testing.T, id, sess, body string) string {
	t.Helper()
	dir := filepath.Join(dunHome(), "sessions", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sess+".meta.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// An id relink moves the sessions with it, and a meta's worktreePath is
// rewritten to the new id's prefix — the branch and everything else in the
// meta stay as they were. A legacy in-repo worktree path and a meta with no
// worktreePath are left untouched. A relink a crash cut short is finished
// the same way. A relink to a directory moves no files and leaves every
// meta byte-identical.
func TestRelink_RewritesMovedSessionWorktreePaths(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := plainDir(t, t.TempDir(), "app")
	p, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	fillStores(t, p.ID)
	moved := fmt.Sprintf(`{"worktreePath":%q,"branch":"feat/x","lean":true}`,
		filepath.Join(dunHome(), "projects", p.ID, "worktrees", "w1"))
	legacy := `{"worktreePath":"/repo/.dun/worktrees/w2","branch":"main"}`
	bare := `{"branch":"other"}`
	writeSessionMeta(t, p.ID, "s1", moved)
	writeSessionMeta(t, p.ID, "s2", legacy)
	writeSessionMeta(t, p.ID, "s3", bare)

	res, err := Relink(dir, "app-renamed")
	if err != nil {
		t.Fatal(err)
	}
	if res.From != p.ID {
		t.Fatalf("result %+v", res)
	}
	// The sessions store moved with the rename, so the metas are read
	// from the new id's directory.
	movedPath := filepath.Join(dunHome(), "sessions", "app-renamed", "s1.meta.json")
	legacyPath := filepath.Join(dunHome(), "sessions", "app-renamed", "s2.meta.json")
	barePath := filepath.Join(dunHome(), "sessions", "app-renamed", "s3.meta.json")
	b, err := os.ReadFile(movedPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		WorktreePath string `json:"worktreePath"`
		Branch       string `json:"branch"`
		Lean         bool   `json:"lean"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatalf("meta %s: %v", b, err)
	}
	if want := filepath.Join(dunHome(), "projects", "app-renamed", "worktrees", "w1"); meta.WorktreePath != want {
		t.Errorf("worktreePath = %q, want %q", meta.WorktreePath, want)
	}
	if meta.Branch != "feat/x" || !meta.Lean {
		t.Errorf("meta %+v lost what it carried", meta)
	}
	for path, want := range map[string]string{legacyPath: legacy, barePath: bare} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%s = %q (%v), want it untouched: %q", path, b, err, want)
		}
	}

	// A crash leaves the journal after the sessions store already moved;
	// the next Ensure finishes the relink and rewrites the metas too.
	t.Run("journal replay", func(t *testing.T) {
		t.Setenv("DUN_HOME", t.TempDir())
		d := plainDir(t, t.TempDir(), "app")
		q, err := Ensure(d)
		if err != nil {
			t.Fatal(err)
		}
		fillStores(t, q.ID)
		writeSessionMeta(t, q.ID, "s1", fmt.Sprintf(`{"worktreePath":%q}`,
			filepath.Join(dunHome(), "projects", q.ID, "worktrees", "w1")))
		mp := filepath.Join(dunHome(), "sessions", "cut-short", "s1.meta.json")
		j, _ := json.Marshal(journal{From: q.ID, To: "cut-short"})
		if err := os.WriteFile(journalFile(), j, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(idDir("sessions", q.ID), idDir("sessions", "cut-short")); err != nil {
			t.Fatal(err)
		}
		if _, err := Ensure(d); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(mp)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(dunHome(), "projects", "cut-short", "worktrees"); !strings.Contains(string(b), want) {
			t.Errorf("replayed relink did not rewrite the meta: %s", b)
		}
	})

	// To a directory, nothing moves: every meta stays byte-identical.
	t.Run("to a directory", func(t *testing.T) {
		t.Setenv("DUN_HOME", t.TempDir())
		base := t.TempDir()
		old := plainDir(t, base, "old")
		r, err := Ensure(old)
		if err != nil {
			t.Fatal(err)
		}
		fillStores(t, r.ID)
		body := fmt.Sprintf(`{"worktreePath":%q}`,
			filepath.Join(dunHome(), "projects", r.ID, "worktrees", "w1"))
		mp := writeSessionMeta(t, r.ID, "s1", body)
		other := plainDir(t, base, "fresh")
		if _, err := Ensure(other); err != nil {
			t.Fatal(err)
		}
		movedTo := filepath.Join(base, "moved")
		if err := os.Rename(old, movedTo); err != nil {
			t.Fatal(err)
		}
		if _, err := Relink(old, movedTo); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(mp); err != nil || string(b) != body {
			t.Errorf("meta after a relink to a directory = %q (%v), want it byte-identical: %q", b, err, body)
		}
	})
}

// putFile writes body to path, creating the directories above it.
func putFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// mergeSetup is the stranded user: a project whose directory moved, and a
// clone at the new path where an older dun minted a new id and started a
// session. The source's every store holds a file named "f"; the target id
// holds state — a sessions file named "f" that collides, and a memory file
// that collides with nothing. Returns the source directory and its id.
func mergeSetup(t *testing.T) (string, string) {
	t.Helper()
	dir := plainDir(t, t.TempDir(), "app")
	p, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	fillStores(t, p.ID)
	putFile(t, filepath.Join(idDir("sessions", "target-id"), "f"), "target")
	putFile(t, filepath.Join(idDir("memory", "target-id"), "s1.jsonl"), `{"target":true}`)
	return dir, p.ID
}

// Merging onto an id that holds state: the source's non-colliding files
// move into the target, a file the target already has by name stays in the
// source and is reported, and the registry resolves the old directory to
// the target id. Without the merge the same relink is still refused with
// the old message. A journal left mid-merge is finished by the next
// Ensure.
func TestRelink_MergeMovesNonCollidingFiles(t *testing.T) {
	const target = "target-id"

	t.Run("merge", func(t *testing.T) {
		t.Setenv("DUN_HOME", t.TempDir())
		dir, id := mergeSetup(t)

		res, err := RelinkMerge(dir, target)
		if err != nil {
			t.Fatal(err)
		}
		if res.From != id || res.To != target {
			t.Fatalf("result %+v", res)
		}
		// The collision: the source's sessions "f" stays where it was,
		// reported, and the target's own "f" is untouched.
		src := filepath.Join(idDir("sessions", id), "f")
		if !exists(src) {
			t.Errorf("the colliding file left the source store")
		}
		if len(res.Collisions) != 1 || res.Collisions[0] != src {
			t.Fatalf("Collisions = %v, want [%s]", res.Collisions, src)
		}
		if b, err := os.ReadFile(filepath.Join(idDir("sessions", target), "f")); err != nil || string(b) != "target" {
			t.Errorf("the target's colliding file changed: %q (%v)", b, err)
		}
		// The non-colliding files moved: the target's memory holds its
		// own s1.jsonl plus the source's f; the source's memory store,
		// having given up every file, is gone.
		if b, err := os.ReadFile(filepath.Join(idDir("memory", target), "s1.jsonl")); err != nil || string(b) != `{"target":true}` {
			t.Errorf("the target's own memory changed: %q (%v)", b, err)
		}
		if b, err := os.ReadFile(filepath.Join(idDir("memory", target), "f")); err != nil || string(b) != id {
			t.Errorf("the source's memory f not moved: %q (%v)", b, err)
		}
		if exists(idDir("memory", id)) {
			t.Error("the source's memory store stayed on disk")
		}
		for _, s := range []string{"projects", "strategies"} {
			if b, err := os.ReadFile(filepath.Join(idDir(s, target), "f")); err != nil || string(b) != id {
				t.Errorf("store %s not moved: %q (%v)", s, b, err)
			}
		}
		// The rag index's store moved too, and the source's sessions store
		// stayed on disk: the collision lives on in it.
		if b, err := os.ReadFile(filepath.Join(dunHome(), "dund", "rag", target, "f")); err != nil || string(b) != id {
			t.Errorf("store dund/rag not moved: %q (%v)", b, err)
		}
		if !exists(idDir("sessions", id)) {
			t.Error("the source's sessions store, holding the collision, was removed")
		}
		if len(res.Moved) != 4 {
			t.Errorf("Moved = %v, want the 4 non-colliding files", res.Moved)
		}
		// The registry: the old directory resolves to the target id.
		if r := Resolve(dir); r == nil || r.ID != target {
			t.Fatalf("Resolve = %+v, want %s", r, target)
		}
		if exists(journalFile()) {
			t.Error("journal left behind")
		}
	})

	t.Run("without the merge it is still refused", func(t *testing.T) {
		t.Setenv("DUN_HOME", t.TempDir())
		dir, id := mergeSetup(t)
		if _, err := Relink(dir, target); err == nil || !strings.Contains(err.Error(), "not merged") {
			t.Fatalf("Relink onto a state-holding id = %v", err)
		}
		if _, err := os.ReadFile(filepath.Join(idDir("memory", id), "f")); err != nil {
			t.Errorf("the refused relink moved files: %v", err)
		}
		if _, err := os.ReadFile(filepath.Join(idDir("sessions", target), "f")); err != nil {
			t.Errorf("the refused relink touched the target: %v", err)
		}
	})

	t.Run("a journal left mid-merge is finished by the next Ensure", func(t *testing.T) {
		t.Setenv("DUN_HOME", t.TempDir())
		dir, id := mergeSetup(t)
		j, _ := json.Marshal(journal{From: id, To: target, Merge: true})
		if err := os.WriteFile(journalFile(), j, 0o600); err != nil {
			t.Fatal(err)
		}
		// The crash happened after the memory store's file moved:
		// finish it as if the merge had been cut there.
		if err := os.Rename(filepath.Join(idDir("memory", id), "f"), filepath.Join(idDir("memory", target), "f")); err != nil {
			t.Fatal(err)
		}
		logs := captureLog(t)
		got, err := Ensure(dir)
		if err != nil || got.ID != target {
			t.Fatalf("Ensure = %+v %v, want %s", got, err, target)
		}
		// What the crash left is finished: the rest of the files moved,
		// the collision still collides and stays, and it is reported.
		for _, s := range []string{"projects", "strategies"} {
			if b, err := os.ReadFile(filepath.Join(idDir(s, target), "f")); err != nil || string(b) != id {
				t.Errorf("store %s not finished: %q (%v)", s, b, err)
			}
		}
		if b, err := os.ReadFile(filepath.Join(idDir("sessions", id), "f")); err != nil || string(b) != id {
			t.Errorf("the collision did not stay in the source: %q (%v)", b, err)
		}
		if !strings.Contains(logs.String(), "finished an interrupted merge") {
			t.Errorf("log %q does not say the merge was finished", logs)
		}
		if !strings.Contains(logs.String(), "kept in the source store") {
			t.Errorf("log %q does not report the collision", logs)
		}
		if exists(journalFile()) {
			t.Error("journal left behind")
		}
	})
}

// A repo relinked to its moved clone: the root commit now finds it there.
func TestRelink_RepoTakesItsKey(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	repo := newRepo(t, base, "app")
	writeRegistry(t, map[string]string{filepath.Join(base, "gone"): "app-aaaaaa"})
	putState(t, "app-aaaaaa")
	if _, err := Relink("app-aaaaaa", repo); err != nil {
		t.Fatal(err)
	}
	reg, _ := readRegistry()
	root := git(t, repo, "rev-list", "--max-parents=0", "HEAD")
	if reg.Keys[gitKey(root)] != "app-aaaaaa" || reg.Homes["app-aaaaaa"] != repo || len(reg.Projects) != 1 {
		t.Fatalf("registry %+v", reg)
	}
}
