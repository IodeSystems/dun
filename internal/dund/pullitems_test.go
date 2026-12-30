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
// engine; the notice is handed after it (the person's message goes first).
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

// A quiet notice to an owner idle in its Next with no slot is handed at
// once (it costs no turn): the owner commits it, and the tree of a `dun -p`
// run settles after it, so the run ends (tree_settled).
func TestPull_AQuietNoticeToAnIdleOwnerIsHandedAndTheTreeSettles(t *testing.T) {
	svc, sp, root, settled := pullTree(t)
	testwait.Until(t, "the root's first settle", 0, func() bool { return settled() == 1 })
	o := idle(t, svc, sp, root, "child")[0]
	testwait.Until(t, "the tree settled with the child", 0, func() bool { return settled() >= 2 })
	before := settled()
	if err := (planHost{svc}).Tell(alice, o.id, "", plansvc.Notice{Event: "changed", By: "you", Body: []string{"fyi"}}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "notice "+o.id+": ")
	testwait.Until(t, "the child's queue empty", 0, func() bool {
		o.actMu.Lock()
		defer o.actMu.Unlock()
		return len(o.queued) == 0 && o.pullSettled()
	})
	if err := root.write(proto.NewCommand("", &proto.User{Content: "hi"})); err != nil { // arms the next settle
		t.Fatal(err)
	}
	testwait.Until(t, "the tree settled again", 0, func() bool { return settled() > before })
}

// dund's own quiet note after a restart (startToRead) starts a root, but
// never an owner past the queue, nor a paused session: the note waits as
// an item.
func TestRestart_ADismissedQuestionStartsNoOwnerAndNoPausedSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(ses *session)
	}{
		{"owner", func(ses *session) { ses.spawnedBy = "owner-of-it" }},
		{"paused", func(ses *session) { ses.spend.Paused = plansvc.PausedStopped }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc2, sp2, id, _ := restartWithAsk(t)
			ses, _ := svc2.Get(alice, id)
			waitFor(t, func() bool { return ses.log.Last() >= 2 })
			ses.actMu.Lock()
			tc.set(ses)
			ses.actMu.Unlock()
			if err := svc2.Send(alice, id, proto.NewCommand("", &proto.Interrupt{})); err != nil {
				t.Fatal(err)
			}
			testwait.Never(t, "an engine started for the note", 100*time.Millisecond, func() bool { return spawnCount(sp2) > 0 })
			ses.actMu.Lock()
			n := len(ses.queued)
			ses.actMu.Unlock()
			if n != 1 {
				t.Fatalf("the note is not queued: %d items", n)
			}
		})
	}
}

// resumeFlagged's quiet note (a cut turn not continued) is the same:
// a root starts to read it; an owner or a paused session does not.
func TestRestart_ANotContinuedNoteStartsOnlyARoot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(ses *session)
		start bool
	}{
		{"root", func(*session) {}, true},
		{"owner", func(ses *session) { ses.spawnedBy = "owner-of-it" }, false},
		{"paused", func(ses *session) { ses.spend.Paused = plansvc.PausedStopped }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, sp, _ := newSvc(t)
			id, _ := svc.Create(alice, t.TempDir(), nil, "")
			ses, _ := svc.Get(alice, id)
			readyRead(t, ses)
			if _, _, err := svc.SetPersist(alice, id, "on"); err != nil {
				t.Fatal(err)
			}
			if err := svc.Stop(alice, id); err != nil {
				t.Fatal(err)
			}
			testwait.Until(t, "the engine gone", 0, func() bool { return !ses.loaded() })
			starts := spawnCount(sp)
			ses.actMu.Lock()
			ses.resume, ses.resumeQuiet = resumePrefix+"dund restarted", true
			tc.set(ses)
			ses.actMu.Unlock()
			svc.resumeFlagged()
			if tc.start {
				waitRecord(t, sp, "notice "+id+": ")
				return
			}
			testwait.Never(t, "an engine started for the note", 100*time.Millisecond, func() bool { return spawnCount(sp) > starts })
		})
	}
}

// Forget of a session mid-turn on a peer message (handed, not committed):
// its sender is told it was being read, not that it was not read.
func TestForget_AMessageBeingReadIsSaidSo(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	to := pullRoot(t, svc)
	from := pullRoot(t, svc)
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	t.Cleanup(func() { close(gate) })
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "msg", To: to.id, Text: "mid read", Wake: true}); rep.Error != "" {
		t.Fatalf("msg: %+v", rep)
	}
	waitRecord(t, sp, "peer "+to.id+": from ") // handed; the gate stops its turn before the commit
	if err := svc.Forget(alice, to.id); err != nil {
		t.Fatal(err)
	}
	got := waitRecord(t, sp, "waking notice "+from.id+": ")
	if !strings.Contains(got, "was being read when the session was forgotten") || strings.Contains(got, "was not read") {
		t.Errorf("the sender's notice: %q", got)
	}
}

