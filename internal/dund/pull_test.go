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
	reportTo(t, svc, a.id, "once")
	testwait.Until(t, "committed, then the crash", 0, func() bool { return len(sp.items(a.id)) == 2 && !a.loaded() })
	sp.crashAfterCommit.Store(false)
	a.actMu.Lock()
	left := len(a.queued)
	a.actMu.Unlock()
	if left != 1 {
		t.Fatalf("queued %d: dund dropped the item before a Next named it", left)
	}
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
	svc.plans.Take(a.id)                                                                              // the choice, as decide makes it, before StartOwner answers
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
	svc.plans.Take(a.id) // the queue's choice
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

// A NextOn that does not go (the engine's input broke) leaves no slot
// held for the owner: it is not pulling, and nothing would end it.
func TestPull_AFailedNextOnLeavesNoSlot(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	svc.plans.Held(a.id, true)
	a.mu.Lock()
	eng := a.eng
	a.eng = brokenEngine{eng}
	a.pullOn()
	a.eng = eng
	a.mu.Unlock()
	if svc.plans.Holds(a.id) {
		t.Fatalf("a failed NextOn left the slot held: %s", svc.plans)
	}
}

// brokenEngine is an engine whose input refuses every write.
type brokenEngine struct{ Engine }

func (brokenEngine) Stdin() io.Writer { return brokenWriter{} }

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// One slot, root → P → C, and B waiting. C's turn asks (its ask goes to
// P, askup.go) and keeps its slot while it waits. P is Asked: the queue
// admits it past the cap (OwnerNow.Asked); it reads the ask and answers
// it, and C goes on. B, which waits for a slot, does not start beside
// them; it starts once they are done.
func TestPull_AQuestionToASessionAdmitsItPastTheCap(t *testing.T) {
	svc, sp, p, cs, b, ask := askedRig(t)
	id := ask()
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ") // P ran, C in its slot
	if !svc.plans.Holds(cs.id) {
		t.Fatalf("C's turn on its question gave its slot back: %s", svc.plans)
	}
	answered(t, svc, sp, p, cs, b, id)
}

// askedRig is P idle, its child C in the one slot (plans.running 1), in
// a turn waiting on ask_user, B (its brief bBrief) waiting for a slot; ask
// has C's question go to P (P is Asked).
func askedRig(t *testing.T, bBrief ...string) (svc *Service, sp *fakeSpawner, p, cs *session, b string, ask func() string) {
	svc, sp, root := pullSvc(t, 1, 0)
	p = idle(t, svc, sp, root, "parent")[0]
	c := spawnBrief(t, svc, p, proto.PlanSpawnReq{Brief: "askid pa1"}).ID // its ask_user waits on the ask below (pa1)
	testwait.Until(t, "C's turn", 0, func() bool { return briefStarted(sp, c, "askid pa1") })
	bb := "two"
	if len(bBrief) > 0 {
		bb = bBrief[0]
	}
	b = spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: bb}).ID
	if !svc.plans.Queued(b) {
		t.Fatalf("B does not wait: %s", svc.plans)
	}
	cs, _ = svc.Get(alice, c)
	writePlanJSON(t, cs.workspace, cs.id, `{"graph":{"goal":"name it","nodes":[{"id":"1","title":"Pick a name","status":"blocked","done_when":"`+"`true`"+`","why":"asked","meta":{"blocked by":"you"}}]}}`)
	ask = func() string {
		q := proto.StepAsk{Step: "1", Kind: proto.AskClarify, Question: "Which name?"}
		rep := svc.peerOp(cs, nil, proto.PeerRequest{Op: "plan_ask", Ask: &q})
		if rep.Error != "" || rep.Asked == nil || rep.Asked.To != p.id || rep.ID != "pa1" { // pa1: C's ask_user waits on it
			t.Fatalf("plan_ask: %+v", rep)
		}
		return rep.ID
	}
	return svc, sp, p, cs, b, ask
}

// stopped stops ses's engine and waits for it to exit.
func stopped(t *testing.T, ses *session) {
	t.Helper()
	ses.stop()
	testwait.Until(t, ses.id+"'s engine gone", 0, func() bool { return !ses.loaded() })
}

