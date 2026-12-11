package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/project"
)

// list shows every registered project with its id and path, and marks
// missing paths as moved.
func TestProjects_List(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	// Register two projects.
	ws1 := t.TempDir()
	ws2 := t.TempDir()
	if _, err := project.Ensure(ws1); err != nil {
		t.Fatal(err)
	}
	if _, err := project.Ensure(ws2); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if rc := projectsCmd(nil, &out, &bytes.Buffer{}); rc != 0 {
		t.Fatalf("projectsCmd: %d", rc)
	}
	got := out.String()
	entries, _ := project.List()
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	for _, e := range entries {
		if !strings.Contains(got, e.ID) {
			t.Errorf("output missing id %q:\n%s", e.ID, got)
		}
		if !strings.Contains(got, e.Source) {
			t.Errorf("output missing path %q:\n%s", e.Source, got)
		}
	}
}

// list marks a project whose path no longer exists.
func TestProjects_List_Moved(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	p, err := project.Ensure(ws)
	if err != nil {
		t.Fatal(err)
	}
	// Remove the directory to simulate a move.
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if rc := projectsCmd(nil, &out, &bytes.Buffer{}); rc != 0 {
		t.Fatalf("projectsCmd: %d", rc)
	}
	got := out.String()
	if !strings.Contains(got, p.ID) {
		t.Fatalf("output missing id %q:\n%s", p.ID, got)
	}
	if !strings.Contains(got, "(moved)") {
		t.Errorf("expected (moved) marker:\n%s", got)
	}
}

// forget removes the registry entry; sessions and memory are left in place.
func TestProjects_Forget(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	p, err := project.Ensure(ws)
	if err != nil {
		t.Fatal(err)
	}
	// Create a session file and a memory file to verify they survive.
	sessDir := project.SessionDir(p.ID)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "s1.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Memory lives under $DUN_HOME/projects/<id>/
	memDir := filepath.Join(t.TempDir(), "projects", p.ID)
	_ = memDir // project state dir already created by Ensure

	var out, errb bytes.Buffer
	if rc := projectsCmd([]string{"forget", p.ID}, &out, &errb); rc != 0 {
		t.Fatalf("forget: %d %s", rc, errb.String())
	}
	// Registry entry is gone.
	if e := project.Find(p.ID); e != nil {
		t.Fatalf("entry still in registry after forget: %+v", e)
	}
	// Session file is still there.
	if _, err := os.Stat(filepath.Join(sessDir, "s1.jsonl")); err != nil {
		t.Errorf("session file removed by forget: %v", err)
	}
	// State directory is still there.
	if _, err := os.Stat(p.StateDir); err != nil {
		t.Errorf("state dir removed by forget: %v", err)
	}
}

// forget with an unknown id is an error.
func TestProjects_Forget_Unknown(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	var out, errb bytes.Buffer
	if rc := projectsCmd([]string{"forget", "no-such-id"}, &out, &errb); rc == 0 {
		t.Fatal("want non-zero exit for unknown id")
	}
}

// re-point moves an entry to a new path; sessions and memory follow.
func TestProjects_Repoint(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws1 := t.TempDir()
	p, err := project.Ensure(ws1)
	if err != nil {
		t.Fatal(err)
	}
	// Create a session file.
	sessDir := project.SessionDir(p.ID)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "s1.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Move to a new path.
	ws2 := t.TempDir()
	var out, errb bytes.Buffer
	if rc := projectsCmd([]string{"re-point", p.ID, ws2}, &out, &errb); rc != 0 {
		t.Fatalf("re-point: %d %s", rc, errb.String())
	}
	// The entry now points to ws2.
	e := project.Find(p.ID)
	if e == nil {
		t.Fatal("entry gone after re-point")
	}
	if e.Source != project.RealPath(ws2) {
		t.Fatalf("source = %q, want %q", e.Source, project.RealPath(ws2))
	}
	// Session file is still there (keyed by id, not path).
	if _, err := os.Stat(filepath.Join(sessDir, "s1.jsonl")); err != nil {
		t.Errorf("session file lost after re-point: %v", err)
	}
}

