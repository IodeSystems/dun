package dund

import (
	"os"
	"strings"
	"testing"
	"time"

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
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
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
	if d := l.Decisions[1]; d.Workspace != ws {
		t.Fatalf("listed with its session's folder (it has no plan to name it by): %+v", d)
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

// The person's reversal reaches the deciding session as a work item
// naming the decision, woken as their message, and marks the record
// reversed, by whom and their words. Refused, and nothing sent or marked:
// from a process inside a session (the person's, as an approval), for
// another principal's decision, with no words, and a second time.
func TestDecisionReverse_ReachesTheDecidingSession(t *testing.T) {
	sp := &fakeSpawner{pidBase: 4000}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	a1, _ := svc.Create(alice, t.TempDir(), nil, "")
	from, _ := svc.Get(alice, a1)
	r := svc.peerOp(from, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "Which date format?", Choice: "ISO 8601", Why: "the importer parses ISO", Step: "2", Source: proto.DecisionAgent}})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	from.mu.Lock()
	pid := from.eng.(pider).PID()
	from.mu.Unlock()
	insideProc(t, pid, a1)
	reversed := func() bool { d, _ := svc.asks.Decision(alice, r.ID); return d.Reversed != nil }
	for _, c := range []struct {
		who  string
		pid  int
		says string
		want string
	}{
		{alice, 5000, "use US dates", "not from inside a session"},
		{alice, 7000, "use US dates", "not from inside a session"},
		{bob, 0, "use US dates", "no such decision"},
		{alice, 0, "  ", "needs your words"},
	} {
		if _, err := svc.DecisionReverseFrom(c.who, c.pid, proto.DecisionReverse{ID: r.ID, Words: c.says}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s from %d: %v", c.who, c.pid, err)
		}
	}
	if reversed() || strings.Contains(strings.Join(sp.received(), "\n"), "reverses ") {
		t.Fatalf("a refused reversal was sent or kept:\n%s", strings.Join(sp.received(), "\n"))
	}
	got, err := svc.DecisionReverseFrom(alice, 0, proto.DecisionReverse{ID: r.ID, Words: "use US dates"})
	if err != nil || !strings.Contains(got.Sent, "reverses decision "+r.ID+" (step 2)") {
		t.Fatalf("%+v %v", got, err)
	}
	testwait.Until(t, "the reversal at the deciding session", 0, func() bool {
		return strings.Contains(strings.Join(sp.received(), "\n"), "reverses "+a1+": "+r.ID+" use US dates")
	})
	if all := strings.Join(sp.received(), "\n"); !strings.Contains(all, "wake=true: [dun] The person reverses decision "+r.ID) {
		t.Fatalf("not woken with the decision named:\n%s", all)
	}
	d, _ := svc.asks.Decision(alice, r.ID)
	if d.Reversed == nil || d.Reversed.By != alice || d.Reversed.Words != "use US dates" {
		t.Fatalf("the record: %+v", d)
	}
	if l := svc.PlanList(alice); l.Decisions[0].Reversed == nil {
		t.Fatalf("listed reversed: %+v", l.Decisions)
	}
	if _, err := svc.DecisionReverseFrom(alice, 0, proto.DecisionReverse{ID: r.ID, Words: "again"}); err == nil || !strings.Contains(err.Error(), "reversed already") {
		t.Fatalf("a second reversal: %v", err)
	}
}

// Two reversals of one decision at once: one reaches the session, the
// other is refused before anything is sent, and the agent gets one item.
// A person's reversal is not a peer's message: a full peer budget to the
// session does not stop it.
func TestDecisionReverse_TwoAtOnceOneGoes(t *testing.T) {
	sp := &fakeSpawner{pidBase: 4000}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	a1, _ := svc.Create(alice, t.TempDir(), nil, "")
	from, _ := svc.Get(alice, a1)
	r := svc.peerOp(from, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "Which date format?", Choice: "ISO 8601", Source: proto.DecisionAgent}})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	for i := 0; i < peerRateMax; i++ { // dun's messages to a1 at the peer rate
		if !svc.peerAllow("dun", a1, time.Now()) {
			t.Fatal("the budget filled early")
		}
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, words := range []string{"use US dates", "use UK dates"} {
		go func() {
			<-start
			_, err := svc.DecisionReverseFrom(alice, 0, proto.DecisionReverse{ID: r.ID, Words: words})
			errs <- err
		}()
	}
	close(start)
	var refused []error
	for range 2 {
		if err := <-errs; err != nil {
			refused = append(refused, err)
		}
	}
	if len(refused) != 1 || !(strings.Contains(refused[0].Error(), "on its way") || strings.Contains(refused[0].Error(), "reversed already")) {
		t.Fatalf("one goes, one is refused: %v", refused)
	}
	testwait.Until(t, "the reversal at the deciding session", 0, func() bool {
		return strings.Contains(strings.Join(sp.received(), "\n"), "reverses "+a1+": "+r.ID)
	})
	if n := strings.Count(strings.Join(sp.received(), "\n"), "reverses "+a1+": "+r.ID); n != 1 {
		t.Fatalf("the agent got %d reversals:\n%s", n, strings.Join(sp.received(), "\n"))
	}
	if d, _ := svc.asks.Decision(alice, r.ID); d.Reversed == nil {
		t.Fatalf("not marked: %+v", d)
	}
}

// A session records at most peerRateMax decisions a minute.
func TestDecide_RateLimited(t *testing.T) {
	sp := &fakeSpawner{pidBase: 4000}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	a1, _ := svc.Create(alice, t.TempDir(), nil, "")
	from, _ := svc.Get(alice, a1)
	decide := func() proto.PeerReply {
		return svc.peerOp(from, nil, proto.PeerRequest{Op: "decide", Decision: &proto.Decision{Question: "q", Choice: "c", Source: proto.DecisionAgent}})
	}
	for i := 0; i < peerRateMax; i++ {
		if r := decide(); r.Error != "" {
			t.Fatalf("decision %d: %s", i+1, r.Error)
		}
	}
	if r := decide(); !strings.Contains(r.Error, "rate limit") {
		t.Fatalf("past the rate: %+v", r)
	}
	if n := len(svc.PlanList(alice).Decisions); n != peerRateMax {
		t.Fatalf("kept %d", n)
	}
}
