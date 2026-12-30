package dund

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/proto"
)

// ownerOf starts a coordinator and a plan owner it spawned, the owner's
// plan two steps blocked on asks: the coordinator, its folder, and the
// owner.
func ownerOf(t *testing.T) (*Service, *fakeSpawner, *session, string, *session) {
	t.Helper()
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	coord, _ := svc.Get(alice, a1)
	owner := askOwner(t, svc, coord)
	return svc, sp, coord, ws, owner
}

// askOwner is a plan owner from spawned, its plan's steps 1 and 2
// blocked on it.
func askOwner(t *testing.T, svc *Service, from *session) *session {
	t.Helper()
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan"}})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	owner, _ := svc.Get(alice, rep.ID)
	blocked := func(id, title string) map[string]any {
		return map[string]any{"id": id, "title": title, "status": "blocked", "done_when": "`true`", "why": "asked",
			"meta": map[string]string{"blocked by": "you"}}
	}
	b, _ := json.Marshal(map[string]any{"graph": map[string]any{"goal": "ship it",
		"nodes": []any{blocked("1", "Pick the db"), blocked("2", "Publish")}}})
	writePlanJSON(t, owner.workspace, owner.id, string(b))
	return owner
}

var dbAsk = proto.StepAsk{Step: "1", Kind: proto.AskChoose, Question: "Which db?", Options: []proto.StepAskOption{{Label: "SQLite"}, {Label: "Postgres"}}}

// Owner first: a spawned owner's ask is a record addressed to its
// spawner, whose notice names its id; Waiting on you lists it as waiting
// on the spawner, and the person cannot answer it. A message that names
// no id answers nothing.
func TestAskUp_AddressedToTheSpawner(t *testing.T) {
	svc, sp, coord, _, owner := ownerOf(t)
	rep := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &dbAsk})
	if rep.Error != "" || rep.Asked == nil || rep.Asked.To != coord.id {
		t.Fatalf("plan_ask: %+v", rep)
	}
	id := rep.ID
	got := waitRecord(t, sp, "waking notice "+coord.id+": [dun] ")
	if !strings.Contains(got, "ask:"+id) || !strings.Contains(got, "asks: step 1: Which db?") || !strings.Contains(got, "dunctl answer "+id+" --choice") {
		t.Fatalf("the spawner's notice: %q", got)
	}
	l := svc.PlanList(alice)
	if len(l.Asks) != 1 || l.Asks[0].To != coord.id || l.Asks[0].ToName == "" {
		t.Fatalf("Waiting on you: %+v", l.Asks)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id, Choice: "SQLite"}); err == nil || !strings.Contains(err.Error(), "not on you") {
		t.Fatalf("the person answered the spawner's ask: %v", err)
	}
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "msg", To: owner.id, Text: "SQLite, I think"}); r.Error != "" || r.Sent != "" {
		t.Fatalf("a plain message: %+v", r)
	}
	if rec := svc.asks.Record(owner.id); len(rec.Open) != 1 {
		t.Fatalf("a message with no id answered it: %+v", rec)
	}
	// An ask step's owner asks the person: its spawner forwarded the
	// question when it delegated the step.
	mine := proto.StepAsk{Step: "2", Kind: proto.AskClarify, Question: "Which name?", Owner: &proto.AskOwner{Session: owner.id, Step: "2"}}
	if r := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &mine}); r.Error != "" || r.Asked == nil || r.Asked.To != "" {
		t.Fatalf("an ask step's owner's: %+v", r)
	}
}

