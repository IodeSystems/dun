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
// asks the question again and reads it, once, after the re-ask.
func TestPull_AnAnswerInTheStopIsReadByTheNextEngine(t *testing.T) {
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
}
