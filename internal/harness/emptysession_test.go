package harness

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newEmptySession writes what an engine leaves for a session dun acp
// started and nothing was asked in (measured 2026-12-11 against a real
// dund: dun acp, session/new, close).
func newEmptySession(t *testing.T, ws, id string) string {
	t.Helper()
	dir := RootDir(ws)
	file := SessionFile(ws, id)
	for p, body := range map[string]string{
		file:                                      "",
		MetaFile(ws, id):                          `{"profile":"default","lean":true}`,
		HarnessInfoFile(file):                     `{}`,
		TimingsPath(file):                         `{"scope":"startup"}` + "\n",
		filepath.Join(dir, id+".plan", "plan.md"): "<!-- One section per step -->\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func lsTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && p != dir {
			r, _ := filepath.Rel(dir, p)
			out = append(out, r)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// An empty session goes, exactly its files: another session's beside it
// and the directory's shared ones stay.
func TestRemoveUnaskedSession_RemovesExactlyItsFiles(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	dir := newEmptySession(t, ws, "20261211-100000")
	newEmptySession(t, ws, "20261211-100001")
	if err := os.MkdirAll(filepath.Join(dir, "bg"), 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveUnaskedSession(ws, "20261211-100000")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	want := []string{"20261211-100000.harness.json", "20261211-100000.jsonl", "20261211-100000.meta.json", "20261211-100000.plan", "20261211-100000.timings.jsonl"}
	if !slices.Equal(removed, want) {
		t.Fatalf("removed %v, want %v", removed, want)
	}
	left := lsTree(t, dir)
	wantLeft := []string{"20261211-100001.harness.json", "20261211-100001.jsonl", "20261211-100001.meta.json", "20261211-100001.plan", "20261211-100001.plan/plan.md", "20261211-100001.timings.jsonl", "bg"}
	if !slices.Equal(left, wantLeft) {
		t.Fatalf("left %v, want %v", left, wantLeft)
	}
}

// A session with a user message, in its transcript or an archive of it,
// is refused and keeps every file.
func TestRemoveUnaskedSession_RefusesAnAskedOne(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, f := range []string{"%s.jsonl", "%s.cleared.20261211.jsonl"} {
		ws := t.TempDir()
		id := "20261211-100000"
		dir := newEmptySession(t, ws, id)
		p := filepath.Join(dir, strings.ReplaceAll(f, "%s", id))
		if err := os.WriteFile(p, []byte(`{"Kind":"user","Content":"hi"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := lsTree(t, dir)
		if _, err := RemoveUnaskedSession(ws, id); !errors.Is(err, ErrSessionAsked) {
			t.Fatalf("%s: err %v, want ErrSessionAsked", f, err)
		}
		if after := lsTree(t, dir); !slices.Equal(before, after) {
			t.Fatalf("%s: files changed: %v → %v", f, before, after)
		}
	}
}

// A session with a worktree of its own is a person's to discard.
func TestRemoveUnaskedSession_RefusesAWorktree(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	dir := newEmptySession(t, ws, "20261211-100000")
	if err := SaveSessionMeta(ws, "20261211-100000", SessionMeta{WorktreePath: "/tmp/wt", Branch: "dun/x"}); err != nil {
		t.Fatal(err)
	}
	before := lsTree(t, dir)
	if _, err := RemoveUnaskedSession(ws, "20261211-100000"); err == nil {
		t.Fatal("removed a session with a worktree")
	}
	if after := lsTree(t, dir); !slices.Equal(before, after) {
		t.Fatalf("files changed: %v → %v", before, after)
	}
}