// answered is P's answer to ask id reaching C, B still waiting; then C's
// turn ends and B starts in its slot.
func answered(t *testing.T, svc *Service, sp *fakeSpawner, p, cs *session, b, id string) {
	t.Helper()
	if r := svc.peerOp(p, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: id, Note: "dun"}}); r.Error != "" {
		t.Fatalf("P's answer: %+v", r)
	}
	waitRecord(t, sp, "control "+cs.id+": plan-answer")
	if briefStarted(sp, b, "two") {
		t.Fatalf("B started past the cap: %s", svc.plans)
	}
	finish(t, svc, cs.id)
	testwait.Until(t, "B's turn", 0, func() bool { return briefStarted(sp, b, "two") })
}

// P's engine exits after the queue admitted it, before it read the
// question, and is not restarted (a stop): its slot goes back and it
// waits again. P is still Asked, so it is admitted again past the cap;
// its next engine reads the question, and P answers.
func TestPull_AnAskedSessionWhoseEngineExitsIsAdmittedAgain(t *testing.T) {
	svc, sp, p, cs, b, ask := askedRig(t)
	sp.onItem.Store(func(id string) {
		if id == p.id {
			p.mu.Lock()
			p.stopping = true // no restart: the exit gives the slot back
			p.mu.Unlock()
		}
	})
	sp.crashOnItem.Store(p.id)
	id := ask()
	waitRecord(t, sp, "crash on item "+p.id)
	sp.onItem.Store(func(string) {})
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ")
	answered(t, svc, sp, p, cs, b, id)
}

// P's start fails: its slot goes back (none leaks) and the question goes
// up the chain, as for any start that fails.
func TestPull_AnAskedSessionWhoseStartFailsLeavesNoSlot(t *testing.T) {
	svc, sp, p, cs, b, ask := askedRig(t)
	stopped(t, p)
	sp.mu.Lock()
	sp.fail = errors.New("no engine")
	sp.mu.Unlock()
	id := ask()
	testwait.Until(t, "the question moved up", 0, func() bool {
		r, ok := svc.asks.ByID(id)
		return ok && r.To != p.id
	})
	testwait.Until(t, "P's slot back", 0, func() bool { return !svc.plans.Holds(p.id) })
	sp.mu.Lock()
	sp.fail = nil
	sp.mu.Unlock()
	finish(t, svc, cs.id)
	testwait.Until(t, "B's turn", 0, func() bool { return briefStarted(sp, b, "two") })
}

// P is paused once the queue admitted it (its engine starting), and its
// engine stops: it waits out the pause, past no cap; resumed, it starts,
// reads the question and answers.
func TestPull_APausedAskedSessionStartsWhenResumed(t *testing.T) {
	svc, sp, p, cs, b, ask := askedRig(t)
	stopped(t, p)
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.gate = gate
	sp.mu.Unlock()
	id := ask()
	testwait.Until(t, "P's engine starting", 0, func() bool { return p.loaded() })
	p.actMu.Lock()
	p.spend.Paused = plansvc.PausedBudget
	p.actMu.Unlock()
	sp.mu.Lock()
	sp.gate = nil
	sp.mu.Unlock()
	close(gate)
	stopped(t, p) // its engine exits at the pause (a crash's restart ignores it: aw4 i_1mb28eay6bqd6gd6tnn2zn)
	testwait.Until(t, "P's slot back", 0, func() bool { return !svc.plans.Holds(p.id) })
	testwait.Never(t, "P started paused", 100*time.Millisecond, func() bool { return p.loaded() })
	p.actMu.Lock()
	p.spend.Paused = ""
	p.actMu.Unlock()
	svc.planPoke() // as budgetRearm, the pause lifted
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ")
	answered(t, svc, sp, p, cs, b, id)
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

// P, admitted past the cap while Asked, answers; its queue still has a
// report. Over the cap and no longer Asked, its next Next gives the slot
// back: B, which waited first, starts before P reads the report.
func TestPull_AnAnsweredSessionPastTheCapGivesItsSlotBack(t *testing.T) {
	svc, sp, p, cs, b, ask := askedRig(t)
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
	id := ask()
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ")
	reportTo(t, svc, p.id, "r1") // read in a turn held at the gate, P still Asked
	waitRecord(t, sp, "peer "+p.id+": from ")
	reportTo(t, svc, p.id, "r2")
	if r := svc.peerOp(p, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: id, Note: "dun"}}); r.Error != "" {
		t.Fatalf("P's answer: %+v", r)
	}
	waitRecord(t, sp, "control "+cs.id+": plan-answer")
	close(gate)
	testwait.Until(t, "P read r1", 0, func() bool { return reads(t, svc, p.id, "r1") == 1 })
	testwait.Until(t, "P's slot back", 0, func() bool { return svc.plans.Queued(p.id) })
	if reads(t, svc, p.id, "r2") != 0 || briefStarted(sp, b, "two") {
		t.Fatalf("past the cap, not asked: r2 read %d, B started %v; %s", reads(t, svc, p.id, "r2"), briefStarted(sp, b, "two"), svc.plans)
	}
	finish(t, svc, cs.id)
	testwait.Until(t, "P read r2", 0, func() bool { return reads(t, svc, p.id, "r2") == 1 })
	if i, j := recIndex(sp, "user "+b+": two"), recIndex(sp, "peerturn "+p.id+": r2"); i < 0 || i > j && j >= 0 {
		t.Fatalf("B (%d) did not start before P read r2 (%d)", i, j)
	}
}

