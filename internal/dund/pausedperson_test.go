package dund

import (
	"testing"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The person's message goes past a pause (Stop all) on every path that
// sends the queue (owedNow): sent while the engine stops, it starts the
// next engine; to an engine without CapPull, it is pushed.

// A root on pull, paused by Stop all, its engine reading its stop line:
// the person's message is kept, and when the engine exits the next one
// starts and reads it.
func TestPull_ThePersonsMessageDuringAStopStartsTheNextEngine(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := pullRoot(t, svc)
	if _, _, err := svc.SetPersist(alice, root.id, "on"); err != nil {
		t.Fatal(err)
	}
	starts := spawnCount(sp)
	// The engine reads its stop line and goes on (stuck) until the test
	// ends it: the message comes between the stop line and the exit.
	sp.stuck.Store(true)
	t.Cleanup(func() { sp.stuck.Store(false) })
	// Stop all's step 1 and the stop line; the engine's Next is answered
	// by the stop, so the message is not handed to the engine that ends.
	root.mu.Lock()
	root.actMu.Lock()
	root.spend.Paused = plansvc.PausedStopped
	root.next = nil
	root.actMu.Unlock()
	root.stopping = true
	_ = root.writer().put(engLine{b: []byte(`{"type":"stop"}` + "\n"), kind: "Stop"})
	root.mu.Unlock()
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "go on"})); err != nil {
		t.Fatal(err)
	}
	if spawnCount(sp) != starts {
		t.Fatal("an engine started while the old one ran")
	}
	sp.stuck.Store(false)
	root.mu.Lock()
	eng := root.eng
	root.mu.Unlock()
	eng.Kill() // the stop's end
	waitRecord(t, sp, "user "+root.id+": go on")
	if spawnCount(sp) <= starts {
		t.Error("read with no new engine")
	}
}

// An engine without CapPull, its root paused: the person's message starts
// it and is pushed; the item behind it waits for the person.
func TestPull_ThePersonsMessageToAPausedOlderEngineIsPushed(t *testing.T) {
	svc, sp, _ := newSvc(t) // its engines do not pull
	rid, _ := svc.Create(alice, t.TempDir(), nil, "")
	root, _ := svc.Get(alice, rid)
	readyRead(t, root)
	if _, _, err := svc.SetPersist(alice, rid, "on"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Stop(alice, rid); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the engine gone", 0, func() bool { return !root.loaded() })
	root.actMu.Lock()
	root.spend.Paused = plansvc.PausedStopped
	root.actMu.Unlock()
	if err := svc.Send(alice, rid, proto.NewCommand("", &proto.User{Content: "go on"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+rid+": go on")
	testwait.Until(t, "the queue empty", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return len(root.queued) == 0
	})
}

// spawnCount is how many engines sp started.
func spawnCount(sp *fakeSpawner) int {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return len(sp.spawns)
}

// pullRoot is a root of svc on pull, in its Next.
func pullRoot(t *testing.T, svc *Service) *session {
	t.Helper()
	rid, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := svc.Get(alice, rid)
	testwait.Until(t, "the root in its Next", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return root.pull && root.pullSettled()
	})
	return root
}
