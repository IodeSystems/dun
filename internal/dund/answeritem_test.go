package dund

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/proto"
)

// Increment 3 of docs/notes/work-queue-pull.md "Sent means kept": the
// person's answer is a work item for an engine that says CapAnswerItems,
// saved before Send returns; one with CapPull alone is pushed it.

// askingRoot is a pull root whose turn waits on its question.
func askingRoot(t *testing.T, svc *Service) *session {
	t.Helper()
	root := pullRoot(t, svc)
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "ask"})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return root.openAsk() != nil })
	return root
}

// answerCount is how many times session id's engines read answer value.
func answerCount(sp *fakeSpawner, id, value string) int {
	return countRec(sp, "answer "+id+": "+value)
}

// The person's answer to a question open in a pull engine is an item,
// in the registry when the engine is handed it, and read once.
func TestPull_ThePersonsAnswerIsAnItem(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := askingRoot(t, svc)
	var kept atomic.Bool
	sp.onItem.Store(func(id string) {
		if id != root.id {
			return
		}
		for _, c := range recordOf(t, svc.dir, id).Held {
			if a, ok := c.Payload.(*proto.Answer); ok && a.Value == "b" && personItem(c) {
				kept.Store(true)
			}
		}
	})
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.Answer{Value: "b"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "answer "+root.id+": b")
	if !kept.Load() {
		t.Error("the answer was not in the registry when it was handed")
	}
	testwait.Until(t, "the queue empty", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return len(root.queued) == 0
	})
	testwait.Never(t, "the answer read twice", 100*time.Millisecond, func() bool { return answerCount(sp, root.id, "b") > 1 })
}

// An engine with CapPull alone (v0.26's) never takes an answer item: it
// is pushed the answer as a command, as before.
func TestPull_AnAnswerToAnEngineWithPullAloneIsPushed(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	sp.noAnswerItems.Store(true)
	root := askingRoot(t, svc)
	var asItem atomic.Bool
	sp.onItem.Store(func(id string) {
		if id == root.id {
			asItem.Store(true)
		}
	})
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.Answer{Value: "b"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "answer "+root.id+": b")
	if asItem.Load() {
		t.Error("an engine with CapPull alone was handed the answer as an item")
	}
}

// An answer sent while a pull engine stops is an item: the next engine
// asks the question again and reads it, once, after the re-ask. pullOnly:
// the next engine lists CapPull alone (v0.26's, a rollback): the item is
// pushed to it raw, on the Next its replay sends (cmd/dun's replay waits
// for its slot; v0.26 sends a Next there too), not on the push path. The push side:
// TestAnswerInTheStopIsSavedForTheNextEngine.
func TestPull_AnAnswerInTheStopIsReadByTheNextEngine(t *testing.T) {
	for _, pullOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "items", true: "pull-only"}[pullOnly], func(t *testing.T) { answerInTheStop(t, pullOnly) })
	}
}

func answerInTheStop(t *testing.T, pullOnly bool) {
	old := questionPending
	questionPending = func(string, string) bool { return true }
	t.Cleanup(func() { questionPending = old })
	svc, sp, _ := pullSvc(t, 1, 0)
	root := pullRoot(t, svc)
	id := root.id
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "replayask"}))
	waitFor(t, func() bool { return root.openAsk() != nil })
	askID := root.openAsk().AskID
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hang"})) // its stop takes stopGrace: the gap
	waitRecord(t, sp, "user "+id+": hang")
	restarted := make(chan error, 1)
	go func() { restarted <- svc.RestartEngine(alice, id) }()
	waitFor(t, func() bool { root.mu.Lock(); defer root.mu.Unlock(); return root.stopping && root.eng != nil })
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.Answer{Value: "a", AskID: askID})); err != nil {
		t.Fatal(err)
	}
	sp.noAnswerItems.Store(pullOnly)
	if err := <-restarted; err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "answer "+id+": a")
	var order []string
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "reasked "+id) || r == "answer "+id+": a" {
			order = append(order, r)
		}
	}
	if len(order) != 2 || !strings.HasPrefix(order[0], "reasked ") {
		t.Fatalf("the answer and the re-ask: %q; want the re-ask, then the answer once", order)
	}
	if n := countRec(sp, "answer item to a pull-only engine "+id); n != 0 {
		t.Fatal("an engine with CapPull alone was handed the answer as an item")
	}
}

// A plain Stop (the person's, not Stop all): the person answers and sends
// while the stop line is out. Both are saved, and when the engine ends the
// next one starts and reads each once.
func TestStop_TheAnswerAndMessageDuringAStopStartTheNextEngine(t *testing.T) {
	for _, owner := range []bool{false, true} {
		t.Run(map[bool]string{false: "root", true: "owner"}[owner], func(t *testing.T) { stopDuringAnswer(t, owner) })
	}
}

func stopDuringAnswer(t *testing.T, owner bool) {
	svc, sp, from := pullSvc(t, 1, 0)
	var root *session
	if owner {
		root = idle(t, svc, sp, from, "child")[0]
		if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "ask"})); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return root.openAsk() != nil })
	} else {
		root = askingRoot(t, svc)
	}
	id := root.id
	if _, _, err := svc.SetPersist(alice, id, "on"); err != nil {
		t.Fatal(err)
	}
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hang"})) // it ignores the stop: the kill after stopGrace ends it
	waitRecord(t, sp, "user "+id+": hang")
	stopped := make(chan error, 1)
	go func() { stopped <- svc.Stop(alice, id) }()
	waitFor(t, func() bool { root.mu.Lock(); defer root.mu.Unlock(); return root.stopping && root.eng != nil })
	starts := spawnCount(sp)
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.Answer{Value: "b"})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "two"})); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "both read on the next engine", 0, func() bool {
		return spawnCount(sp) > starts && answerCount(sp, id, "b") == 1 && countRec(sp, "user "+id+": two") == 1
	})
	testwait.Never(t, "one read twice", 100*time.Millisecond, func() bool {
		return answerCount(sp, id, "b") > 1 || countRec(sp, "user "+id+": two") > 1
	})
}

