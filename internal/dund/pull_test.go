package dund

import (
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The work queue on pull (pull.go; docs/sessions.md "The queue"): the
// fake engines pull as cmd/dun's do (fake_test.go pullIn, pullAfter).

// pullSvc is planSvc with engines that pull, at plans.running and
// agents.max.
func pullSvc(t *testing.T, running, perSpawner int) (*Service, *fakeSpawner, *session) {
	t.Helper()
	briefCaps(t, running, perSpawner)
	svc, sp, root := planSvc(t)
	sp.pull.Store(true)
	sp.peerTurns.Store(true)
	return svc, sp, root
}

// finish ends session id's slow turn by a control written past the
// queue (no item).
func finish(t *testing.T, svc *Service, id string) {
	t.Helper()
	ses, _ := svc.Get(alice, id)
	if err := ses.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "finish"})); err != nil {
		t.Fatal(err)
	}
}

// readsAny counts session id's turns for any waking message.
func readsAny(t *testing.T, svc *Service, id string) int {
	ses, _ := svc.Get(alice, id)
	n := 0
	for _, ev := range logEvents(t, ses) {
		if m, ok := ev.Payload.(*proto.Message); ok && m.Role == "assistant" && strings.HasPrefix(m.Content, "read: ") {
			n++
		}
	}
	return n
}

// countRec is how many of sp's records start with prefix.
func countRec(sp *fakeSpawner, prefix string) int {
	n := 0
	for _, r := range sp.received() {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

// idle spawns briefs and waits until each is in Next with nothing to do.
func idle(t *testing.T, svc *Service, sp *fakeSpawner, root *session, briefs ...string) []*session {
	t.Helper()
	var out []*session
	for _, b := range briefs {
		id := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: b}).ID
		ses, _ := svc.Get(alice, id)
		out = append(out, ses)
	}
	for _, ses := range out {
		testwait.Until(t, "a kickoff over", 0, func() bool {
			ses.actMu.Lock()
			defer ses.actMu.Unlock()
			return ses.pull && ses.pullSettled() && !svc.plans.Holds(ses.id)
		})
	}
	return out
}

// Sixteen owners at plans.running 3: every one gets its kickoff, and no
// more than three work at once (the set and the cap, not the order: the
// ones one kick admits start at once).
func TestPull_SixteenOwnersWorkThreeAtOnce(t *testing.T) {
	svc, sp, from := pullSvc(t, 3, 0)
	var ids []string
	for range 16 {
		ids = append(ids, spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID)
	}
	testwait.Until(t, "every kickoff", 0, func() bool {
		for _, id := range ids {
			if !kickedOff(sp, id) {
				return false
			}
		}
		return true
	})
	if m := sp.mostBusy.Load(); m > 3 || m < 1 {
		t.Fatalf("owners working at once: %d, want 1 to 3", m)
	}
}

// One slot: owner A, its turn over, waits on its child C, which the
// queue held behind A's turn. C runs (no deadlock); its report is A's
// next item, read once.
func TestPull_AnOwnerWaitingOnItsQueuedChild(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 1)
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	as, _ := svc.Get(alice, a.ID)
	testwait.Until(t, "A's turn", 0, func() bool { return briefStarted(sp, a.ID, "slow") })
	c := spawnBrief(t, svc, as, proto.PlanSpawnReq{Brief: "child work"})
	if !strings.Contains(c.Sent, "It is queued") {
		t.Fatalf("C's note: %q", c.Sent)
	}
	finish(t, svc, a.ID)
	testwait.Until(t, "C's turn", 0, func() bool { return briefStarted(sp, c.ID, "child work") })
	testwait.Until(t, "A reads C's report", 0, func() bool { return readsAny(t, svc, a.ID) > 0 })
	testwait.Never(t, "read twice", 100*time.Millisecond, func() bool { return readsAny(t, svc, a.ID) > 1 })
}

// One slot, two owners each sent a report while a third's turn holds it:
// each report's turn runs exactly once, in the order they came.
func TestPull_TwoReportsEachOnceInOrder(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	o := idle(t, svc, sp, root, "one", "two", "busy")
	o1, o2, busy := o[0], o[1], o[2]
	if err := busy.send(proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+busy.id+": slow")
	reportTo(t, svc, o1.id, "report one")
	reportTo(t, svc, o2.id, "report two")
	testwait.Until(t, "the reports wait for the slot", 0, func() bool { return svc.plans.Queued(o1.id) && svc.plans.Queued(o2.id) })
	testwait.Never(t, "a report read while the slot is taken", 100*time.Millisecond, func() bool {
		return readsAny(t, svc, o1.id)+readsAny(t, svc, o2.id) > 0
	})
	finish(t, svc, busy.id)
	testwait.Until(t, "both read", 0, func() bool {
		return reads(t, svc, o1.id, "report one") > 0 && reads(t, svc, o2.id, "report two") > 0
	})
	if n1, n2 := reads(t, svc, o1.id, "report one"), reads(t, svc, o2.id, "report two"); n1 != 1 || n2 != 1 {
		t.Fatalf("reads: %d, %d; want 1 each", n1, n2)
	}
	if i1, i2 := recIndex(sp, "peer "+o1.id+": from "), recIndex(sp, "peer "+o2.id+": from "); i1 < 0 || i2 < 0 || i1 > i2 {
		t.Fatalf("handed out of order: %d %d", i1, i2)
	}
}

