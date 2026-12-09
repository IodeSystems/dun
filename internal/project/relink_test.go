package project

import (
	"encoding/json"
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
