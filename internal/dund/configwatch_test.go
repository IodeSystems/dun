package dund

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/fswatch"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// fakeAfter is the config watch's debounce clock: a timer fires when the
// test says (fire), and only the last one armed is live.
type fakeAfter struct {
	mu    sync.Mutex
	gen   int
	f     func()
	armed int
}

func (a *fakeAfter) after(_ time.Duration, f func()) func() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gen++
	a.armed++
	g := a.gen
	a.f = f
	return func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.gen != g || a.f == nil {
			return false
		}
		a.f = nil
		return true
	}
}

func (a *fakeAfter) pending() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.f != nil
}

// fire runs the live timer, if any, and reports whether there was one.
func (a *fakeAfter) fire() bool {
	a.mu.Lock()
	f := a.f
	a.f = nil
	a.mu.Unlock()
	if f != nil {
		f()
	}
	return f != nil
}

type cfgFixture struct {
	svc  *Service
	sp   *fakeSpawner
	home string
	w    *configWatch
	clk  *fakeAfter
	// read: no inotify instance, the files read on a timer (noInotify).
	read bool
}

// noInotify is a box out of inotify instances: no watch can be made
// until can is set; the files are read every 5 ms meanwhile.
func noInotify(can *atomic.Bool) fswatch.Options {
	return fswatch.Options{New: func() (*fsnotify.Watcher, error) {
		if can == nil || !can.Load() {
			return nil, errors.New("couldn't initialize inotify: too many open files")
		}
		return fsnotify.NewWatcher()
	}, Look: 5 * time.Millisecond} // the read stands in for the watch's events: these tests are of it
}

// newCfg is the config watch on home's config.json, on fsnotify. A box
// the parallel tests ran out of inotify instances reads the files every
// 5 ms, not 5 s, until a watch can be made.
func newCfg(t *testing.T) *cfgFixture {
	return newCfgWith(t, fswatch.Options{Look: 5 * time.Millisecond}) // the read, only while there is no watch: not a pause
}