// (a) A report handed and only taken (its turn held, nothing committed)
// when its engine crashes stays dund's: the next engine is handed it and
// reads it once. Meanwhile the tree is not settled. At least once.
func TestPull_AReportTakenAndNotCommittedIsHandedAgain(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	reportTo(t, svc, a.id, "the report")
	waitRecord(t, sp, "peer "+a.id+": from ")
	if a.settleIdle() {
		t.Fatal("settled with the report taken and not committed")
	}
	a.mu.Lock()
	eng := a.eng
	a.mu.Unlock()
	eng.Kill()
	testwait.Until(t, "handed to the next engine", 0, func() bool { return countRec(sp, "peer "+a.id+": from ") == 2 })
	close(gate)
	testwait.Until(t, "the report read", 0, func() bool { return reads(t, svc, a.id, "the report") == 1 })
	testwait.Never(t, "read twice", 100*time.Millisecond, func() bool { return reads(t, svc, a.id, "the report") > 1 })
	if items := sp.items(a.id); len(items) != 2 { // its kickoff and the report
		t.Fatalf("the ledger: %v", items)
	}
}

// A crash after the commit and before the next Next: the next engine's
// first Next names the item, dund drops it, and it is never handed
// again. Exactly once.
func TestPull_ACrashAfterTheCommitHandsItOnce(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	sp.crashAfterCommit.Store(true)
	// The next engine waits before its Ready (and so its first Next): dund
	// may start it at once after the crash, and until it asks, the item
	// must stay queued. Waited on as events: the crash, then the check.
	hold := make(chan struct{})
	sp.mu.Lock()
	sp.gate = hold
	sp.mu.Unlock()
	reportTo(t, svc, a.id, "once")
	waitRecord(t, sp, "crash "+a.id+": after ")
	if items := sp.items(a.id); len(items) != 2 {
		t.Fatalf("the ledger at the crash: %v", items)
	}
	sp.crashAfterCommit.Store(false)
	a.actMu.Lock()
	left := len(a.queued)
	a.actMu.Unlock()
	if left != 1 {
		t.Fatalf("queued %d: dund dropped the item before a Next named it", left)
	}
	sp.mu.Lock()
	sp.gate = nil
	sp.mu.Unlock()
	close(hold)                                                                                     // the next engine (dund's own start, or the Send's) goes on to its first Next
	if err := svc.Send(alice, a.id, proto.NewCommand("", &proto.User{Content: "hi"})); err != nil { // the next engine
		t.Fatal(err)
	}
	testwait.Until(t, "the item dropped", 0, func() bool {
		a.actMu.Lock()
		defer a.actMu.Unlock()
		return len(a.queued) == 0
	})
	testwait.Never(t, "handed again", 100*time.Millisecond, func() bool { return countRec(sp, "peer "+a.id+": from ") > 1 })
}

// pullTree is a client-owned root (tree_settled is sent on it) whose
// children pull at one slot.
func pullTree(t *testing.T) (*Service, *fakeSpawner, *session, func() int) {
	t.Helper()
	briefCaps(t, 1, 0)
	sp := &fakeSpawner{}
	sp.pull.Store(true)
	sp.peerTurns.Store(true)
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	id, _, err := svc.CreateClient(alice, caller{}, proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	root, _ := svc.Get(alice, id)
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "go"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+id+": go")
	return svc, sp, root, func() int { return countType(logEvents(t, root), "tree_settled") }
}

// tree_settled never fires with a turn running or an item queued in the
// tree; Stop all drops the queued items, it fires, and nothing restarts.
func TestPull_StopAllDropsItemsAndTheTreeSettles(t *testing.T) {
	svc, sp, root, settled := pullTree(t)
	testwait.Until(t, "the root's first settle", 0, func() bool { return settled() == 1 })
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "A's turn", 0, func() bool { return briefStarted(sp, a.ID, "slow") })
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "later"})
	if !svc.plans.Queued(b.ID) {
		t.Fatalf("B does not wait: %s", svc.plans)
	}
	testwait.Never(t, "settled with a turn running and an item queued", 100*time.Millisecond, func() bool { return settled() > 1 })
	if _, err := svc.StopTree(alice, root.id); err != nil {
		t.Fatal(err)
	}
	bs, _ := svc.Get(alice, b.ID)
	testwait.Until(t, "B's items dropped", 0, func() bool {
		bs.actMu.Lock()
		defer bs.actMu.Unlock()
		return len(bs.queued) == 0
	})
	if err := root.write(proto.NewCommand("", &proto.User{Content: "hi"})); err != nil { // arms the next settle
		t.Fatal(err)
	}
	testwait.Until(t, "tree settled", 0, func() bool { return settled() == 2 })
	testwait.Never(t, "B started", 100*time.Millisecond, func() bool { return anyStarted(sp, b.ID) })
}