// re-point to a path already registered to a different id is refused.
func TestProjects_Repoint_Conflict(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws1 := t.TempDir()
	ws2 := t.TempDir()
	p1, err := project.Ensure(ws1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.Ensure(ws2); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if rc := projectsCmd([]string{"re-point", p1.ID, ws2}, &out, &errb); rc == 0 {
		t.Fatal("want non-zero exit for path conflict")
	}
	if !strings.Contains(errb.String(), "already registered") {
		t.Errorf("want 'already registered' in %q", errb.String())
	}
}

// A moved repo is recovered: re-point the old id to the new path and its
// sessions and memory are the ones it had before the move.
func TestProjects_MovedRepoRecovered(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws1 := t.TempDir()
	p, err := project.Ensure(ws1)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate sessions and memory.
	sessDir := project.SessionDir(p.ID)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessFile := filepath.Join(sessDir, "old-session.jsonl")
	if err := os.WriteFile(sessFile, []byte(`{"msg":"hello"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	memFile := filepath.Join(p.StateDir, "dun.local.json")
	if err := os.WriteFile(memFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The checkout moves (old path disappears).
	if err := os.RemoveAll(ws1); err != nil {
		t.Fatal(err)
	}
	// List should mark it moved.
	var out bytes.Buffer
	if rc := projectsCmd(nil, &out, &bytes.Buffer{}); rc != 0 {
		t.Fatalf("list: %d", rc)
	}
	if !strings.Contains(out.String(), "(moved)") {
		t.Fatalf("expected (moved) in:\n%s", out.String())
	}
	// Re-point to the new path.
	ws2 := t.TempDir()
	errb := &bytes.Buffer{}
	if rc := projectsCmd([]string{"re-point", p.ID, ws2}, &out, errb); rc != 0 {
		t.Fatalf("re-point: %d %s", rc, errb.String())
	}
	// Sessions are the same ones.
	data, err := os.ReadFile(sessFile)
	if err != nil {
		t.Fatalf("session file lost: %v", err)
	}
	if !strings.Contains(string(data), "hello") {
		t.Errorf("session content changed: %q", data)
	}
	// Memory is the same.
	if _, err := os.Stat(memFile); err != nil {
		t.Errorf("memory file lost: %v", err)
	}
	// The registry now points to ws2.
	e := project.Find(p.ID)
	if e == nil {
		t.Fatal("entry gone")
	}
	if e.Source != project.RealPath(ws2) {
		t.Fatalf("source = %q, want %q", e.Source, project.RealPath(ws2))
	}
}

// help text is printed.
func TestProjects_Help(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	var out bytes.Buffer
	if rc := projectsCmd([]string{"help"}, &out, &bytes.Buffer{}); rc != 0 {
		t.Fatalf("help: %d", rc)
	}
	if !strings.Contains(out.String(), "forget") || !strings.Contains(out.String(), "re-point") {
		t.Errorf("help missing subcommands:\n%s", out.String())
	}
}

func setDund(t *testing.T, pid int, up bool) {
	t.Helper()
	prev := dundRunning
	dundRunning = func() (int, bool) { return pid, up }
	t.Cleanup(func() { dundRunning = prev })
}

// A moved directory: list --orphaned finds its project, relink gives it
// back, and a running dund refuses the relink.
func TestProject_OrphanedAndRelink(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	if err := os.Mkdir(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := project.Ensure(ws)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(base, "moved")
	if err := os.Rename(ws, moved); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if rc := projectsCmd([]string{"list", "--orphaned"}, &out, &errb); rc != 0 || !strings.Contains(out.String(), p.ID+"  "+project.RealPath(base)+"/ws  (path gone)") {
		t.Fatalf("list --orphaned: %d\n%s%s", rc, out.String(), errb.String())
	}

	setDund(t, 4242, true)
	if rc := projectsCmd([]string{"relink", p.ID, moved}, &out, &errb); rc == 0 || !strings.Contains(errb.String(), "dund is running (pid 4242)") {
		t.Fatalf("relink with dund up: %d %s", rc, errb.String())
	}
	setDund(t, 0, false)
	if rc := projectsCmd([]string{"relink", p.ID, moved}, &out, &errb); rc != 0 {
		t.Fatalf("relink: %d %s", rc, errb.String())
	}
	if r := project.Resolve(moved); r == nil || r.ID != p.ID {
		t.Fatalf("Resolve(moved) = %+v", r)
	}
	out.Reset()
	projectsCmd([]string{"list", "--orphaned"}, &out, &errb)
	if !strings.Contains(out.String(), "no orphaned projects") {
		t.Errorf("after relink:\n%s", out.String())
	}
}

// A moved clone that already started a session under a newer id: relink
// --merge takes the old id's files into the new one instead of refusing.
func TestProject_RelinkMergeFlag(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	setDund(t, 0, false)

	dirA, dirB := t.TempDir(), t.TempDir()
	pa, err := project.Ensure(dirA)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := project.Ensure(dirB)
	if err != nil {
		t.Fatal(err)
	}
	if pa.ID == pb.ID {
		t.Fatalf("two unrelated dirs share id %s", pa.ID)
	}

	// The target id holds state of its own — including a session named the
	// same as the source's, so the merge has a collision to report — and the
	// source holds two files of its own to move.
	plant := func(id string, store int, name, body string) {
		dir := project.Stores(id)[store]
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plant(pa.ID, 1, "f", "old-sessions")  // collides with the target's
	plant(pa.ID, 2, "notes.jsonl", "old") // moves: the target has no such name
	plant(pb.ID, 1, "f", "target-sessions")
	plant(pb.ID, 2, "seed", "target")

	// Without --merge the same relink is refused, as it always was.
	var out, errb bytes.Buffer
	if rc := projectsCmd([]string{"relink", pa.ID, pb.ID}, &out, &errb); rc == 0 || !strings.Contains(errb.String(), "holds state of its own") {
		t.Fatalf("relink without --merge: %d %s%s", rc, out.String(), errb.String())
	}

	out.Reset()
	errb.Reset()
	if rc := projectsCmd([]string{"relink", pa.ID, pb.ID, "--merge"}, &out, &errb); rc != 0 {
		t.Fatalf("relink --merge: %d %s%s", rc, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "relinked "+pa.ID+" → "+pb.ID) {
		t.Fatalf("output:\n%s", out.String())
	}
	// The collision is said, not swallowed, and the source's other file moved.
	if !strings.Contains(out.String(), "kept in the source store") {
		t.Fatalf("output does not report the collision:\n%s", out.String())
	}
	// Neither side overwrote the other: each kept its own "f".
	if b, err := os.ReadFile(filepath.Join(project.Stores(pa.ID)[1], "f")); err != nil || string(b) != "old-sessions" {
		t.Fatalf("source's colliding file: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(project.Stores(pb.ID)[1], "f")); err != nil || string(b) != "target-sessions" {
		t.Fatalf("target's file, overwritten: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(project.Stores(pb.ID)[2], "notes.jsonl")); err != nil || string(b) != "old" {
		t.Fatalf("moved file: %q %v", b, err)
	}
	if r := project.Resolve(dirA); r == nil || r.ID != pb.ID {
		t.Fatalf("dirA resolves to %+v, want %s", r, pb.ID)
	}
	if r := project.Resolve(dirB); r == nil || r.ID != pb.ID {
		t.Fatalf("dirB resolves to %+v, want %s", r, pb.ID)
	}

	// A fourth argument that is not --merge is a usage error, not a relink.
	out.Reset()
	errb.Reset()
	if rc := projectsCmd([]string{"relink", pa.ID, pb.ID, "--frobnicate"}, &out, &errb); rc != 2 {
		t.Fatalf("bad flag: rc=%d %s%s", rc, out.String(), errb.String())
	}
	// The help shown with the error is the one that gained the --merge line.
	if !strings.Contains(errb.String(), "--merge") {
		t.Errorf("usage does not mention --merge:\n%s", errb.String())
	}
}

// group, groups and group --clear.
func TestProject_GroupCommands(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	a, b := t.TempDir(), t.TempDir()
	pa, err := project.Ensure(a)
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	for _, d := range []string{a, b} {
		if rc := projectsCmd([]string{"group", d, "shared"}, &out, &errb); rc != 0 {
			t.Fatalf("group %s: %d %s", d, rc, errb.String())
		}
	}
	if pb, _ := project.Ensure(b); pb.ID != pa.ID {
		t.Fatalf("b is %s, want the group's %s", pb.ID, pa.ID)
	}
	out.Reset()
	projectsCmd([]string{"groups"}, &out, &errb)
	if got := out.String(); !strings.Contains(got, "shared  "+pa.ID) || !strings.Contains(got, project.RealPath(b)) {
		t.Fatalf("groups:\n%s", got)
	}
	if rc := projectsCmd([]string{"group", b, "--clear"}, &out, &errb); rc != 0 {
		t.Fatalf("--clear: %d %s", rc, errb.String())
	}
	if pb, _ := project.Ensure(b); pb.ID == pa.ID {
		t.Fatal("b is still in the group")
	}
}
