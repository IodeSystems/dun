package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
)

func pickerModel(t *testing.T, sessions ...sesslist.Row) tuiModel {
	t.Helper()
	m := buildModel(2, 2)
	m.sessions = sessions
	m.picking = true
	return m
}

// A session id is a timestamp: it says when, never which. The picker leads with
// the opening ask because that is how a conversation is recognised.
func TestSessionPanel_ShowsWhatIdentifiesASession(t *testing.T) {
	m := pickerModel(t,
		sesslist.Row{ID: "20260730-153842", Local: true, Status: "running", LastActive: time.Now().Add(-2 * time.Hour), Last: "ship the fix"},
		sesslist.Row{ID: "20260729-195624", Local: true, Status: "saved", LastActive: time.Now().Add(-26 * time.Hour)},
		sesslist.Row{ID: "20260728-000000", Workspace: "/srv/elsewhere", Status: "stopped", LastActive: time.Now().Add(-50 * time.Hour), Last: "other ask"},
	)
	m.sessionID = "20260729-195624"
	panel := stripANSI(m.sessionPanel())
	for _, want := range []string{"this workspace", "other workspaces", "20260730-153842", "running", "2h ago", "ship the fix", "/srv/elsewhere", "stopped", "other ask", "(no request)"} {
		if !strings.Contains(panel, want) {
			t.Errorf("picker is missing %q:\n%s", want, panel)
		}
	}
	if strings.Index(panel, "this workspace") > strings.Index(panel, "other workspaces") {
		t.Errorf("local sessions must come first:\n%s", panel)
	}
}

func TestSessionPicker_Navigation(t *testing.T) {
	m := pickerModel(t,
		sesslist.Row{ID: "a"}, sesslist.Row{ID: "b"}, sesslist.Row{ID: "c"},
	)
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	nm, _ := m.Update(down)
	m = nm.(tuiModel)
	nm, _ = m.Update(down)
	m = nm.(tuiModel)
	if m.pickSel != 2 {
		t.Fatalf("↓↓ should select the third session, got %d", m.pickSel)
	}
	nm, _ = m.Update(down) // clamps
	m = nm.(tuiModel)
	if m.pickSel != 2 {
		t.Errorf("selection should clamp at the end, got %d", m.pickSel)
	}
	// esc leaves without switching.
	nm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = nm.(tuiModel)
	if m.picking || cmd != nil {
		t.Error("esc should close the picker without resuming anything")
	}
}

// Switching conversations must not splice two transcripts onto one screen.
func TestSwitchSession_ClearsTheScrollback(t *testing.T) {
	m := buildModel(5, 2)
	m.sessionID = "old"
	if len(m.convo) == 0 {
		t.Fatal("fixture has no scrollback")
	}
	cmd := m.switchSession("20260730-153842")
	if cmd == nil {
		t.Fatal("switching should spawn an engine on the new session")
	}
	if m.sessionID != "20260730-153842" {
		t.Errorf("session id not updated: %q", m.sessionID)
	}
	if m.skipHistory {
		t.Error("the new session's history is a NEW transcript — it must be replayed")
	}
	// Only the "resuming…" line survives; the previous conversation is gone.
	if txt := convoText(m); strings.Count(txt, "block ") > 0 {
		t.Errorf("previous session's scrollback carried over:\n%s", txt)
	}
	if !strings.Contains(convoText(m), "resuming session") {
		t.Errorf("the switch should be visible: %s", convoText(m))
	}
}

// Resuming the session you are already in reloads it: attached again from
// its start, the screen cleared for its replay (USER 2026-11-19: the way back
// when a reconnect left the screen without its conversation).
func TestSwitchSession_SameSessionReloads(t *testing.T) {
	m := buildModel(5, 2)
	m.sessionID = "same"
	var got TuiOpts
	var at resumeAt
	old := attachFn
	attachFn = func(o TuiOpts, after resumeAt) (*dunProc, error) {
		got, at = o, after
		return &dunProc{stdin: discardWC{}}, nil
	}
	t.Cleanup(func() { attachFn = old })
	cmd := m.switchSession("same")
	if cmd == nil {
		t.Fatal("resuming the current session should attach to it again")
	}
	if txt := convoText(m); strings.Count(txt, "block ") > 0 || !strings.Contains(txt, "reloading session same") {
		t.Errorf("screen not cleared for the replay:\n%s", txt)
	}
	if m.skipHistory || m.sessionID != "same" {
		t.Errorf("skipHistory %v, session %q: the replay must show", m.skipHistory, m.sessionID)
	}
	if msg, ok := cmd().(engineUpMsg); !ok || msg.err != nil {
		t.Fatalf("attach: %#v", msg)
	}
	if got.Resume != "same" || at != (resumeAt{}) {
		t.Errorf("attached to %q after %+v; want same from its start", got.Resume, at)
	}
}

