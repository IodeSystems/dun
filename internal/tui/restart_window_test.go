package tui

import (
	"bytes"
	"strings"
	"testing"
)

// A command sent while the engine restarts is answered, not swallowed:
// the notice says it was not taken and names the restart, the text stays
// in the composer, and nothing is delivered on recovery without a re-send.
func TestTUI_CommandDuringEngineRestartIsAnsweredNotSwallowed(t *testing.T) {
	var rec bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&rec}}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "session", "id": "20261022-111912"})
	m = m.feed(evMsg{"type": "ready"})
	m = m.feed(evMsg{"type": "engine", "state": "restarting", "reason": "the engine crashed", "restarts": 1})
	if !m.engineRestarting {
		t.Fatal("the restarting event did not open the restart window")
	}

	// Plain message: refused, text restored, nothing written.
	base := rec.Len() // session setup already wrote a ui_get
	m.input.SetValue("do the thing")
	m = m.sendUser("do the thing")
	if got := m.input.Value(); got != "do the thing" {
		t.Errorf("plain send: composer = %q, want the text back", got)
	}
	if got := convoText(m); !strings.Contains(got, "not taken") || !strings.Contains(got, "restarting") {
		t.Errorf("plain send: notice missing: %s", got)
	}
	if rec.Len() != base {
		t.Errorf("plain send was delivered during restart: %q", rec.String())
	}

	// Forwarded slash command: same refusal, via sendSlash.
	m.input.Reset()
	m.runSlash("/lsp add go")
	if got := m.input.Value(); got != "/lsp add go" {
		t.Errorf("slash send: composer = %q, want the command back", got)
	}
	if got := convoText(m); !strings.Contains(got, "not taken") || !strings.Contains(got, "restarting") {
		t.Errorf("slash send: notice missing: %s", got)
	}
	if rec.Len() != base {
		t.Errorf("slash send was delivered during restart: %q", rec.String())
	}

	// Recovery delivers nothing on its own: no replay of either send.
	m = m.feed(evMsg{"type": "ready"})
	if m.engineRestarting {
		t.Fatal("ready did not close the restart window")
	}
	if rec.Len() != base {
		t.Errorf("recovery replayed a refused send: %q", rec.String())
	}

	// The local death path (EOF -> engineGone) opens the same window.
	nm, _ := m.Update(eofMsg{})
	m = nm.(tuiModel)
	if !m.engineRestarting {
		t.Fatal("engineGone did not open the restart window")
	}
	m = m.sendUser("again while down")
	if got := m.input.Value(); got != "again while down" {
		t.Errorf("post-EOF send: composer = %q, want the text back", got)
	}
	if rec.Len() != base {
		t.Errorf("post-EOF send was delivered: %q", rec.String())
	}
}
