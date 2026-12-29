package tui

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A command sent while the engine restarts is answered, not swallowed:
// the notice says it was not taken and names the restart, the text (and
// images) stay in the composer, nothing is queued or delivered on
// recovery, and a re-send after ready delivers exactly once. Driven
// through Enter, across the started→ready gap, because calling sendUser
// or runSlash directly cannot see the start-queue or proc-arrival leaks.
func TestTUI_CommandDuringEngineRestartIsAnsweredNotSwallowed(t *testing.T) {
	var rec bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&rec}}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "session", "id": "20261022-111912"})
	m = m.feed(evMsg{"type": "ready"})
	m = m.feed(evMsg{"type": "engine", "state": "restarting", "reason": "the engine crashed", "restarts": 1.0})
	if !m.engineRestarting {
		t.Fatal("the restarting event did not open the restart window")
	}
	base := rec.Len() // session setup already wrote a ui_get

	// Plain message via Enter, before any new engine: refused, text back.
	m.input.SetValue("do the thing")
	m = key(m, kEnter)
	if got := m.input.Value(); got != "do the thing" {
		t.Errorf("plain send: composer = %q, want the text back", got)
	}
	if got := convoText(m); !strings.Contains(got, "not taken") || !strings.Contains(got, "restarting") {
		t.Errorf("plain send: notice missing: %s", got)
	}
	if rec.Len() != base {
		t.Errorf("plain send was delivered during restart: %q", rec.String())
	}
	if len(m.startQueue) != 0 {
		t.Errorf("plain send was queued for replay: %+v", m.startQueue)
	}

	// Forwarded slash command via Enter: same refusal, text back.
	m.input.Reset()
	m.input.SetValue("/rag watch docs")
	m = key(m, kEnter)
	if got := m.input.Value(); got != "/rag watch docs" {
		t.Errorf("slash send: composer = %q, want the command back", got)
	}
	if got := convoText(m); !strings.Contains(got, "not taken") || !strings.Contains(got, "restarting") {
		t.Errorf("slash send: notice missing: %s", got)
	}
	if rec.Len() != base {
		t.Errorf("slash send was delivered during restart: %q", rec.String())
	}

	// The started→ready gap: a new engine says "started" (starting=true)
	// but ready has not come. Enter must still refuse, not queue.
	m.input.Reset()
	m.input.SetValue("do the thing")
	m = m.feed(evMsg{"type": "engine", "state": "started"})
	if !m.starting {
		t.Fatal("started should hold input until ready")
	}
	m = key(m, kEnter)
	if got := m.input.Value(); got != "do the thing" {
		t.Errorf("started-gap send: composer = %q, want the text back", got)
	}
	if rec.Len() != base {
		t.Errorf("started-gap send was delivered: %q", rec.String())
	}
	if len(m.startQueue) != 0 {
		t.Errorf("started-gap send was queued for replay: %+v", m.startQueue)
	}

	// Proc arrival (engineUpMsg, reattach) is not ready: the window
	// stays open and Enter still refuses instead of sending pre-ready.
	nm, _ := m.Update(engineUpMsg{proc: &dunProc{stdin: bufCloser{&rec}, ch: make(chan tea.Msg)}, reattach: true})
	m = nm.(tuiModel)
	if !m.engineRestarting {
		t.Fatal("engineUpMsg closed the restart window before ready")
	}
	m = key(m, kEnter)
	if got := m.input.Value(); got != "do the thing" {
		t.Errorf("proc-arrival send: composer = %q, want the text back", got)
	}
	if rec.Len() != base {
		t.Errorf("proc-arrival send was delivered pre-ready: %q", rec.String())
	}

	// Recovery delivers nothing on its own: no replay, no queue.
	m = m.feed(evMsg{"type": "ready"})
	if m.engineRestarting || m.starting {
		t.Fatalf("ready did not close the window: restarting=%v starting=%v", m.engineRestarting, m.starting)
	}
	if len(m.startQueue) != 0 {
		t.Errorf("recovery left a queue to replay: %+v", m.startQueue)
	}
	if rec.Len() != base {
		t.Errorf("recovery replayed a refused send: %q", rec.String())
	}

	// Re-sending the still-present text delivers exactly once.
	m = key(m, kEnter)
	if got := m.input.Value(); got != "" {
		t.Errorf("re-send: composer = %q, want it cleared", got)
	}
	// Count user deliveries only: saveUI also writes the history back.
	if n := strings.Count(rec.String(), `{"content":"do the thing"`); n != 1 {
		t.Errorf("re-send delivered %d times, want exactly 1: %q", n, rec.String())
	}

	// Images survive a refusal: text and attachment both stay, and the
	// re-send carries the image exactly once.
	m = m.feed(evMsg{"type": "engine", "state": "restarting", "reason": "the engine crashed", "restarts": 2.0})
	m.input.SetValue("look at this")
	m.input.InsertImage("/tmp/shot.png", "shot.png", 4, 3)
	before := rec.Len()
	m = key(m, kEnter)
	if got := m.input.Value(); !strings.Contains(got, "look at this") || !strings.Contains(got, "shot.png") {
		t.Errorf("image send: composer = %q, want text and image label back", got)
	}
	if imgs := m.input.Images(); len(imgs) != 1 || imgs[0].Path != "/tmp/shot.png" {
		t.Errorf("image send: images = %+v, want the attached image back", imgs)
	}
	if rec.Len() != before {
		t.Errorf("image send was delivered during restart: %q", rec.String())
	}
	m = m.feed(evMsg{"type": "ready"})
	if rec.Len() != before {
		t.Errorf("recovery replayed the refused image send: %q", rec.String())
	}
	m = key(m, kEnter)
	if n := strings.Count(rec.String(), "/tmp/shot.png"); n != 1 {
		t.Errorf("image re-send carried the image %d times, want exactly 1: %q", n, rec.String())
	}

	// The local death path (EOF -> engineGone) opens the same window.
	nm, _ = m.Update(eofMsg{})
	m = nm.(tuiModel)
	if !m.engineRestarting {
		t.Fatal("engineGone did not open the restart window")
	}
	before = rec.Len()
	m.input.SetValue("again while down")
	m = key(m, kEnter)
	if got := m.input.Value(); got != "again while down" {
		t.Errorf("post-EOF send: composer = %q, want the text back", got)
	}
	if rec.Len() != before {
		t.Errorf("post-EOF send was delivered: %q", rec.String())
	}
}