// An ask whose asker is not in a turn waiting on it (stopped here) lifts
// no cap: P, its question waiting, waits for a slot as any owner.
func TestPull_AStaleAskLiftsNoCap(t *testing.T) {
	svc, sp, p, cs, b, ask := askedRig(t, "slow")
	stopped(t, cs) // C's slot goes to B
	testwait.Until(t, "B's turn", 0, func() bool { return briefStarted(sp, b, "slow") })
	ask()
	testwait.Until(t, "P waits", 0, func() bool { return svc.plans.Queued(p.id) })
	testwait.Never(t, "P past the cap", 100*time.Millisecond, func() bool { return countRec(sp, "waking notice "+p.id) > 0 })
	finish(t, svc, b)
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ")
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

// Three workers at plans.running 2: X holds a slot with work queued, C
// (P's child) holds the other, blocked in ask_user on P. P is admitted
// past the cap (Asked), answers, and at its next Next gives the slot
// back; X keeps its slot and reads all its work. The person's Take on B
// is given back the same way: unrelated A keeps its slot.
func TestPull_TheOvershootEndsAtTheOwnerThatMadeIt(t *testing.T) {
	svc, sp, root := pullSvc(t, 2, 0)
	o := idle(t, svc, sp, root, "parent", "x")
	p, x := o[0], o[1]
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
	for _, r := range []string{"x1", "x2", "x3"} {
		reportTo(t, svc, x.id, r)
	}
	waitRecord(t, sp, "peer "+x.id+": from ") // X's turn on x1, held: X holds its slot
	c := spawnBrief(t, svc, p, proto.PlanSpawnReq{Brief: "askid pa1"}).ID
	testwait.Until(t, "C's turn", 0, func() bool { return briefStarted(sp, c, "askid pa1") })
	cs, _ := svc.Get(alice, c)
	writePlanJSON(t, cs.workspace, cs.id, `{"graph":{"goal":"name it","nodes":[{"id":"1","title":"Pick a name","status":"blocked","done_when":"`+"`true`"+`","why":"asked","meta":{"blocked by":"you"}}]}}`)
	q := proto.StepAsk{Step: "1", Kind: proto.AskClarify, Question: "Which name?"}
	if rep := svc.peerOp(cs, nil, proto.PeerRequest{Op: "plan_ask", Ask: &q}); rep.Error != "" || rep.ID != "pa1" {
		t.Fatalf("plan_ask: %+v", rep)
	}
	waitRecord(t, sp, "waking notice "+p.id+": [dun] ") // P past the cap
	reportTo(t, svc, p.id, "p1")                        // read in a turn held at the gate: P holds its slot, Asked
	waitRecord(t, sp, "peer "+p.id+": from ")
	if r := svc.peerOp(p, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: "pa1", Note: "dun"}}); r.Error != "" {
		t.Fatalf("P's answer: %+v", r)
	}
	waitRecord(t, sp, "control "+c+": plan-answer")
	reportTo(t, svc, p.id, "p2") // P's next item, after its answer: P counts again
	close(gate)
	testwait.Until(t, "X read its work", 0, func() bool {
		return reads(t, svc, x.id, "x1") == 1 && reads(t, svc, x.id, "x2") == 1 && reads(t, svc, x.id, "x3") == 1
	})
	testwait.Until(t, "P read p2", 0, func() bool { return reads(t, svc, p.id, "p2") == 1 })
	if i, j := recIndex(sp, "peerturn "+x.id+": x3"), recIndex(sp, "peerturn "+p.id+": p2"); j < i {
		t.Fatalf("P read p2 (%d) before X its x3 (%d): P kept a slot past the cap", j, i)
	}

	// The person's Take on B, with A and X in the two slots: B's turn
	// runs, and B's next Next gives the slot back; A keeps its own.
	finish(t, svc, c)
	o2 := idle(t, svc, sp, root, "a", "b")
	a, b := o2[0], o2[1]
	sp.mu.Lock()
	sp.peerGate = make(chan struct{})
	g2 := sp.peerGate
	sp.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-g2:
		default:
			close(g2)
		}
	})
	reportTo(t, svc, a.id, "a1")
	reportTo(t, svc, x.id, "x4")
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
	close(g2)
	testwait.Until(t, "A read its work", 0, func() bool { return reads(t, svc, a.id, "a1") == 1 && reads(t, svc, a.id, "a2") == 1 })
	testwait.Until(t, "B read b1", 0, func() bool { return reads(t, svc, b.id, "b1") == 1 })
}

