package dund

import (
	"errors"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Increment 2 of docs/notes/work-queue-pull.md "One start owner, write
// first": the plans loop is the one start owner, roots too, and one
// mayStart decides.

// A root that gave up, with work queued: a kick (an offer, a late
// put-back's) starts nothing; the person's message is the retry.
func TestGaveUp_AKickStartsNothingAndThePersonsSendRetries(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	root.mu.Lock()
	root.gaveUp = true
	root.mu.Unlock()
	starts := spawnCount(sp)
	if err := root.send(proto.NewCommand("", &proto.ServiceNotice{Text: "wake"})); err != nil {
		t.Fatal(err)
	}
	svc.offer(root) // as a late put-back does
	svc.plans.Sync()
	testwait.Never(t, "a start of a given-up root", 100*time.Millisecond, func() bool { return spawnCount(sp) > starts })
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "again"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+root.id+": again")
}

// A crash's restart is owed, not made: the plans loop starts it only if
// mayStart, so a root paused (Stop all) or forgotten since is not
// restarted.
func TestRestart_ACrashOfAPausedOrGoneRootRestartsNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*session)
	}{
		{"paused", func(s *session) {
			s.actMu.Lock()
			s.spend.Paused = plansvc.PausedStopped
			s.actMu.Unlock()
		}},
		{"gone", func(s *session) {
			s.mu.Lock()
			s.actMu.Lock()
			s.deleting = true
			s.actMu.Unlock()
			s.mu.Unlock()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, sp, _ := pullSvc(t, 1, 0)
			root := pullRoot(t, svc)
			tc.set(root)
			starts := spawnCount(sp)
			root.mu.Lock()
			eng := root.eng
			root.mu.Unlock()
			eng.Kill() // a crash: exited owes a restart after restartDelay
			testwait.Until(t, "the restart owed", 0, func() bool {
				root.actMu.Lock()
				defer root.actMu.Unlock()
				return root.engineOwed
			})
			svc.plans.Sync()
			testwait.Never(t, "a restart", 100*time.Millisecond, func() bool { return spawnCount(sp) > starts })
		})
	}
}

// A start that fails is start_failed, not gave_up: the item stays queued,
// and the session is not given up.
func TestStartFailed_IsItsOwnEventAndGivesNothingUp(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	sp.mu.Lock()
	sp.fail = errFakeSpawn
	sp.mu.Unlock()
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "one"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "start_failed in the log", 0, func() bool {
		return hasEvent(logEvents(t, root), func(ev proto.Event) bool {
			st, ok := ev.Payload.(*proto.EngineState)
			return ok && st.State == "start_failed" && st.Reason == errFakeSpawn.Error()
		}) > 0
	})
	if n := hasEvent(logEvents(t, root), func(ev proto.Event) bool {
		st, ok := ev.Payload.(*proto.EngineState)
		return ok && st.State == "gave_up"
	}); n != 0 {
		t.Fatalf("%d gave_up events for a failed start", n)
	}
	root.mu.Lock()
	gaveUp := root.gaveUp
	root.mu.Unlock()
	root.actMu.Lock()
	n := len(root.queued)
	root.actMu.Unlock()
	if gaveUp || n != 1 {
		t.Fatalf("gave up %v, queued %d: want not given up, the item queued", gaveUp, n)
	}
}

var errFakeSpawn = errors.New("no such binary")

// A crashed owner keeps its slot for its restart; paused at its budget in
// the restart delay, it is barred (mayStart) and gives the slot back.
func TestRestart_ACrashedOwnerPausedInTheDelayGivesItsSlotBack(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	svc.plans.Held(a.id, true) // its run's slot
	a.actMu.Lock()
	a.spend.Paused = plansvc.PausedBudget
	a.actMu.Unlock()
	a.mu.Lock()
	eng := a.eng
	a.mu.Unlock()
	eng.Kill() // a crash: the slot stays for the restart
	testwait.Until(t, "the engine gone", 0, func() bool { return !a.loaded() })
	svc.plans.Sync()
	svc.plans.Sync()
	if svc.plans.Holds(a.id) {
		t.Fatal("a barred owner with no engine holds its slot")
	}
}

// Under an upgrade hold a stopped root whose only items are automatic
// starts no engine (owedNow, upgradeHeld); the upgrade failing starts it.
func TestUpgrade_ARootWithOnlyAutomaticItemsStartsNoEngine(t *testing.T) {
	fastUpgrade(t)
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	busy := working(t, svc, false)
	svc.SetUpgradeInstall(func(string, string) error { return errors.New("no room on disk") })
	_ = svc.RequestUpgrade("/x/dun", "v2")
	if held, err := svc.queueIfUpgrading(root, proto.NewCommand("", &proto.User{Content: "later", Auto: true})); !held || err != nil {
		t.Fatalf("held %v, %v", held, err)
	}
	svc.plans.Sync()
	testwait.Never(t, "a start for an automatic item", 100*time.Millisecond, root.loaded)
	endUpgrade(t, svc, sp, busy)
	waitRecord(t, sp, "user "+root.id+": later")
}

// A put-back whose earlier put-backs left the queue since (a forget's
// drop, a pull) goes to the head of what is there: no index past its end
// (headBack.put panicked: slice bounds out of range).
func TestHeadBack_APutBackAfterTheQueueShrankGoesToItsHead(t *testing.T) {
	svc, _, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	h := &headBack{ses: root}
	h.put(0, proto.NewCommand("", &proto.User{Content: "zero"}), false)
	root.actMu.Lock()
	root.queued = nil // taken since
	root.actMu.Unlock()
	h.put(1, proto.NewCommand("", &proto.User{Content: "one"}), false)
	root.actMu.Lock()
	defer root.actMu.Unlock()
	if len(root.queued) != 1 || root.queued[0].Payload.(*proto.User).Content != "one" {
		t.Fatalf("queued %+v", root.queued)
	}
}
