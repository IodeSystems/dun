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

// A step's deadline that passed with on deadline: escalate is one ask,
// dund's, on the step: Your asks' item on the step shows the deadline,
// what ran and the ask; the person's choice goes to the owner, and the
// ask is gone. A second sync asks nothing more.
func TestDeadline_EscalatesOnceToYourAsks(t *testing.T) {
	svc, err := New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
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
	t.Cleanup(func() { _ = os.RemoveAll(sdir) })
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
	testwait.Until(t, "the escalation", 0, func() bool { return len(deadlineAsks()) == 1 })
	r := deadlineAsks()[0]
	if r.Session != id || r.Step != "1" || r.Owner != alice || !strings.Contains(r.Question, "passed its deadline") {
		t.Errorf("the ask %+v", r)
	}
	l, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursList})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("list %+v %v", l, err)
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