// A stop that gives up on an engine that does not exit (stuck): the
// person's message is saved, and the session says once that it waits
// until the engine ends.
func TestStop_AStuckEngineSaysTheMessageWaitsOnce(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := pullRoot(t, svc)
	if _, _, err := svc.SetPersist(alice, root.id, "on"); err != nil {
		t.Fatal(err)
	}
	sp.stuck.Store(true)
	t.Cleanup(func() { sp.stuck.Store(false) })
	if err := svc.Stop(alice, root.id); err != nil { // gives up after its kill: 3 stopGrace
		t.Fatal(err)
	}
	said := func() int {
		n := 0
		for _, ev := range logEvents(t, root) {
			if nt, ok := ev.Payload.(*proto.Notification); ok && nt.Text == stuckText {
				n++
			}
		}
		return n
	}
	for _, m := range []string{"one", "two"} {
		if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: m})); err != nil {
			t.Fatal(err)
		}
	}
	if n := said(); n != 1 {
		t.Fatalf("said %d times, want once", n)
	}
	root.actMu.Lock()
	n := len(root.queued)
	root.actMu.Unlock()
	if n != 2 {
		t.Fatalf("%d items saved, want 2", n)
	}
}

// An answer pushed raw (an engine with CapPull alone) whose write fails,
// refused at once or by the writer later, goes back to the queue's head,
// in order, with its work id.
func TestPull_ARawAnswerWhoseWriteFailsIsPutBack(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "refused", true: "late"}[late], func(t *testing.T) {
			svc, sp, _ := pullSvc(t, 1, 0)
			sp.noAnswerItems.Store(true)
			root := pullRoot(t, svc)
			a1 := proto.NewCommand("", &proto.Answer{Value: "x", AskID: "q1"})
			a1.WorkItem = personItemPrefix + newWorkItem()
			a2 := proto.NewCommand("", &proto.Answer{Value: "y", AskID: "q2"})
			a2.WorkItem = personItemPrefix + newWorkItem()
			root.mu.Lock()
			ew := root.ew
			bad := newEngWriter(brokenWriter{}, root.id) // late: the put goes, the write fails
			if !late {
				bad.close(errEngineGone) // refused: the put fails
			}
			root.ew = bad
			root.actMu.Lock()
			u := proto.NewCommand("", &proto.User{Content: "after", Auto: true})
			u.WorkItem = newWorkItem() // the Next's own answer, behind the answers
			root.queued = append([]proto.Command{a1, a2, u}, root.queued...)
			root.actMu.Unlock()
			root.actMu.Lock()
			hadNext := root.next != nil
			root.actMu.Unlock()
			root.mu.Unlock()
			svc.answerNext(root)
			if !late {
				root.actMu.Lock()
				open := root.next != nil
				root.actMu.Unlock()
				if hadNext && !open {
					t.Error("a refused write consumed the Next: nothing answers it now")
				}
			}
			testwait.Until(t, "both back at the head, in order", 0, func() bool {
				root.actMu.Lock()
				defer root.actMu.Unlock()
				return len(root.queued) >= 2 && root.queued[0].WorkItem == a1.WorkItem && root.queued[1].WorkItem == a2.WorkItem
			})
			root.mu.Lock()
			root.ew.close(errEngineGone)
			root.ew = ew
			root.mu.Unlock()
		})
	}
}

// An owner whose engine gives up with work queued: the person is told
// once how many items wait, and the queue does not start it again
// (ownerNow owes it nothing); their send is the retry.
func TestGaveUp_AnOwnerWithWorkIsToldAndNotRestarted(t *testing.T) {
	svc, sp, from := pullSvc(t, 1, 0)
	o := idle(t, svc, sp, from, "child")[0]
	o.mu.Lock()
	o.restarts, o.restartStart = restartMax, time.Now() // its next crash is past the cap
	o.mu.Unlock()
	if err := svc.Send(alice, o.id, proto.NewCommand("", &proto.User{Content: "crash", Auto: true})); err != nil {
		t.Fatal(err)
	}
	gaveUp := func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.gaveUp && o.eng == nil
	}
	testwait.Until(t, "the engine given up", 0, gaveUp)
	said := 0
	for _, ev := range logEvents(t, o) {
		if nt, ok := ev.Payload.(*proto.Notification); ok && strings.HasPrefix(nt.Text, "The engine gave up after 3 restarts; ") {
			said++
			if !strings.Contains(nt.Text, "1 items wait") {
				t.Errorf("the line: %q", nt.Text)
			}
		}
	}
	if said != 1 {
		t.Fatalf("said %d times, want once", said)
	}
	if on, ok := o.ownerNow(); !ok || on.Owed {
		t.Fatalf("ownerNow %+v: a given-up owner is owed a start", on)
	}
	starts := spawnCount(sp)
	svc.plans.Poke()
	testwait.Never(t, "the queue restarted it", 200*time.Millisecond, func() bool { return spawnCount(sp) > starts })
}
