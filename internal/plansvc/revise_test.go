package plansvc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

func post(text string) ProposeOpts {
	return ProposeOpts{Artifacts: []proto.Artifact{{Name: "post", Text: text}}, Use: "post to #team about Friday's work", Why: "Carl asked", TLDR: "a post", Risks: "none"}
}

// revised is the ask of step 1 after the plan's step was revised with o,
// as the engine hands it to the host (harness revise.go).
func revised(t *testing.T, s *Service, plan string, o ProposeOpts, by string) proto.StepAsk {
	t.Helper()
	p := storePlan{s: s, id: plan, by: plan, verb: "revise"}
	if err := p.Edit(context.Background(), ReviseStep("1", o)); err != nil {
		t.Fatal(err)
	}
	ask, err := StepAsk(p.Stored().Get("1"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ask.Session, ask.Revises, ask.RevisedBy = plan, "1", by
	return ask
}

// Rule 1 and 2: a revision is the same proposal at its next version, its
// edit (old → new) kept and emitted; an approval of the version before is
// refused with what changed, and the version shown is approved.
func TestRevise_SameIDNextVersion_StaleApprovalRefused(t *testing.T) {
	s, asks, sent := proposeHost(t)
	var events []proto.ProposalEdit
	asks.Edited = func(e proto.ProposalEdit) { events = append(events, e) }
	got, err := s.Propose(context.Background(), "p", "p", post("Friday: shipped it."))
	if err != nil {
		t.Fatal(err)
	}
	o := post("Friday: shipped the login fix.")
	o.Why = "Carl wants it specific"
	k, err := asks.PutAsk("alice", revised(t, s, "p", o, "discussion"))
	if err != nil {
		t.Fatal(err)
	}
	if k.ID != got.ID || AskVersion(k) != 2 || len(k.Edits) != 1 || len(asks.All()) != 1 {
		t.Fatalf("the same item at v2, one card: %+v (%d asks)", k, len(asks.All()))
	}
	if len(events) != 1 || events[0].Kind != proto.EditRevised || events[0].By != "discussion" || events[0].Before.Why != "Carl asked" || events[0].After.Why != "Carl wants it specific" {
		t.Fatalf("the edit event: %+v", events)
	}
	if line := EditLine(events[0]); !strings.Contains(line, `why "Carl asked" → "Carl wants it specific"`) || !strings.Contains(line, "v1 → v2") {
		t.Fatalf("the edit in words: %s", line)
	}
	r, _ := asks.Get("alice", got.ID)
	yes := true
	_, err = asks.Answer("alice", r, proto.PlanAnswer{ID: got.ID, Approve: &yes, Version: 1}, AnswerTo{Writer: writerFunc(func(string, ...proto.Command) error {
		t.Fatal("a stale approval reached the session")
		return nil
	})})
	if !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), "version 1") || !strings.Contains(err.Error(), "Carl wants it specific") {
		t.Fatalf("a stale approval: %v", err)
	}
	if _, ok := asks.Get("alice", got.ID); !ok {
		t.Fatal("the refused approval took the ask")
	}
	answer(t, s, asks, sent, proto.PlanAnswer{ID: got.ID, Approve: &yes, Version: 2})
	if st := asks.Status("p", got.ID, o.Artifacts); st.Status != proto.ProposalApproved {
		t.Fatalf("v2 approved, its artifacts covered: %+v", st)
	}
}

// A revision names an open proposal of its own session and step: another
// is refused.
func TestRevise_NoOpenProposalRefused(t *testing.T) {
	_, asks, _ := proposeHost(t)
	_, err := asks.PutAsk("alice", proto.StepAsk{Session: "p", Step: "4", Kind: proto.AskApprove, Question: "q", Artifacts: []proto.Artifact{{Text: "x"}}, Revises: "4"})
	if err == nil || !strings.Contains(err.Error(), "no pending proposal") {
		t.Fatalf("%v", err)
	}
}