// Two open asks with one spawner: each answer names its id and takes its
// own; a second answer to the same id is refused by name; a session the
// ask does not wait on is refused.
func TestAskUp_EachAnsweredByItsID(t *testing.T) {
	svc, sp, coord, _, owner := ownerOf(t)
	one := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &dbAsk}).ID
	pub := proto.StepAsk{Step: "2", Kind: proto.AskClarify, Question: "Publish where?"}
	two := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &pub}).ID
	if r := svc.peerOp(owner, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: one, Choice: "SQLite"}}); !strings.Contains(r.Error, "not on this session") {
		t.Fatalf("the asker answered its own: %+v", r)
	}
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "msg", To: owner.id, Text: "ask:" + two + " the docs site"}); r.Error != "" || !strings.HasPrefix(r.Sent, "ask:"+two+" answered") {
		t.Fatalf("the message naming %s: %+v", two, r)
	}
	ctl := waitRecord(t, sp, "control "+owner.id+": plan-answer")
	if !strings.Contains(ctl, `"step":"2"`) {
		t.Fatalf("the second ask's control: %q", ctl)
	}
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: one, Choice: "SQLite"}}); r.Error != "" || !strings.Contains(r.Sent, `chose "SQLite"`) {
		t.Fatalf("the first by its id: %+v", r)
	}
	r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: one, Choice: "Postgres"}})
	if !strings.Contains(r.Error, "ask:"+one) || !strings.Contains(r.Error, errNoAsk.Error()) {
		t.Fatalf("a duplicate answer: %+v", r)
	}
	msg := waitRecord(t, sp, "user "+owner.id+": [dun] step 1 ")
	if !strings.Contains(msg, `chose "SQLite"`) || strings.Contains(msg, "you chose") {
		t.Fatalf("the owner's message: %q", msg)
	}
}

// A proposal waits on the spawner, which cannot approve it: it forwards
// it, which changes To and copies nothing, and the child's step is
// blocked by the person now. The person approves the child's own record,
// and the child's step moves.
func TestAskUp_ForwardedProposalThePersonApproves(t *testing.T) {
	svc, sp, coord, _, owner := ownerOf(t)
	prop := proto.StepAsk{Step: "2", Kind: proto.AskApprove, Question: "post to #team", Use: "post to #team",
		Artifacts: []proto.Artifact{{Name: "post", Text: "Friday."}}}
	id := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &prop}).ID
	yes := true
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: id, Approve: &yes}}); !strings.Contains(r.Error, "only the person approves it") {
		t.Fatalf("the spawner approved: %+v", r)
	}
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: id, Forward: "it posts to the team"}}); r.Error != "" || !strings.Contains(r.Sent, "forwarded to the person") {
		t.Fatalf("the forward: %+v", r)
	}
	// The child's step is blocked by who has the ask now: the person.
	if blk := waitRecord(t, sp, "control "+owner.id+": plan-block"); !strings.Contains(blk, `"step":"2"`) || !strings.Contains(blk, `"by":"you"`) {
		t.Fatalf("the child's step re-blocked: %q", blk)
	}
	l := svc.PlanList(alice)
	if len(l.Asks) != 1 || l.Asks[0].ID != id || l.Asks[0].Session != owner.id || l.Asks[0].To != "" || !strings.Contains(l.Asks[0].ToWhy, "forwarded by") {
		t.Fatalf("Waiting on you: %+v", l.Asks)
	}
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: id, Reject: true}}); !strings.Contains(r.Error, "waits on the person") {
		t.Fatalf("the spawner after its forward: %+v", r)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: id, Approve: &yes}); err != nil {
		t.Fatal(err)
	}
	ctl := waitRecord(t, sp, "control "+owner.id+": plan-answer")
	if !strings.Contains(ctl, `"step":"2"`) || !strings.Contains(ctl, `"closes":"done"`) {
		t.Fatalf("the child's step: %q", ctl)
	}
	if st := svc.asks.Status(owner.id, id, nil); st.Status != proto.ProposalApproved {
		t.Fatalf("the child's record: %+v", st)
	}
}