func newCfgWith(t *testing.T, o fswatch.Options) *cfgFixture {
	t.Helper()
	svc, sp, _ := newSvc(t)
	home := t.TempDir()
	writeFile(t, filepath.Join(home, "config.json"), `{"model": "a"}`)
	clk := &fakeAfter{}
	w, err := svc.watchConfig(home, clk.after, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	return &cfgFixture{svc: svc, sp: sp, home: home, w: w, clk: clk, read: w.fsw.Err() != nil}
}

// cfgWays runs test on the config watch both ways: on fsnotify, and with
// no inotify instance, the files read on a timer.
func cfgWays(t *testing.T, test func(t *testing.T, newCfg func(*testing.T) *cfgFixture)) {
	t.Run("watched", func(t *testing.T) { test(t, newCfg) })
	t.Run("read", func(t *testing.T) {
		test(t, func(t *testing.T) *cfgFixture { return newCfgWith(t, noInotify(nil)) })
	})
}

// writeFile writes path whole, by a rename: a read of it on a timer never
// sees it half written (an editor's truncate, then its write, is two
// changes a read can fall between, each a look with the fake debounce).
func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := fsutil.WriteAtomic(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// session makes a session in ws, its engine running and its workspace
// watched; followed: a client follows it (sub, which gets its events).
func (f *cfgFixture) session(t *testing.T, ws string) (string, *session, *proto.Subscription) {
	t.Helper()
	id, err := f.svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := f.svc.Get(alice, id)
	_, sub, err := ses.log.Subscribe(ses.log.Last(), 10000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	testwait.Until(t, "its workspace watched", 0, func() bool { return f.w.watching(ws) })
	return id, ses, sub
}

// edit writes path and fires the watch's debounce once the watch has
// armed it: the look. Each event re-arms it, a stop then a new timer
// (pokeLocked), and a fire between the two finds none: an edit that is
// several events (a directory made, then its file) is fired again until
// one look runs, as time passing fires the new timer.
func (f *cfgFixture) edit(t *testing.T, path, text string) {
	t.Helper()
	before := f.w.lookCount()
	writeFile(t, path, text)
	f.look(t, before)
}

// look fires the debounce until the look after before (a lookCount) has
// run, and only that one.
func (f *cfgFixture) look(t *testing.T, before int) {
	t.Helper()
	testwait.Until(t, "the look", 0, func() bool {
		f.clk.fire()
		return f.w.lookCount() > before
	})
	if f.w.lookCount() != before+1 {
		t.Fatalf("looks %d, want %d", f.w.lookCount(), before+1)
	}
}

func cfgState(ses *session) (wait, moving bool) {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return ses.cfgWait, ses.moving
}

// reloadEv waits for the session's next config_reload event.
func reloadEv(t *testing.T, sub *proto.Subscription) *proto.ConfigReload {
	t.Helper()
	return next(t, sub, "config_reload").Payload.(*proto.ConfigReload)
}

// A burst of events is one look, debounce after the last: each poke
// stops the timer before it.
func TestConfigWatchDebounces(t *testing.T) { cfgWays(t, testConfigWatchDebounces) }

func testConfigWatchDebounces(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	cfg := filepath.Join(f.home, "config.json")
	for range 3 {
		f.w.event(fsnotify.Event{Name: cfg, Op: fsnotify.Write})
	}
	f.w.event(fsnotify.Event{Name: filepath.Join(f.home, "other.json"), Op: fsnotify.Write}) // not watched
	if f.clk.armed < 3 || !f.clk.fire() || f.clk.fire() {
		t.Fatalf("armed %d; the burst is not one timer", f.clk.armed)
	}
	if n := f.w.lookCount(); n != 1 {
		t.Fatalf("looks %d, want 1", n)
	}
}

// With no inotify instance (nightly 2027-01-01, i_1mb8jqjd3f8h365x88t05r:
// "config watch: couldn't initialize inotify: too many open files", and
// dund never reloaded config.json), the watch is made all the same: each
// edit read on the timer pokes the debounce, a burst of them is one look,
// and the note says why. Once a watch can be made, it is, the note is
// gone, and an edit comes by its event.
func TestConfigReadWithNoInotify(t *testing.T) {
	var can atomic.Bool
	f := newCfgWith(t, noInotify(&can))
	if n := f.w.note(); !strings.Contains(n, "read every 5ms, not watched: this box has no file-watch slots left") || f.svc.ConfigWatchNote() != n {
		t.Fatalf("note %q", n)
	}
	cfg := filepath.Join(f.home, "config.json")
	for i := range 3 {
		f.clk.mu.Lock()
		armed := f.clk.armed
		f.clk.mu.Unlock()
		writeFile(t, cfg, fmt.Sprintf(`{"model": "b%d"}`, i))
		testwait.Until(t, "the edit read", 0, func() bool { f.clk.mu.Lock(); defer f.clk.mu.Unlock(); return f.clk.armed > armed })
	}
	if !f.clk.fire() || f.clk.fire() {
		t.Fatal("the burst is not one timer")
	}
	if n := f.w.lookCount(); n != 1 {
		t.Fatalf("looks %d, want 1", n)
	}
	if !strings.Contains(f.w.global, `"b2"`) {
		t.Fatalf("the look did not read the last edit: %q", f.w.global)
	}

	can.Store(true)
	testwait.Until(t, "the watch made", 0, func() bool { return f.w.note() == "" })
	f.edit(t, cfg, `{"model": "c"}`)
	if !strings.Contains(f.w.global, `"c"`) {
		t.Fatalf("the edit after the watch: %q", f.w.global)
	}
}

// A box out of inotify watches (max_user_watches): the instance is made
// but no directory can be added (ENOSPC). Before, watchConfig failed
// and dund ran with no config watch; now home's files are read on the
// timer, the note says why, and an edit is looked at.
func TestConfigReadWithNoWatchOfHome(t *testing.T) {
	f := newCfgWith(t, fswatch.Options{AddDir: func(_ *fsnotify.Watcher, dir string) error {
		return fmt.Errorf("%q: %w", dir, syscall.ENOSPC)
	}, Look: 5 * time.Millisecond}) // the read stands in for the watch's events: this test is of it
	if n := f.w.note(); !strings.Contains(n, "this box has no file-watch slots left") || !strings.Contains(n, f.home) {
		t.Fatalf("note %q", n)
	}
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b"}`)
	if !strings.Contains(f.w.global, `"b"`) {
		t.Fatalf("the edit not read: %q", f.w.global)
	}
}

// An edit of config.json restarts each idle engine once, on its
// conversation: one a client follows is restarted and says so; one that
// nothing needs is stopped instead (its next start reads the new file).
// The next look, with the same parse, restarts nothing again.
func TestConfigEditRestartsIdleEnginesOnce(t *testing.T) {
	cfgWays(t, testConfigEditRestartsIdleEnginesOnce)
}

func testConfigEditRestartsIdleEnginesOnce(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	id, ses, sub := f.session(t, t.TempDir())
	lone, _ := f.svc.Create(alice, t.TempDir(), nil, "")
	cfg := filepath.Join(f.home, "config.json")
	f.edit(t, cfg, `{"model": "b"}`)
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("config_reload %+v, want restarted", r)
	}
	if spawnsOf(f.sp, id) != 1 || !running(t, f.svc, id) {
		t.Fatalf("not restarted once: %v", f.sp.spawnArgs())
	}
	testwait.Until(t, "the lone engine stopped", 0, func() bool { return !running(t, f.svc, lone) })
	if spawnsOf(f.sp, lone) != 0 {
		t.Fatalf("an engine nothing needs was started again: %v", f.sp.spawnArgs())
	}
	// The same parse again (a save with nothing changed): nothing.
	f.edit(t, cfg, "{\n  \"model\":   \"b\"\n}\n")
	if w, m := cfgState(ses); w || m {
		t.Fatalf("marked again: wait %v moving %v", w, m)
	}
	if spawnsOf(f.sp, id) != 1 {
		t.Fatalf("restarted on an unchanged parse: %v", f.sp.spawnArgs())
	}
}

// An engine that started after the edit, before the look (the debounce),
// read the file as it is: it is not restarted again. /login saves the
// model to config.json and at once restarts the engine on it; the look,
// debounce later, restarted it a second time, under the person's next
// command (a /lsp in a real-dund tmux test, lost).
// One started before the edit still restarts.
func TestConfigEditSkipsAnEngineStartedOnIt(t *testing.T) {
	cfgWays(t, testConfigEditSkipsAnEngineStartedOnIt)
}

func testConfigEditSkipsAnEngineStartedOnIt(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	old, _, oldSub := f.session(t, t.TempDir())
	moved, movedSes, _ := f.session(t, t.TempDir())
	cfg := filepath.Join(f.home, "config.json")
	before := f.w.lookCount()
	writeFile(t, cfg, `{"model": "b"}`)
	testwait.Until(t, "the edit seen", 0, f.clk.pending)
	// Started on the new file: a new session, and a restart of one.
	fresh, freshSes, _ := f.session(t, t.TempDir())
	if err := f.svc.RestartEngine(alice, moved); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return spawnsOf(f.sp, moved) == 1 && running(t, f.svc, moved) })
	f.look(t, before)
	if r := reloadEv(t, oldSub); !r.Restarted {
		t.Fatalf("the engine started before the edit: config_reload %+v, want restarted", r)
	}
	for _, c := range []struct {
		id  string
		ses *session
		n   int
	}{{fresh, freshSes, 0}, {moved, movedSes, 1}} {
		if w, m := cfgState(c.ses); w || m || spawnsOf(f.sp, c.id) != c.n {
			t.Fatalf("%s, started on the edit, marked again: wait %v moving %v spawns %v", c.id, w, m, f.sp.spawnArgs())
		}
	}
	if spawnsOf(f.sp, old) != 1 {
		t.Fatalf("spawns %v", f.sp.spawnArgs())
	}
}

