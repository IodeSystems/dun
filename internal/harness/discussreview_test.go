package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/std/testwait"
)

// Carl 2026-12-19: "Since a review is basically a proposal", its
// discussion is the items' one machinery. Nothing runs before the person
// writes (a lookup starts nothing); the first start is one sub-agent of
// the review's host session, briefed with the gateway's account of the
// review and the rules; again, or opened again, finds the same one. The
// child has the host's bounds: no exec, the tree read only. It cannot
// revise a proposal. Decided (the gateway's end), it is dismissed with no
// report to its parent.
func TestDiscussReview_LazyBoundedEndsQuietly(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoExec = true; c.NonInteractive = false })
	if _, err := h.SetWorkspaceMode(mcpserver.ScopeSession, "read"); err != nil {
		t.Fatal(err)
	}
	const id = "review:ab12"
	if r, err := h.DiscussReview(id, "", false, ""); err != nil || r.Agent != 0 {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	if n := len(h.agentList()); n != 0 {
		t.Fatalf("a lookup started %d sub-agents", n)
	}
	if _, err := h.DiscussReview("3", "x", true, ""); err == nil {
		t.Fatal("a step's id taken as a review")
	}
	if _, err := h.DiscussReview(id, "", true, ""); err == nil {
		t.Fatal("started with no items")
	}
	item := "The project review of the closed session \"Users migration\". Its items:\n\n1. A make target\nthree failed runs"
	r, err := h.DiscussReview(id, item, true, "")
	if err != nil || r.Agent == 0 || !r.Started {
		t.Fatalf("discuss: %+v %v", r, err)
	}
	if again, _ := h.DiscussReview(id, item, true, ""); again.Agent != r.Agent || again.Started {
		t.Fatalf("again: %+v", again)
	}
	if look, _ := h.DiscussReview(id, "", false, ""); look.Agent != r.Agent || len(h.agentList()) != 1 {
		t.Fatalf("opened again: %+v, %d sub-agents", look, len(h.agentList()))
	}
	sa := h.agentByID(r.Agent)
	for _, want := range []string{"1. A make target", "Users migration", "Never approve, reject or submit", "read only to you", "you report nothing"} {
		if !strings.Contains(sa.prompt, want) {
			t.Errorf("the brief has no %q:\n%s", want, sa.prompt)
		}
	}
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	child := sa.harness()
	if !child.cfg.NoExec {
		t.Fatal("the discussion has exec")
	}
	if w, _ := child.workspaceWrite(); w {
		t.Fatal("the discussion may write the tree")
	}
	if _, msg := proposeCall(t, child, child.control.token, map[string]any{"link": "https://x/1", "version": "1", "use": "u", "why": "w", "tldr": "t", "risks": "none"}); !strings.Contains(msg, "the review "+id) {
		t.Fatalf("propose: %q", msg)
	}
	if rec := loadAgentState(sa.transcript()); rec.Discuss != id {
		t.Fatalf("the record: %+v", rec)
	}
	h.ReviewClosed(id)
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
	if got, _ := h.DiscussReview(id, "", false, ""); got.Agent != 0 {
		t.Fatalf("an ended discussion is found: %+v", got)
	}
}