// A hop is passed over on an event, here the spawner gone: the ask
// goes up, to the person, its words saying why. A slow one (its engine
// held before it reads its input) keeps the ask, listed as waiting on it.
func TestAskUp_GoneHopPassedOverSlowOneKept(t *testing.T) {
	svc, sp, coord, _, owner := ownerOf(t)
	id := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &dbAsk}).ID

	// Slow: a second owner's spawner (the first owner) stopped, its next
	// engine held before it reads.
	mid := owner
	child := askOwner(t, svc, mid)
	mid.stop()
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) }) // before svc.Close
	sp.mu.Lock()
	sp.gate = gate
	sp.mu.Unlock()
	slow := svc.peerOp(child, nil, proto.PeerRequest{Op: "plan_ask", Ask: &dbAsk}).ID
	if l := svc.PlanList(alice); !hasAsk(l.Asks, slow, mid.id) {
		t.Fatalf("the slow hop's ask: %+v", l.Asks)
	}

	// The spawner alone gone (forgetOne: Forget cascades to its children
	// since 6c, so this is a spawner an older dund's registry lost).
	if err := svc.forgetOne(alice, coord.id, nil); err != nil {
		t.Fatal(err)
	}
	l := svc.PlanList(alice)
	if !hasAsk(l.Asks, id, "") || !hasAsk(l.Asks, slow, mid.id) {
		t.Fatalf("after the spawner went: %+v", l.Asks)
	}
	for _, a := range l.Asks {
		if a.ID == id && !strings.HasSuffix(a.ToWhy, " is gone (deleted)") {
			t.Fatalf("why: %+v", a)
		}
	}
}

// The spawner's engine does not start (its folder is gone): the event
// passes the ask to the next parent, naming why.
func TestAskUp_EngineThatWontStartPassedOver(t *testing.T) {
	svc, sp, coord, _, mid := ownerOf(t)
	child := askOwner(t, svc, mid)
	mid.stop()
	if err := os.RemoveAll(mid.workspace); err != nil {
		t.Fatal(err)
	}
	id := svc.peerOp(child, nil, proto.PeerRequest{Op: "plan_ask", Ask: &dbAsk}).ID
	testwait.Until(t, "the ask goes up to the coordinator", 0, func() bool {
		r, ok := svc.asks.ByID(id)
		return ok && r.To == coord.id
	})
	got := waitRecord(t, sp, "waking notice "+coord.id+": [dun] ")
	if !strings.Contains(got, "is gone (its engine did not start: the workspace "+mid.workspace+" no longer exists") || !strings.Contains(got, "ask:"+id) {
		t.Fatalf("the next parent's notice: %q", got)
	}
}

func hasAsk(asks []proto.StepAsk, id, to string) bool {
	for _, a := range asks {
		if a.ID == id {
			return a.To == to
		}
	}
	return false
}

// From inside a session, no ask that waits on the person is answered, a
// plain question too: the answer would be recorded as the person's. The
// person's own client answers it; a parent still answers the ask that
// waits on it, over ask_answer.
func TestPlanAnswerFrom_InsideASessionAnswersNoneOfThePersons(t *testing.T) {
	svc, _, coord, ws, owner := ownerOf(t)
	inSessionProc(t) // pid 100 runs for a session; 300 does not
	_ = os.MkdirAll(filepath.Join(procRoot, "300"), 0o755)
	_ = os.WriteFile(filepath.Join(procRoot, "300", "environ"), []byte("PATH=/bin\x00"), 0o600)
	_ = os.WriteFile(filepath.Join(procRoot, "300", "stat"), []byte("300 (dun) S 1 0"), 0o600)

	// The coordinator's own plain question, to the person.
	writePlan(t, ws, coord.id, "blocked")
	mine := askOn(t, svc, coord, answerAsk)
	if _, err := svc.PlanAnswerFrom(alice, 100, proto.PlanAnswer{ID: mine, Choice: "B"}); !errors.Is(err, errInSession) {
		t.Fatalf("a plain question answered from inside a session: %v", err)
	}
	if _, err := svc.PlanAnswerFrom(alice, 300, proto.PlanAnswer{ID: mine, Choice: "B"}); err != nil {
		t.Fatalf("the person's client: %v", err)
	}

	// The owner's ask waits on its spawner, which answers it.
	up := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &dbAsk}).ID
	if r := svc.peerOp(coord, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: up, Choice: "SQLite"}}); r.Error != "" || !strings.Contains(r.Sent, `chose "SQLite"`) {
		t.Fatalf("the parent's answer: %+v", r)
	}
}