// A touch, or a rewrite with other spacing and key order, restarts nothing.
func TestConfigUnchangedParseRestartsNone(t *testing.T) {
	cfgWays(t, testConfigUnchangedParseRestartsNone)
}

func testConfigUnchangedParseRestartsNone(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "a", "tiers": {"low": {"model": "x"}}}`) // before any engine
	id, ses, _ := f.session(t, t.TempDir())
	f.edit(t, filepath.Join(f.home, "config.json"), `{ "tiers": {"low": {"model": "x"}},
		"model": "a" }`)
	if w, m := cfgState(ses); w || m {
		t.Fatalf("marked: wait %v moving %v", w, m)
	}
	if spawnsOf(f.sp, id) != 0 || !running(t, f.svc, id) {
		t.Fatalf("restarted: %v", f.sp.spawnArgs())
	}
}

// A busy engine is marked, said to wait, and restarted when its turn ends:
// the turn is not cut.
func TestConfigEditWaitsForABusyEngine(t *testing.T) { cfgWays(t, testConfigEditWaitsForABusyEngine) }

func testConfigEditWaitsForABusyEngine(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	id, ses, sub := f.session(t, t.TempDir())
	_ = f.svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "slow"}))
	waitFor(t, func() bool { ses.actMu.Lock(); defer ses.actMu.Unlock(); return ses.inTurn })
	f.edit(t, filepath.Join(f.home, "global-model.json"), `{"url": "http://h", "model": "m"}`)
	if r := reloadEv(t, sub); !r.Waiting {
		t.Fatalf("config_reload %+v, want waiting", r)
	}
	if spawnsOf(f.sp, id) != 0 {
		t.Fatalf("a busy engine was restarted: %v", f.sp.spawnArgs())
	}
	_ = f.svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"}))
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("config_reload %+v, want restarted", r)
	}
	if spawnsOf(f.sp, id) != 1 {
		t.Fatalf("spawns %v", f.sp.spawnArgs())
	}
	for _, r := range f.sp.received() {
		if strings.HasPrefix(r, "interrupt "+id) {
			t.Fatalf("the turn was cut: %q", r)
		}
	}
}

// A file that does not parse restarts nothing, drops a mark waiting, and
// is said; fixed, the error is cleared and the change applies.
func TestConfigBadParseRestartsNone(t *testing.T) { cfgWays(t, testConfigBadParseRestartsNone) }

func testConfigBadParseRestartsNone(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	idle, idleSes, idleSub := f.session(t, t.TempDir())
	busy, busySes, busySub := f.session(t, t.TempDir())
	_ = f.svc.Send(alice, busy, proto.NewCommand("", &proto.User{Content: "slow"}))
	waitFor(t, func() bool { busySes.actMu.Lock(); defer busySes.actMu.Unlock(); return busySes.inTurn })
	cfg := filepath.Join(f.home, "config.json")
	// A change the busy engine waits on (the idle one restarts at once)...
	f.edit(t, cfg, `{"model": "b"}`)
	if r := reloadEv(t, busySub); !r.Waiting {
		t.Fatalf("busy: %+v", r)
	}
	if r := reloadEv(t, idleSub); !r.Restarted {
		t.Fatalf("idle: %+v", r)
	}
	// ...then a broken file: nothing restarts, the wait is dropped.
	f.edit(t, cfg, `{"model": "c",}`)
	for _, sub := range []*proto.Subscription{busySub, idleSub} {
		r := reloadEv(t, sub)
		if !strings.Contains(r.Error, "config.json does not parse") || !strings.HasSuffix(r.Error, "sessions keep their config") || r.Waiting {
			t.Fatalf("config_reload %+v", r)
		}
	}
	if w, _ := cfgState(busySes); w {
		t.Fatal("the busy engine still waits on a file that does not parse")
	}
	_ = f.svc.Send(alice, busy, proto.NewCommand("", &proto.User{Content: "finish"}))
	waitFor(t, func() bool { busySes.actMu.Lock(); defer busySes.actMu.Unlock(); return !busySes.inTurn })
	if w, m := cfgState(idleSes); w || m || spawnsOf(f.sp, busy) != 0 || spawnsOf(f.sp, idle) != 1 {
		t.Fatalf("restarted on a bad parse: %v", f.sp.spawnArgs())
	}
	// Fixed, to a new config: the error is cleared, and both restart.
	f.edit(t, cfg, `{"model": "c"}`)
	for _, sub := range []*proto.Subscription{busySub, idleSub} {
		if r := reloadEv(t, sub); r.Error != "" || r.Waiting || r.Restarted {
			t.Fatalf("not cleared: %+v", r)
		}
		if r := reloadEv(t, sub); !r.Restarted {
			t.Fatalf("not restarted: %+v", r)
		}
	}
}

// A config edit with questions open (Carl 2026-12-18: "open proposals and
// toolcalls should be reimported and the model should not continue, and
// continues when the virtual toolcall resume finishes"). The one the
// engine keeps (a replayable ask_user) does not hold the restart: the stop
// suspends it, the new engine asks it again with the same ask id, and the
// answer reaches it. One it does not keep (an older engine's) cannot be
// carried: the engine waits for its answer, said to (asking), then
// restarts.
func TestConfigEditCarriesTheQuestion(t *testing.T) { cfgWays(t, testConfigEditCarriesTheQuestion) }

func testConfigEditCarriesTheQuestion(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	old := questionPending
	pending := map[string]bool{}
	var mu sync.Mutex
	questionPending = func(_, id string) bool { mu.Lock(); defer mu.Unlock(); return pending[id] }
	t.Cleanup(func() { questionPending = old })
	f := newCfg(t)
	id, ses, sub := f.session(t, t.TempDir())
	other, otherSes, otherSub := f.session(t, t.TempDir())
	mu.Lock()
	pending[id] = true
	mu.Unlock()
	_ = f.svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "replayask"}))
	first := next(t, sub, "ask").Payload.(*proto.Ask)
	_ = f.svc.Send(alice, other, proto.NewCommand("", &proto.User{Content: "ask"}))
	waitFor(t, func() bool { return ses.openAsk() != nil && otherSes.openAsk() != nil })
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b"}`)
	if r := reloadEv(t, otherSub); !r.Waiting || !r.Asking {
		t.Fatalf("the question not kept: %+v, want waiting on the answer", r)
	}
	waitRecord(t, f.sp, "reasked "+id+": "+first.AskID)
	if again := next(t, sub, "ask").Payload.(*proto.Ask); again.AskID != first.AskID {
		t.Fatalf("asked again as %q, was %q", again.AskID, first.AskID)
	}
	for _, r := range f.sp.received() {
		if strings.HasPrefix(r, "interrupt ") || strings.HasPrefix(r, "user "+id+": [automatic]") {
			t.Fatalf("a question was cut, or the turn continued without its answer: %q", r)
		}
	}
	if err := f.svc.Send(alice, id, proto.NewCommand("", &proto.Answer{Value: "a"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, f.sp, "answer "+id+": a")
	// The other waits on its answer, then restarts.
	if w, _ := cfgState(otherSes); !w || spawnsOf(f.sp, other) != 0 {
		t.Fatalf("a question not kept was cut: %v", f.sp.spawnArgs())
	}
	_ = f.svc.Send(alice, other, proto.NewCommand("", &proto.Answer{Value: "b"}))
	waitFor(t, func() bool { return spawnsOf(f.sp, other) == 1 })
}

// An answer sent while the engine stops (the gap a restart leaves between
// the old engine's stop and the new one's question) is saved for the next
// engine (enqueue), which asks the question again and takes it: it
// lands once, and not on the engine that is going.
func TestAnswerInTheStopIsSavedForTheNextEngine(t *testing.T) {
	old := questionPending
	questionPending = func(string, string) bool { return true }
	t.Cleanup(func() { questionPending = old })
	svc, sp, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "replayask"}))
	waitFor(t, func() bool { return ses.openAsk() != nil })
	askID := ses.openAsk().AskID
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hang"})) // its stop takes stopGrace: the gap
	waitRecord(t, sp, "user "+id+": hang")
	restarted := make(chan error, 1)
	go func() { restarted <- svc.RestartEngine(alice, id) }()
	waitFor(t, func() bool { ses.mu.Lock(); defer ses.mu.Unlock(); return ses.stopping && ses.eng != nil })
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

