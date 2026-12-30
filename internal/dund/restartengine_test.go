package dund

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// spawnsOf counts the spawns of session id (its --resume starts).
func spawnsOf(sp *fakeSpawner, id string) int {
	n := 0
	for _, a := range sp.spawnArgs() {
		if i := slices.Index(a, "--resume"); i >= 0 && a[i+1] == id {
			n++
		}
	}
	return n
}

func running(t *testing.T, svc *Service, id string) bool {
	t.Helper()
	for _, s := range svc.List(alice) {
		if s.ID == id {
			return s.Running
		}
	}
	t.Fatalf("no session %s", id)
	return false
}

// following subscribes to session id, as an attached client does, until
// the test ends.
func following(t *testing.T, svc *Service, id string) {
	t.Helper()
	ses, err := svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	_, sub, err := ses.log.Subscribe(ses.log.Last(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
}

// A restart with a replayable question open: the engine is stopped with
// its own stop (no interrupt: that is the person cancelling it), and the
// new engine asks the question again with the same ask id. A client
// following the session stays on it and sees the question again.
func TestRestartEngineAsksTheQuestionAgain(t *testing.T) {
	svc, sp, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	_, sub, err := ses.log.Subscribe(ses.log.Last(), 10000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "replayask"})); err != nil {
		t.Fatal(err)
	}
	first := next(t, sub, "ask").Payload.(*proto.Ask)
	if first.AskID == "" {
		t.Fatal("no ask id")
	}
	if err := svc.RestartEngine(alice, id); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "reasked "+id+": "+first.AskID)
	again := next(t, sub, "ask").Payload.(*proto.Ask)
	if again.AskID != first.AskID {
		t.Fatalf("asked again as %q, was %q", again.AskID, first.AskID)
	}
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "interrupt "+id) || r == "kill" {
			t.Fatalf("the engine was %q, not stopped", r)
		}
	}
	if spawnsOf(sp, id) != 1 { // the create's own start has no --resume
		t.Fatalf("spawns %v", sp.spawnArgs())
	}
	// The answer reaches the new engine.
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.Answer{Value: "a"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "answer "+id+": a")
}

func TestRestartEngineUnknownSession(t *testing.T) {
	svc, sp, _ := newSvc(t)
	err := svc.RestartEngine(alice, "nope")
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
	if len(sp.spawnArgs()) != 0 {
		t.Fatalf("spawned %v", sp.spawnArgs())
	}
}

// An engine that ignores its stop is killed after the bound (stopGrace),
// and a new one starts.
func TestRestartEngineKillsAHungEngine(t *testing.T) {
	svc, sp, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hang"})); err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool {
		ses.actMu.Lock()
		defer ses.actMu.Unlock()
		return ses.inTurn
	})
	if err := svc.RestartEngine(alice, id); err != nil {
		t.Fatal(err)
	}
	got := sp.received()
	if !slices.Contains(got, "stop "+id) || !slices.Contains(got, "kill") {
		t.Fatalf("received %q", got)
	}
	if spawnsOf(sp, id) != 1 || !running(t, svc, id) {
		t.Fatalf("not started again: %v", sp.spawnArgs())
	}
}

// A sub-agent's session runs in its parent's engine: refused, and named.
func TestRestartEngineRefusesASubAgent(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	parent, _ := svc.Get(alice, id)
	child := svc.hostedFor(parent, 2)
	err := svc.RestartEngine(alice, child.id)
	if err == nil || !strings.Contains(err.Error(), "restart "+id) {
		t.Fatalf("err = %v", err)
	}
	if err := svc.StopEngine(alice, child.id); err == nil {
		t.Fatal("stopped a sub-agent's session")
	}
}

// `dun session <id> stop`: the engine stops, the session stays, and the
// question it had open is asked again when it next starts.
func TestStopEngineKeepsTheQuestion(t *testing.T) {
	svc, sp, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "replayask"}))
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool { return ses.openAsk() != nil })
	if err := svc.StopEngine(alice, id); err != nil {
		t.Fatal(err)
	}
	if running(t, svc, id) {
		t.Fatal("still running")
	}
	if err := ses.ensureRunning(); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "reasked "+id+": ask-")
}

// The idle stop fires for an engine nobody follows once it has been idle
// for idleStop, and not for one a client follows.
func TestReapStopsAnIdleEngineNobodyFollows(t *testing.T) {
	svc, _, _ := newSvc(t)
	alone, _ := svc.Create(alice, t.TempDir(), nil, "")
	watched, _ := svc.Create(alice, t.TempDir(), nil, "")
	following(t, svc, watched)
	for _, id := range []string{alone, watched} {
		ses, _ := svc.Get(alice, id)
		ses.actMu.Lock()
		ses.lastActive = time.Now().Add(-idleStop - time.Minute)
		ses.actMu.Unlock()
	}
	svc.reapOnce()
	if running(t, svc, alone) {
		t.Fatal("an idle engine nobody follows was not stopped")
	}
	if !running(t, svc, watched) {
		t.Fatal("an engine a client follows was stopped")
	}
}

