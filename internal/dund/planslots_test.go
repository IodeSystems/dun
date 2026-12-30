package dund

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// planCaps sets plans.running and plans.budget for a test, and the yield
// to at once.
func planCaps(t *testing.T, running int, budget float64) {
	t.Helper()
	k, y := planKnobs, planYieldIdle
	planKnobs = func() (int, float64) { return running, budget }
	planYieldIdle = 0
	t.Cleanup(func() { planKnobs, planYieldIdle = k, y })
}

// planSvc is a dund with an originator session.
func planSvc(t *testing.T) (*Service, *fakeSpawner, *session) {
	t.Helper()
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	from, _ := svc.Get(alice, id)
	return svc, sp, from
}

func spawnOwner(t *testing.T, svc *Service, from *session, req proto.PlanSpawnReq) proto.PeerReply {
	t.Helper()
	if req.Text == "" {
		req.Text = ownerPlan
	}
	if req.Until == "" {
		req.Until = "plan turns 20"
	}
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &req})
	if rep.Error != "" {
		t.Fatalf("spawn: %+v", rep)
	}
	return rep
}

func kickedOff(sp *fakeSpawner, id string) bool {
	return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+id+": [dun] your plan: yours") })
}

// planOpen writes session id's plan sidecar with its step open, as the
// owner's engine does once its plan-import lands (the fake keeps none).
func planOpen(t *testing.T, ws, id string) {
	t.Helper()
	f := harness.PlanFile(harness.SessionFile(ws, id))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	js := `{"graph":{"goal":"ship it","nodes":[{"id":"1","title":"Build","status":"todo","done_when":"true"}]}}`
	if err := os.WriteFile(f, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
}

func openPlan(svc *Service, id string) (proto.OpenPlan, bool) {
	for _, p := range svc.PlanList(alice).Plans {
		if p.Session == id {
			return p, true
		}
	}
	return proto.OpenPlan{}, false
}

// Carl's 16 obligations: one coordinator spawns 16 owners. Each spawn is
// quick and starts no engine of its own; dund runs plans.running (3) of
// them at once, and an owner whose turn is over (nothing left to do by
// itself) gives its slot to the next, oldest first, until every one has
// had its kickoff.
func TestPlanSlots_SixteenOwnersRunThreeAtOnce(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	// The engines wait at their ready until the first three slots are
	// seen: the queue starts its owners side by side, so the order their
	// kickoffs arrive in is no start order, and an owner done early gives
	// its slot to the fourth before the third's kickoff is read
	// (i_1mb4827796fd8grkdwh50d).
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.gate = gate
	sp.mu.Unlock()
	var ids []string
	// No wall-clock budget on the spawns (one failed CI at 16 s on a loaded
	// runner, 1 s here): a spawn that waited for a slot would hold the next
	// one back, and the wait below would end at the test's deadline.
	for range 16 {
		ids = append(ids, spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID)
	}
	// Oldest first: the first three spawned hold the three slots.
	var started []string
	testwait.Until(t, "three owners started", 0, func() bool {
		started = nil
		for _, a := range sp.spawnArgs() {
			if i := slices.Index(a, "--resume"); i >= 0 && slices.Contains(ids, a[i+1]) {
				started = append(started, a[i+1])
			}
		}
		return len(started) >= 3
	})
	if !slices.Equal(slices.Sorted(slices.Values(started)), slices.Sorted(slices.Values(ids[:3]))) {
		t.Fatalf("started first: %q; the first three spawned were %q", started, ids[:3])
	}
	close(gate)
	if !testwait.Eventually(t, func() bool {
		for _, id := range ids {
			if !kickedOff(sp, id) {
				return false
			}
		}
		return true
	}) {
		t.Logf("%s %s", svc.dir, svc.plans)
		for _, id := range ids {
			ses, _ := svc.Get(alice, id)
			o, _ := ses.ownerNow()
			ses.actMu.Lock()
			t.Logf("%s kicked=%v loaded=%v idle=%v act=%+v q=%d fl=%v occ=%v", id, kickedOff(sp, id), o.Loaded, o.Idle, ses.act, len(ses.queued), ses.flushing, ses.occupied())
			ses.actMu.Unlock()
		}
		t.Fatal("not every owner got its kickoff")
	}
	if m := sp.most.Load(); m > 3 || m < 1 {
		t.Fatalf("owner engines at once: %d, want at most 3", m)
	}
}

// An owner whose /until run is under way keeps its slot; past the cap the
// next is queued (the plan row says so), and the person's own sessions
// are never queued. Two owners in one folder never work at once, unless
// one works in a worktree of its own. The run's end frees the slot at
// once, not at the idle reaper.
func TestPlanSlots_QueuedBehindAWorkingOwnerAndItsFolder(t *testing.T) {
	planCaps(t, 2, 0)
	svc, sp, from := planSvc(t)
	sp.untilRuns.Store(true)
	folder := t.TempDir()
	a := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder}).ID
	testwait.Until(t, "a's kickoff", 0, func() bool { return kickedOff(sp, a) })
	b := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder})
	if !strings.Contains(b.Sent, "It is queued: another plan owner works in "+folder) {
		t.Fatalf("b's note: %q", b.Sent)
	}
	if p, ok := openPlan(svc, b.ID); !ok || !p.Queued || p.Goal != "ship it" {
		t.Fatalf("b's plan row: %+v %v", p, ok)
	}
	// Its own worktree: not held to the folder rule.
	w := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder, Args: []string{"--worktree"}}).ID
	testwait.Until(t, "the worktree owner's kickoff", 0, func() bool { return kickedOff(sp, w) })
	// The cap: a and w run; c waits too.
	c := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID
	if !strings.Contains(spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).Sent, "It is queued: 2 spawned sessions are running (plans.running 2)") {
		t.Fatal("the fourth is not said queued for the cap")
	}
	// The person's own session starts and answers past the cap.
	mine, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(alice, mine, proto.NewCommand("", &proto.User{Content: "hi"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+mine+": hi")
	testwait.Never(t, "b or c started", 200*time.Millisecond, func() bool { return kickedOff(sp, b.ID) || kickedOff(sp, c) })

	// a's run ends: its slot goes at once, to b (oldest, and its folder is free now).
	if err := svc.Send(alice, a, proto.NewCommand("", &proto.User{Content: "untildone"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "b's kickoff", 0, func() bool { return kickedOff(sp, b.ID) })
	planOpen(t, folder, b.ID)
	if ses, _ := svc.Get(alice, a); ses.loaded() {
		testwait.Until(t, "a's engine stopped", 0, func() bool { return !ses.loaded() })
	}
	if p, ok := openPlan(svc, b.ID); !ok || p.Queued {
		t.Fatalf("b's plan row once it runs: %+v", p)
	}
	if !testwait.Eventually(t, func() bool { return !kickedOff(sp, c) }) {
		t.Fatal("c started past the cap")
	}
}

// A queued owner's deliveries are kept in the registry: a dund restart
// starts it with them.
func TestPlanSlots_QueueOutlivesARestart(t *testing.T) {
	planCaps(t, 1, 0)
	svc, sp, from := planSvc(t)
	sp.untilRuns.Store(true)
	a := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID
	testwait.Until(t, "a's kickoff", 0, func() bool { return kickedOff(sp, a) })
	b := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID
	dir := svc.dir
	svc.Close()
	sp2 := &fakeSpawner{}
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	testwait.Until(t, "b's kickoff after the restart", 0, func() bool { return kickedOff(sp2, b) })
	got := slices.DeleteFunc(sp2.received(), func(r string) bool { return !strings.Contains(r, " "+b+": ") })
	if len(got) != 4 || !strings.HasPrefix(got[0], "control "+b+": plan-owner") || !strings.HasPrefix(got[2], "control "+b+": until plan turns 20") {
		t.Fatalf("b got: %q", got)
	}
}

// A plan's budget: the spend its engine reports reaching the budget pauses
// it (its run off, its engine stopped once the turn is over, its
// deliveries kept) and asks the person; Add resumes it with the run back
// on; Stop ends it and tells the originator. A model that reports no cost
// cannot trip it: the row says spend unknown.
func TestPlanSlots_BudgetPausesAndAsks(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	one := 1.0
	folder := t.TempDir()
	rep := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder, Budget: &one})
	if !strings.Contains(rep.Sent, "Its spend budget is $1") {
		t.Fatalf("note: %q", rep.Sent)
	}
	id := rep.ID
	testwait.Until(t, "the kickoff", 0, func() bool { return kickedOff(sp, id) })
	planOpen(t, folder, id)
	ses, _ := svc.Get(alice, id)
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 1.5"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "control "+id+": until off")
	var ask proto.StepAsk
	testwait.Until(t, "the budget ask", 0, func() bool {
		for _, a := range svc.PlanList(alice).Asks {
			if a.Session == id && a.Budget {
				ask = a
				return true
			}
		}
		return false
	})
	if ask.Kind != proto.AskChoose || ask.Step != proto.BudgetStep || len(ask.Options) != 3 || ask.Options[0].Label != "Add $1" ||
		ask.Options[1].Label != plansvc.BudgetStop || ask.Options[2].Label != plansvc.BudgetOnce || !strings.Contains(ask.Question, "spent $1.50 of its $1 budget") {
		t.Fatalf("the ask: %+v", ask)
	}
	if p, _ := openPlan(svc, id); p.Paused != "budget" || p.Spend == nil || *p.Spend != 1.5 || p.Budget != 1 || p.Asks != 1 {
		t.Fatalf("the row: %+v", p)
	}
	testwait.Until(t, "the paused owner's engine stopped", 0, func() bool { return !ses.loaded() })
	// dund's deliveries wait while it is paused.
	if err := ses.send(proto.NewCommand("", &proto.User{Content: "[scheduled] later"})); err != nil {
		t.Fatal(err)
	}
	testwait.Never(t, "a delivery to the paused owner", 200*time.Millisecond, func() bool {
		return slices.Contains(sp.received(), "user "+id+": [scheduled] later")
	})
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: ask.ID, Note: "hm"}); err == nil {
		t.Fatal("a budget ask took words, not one of its choices")
	}
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: ask.ID, Choice: "Add $1"}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+id+": [scheduled] later")
	waitRecord(t, sp, "control "+id+": until plan turns 20")
	if got := waitRecord(t, sp, "user "+id+": [plan budget]"); !strings.Contains(got, "the person added $1 (the budget is $2 now)") {
		t.Fatalf("resumed with: %q", got)
	}
	if p, _ := openPlan(svc, id); p.Paused != "" || p.Budget != 2 {
		t.Fatalf("the row after Add: %+v", p)
	}

	// Past the new budget: Stop.
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 2.5"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the second budget ask", 0, func() bool {
		for _, a := range svc.PlanList(alice).Asks {
			if a.Session == id && a.Budget && a.ID != ask.ID {
				ask = a
				return true
			}
		}
		return false
	})
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: ask.ID, Choice: plansvc.BudgetStop}); err != nil {
		t.Fatal(err)
	}
	if got := waitRecord(t, sp, "waking notice "+from.id+": [dun] "); !strings.Contains(got, ": report by its owner\nstopped by the person at its budget ($2.50 of $2 spent) · ship it") {
		t.Fatalf("the originator was told: %q", got)
	}
	if p, _ := openPlan(svc, id); p.Paused != "stopped" || p.Asks != 0 {
		t.Fatalf("the row after Stop: %+v", p)
	}

	// No cost reported: it cannot trip, and says so.
	folder2 := t.TempDir()
	other := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder2, Budget: &one}).ID
	testwait.Until(t, "the other's kickoff", 0, func() bool { return kickedOff(sp, other) })
	planOpen(t, folder2, other)
	if err := svc.Send(alice, other, proto.NewCommand("", &proto.User{Content: "spend none"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "spend unknown", 0, func() bool {
		p, _ := openPlan(svc, other)
		return p.SpendUnknown
	})
	if p, _ := openPlan(svc, other); p.Paused != "" || p.Spend != nil {
		t.Fatalf("unknown spend: %+v", p)
	}
}

// "Keep going this once": it goes on past its budget until it gives its
// slot back; started again, it asks again.
func TestPlanSlots_BudgetOnce(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	one := 1.0
	id := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir(), Budget: &one}).ID
	testwait.Until(t, "the kickoff", 0, func() bool { return kickedOff(sp, id) })
	budgetAsk := func(not string) proto.StepAsk {
		var ask proto.StepAsk
		testwait.Until(t, "a budget ask", 0, func() bool {
			for _, a := range svc.PlanList(alice).Asks {
				if a.Session == id && a.Budget && a.ID != not {
					ask = a
					return true
				}
			}
			return false
		})
		return ask
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 1.5"})); err != nil {
		t.Fatal(err)
	}
	ask := budgetAsk("")
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: ask.ID, Choice: plansvc.BudgetOnce}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+id+": [plan budget]")
	// More spend in this run: no ask.
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 1.8"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+id+": spend 1.8")
	testwait.Never(t, "an ask in the same run", 200*time.Millisecond, func() bool {
		return slices.ContainsFunc(svc.PlanList(alice).Asks, func(a proto.StepAsk) bool { return a.Budget })
	})
	// Its slot given back (here: stopped), the next start's spend asks again.
	ses, _ := svc.Get(alice, id)
	ses.stop()
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 2"})); err != nil {
		t.Fatal(err)
	}
	budgetAsk(ask.ID)
}

