package dund

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"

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

var answerAsk = proto.StepAsk{Step: "1", Kind: proto.AskAnswer, Question: "Which?", Why: "B is cheaper; I recommend it",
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
	if p.Goal != "launch the beta" || p.Closed != 0 || p.Total != 2 || p.Asks != 1 || p.Steps[0].Ask != proto.AskAnswer ||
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
	msg := waitRecord(t, sp, "user "+a1+": [plan ask] step 1")
	if !strings.Contains(msg, `you chose "B", and wrote: go`) || !strings.Contains(msg, "is unblocked") {
		t.Fatalf("message: %q", msg)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id, Choice: "B"}); !errors.Is(err, errNoAsk) {
		t.Fatalf("answered twice: %v", err)
	}

	// The step moves on without an answer: the ask is gone.
	id2 := askOn(t, svc, from, answerAsk)
	writePlan(t, ws, a1, "doing")
	if l := svc.PlanList(alice); len(l.Asks) != 0 || l.Plans[0].Asks != 0 {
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

var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")

// The discussion: a session forked from the owner's conversation at the
// ask, in the ask's working copy, its sidecar written for its engine, made
// once. A change to the working copy is a revision, and the answer is on
// it: a copy goes to the owner's plan dir. The fork answers only its own
// ask, and only through dund.
func TestPlanFork_WorkingCopyAndRevisions(t *testing.T) {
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
	var lines []byte
	for _, e := range []agent.Entry{{ID: "u1", Kind: agent.KindUser, Content: "make the hero"},
		{ID: "c1", Kind: agent.KindToolCall, ToolCallID: "call-1", ToolName: "exec", Content: `{"command":"dunctl plan ask 1 Pick"}`}} {
		b, _ := json.Marshal(e)
		lines = append(append(lines, b...), '\n')
	}
	if err := os.WriteFile(harness.SessionFile(ws, a1), lines, 0o600); err != nil {
		t.Fatal(err)
	}
	var picks []string
	for _, n := range []string{"a.png", "b.png"} {
		p := filepath.Join(ws, n)
		if err := os.WriteFile(p, png, 0o644); err != nil {
			t.Fatal(err)
		}
		picks = append(picks, p)
	}
	outside := filepath.Join(t.TempDir(), "x.png")
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_ask", Ask: &proto.StepAsk{Step: "1", Kind: proto.AskChoose, Question: "Pick", Picks: []string{picks[0], outside}}}); !strings.Contains(r.Error, "outside") {
		t.Fatalf("an image outside: %+v", r)
	}
	id := askOn(t, svc, from, proto.StepAsk{Step: "1", Kind: proto.AskChoose, Question: "Pick", Picks: picks})
	// The owner's conversation goes on after the ask: the fork is from the ask.
	if err := os.WriteFile(harness.SessionFile(ws, a1), append(lines, []byte(`{"ID":"later","Kind":"user","Content":"later"}`+"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}

	f, err := svc.PlanFork(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(svc.dir, "asks", id)
	if f.Workspace != work {
		t.Fatalf("fork: %+v", f)
	}
	for _, n := range []string{"a.png", "b.png"} {
		if _, err := os.Stat(filepath.Join(work, n)); err != nil {
			t.Fatalf("working copy: %v", err)
		}
	}
	file := harness.SessionFile(work, f.Session)
	var st proto.AskForkState
	if b, err := os.ReadFile(harness.AskForkFile(file)); err != nil || json.Unmarshal(b, &st) != nil || st.Ask != id || st.Owner != a1 || st.Work != work {
		t.Fatalf("sidecar: %+v %v", st, err)
	}
	tr, _ := os.ReadFile(file)
	if s := string(tr); !strings.Contains(s, "make the hero") || strings.Contains(s, `"later"`) ||
		!strings.Contains(s, `"ToolCallID":"call-1"`) || !strings.Contains(s, `"Kind":"tool_result"`) || !strings.Contains(s, "[ask discussion]") {
		t.Fatalf("fork transcript:\n%s", s)
	}
	if again, err := svc.PlanFork(alice, id); err != nil || again.Session != f.Session {
		t.Fatalf("again: %+v %v", again, err)
	}

	// No change yet: revision 0, the original picks.
	if a := svc.PlanList(alice).Asks[0]; a.Rev != 0 || a.Fork != f.Session || a.Work != work || len(a.Picks) != 2 {
		t.Fatalf("before a revision: %+v", a)
	}
	// The fork adds a variant: revision 1.
	if err := os.WriteFile(filepath.Join(work, "c.png"), png, 0o600); err != nil {
		t.Fatal(err)
	}
	a := svc.PlanList(alice).Asks[0]
	if a.Rev != 1 || len(a.Picks) != 3 || filepath.Base(a.Picks[2]) != "c.png" || strings.Join(a.OriginalPicks, ",") != "a.png,b.png" {
		t.Fatalf("revision 1: %+v", a)
	}
	if a := svc.PlanList(alice).Asks[0]; a.Rev != 1 {
		t.Fatalf("listed again, no change: rev %d", a.Rev)
	}

	// Another session cannot answer it; the fork answers its own, dry first.
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_answer", Answer: &proto.PlanAnswer{Pick: new(int)}}); !strings.Contains(r.Error, "closed") {
		t.Fatalf("not the fork: %+v", r)
	}
	fork, _ := svc.Get(alice, f.Session)
	two := 2
	r := svc.peerOp(fork, nil, proto.PeerRequest{Op: "plan_answer", Answer: &proto.PlanAnswer{Pick: &two, Dry: true}})
	if r.Error != "" || r.Sent != "step 1: you chose image 3 of 3 (revision 1), c.png" {
		t.Fatalf("dry: %+v", r)
	}
	if n := len(svc.PlanList(alice).Asks); n != 1 {
		t.Fatal("a dry answer took the ask")
	}
	r = svc.peerOp(fork, nil, proto.PeerRequest{Op: "plan_answer", Answer: &proto.PlanAnswer{Pick: &two}})
	if r.Error != "" || !strings.Contains(r.Sent, "the version answered: ") {
		t.Fatalf("answer: %+v", r)
	}
	copied := filepath.Join(planDirOf(ws, a1), "answers", id+"-r1-c.png")
	if _, err := os.Stat(copied); err != nil {
		t.Fatalf("the version answered: %v", err)
	}
	waitRecord(t, sp, "user "+a1+": [plan ask] step 1")
	if r := svc.peerOp(fork, nil, proto.PeerRequest{Op: "plan_answer", Answer: &proto.PlanAnswer{Pick: &two}}); !strings.Contains(r.Error, "the ask is closed") {
		t.Fatalf("after the answer: %+v", r)
	}
}

// A discussion fork never approves an outbox item, even on the person's
// word there (it may pass on a rejection), and never sets an approval's
// fields on any ask.
func TestForkMayAnswer_NoOutboxApproval(t *testing.T) {
	yes := true
	ob := proto.StepAsk{Kind: proto.AskOutbox}
	if err := ForkMayAnswer(ob, proto.PlanAnswer{Approve: &yes, Dry: true}); err == nil {
		t.Fatal("a fork approved an outbox item")
	}
	if err := ForkMayAnswer(ob, proto.PlanAnswer{Reject: true, Note: "too long"}); err != nil {
		t.Fatalf("a rejection: %v", err)
	}
	if err := ForkMayAnswer(proto.StepAsk{Kind: proto.AskApprove}, proto.PlanAnswer{Approve: &yes, Item: "ob-x"}); err == nil {
		t.Fatal("a fork set an outbox item id")
	}
	if err := ForkMayAnswer(proto.StepAsk{Kind: proto.AskApprove}, proto.PlanAnswer{Approve: &yes}); err != nil {
		t.Fatalf("an approve ask: %v", err)
	}
}