// The Asked deadlock across a restart: C, in the one slot, is adopted by
// the next dund mid-ask (its engine's turn_state, replayed at attach,
// says it waits on ask pa1). Its question to P then admits P past the cap
// in the new dund; P answers, and B waits for C's slot throughout.
func TestPull_AnAdoptedAskerStillLendsItsSlot(t *testing.T) {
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
	p := idle(t, svc, sp.fakeSpawner, root, "parent")[0]
	c := spawnBrief(t, svc, p, proto.PlanSpawnReq{Brief: "askid pa1"}).ID
	testwait.Until(t, "C's turn", 0, func() bool { return briefStarted(sp.fakeSpawner, c, "askid pa1") })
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
	sp2 := sp.next()
	sp2.pull.Store(true)
	sp2.peerTurns.Store(true)
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	cs, _ := svc2.Get(alice, c)
	testwait.Until(t, "C adopted, asking", 0, func() bool {
		cs.actMu.Lock()
		defer cs.actMu.Unlock()
		return cs.loaded() && cs.asking && cs.ask != nil && cs.ask.AskID == "pa1"
	})
	writePlanJSON(t, cs.workspace, cs.id, `{"graph":{"goal":"name it","nodes":[{"id":"1","title":"Pick a name","status":"blocked","done_when":"`+"`true`"+`","why":"asked","meta":{"blocked by":"you"}}]}}`)
	q := proto.StepAsk{Step: "1", Kind: proto.AskClarify, Question: "Which name?"}
	rep := svc2.peerOp(cs, nil, proto.PeerRequest{Op: "plan_ask", Ask: &q})
	if rep.Error != "" || rep.ID != "pa1" || rep.Asked == nil || rep.Asked.To != p.id {
		t.Fatalf("plan_ask: %+v", rep)
	}
	waitRecord(t, sp.fakeSpawner, "waking notice "+p.id+": [dun] ") // P's engine, adopted
	p2, _ := svc2.Get(alice, p.id)
	if r := svc2.peerOp(p2, nil, proto.PeerRequest{Op: "ask_answer", Answer: &proto.PlanAnswer{ID: rep.ID, Note: "dun"}}); r.Error != "" {
		t.Fatalf("P's answer: %+v", r)
	}
	waitRecord(t, sp.fakeSpawner, "control "+c+": plan-answer")
	if briefStarted(sp2.fakeSpawner, b, "two") {
		t.Fatalf("B started past the cap: %s", svc2.plans)
	}
	finish(t, svc2, c)
	testwait.Until(t, "B's turn", 0, func() bool { return briefStarted(sp2.fakeSpawner, b, "two") })
}