// A proposal the person has not answered does not hold a restart: it is
// dund's record and the gateway's request, which the engine's restart
// leaves as they are.
func TestConfigEditDoesNotWaitForAProposal(t *testing.T) {
	cfgWays(t, testConfigEditDoesNotWaitForAProposal)
}

func testConfigEditDoesNotWaitForAProposal(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	id, _, sub := f.session(t, t.TempDir())
	f.svc.asks.Put(alice, proto.StepAsk{Session: id, Step: "1", Kind: proto.AskApprove, Question: "Send it?",
		Artifacts: []proto.Artifact{{Name: "reply", Text: "hi"}}, Use: "a reply"})
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b"}`)
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("config_reload %+v, want restarted", r)
	}
	if len(f.svc.asks.All()) != 1 {
		t.Fatal("the proposal went with the restart")
	}
}

// A wait that began on a turn is said again when the turn asks a question
// the restart cannot carry: the line names what it waits on.
func TestConfigWaitSaysTheQuestion(t *testing.T) { cfgWays(t, testConfigWaitSaysTheQuestion) }

func testConfigWaitSaysTheQuestion(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	id, ses, sub := f.session(t, t.TempDir())
	_ = f.svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "slow"}))
	waitFor(t, func() bool { ses.actMu.Lock(); defer ses.actMu.Unlock(); return ses.inTurn })
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b"}`)
	if r := reloadEv(t, sub); !r.Waiting || r.Asking {
		t.Fatalf("on a turn: %+v", r)
	}
	ses.track(proto.NewEvent(&proto.Ask{Question: "Which one?", Options: []string{"a", "b"}}))
	ses.checkConfig()
	if r := reloadEv(t, sub); !r.Waiting || !r.Asking {
		t.Fatalf("on the question: %+v", r)
	}
}