// A paused session with a report waiting holds no tree: it waits on the
// person, and is handed nothing.
func TestPull_APausedSessionsReportHoldsNoTree(t *testing.T) {
	svc, sp, root, settled := pullTree(t)
	testwait.Until(t, "the root's first settle", 0, func() bool { return settled() == 1 })
	a := idle(t, svc, sp, root, "one")[0]
	testwait.Until(t, "settled after A", 0, func() bool { return settled() == 2 })
	a.actMu.Lock()
	a.spend.Paused = plansvc.PausedBudget
	a.actMu.Unlock()
	reportTo(t, svc, a.id, "while paused")
	if err := root.write(proto.NewCommand("", &proto.User{Content: "hi"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "tree settled with A paused", 0, func() bool { return settled() == 3 })
	if reads(t, svc, a.id, "while paused") != 0 {
		t.Fatal("a paused session read its report")
	}
}

// A turn of the engine's own (a job's end) asks for a slot (Next
// own_wake) and runs only when one frees, once.
func TestPull_TheEnginesOwnTurnWaitsForASlot(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	o := idle(t, svc, sp, root, "one", "two")
	a, b := o[0], o[1]
	if err := b.send(proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+b.id+": slow")
	if err := a.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "jobend"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a waits for a slot", 0, func() bool { return svc.plans.Queued(a.id) })
	if recIndex(sp, "own turn "+a.id) >= 0 {
		t.Fatal("a's own turn ran past the cap")
	}
	finish(t, svc, b.id)
	waitRecord(t, sp, "own turn "+a.id)
	testwait.Never(t, "a second grant", 100*time.Millisecond, func() bool { return countRec(sp, "own turn "+a.id) > 1 })
}

// An older engine (no pull): the push path, as dev: its items leave the
// queue at the write, and its turn holds the slot until its end.
func TestPull_AnOlderEngineIsPushed(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	sp.pull.Store(false)
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"}).ID
	waitRecord(t, sp, "user "+a+": slow")
	as, _ := svc.Get(alice, a)
	as.actMu.Lock()
	n, pull := len(as.queued), as.pull
	as.actMu.Unlock()
	if n != 0 || pull {
		t.Fatalf("queued %d pull %v; want none, push", n, pull)
	}
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "two"}).ID
	if !svc.plans.Queued(b) {
		t.Fatalf("b went past a's turn: %s", svc.plans)
	}
	finish(t, svc, a)
	waitRecord(t, sp, "user "+b+": two")
}

// A step's report its engine commits with no turn (the check sends the
// child back, or a critic holds it) frees the slot at its next Next:
// three such owners at one slot each commit theirs, and it is free after.
func TestPull_AStepReportCommittedWithNoTurnFreesTheSlot(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	sp.peerTurns.Store(false) // a report runs no turn
	owners := idle(t, svc, sp, root, "k0", "k1", "k2")
	busy := idle(t, svc, sp, root, "busy")[0]
	if err := busy.send(proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+busy.id+": slow")
	for _, o := range owners {
		if err := o.send(proto.NewCommand("", &proto.PeerMsg{From: "kid", FromName: "kid", Text: "step 1 done",
			Wake: true, Step: &proto.StepReport{Step: "1", Reply: "done"}})); err != nil {
			t.Fatal(err)
		}
	}
	finish(t, svc, busy.id)
	for _, o := range owners {
		testwait.Until(t, "the report committed", 0, func() bool {
			o.actMu.Lock()
			defer o.actMu.Unlock()
			return len(o.queued) == 0 && o.pullSettled()
		})
	}
	testwait.Until(t, "the slot free", 0, func() bool {
		for _, o := range append(owners, busy) {
			if svc.plans.Holds(o.id) {
				return false
			}
		}
		return true
	})
	if next := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "after"}); strings.Contains(next.Sent, "It is queued") {
		t.Fatalf("a slot is still held: %q; %s", next.Sent, svc.plans)
	}
}

