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