// The paused yield's mark ends with its engine: a new engine that
// replaced the paused one before its exit was read starts a slot of its
// own, and "this once" ends when that slot is given back.
func TestPlanSlots_StopPausedEndsAtTheNextStart(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	one := 1.0
	id := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir(), Budget: &one}).ID
	testwait.Until(t, "the kickoff", 0, func() bool { return kickedOff(sp, id) })
	ses, _ := svc.Get(alice, id)
	ses.actMu.Lock()
	ses.stopPaused, ses.spend.Once = true, true // the paused engine's yield, then "this once"
	ses.actMu.Unlock()
	svc.planHeld(ses, true) // the new engine's start; the old one's exit never read
	svc.planHeld(ses, false)
	ses.actMu.Lock()
	once, mark := ses.spend.Once, ses.stopPaused
	ses.actMu.Unlock()
	if once || mark {
		t.Fatalf("after the new engine's slot: once %v, stopPaused %v; want both off", once, mark)
	}
}

// The registry keeps a queue of only automatic messages as Queued (what
// an older dund reads), and anything more as Held.
func TestQueuedOutIn(t *testing.T) {
	auto := []proto.Command{proto.NewCommand("", &proto.User{Content: "a", Auto: true}), proto.NewCommand("", &proto.User{Content: "b", Auto: true})}
	if m, h := queuedOut(auto); !slices.Equal(m, []string{"a", "b"}) || h != nil {
		t.Fatalf("auto: %q %v", m, h)
	}
	mixed := append(slices.Clone(auto), proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: "plan"}))
	m, h := queuedOut(mixed)
	if m != nil || len(h) != 3 {
		t.Fatalf("mixed: %q %v", m, h)
	}
	back := queuedIn(m, h)
	if len(back) != 3 || fmt.Sprint(back[2].Payload) != fmt.Sprint(mixed[2].Payload) {
		t.Fatalf("back: %+v", back)
	}
}