// Across a dund restart: an item handed and not committed reaches the
// next engine and is read once; one the engine committed whose Next dund
// never read is named by the next engine's first Next and never runs.
func TestPull_AnItemAcrossADundRestartIsHandedOnce(t *testing.T) {
	briefCaps(t, 1, 0)
	dir := t.TempDir()
	sp := &fakeSpawner{}
	sp.pull.Store(true)
	sp.peerTurns.Store(true)
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	rid, _ := svc.Create(alice, t.TempDir(), nil, "")
	root, _ := svc.Get(alice, rid)
	o := idle(t, svc, sp, root, "a", "b")
	a, b := o[0], o[1]
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	reportTo(t, svc, a.id, "not yet read")
	waitRecord(t, sp, "peer "+a.id+": from ") // handed; its turn held: not committed
	reportTo(t, svc, b.id, "read already")    // queued behind a's slot
	b.actMu.Lock()
	bItem := b.queued[len(b.queued)-1].WorkItem
	b.actMu.Unlock()
	if bItem == "" {
		t.Fatal("a queued item has no id")
	}
	sp.commit(b.id, bItem) // its engine committed it; dund never read the Next
	svc.Close()
	close(gate)
	sp.mu.Lock()
	sp.peerGate = nil
	sp.mu.Unlock()
	svc2, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	testwait.Until(t, "a's report read on the next engine", 0, func() bool { return reads(t, svc2, a.id, "not yet read") == 1 })
	b2, _ := svc2.Get(alice, b.id)
	if err := b2.sendPerson(proto.NewCommand("", &proto.User{Content: "hi"})); err != nil { // b's next engine
		t.Fatal(err)
	}
	testwait.Until(t, "b's item gone", 0, func() bool {
		b2.actMu.Lock()
		defer b2.actMu.Unlock()
		return len(b2.queued) == 0
	})
	testwait.Never(t, "read twice", 100*time.Millisecond, func() bool {
		return reads(t, svc2, a.id, "not yet read") > 1 || reads(t, svc2, b.id, "read already") > 0
	})
}

// The person's own message to a spawned session never waits for a slot.
func TestPull_ThePersonsMessageTakesASlotPastTheCap(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	o := idle(t, svc, sp, root, "one", "busy")
	if err := o[1].send(proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+o[1].id+": slow")
	if err := svc.Send(alice, o[0].id, proto.NewCommand("", &proto.User{Content: "now please"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+o[0].id+": now please")
}

// (c) The queue chooses owner A (held) while A's Next waits; the person's
// message reaches A before the answer. The person's turn runs in that
// slot, and the item is handed only while A holds it, never with no
// slot: past the cap, A's Next after the turn gives the slot back, and the
// item waits for one (busy's).
func TestPull_APersonsTurnBetweenTheChoiceAndTheAnswer(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	o := idle(t, svc, sp, root, "a", "busy")
	a, busy := o[0], o[1]
	var noSlot atomic.Int32
	sp.onItem.Store(func(id string) {
		if id == a.id && !svc.plans.Holds(a.id) {
			noSlot.Add(1)
		}
	})
	if err := busy.send(proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+busy.id+": slow")
	reportTo(t, svc, a.id, "the item")
	testwait.Until(t, "a waits", 0, func() bool { return svc.plans.Queued(a.id) })
	svc.plans.Held(a.id, true)                                                                        // the choice, as decide makes it, before StartOwner answers
	if err := svc.Send(alice, a.id, proto.NewCommand("", &proto.User{Content: "slow"})); err != nil { // the person's turn, in the gap
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+a.id+": slow")
	if err := (planHost{svc}).StartOwner(a.id); err != nil {
		t.Fatal(err)
	}
	finish(t, svc, a.id)
	finish(t, svc, busy.id) // a's Take was past the cap: its Next gives it back, and it waits for busy's
	testwait.Until(t, "the item read", 0, func() bool { return reads(t, svc, a.id, "the item") == 1 })
	if n := noSlot.Load(); n != 0 {
		t.Fatalf("an item was handed with no slot %d times", n)
	}
	testwait.Until(t, "the slots free", 0, func() bool { return !svc.plans.Holds(a.id) && !svc.plans.Holds(busy.id) })
}

// An owner that spawned a plan owner in its own folder and waits on it
// holds no folder: the child runs (Occupied is a job or an agent, not a
// wait on another session).
func TestPull_AnOwnerWaitingOnItsChildHoldsNoFolder(t *testing.T) {
	svc, sp, from := pullSvc(t, 3, 0)
	folder := t.TempDir()
	a := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder}).ID
	testwait.Until(t, "a's kickoff", 0, func() bool { return kickedOff(sp, a) })
	as, _ := svc.Get(alice, a)
	as.actMu.Lock()
	as.waitingOther = true // its turn ended waiting on another session
	as.actMu.Unlock()
	b := spawnOwner(t, svc, as, proto.PlanSpawnReq{Folder: folder}).ID
	testwait.Until(t, "b's kickoff", 0, func() bool { return kickedOff(sp, b) })
}

