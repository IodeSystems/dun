package harness

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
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

// Carl 2026-12-18: a stack of proposals from a main agent, each discussed
// on its own. Discuss starts one sub-agent per item, briefed with it; a
// second Discuss, or a reopen (a lookup), finds the same one; another item
// gets its own. Its runs say nothing to its parent while it talks with the
// person.
func TestDiscuss_OnePerItem(t *testing.T) {
	h, _ := proposeHarness(t)
	p1 := proposeOne(t, h, "mark PR 12 ready for review")
	p2 := proposeOne(t, h, "reply to Dana in #beta")
	if r, err := h.Discuss("1", p1.ID, false); err != nil || r.Agent != 0 {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	r1, err := h.Discuss("1", p1.ID, true)
	if err != nil || r1.Agent == 0 || !r1.Started {
		t.Fatalf("discuss 1: %+v %v", r1, err)
	}
	again, err := h.Discuss("1", p1.ID, true)
	if err != nil || again.Agent != r1.Agent || again.Started {
		t.Fatalf("discuss 1 again: %+v %v", again, err)
	}
	if look, _ := h.Discuss("1", "", false); look.Agent != r1.Agent {
		t.Fatalf("the reopen's lookup: %+v", look)
	}
	r2, err := h.Discuss("2", p2.ID, true)
	if err != nil || r2.Agent == 0 || r2.Agent == r1.Agent {
		t.Fatalf("discuss 2: %+v %v", r2, err)
	}
	if _, err := h.Discuss("9", "", true); err == nil {
		t.Fatal("a step with no item was discussed")
	}
	sa := h.agentByID(r1.Agent)
	// Its brief: the item (the artifact at its version, its use and why),
	// its id, and the rules: it never approves; revising goes to its parent.
	for _, want := range []string{"step 1", p1.ID, "https://github.com/o/r/pull/12", "3f2a9c1", "mark PR 12 ready for review", "the fix is done",
		"Never approve", "dunctl propose", "Your replies go to the person, not to your parent"} {
		if !strings.Contains(sa.prompt, want) {
			t.Errorf("the brief has no %q:\n%s", want, sa.prompt)
		}
	}
	if sa.step != "" {
		t.Fatalf("a discussion works no step of its parent's: %q", sa.step)
	}
	testwait.Until(t, "both discussions' first runs", 0, func() bool { return idleNow(sa) && idleNow(h.agentByID(r2.Agent)) })
	if n := notices(h); len(n) != 0 {
		t.Fatalf("the parent heard from a discussion: %q", n)
	}
	// The person's message to it is a run of its own; still nothing to the parent.
	sa.tell("Why now?")
	testwait.Until(t, "the reply", 0, func() bool { return idleNow(sa) })
	if n := notices(h); len(n) != 0 {
		t.Fatalf("the parent heard from a discussion: %q", n)
	}
	// A restart keeps it: the record says which item it discusses.
	if rec := loadAgentState(sa.transcript()); rec.Discuss != "1" {
		t.Fatalf("the record: %+v", rec)
	}
}

// The person answers the item on its card: its discussion is told, its
// reply is its report to the parent, and it is dismissed; the item has
// no discussion after.
func TestDiscuss_AnswerEndsIt(t *testing.T) {
	h, link := proposeHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	r, err := h.Discuss("1", p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	rec, _ := link.asks.Get("alice", p.ID)
	yes := true
	to := plansvc.AnswerTo{Writer: writerTo(func(c ...proto.Command) error {
		h.PlanAnswerCmd(c[0].Payload.(*proto.ControlCmd).Action)
		return nil
	})}
	if _, err := link.asks.Answer("alice", rec, proto.PlanAnswer{ID: p.ID, Approve: &yes}, to); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "its report and its end", 0, func() bool {
		st, _, _, _ := sa.snapshot()
		return st == agentDismissed && len(notices(h)) == 1
	})
	gone := sa.goneCh()
	testwait.Until(t, "its dismissal's end", 0, func() bool {
		select {
		case <-gone:
			return true
		default:
			return false
		}
	})
	if n := notices(h)[0]; !strings.Contains(n, "discussion of your step 1") || !strings.Contains(n, "report:") {
		t.Fatalf("the report: %q", n)
	}
	if b, _ := os.ReadFile(sa.transcript()); !strings.Contains(string(b), "approved the item on its card") {
		t.Fatalf("it was not told the answer: %s", b)
	}
	if got, _ := h.Discuss("1", p.ID, false); got.Agent != 0 {
		t.Fatalf("an ended discussion is found: %+v", got)
	}
	if _, err := h.Discuss("1", p.ID, true); err == nil {
		t.Fatal("an answered item was discussed")
	}
}

// A discussion cannot approve, nor propose: its propose is the revision,
// checked as a proposal is and sent to its parent to propose; nothing is
// kept with the host, and the item stays waiting on the person.
func TestDiscuss_ReviseGoesToTheParent(t *testing.T) {
	h, link := proposeHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	r, err := h.Discuss("1", p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	child := sa.harness()
	if _, msg := proposeCall(t, child, child.control.token, map[string]any{"text": "hi"}); msg == "" {
		t.Fatal("an unchecked revision went")
	}
	out, msg := proposeCall(t, child, child.control.token, map[string]any{"link": "https://github.com/o/r/pull/12", "version": "9b1e004",
		"use": "mark PR 12 ready for review", "why": "the person asked for the test", "tldr": "PR 12 with its test", "risks": "none"})
	if msg != "" || !strings.Contains(out, "Sent to your parent") {
		t.Fatalf("revise: %q %q", out, msg)
	}
	if n := notices(h); len(n) != 1 || !strings.Contains(n[0], "revised your proposal, step 1") || !strings.Contains(n[0], "dunctl propose --artifacts") || !strings.Contains(n[0], "9b1e004") {
		t.Fatalf("the parent's notice: %q", n)
	}
	if all := link.asks.All(); len(all) != 1 {
		t.Fatalf("the child's propose kept an ask: %d", len(all))
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Blocked {
		t.Fatalf("the item moved: %s", n.Status)
	}
	st, _ := proposeCall(t, child, child.control.token, map[string]any{"status": p.ID})
	if !strings.Contains(st, `"status":"pending"`) {
		t.Fatalf("the status: %s", st)
	}
}
