package dund

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// writePlan writes session id's plan sidecar: step 1 with status st1
// (blocked: by you), step 2 todo needing it.
func writePlan(t *testing.T, ws, id, st1 string) {
	t.Helper()
	f := harness.PlanFile(harness.SessionFile(ws, id))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	one := map[string]any{"id": "1", "title": "Hero image", "status": st1, "done_when": "`true`", "details": "the landing page's hero",
		"meta": map[string]string{"files": "site/hero.png"}}
	if st1 == "blocked" {
		one["why"] = "Which?"
		one["meta"] = map[string]string{"blocked by": "you", "files": "site/hero.png"}
	}
	b, _ := json.Marshal(map[string]any{"graph": map[string]any{"goal": "launch the beta", "nodes": []any{one,
		map[string]any{"id": "2", "title": "Open sign-ups", "status": "todo", "done_when": "`true`", "needs": []string{"1"}}}}})
	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func askOn(t *testing.T, svc *Service, from *session, a proto.StepAsk) string {
	t.Helper()
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_ask", Ask: &a})
	if rep.Error != "" || rep.ID == "" {
		t.Fatalf("plan_ask: %+v", rep)
	}
	return rep.ID
}

var answerAsk = proto.StepAsk{Step: "1", Kind: proto.AskChoose, Question: "Which?", Why: "B is cheaper; I recommend it",
	Options: []proto.StepAskOption{{Label: "A"}, {Label: "B", Detail: "cheaper"}}, Recommend: "B"}

// An ask is kept by session and step, listed with its plan, answered once
// (the control that records it, then the message), and gone when its step
// leaves [!], when dund restarts it is still there, and a forgotten
// session's go with it.
func TestPlanAsk_KeptListedAnswered(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	writePlan(t, ws, a1, "blocked")
	id := askOn(t, svc, from, answerAsk)

	l := svc.PlanList(alice)
	if len(l.Plans) != 1 || len(l.Asks) != 1 {
		t.Fatalf("listing: %+v", l)
	}
	p := l.Plans[0]
	if p.Goal != "launch the beta" || p.Closed != 0 || p.Total != 2 || p.Asks != 1 || p.Steps[0].Ask != proto.AskChoose ||
		p.Steps[0].BlockedBy != "you" || p.Steps[0].DoneWhen != "`true`" || p.Steps[0].Body != "the landing page's hero" ||
		len(p.Steps[0].Files) != 1 || len(p.Steps[1].Needs) != 1 {
		t.Fatalf("plan: %+v", p)
	}
	if a := l.Asks[0]; a.ID != id || a.Session != a1 || a.Why != answerAsk.Why || !strings.HasPrefix(a.At, "20") {
		t.Fatalf("ask: %+v", a)
	}
	if bob := svc.PlanList("bob"); len(bob.Plans)+len(bob.Asks) != 0 {
		t.Fatalf("another's: %+v", bob)
	}

	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id, Choice: "C"}); err == nil || !strings.Contains(err.Error(), "not one of the options") {
		t.Fatalf("a wrong choice: %v", err)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id}); err == nil {
		t.Fatal("an empty answer went")
	}
	got, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id, Choice: "B", Note: "go"})
	if err != nil || got.Sent != `step 1: you chose "B", and wrote: go` {
		t.Fatalf("answer: %+v %v", got, err)
	}
	ctl := waitRecord(t, sp, "control "+a1+": plan-answer")
	if !strings.Contains(ctl, `"step":"1"`) || !strings.Contains(ctl, `you chose \"B\"`) {
		t.Fatalf("control: %q", ctl)
	}
	msg := waitRecord(t, sp, "user "+a1+": [dun] step 1 ")
	if !strings.Contains(msg, `you chose "B", and wrote: go`) || !strings.Contains(msg, "is unblocked") {
		t.Fatalf("message: %q", msg)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id, Choice: "B"}); !errors.Is(err, errNoAsk) {
		t.Fatalf("answered twice: %v", err)
	}
	// Kept closed, answered, with what happened after: its step now (docs/asks.md "Closed asks").
	if l := svc.PlanList(alice); len(l.Closed) != 1 || l.Closed[0].ID != id || l.Closed[0].Status != proto.AskAnswered || l.Closed[0].Answer == nil ||
		l.Closed[0].Answer.Words != got.Sent || l.Closed[0].Answer.Choice != "B" || l.Closed[0].Outcome == nil || l.Closed[0].Outcome.Status != "blocked" {
		t.Fatalf("the answered ask: %+v", l.Closed)
	}

	// The step moves on without an answer: the ask is gone, kept closed with no answer.
	id2 := askOn(t, svc, from, answerAsk)
	writePlan(t, ws, a1, "doing")
	if l := svc.PlanList(alice); len(l.Asks) != 0 || l.Plans[0].Asks != 0 || len(l.Closed) != 2 || l.Closed[1].ID != id2 || l.Closed[1].Status != proto.ProposalDropped ||
		l.Closed[1].Outcome == nil || l.Closed[1].Outcome.Status != "doing" {
		t.Fatalf("after the step moved on: %+v", l)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id2, Choice: "A"}); !errors.Is(err, errNoAsk) {
		t.Fatalf("a cancelled ask: %v", err)
	}

	// Kept across a restart; a forgotten session's asks go with it.
	writePlan(t, ws, a1, "blocked")
	askOn(t, svc, from, answerAsk)
	dir := svc.dir
	svc.Close()
	svc2, err := New(dir, &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if l := svc2.PlanList(alice); len(l.Asks) != 1 {
		t.Fatalf("after a restart: %+v", l)
	}
	if err := svc2.Forget(alice, a1); err != nil {
		t.Fatal(err)
	}
	if n := len(svc2.asks.All()); n != 0 {
		t.Fatalf("a forgotten session's asks: %d", n)
	}
}