// A job of an owner's own holds its folder with no slot: another owner
// in that folder waits until the job ends.
func TestPull_AJobHoldsItsFolder(t *testing.T) {
	svc, sp, from := pullSvc(t, 3, 0)
	folder := t.TempDir()
	a := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder}).ID
	testwait.Until(t, "a's kickoff", 0, func() bool { return kickedOff(sp, a) })
	as, _ := svc.Get(alice, a)
	testwait.Until(t, "a idle", 0, func() bool { return !svc.plans.Holds(a) })
	if err := as.sendIfRunning(proto.NewCommand("", &proto.User{Content: "job"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a's job", 0, func() bool {
		as.actMu.Lock()
		defer as.actMu.Unlock()
		return len(as.jobs) > 0
	})
	b := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder})
	if !strings.Contains(b.Sent, "It is queued: another plan owner works in "+folder) {
		t.Fatalf("b's note: %q", b.Sent)
	}
	if err := as.sendIfRunning(proto.NewCommand("", &proto.User{Content: "endjob"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "b's kickoff", 0, func() bool { return kickedOff(sp, b.ID) })
}

// Stop all reaches a discussion (outside the queue): stopped, it is
// handed no item and granted no wake; the person's message still runs.
func TestPull_StopAllHoldsADiscussionsWakes(t *testing.T) {
	svc, sp, root := pullSvc(t, 4, 4)
	discussCap(t, 2)
	rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: "1", Say: "why?"})
	if rep.Error != "" {
		t.Fatalf("discussion: %+v", rep)
	}
	testwait.Until(t, "its first message", 0, func() bool { return briefStarted(sp, rep.ID, "why?") })
	d, _ := svc.Get(alice, rep.ID)
	if _, err := svc.StopTree(alice, root.id); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "stopped", 0, func() bool { return !d.loaded() })
	reportTo(t, svc, d.id, "after the stop")
	testwait.Never(t, "an engine or a turn for it", 100*time.Millisecond, func() bool {
		return d.loaded() || reads(t, svc, d.id, "after the stop") > 0
	})
	if err := svc.Send(alice, d.id, proto.NewCommand("", &proto.User{Content: "me again"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+d.id+": me again")
	if err := d.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "jobend"})); err != nil {
		t.Fatal(err)
	}
	testwait.Never(t, "a wake granted or an item handed", 100*time.Millisecond, func() bool {
		return recIndex(sp, "own turn "+d.id) >= 0 || reads(t, svc, d.id, "after the stop") > 0
	})
}

// A failed save drops the command it was for, not the last queued: here
// another came behind it meanwhile.
func TestPull_AFailedSaveDropsItsOwnCommand(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	busy := idle(t, svc, sp, root, "busy")[0]
	if err := busy.send(proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+busy.id+": slow")
	var armed atomic.Bool
	w := func(path string, b []byte) error {
		if armed.Load() {
			a.actMu.Lock()
			if len(a.queued) == 1 { // another's command comes behind it before the failure
				a.queued = append(a.queued, proto.NewCommand("", &proto.User{Content: "behind"}))
			}
			a.actMu.Unlock()
			return errors.New("disk full")
		}
		return writeFileAtomic(path, b)
	}
	svc.registryWriter.Store(&w)
	armed.Store(true)
	err := a.send(proto.NewCommand("", &proto.User{Content: "lost"}))
	armed.Store(false)
	if err == nil {
		t.Fatal("the failed save was not said")
	}
	a.actMu.Lock()
	defer a.actMu.Unlock()
	if len(a.queued) != 1 || a.queued[0].Payload.(*proto.User).Content != "behind" {
		t.Fatalf("queued: %+v", a.queued)
	}
}

// A discussion opens no discussion: outside the queue, one under another
// would have no bound.
func TestSubject_ADiscussionOpensNoDiscussion(t *testing.T) {
	briefCaps(t, 4, 4)
	discussCap(t, 4)
	svc, sp, root := planSvc(t)
	rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: "1", Say: "why?"})
	if rep.Error != "" {
		t.Fatalf("discussion: %+v", rep)
	}
	testwait.Until(t, "its first message", 0, func() bool { return briefStarted(sp, rep.ID, "why?") })
	d, _ := svc.Get(alice, rep.ID)
	if r := subjectSpawnReq(svc, d, proto.PlanSpawnReq{Brief: "d2", Subject: "2", Say: "and?"}); !strings.Contains(r.Error, "opens no discussion") {
		t.Fatalf("a discussion's discussion: %+v", r)
	}
}

// The queue chooses A, and A is paused before its answer: answerNext
// answers nothing, and the slot goes back (no held mark stays).
func TestPull_AChoiceForAPausedOwnerLeavesNoSlot(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	reportTo(t, svc, a.id, "for later") // queued for a; a's Next waits
	testwait.Until(t, "the report handed", 0, func() bool { return reads(t, svc, a.id, "for later") == 1 })
	testwait.Until(t, "a idle", 0, func() bool { return !svc.plans.Holds(a.id) })
	svc.plans.Held(a.id, true) // the queue's choice
	a.actMu.Lock()
	a.spend.Paused = plansvc.PausedBudget
	a.actMu.Unlock()
	if err := (planHost{svc}).StartOwner(a.id); err != nil {
		t.Fatal(err)
	}
	if svc.plans.Holds(a.id) {
		t.Fatalf("a paused owner kept the slot: %s", svc.plans)
	}
}

