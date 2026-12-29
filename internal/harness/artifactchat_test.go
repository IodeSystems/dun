package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A linked file chatted with as an artifact spawns a sub-agent owned by
// the parent session: the chain is parent -> <parent>.<agent>, the
// child carries the file and the first message, and no child is
// spawned without a parent session to own it.
func TestArtifactChatSpawnsSubagentOwnedByParent(t *testing.T) {
	parallel(t)
	g := newGate()
	h, ws := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	doc := filepath.Join(ws, "linked.md")
	if err := os.WriteFile(doc, []byte("# Linked\n\nThe file the link names.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	chat, err := h.StartArtifactChat("linked.md", "What does this file say?")
	if err != nil {
		t.Fatalf("StartArtifactChat: %v", err)
	}
	parent := h.SessionID()
	if parent == "" {
		t.Fatal("test harness has no session id")
	}
	if chat.Parent != parent {
		t.Errorf("Parent %q, want %q", chat.Parent, parent)
	}
	if chat.Agent != 1 {
		t.Errorf("Agent %d, want 1", chat.Agent)
	}
	if chat.Session != proto.ChildSession(parent, 1) || chat.Session != parent+".1" {
		t.Errorf("Session %q, want %q", chat.Session, parent+".1")
	}
	if p, n, ok := proto.ParseChildSession(chat.Session); !ok || p != parent || n != 1 {
		t.Errorf("proto.ParseChildSession(%q) = %q, %d, %v; want %q, 1, true", chat.Session, p, n, ok, parent)
	}
	if chat.File != doc {
		t.Errorf("File %q, want %q", chat.File, doc)
	}
	if chat.Message != "What does this file say?" {
		t.Errorf("Message %q, want the first message", chat.Message)
	}

	// The live spawn: one child, no plan step, brief binds it to the file.
	if n := len(h.agentList()); n != 1 {
		t.Fatalf("%d children, want 1", n)
	}
	sa := h.agentByID(1)
	if sa == nil {
		t.Fatal("no child 1")
	}
	if sa.step != "" {
		t.Errorf("child step %q, want none", sa.step)
	}
	if !strings.Contains(sa.prompt, doc) {
		t.Errorf("child prompt does not bind the file:\n%s", sa.prompt)
	}
	if !strings.Contains(sa.prompt, "What does this file say?") {
		t.Errorf("child prompt does not carry the first message:\n%s", sa.prompt)
	}
	if n := h.ChildrenRunning(); n != 1 {
		t.Errorf("ChildrenRunning %d, want 1", n)
	}

	// Refusals spawn nothing: a missing file, a directory, no file.
	if _, err := h.StartArtifactChat("missing.md", "x"); err == nil {
		t.Error("missing file: want error, got nil")
	}
	if _, err := h.StartArtifactChat(ws, "x"); err == nil {
		t.Error("directory: want error, got nil")
	}
	if _, err := h.StartArtifactChat("  ", "x"); err == nil {
		t.Error("empty file: want error, got nil")
	}
	if n := len(h.agentList()); n != 1 {
		t.Fatalf("refusals spawned: %d children, want still 1", n)
	}

	// A sub-agent is not a parent: it cannot start an artifact chat.
	child := sa.harness()
	if child == nil {
		t.Fatal("child harness is nil")
	}
	if _, err := child.StartArtifactChat("linked.md", "x"); err == nil {
		t.Error("child harness: want refusal, got nil")
	}

	// No parent session: an in-memory harness has no session id to own
	// the chat through, so it is refused and spawns nothing.
	mem, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true; c.SessionFile = "" })
	if mem.SessionID() != "" {
		t.Fatalf("in-memory SessionID %q, want empty", mem.SessionID())
	}
	if _, err := mem.StartArtifactChat("linked.md", "x"); err == nil || !strings.Contains(err.Error(), "no parent session") {
		t.Errorf("no parent: err %v, want a no-parent-session refusal", err)
	}
	if n := len(mem.agentList()); n != 0 {
		t.Errorf("no-parent refusal spawned %d children", n)
	}
}

// At agents.max (2) a third artifact chat is queued, not started: it
// reports Queued with no Session/Agent and no child on record, instead
// of the misleading "started but no child was recorded".
func TestArtifactChatQueuedAtAgentsLimit(t *testing.T) {
	parallel(t)
	g := newGate()
	h, ws := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	pinAgentsMax(t, h, 2) // the queue at 2 (the default is 4)
	doc := filepath.Join(ws, "linked.md")
	if err := os.WriteFile(doc, []byte("# Linked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := h.StartArtifactChat("linked.md", "first"); err != nil {
			t.Fatalf("spawn %d: %v", i, err)
		}
	}
	if n := len(h.agentList()); n != 2 {
		t.Fatalf("%d children, want 2 running at the limit", n)
	}
	chat, err := h.StartArtifactChat("linked.md", "third")
	if err != nil {
		t.Fatalf("queued artifact chat: %v", err)
	}
	if !chat.Queued {
		t.Errorf("Queued false, want true: %+v", chat)
	}
	if chat.Session != "" || chat.Agent != 0 {
		t.Errorf("queued chat Session %q Agent %d, want unassigned", chat.Session, chat.Agent)
	}
	if chat.Parent != h.SessionID() || chat.File != doc || chat.Message != "third" {
		t.Errorf("queued chat %+v, want parent/file/message kept", chat)
	}
	if n := len(h.agentList()); n != 2 {
		t.Errorf("%d children after queue, want still 2", n)
	}
}
