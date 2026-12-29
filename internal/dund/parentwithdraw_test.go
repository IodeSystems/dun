package dund

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// The session that spawned a proposal's owner may withdraw it, by its id
// (docs/decisions.md "Correcting a proposal", decision 3): the owner's
// step is dropped by the control and its model told, the proposal kept
// withdrawn by "parent" and listed closed, not waiting. Any other session
// is refused, a sibling and a grandparent too (the one-dot rule,
// plansvc.MayChange), with the owner named.
func TestProposalWithdraw_ByParent(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	a2, _ := svc.Create(alice, ws, nil, "")
	a3, _ := svc.Create(alice, ws, nil, "")
	a4, _ := svc.Create(alice, ws, nil, "")
	parent, _ := svc.Get(alice, a1)
	grand, _ := svc.Get(alice, a4)
	parent.actMu.Lock()
	parent.spawnedBy = a4
	parent.actMu.Unlock()
	owner, _ := svc.Get(alice, a2)
	other, _ := svc.Get(alice, a3)
	owner.actMu.Lock()
	owner.spawnedBy = a1
	owner.actMu.Unlock()
	writePlan(t, ws, a2, "blocked")
	id := askOn(t, svc, owner, proto.StepAsk{Step: "1", Kind: proto.AskApprove, Question: "Post it?",
		Artifacts: []proto.Artifact{{Name: "post", Text: "Friday."}}, Use: "post to #team"})

	req := func(from *session, reason string) proto.PeerReply {
		return svc.peerOp(from, nil, proto.PeerRequest{Op: "proposal_withdraw", Proposal: &proto.ProposalQuery{ID: id, By: "parent", Withdraw: reason}})
	}
	for _, by := range []*session{other, grand} {
		if rep := req(by, "not wanted"); !strings.Contains(rep.Error, a2+"#1 is "+a2+"'s, not "+by.id+"'s") || !strings.Contains(rep.Error, "Message "+a2) {
			t.Fatalf("%s withdrew it: %+v", by.id, rep)
		}
	}
	if rep := req(parent, "the team does not need it"); rep.Error != "" || rep.ID != id {
		t.Fatalf("the parent's withdrawal: %+v", rep)
	}
	ctl := waitRecord(t, sp, "control "+a2+": plan-answer")
	if !strings.Contains(ctl, `"step":"1"`) || !strings.Contains(ctl, "withdrawn: the team does not need it") || !strings.Contains(ctl, `"closes":"dropped"`) {
		t.Fatalf("control: %q", ctl)
	}
	msg := waitRecord(t, sp, "user "+a2+": [dun] step 1 ")
	if !strings.Contains(msg, "The session that started you withdrew the proposal: the team does not need it.") {
		t.Fatalf("message: %q", msg)
	}
	st := svc.asks.Status(a2, id, nil)
	if st.Status != proto.ProposalWithdrawn {
		t.Fatalf("status: %+v", st)
	}
	cl := svc.asks.Closed()
	if len(cl) != 1 || cl[0].ID != id || cl[0].Status != proto.ProposalWithdrawn || cl[0].Edits[len(cl[0].Edits)-1].By != "parent" {
		t.Fatalf("closed: %+v", cl)
	}
	if _, ok := svc.asks.Get(alice, id); ok {
		t.Fatal("still open")
	}
	writePlan(t, ws, a2, "dropped")
	if l := svc.PlanList(alice); len(l.Asks) != 0 || len(l.Closed) != 1 || l.Closed[0].Status != proto.ProposalWithdrawn {
		t.Fatalf("listing: asks %+v closed %+v", l.Asks, l.Closed)
	}
	if rep := req(parent, "again"); rep.Error == "" {
		t.Fatalf("withdrawn twice: %+v", rep)
	}
}