// An ask put while a plan listing reads the plans is not judged by
// those reads, which may come from before what opened it: a budget
// pause, a step blocked. The listing keeps it (plansvc.PlanView Newer).
func TestPlanList_AnAskPutDuringItsReadsIsKept(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	one := 1.0
	id := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir(), Budget: &one}).ID
	testwait.Until(t, "the kickoff", 0, func() bool { return kickedOff(sp, id) })
	ses, _ := svc.Get(alice, id)
	for _, kind := range []string{"budget", "step"} {
		var put proto.StepAsk
		read := func(r *session) planRead {
			rd := readPlan(r) // read first: it shows the step open and no pause
			if r.id == id && put.ID == "" {
				if kind == "budget" {
					r.actMu.Lock()
					r.spend.Paused = plansvc.PausedBudget
					b := r.spend
					r.actMu.Unlock()
					put = svc.asks.AskPerson(alice, b.Ask(id, "ship it", time.Now()))
				} else {
					put = svc.asks.AskPerson(alice, proto.StepAsk{Session: id, Step: "1", Question: "which?", Kind: proto.AskChoose,
						Options: []proto.StepAskOption{{Label: "a"}, {Label: "b"}}, At: time.Now().UTC().Format(time.RFC3339)})
				}
			}
			return rd
		}
		svc.planList(alice, read)
		if !slices.ContainsFunc(svc.asks.All(), func(r plansvc.Rec) bool { return r.ID == put.ID }) {
			t.Fatalf("%s: the ask put during the listing's reads was dropped", kind)
		}
		ses.actMu.Lock()
		ses.spend.Paused = ""
		ses.actMu.Unlock()
		svc.asks.Take(alice, put.ID)
	}
}
