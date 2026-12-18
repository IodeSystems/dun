package dund

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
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
}

func newCfg(t *testing.T) *cfgFixture {
	t.Helper()
	svc, sp, _ := newSvc(t)
	home := t.TempDir()
	writeFile(t, filepath.Join(home, "config.json"), `{"model": "a"}`)
	clk := &fakeAfter{}
	w, err := svc.watchConfig(home, clk.after)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	return &cfgFixture{svc: svc, sp: sp, home: home, w: w, clk: clk}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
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

// edit writes path and waits for the watch to arm its debounce, then
// fires it: the look.
func (f *cfgFixture) edit(t *testing.T, path, text string) {
	t.Helper()
	before := f.w.lookCount()
	writeFile(t, path, text)
	testwait.Until(t, "the edit seen", 0, f.clk.pending)
	f.clk.fire()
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
func TestConfigWatchDebounces(t *testing.T) {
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

// An edit of config.json restarts each idle engine once, on its
// conversation: one a client follows is restarted and says so; one that
// nothing needs is stopped instead (its next start reads the new file).
// The next look, with the same parse, restarts nothing again.
func TestConfigEditRestartsIdleEnginesOnce(t *testing.T) {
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
// command (cmd/dun TestPolyLspSwitchSequenceUnderRealDund's /lsp, lost).
// One started before the edit still restarts.
func TestConfigEditSkipsAnEngineStartedOnIt(t *testing.T) {
	f := newCfg(t)
	old, _, oldSub := f.session(t, t.TempDir())
	moved, movedSes, _ := f.session(t, t.TempDir())
	cfg := filepath.Join(f.home, "config.json")
	writeFile(t, cfg, `{"model": "b"}`)
	testwait.Until(t, "the edit seen", 0, f.clk.pending)
	// Started on the new file: a new session, and a restart of one.
	fresh, freshSes, _ := f.session(t, t.TempDir())
	if err := f.svc.RestartEngine(alice, moved); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return spawnsOf(f.sp, moved) == 1 && running(t, f.svc, moved) })
	f.clk.fire()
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
func TestConfigEditWaitsForABusyEngine(t *testing.T) {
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
func TestConfigBadParseRestartsNone(t *testing.T) {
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

// A question open to the person is busy for a config edit (Carl
// 2026-12-18: "It seems like wait idle interrupts asks?"), the one the
// engine keeps (a replayable ask_user, which a stop would suspend and the
// new engine ask again) as much as any other: neither engine is stopped
// under it, each is said to wait on the answer, and each restarts once its
// question is answered and its turn is over.
func TestConfigEditWaitsForAnOpenQuestion(t *testing.T) {
	old := questionPending
	pending := map[string]bool{}
	var mu sync.Mutex
	questionPending = func(_, id string) bool { mu.Lock(); defer mu.Unlock(); return pending[id] }
	t.Cleanup(func() { questionPending = old })
	f := newCfg(t)
	kept, keptSes, keptSub := f.session(t, t.TempDir())
	other, otherSes, otherSub := f.session(t, t.TempDir())
	mu.Lock()
	pending[kept] = true
	mu.Unlock()
	_ = f.svc.Send(alice, kept, proto.NewCommand("", &proto.User{Content: "replayask"}))
	next(t, keptSub, "ask")
	_ = f.svc.Send(alice, other, proto.NewCommand("", &proto.User{Content: "ask"}))
	next(t, otherSub, "ask")
	waitFor(t, func() bool { return keptSes.openAsk() != nil && otherSes.openAsk() != nil })
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b"}`)
	for _, sub := range []*proto.Subscription{keptSub, otherSub} {
		if r := reloadEv(t, sub); !r.Waiting || !r.Asking || r.Restarted {
			t.Fatalf("config_reload %+v, want waiting on the answer", r)
		}
	}
	if spawnsOf(f.sp, kept) != 0 || spawnsOf(f.sp, other) != 0 {
		t.Fatalf("an engine was restarted under its question: %v", f.sp.spawnArgs())
	}
	for _, r := range f.sp.received() {
		if strings.HasPrefix(r, "interrupt ") || strings.HasPrefix(r, "stop ") {
			t.Fatalf("a question was cut: %q", r)
		}
	}
	for _, c := range []struct {
		id  string
		sub *proto.Subscription
	}{{kept, keptSub}, {other, otherSub}} {
		if err := f.svc.Send(alice, c.id, proto.NewCommand("", &proto.Answer{Value: "a"})); err != nil {
			t.Fatal(err)
		}
		// The answer reaches the engine that asked, the one running since
		// the question: then, the turn over, it restarts. (Between, the
		// wait is said again, on the turn: no question holds it now.)
		waitRecord(t, f.sp, "answer "+c.id+": a")
		r := reloadEv(t, c.sub)
		if r.Waiting && !r.Asking {
			r = reloadEv(t, c.sub)
		}
		if !r.Restarted {
			t.Fatalf("after the answer: %+v, want restarted", r)
		}
		if n := spawnsOf(f.sp, c.id); n != 1 {
			t.Fatalf("spawns of %s: %d", c.id, n)
		}
	}
	for _, r := range f.sp.received() {
		if strings.HasPrefix(r, "reasked ") {
			t.Fatalf("a question was asked again: %q", r)
		}
	}
}

// A wait that began on a turn is said again when the turn asks the person:
// the line names what it waits on.
func TestConfigWaitSaysTheQuestion(t *testing.T) {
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

// A proposal the person has not answered holds the restart too: the
// gateway asks it of the session's clients as a request.
func TestConfigEditWaitsForAProposal(t *testing.T) {
	f := newCfg(t)
	id, _, sub := f.session(t, t.TempDir())
	f.svc.asks.Put(alice, proto.StepAsk{Session: id, Step: "1", Kind: proto.AskApprove, Question: "Send it?",
		Artifacts: []proto.Artifact{{Name: "reply", Text: "hi"}}, Use: "a reply"})
	f.edit(t, filepath.Join(f.home, "config.json"), `{"model": "b"}`)
	if r := reloadEv(t, sub); !r.Waiting || !r.Asking {
		t.Fatalf("config_reload %+v, want waiting on the answer", r)
	}
	if spawnsOf(f.sp, id) != 0 {
		t.Fatalf("restarted under an open proposal: %v", f.sp.spawnArgs())
	}
	f.svc.asks.DropSession(id) // answered
	_ = f.svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hello"}))
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("after the answer: %+v, want restarted", r)
	}
}

// configIdle, case by case: work running and any question to the person
// are busy; only an engine with none of them is idle.
func TestConfigIdle(t *testing.T) {
	ask := &proto.Ask{AskID: "a1", Question: "q"}
	for _, c := range []struct {
		name     string
		s        *session
		proposal bool
		idle     bool
	}{
		{"nothing", &session{}, false, true},
		{"a turn", &session{inTurn: true}, false, false},
		{"a job", &session{jobs: []proto.JobInfo{{ID: 1}}}, false, false},
		{"a sub-agent", &session{agents: []proto.AgentInfo{{ID: 2}}}, false, false},
		{"an ask_user the engine keeps", &session{inTurn: true, asking: true, ask: ask}, false, false},
		{"a question with no turn said", &session{asking: true, ask: ask}, false, false},
		{"a mount question", &session{inTurn: true, asking: true}, false, false},
		{"a proposal", &session{}, true, false},
	} {
		if got := c.s.configIdle(c.proposal); got != c.idle {
			t.Errorf("%s: configIdle %v, want %v", c.name, got, c.idle)
		}
	}
}

// A workspace's dun.json restarts that workspace's engines only.
func TestConfigWorkspaceEditRestartsItsEngines(t *testing.T) {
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
	// .dun/dun.json, made after the watch began, is watched too.
	f.edit(t, filepath.Join(wsA, ".dun", "dun.json"), `{"tiers": {"low": {"use": "lookups"}}}`)
	waitFor(t, func() bool { return spawnsOf(f.sp, a) == 2 })
}

// no_config_reload in config.json: the edit restarts nothing.
func TestConfigReloadOff(t *testing.T) {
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
func TestConfigStateMoveRestartsNone(t *testing.T) {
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
	if err := dunconfig.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the save seen", 0, f.clk.pending)
	f.clk.fire()
	if r := reloadEv(t, sub); !r.Restarted {
		t.Fatalf("config_reload %+v, want restarted", r)
	}
	if spawnsOf(f.sp, id) != 1 {
		t.Fatalf("spawns %v", f.sp.spawnArgs())
	}
}