// The agent closes the person's question itself, [x] with an account
// (i_1mamp6na61p9ep3thss6mc, sims S17 and S12): the ask no longer waits,
// and the decision is in the listing's closed ones, decided for the
// person with the account as the decision, not lost.
func TestPlanAsk_ClosedByItsAgentIsDecidedForThePerson(t *testing.T) {
	svc, err := New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	writePlan(t, ws, a1, "blocked")
	id := askOn(t, svc, from, answerAsk)
	if l := svc.PlanList(alice); len(l.Asks) != 1 {
		t.Fatalf("the question waits: %+v", l)
	}
	f := harness.PlanFile(harness.SessionFile(ws, a1))
	b, _ := json.Marshal(map[string]any{"graph": map[string]any{"goal": "launch the beta", "nodes": []any{
		map[string]any{"id": "1", "title": "Hero image", "status": "done", "done_when": "`true`", "account": "B: it is cheaper, as the person said"},
		map[string]any{"id": "2", "title": "Open sign-ups", "status": "todo", "done_when": "`true`", "needs": []string{"1"}}}}})
	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}
	l := svc.PlanList(alice)
	if len(l.Asks) != 0 {
		t.Fatalf("a closed step's question does not wait: %+v", l.Asks)
	}
	if len(l.Closed) != 1 || l.Closed[0].ID != id || l.Closed[0].Status != proto.AskDecided ||
		l.Closed[0].Account != "B: it is cheaper, as the person said" || l.Closed[0].Question != "Which?" {
		t.Fatalf("the decision is kept, decided for the person: %+v", l.Closed)
	}
	if len(l.Decisions) != 1 || l.Decisions[0].Source != proto.DecisionAsk || l.Decisions[0].Ask != id || l.Decisions[0].Choice != "B: it is cheaper, as the person said" {
		t.Fatalf("listed as a decision made for the person (F13): %+v", l.Decisions)
	}
}

// Only the person answers: an engine has no peer op to answer an ask (the
// fork's dunctl plan answer went with the fork); an answer to a proposal
// from a process run inside a session, or one descended from it, is
// refused; and a proposal's status is told only to the session that made
// it, from dund's record of the person's answer.
func TestPlanAnswer_OnlyThePerson(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	a2, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	other, _ := svc.Get(alice, a2)
	writePlan(t, ws, a1, "blocked")
	arts := []proto.Artifact{{Name: "reply", Text: "hi"}}
	id := askOn(t, svc, from, proto.StepAsk{Step: "1", Kind: proto.AskApprove, Question: "reply in #eng", Use: "reply in #eng", Artifacts: arts})
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_answer"}); !strings.Contains(r.Error, "unknown peer op") {
		t.Fatalf("an engine answered: %+v", r)
	}
	status := func(s *session) string {
		r := svc.peerOp(s, nil, proto.PeerRequest{Op: "proposal_status", Proposal: &proto.ProposalQuery{ID: id}})
		if r.Proposal == nil {
			t.Fatalf("status: %+v", r)
		}
		return r.Proposal.Status
	}
	if st := status(from); st != proto.ProposalPending {
		t.Fatalf("pending: %s", st)
	}
	// A fake /proc: 100 runs for a session, 200 is its child (a shell's dun).
	proc := t.TempDir()
	for pid, f := range map[string][2]string{
		"100": {"PATH=/bin\x00DUN_SESSION_TOKEN=tok\x00", "100 (bash) S 1 0"},
		"200": {"PATH=/bin\x00", "200 (dun (tui)) S 100 0"},
		"300": {"PATH=/bin\x00", "300 (dun) S 1 0"},
	} {
		_ = os.MkdirAll(filepath.Join(proc, pid), 0o755)
		_ = os.WriteFile(filepath.Join(proc, pid, "environ"), []byte(f[0]), 0o600)
		_ = os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(f[1]), 0o600)
	}
	old := procRoot
	procRoot = proc
	t.Cleanup(func() { procRoot = old })
	yes := true
	for _, pid := range []int{100, 200} {
		if _, err := svc.PlanAnswerFrom(alice, pid, proto.PlanAnswer{ID: id, Approve: &yes}); !errors.Is(err, errInSession) {
			t.Fatalf("pid %d answered: %v", pid, err)
		}
	}
	if st := status(from); st != proto.ProposalPending {
		t.Fatalf("after the refusals: %s", st)
	}
	if _, err := svc.PlanAnswerFrom(alice, 300, proto.PlanAnswer{ID: id, Approve: &yes}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "control "+a1+": plan-answer")
	if st := status(from); st != proto.ProposalApproved {
		t.Fatalf("approved: %s", st)
	}
	if st := status(other); st != proto.ProposalUnknown {
		t.Fatalf("another session is told: %s", st)
	}
	// An approve ask with a doc (an intake list, docs/notes/intake.md) is an
	// approval too: refused from inside a session.
	doc := filepath.Join(ws, "list.md")
	if err := os.WriteFile(doc, []byte("1. new /w/site | a page | done when: it renders\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePlan(t, ws, a1, "blocked")
	lid := askOn(t, svc, from, proto.StepAsk{Step: "1", Kind: proto.AskApprove, Question: "Start these?", Doc: doc})
	if _, err := svc.PlanAnswerFrom(alice, 100, proto.PlanAnswer{ID: lid, Approve: &yes}); !errors.Is(err, errInSession) {
		t.Fatalf("an approve ask answered from inside a session: %v", err)
	}
}