// An upgrade's restart adopts owner A mid-turn: A holds its slot (Held
// at the adoption), so B, which waited, starts only once A's turn is over
// and its Next gives the slot back.
func TestPull_AnAdoptedWorkingOwnerHoldsItsSlot(t *testing.T) {
	fastUpgrade(t)
	briefCaps(t, 1, 0)
	dir := t.TempDir()
	sp := newLinkSpawner(t, engDir(t))
	sp.pull.Store(true)
	sp.peerTurns.Store(true)
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	rid, _ := svc.Create(alice, t.TempDir(), nil, "")
	root, _ := svc.Get(alice, rid)
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"}).ID
	testwait.Until(t, "A's turn", 0, func() bool { return briefStarted(sp.fakeSpawner, a, "slow") })
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "two"}).ID
	if !svc.plans.Queued(b) {
		t.Fatalf("B does not wait: %s", svc.plans)
	}
	if err := svc.RequestUpgrade("/x/dun", "v2"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-svc.UpgradeReady():
	case <-testwait.After(t):
		t.Fatalf("the upgrade waits for %v", svc.Waiting())
	}
	svc.Detach()
	sp2 := sp.next() // B's engine starts on it
	sp2.pull.Store(true)
	sp2.peerTurns.Store(true)
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if !svc2.plans.Holds(a) {
		t.Fatalf("the adopted owner holds no slot: %s", svc2.plans)
	}
	testwait.Never(t, "B started beside A", 100*time.Millisecond, func() bool {
		return briefStarted(sp2.fakeSpawner, b, "two")
	})
	finish(t, svc2, a)
	testwait.Until(t, "B's turn", 0, func() bool { return briefStarted(sp2.fakeSpawner, b, "two") })
}

// A NextOn that does not go (the engine's input broke) releases nothing
// itself: the slot is the engine's epoch's, and the engine's exit gives
// it back (planHeld off), the one place.
func TestPull_AFailedNextOnsSlotEndsWithItsEngine(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	svc.plans.Held(a.id, true)
	a.mu.Lock()
	ew := a.ew
	a.ew = newEngWriter(brokenWriter{}, a.id) // the write fails in the writer, after the put went
	a.pullOn()
	a.ew.close(errEngineGone)
	a.ew = ew
	a.mu.Unlock()
	stopped(t, a) // the engine that did not read it ends
	testwait.Until(t, "the slot given back", 0, func() bool { return !svc.plans.Holds(a.id) })
}

// brokenWriter is an engine input that refuses every write.
type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// stopped stops ses's engine and waits for it to exit.
func stopped(t *testing.T, ses *session) {
	t.Helper()
	ses.stop()
	testwait.Until(t, ses.id+"'s engine gone", 0, func() bool { return !ses.loaded() })
}

// A start that keeps failing is not retried on each poke: the owner's
// work waits for a new reason (its next item), not for every turn event
// of another owner (startFailed waits for new work).
func TestPull_AFailedStartIsNotRetriedOnEveryPoke(t *testing.T) {
	svc, sp, root := pullSvc(t, 2, 0)
	o := idle(t, svc, sp, root, "p", "a")
	p, a := o[0], o[1]
	stopped(t, p)
	sp.mu.Lock()
	sp.fail = errors.New("no engine")
	sp.mu.Unlock()
	starts := func() int {
		n := 0
		for _, args := range sp.spawnArgs() {
			if i := slices.Index(args, "--resume"); i >= 0 && args[i+1] == p.id {
				n++
			}
		}
		return n
	}
	tell := func(to, text string) {
		if rep := svc.peerOp(root, nil, proto.PeerRequest{Op: "msg", To: to, Text: text, Wake: true}); rep.Error != "" {
			t.Fatalf("msg %s: %+v", to, rep)
		}
	}
	was := starts()
	tell(p.id, "for p")
	testwait.Until(t, "P's start tried", 0, func() bool { return starts() == was+1 })
	for _, r := range []string{"one", "two", "three"} {
		tell(a.id, r)
		testwait.Until(t, "A read "+r, 0, func() bool { return reads(t, svc, a.id, r) == 1 })
	}
	if n := starts() - was; n != 1 {
		t.Fatalf("P's failed start tried %d times", n)
	}
}