// configIdle, case by case: work running is busy; a question the engine
// keeps is carried (idle), one it does not, and a mount question, wait.
func TestConfigIdle(t *testing.T) {
	ask := &proto.Ask{AskID: "a1", Question: "q"}
	for _, c := range []struct {
		name    string
		s       *session
		pending bool
		idle    bool
	}{
		{"nothing", &session{}, false, true},
		{"a turn", &session{inTurn: true}, false, false},
		{"a job", &session{jobs: []proto.JobInfo{{ID: 1}}}, false, false},
		{"a sub-agent", &session{agents: []proto.AgentInfo{{ID: 2}}}, false, false},
		{"an ask_user the engine keeps", &session{inTurn: true, asking: true, ask: ask}, true, true},
		{"a question it does not keep", &session{inTurn: true, asking: true, ask: ask}, false, false},
		{"a mount question", &session{inTurn: true, asking: true}, true, false},
		{"a kept question with a job running", &session{inTurn: true, asking: true, ask: ask, jobs: []proto.JobInfo{{ID: 1}}}, true, false},
	} {
		if got := c.s.configIdle(c.pending); got != c.idle {
			t.Errorf("%s: configIdle %v, want %v", c.name, got, c.idle)
		}
	}
}

// A workspace's dun.json restarts that workspace's engines only.
func TestConfigWorkspaceEditRestartsItsEngines(t *testing.T) {
	cfgWays(t, testConfigWorkspaceEditRestartsItsEngines)
}