// A notice whose engine does not start is saved (a send is saved): it
// stays queued, the log says why, and it goes, before the next one, once
// an engine starts.
func TestTell_ANoticeWhoseEngineFailsToStartIsSaved(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	sp.mu.Lock()
	sp.fail = errors.New("no such binary")
	sp.mu.Unlock()
	if err := (planHost{svc}).Tell(alice, root.id, "", plansvc.Notice{Event: "answered", By: "you", Body: []string{"first"}, Wake: true}); err != nil {
		t.Fatalf("a notice whose engine did not start: %v", err)
	}
	testwait.Until(t, "the start's failure in the log", 0, func() bool {
		return hasEvent(logEvents(t, root), func(ev proto.Event) bool {
			st, ok := ev.Payload.(*proto.EngineState)
			return ok && strings.Contains(st.Reason, "no such binary")
		}) > 0
	})
	root.actMu.Lock()
	n := len(root.queued)
	root.actMu.Unlock()
	if n != 1 {
		t.Fatalf("%d items queued, want the notice", n)
	}
	sp.mu.Lock()
	sp.fail = nil
	sp.mu.Unlock()
	if err := (planHost{svc}).Tell(alice, root.id, "", plansvc.Notice{Event: "answered", By: "you", Body: []string{"second"}, Wake: true}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "both read", 0, func() bool {
		var all string
		for _, r := range sp.received() {
			if strings.HasPrefix(r, "waking notice "+root.id+": ") {
				all += r
			}
		}
		return strings.Contains(all, "second")
	})
	var all string
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "waking notice "+root.id+": ") {
			all += r
		}
	}
	if !strings.Contains(all, "first") || strings.Index(all, "first") > strings.Index(all, "second") || strings.Count(all, "first") != 1 {
		t.Errorf("the notices: %q", all)
	}
}

// A peer's message sent while a forget stops the session (its engine
// slow to stop) is refused, its sender told it was not read, and no
// engine starts for it after the session is gone.
func TestForget_ASendDuringItsStopIsRefusedAndTold(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	to := pullRoot(t, svc)
	from := pullRoot(t, svc)
	_ = svc.Send(alice, to.id, proto.NewCommand("", &proto.User{Content: "hang"})) // its stop takes stopGrace: the window
	waitRecord(t, sp, "user "+to.id+": hang")
	forgot := make(chan error, 1)
	go func() { forgot <- svc.Forget(alice, to.id) }()
	waitFor(t, func() bool { to.mu.Lock(); defer to.mu.Unlock(); return to.stopping && to.eng != nil })
	starts := spawnCount(sp)
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "msg", To: to.id, Text: "late word"})
	if rep.Error == "" {
		t.Error("a message to a session being forgotten was told sent")
	}
	if err := <-forgot; err != nil {
		t.Fatal(err)
	}
	got := waitRecord(t, sp, "waking notice "+from.id+": ")
	if !strings.Contains(got, "was not read") || !strings.Contains(got, "late word") {
		t.Errorf("the sender's notice: %q", got)
	}
	testwait.Never(t, "an engine started for the forgotten session", 200*time.Millisecond, func() bool { return spawnCount(sp) > starts })
}

// A send to a session whose engine does not start is saved, not failed
// (docs/product.md "A send is saved"): the item stays queued, the log
// says why, and the next start reads it, once, before what came after.
func TestSend_AFailedStartSavesTheItem(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	id := root.id
	sp.mu.Lock()
	sp.fail = errors.New("no such binary")
	sp.mu.Unlock()
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "one"})); err != nil {
		t.Fatalf("a send whose engine did not start: %v", err)
	}
	testwait.Until(t, "the start's failure in the log", 0, func() bool {
		return hasEvent(logEvents(t, root), func(ev proto.Event) bool {
			st, ok := ev.Payload.(*proto.EngineState)
			return ok && strings.Contains(st.Reason, "no such binary")
		}) > 0
	})
	sp.mu.Lock()
	sp.fail = nil
	sp.mu.Unlock()
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "two"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+id+": two")
	var order []string
	for _, r := range sp.received() {
		if r == "user "+id+": one" || r == "user "+id+": two" {
			order = append(order, r)
		}
	}
	if len(order) != 2 || order[0] != "user "+id+": one" {
		t.Fatalf("read %q, want one then two, once each", order)
	}
}

// A control to a paused root with no engine starts none: it waits with
// the root's work for the person (Stop all), and is no error.
func TestControl_ToAPausedRootStartsNoEngine(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	root.actMu.Lock()
	root.spend.Paused = plansvc.PausedStopped
	root.actMu.Unlock()
	sp.mu.Lock()
	spawns := len(sp.spawns)
	sp.mu.Unlock()
	if err := root.send(proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: "off"})); err != nil {
		t.Fatalf("a control to a paused root: %v", err)
	}
	root.actMu.Lock()
	n := len(root.queued)
	root.actMu.Unlock()
	sp.mu.Lock()
	started := len(sp.spawns) != spawns
	sp.mu.Unlock()
	if started || root.loaded() || n != 1 {
		t.Fatalf("started %v, loaded %v, queued %d: want no start and the control queued", started, root.loaded(), n)
	}
}

// A control to a forgotten root is refused as any send to a gone
// session, before a start is tried.
func TestControl_ToAGoneRootIsRefusedBeforeAStart(t *testing.T) {
	svc, sp, _ := pullSvc(t, 1, 0)
	root := stoppedRoot(t, svc)
	root.mu.Lock()
	root.actMu.Lock()
	root.deleting = true
	root.actMu.Unlock()
	root.mu.Unlock()
	sp.mu.Lock()
	spawns := len(sp.spawns)
	sp.mu.Unlock()
	err := root.send(proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: "off"}))
	if !errors.Is(err, errDeleted) {
		t.Fatalf("got %v, want %v", err, errDeleted)
	}
	sp.mu.Lock()
	started := len(sp.spawns) != spawns
	sp.mu.Unlock()
	root.actMu.Lock()
	n := len(root.queued)
	root.actMu.Unlock()
	if started || n != 0 {
		t.Fatalf("started %v, queued %d: want neither", started, n)
	}
}
