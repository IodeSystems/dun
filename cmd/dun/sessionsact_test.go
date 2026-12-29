package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/proto"
)

// fakeAct is an actEnv over fixed rows and a dund that records what it is
// sent.
type fakeAct struct {
	*actEnv
	sent []string // "<type> <session>"
	ob   bytes.Buffer
	eb   bytes.Buffer
	// pruned is what PruneEngines answers: the ids it stops.
	pruned []string
}

func newFakeAct(t *testing.T, ws string, rows []sesslist.Row) *fakeAct {
	t.Helper()
	f := &fakeAct{}
	f.actEnv = &actEnv{ws: ws, now: sessionsNow, home: os.Getenv("DUN_HOME"), out: &f.ob, errw: &f.eb, in: strings.NewReader("")}
	f.rows = func() ([]sesslist.Row, bool) { return rows, true }
	f.call = func(session string, payload any) (proto.Event, error) {
		ev := proto.NewEvent(payload)
		f.sent = append(f.sent, strings.TrimSpace(ev.Type+" "+session))
		if p, ok := payload.(*proto.PruneEngines); ok {
			var out []proto.PrunedEngine
			for _, id := range p.IDs {
				if slices.Contains(f.pruned, id) {
					out = append(out, proto.PrunedEngine{ID: id})
				}
			}
			return proto.NewEvent(&proto.PrunedEngines{Engines: out, DryRun: p.DryRun}), nil
		}
		if _, ok := payload.(*proto.StopTree); ok {
			return proto.NewEvent(&proto.StopAllResult{Agents: []string{"c1", "g1"}, Failed: []string{"g1: job #2 has not exited yet"}}), nil
		}
		return proto.NewEvent(&proto.Ack{}), nil
	}
	return f
}

var actRows = []sesslist.Row{
	{ID: "20261201-100000", Workspace: "/w/a", Local: true, Status: "running", State: proto.SessionIdle, Last: "Which repos use the old API?"},
	{ID: "20261201-110000", Workspace: "/w/a", Local: true, Status: "running", State: proto.SessionBusy, Last: "fix the build"},
	{ID: "20261202-100000", Workspace: "/w/b", Status: "running", State: proto.SessionIdle, Last: "which branch is merged"},
	{ID: "20261203-100000", Workspace: "/w/b", Status: "saved", Last: "old notes"},
}

// A session is named by its id, a unique prefix or words of its title or
// last request; one that matches several lists them and exits 2.
func TestSessionOne_Selection(t *testing.T) {
	for _, tc := range []struct {
		sel, want string
		rc        int
	}{
		{"20261201-100000", "restart_engine 20261201-100000", 0},
		{"20261202", "restart_engine 20261202-100000", 0},
		{"old API", "restart_engine 20261201-100000", 0},
		{"Which", "", 2},   // two titles
		{"2026120", "", 2}, // a prefix of several
		{"nowhere", "", 2}, // none
	} {
		f := newFakeAct(t, "/w/a", actRows)
		rc := sessionOneCmd(tc.sel, "restart", f.actEnv)
		if rc != tc.rc {
			t.Errorf("%q: rc %d, want %d (%s)", tc.sel, rc, tc.rc, f.eb.String())
		}
		if tc.want != "" && !slices.Equal(f.sent, []string{tc.want}) {
			t.Errorf("%q: sent %v", tc.sel, f.sent)
		}
		if tc.rc == 2 && len(f.sent) != 0 {
			t.Errorf("%q: sent %v", tc.sel, f.sent)
		}
	}
	f := newFakeAct(t, "/w/a", actRows)
	_ = sessionOneCmd("Which", "restart", f.actEnv)
	if e := f.eb.String(); !strings.Contains(e, "2 sessions match") || !strings.Contains(e, "20261201-100000") || !strings.Contains(e, "20261202-100000") {
		t.Errorf("candidates not listed: %s", e)
	}
}

func TestSessionOne_Stop(t *testing.T) {
	f := newFakeAct(t, "/w/a", actRows)
	if rc := sessionOneCmd("20261201-1100", "stop", f.actEnv); rc != 0 || !slices.Equal(f.sent, []string{"stop_engine 20261201-110000"}) {
		t.Fatalf("rc %d sent %v", rc, f.sent)
	}
	f = newFakeAct(t, "/w/a", actRows)
	if rc := sessionOneCmd("20261203", "stop", f.actEnv); rc != 0 || len(f.sent) != 0 || !strings.Contains(f.ob.String(), "no engine") {
		t.Fatalf("a saved one: rc %d sent %v %s", rc, f.sent, f.ob.String())
	}
}

