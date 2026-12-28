package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// yoursItem records the person's question and its answer in h's session.
func yoursItem(t *testing.T, h *Harness) {
	t.Helper()
	personSays(h, "m1", "why is CI red on dev?")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"why is CI red on dev?"}, "kinds": []string{"question"}}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "answered", "resolution": "a second engine restart", "sources": []string{"internal/dund/configwatch.go"}}); msg != "" {
		t.Fatal(msg)
	}
}

// Carl 2026-12-19: reviewing one of your asks has its chat, "lazy
// subagent off of the parent session". Nothing runs before the person
// writes (a lookup starts nothing); the first start is one sub-agent of
// the session, briefed with the item; again, or the item opened again,
// finds the same one. An item not open in this session is not discussed.
func TestDiscussYours_LazyOnePerAsk(t *testing.T) {
	parallel(t)
	h, _ := asksHarness(t)
	yoursItem(t, h)
	ctx := context.Background()
	if r, err := h.DiscussYours(ctx, "ya1", false, ""); err != nil || r.Agent != 0 {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	if n := len(h.agentList()); n != 0 {
		t.Fatalf("a lookup started %d sub-agents", n)
	}
	r, err := h.DiscussYours(ctx, "ya1", true, "")
	if err != nil || r.Agent == 0 || !r.Started {
		t.Fatalf("discuss: %+v %v", r, err)
	}
	again, err := h.DiscussYours(ctx, "ya1", true, "")
	if err != nil || again.Agent != r.Agent || again.Started {
		t.Fatalf("again: %+v %v", again, err)
	}
	if look, _ := h.DiscussYours(ctx, "ya1", false, ""); look.Agent != r.Agent {
		t.Fatalf("opened again: %+v", look)
	}
	if len(h.agentList()) != 1 {
		t.Fatalf("one discussion per ask: %d sub-agents", len(h.agentList()))
	}
	if _, err := h.DiscussYours(ctx, "ya9", true, ""); err == nil {
		t.Fatal("an item not in this session was discussed")
	}
	sa := h.agentByID(r.Agent)
	for _, want := range []string{"ya1", `"why is CI red on dev?"`, "Condensed answer: a second engine restart", "Done when: answered", "internal/dund/configwatch.go",
		"dunctl asks suggest ya1", "Never accept, drop, reopen or close it"} {
		if !strings.Contains(sa.prompt, want) {
			t.Errorf("the brief has no %q:\n%s", want, sa.prompt)
		}
	}
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	if n := notices(h); len(n) != 0 {
		t.Fatalf("the parent heard from the discussion: %q", n)
	}
	if rec := loadAgentState(sa.transcript()); rec.Discuss != "yours:ya1" {
		t.Fatalf("the record: %+v", rec)
	}
}

// The discussion cannot accept, drop, set or close its ask: its asks
// calls are refused, its propose too; it only suggests, kept on the item
// for the person, the item as it was. Its ask archived (dund's
// yours-closed), it is dismissed with no report to its parent.
func TestDiscussYours_SuggestsOnly(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	yoursItem(t, h)
	r, err := h.DiscussYours(context.Background(), "ya1", true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	child := sa.harness()
	for _, c := range []struct {
		method string
		p      map[string]any
	}{
		{"asks.set", map[string]any{"id": "ya1", "state": "accepted"}},
		{"asks.set", map[string]any{"id": "ya1", "resolution": "the watcher"}},
		{"asks.add", map[string]any{"asks": []string{"x"}, "kinds": []string{"question"}}},
	} {
		if _, msg := ctlCall(t, child, child.control.token, c.method, c.p); !strings.Contains(msg, "dunctl asks suggest ya1") {
			t.Fatalf("%s %v: %q", c.method, c.p, msg)
		}
	}
	if _, msg := proposeCall(t, child, child.control.token, map[string]any{"link": "https://x/1", "version": "1", "use": "u", "why": "w", "tldr": "t", "risks": "none"}); !strings.Contains(msg, "dunctl asks suggest") {
		t.Fatalf("propose: %q", msg)
	}
	if _, msg := ctlCall(t, child, child.control.token, "asks.suggest", map[string]any{"id": "ya2", "resolution": "x"}); msg == "" {
		t.Fatal("suggested for another item")
	}
	out, msg := ctlCall(t, child, child.control.token, "asks.suggest", map[string]any{"resolution": "the config watcher fired twice", "why": "they said so"})
	if msg != "" || !strings.Contains(out, "Suggested on ya1") {
		t.Fatalf("suggest: %q %q", out, msg)
	}
	it, _ := link.s.Get("alice", "ya1")
	if it.Resolution != "a second engine restart" || it.State != proto.YoursAnswered || it.Archived != nil || it.Suggestion == nil || it.Suggestion.Resolution != "the config watcher fired twice" {
		t.Fatalf("the item: %+v", it)
	}
	// The main agent's own asks calls are untouched.
	if _, msg := asksCall(t, h, "asks.ls", nil); msg != "" {
		t.Fatal(msg)
	}
	h.YoursClosed("ya1")
	gone := sa.goneCh()
	testwait.Until(t, "its dismissal", 0, func() bool {
		select {
		case <-gone:
			return true
		default:
			return false
		}
	})
	if n := notices(h); len(n) != 0 {
		t.Fatalf("the parent heard from the discussion: %q", n)
	}
	if got, _ := h.DiscussYours(context.Background(), "ya1", false, ""); got.Agent != 0 {
		t.Fatalf("an ended discussion is found: %+v", got)
	}
}
