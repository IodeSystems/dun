package dund

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// A step's deadline that passed with on deadline: escalate is one ask,
// dund's, on the step: Your asks' item on the step shows the deadline,
// what ran and the ask; the person's choice goes to the owner, and the
// ask is gone. A second sync asks nothing more.
func TestDeadline_EscalatesOnceToYourAsks(t *testing.T) {
	svc, err := New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	id, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, id)
	// The session directory is under the process's test home, and a new
	// dund numbers its sessions from 1 again: another test's session of
	// this id finds none left, and this one finds none from a run before.
	sdir := plansvc.DunSessionDir("", id)
	if err := os.RemoveAll(sdir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close(); _ = os.RemoveAll(sdir) }) // closed first: nothing of it writes there after
	writePlanJSON(t, ws, id, `{"graph":{"goal":"Ship","nodes":[`+
		`{"id":"1","title":"Wait for the release build","status":"doing","done_when":"green","meta":{"deadline":"2020-01-02 17:00","on deadline":"escalate"}}]}}`)
	got := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: "request", Words: "ship the release", Message: proto.YourQuote{At: time.Now(), Text: "ship the release"}, DoneWhen: "released"}}})
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: got[0].ID, State: "working", Steps: []string{"1"}}}})
	svc.live.Sync(id)
	deadlineAsks := func() []plansvc.Rec {
		var out []plansvc.Rec
		for _, r := range svc.asks.All() {
			if r.Deadline {
				out = append(out, r)
			}
		}
		return out
	}
	// The escalation's ask is kept before the deadline's state says what
	// was done (plansvc actDeadline): the look is over once both are in.
	var l proto.YourAsksDone
	testwait.Until(t, "the escalation", 0, func() bool {
		var err error
		l, err = svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursList})
		return err == nil && len(deadlineAsks()) == 1 && len(l.Items) == 1 && l.Items[0].DeadlineDid != ""
	})
	r := deadlineAsks()[0]
	if r.Session != id || r.Step != "1" || r.Owner != alice || !strings.Contains(r.Question, "passed its deadline") {
		t.Errorf("the ask %+v", r)
	}
	if it := l.Items[0]; it.Deadline == "" || it.DeadlineDid != "escalated" || !strings.HasPrefix(it.Waiting, "step 1 asks: Step 1") {
		t.Errorf("the item: deadline %q did %q waiting %q", it.Deadline, it.DeadlineDid, it.Waiting)
	}
	svc.live.Sync(id)
	if n := len(deadlineAsks()); n != 1 {
		t.Errorf("asked again: %d", n)
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: r.ID, Choice: "Do it later"}); err == nil {
		t.Error("a choice not offered was taken")
	}
	ans, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: r.ID, Choice: plansvc.DeadlineDrop + "1"})
	if err != nil || !strings.Contains(ans.Sent, "Drop step 1") {
		t.Fatalf("answer %+v %v", ans, err)
	}
	if n := len(deadlineAsks()); n != 0 {
		t.Errorf("the ask stays after its answer: %d", n)
	}
}

// A switch the engine refuses escalates: dund reads the refusal on the
// engine's event and the person gets the deadline's ask, the reason in
// its why.
func TestDeadline_RefusedSwitchAsksThePerson(t *testing.T) {
	sp := &fakeSpawner{}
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
	var r plansvc.Rec
	testwait.Until(t, "the escalation after the refusal", 0, func() bool {
		for _, x := range svc.asks.All() {
			if x.Deadline {
				r = x
				return true
			}
		}
		return false
	})
	if r.Session != id || r.Step != "1" || !strings.Contains(r.Why, "was refused: step 2, the fallback, is done") {
		t.Errorf("the ask %+v", r)
	}
	if got := strings.Join(sp.received(), "\n"); !strings.Contains(got, "control "+id+": plan-deadline") {
		t.Errorf("the engine got no switch:\n%s", got)
	}
}

// A deadline's switch on a session whose engine does not run, and whose
// start fails, is no answer at once: the person gets the escalation.
func TestDeadline_SwitchWithNoEngineEscalates(t *testing.T) {
	sp := &fakeSpawner{}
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
	ses, _ := svc.Get(alice, id)
	ses.stop() // no engine runs: the switch starts one, and the start fails
	sp.mu.Lock()
	sp.fail = errors.New("no such binary")
	sp.mu.Unlock()
	writePlanJSON(t, ws, id, `{"graph":{"goal":"Ship","nodes":[`+
		`{"id":"1","title":"Wait for the release build","status":"doing","done_when":"green","meta":{"deadline":"2020-01-02 17:00","on deadline":"alternate","fallback":"2"}},`+
		`{"id":"2","title":"Build it by hand","status":"blocked","why":"the fallback","done_when":"up","meta":{"blocked by":"step 1"}}]}}`)
	svc.live.Sync(id)
	var r plansvc.Rec
	testwait.Until(t, "the escalation with no engine", 0, func() bool {
		for _, x := range svc.asks.All() {
			if x.Deadline {
				r = x
				return true
			}
		}
		return false
	})
	if r.Step != "1" || !strings.Contains(r.Why, "was refused") || !strings.Contains(r.Why, "no such binary") {
		t.Errorf("the ask %+v", r)
	}
}

// The wait ends on the engine's state event, not only its answer.
func TestDeadline_AwaitSwitchEndsOnEngineState(t *testing.T) {
	evs := make(chan proto.Event, 2)
	evs <- proto.NewEvent(&proto.EngineState{State: "gave_up", Reason: "it crashed"})
	if err := awaitSwitch(evs, "r1", nil); err == nil || !strings.Contains(err.Error(), "gave up before it answered: it crashed") {
		t.Errorf("gave up: %v", err)
	}
	evs <- proto.NewEvent(&proto.ControlEvent{ID: "plan-deadline", Action: `{"step":"1","fallback":"2","rid":"r1"}`, Message: proto.PlanDeadlineOK + "made"})
	if err := awaitSwitch(evs, "r1", nil); err != nil {
		t.Errorf("ok: %v", err)
	}
	close(evs)
	if err := awaitSwitch(evs, "r1", nil); err == nil {
		t.Error("a closed log is an answer")
	}
}
