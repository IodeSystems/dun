package harness

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// notices are what h's model has queued to read from its children.
func notices(h *Harness) []string {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var out []string
	for _, q := range h.queue {
		if q.kind == queuedNotification {
			out = append(out, q.text)
		}
	}
	return out
}

func proposeOne(t *testing.T, h *Harness, use string) proto.Proposed {
	t.Helper()
	got, msg := proposeCall(t, h, h.control.token, map[string]any{"link": "https://github.com/o/r/pull/12", "version": "3f2a9c1",
		"use": use, "why": "the fix is done", "tldr": "PR 12 fixes the redirect", "risks": "none"})
	if msg != "" {
		t.Fatal(msg)
	}
	var p proto.Proposed
	_ = json.Unmarshal([]byte(strings.SplitN(got, "\n", 2)[0]), &p)
	return p
}

func idleNow(sa *subAgent) bool {
	st, _, _, _ := sa.snapshot()
	return st == agentIdle
}

// The main agent revises its own proposal (the same id, its next version)
// and its brief to a discussion says to edit the item, not propose anew.
func TestRevise_MainAgentAndTheBrief(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	out, msg := ctlCall(t, h, h.control.token, "revise", map[string]any{"id": "1", "link": "https://github.com/o/r/pull/12", "version": "9b1e004",
		"use": "mark PR 12 ready", "why": "the fix is done", "tldr": "PR 12 fixes the redirect", "risks": "none"})
	if msg != "" || !strings.Contains(out, `title "Proposal: mark PR 12 ready for review" → "Proposal: mark PR 12 ready"`) {
		t.Fatalf("revise: %q %q", out, msg)
	}
	if rec, ok := link.asks.Get("alice", p.ID); !ok || plansvc.AskVersion(rec.StepAsk) != 2 || rec.StepTitle != "Proposal: mark PR 12 ready" {
		t.Fatalf("%+v", rec.StepAsk)
	}
	b := discussBrief(h.currentPlan(), h.currentPlan().Get("1"), p.ID, "S")
	if !strings.Contains(b, "dunctl revise 1") || !strings.Contains(b, "dunctl withdraw 1") || strings.Contains(b, "as a new item;") {
		t.Fatalf("the brief: %s", b)
	}
}

// dunctl revise and withdraw take the proposal's id as well as its step;
// an id of a proposal of a session this one started is withdrawn as its
// parent (decision 3).
func TestRevise_WithdrawByID(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	out, msg := ctlCall(t, h, h.control.token, "revise", map[string]any{"id": p.ID, "link": "https://github.com/o/r/pull/12", "version": "9b1e004",
		"use": "mark PR 12 ready", "why": "the fix is done", "tldr": "PR 12 fixes the redirect", "risks": "none"})
	if msg != "" || !strings.Contains(out, "Step 1 revised in place") {
		t.Fatalf("revise by id: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "withdraw", map[string]any{"id": "pa404", "reason": "x"}); !strings.Contains(msg, "no step pa404") {
		t.Fatalf("an unknown id: %q", msg)
	}
	out, msg = ctlCall(t, h, h.control.token, "withdraw", map[string]any{"id": p.ID, "reason": "not needed"})
	if msg != "" || !strings.Contains(out, "Step 1 withdrawn") || h.currentPlan().Get("1").Status != taskgraph.Dropped {
		t.Fatalf("withdraw by id: %q %q", out, msg)
	}
	child := link.asks.Put("alice", proto.StepAsk{Session: "s2", Step: "1", Question: "Post it?", Artifacts: []proto.Artifact{{Name: "post", Text: "x"}}})
	out, msg = ctlCall(t, h, h.control.token, "withdraw", map[string]any{"id": child.ID, "reason": "the team does not need it"})
	if msg != "" || !strings.Contains(out, "Proposal "+child.ID+" withdrawn, as the session that started its proposer") || link.parentBy != "parent" {
		t.Fatalf("the parent's withdrawal: %q %q %q", out, msg, link.parentBy)
	}
}
