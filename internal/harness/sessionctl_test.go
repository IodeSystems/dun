package harness

import (
	"strings"
	"testing"
	"time"
)

// dunctl session, session parent and sessions: a root's facts and dund's
// row; a sub-agent's parent and step; the other roots the user owns.
func TestSession_ShowParentSessions(t *testing.T) {
	parallel(t)
	now := time.Now()
	peers := &fakePeers{list: []PeerSession{
		{ID: "20261130-101500", Name: "dun:101500", Workspace: "/w/dun", State: "busy", Task: "Fix the parser", You: true, LastActive: now},
		{ID: "20261130-090000", Name: "web:090000", Workspace: "/w/web", State: "idle", Task: "Ship the login page", LastActive: now.Add(-2 * time.Hour)},
		{ID: "20261130-080000", Name: "ops:080000", Workspace: "/w/ops", State: "idle", Shared: true},
		{ID: "watch", Name: "watch", State: "listener (dun msg)"},
	}}
	h, ws := harness(t, func(c *Config) { c.Peers = peers })
	tok := h.control.token

	out, msg := ctlCall(t, h, tok, "session.show", nil)
	for _, want := range []string{"session " + h.SessionID() + " · root · name dun:101500", "state: busy · last active ", "task: Fix the parser",
		"workspace " + ws, "profile vanilla · model ", "background jobs: 0 running (dunctl bash ls) · sub-agents: 0 (dunctl agent ls)"} {
		if msg != "" || !strings.Contains(out, want) {
			t.Errorf("show: no %q in %q %q", want, out, msg)
		}
	}
	if out, _ = ctlCall(t, h, tok, "session.parent", nil); !strings.HasPrefix(out, "No parent: this is a root session") {
		t.Errorf("root's parent: %q", out)
	}

	out, msg = ctlCall(t, h, tok, "sessions", nil)
	if msg != "" || !strings.Contains(out, "web:090000 · 20261130-090000 · idle · active 2h ago · /w/web · Ship the login page") ||
		strings.Contains(out, "dun:101500") || strings.Contains(out, "ops:") || strings.Contains(out, "watch") {
		t.Errorf("sessions: %q %q", out, msg)
	}

	// A sub-agent: its step and its parent.
	planDo(t, h, "plan.add", map[string]any{"title": "Write the lexer", "agent": "sub", "done_when": "x"})
	if _, msg = ctlCall(t, h, tok, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	out, _ = ctlCall(t, h, child.control.token, "session.show", nil)
	if !strings.Contains(out, "sub-agent 1 of "+h.SessionID()) || !strings.Contains(out, "works step 1 [>] Write the lexer") || strings.Contains(out, "sub-agents:") {
		t.Errorf("child show: %q", out)
	}
	out, _ = ctlCall(t, h, child.control.token, "session.parent", nil)
	for _, want := range []string{"parent " + h.SessionID() + " · root · name dun:101500 · busy", "task: Fix the parser", "you: sub-agent 1, working step 1 [>] Write the lexer"} {
		if !strings.Contains(out, want) {
			t.Errorf("child parent: no %q in %q", want, out)
		}
	}
	if out, _ = ctlCall(t, h, h.control.token, "session.show", nil); !strings.Contains(out, "sub-agents: 1") {
		t.Errorf("root show with a child: %q", out)
	}
}

// Without dund: the facts dun has, and no session list.
func TestSession_NoDund(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if out, msg := ctlCall(t, h, h.control.token, "session.show", nil); msg != "" || strings.Contains(out, "name ") || !strings.Contains(out, "profile vanilla") {
		t.Errorf("show: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "sessions", nil); !strings.Contains(msg, "without dund") {
		t.Errorf("sessions: %q", msg)
	}
}