// Deliberately closing an engine still produces an EOF from its reader. A
// supervisor that cannot tell that from a crash restarts the engine you just
// replaced — which is exactly what broke /resume the first time.
func TestStaleEOF_IsNotACrash(t *testing.T) {
	m := buildModel(1, 1)
	current := &dunProc{stdin: discardWC{}}
	m.proc = current
	old := &dunProc{stdin: discardWC{}}

	nm, cmd := m.Update(eofMsg{proc: old})
	m = nm.(tuiModel)
	if cmd != nil {
		t.Error("an EOF from a replaced engine must not trigger a restart")
	}
	if strings.Contains(convoText(m), "restarting") {
		t.Errorf("stale EOF reported as a crash:\n%s", convoText(m))
	}
	// The CURRENT engine dying is still a crash.
	if _, cmd = m.Update(eofMsg{proc: current}); cmd == nil {
		t.Error("the live engine's EOF should still be handled")
	}
}

// --pick: the picker is open at start, no session is attached until it is
// answered; esc starts a new session, enter resumes the chosen one.
func TestPick_OpensPickerAtStart(t *testing.T) {
	m := pickerModel(t, sesslist.Row{ID: "a"}, sesslist.Row{ID: "b"})
	m.pickAtStart = true
	nm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = nm.(tuiModel)
	if m.picking || m.pickAtStart || cmd == nil {
		t.Errorf("esc should close the picker and attach a new session: picking=%v pickAtStart=%v cmd=%v", m.picking, m.pickAtStart, cmd != nil)
	}
	m = pickerModel(t, sesslist.Row{ID: "a"}, sesslist.Row{ID: "b"})
	m.pickAtStart = true
	nm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = nm.(tuiModel)
	if m.picking || m.pickAtStart || cmd == nil || m.sessionID != "a" {
		t.Errorf("enter should resume the selected session: picking=%v session=%q", m.picking, m.sessionID)
	}
}