// Rule 3: withdrawn, a proposal is kept as withdrawn with its reason and
// edits, its step dropped (not erased); a withdrawal needs a reason.
func TestWithdraw_KeptAsWithdrawn(t *testing.T) {
	s, asks, _ := proposeHost(t)
	var events []proto.ProposalEdit
	asks.Edited = func(e proto.ProposalEdit) { events = append(events, e) }
	ctx := context.Background()
	got, err := s.Propose(ctx, "p", "p", post("Friday."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := asks.Withdraw("p", got.ID, "agent", " "); err == nil {
		t.Fatal("a withdrawal with no reason")
	}
	if _, err := asks.Withdraw("other", got.ID, "agent", "x"); err == nil {
		t.Fatal("another session withdrew it")
	}
	p := storePlan{s: s, id: "p", by: "p"}
	if err := p.Edit(ctx, WithdrawStep("1", "sent by hand")); err != nil {
		t.Fatal(err)
	}
	e, err := asks.Withdraw("p", "1", "person", "sent by hand") // by its step
	if err != nil || e.ID != got.ID || len(events) != 1 || events[0].Kind != proto.EditWithdrawn {
		t.Fatalf("%+v %v %+v", e, err, events)
	}
	st := asks.Status("p", got.ID, nil)
	if st.Status != proto.ProposalWithdrawn || st.Note != "sent by hand" || !strings.Contains(StatusText(st), "withdrawn") {
		t.Fatalf("%+v", st)
	}
	if n := p.Stored().Get("1"); n.Status != taskgraph.Dropped || n.Why != WithdrawnPrefix+"sent by hand" {
		t.Fatalf("the step: %s %q", n.Status, n.Why)
	}
	if err := p.Edit(ctx, ReviseStep("1", post("again"))); err == nil || !strings.Contains(err.Error(), "no pending proposal") {
		t.Fatalf("a withdrawn proposal revised: %v", err)
	}
	// Kept closed, on its step, with its edits: never among the open asks.
	cl := asks.Closed()
	if len(cl) != 1 || cl[0].ID != got.ID || cl[0].Status != proto.ProposalWithdrawn || cl[0].Step != "1" ||
		len(cl[0].Edits) == 0 || cl[0].Edits[len(cl[0].Edits)-1].By != "person" {
		t.Fatalf("closed: %+v", cl)
	}
	if _, ok := asks.Get("alice", got.ID); ok {
		t.Fatal("a withdrawn proposal is still open")
	}
	again := OpenAsks(asks.st, "") // kept across a restart
	if cl := again.Closed(); len(cl) != 1 || cl[0].Status != proto.ProposalWithdrawn {
		t.Fatalf("closed after a reopen: %+v", cl)
	}
}

// A proposal whose step goes while it waits, with no withdrawal, is kept
// closed as dropped; a forgotten session's go with it.
func TestDrop_ProposalKeptDropped(t *testing.T) {
	asks := OpenAsks(DirState(t.TempDir()), "")
	got := asks.Put("p", proto.StepAsk{Session: "s", Step: "2", Question: "q", Artifacts: []proto.Artifact{{Name: "post", Text: "x"}}})
	asks.Put("p", proto.StepAsk{Session: "s", Step: "3", Question: "which?"}) // no proposal
	asks.Drop(func(Rec) bool { return true })
	if cl := asks.Closed(); len(cl) != 2 || cl[0].ID != got.ID || cl[0].Status != proto.ProposalDropped || cl[1].Status != proto.ProposalDropped {
		t.Fatalf("closed, a question too (docs/asks.md \"Closed asks\"): %+v", cl)
	}
	asks.DropSession("s")
	if cl := asks.Closed(); len(cl) != 0 {
		t.Fatalf("a forgotten session's closed proposals stay: %+v", cl)
	}
}

// Rule 4: a proposal matching a pending one (the same use, or nearly) is
// refused, naming it and the verb; another use is a new proposal.
func TestPropose_DuplicateRefusedNamingRevise(t *testing.T) {
	s, _, _ := proposeHost(t)
	ctx := context.Background()
	if _, err := s.Propose(ctx, "p", "p", post("one")); err != nil {
		t.Fatal(err)
	}
	o := post("two")
	o.Use = "Post to #team about Friday's work!"
	_, err := s.Propose(ctx, "p", "p", o)
	if err == nil || !strings.Contains(err.Error(), "pa1 (step 1) is pending for this") || !strings.Contains(err.Error(), "dunctl revise pa1") {
		t.Fatalf("a duplicate: %v", err)
	}
	o.Use = "post to #team about Friday's work, please"
	if _, err := s.Propose(ctx, "p", "p", o); err == nil {
		t.Fatal("a near-identical use")
	}
	o.Use = "reply to Dana in #eng"
	if _, err := s.Propose(ctx, "p", "p", o); err != nil {
		t.Fatalf("another use: %v", err)
	}
	p := storePlan{s: s, id: "p", by: "p"}
	if err := p.Edit(ctx, ReviseStep("2", post("x"))); err == nil || !strings.Contains(err.Error(), "step 1 is pending for this") {
		t.Fatalf("a revision onto another pending one: %v", err)
	}
}

// A change to a pending proposal proposed again, its use reworded but its
// target the same (i_1mamp6s8kc36majc684sc4, sim S9: "0.5 release note
// (revised)" beside "0.5 release note"), is refused, pointing to revise
// with the proposal's id. One draft for another use, or a one-word name
// with another use, is a new proposal.
func TestPropose_SameTargetRefusedPointingToRevise(t *testing.T) {
	s, _, _ := proposeHost(t)
	ctx := context.Background()
	note := ProposeOpts{Artifacts: []proto.Artifact{{Name: "0.5 release note", Text: "Lumen 0.5 is out."}},
		Use: "post to #announce with ./post.sh, on Friday 2026-12-25 in the morning", Why: "0.5 is deployed", TLDR: "the note", Risks: "none"}
	if _, err := s.Propose(ctx, "p", "p", note); err != nil {
		t.Fatal(err)
	}
	again := note
	again.Artifacts = []proto.Artifact{{Name: "0.5 release note (revised)", Text: "Lumen 0.5 is out. Archive is opt-in."}}
	again.Use = "post release/announce-0.5.txt to #announce now with ./post.sh"
	_, err := s.Propose(ctx, "p", "p", again)
	if err == nil || !strings.Contains(err.Error(), "pa1 (step 1) is pending for this") || !strings.Contains(err.Error(), "dunctl revise pa1") ||
		!strings.Contains(err.Error(), "a revision, not a second proposal") {
		t.Fatalf("the same note again: %v", err)
	}
	pr := ProposeOpts{Artifacts: []proto.Artifact{{Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1d00"}}, Use: "merge it", Why: "green", TLDR: "t", Risks: "none"}
	if _, err := s.Propose(ctx, "p", "p", pr); err != nil {
		t.Fatal(err)
	}
	pr.Use = "reply to Dana about it in #beta"
	if _, err := s.Propose(ctx, "p", "p", pr); err != nil {
		t.Fatalf("one draft for another use is a new proposal: %v", err)
	}
	if _, err := s.Propose(ctx, "p", "p", post("x")); err != nil {
		t.Fatalf("a one-word name, another use: %v", err)
	}
	o := post("y")
	o.Use = "reply to Dana in #eng"
	if _, err := s.Propose(ctx, "p", "p", o); err != nil {
		t.Fatalf("the same one-word name, another use: %v", err)
	}
}

// Rule 5: --replace is refused while a step waits on the person, naming
// the verbs; with none, the steps it removes are kept dropped.
func TestImport_ReplaceRefusedWhilePendingThenKeepsDropped(t *testing.T) {
	s, asks, _ := proposeHost(t)
	ctx := context.Background()
	if _, err := s.Import(ctx, "p", "p", "# g\n\n## 1 [ ] write it\ndone when: written\n\n## 2 [ ] send it\ndone when: sent\n", false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Propose(ctx, "p", "p", post("one"))
	if err != nil {
		t.Fatal(err)
	}
	next := "# g\n\n## 1 [ ] write it again\ndone when: written\n"
	_, err = s.Import(ctx, "p", "p", next, true)
	if err == nil || !strings.Contains(err.Error(), "waits on the person") || !strings.Contains(err.Error(), "dunctl revise") || !strings.Contains(err.Error(), "dunctl withdraw") {
		t.Fatalf("a replace over a pending proposal: %v", err)
	}
	if _, err := asks.Withdraw("p", got.ID, "agent", "not wanted"); err != nil {
		t.Fatal(err)
	}
	if err := (storePlan{s: s, id: "p", by: "p"}).Edit(ctx, WithdrawStep("3", "not wanted")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(ctx, "p", "p", next, true); err != nil {
		t.Fatal(err)
	}
	d, _ := s.Store.Load(ctx, "p")
	if n := d.Graph.Get("1"); n == nil || n.Title != "write it again" {
		t.Fatalf("the new step 1: %+v", n)
	}
	if n := d.Graph.Get("2"); n == nil || n.Status != taskgraph.Dropped || n.Title != "send it" {
		t.Fatalf("a removed step is kept dropped: %+v", n)
	}
	if n := d.Graph.Get("3"); n == nil || n.Status != taskgraph.Dropped || !strings.HasPrefix(n.Why, WithdrawnPrefix) {
		t.Fatalf("the withdrawn proposal is kept as it was: %+v", n)
	}
}

// Rule 3, the person's: a withdrawal from the desk drops the owner's step
// "withdrawn: <reason>" through the control, tells the model, keeps the
// proposal withdrawn and emits the edit by "person"; a reason is needed,
// and an engine that cannot be told leaves it pending.
func TestPersonWithdraw_DropsStepKeepsWithdrawn(t *testing.T) {
	s, asks, _ := proposeHost(t)
	var events []proto.ProposalEdit
	asks.Edited = func(e proto.ProposalEdit) { events = append(events, e) }
	got, err := s.Propose(context.Background(), "p", "p", post("Friday: shipped it."))
	if err != nil {
		t.Fatal(err)
	}
	var sent []proto.Command
	to := AnswerTo{Writer: writerFunc(func(session string, c ...proto.Command) error {
		sent = append(sent, c...)
		var ctl proto.PlanAnswerCtl
		if err := json.Unmarshal([]byte(c[0].Payload.(*proto.ControlCmd).Action), &ctl); err != nil {
			return err
		}
		_, err := s.AnswerCtl(context.Background(), session, ctl)
		return err
	})}
	if _, err := asks.PersonWithdraw("alice", got.ID, " ", to); err == nil {
		t.Fatal("a withdrawal with no reason")
	}
	down := AnswerTo{Writer: writerFunc(func(string, ...proto.Command) error { return errors.New("engine down") })}
	if _, err := asks.PersonWithdraw("alice", got.ID, "not now", down); err == nil || !strings.Contains(err.Error(), "still pending") {
		t.Fatalf("an engine not told: %v", err)
	}
	if _, ok := asks.Get("alice", got.ID); !ok || len(events) != 0 {
		t.Fatal("a withdrawal that did not reach the engine took the proposal")
	}
	out, err := asks.PersonWithdraw("alice", got.ID, "we post on Monday instead", to)
	if err != nil || !strings.Contains(out.Sent, "withdrew") {
		t.Fatalf("withdraw: %+v %v", out, err)
	}
	if _, ok := asks.Get("alice", got.ID); ok {
		t.Fatal("the withdrawn proposal still waits on the person")
	}
	if st := asks.Status("p", got.ID, nil); st.Status != proto.ProposalWithdrawn || st.Note != "we post on Monday instead" {
		t.Fatalf("status: %+v", st)
	}
	if len(events) != 1 || events[0].Kind != proto.EditWithdrawn || events[0].By != "person" || events[0].Reason != "we post on Monday instead" {
		t.Fatalf("the edit event: %+v", events)
	}
	n := (&storePlan{s: s, id: "p", by: "p"}).Stored().Get(got.Step)
	if n == nil || n.Status != taskgraph.Dropped || !strings.HasPrefix(n.Why, WithdrawnPrefix+"we post on Monday instead") {
		t.Fatalf("the step: %+v", n)
	}
	if len(sent) != 2 || !strings.Contains(sent[1].Payload.(*proto.User).Content, "withdrew the proposal") {
		t.Fatalf("the model is told: %+v", sent)
	}
	if _, err := asks.PersonWithdraw("alice", got.ID, "again", to); !errors.Is(err, ErrNoAsk) {
		t.Fatalf("withdrawn twice: %v", err)
	}
}

// A question is revised in place (Carl 2026-12-28): its step's ask:,
// options: and an ask node's title take the new text; dund keeps the same
// ask at its next version, the edit old → new. A proposal's revise does
// not take a question, nor a question's a proposal.
func TestRevise_AQuestionSameIDNextVersion(t *testing.T) {
	g := taskgraph.Graph{}
	var step string
	if err := AskNodeStep(AskNodeOpts{Question: "Which db?", Options: []string{"SQLite", "Postgres"}, Recommend: "SQLite"}, &step)(&g); err != nil {
		t.Fatal(err)
	}
	if err := ReviseStep(step, ProposeOpts{Artifacts: []proto.Artifact{{Name: "x", Text: "x"}}, Use: "u", Why: "w", TLDR: "t", Risks: "none"})(&g); err == nil {
		t.Fatal("a question revised as a proposal")
	}
	if err := ReviseQuestionStep(step, QuestionOpts{})(&g); err == nil {
		t.Fatal("a revise with nothing")
	}
	trial := g.Clone() // a refused edit leaves its copy half done; the host edits a copy (planEdit)
	if err := ReviseQuestionStep(step, QuestionOpts{Options: []string{"Redis", "Postgres"}})(&trial); err == nil || !strings.Contains(err.Error(), "--recommend") {
		t.Fatalf("the recommended option dropped: %v", err)
	}
	asks := OpenAsks(DirState(t.TempDir()), "")
	was, err := StepAsk(g.Get(step), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	was.Session = "p"
	first := asks.Put("alice", was)
	if err := ReviseQuestionStep(step, QuestionOpts{Question: "Which store for the cache?", Options: []string{"SQLite", "Redis"}})(&g); err != nil {
		t.Fatal(err)
	}
	n := g.Get(step)
	if n.Title != "Which store for the cache?" || planfile.Ask(n) != "Which store for the cache?" || planfile.Meta(n, planfile.MetaOptions) != "SQLite, Redis" {
		t.Fatalf("the step: %s %+v", n.Title, n.Meta)
	}
	now, err := StepAsk(n, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	now.Session, now.Revises, now.RevisedBy = "p", step, "discussion"
	got, err := asks.PutAsk("alice", now)
	if err != nil || got.ID != first.ID || AskVersion(got) != 2 || len(got.Edits) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if l := EditLine(got.Edits[0]); !strings.Contains(l, "question "+first.ID) || !strings.Contains(l, `question "Which db?" → "Which store for the cache?"`) {
		t.Fatalf("the edit: %s", l)
	}
	now.Artifacts, now.Revises = []proto.Artifact{{Name: "x", Text: "x"}}, step
	if _, err := asks.PutAsk("alice", now); err == nil {
		t.Fatal("a proposal revised a question")
	}
}