func testConfigWorkspaceEditRestartsItsEngines(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	wsA, wsB := t.TempDir(), t.TempDir()
	a, _, subA := f.session(t, wsA)
	b, sesB, _ := f.session(t, wsB)
	f.edit(t, filepath.Join(wsA, "dun.json"), `{"default_tier": "high"}`)
	if r := reloadEv(t, subA); !r.Restarted {
		t.Fatalf("config_reload %+v", r)
	}
	if spawnsOf(f.sp, a) != 1 {
		t.Fatalf("spawns %v", f.sp.spawnArgs())
	}
	if w, m := cfgState(sesB); w || m || spawnsOf(f.sp, b) != 0 {
		t.Fatal("another workspace's engine was marked")
	}
	// .dun/dun.json, made after the watch began, is watched too. The
	// directory first, its look run (the watch on it is added before that
	// look is armed), then the file: written with the directory, the look
	// the directory's event armed could run before the file was there,
	// and the file's own look was never fired (a hang at the wait below).
	// Read on a timer, only the files count: the directory is no change.
	before := f.w.lookCount()
	if err := os.Mkdir(filepath.Join(wsA, ".dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !f.read {
		f.look(t, before)
	}
	f.edit(t, filepath.Join(wsA, ".dun", "dun.json"), `{"tiers": {"low": {"use": "lookups"}}}`)
	waitFor(t, func() bool { return spawnsOf(f.sp, a) == 2 })
}

// no_config_reload in config.json: the edit restarts nothing.
func TestConfigReloadOff(t *testing.T) { cfgWays(t, testConfigReloadOff) }

func testConfigReloadOff(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	id, ses, _ := f.session(t, t.TempDir())
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b", "no_config_reload": true}`)
	if w, m := cfgState(ses); w || m || spawnsOf(f.sp, id) != 0 {
		t.Fatalf("restarted with no_config_reload: %v", f.sp.spawnArgs())
	}
}

// config.json holds settings, not state (docs/decisions.md): an older
// dun's state key moved out of it on load (a rewrite of config.json)
// restarts nothing; a setting saved through dun's own UI, the same
// SaveConfig a desk form or /upgrade uses, still restarts the engines.
func TestConfigStateMoveRestartsNone(t *testing.T) { cfgWays(t, testConfigStateMoveRestartsNone) }

func testConfigStateMoveRestartsNone(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	t.Setenv("DUN_HOME", f.home)
	cfg := filepath.Join(f.home, "config.json")
	id, ses, sub := f.session(t, t.TempDir())
	// An older dun's file: the same settings, with state in it. Any load
	// (this one, or one of dund's own) moves the state out.
	f.edit(t, cfg, "{\n  \"model\": \"a\",\n  \"spend_known\": {\"usd\": 4, \"at\": \"2026-12-01T00:00:00Z\"}\n}\n")
	if c := dunconfig.LoadConfig(); c.Model != "a" {
		t.Fatalf("model %q", c.Model)
	}
	if b, _ := os.ReadFile(cfg); strings.Contains(string(b), "spend_known") {
		t.Fatalf("not moved: %s", b)
	}
	if dunconfig.LoadState().SpendKnown.USD != 4 {
		t.Fatal("not in state.json")
	}
	// The watch sees events in order: once this write's is seen, the
	// move's was. An empty global-model.json parses as none, as before.
	f.edit(t, filepath.Join(f.home, "global-model.json"), "")
	if w, m := cfgState(ses); w || m || spawnsOf(f.sp, id) != 0 {
		t.Fatalf("the state move restarted an engine: %v", f.sp.spawnArgs())
	}
	// A setting through dun's UI: the engine restarts on it.
	c := dunconfig.LoadConfig()
	c.NoUpdates = true
	before := f.w.lookCount()
	if err := dunconfig.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	f.look(t, before) // a save is several events: a temp file, then its rename
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("config_reload %+v, want restarted", r)
	}
	if spawnsOf(f.sp, id) != 1 {
		t.Fatalf("spawns %v", f.sp.spawnArgs())
	}
}