// A paused owner with work queued, across a dund restart: nothing in
// memory says it is owed; once its pause lifts the queue derives it
// (OwnerNow.Owed) and starts it, and it reads its work.
func TestPull_APausedOwnerWithWorkStartsAfterARestartOnResume(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	a.actMu.Lock()
	a.spend.Paused = plansvc.PausedBudget
	a.actMu.Unlock()
	stopped(t, a)
	reportTo(t, svc, a.id, "for later")
	dir := svc.dir
	svc.Close()
	sp2 := &fakeSpawner{}
	sp2.pull.Store(true)
	sp2.peerTurns.Store(true)
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	a2, err := svc2.Get(alice, a.id)
	if err != nil {
		t.Fatal(err)
	}
	a2.actMu.Lock()
	paused, n := a2.spend.Paused, len(a2.queued)
	a2.actMu.Unlock()
	if paused != plansvc.PausedBudget || n == 0 {
		t.Fatalf("after the restart: paused %q, %d queued", paused, n)
	}
	testwait.Never(t, "a started paused", 100*time.Millisecond, func() bool { return a2.loaded() })
	a2.actMu.Lock()
	a2.spend.Paused = ""
	a2.actMu.Unlock()
	svc2.planPoke() // as budgetRearm: the pause lifted, nothing sent
	testwait.Until(t, "the work read", 0, func() bool { return reads(t, svc2, a.id, "for later") == 1 })
}

// Three workers, two slots: A and X hold them; the person's Take on B
// runs B's turn past the cap. B's next Next gives the slot back, not A's
// or X's (givesBack: the latest come), and B waits with its since.
func TestPull_TheOvershootEndsAtTheOwnerThatMadeIt(t *testing.T) {
	svc, sp, root := pullSvc(t, 2, 0)
	o := idle(t, svc, sp, root, "a", "x", "b")
	a, x, b := o[0], o[1], o[2]
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	reportTo(t, svc, a.id, "a1")
	reportTo(t, svc, x.id, "x1")
	testwait.Until(t, "A and X hold the slots", 0, func() bool { return svc.plans.Holds(a.id) && svc.plans.Holds(x.id) })
	reportTo(t, svc, a.id, "a2")
	reportTo(t, svc, b.id, "b1")
	if err := svc.Send(alice, b.id, proto.NewCommand("", &proto.User{Content: "hello"})); err != nil { // the person's Take
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+b.id+": hello")
	testwait.Until(t, "B's slot back after its turn", 0, func() bool { return !svc.plans.Holds(b.id) && svc.plans.Queued(b.id) })
	if !svc.plans.Holds(a.id) || !svc.plans.Holds(x.id) || reads(t, svc, b.id, "b1") != 0 {
		t.Fatalf("the Take's overshoot ended at another: %s; b1 read %d", svc.plans, reads(t, svc, b.id, "b1"))
	}
	close(gate)
	testwait.Until(t, "A read its work", 0, func() bool { return reads(t, svc, a.id, "a1") == 1 && reads(t, svc, a.id, "a2") == 1 })
	testwait.Until(t, "B read b1", 0, func() bool { return reads(t, svc, b.id, "b1") == 1 })
}

// No turn waits on a session's answer. One slot, root → P → C: C's ask
// (dunctl ask: plan_ask, as askNode sends it) returns at once and is
// addressed to P, which waits for a slot. C's turn ends; its Next gives
// the slot back, P starts in it and answers, and C, its turn on the
// answer queued, starts after.
func TestPull_AChildsAskReturnsAndItsSlotGoesBack(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	p := idle(t, svc, sp, root, "parent")[0]
	c := spawnBrief(t, svc, p, proto.PlanSpawnReq{Brief: "slow"}).ID
	testwait.Until(t, "C's turn", 0, func() bool { return briefStarted(sp, c, "slow") })
	cs, _ := svc.Get(alice, c)
	id := askStep(t, svc, cs, p.id)
	testwait.Until(t, "P waits", 0, func() bool { return svc.plans.Queued(p.id) })
	testwait.Never(t, "P past the cap", 100*time.Millisecond, func() bool { return countRec(sp, "waking notice "+p.id) > 0 })
	finish(t, svc, c)
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ")
	if r := svc.peerOp(p, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: id, Note: "dun"}}); r.Error != "" {
		t.Fatalf("P's answer: %+v", r)
	}
	waitRecord(t, sp, "control "+c+": plan-answer")
}

// askStep has cs ask on step 1 of its plan (plan_ask, as askNode sends
// it), addressed to to; it returns the ask's id.
func askStep(t *testing.T, svc *Service, cs *session, to string) string {
	t.Helper()
	writePlanJSON(t, cs.workspace, cs.id, `{"graph":{"goal":"name it","nodes":[{"id":"1","title":"Pick a name","status":"blocked","done_when":"`+"`true`"+`","why":"asked","meta":{"blocked by":"you"}}]}}`)
	q := proto.StepAsk{Step: "1", Kind: proto.AskClarify, Question: "Which name?"}
	rep := svc.peerOp(cs, nil, proto.PeerRequest{Op: "plan_ask", Ask: &q})
	if rep.Error != "" || rep.Asked == nil || rep.Asked.To != to {
		t.Fatalf("plan_ask: %+v", rep)
	}
	return rep.ID
}

