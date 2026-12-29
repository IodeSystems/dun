package harness

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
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
	parallel(t)
	h, _ := proposeHarness(t)
	p1 := proposeOne(t, h, "mark PR 12 ready for review")
	p2 := proposeOne(t, h, "reply to Dana in #beta")
	if r, err := h.Discuss("1", p1.ID, false, ""); err != nil || r.Agent != 0 {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	r1, err := h.Discuss("1", p1.ID, true, "")
	if err != nil || r1.Agent == 0 || !r1.Started {
		t.Fatalf("discuss 1: %+v %v", r1, err)
	}
	again, err := h.Discuss("1", p1.ID, true, "")
	if err != nil || again.Agent != r1.Agent || again.Started {
		t.Fatalf("discuss 1 again: %+v %v", again, err)
	}
	if look, _ := h.Discuss("1", "", false, ""); look.Agent != r1.Agent {
		t.Fatalf("the reopen's lookup: %+v", look)
	}
	r2, err := h.Discuss("2", p2.ID, true, "")
	if err != nil || r2.Agent == 0 || r2.Agent == r1.Agent {
		t.Fatalf("discuss 2: %+v %v", r2, err)
	}
	if _, err := h.Discuss("9", "", true, ""); err == nil {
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
	parallel(t)
	h, link := proposeHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	r, err := h.Discuss("1", p.ID, true, "")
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
	if got, _ := h.Discuss("1", p.ID, false, ""); got.Agent != 0 {
		t.Fatalf("an ended discussion is found: %+v", got)
	}
	if _, err := h.Discuss("1", p.ID, true, ""); err == nil {
		t.Fatal("an answered item was discussed")
	}
}

// Carl 2026-12-22: a discussion edits its own item. Its propose is
// refused, naming revise; its revise is the same item at the next version
// (one ask, the same id), and the parent is told the delta; it may not
// touch another step; its withdraw keeps the item withdrawn, the parent
// told.
func TestDiscuss_RevisesItsOwnItemInPlace(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	proposeOne(t, h, "reply to Dana in #beta")
	r, err := h.Discuss("1", p.ID, true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	child := sa.harness()
	rev := map[string]any{"id": "1", "link": "https://github.com/o/r/pull/12", "version": "9b1e004",
		"use": "mark PR 12 ready for review", "why": "the person asked for the test", "tldr": "PR 12 with its test", "risks": "none"}
	if _, msg := proposeCall(t, child, child.control.token, rev); !strings.Contains(msg, "dunctl revise 1") {
		t.Fatalf("a discussion's propose: %q", msg)
	}
	if _, msg := ctlCall(t, child, child.control.token, "revise", map[string]any{"id": "1", "text": "hi"}); msg == "" {
		t.Fatal("an unchecked revision was kept")
	}
	other := map[string]any{"id": "2", "text": "x", "use": "u", "why": "w", "tldr": "t", "risks": "none"}
	if _, msg := ctlCall(t, child, child.control.token, "revise", other); !strings.Contains(msg, "you discuss step 1") {
		t.Fatalf("another step revised: %q", msg)
	}
	out, msg := ctlCall(t, child, child.control.token, "revise", rev)
	if msg != "" || !strings.Contains(out, "revised in place") || !strings.Contains(out, "new or changed: https://github.com/o/r/pull/12") {
		t.Fatalf("revise: %q %q", out, msg)
	}
	rec, ok := link.asks.Get("alice", p.ID)
	if all := link.asks.All(); !ok || len(all) != 2 || plansvc.AskVersion(rec.StepAsk) != 2 || rec.Why != "the person asked for the test" || len(rec.Edits) != 1 {
		t.Fatalf("one item, v2: %+v (%d asks)", rec.StepAsk, len(all))
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Blocked || planfile.Meta(n, planfile.MetaWhy) != "the person asked for the test" {
		t.Fatalf("the step: %s %+v", n.Status, n.Meta)
	}
	if n := notices(h); len(n) != 1 || !strings.Contains(n[0], "revised your proposal, step 1") || !strings.Contains(n[0], `why "the fix is done" → "the person asked for the test"`) {
		t.Fatalf("the parent's notice: %q", n)
	}
	if _, msg := ctlCall(t, child, child.control.token, "withdraw", map[string]any{"id": "1"}); msg == "" {
		t.Fatal("a withdrawal with no reason")
	}
	if out, msg := ctlCall(t, child, child.control.token, "withdraw", map[string]any{"id": "1", "reason": "the person will do it by hand"}); msg != "" || !strings.Contains(out, "withdrawn") {
		t.Fatalf("withdraw: %q %q", out, msg)
	}
	if st := link.asks.Status("s1", p.ID, nil); st.Status != proto.ProposalWithdrawn {
		t.Fatalf("the record: %+v", st)
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Dropped || !strings.HasPrefix(n.Why, plansvc.WithdrawnPrefix) {
		t.Fatalf("the step: %s %q", n.Status, n.Why)
	}
	if n := notices(h); len(n) < 2 || !strings.Contains(n[1], "withdrew your proposal, step 1") {
		t.Fatalf("the parent's notice: %q", n)
	}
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