// An edit to a live key (dunconfig.LiveKeys: nudges) restarts no engine:
// the engine reads it in place (dunconfig.Live, harness nudgeAt). An edit
// to model still restarts.
func TestConfigLiveKeyEditRestartsNone(t *testing.T) { cfgWays(t, testConfigLiveKeyEditRestartsNone) }

func testConfigLiveKeyEditRestartsNone(t *testing.T, newCfg func(*testing.T) *cfgFixture) {
	f := newCfg(t)
	cfg := filepath.Join(f.home, "config.json")
	live := dunconfig.NewLiveEvery(cfg, dunconfig.LoadConfigFile(cfg), 0)
	id, ses, sub := f.session(t, t.TempDir())
	f.edit(t, cfg, `{"model": "a", "nudges": {"agents": {"max": 5}}}`)
	if w, m := cfgState(ses); w || m || spawnsOf(f.sp, id) != 0 {
		t.Fatalf("a nudges edit restarted an engine: wait %v moving %v spawns %v", w, m, f.sp.spawnArgs())
	}
	if got := live.Config().Nudges["agents"].Knobs["max"]; got != 5 {
		t.Fatalf("the live read: agents.max %d, want 5", got)
	}
	f.edit(t, cfg, `{"model": "b", "nudges": {"agents": {"max": 5}}}`)
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("a model edit: config_reload %+v, want restarted", r)
	}
	if spawnsOf(f.sp, id) != 1 {
		t.Fatalf("spawns %v", f.sp.spawnArgs())
	}
}
