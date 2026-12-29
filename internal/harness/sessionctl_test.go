package harness

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// dunctl session, session parent and sessions: a root's facts and dund's
// row; the other roots the user owns.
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

// A child is a dund row (6f): agent ls lists the rows dund names as
// spawned by this session, not a grandchild; sessions lists roots only (a
// person's spawn is a root); a child's session show and session parent
// name its parent from its row's SpawnedBy.
func TestSession_SpawnedChildrenAreRows(t *testing.T) {
	parallel(t)
	peers := &fakePeers{}
	h, _ := harness(t, func(c *Config) { c.Peers = peers })
	root := h.SessionID()
	peers.list = []PeerSession{
		{ID: root, Name: "dun:101500", Workspace: "/w/dun", State: "busy", Task: "Coordinate the release", You: true},
		{ID: "20261229-110000", Name: "find-bug", Workspace: "/w/dun", State: "busy", Task: "Find the flaky test", SpawnedBy: root},
		{ID: "20261229-111500", Name: "deeper", Workspace: "/w/dun", State: "idle", SpawnedBy: "20261229-110000"},
		{ID: "20261229-120000", Name: "web:120000", Workspace: "/w/web", State: "idle", SpawnedBy: proto.PlanOwnerOf},
	}
	tok := h.control.token
	out, msg := ctlCall(t, h, tok, "agent.ls", nil)
	if msg != "" || out != "child find-bug (20261229-110000) · busy · Find the flaky test · dunctl msg 20261229-110000 reaches it" {
		t.Errorf("agent ls: %q %q", out, msg)
	}
	out, msg = ctlCall(t, h, tok, "session.show", nil)
	if msg != "" || !strings.Contains(out, " · root · name dun:101500") || !strings.Contains(out, "sub-agents: 1 (dunctl agent ls)") {
		t.Errorf("root show: %q %q", out, msg)
	}
	out, msg = ctlCall(t, h, tok, "sessions", nil)
	if msg != "" || !strings.Contains(out, "web:120000 · 20261229-120000") || strings.Contains(out, "find-bug") || strings.Contains(out, "deeper") {
		t.Errorf("sessions: %q %q", out, msg)
	}

	// The child's side: its own row names its spawner.
	kidPeers := &fakePeers{}
	kid, _ := harness(t, func(c *Config) {
		c.Peers = kidPeers
		c.SessionFile = testSessionFile(t, t.TempDir())
	})
	kidPeers.list = []PeerSession{
		{ID: root, Name: "dun:101500", Workspace: "/w/dun", State: "busy", Task: "Coordinate the release"},
		{ID: kid.SessionID(), Name: "find-bug", Workspace: "/w/dun", State: "busy", You: true, SpawnedBy: root},
	}
	out, msg = ctlCall(t, kid, kid.control.token, "session.show", nil)
	if msg != "" || !strings.Contains(out, " · child of "+root+" (dunctl session parent) · name find-bug") {
		t.Errorf("child show: %q %q", out, msg)
	}
	out, msg = ctlCall(t, kid, kid.control.token, "session.parent", nil)
	for _, want := range []string{"parent " + root + " · root · name dun:101500", "task: Coordinate the release", "workspace /w/dun", "you: its child on a brief"} {
		if msg != "" || !strings.Contains(out, want) {
			t.Errorf("child's parent: no %q in %q %q", want, out, msg)
		}
	}
}