// stop --idle (PruneEngines): an idle engine nobody follows is stopped,
// a spawned one too (until 2026-12-29 owning its plan kept it); a busy
// one, a followed one, a persisted one are not. A dry run stops nothing.
// A folder limits it.
func TestPruneEngines(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	idle, _ := svc.Create(alice, ws, nil, "")
	child, _ := svc.Create(alice, ws, nil, "")
	cs, _ := svc.Get(alice, child)
	cs.actMu.Lock()
	cs.spawnedBy = idle
	cs.actMu.Unlock()
	_ = svc.Send(alice, child, proto.NewCommand("", &proto.User{Content: "hi"})) // its engine runs, then idles
	waitFor(t, func() bool { return running(t, svc, child) && cs.idleForPerson() })
	other, _ := svc.Create(alice, t.TempDir(), nil, "")
	busy, _ := svc.Create(alice, t.TempDir(), nil, "")
	watched, _ := svc.Create(alice, t.TempDir(), nil, "")
	kept, _ := svc.Create(alice, t.TempDir(), nil, "")
	_ = svc.Send(alice, busy, proto.NewCommand("", &proto.User{Content: "slow"}))
	bs, _ := svc.Get(alice, busy)
	waitFor(t, func() bool {
		bs.actMu.Lock()
		defer bs.actMu.Unlock()
		return bs.inTurn
	})
	following(t, svc, watched)
	if _, _, err := svc.SetPersist(alice, kept, "on"); err != nil {
		t.Fatal(err)
	}
	ids := func(ps []proto.PrunedEngine) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.ID)
		}
		slices.Sort(out)
		return out
	}
	want := []string{idle, child, other}
	slices.Sort(want)
	if got := ids(svc.PruneEngines(alice, "", nil, true)); !slices.Equal(got, want) {
		t.Fatalf("dry run %v, want %v", got, want)
	}
	if !running(t, svc, idle) {
		t.Fatal("a dry run stopped an engine")
	}
	here := []string{idle, child}
	slices.Sort(here)
	if got := ids(svc.PruneEngines(alice, ws, nil, false)); !slices.Equal(got, here) {
		t.Fatalf("here: %v", got)
	}
	if running(t, svc, idle) || running(t, svc, child) || !running(t, svc, other) {
		t.Fatal("the folder limit was not kept")
	}
	if got := ids(svc.PruneEngines(alice, "", nil, false)); !slices.Equal(got, []string{other}) {
		t.Fatalf("everywhere: %v", got)
	}
	for _, id := range []string{busy, watched, kept} {
		if !running(t, svc, id) {
			t.Fatalf("%s was stopped", id)
		}
	}
}

// A hung engine, killed, whose output stays open (a process outside its
// group holds the write end): Close closes the output's read side and
// returns only once the session's reader has ended, so nothing of the
// session writes after Close (the CI failure: TempDir's cleanup found the
// directory written to after the test).
func TestCloseEndsTheReaderOfAKilledEngineWhoseOutputStaysOpen(t *testing.T) {
	svc, sp, _ := newSvc(t)
	sp.holdOutput.Store(true)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hang"})); err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool {
		ses.actMu.Lock()
		defer ses.actMu.Unlock()
		return ses.inTurn
	})
	ses.mu.Lock()
	eng, done := ses.eng.(*fakeEngine), ses.engDone
	ses.mu.Unlock()
	defer eng.end() // the holder lets go of the write end
	svc.Close()
	if !slices.Contains(sp.received(), "kill") {
		t.Fatalf("not killed: %q", sp.received())
	}
	select {
	case <-done:
	default:
		t.Fatal("Close returned with the session's reader running")
	}
}

// A killed engine that never exits (Wait never returns: stuck in the
// kernel): Close goes on after its bounds, and the reader, once Wait
// returns, drops its exit writes: the session is as Close left it.
func TestCloseGoesOnFromAKilledEngineThatNeverExits(t *testing.T) {
	svc, sp, dir := newSvc(t)
	sp.holdOutput.Store(true)
	sp.stuck.Store(true)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hang"})); err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool {
		ses.actMu.Lock()
		defer ses.actMu.Unlock()
		return ses.inTurn
	})
	ses.mu.Lock()
	eng, done := ses.eng.(*fakeEngine), ses.engDone
	ses.mu.Unlock()
	svc.Close()
	before := treeOf(t, dir)
	eng.end() // the process exits at last: Wait returns
	testwait.Until(t, "the reader ends", 0, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	ses.mu.Lock()
	still := ses.eng == Engine(eng)
	ses.mu.Unlock()
	if !still {
		t.Error("the reader's exit path ran after Close")
	}
	if after := treeOf(t, dir); after != before {
		t.Errorf("written after Close:\nbefore %s\nafter  %s", before, after)
	}
}

// treeOf lists every file under dir with its size and modification time.
func treeOf(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A stop outside Close that gives up on a killed engine that does not
// exit leaves its end to come late: once the process exits, the session
// ends (no engine, not running), the owner's plan slot is given back, and
// a new start works.
func TestAStopThatGivesUpEndsTheSessionWhenTheEngineExits(t *testing.T) {
	svc, sp, root := planSvc(t)
	id := spawnOwner(t, svc, root, proto.PlanSpawnReq{Folder: t.TempDir()}).ID
	testwait.Until(t, "the owner's kickoff", 0, func() bool { return kickedOff(sp, id) && svc.plans.Holds(id) })
	ses, _ := svc.Get(alice, id)
	ses.mu.Lock()
	eng, done := ses.eng.(*fakeEngine), ses.engDone
	ses.mu.Unlock()
	sp.holdOutput.Store(true)
	sp.stuck.Store(true)
	ses.stop()
	if !slices.Contains(sp.received(), "kill") {
		t.Fatalf("not killed: %q", sp.received())
	}
	sp.holdOutput.Store(false)
	sp.stuck.Store(false)
	eng.end() // the process exits at last
	testwait.Until(t, "the session's end", 0, func() bool {
		select {
		case <-done:
		default:
			return false
		}
		ses.mu.Lock()
		defer ses.mu.Unlock()
		return ses.eng != Engine(eng) && !svc.plans.Holds(id)
	})
	if err := ses.ensureRunning(); err != nil {
		t.Fatal(err)
	}
	if !running(t, svc, id) {
		t.Fatal("no new engine")
	}
}
