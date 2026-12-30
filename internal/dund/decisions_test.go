package dund

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// An engine's decision (peer op decide: a brief's or its own) is kept for
// its session's principal and listed to them, newest first, never to
// another; an engine claims no source of dund's own (ask, deadline).
func TestDecide_FromAnEngineIsListedToItsPrincipal(t *testing.T) {
	svc, err := New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	a1, _ := svc.Create(alice, t.TempDir(), nil, "")
	b1, _ := svc.Create(bob, t.TempDir(), nil, "")
	from, _ := svc.Get(alice, a1)
	other, _ := svc.Get(bob, b1)
	for _, src := range []string{proto.DecisionAsk, proto.DecisionDeadline} {
		if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "q?", Choice: "c", Source: src}}); r.Error == "" {
			t.Fatalf("an engine claimed source %s: %+v", src, r)
		}
	}
	r1 := svc.peerOp(from, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "Your ask left out the date range: fill it in?",
		Choice: "Filled in the date range", Source: proto.DecisionBrief, Evidence: []string{"/p/ask-rewrite.md"}, Session: b1}})
	r2 := svc.peerOp(from, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "Which date format?", Choice: "ISO 8601", Why: "the importer parses ISO", Source: proto.DecisionAgent}})
	rb := svc.peerOp(other, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "Tabs?", Choice: "spaces", Why: "the repo's", Source: proto.DecisionAgent}})
	if r1.Error != "" || r2.Error != "" || rb.Error != "" || r1.ID == "" {
		t.Fatalf("%+v %+v %+v", r1, r2, rb)
	}
	l := svc.PlanList(alice)
	if len(l.Decisions) != 2 || l.Decisions[0].ID != r2.ID || l.Decisions[1].ID != r1.ID {
		t.Fatalf("alice's, newest first: %+v", l.Decisions)
	}
	if d := l.Decisions[1]; d.Session != a1 || d.Source != proto.DecisionBrief || d.Evidence[0] != "/p/ask-rewrite.md" {
		t.Fatalf("the brief's, on the asking session (not the one it named): %+v", d)
	}
	if l := svc.PlanList(bob); len(l.Decisions) != 1 || l.Decisions[0].ID != rb.ID {
		t.Fatalf("bob's: %+v", l.Decisions)
	}
}

// A switch to the fallback the engine made at a deadline (on deadline:
// alternate) is a decision made for the person, of source deadline; a
// refused one is not (TestDeadline_RefusedSwitchAsksThePerson asks them).
func TestDeadline_SwitchMadeIsADecision(t *testing.T) {
	sp := &fakeSpawner{}
	sp.deadlineOK.Store(true)
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	id, _ := svc.Create(alice, ws, nil, "")
	sdir := plansvc.DunSessionDir("", id)
	if err := os.RemoveAll(sdir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close(); _ = os.RemoveAll(sdir) }) // closed first: nothing of it writes there after
	writePlanJSON(t, ws, id, `{"graph":{"goal":"Ship","nodes":[`+
		`{"id":"1","title":"Wait for the release build","status":"doing","done_when":"green","meta":{"deadline":"2020-01-02 17:00","on deadline":"alternate","fallback":"2"}},`+
		`{"id":"2","title":"Build it by hand","status":"blocked","why":"the fallback","done_when":"up","meta":{"blocked by":"step 1"}}]}}`)
	svc.live.Sync(id)
	testwait.Until(t, "the switch's decision", 0, func() bool { return len(svc.PlanList(alice).Decisions) == 1 })
	d := svc.PlanList(alice).Decisions[0]
	if d.Source != proto.DecisionDeadline || d.Session != id || d.Step != "1" || !strings.Contains(d.Choice, "switched to step 2") {
		t.Fatalf("%+v", d)
	}
}