// stop with no selection refuses: it never stops the whole machine by
// accident.
func TestSessionsStop_NeedsASelection(t *testing.T) {
	f := newFakeAct(t, "/w/a", actRows)
	if rc := sessionsActCmd("stop", nil, f.actEnv); rc != 2 || len(f.sent) != 0 || !strings.Contains(f.eb.String(), "--idle") {
		t.Fatalf("rc %d sent %v: %s", rc, f.sent, f.eb.String())
	}
}

// --idle asks dund (which looks again) about the idle engines; --here
// stops this folder's, keeping a busy one unless named.
func TestSessionsStop_IdleAndHere(t *testing.T) {
	f := newFakeAct(t, "/w/a", actRows)
	f.pruned = []string{"20261202-100000"}
	if rc := sessionsActCmd("stop", []string{"--idle"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d: %s", rc, f.eb.String())
	}
	if !slices.Equal(f.sent, []string{"prune_engines"}) || !strings.Contains(f.ob.String(), "stopped 1 idle engine") {
		t.Fatalf("sent %v:\n%s", f.sent, f.ob.String())
	}
	f = newFakeAct(t, "/w/a", actRows)
	if rc := sessionsActCmd("stop", []string{"--here"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d", rc)
	}
	if !slices.Equal(f.sent, []string{"stop_engine 20261201-100000"}) || !strings.Contains(f.ob.String(), "kept 20261201-110000") {
		t.Fatalf("sent %v:\n%s", f.sent, f.ob.String())
	}
	f = newFakeAct(t, "/w/a", actRows)
	_ = sessionsActCmd("stop", []string{"--here", "--dry-run"}, f.actEnv)
	if len(f.sent) != 0 || !strings.Contains(f.ob.String(), "would stop") {
		t.Fatalf("a dry run sent %v:\n%s", f.sent, f.ob.String())
	}
}

// actWorkspace makes saved sessions with files, rows for them.
func actWorkspace(t *testing.T, ids ...string) (string, []sesslist.Row) {
	t.Helper()
	asks := map[string][]string{}
	for _, id := range ids {
		asks[id] = []string{"task " + id}
	}
	ws := sessionsWorkspace(t, asks, nil)
	var rows []sesslist.Row
	for _, id := range ids {
		rows = append(rows, sesslist.Row{ID: id, Workspace: ws, Local: true, Status: "saved", Last: "task " + id, LastActive: sessionsNow.Add(-60 * 24 * time.Hour)})
	}
	return ws, rows
}

// prune deletes the selected sessions' files after a y/N; off a terminal
// it needs --yes; a session with a question open is kept unless named.
func TestSessionsPrune(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	a, b, open := "20261001-100000", "20261001-110000", "20261001-120000"
	ws, rows := actWorkspace(t, a, b, open)
	if err := os.WriteFile(harness.PendingFile(harness.SessionFile(ws, open)), []byte(`{"call_id":"c1","ask_id":"a1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := func(id string) bool { return len(harness.SessionPaths(ws, id)) == 0 }

	f := newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("prune", nil, f.actEnv); rc != 1 || !strings.Contains(f.eb.String(), "--yes") || gone(a) {
		t.Fatalf("off a terminal without --yes: rc %d %s", rc, f.eb.String())
	}
	f = newFakeAct(t, ws, rows)
	f.tty, f.in = true, strings.NewReader("n\n")
	if rc := sessionsActCmd("prune", nil, f.actEnv); rc != 1 || gone(a) || !strings.Contains(f.ob.String(), "deletes 2 sessions; this cannot be undone") {
		t.Fatalf("answered no: rc %d\n%s", rc, f.ob.String())
	}
	f = newFakeAct(t, ws, rows)
	f.tty, f.in = true, strings.NewReader("y\n")
	if rc := sessionsActCmd("prune", nil, f.actEnv); rc != 0 {
		t.Fatalf("rc %d: %s", rc, f.eb.String())
	}
	if !gone(a) || !gone(b) || gone(open) {
		t.Fatalf("after yes: a %v b %v open %v\n%s", gone(a), gone(b), gone(open), f.ob.String())
	}
	if !strings.Contains(f.ob.String(), "kept "+open+": a question waits for your answer") || !slices.Contains(f.sent, "forget "+a) {
		t.Fatalf("out:\n%s\nsent %v", f.ob.String(), f.sent)
	}
	// Named, it goes, and the list says what is open.
	f = newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("prune", []string{open, "--yes"}, f.actEnv); rc != 0 || !gone(open) || !strings.Contains(f.ob.String(), "[open: a question waits") {
		t.Fatalf("named: rc %d\n%s%s", rc, f.ob.String(), f.eb.String())
	}
}

// The cascade: a prune or an archive of a session takes the sessions it
// started (SpawnedBy, every level), each before its parent, and the y/N
// lists them. A named tree's running engines are stopped after the y/N
// (stop-tree on the named one, then its own engine; until 2026-12-29 they
// were kept and nothing was archived). A child kept (its engine runs, not
// named) keeps its parent: dund's forget of the parent would take it.
func TestSessionsPrune_TakesItsChildren(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	root, kid, grand, other := "20261001-100000", "20261001-110000", "20261001-120000", "20261001-130000"
	ws, rows := actWorkspace(t, root, kid, grand, other)
	rows[1].SpawnedBy, rows[2].SpawnedBy = root, kid
	gone := func(id string) bool { return len(harness.SessionPaths(ws, id)) == 0 }

	f := newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("prune", []string{root, "--yes"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d: %s", rc, f.eb.String())
	}
	if !gone(root) || !gone(kid) || !gone(grand) || gone(other) {
		t.Fatalf("root %v kid %v grand %v other %v\n%s", gone(root), gone(kid), gone(grand), gone(other), f.ob.String())
	}
	if !strings.Contains(f.ob.String(), "deleted 3 sessions") || !strings.Contains(f.ob.String(), "[started by "+root+"]") {
		t.Fatalf("the list:\n%s", f.ob.String())
	}
	if want := []string{"forget " + grand, "forget " + kid, "forget " + root}; !slices.Equal(f.sent, want) {
		t.Fatalf("sent %v, want %v (children first)", f.sent, want)
	}

	ws, rows = actWorkspace(t, root, kid, grand)
	rows[0].Status, rows[0].State = "running", proto.SessionIdle
	rows[1].SpawnedBy, rows[1].Status, rows[1].State = root, "running", proto.SessionIdle
	rows[2].SpawnedBy, rows[2].Status, rows[2].State = kid, "running", proto.SessionBusy
	f = newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("archive", []string{root, "--dry-run"}, f.actEnv); rc != 0 || len(f.sent) != 0 ||
		!strings.Contains(f.ob.String(), "would stop 3 running engines, then archive 3 sessions") {
		t.Fatalf("dry run: rc %d sent %v\n%s", rc, f.sent, f.ob.String())
	}
	f = newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("archive", []string{root, "--yes"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d: %s", rc, f.eb.String())
	}
	if !gone(root) || !gone(kid) || !gone(grand) || !strings.Contains(f.ob.String(), "stopped 3 running engines") {
		t.Fatalf("running children:\n%s", f.ob.String())
	}
	if want := []string{"stop_tree " + root, "stop_engine " + root, "forget " + grand, "forget " + kid, "forget " + root}; !slices.Equal(f.sent, want) {
		t.Fatalf("sent %v, want %v (the tree stopped first)", f.sent, want)
	}

	// Not named (a prune by age): a running child is kept, and keeps its parent.
	ws, rows = actWorkspace(t, root, kid)
	rows[1].SpawnedBy, rows[1].Status = root, "running"
	f = newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("prune", []string{"--yes"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d: %s", rc, f.eb.String())
	}
	if gone(root) || gone(kid) || !strings.Contains(f.ob.String(), "kept "+root+": a session it started is kept") {
		t.Fatalf("a running child not named:\n%s", f.ob.String())
	}
}

// Recent sessions are not pruned without ids (--older 30d); an engine that
// runs is kept unless stop stops it first.
func TestSessionsPrune_AgeAndEngines(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	old, recent, live := "20261001-100000", "20261120-100000", "20261002-100000"
	ws, rows := actWorkspace(t, old, recent, live)
	rows[1].LastActive = sessionsNow.Add(-time.Hour)
	rows[2].Status, rows[2].State = "running", proto.SessionIdle
	f := newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("prune", []string{"--yes"}, f.actEnv); rc != 0 {
		t.Fatal(rc)
	}
	if len(harness.SessionPaths(ws, old)) != 0 || len(harness.SessionPaths(ws, recent)) == 0 || len(harness.SessionPaths(ws, live)) == 0 {
		t.Fatalf("old, recent, live:\n%s", f.ob.String())
	}
	f = newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("stop", []string{live, "--prune", "--yes"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d %s", rc, f.eb.String())
	}
	if !slices.Equal(f.sent, []string{"stop_engine " + live, "forget " + live}) || len(harness.SessionPaths(ws, live)) != 0 {
		t.Fatalf("stop --prune: sent %v\n%s", f.sent, f.ob.String())
	}
}

// archive moves a session under the archive; restore brings it back, file
// for file; dun prune deletes the archive.
func TestSessionsArchiveRestorePrune(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	id := "20261001-100000"
	ws, rows := actWorkspace(t, id)
	before := harness.SessionPaths(ws, id)
	f := newFakeAct(t, ws, rows)
	if rc := sessionsActCmd("archive", []string{"2026100", "--yes"}, f.actEnv); rc != 0 {
		t.Fatalf("rc %d %s", rc, f.eb.String())
	}
	if len(harness.SessionPaths(ws, id)) != 0 || !strings.Contains(f.ob.String(), "dun prune deletes the archive") {
		t.Fatalf("archived:\n%s", f.ob.String())
	}
	f = newFakeAct(t, ws, nil)
	if rc := sessionsActCmd("restore", []string{id[:9]}, f.actEnv); rc != 0 {
		t.Fatalf("restore rc %d %s", rc, f.eb.String())
	}
	if got := harness.SessionPaths(ws, id); !slices.Equal(got, before) {
		t.Fatalf("restored %v, was %v", got, before)
	}
	// Archive again, then dun prune: a dry run keeps it, --yes deletes it.
	f = newFakeAct(t, ws, rows)
	_ = sessionsActCmd("archive", []string{id, "--yes"}, f.actEnv)
	f = newFakeAct(t, ws, nil)
	if rc := pruneCmd([]string{"--dry-run"}, f.actEnv); rc != 0 || !strings.Contains(f.ob.String(), "1 session") {
		t.Fatalf("dry: %d\n%s", rc, f.ob.String())
	}
	f = newFakeAct(t, ws, nil)
	if rc := pruneCmd([]string{"--yes"}, f.actEnv); rc != 0 || !strings.Contains(f.ob.String(), "deleted 1 archived session, freed") {
		t.Fatalf("prune: %d\n%s%s", rc, f.ob.String(), f.eb.String())
	}
	if entries, _ := os.ReadDir(filepath.Join(home, "sessions-archive")); len(entries) != 0 {
		t.Fatalf("archive left: %v", entries)
	}
	if len(harness.SessionPaths(ws, id)) != 0 {
		t.Fatal("dun prune touched a session outside the archive")
	}
}

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{"30d": 30 * 24 * time.Hour, "12h": 12 * time.Hour, "90m": 90 * time.Minute} {
		if got, err := parseAge(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	if _, err := parseAge("soon"); err == nil {
		t.Error("soon parsed")
	}
}

// `dun session <sel> stop-tree`: one StopTree to dund for the session,
// stopped or not (its children may run); --json prints dund's answer.
func TestSessionStopTree(t *testing.T) {
	f := newFakeAct(t, "/w/a", actRows)
	if rc := sessionStopTreeCmd("20261203", nil, f.actEnv); rc != 0 || !slices.Equal(f.sent, []string{"stop_tree 20261203-100000"}) {
		t.Fatalf("rc %d sent %v (%s)", rc, f.sent, f.eb.String())
	}
	if got := f.ob.String(); !strings.Contains(got, "stopped 2 under 20261203-100000: c1, g1") || !strings.Contains(got, "not ended: g1: job #2") {
		t.Fatalf("said %q", got)
	}
	f = newFakeAct(t, "/w/a", actRows)
	if rc := sessionStopTreeCmd("20261203", []string{"--json"}, f.actEnv); rc != 0 || strings.TrimSpace(f.ob.String()) != `{"agents":["c1","g1"],"failed":["g1: job #2 has not exited yet"]}` {
		t.Fatalf("rc %d json %q", rc, f.ob.String())
	}
	if rc := sessionStopTreeCmd("20261203", []string{"--all"}, f.actEnv); rc != 2 {
		t.Fatalf("an unknown flag: rc %d", rc)
	}
}