// /fork copies the current transcript into a fresh session file, marks it
// as a fork of the parent, and reattaches from the fork's start.
func TestForkSlash_CopiesAndSwitches(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	m := buildModel(2, 2)
	parentID := "20261229-100000"
	m.sessionID = parentID
	m.opts.Resume, m.opts.Cont, m.opts.Fresh = parentID, true, true
	dir := harness.RootDir(m.workspace)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := []byte("{\"Kind\":\"user\",\"Content\":\"first\"}\n{\"Kind\":\"assistant\",\"Content\":\"reply\"}\n")
	if err := os.WriteFile(harness.SessionFile(m.workspace, parentID), transcript, 0o600); err != nil {
		t.Fatal(err)
	}

	var got TuiOpts
	var at resumeAt
	attachCalled := false
	old := attachFn
	attachFn = func(o TuiOpts, after resumeAt) (*dunProc, error) {
		got, at, attachCalled = o, after, true
		return &dunProc{stdin: discardWC{}}, nil
	}
	t.Cleanup(func() { attachFn = old })

	cmd := m.runSlash("/fork")
	if cmd == nil {
		t.Fatal("/fork should restart the engine on the fork")
	}
	if msg, ok := cmd().(engineUpMsg); !ok || msg.err != nil || msg.proc == nil {
		t.Fatalf("attach: %#v", msg)
	}
	if !attachCalled {
		t.Fatal("engine was not reattached")
	}
	forkID := m.sessionID
	if forkID == "" || forkID == parentID {
		t.Fatalf("session id %q, want a fresh fork id", forkID)
	}
	if got.Resume != forkID || got.Cont || got.Fresh || at != (resumeAt{}) {
		t.Errorf("attached to %+v after %+v; want Resume=%s, Cont and Fresh false, from the start", got, at, forkID)
	}
	if m.opts.Resume != forkID || m.opts.Cont || m.opts.Fresh {
		t.Errorf("model opts %+v; want Resume=%s, Cont and Fresh false", m.opts, forkID)
	}
	if got, err := os.ReadFile(harness.SessionFile(m.workspace, forkID)); err != nil || !bytes.Equal(got, transcript) {
		t.Errorf("fork transcript %q, %v; want byte-for-byte %q", got, err, transcript)
	}
	if link := harness.LoadForkLink(m.workspace, forkID); link.ForkOf != parentID {
		t.Errorf("fork sidecar %v, want fork_of %q", link, parentID)
	}
	if got, err := os.ReadFile(harness.SessionFile(m.workspace, parentID)); err != nil || !bytes.Equal(got, transcript) {
		t.Errorf("parent transcript changed by the fork: %q, %v", got, err)
	}
	// The fork is a copy: the parent growing afterwards leaves it alone.
	f, err := os.OpenFile(harness.SessionFile(m.workspace, parentID), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{\"Kind\":\"user\",\"Content\":\"later\"}\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(harness.SessionFile(m.workspace, forkID)); err != nil || !bytes.Equal(got, transcript) {
		t.Errorf("fork grew with the parent: %q, %v", got, err)
	}
	// The parent's scrollback is gone; only the confirmation remains.
	if txt := convoText(m); strings.Count(txt, "block ") > 0 || !strings.Contains(txt, "forked into session "+forkID) {
		t.Errorf("fork should clear the screen and name the new session:\n%s", txt)
	}
}

// A session with no transcript yet has nothing to fork: /fork refuses
// and claims no session file.
func TestForkSlash_RefusesNoTranscript(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, tc := range []struct{ name, id, contents string }{
		{"empty", "20261229-100001", ""},
		{"missing", "20261229-100002", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := buildModel(1, 1)
			m.sessionID = tc.id
			dir := harness.RootDir(m.workspace)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.name == "empty" {
				if err := os.WriteFile(harness.SessionFile(m.workspace, tc.id), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			called := false
			old := attachFn
			attachFn = func(TuiOpts, resumeAt) (*dunProc, error) { called = true; return &dunProc{stdin: discardWC{}}, nil }
			t.Cleanup(func() { attachFn = old })

			if cmd := m.runSlash("/fork"); cmd != nil || called {
				t.Errorf("/fork of a %s session should refuse without restarting: cmd=%v called=%v", tc.name, cmd != nil, called)
			}
			if m.sessionID != tc.id {
				t.Errorf("session id changed on refusal: %q", m.sessionID)
			}
			if txt := convoText(m); !strings.Contains(txt, "no transcript") {
				t.Errorf("refusal should say the session has no transcript:\n%s", txt)
			}
			after, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(before) {
				t.Errorf("refused fork claimed a session file: %d before, %d after", len(before), len(after))
			}
		})
	}
}

// /fork in replay mode has no engine to fork with.
func TestForkSlash_RefusesInReplay(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	m := buildModel(1, 1)
	m.sessionID = "20261229-100000"
	m.replaying = true
	dir := harness.RootDir(m.workspace)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(harness.SessionFile(m.workspace, m.sessionID), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cmd := m.runSlash("/fork"); cmd != nil {
		t.Error("/fork in replay should refuse without restarting")
	}
	if m.sessionID != "20261229-100000" {
		t.Errorf("session id changed on refusal: %q", m.sessionID)
	}
	if txt := convoText(m); !strings.Contains(txt, "replay") {
		t.Errorf("refusal should name the replay:\n%s", txt)
	}
}

// The picker marks a fork with its parent and when it was made; a
// session that is not a fork gets no marker.
func TestSessionPanel_ShowsForkMarker(t *testing.T) {
	parent := "20261229-100000"
	m := pickerModel(t,
		sesslist.Row{ID: "20261229-100001", Local: true, Status: "saved", LastActive: time.Now().Add(-time.Hour), Last: "fork ask", ForkOf: parent, ForkAt: time.Now().Add(-2 * time.Hour)},
		sesslist.Row{ID: "20261229-100002", Local: true, Status: "saved", LastActive: time.Now().Add(-3 * time.Hour), Last: "plain ask"},
	)
	panel := stripANSI(m.sessionPanel())
	if !strings.Contains(panel, "fork of "+parent+" 2h ago") {
		t.Errorf("fork row should show its parent and age:\n%s", panel)
	}
	if n := strings.Count(panel, "fork of"); n != 1 {
		t.Errorf("only the fork row should be marked, got %d markers:\n%s", n, panel)
	}
	// The marker must not crowd out the ask, nor push the row past 120.
	for _, want := range []string{"fork ask", "plain ask"} {
		if !strings.Contains(panel, want) {
			t.Errorf("ask %q should still show beside the marker:\n%s", want, panel)
		}
	}
	for _, line := range strings.Split(panel, "\n") {
		if n := len([]rune(line)); n > 120 {
			t.Errorf("row is %d wide at 120 columns: %q", n, line)
		}
	}
}

// At narrow widths the fork marker gives way: the row still fits and the
// ask still shows, instead of the marker pushing the row past m.w.
func TestSessionPanel_ForkMarkerFitsNarrowWidth(t *testing.T) {
	for _, w := range []int{80, 60} {
		t.Run("width", func(t *testing.T) {
			m := resized(pickerModel(t,
				sesslist.Row{ID: "20261229-100001", Local: true, Status: "saved", LastActive: time.Now().Add(-time.Hour), Last: "fork ask", ForkOf: "20261229-100000", ForkAt: time.Now().Add(-2 * time.Hour)},
				sesslist.Row{ID: "20261229-100002", Local: true, Status: "saved", LastActive: time.Now().Add(-3 * time.Hour), Last: "plain ask"},
			), w, 40)
			if m.w != w {
				t.Fatalf("resized model is %d wide, want %d", m.w, w)
			}
			panel := stripANSI(m.sessionPanel())
			if strings.Contains(panel, "fork of") {
				t.Errorf("fork marker should give way at %d columns:\n%s", w, panel)
			}
			for _, want := range []string{"20261229-100001", "fork ask", "plain ask"} {
				if !strings.Contains(panel, want) {
					t.Errorf("panel at %d columns is missing %q:\n%s", w, want, panel)
				}
			}
			for _, line := range strings.Split(panel, "\n") {
				if n := len([]rune(line)); n > w {
					t.Errorf("row is %d wide at %d columns: %q", n, w, line)
				}
			}
		})
	}
}
