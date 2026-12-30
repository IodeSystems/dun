package dund

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Increment 2 of docs/notes/work-queue-pull.md "Sent means kept": a notice
// to a pull session is an item when it is posted; forget tells a peer
// message's sender it was not read; a session with items waiting is not
// dropped.

// stoppedRoot is a pull root whose engine is stopped; persist on keeps it.
func stoppedRoot(t *testing.T, svc *Service) *session {
	t.Helper()
	root := pullRoot(t, svc)
	if _, _, err := svc.SetPersist(alice, root.id, "on"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Stop(alice, root.id); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the engine gone", 0, func() bool { return !root.loaded() })
	return root
}

// heldNotice reports whether session id's registry record has a notice
// that says text.
func heldNotice(t *testing.T, dir, id, text string) bool {
	for _, c := range recordOf(t, dir, id).Held {
		if n, ok := c.Payload.(*proto.ServiceNotice); ok && strings.Contains(n.Text, text) && c.WorkItem != "" {
			return true
		}
	}
	return false
}

// A quiet notice to a stopped root is an item in the registry, starts no
// engine and leaves no owner owed; the person's next message starts the
// engine, and the notice rides that turn.
func TestPull_AQuietNoticeIsKeptAndStartsNothing(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	starts := spawnCount(sp)
	n := plansvc.Notice{Event: "changed", By: "you", Body: []string{"quiet one"}}
	if err := (planHost{svc}).Tell(alice, root.id, "", n); err != nil {
		t.Fatal(err)
	}
	if !heldNotice(t, svc.dir, root.id, "quiet one") {
		t.Fatalf("the quiet notice is not kept: %+v", recordOf(t, svc.dir, root.id).Held)
	}
	testwait.Never(t, "an engine started for a quiet notice", 100*time.Millisecond, func() bool {
		return root.loaded() || spawnCount(sp) > starts
	})
	root.actMu.Lock()
	wakes := root.queuedWakes()
	root.actMu.Unlock()
	if wakes {
		t.Error("a quiet notice counts as work")
	}
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "go"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+root.id+": go")
	waitRecord(t, sp, "notice "+root.id+": ")
	testwait.Until(t, "the queue empty", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return len(root.queued) == 0
	})
}

// A waking notice to a stopped root starts its engine, which reads it.
func TestPull_AWakingNoticeStartsTheEngine(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	n := plansvc.Notice{Event: "answered", By: "you", Body: []string{"wake one"}, Wake: true}
	if err := (planHost{svc}).Tell(alice, root.id, "", n); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "waking notice "+root.id+": ")
}

// A session with an item waiting is not dropped when its engine stops
// (dropIfEmpty): the item is the sender's, sent and not yet read.
func TestPull_ASessionWithItemsIsNotDropped(t *testing.T) {
	svc, _, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	if err := (planHost{svc}).Tell(alice, root.id, "", plansvc.Notice{Event: "changed", By: "you", Body: []string{"kept"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SetPersist(alice, root.id, "off"); err != nil {
		t.Fatal(err)
	}
	setAsked(t, root.id, false) // nothing asked in it: only the item keeps it
	if err := svc.Stop(alice, root.id); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(alice, root.id); err != nil {
		t.Fatalf("dropped with an item waiting: %v", err)
	}
	if _, err := svc.DeleteEmpty(alice, root.id); err == nil {
		t.Fatal("DeleteEmpty deleted a session with an item waiting")
	}
}

// Forget of a session with a peer message waiting tells its sender, with
// a waking notice, that it was not read. The message is quiet (no wake), so
// it starts no engine and waits.
func TestForget_TellsEachSenderItsMessageWasNotRead(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	to := stoppedRoot(t, svc)
	from := pullRoot(t, svc)
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "msg", To: to.id, Text: "please look\nat this"}); rep.Error != "" {
		t.Fatalf("msg: %+v", rep)
	}
	to.actMu.Lock()
	n := len(to.queued)
	to.actMu.Unlock()
	if n != 1 {
		t.Fatalf("the message is not queued: %d items", n)
	}
	if err := svc.Forget(alice, to.id); err != nil {
		t.Fatal(err)
	}
	got := waitRecord(t, sp, "waking notice "+from.id+": ")
	if !strings.Contains(got, "was not read") || !strings.Contains(got, "please look") || strings.Contains(got, "at this") {
		t.Errorf("the sender's notice: %q", got)
	}
}

// An AgentCmd tell is refused: no engine runs an in-process child since 6e.
func TestSend_AnAgentTellIsRefused(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := pullRoot(t, svc)
	err := svc.Send(alice, root.id, proto.NewCommand("", &proto.AgentCmd{ID: "1", Action: "tell", Content: "x"}))
	if !errors.Is(err, errTellGone) {
		t.Fatalf("tell: %v", err)
	}
	if slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "agent "+root.id) }) {
		t.Error("the tell reached the engine")
	}
}

// A link engine's upgrade handoff with notices waiting (Detach; the next
// dund adopts the engine): a quiet notice posted while the engine's turn
// runs, and a waking one, are each read once on the adopted engine.
func TestPull_NoticesAcrossAnUpgradeHandoff(t *testing.T) {
	dir := t.TempDir()
	sp := newLinkSpawner(t, engDir(t))
	sp.pull.Store(true)
	sp.peerTurns.Store(true)
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	root := pullRoot(t, svc)
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	reportTo(t, svc, root.id, "one")
	waitRecord(t, sp.fakeSpawner, "peer "+root.id+": from ") // handed; its turn held: not committed
	for _, n := range []plansvc.Notice{
		{Event: "changed", By: "you", Body: []string{"quiet two"}},
		{Event: "answered", By: "you", Body: []string{"waking three"}, Wake: true},
	} {
		if err := (planHost{svc}).Tell(alice, root.id, "", n); err != nil {
			t.Fatal(err)
		}
	}
	if !heldNotice(t, dir, root.id, "quiet two") || !heldNotice(t, dir, root.id, "waking three") {
		t.Fatalf("the notices are not in the registry: %+v", recordOf(t, dir, root.id).Held)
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
	said := func(text string) int {
		n := 0
		for _, r := range sp.received() {
			if strings.HasPrefix(r, "notice "+root.id+": ") || strings.HasPrefix(r, "waking notice "+root.id+": ") {
				n += strings.Count(r, text)
			}
		}
		return n
	}
	testwait.Until(t, "each read on the adopted engine", 0, func() bool {
		return reads(t, svc2, root.id, "one") == 1 && said("quiet two") == 1 && said("waking three") == 1
	})
	r2, _ := svc2.Get(alice, root.id)
	testwait.Until(t, "the queue empty", 0, func() bool {
		r2.actMu.Lock()
		defer r2.actMu.Unlock()
		return len(r2.queued) == 0
	})
	testwait.Never(t, "a notice read twice", 100*time.Millisecond, func() bool {
		return reads(t, svc2, root.id, "one") > 1 || said("quiet two") > 1 || said("waking three") > 1
	})
}
