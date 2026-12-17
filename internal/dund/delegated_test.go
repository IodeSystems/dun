package dund

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// A delegated step's owner on dund: a plan_spawn with its root registers
// an owner of the step's plan, its first commands with the root in
// plan-owner (the key "task", as engines out there read it) and the
// delegated kickoff; PlanList lists it.
func TestDelegatedOwner_Spawn(t *testing.T) {
	planCaps(t, 3, 2)
	svc, sp, from := planSvc(t)
	folder := t.TempDir()
	text, err := plansvc.DelegatedPlan("Answer the vendor", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b := 1.5
	rep := spawnOwner(t, svc, from, proto.PlanSpawnReq{Text: text, Folder: folder, Budget: &b, Root: plansvc.DelegatedStep})
	if !strings.Contains(rep.Sent, "Its spend budget is $1.50") {
		t.Fatalf("%+v", rep)
	}
	id := rep.ID
	if !testwait.Within(10*time.Second, func() bool {
		return slices.ContainsFunc(sp.received(), func(r string) bool {
			return strings.HasPrefix(r, "user "+id+": [dun] your plan step 1: delegated to you")
		})
	}) {
		t.Fatalf("no kickoff: %q", sp.received())
	}
	var owner string
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "control "+id+": plan-owner") {
			owner = r
		}
	}
	if !strings.Contains(owner, `"by":"`+from.id+`"`) || !strings.Contains(owner, `"task":"1"`) {
		t.Fatalf("plan-owner: %q", owner)
	}
	if sum := summaryOf(t, svc, id); sum.SpawnedBy != from.id {
		t.Fatalf("summary: %+v", sum)
	}
	planOpen(t, folder, id)
	if p, ok := openPlan(svc, id); !ok || p.SpawnedBy != from.id || len(p.Steps) != 1 {
		t.Fatalf("listing: %+v %v", p, ok)
	}
}

// The real host types the task layer runs on: dund's engines, feed,
// writer and waker (planHost), and its State (dundState).
func TestPlanHost_RealTypes(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	h := planHost{svc}
	rep := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()})
	if !testwait.Within(10*time.Second, func() bool { return kickedOff(sp, rep.ID) }) {
		t.Fatal("no kickoff")
	}
	var found bool
	for _, o := range h.OwnersNow() {
		if o.ID == rep.ID {
			found = o.Loaded
		}
	}
	if !found {
		t.Fatalf("feed: %+v", h.OwnersNow())
	}
	if err := h.WriteCommands(rep.ID, proto.NewCommand("", &proto.User{Content: "hello"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+rep.ID+": hello")
	// The Waker: a notice that needs action wakes the session; one that
	// does not reaches a running engine quietly.
	if err := h.Tell(alice, rep.ID, from.id, plansvc.Notice{Plan: "p", Step: "1", Event: "need met", By: "q", Wake: true}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "waking notice "+rep.ID+": [dun] p step 1: need met by q")
	if err := h.Tell(alice, rep.ID, from.id, plansvc.Notice{Plan: "p", Step: "2", Event: "changed", By: "you"}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "notice "+rep.ID+": [dun] p step 2: changed by you")
	if err := h.Tell(alice, "gone", rep.ID, plansvc.Notice{Event: "x"}); err == nil {
		t.Fatal("a session that is gone")
	}
	h.StopOwner(rep.ID, plansvc.YieldQueued)
	if !testwait.Within(10*time.Second, func() bool { ses, _ := svc.Get(alice, rep.ID); return !ses.loaded() }) {
		t.Fatal("not stopped")
	}
	if err := h.StartOwner(rep.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.StartOwner("nope"); err == nil {
		t.Fatal("no such owner")
	}
	st := dundState{t.TempDir()}
	if err := st.WriteState("x.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if b, err := st.ReadState("x.json"); err != nil || string(b) != "{}" {
		t.Fatalf("%q %v", b, err)
	}
	if b, err := st.ReadState("none.json"); err != nil || b != nil {
		t.Fatalf("missing: %q %v", b, err)
	}
}

// writePlanJSON writes session id's plan sidecar as js, as its engine does.
func writePlanJSON(t *testing.T, ws, id, js string) {
	t.Helper()
	f := harness.PlanFile(harness.SessionFile(ws, id))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
}

// plan_list's tracked steps: a step with track:, and a delegated one under
// its title, each with whose move it is and its worker; the delegated
// step's owner's tracked steps nest under it; a session with a message
// scheduled into it, idle, has its open tracked step on the schedule.
func TestPlanList_TrackedSteps(t *testing.T) {
	planCaps(t, 3, 0)
	svc, _, from := planSvc(t)
	folder := t.TempDir()
	rep := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder})
	writePlanJSON(t, from.workspace, from.id, `{"graph":{"goal":"Site","nodes":[`+
		`{"id":"1","title":"Fix the login redirect","status":"blocked","meta":{"track":"Login","blocked by":"Dana"}},`+
		`{"id":"2","title":"Write the hero copy","status":"todo","meta":{"delegate":"`+rep.ID+`"}},`+
		`{"id":"3","title":"Glue","status":"todo"}]}}`)
	writePlanJSON(t, folder, rep.ID, `{"graph":{"goal":"Write the hero copy","nodes":[`+
		`{"id":"1","title":"Write the hero copy","status":"todo","needs":["2"]},`+
		`{"id":"2","title":"Draft","status":"doing","owner":"child 1","meta":{"track":"Draft"}}]}}`)
	svc.sched.add(msg(alice, from.id, time.Now().Add(time.Hour), "check the deploy"))

	mine, ok := openPlan(svc, from.id)
	if !ok {
		t.Fatal("no plan")
	}
	want := []proto.TrackedStep{
		{Step: "1", Title: "Login", Status: "blocked", Move: proto.MoveSomeone, Worker: from.id},
		{Step: "2", Title: "Write the hero copy", Status: "todo", Move: proto.MoveAgent, Worker: rep.ID},
	}
	if !slices.Equal(mine.Tracked, want) {
		t.Fatalf("tracked:\n%+v\nwant\n%+v", mine.Tracked, want)
	}
	owned, ok := openPlan(svc, rep.ID)
	if !ok || !slices.Equal(owned.Tracked, []proto.TrackedStep{
		{Step: "2", Title: "Draft", Status: "doing", Move: proto.MoveAgent, Worker: rep.ID, Child: "child 1", Parent: from.id + "#2"}}) {
		t.Fatalf("owner's: %+v", owned.Tracked)
	}

	// dund's side of the listing, the real type: the schedule is its.
	var src plansvc.ListingSource = &dundListing{s: svc}
	if !src.ScheduledIdle(from.id) || src.ScheduledIdle(rep.ID) || len(src.ListedPlans()) != 0 {
		t.Fatal("dund's listing source")
	}

	// The schedule's move: an open tracked step of a session that waits on
	// a message scheduled into it.
	writePlanJSON(t, from.workspace, from.id, `{"graph":{"goal":"Site","nodes":[`+
		`{"id":"1","title":"Deploy","status":"todo","meta":{"track":"Deploy"}}]}}`)
	if p, _ := openPlan(svc, from.id); len(p.Tracked) != 1 || p.Tracked[0].Move != proto.MoveScheduled {
		t.Fatalf("scheduled: %+v", p.Tracked)
	}
}