// readyRead waits for ses's engine's Ready: until it is read, a stdio
// engine is taken to pull (setPull), and a send is kept as an item. A
// test of an older engine's push path waits for it.
func readyRead(t *testing.T, ses *session) {
	t.Helper()
	testwait.Until(t, "the engine's Ready", 0, func() bool {
		ses.actMu.Lock()
		defer ses.actMu.Unlock()
		return !ses.pullReadyOwed
	})
}

// A root pulls (docs/notes/work-queue-pull.md "Sent means kept"): the
// person's message is an item, kept in the registry before Send returns.
// Across an upgrade's handoff (Detach; the next dund adopts the linked
// engine), the items waiting are each read once: the report in its turn,
// held over the handoff, and the person's message behind it.
func TestPull_ARootsItemsAcrossAnUpgradeHandoff(t *testing.T) {
	dir := t.TempDir()
	sp := newLinkSpawner(t, engDir(t))
	sp.pull.Store(true)
	sp.peerTurns.Store(true)
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	rid, _ := svc.Create(alice, t.TempDir(), nil, "")
	root, _ := svc.Get(alice, rid)
	testwait.Until(t, "the root in its Next", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return root.pull && root.pullSettled()
	})
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	reportTo(t, svc, rid, "one")
	waitRecord(t, sp.fakeSpawner, "peer "+rid+": from ") // handed; its turn held: not committed
	if err := svc.Send(alice, rid, proto.NewCommand("", &proto.User{Content: "two"})); err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, c := range recordOf(t, dir, rid).Held {
		if u, ok := c.Payload.(*proto.User); ok && u.Content == "two" && personItem(c) {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("the person's message is not kept: %+v", recordOf(t, dir, rid).Held)
	}
	svc.Detach()
	svc2, err := New(dir, sp.next())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	close(gate)
	sp.mu.Lock()
	sp.peerGate = nil
	sp.mu.Unlock()
	testwait.Until(t, "both read on the adopted engine", 0, func() bool {
		return reads(t, svc2, rid, "one") == 1 && countRec(sp.fakeSpawner, "user "+rid+": two") == 1
	})
	r2, _ := svc2.Get(alice, rid)
	testwait.Until(t, "the queue empty", 0, func() bool {
		r2.actMu.Lock()
		defer r2.actMu.Unlock()
		return len(r2.queued) == 0
	})
	testwait.Never(t, "an item read twice", 100*time.Millisecond, func() bool {
		return reads(t, svc2, rid, "one") > 1 || countRec(sp.fakeSpawner, "user "+rid+": two") > 1
	})
}

// The person's message to a root goes past a pause (Stop all) and ahead
// of the items waiting, as their word written straight in did.
func TestPull_ThePersonsItemGoesFirstAndPastAPause(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	rid, _ := svc.Create(alice, t.TempDir(), nil, "") // pullSvc's root started before its engines pulled
	root, _ := svc.Get(alice, rid)
	testwait.Until(t, "the root in its Next", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return root.pull && root.pullSettled()
	})
	root.actMu.Lock()
	root.spend.Paused = "stopped"
	root.actMu.Unlock()
	reportTo(t, svc, root.id, "waits")
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "go on"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+root.id+": go on")
	if reads(t, svc, root.id, "waits") != 0 {
		t.Error("an item went past the pause with the person's")
	}
	// Read; gone from the queue at the Next that names it, after the turn.
	testwait.Until(t, "the person's item gone from the queue", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return len(root.queued) == 0 || !personItem(root.queued[0])
	})
}

// A NextOn to engine A that fails late, after B is attached, leaves B's
// slot held: A's release is A's alone.
func TestPull_ALateNextOnFailureSparesTheNextEnginesSlot(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	_, pwA := io.Pipe() // A never reads: its NextOn waits in its writer
	a.mu.Lock()
	engA := &deafEngine{Engine: a.eng, pw: pwA}
	a.eng = engA
	ew := a.ew
	a.ew = nil
	a.setWriter(engA)
	ewA := a.ew
	a.pullOn()
	a.eng = &deafEngine{Engine: engA.Engine} // B attached
	ewA.close(errEngineGone)
	a.ew = ew
	// B is not in its Next: no answer to one (answerNext, which gives an
	// idle holder's slot back) is a release this test could mistake for
	// A's. pullOn's late release does not read pull.
	a.actMu.Lock()
	a.pull, a.next = false, nil
	a.actMu.Unlock()
	a.mu.Unlock()
	svc.plans.Held(a.id, true)               // B's slot
	_ = pwA.CloseWithError(io.ErrClosedPipe) // A's NextOn fails now
	testwait.Until(t, "A's writer done", 0, func() bool { return ewA.wait(0) })
	a.mu.Lock() // the late failure runs under mu: past it, it ran
	a.eng = engA.Engine
	a.mu.Unlock()
	if !svc.plans.Holds(a.id) {
		t.Fatal("A's late NextOn failure gave back B's slot")
	}
}
