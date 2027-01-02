package dund

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A proposal's chat's reading of the person's words is kept only when the
// words are the person's: sent from their own client to the session (the
// chat), never an agent's or a program's.
// Approved is then their answer: the plan-answer control, and the
// decision cites the message.
func TestProposalInterpret_OnlyThePersonsOwnWords(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	ses, _ := svc.Get(alice, a1)
	writePlan(t, ws, a1, "blocked")
	id := askOn(t, svc, ses, proto.StepAsk{Step: "1", Kind: proto.AskApprove, Question: "Post it?",
		Artifacts: []proto.Artifact{{Name: "post", Text: "Friday."}}, Use: "post to #team"})
	req := func(words string) proto.PeerReply {
		return svc.peerOp(ses, nil, proto.PeerRequest{Op: "proposal_interpret", Proposal: &proto.ProposalQuery{ID: "1",
			Interpret: &proto.Interpretation{As: proto.InterpretApproved, Message: "m-3", Words: words, By: "agent #1"}}})
	}
	if rep := req("go"); rep.Error == "" || !strings.Contains(rep.Error, "not among what the person said") {
		t.Fatalf("nothing said yet: %+v", rep)
	}
	// A program's message is not the person's.
	if err := svc.Send(alice, a1, proto.NewCommand("", &proto.User{Content: "go", Auto: true})); err != nil {
		t.Fatal(err)
	}
	if rep := req("go"); rep.Error == "" {
		t.Fatalf("a program's words approved it: %+v", rep)
	}
	// A discussion's first message (the desk's _dun/discuss say) is the
	// person's too.
	if err := svc.Send(alice, a1, proto.NewCommand("", &proto.ControlCmd{ID: "discuss", Action: `{"step":"1","start":true,"say":"Ship the draft as is."}`})); err != nil {
		t.Fatal(err)
	}
	if !svc.heard.Said(a1, "ship the draft") {
		t.Fatal("a discussion's first message is not in the heard record")
	}
	if err := svc.Send(alice, a1, proto.NewCommand("", &proto.User{Content: "Looks right. Go, post it."})); err != nil {
		t.Fatal(err)
	}
	rep := req("go, post it")
	if rep.Error != "" || !strings.Contains(rep.Name, "step 1") {
		t.Fatalf("the person's words: %+v", rep)
	}
	ctl := waitRecord(t, sp, "control "+a1+": plan-answer")
	if !strings.Contains(ctl, `"closes":"done"`) || !strings.Contains(ctl, "read by its chat") {
		t.Fatalf("control: %q", ctl)
	}
	st := svc.asks.Status(a1, id, nil)
	if st.Status != proto.ProposalApproved || !strings.Contains(st.Note, "(the person's message m-3)") {
		t.Fatalf("status: %+v", st)
	}
}

// The person's words survive a dund restart: initPlans loads Heard
// from the same directory, so Said answers the same after New again.
func TestHeard_SurvivesDundRestart(t *testing.T) {
	sp := &fakeSpawner{}
	dir := t.TempDir()
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	a1, _ := svc.Create(alice, t.TempDir(), nil, "")
	if err := svc.Send(alice, a1, proto.NewCommand("", &proto.User{Content: "Looks right. Go, post it."})); err != nil {
		t.Fatal(err)
	}
	if !svc.heard.Said(a1, "go, post it") {
		t.Fatal("the person's words not heard before restart")
	}
	svc.Close()
	svc2, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	if !svc2.heard.Said(a1, "go, post it") || svc2.heard.Said("another", "go, post it") {
		t.Fatal("heard record did not survive restart")
	}
}
