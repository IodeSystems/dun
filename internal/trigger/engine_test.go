package trigger

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// item is a test host's entry.
type item struct {
	Entry
	Name string
	Left int
}

func (e *item) Trig() *Entry { return &e.Entry }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// host is an engine on a fake clock whose gates run inline and answer
// from pass, and whose actions are recorded.
type host struct {
	g     *Engine[string, item, *item]
	clk   *clock
	mu    sync.Mutex
	acted []Firing[string, item]
	pass  map[string]bool
	gates int
	out   Outcome
	ready map[string]Readiness
}

func newHost(t *testing.T) *host {
	h := &host{clk: &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}, pass: map[string]bool{}, ready: map[string]Readiness{}, out: Ran}
	h.g = &Engine[string, item, *item]{
		Now:          h.clk.now,
		Spawn:        func(f func()) { f() },
		IdleCooldown: time.Minute,
		Ready:        func(k string, _ item) Readiness { h.mu.Lock(); defer h.mu.Unlock(); return h.ready[k] },
		Gate: func(f Firing[string, item], _ time.Duration) Result {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.gates++
			if h.pass[f.Key] {
				return Result{Run: proto.GateRun{}, Out: "out of " + f.E.Gate}
			}
			return Result{Run: proto.GateRun{Exit: 1}}
		},
		Act: func(f Firing[string, item]) Outcome {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.acted = append(h.acted, f)
			return h.out
		},
		Ended: func(_ string, e *item) bool {
			if e.Left > 0 {
				e.Left--
				return e.Left == 0
			}
			return false
		},
	}
	t.Cleanup(func() { h.g.Close(time.Second) })
	return h
}

func (h *host) names() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, f := range h.acted {
		out = append(out, f.Key)
	}
	return strings.Join(out, ",")
}

// Due entries go earliest first, ties in the order they were put; a
// one-shot goes once; a burst past Burst is staggered.
func TestEngineOrderOneShotBurst(t *testing.T) {
	h := newHost(t)
	t0 := h.clk.now()
	h.g.Put("c", item{Entry: Entry{At: t0.Add(2 * time.Minute)}})
	h.g.Put("a", item{Entry: Entry{At: t0.Add(time.Minute)}})
	h.g.Put("b", item{Entry: Entry{At: t0.Add(2 * time.Minute)}})
	if f := h.g.Look(); len(f) != 0 {
		t.Fatal("fired early")
	}
	h.clk.add(3 * time.Minute)
	h.g.Look()
	if n := h.names(); n != "a,c,b" {
		t.Fatalf("fired %s", n)
	}
	if len(h.g.All()) != 0 {
		t.Fatal("a one-shot stayed")
	}
	h.g.Burst, h.g.Stagger = 2, 15*time.Second
	for _, k := range []string{"x1", "x2", "x3", "x4", "x5"} {
		h.g.Put(k, item{Entry: Entry{At: h.clk.now(), Every: time.Hour}})
	}
	if f := h.g.Look(); len(f) != 2 {
		t.Fatalf("a burst of %d", len(f))
	}
	x3, _ := h.g.Get("x3")
	x5, _ := h.g.Get("x5")
	if !x3.At.Equal(h.clk.now().Add(15*time.Second)) || !x5.At.Equal(h.clk.now().Add(30*time.Second)) {
		t.Fatalf("staggered at %v, %v", x3.At, x5.At)
	}
}

// A closed gate holds the run back, counts it and moves the entry on; an
// open one goes at the next look with the count, which starts again; a
// gate's result for an entry moved meanwhile is dropped.
func TestEngineGate(t *testing.T) {
	h := newHost(t)
	h.g.Put("l", item{Entry: Entry{At: h.clk.now(), Every: 10 * time.Minute, Gate: "check"}})
	h.g.Look()
	e, _ := h.g.Get("l")
	if e.Gated != 1 || e.GateLast == nil || e.GateLast.Exit != 1 || !e.At.Equal(h.clk.now().Add(10*time.Minute)) || h.names() != "" {
		t.Fatalf("closed: %+v", e)
	}
	h.pass["l"] = true
	h.clk.add(10 * time.Minute)
	h.g.Look()
	if h.names() != "" {
		t.Fatal("fired before the pass was looked at")
	}
	h.g.Look()
	if h.names() != "l" || h.acted[0].E.Gated != 1 || h.acted[0].Gate.Out != "out of check" || h.acted[0].E.Iteration != 1 {
		t.Fatalf("open: %+v", h.acted)
	}
	if e, _ := h.g.Get("l"); e.Gated != 0 {
		t.Errorf("the count after firing: %d", e.Gated)
	}

	var hold func()
	h.g.Spawn = func(f func()) { hold = f }
	h.clk.add(10 * time.Minute)
	h.g.Look()
	if !h.g.InFlight("l") {
		t.Fatal("its gate is not in flight")
	}
	if _, ok := h.g.Earliest(); ok {
		t.Error("an entry in flight counted as due")
	}
	h.g.Update("l", func(e *item) (bool, error) { e.At = e.At.Add(time.Hour); return true, nil })
	hold()
	h.g.Spawn = func(f func()) { f() }
	h.g.Look()
	if h.names() != "l" {
		t.Errorf("a result for the old time fired: %s", h.names())
	}
}

// A busy session defers its entry (Pending); the turn's end wakes it.
func TestEngineBusyWake(t *testing.T) {
	h := newHost(t)
	h.ready["l"] = Busy
	h.g.Put("l", item{Entry: Entry{At: h.clk.now(), Every: time.Hour}})
	h.g.Look()
	if e, _ := h.g.Get("l"); !e.Pending || !e.At.Equal(h.clk.now().Add(time.Minute)) || h.names() != "" {
		t.Fatalf("busy: %+v", e)
	}
	h.ready["l"] = Go
	if n := h.g.Wake(func(k string, _ item) bool { return k == "l" }); n != 1 {
		t.Fatalf("woke %d", n)
	}
	h.g.Look()
	if e, _ := h.g.Get("l"); h.names() != "l" || e.Pending {
		t.Fatalf("after the turn: %s %+v", h.names(), e)
	}
}

// A run that could not go is put back as if it never went: a loop's run
// count and last firing, a one-shot itself; Ended ends an entry.
func TestEnginePutBackAndEnded(t *testing.T) {
	h := newHost(t)
	h.out = Retry(time.Minute)
	h.g.Put("l", item{Entry: Entry{At: h.clk.now(), Every: time.Hour}})
	h.g.Put("m", item{Entry: Entry{At: h.clk.now()}})
	h.g.Look()
	l, _ := h.g.Get("l")
	m, ok := h.g.Get("m")
	if l.Iteration != 0 || !l.Fired.IsZero() || !l.At.Equal(h.clk.now().Add(time.Minute)) || !ok || !m.At.Equal(l.At) {
		t.Fatalf("put back: %+v %+v %v", l, m, ok)
	}
	h.out = Ran
	h.g.Put("c", item{Entry: Entry{At: h.clk.now(), Every: time.Hour}, Left: 2})
	h.g.Look()
	h.clk.add(time.Hour)
	h.g.Look()
	if _, ok := h.g.Get("c"); ok {
		t.Error("ran past its count")
	}
}

// An event fires an entry at once; during a run it makes one more after
// it, told when that one ends; a paused entry runs only forced.
func TestEngineEvents(t *testing.T) {
	h := newHost(t)
	h.g.Put("w", item{Entry: Entry{Events: true, Gate: "cmd"}})
	h.pass["w"] = true
	var hold func()
	h.g.Spawn = func(f func()) { hold = f }
	done := 0
	h.g.Fire("w", Event{Why: "plan change", Done: func(Told) { done++ }})
	h.g.Look()
	h.g.Fire("w", Event{Why: "poke", By: "you", Force: true, Done: func(Told) { done += 10 }})
	h.g.Spawn = func(f func()) { f() }
	hold()
	h.g.Look() // the pass goes
	h.g.Look() // the run after it: its gate
	h.g.Look() // and it goes
	if n := h.names(); n != "w,w" || h.acted[0].Why != "plan change" || h.acted[1].By != "you" || done != 11 {
		t.Fatalf("runs %s, %+v, done %d", n, h.acted, done)
	}
	if e, _ := h.g.Get("w"); !e.At.IsZero() || e.Iteration != 2 {
		t.Fatalf("an event-only entry after its runs: %+v", e)
	}
	h.g.Update("w", func(e *item) (bool, error) { e.Paused = true; return true, nil })
	if h.g.Fire("w", Event{Why: "plan change"}) {
		t.Error("a paused entry took an event")
	}
	if !h.g.Fire("w", Event{Why: "poke", Force: true}) {
		t.Error("a paused entry refused a poke")
	}
	h.g.Look()
	h.g.Look()
	if n := h.names(); n != "w,w,w" {
		t.Errorf("forced: %s", n)
	}
}

// A failed gate (a watch's) backs off by its interval.
func TestEngineFailBacksOff(t *testing.T) {
	h := newHost(t)
	h.g.Gate = func(Firing[string, item], time.Duration) Result {
		return Result{Run: proto.GateRun{Exit: 2}, Fail: true}
	}
	h.g.Put("w", item{Entry: Entry{At: h.clk.now(), Every: time.Minute, Events: true, Gate: "x"}})
	for range 3 {
		h.g.Look()
		e, _ := h.g.Get("w")
		h.clk.t = e.At
	}
	e, _ := h.g.Get("w")
	if e.Fails != 3 || e.Gated != 0 || !e.At.Equal(e.Fired.Add(4*time.Minute)) {
		t.Fatalf("after three failures: %+v", e)
	}
}

// A cron entry's next run is the next minute its expression names on the
// wall clock: across the spring-forward gap the swallowed minute is
// skipped, not shifted.
func TestEngineCronDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no zone data")
	}
	e := Entry{Cron: "30 2 * * *"}
	// 2027-03-14: 2:00 EST jumps to 3:00 EDT; 2:30 does not happen that day.
	at := time.Date(2027, 3, 13, 2, 30, 0, 0, ny)
	if fire, keep := e.advance(at, 0); !fire || !keep {
		t.Fatal("dropped")
	}
	if want := time.Date(2027, 3, 15, 2, 30, 0, 0, ny); !e.At.Equal(want) {
		t.Errorf("next %v, want %v", e.At, want)
	}
	if HalfPace(&Entry{Every: time.Minute}, 5*time.Minute) != 30*time.Second || HalfPace(&Entry{Every: SelfPaced}, 5*time.Minute) != 5*time.Minute {
		t.Error("HalfPace")
	}
	if err := (&Entry{Every: 30 * time.Second}).Check(time.Minute, time.Hour); err == nil {
		t.Error("30s accepted")
	}
	if err := (&Entry{Every: time.Minute, Cron: "* * * * *"}).Check(time.Minute, time.Hour); err == nil {
		t.Error("two triggers accepted")
	}
}

// Shell kills the command's whole group when ctx ends, and keeps the
// streams apart and together.
func TestShell(t *testing.T) {
	dir := t.TempDir()
	r := Shell(context.Background(), dir, "echo out; echo err >&2; exit 3", ShellOpts{Max: 1 << 10, Apart: true})
	if r.Code != 3 || r.Stdout != "out\n" || r.Stderr != "err\n" || r.Passed() {
		t.Fatalf("%+v", r)
	}
	if r := Shell(context.Background(), dir, "echo 1; echo 2 >&2; echo 3", ShellOpts{Max: 1 << 10}); r.Output != "1\n2\n3\n" {
		t.Fatalf("one pipe, in order: %q", r.Output)
	}
	if r := Shell(context.Background(), dir, "printf 0123456789", ShellOpts{Max: 4}); r.Output != "0123" || r.Dropped != 6 {
		t.Fatalf("capped: %+v", r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond) // testlint:timer the deadline Shell must honour (kill sleep 60) is what is tested
	defer cancel()
	r = Shell(ctx, dir, "sleep 60 & echo $! > pid; wait", ShellOpts{Max: 1 << 10})
	if !r.Killed || r.Code != -1 {
		t.Fatalf("past its time: %+v", r)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "pid"))
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("pid %q", b)
	}
	testwait.Until(t, "the group killed", 0, func() bool { return syscall.Kill(pid, 0) != nil })
}

// An event that comes after a gate passed, before its action ran, is one
// more run after that one, told when it ends: it is not folded into the
// run whose gate went before it (that run's output is from before the
// event). A pass dropped by a change of its time tells each event once,
// when the run that takes it ends.
func TestEngineEventBetweenPassAndAction(t *testing.T) {
	h := newHost(t)
	h.g.Put("w", item{Entry: Entry{Events: true, Gate: "cmd"}})
	h.pass["w"] = true
	done := map[string]int{}
	h.g.Fire("w", Event{Why: "start", Done: func(Told) { done["start"]++ }})
	h.g.Look() // the gate runs and passes; the action waits for the next look
	h.g.Fire("w", Event{Why: "poke", By: "you", Force: true, Done: func(Told) { done["poke"]++ }})
	h.g.Look() // the passed run goes
	if done["start"] != 1 || done["poke"] != 0 {
		t.Fatalf("after the passed run: %v", done)
	}
	h.g.Look() // the poke's own gate
	h.g.Look() // and its run
	if n := h.names(); n != "w,w" || h.acted[1].By != "you" || done["poke"] != 1 || h.gates != 2 {
		t.Fatalf("the poke's own run: %s, done %v, gates %d", n, done, h.gates)
	}

	// A pass dropped (its time changed): each event told once.
	h.g.Fire("w", Event{Why: "change", Done: func(Told) { done["change"]++ }})
	h.g.Look() // passes
	h.g.Update("w", func(e *item) (bool, error) { e.At = h.clk.now(); return true, nil })
	h.g.Look() // the gate again
	h.g.Look() // the run
	if done["change"] != 1 {
		t.Fatalf("told %d times", done["change"])
	}
}

// tells records each event's tells by name: exactly one each is the
// invariant (strictTell panics on a second).
type tells struct {
	mu sync.Mutex
	by map[string][]Told
}

func newTells() *tells { return &tells{by: map[string][]Told{}} }

func (r *tells) ev(name, why string, force bool) Event {
	return Event{Why: why, Force: force, Done: func(t Told) { r.mu.Lock(); r.by[name] = append(r.by[name], t); r.mu.Unlock() }}
}

func (r *tells) of(name string) []Told {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Told(nil), r.by[name]...)
}

func (r *tells) want(t *testing.T, name string, told Told) {
	t.Helper()
	if got := r.of(name); len(got) != 1 || got[0] != told {
		t.Fatalf("%s: told %v, want once %q", name, got, told)
	}
}

// Every event's Done is told exactly once, on every path, with why: its
// run went, failed or was held back by its gate; it was put back
// (deferred); its entry went (gone); paused and not forced; the engine
// stopped (closed).
func TestEngineEveryDoneToldOnce(t *testing.T) {
	r := newTells()
	gated := func(h *host, k string, pass bool) {
		h.g.Put(k, item{Entry: Entry{Events: true, Gate: "cmd"}})
		h.pass[k] = pass
	}

	h := newHost(t)
	gated(h, "ran", true)
	h.g.Fire("ran", r.ev("ran", "x", false))
	h.g.Look()
	h.g.Look()
	r.want(t, "ran", ToldRan)

	gated(h, "held", false)
	h.g.Fire("held", r.ev("held", "x", false))
	h.g.Look()
	r.want(t, "held", ToldGated)

	h.g.Put("fails", item{Entry: Entry{Events: true}})
	h.out = Failed
	h.g.Fire("fails", r.ev("fails", "x", false))
	h.g.Look()
	r.want(t, "fails", ToldFailed)
	h.out = Ran

	h.g.Put("retry", item{Entry: Entry{Events: true}})
	h.out = Retry(time.Hour)
	h.g.Fire("retry", r.ev("retry", "x", false))
	h.g.Look()
	r.want(t, "retry", ToldDeferred)
	h.out = Ran

	gated(h, "busy", true)
	h.g.Fire("busy", r.ev("busy", "x", false))
	h.g.Look() // passes
	h.ready["busy"] = Busy
	h.g.Look()
	r.want(t, "busy", ToldDeferred)

	if h.g.Fire("none", r.ev("none", "x", false)) {
		t.Fatal("an event for no entry was taken")
	}
	r.want(t, "none", ToldGone)

	h.g.Put("paused", item{Entry: Entry{Events: true, Paused: true}})
	h.g.Fire("paused", r.ev("paused", "x", false))
	r.want(t, "paused", ToldPaused)

	// Gone: removed with a pass waiting, with an event waiting, while its
	// gate ran (and one after it), and its session gone (Ready).
	gated(h, "rm-pass", true)
	h.g.Fire("rm-pass", r.ev("rm-pass", "x", false))
	h.g.Look()
	h.g.Remove("rm-pass")
	r.want(t, "rm-pass", ToldGone)

	gated(h, "rm-ev", true)
	h.g.Fire("rm-ev", r.ev("rm-ev", "x", false))
	h.g.Update("rm-ev", func(*item) (bool, error) { return false, nil })
	r.want(t, "rm-ev", ToldGone)

	var hold func()
	h.g.Spawn = func(f func()) { hold = f }
	gated(h, "rm-gate", true)
	h.g.Fire("rm-gate", r.ev("rm-gate", "x", false))
	h.g.Look()
	h.g.Fire("rm-gate", r.ev("rm-after", "x", false))
	h.g.Remove("rm-gate")
	r.want(t, "rm-after", ToldGone)
	hold()
	h.g.Spawn = func(f func()) { f() }
	r.want(t, "rm-gate", ToldGone)

	h.g.Put("session-gone", item{Entry: Entry{Events: true}})
	h.ready["session-gone"] = Gone
	h.g.Fire("session-gone", r.ev("session-gone", "x", false))
	h.g.Look()
	r.want(t, "session-gone", ToldGone)

	// Closed: a pass waiting, an event waiting, the one after a run under
	// way, a gate under way at the stop, and one after the stop.
	c := newHost(t)
	gated(c, "c-pass", true)
	c.g.Fire("c-pass", r.ev("c-pass", "x", false))
	c.g.Look() // passes; its action waits for a look that never comes
	c.g.Put("c-ev", item{Entry: Entry{Events: true}})
	c.g.Fire("c-ev", r.ev("c-ev", "x", false)) // waits for a look that never comes
	c.g.Stop()
	r.want(t, "c-pass", ToldClosed)
	r.want(t, "c-ev", ToldClosed)

	c2 := newHost(t)
	c2.g.Spawn = func(f func()) { hold = f }
	gated(c2, "c-run", true)
	c2.g.Fire("c-run", r.ev("c-run", "x", false))
	c2.g.Look() // c-run's gate under way (held)
	c2.g.Fire("c-run", r.ev("c-after", "x", false))
	c2.g.Stop()
	r.want(t, "c-after", ToldClosed)
	hold() // the gate under way ends after the stop: its pass never goes
	r.want(t, "c-run", ToldClosed)
	if c.g.Fire("c-ev", r.ev("late", "x", true)) {
		t.Fatal("an event after the stop was taken")
	}
	r.want(t, "late", ToldClosed)
}

// A pause tells a waiting event not forced, and drops a pass waiting; a
// forced one (a poke) after it runs, gate first. A forced event put back
// (deferred) keeps its Force: the paused entry runs when it is due again.
func TestEnginePausedPoke(t *testing.T) {
	r := newTells()
	h := newHost(t)
	h.g.Put("w", item{Entry: Entry{Events: true, Gate: "cmd"}})
	h.pass["w"] = true
	h.g.Fire("w", r.ev("plan", "plan change", false))
	h.g.Look() // passes
	h.g.Update("w", func(e *item) (bool, error) { e.Paused = true; return true, nil })
	r.want(t, "plan", ToldPaused)
	h.g.Fire("w", r.ev("poke", "poke", true))
	h.g.Look() // the poke's gate
	h.g.Look() // its run
	r.want(t, "poke", ToldRan)
	if n := h.names(); n != "w" || h.gates != 2 {
		t.Fatalf("runs %s, gates %d", n, h.gates)
	}

	h.g.Put("d", item{Entry: Entry{Events: true, Paused: true}})
	h.out = Retry(time.Minute)
	h.g.Fire("d", r.ev("d1", "poke", true))
	h.g.Look()
	r.want(t, "d1", ToldDeferred)
	h.out = Ran
	h.clk.add(time.Minute)
	h.g.Look()
	if n := h.names(); n != "w,d,d" {
		t.Fatalf("the deferred poke of a paused entry did not run again: %s", n)
	}
}

// An entry moved while its gate ran (its gate changed, its time zeroed):
// the gate's result is for the old one, and a poke that came meanwhile
// is due now, not stranded on the zeroed time.
func TestEngineMovedDuringGateKeepsThePoke(t *testing.T) {
	r := newTells()
	h := newHost(t)
	var hold func()
	h.g.Spawn = func(f func()) { hold = f }
	h.g.Put("w", item{Entry: Entry{Events: true, Gate: "a", Every: time.Hour}})
	h.pass["w"] = true
	h.g.Fire("w", r.ev("plan", "plan change", false))
	h.g.Look() // the gate blocks
	h.g.Fire("w", r.ev("poke", "poke", true))
	h.g.Update("w", func(e *item) (bool, error) {
		e.Gate, e.Every, e.At = "b", 0, time.Time{}
		return true, nil
	})
	h.g.Spawn = func(f func()) { f() }
	hold()
	r.want(t, "plan", ToldDeferred)
	h.g.Look() // the gate again, for the new one
	h.g.Look() // the run
	r.want(t, "poke", ToldRan)
}

// A pass dropped with an event after it: that event joins the run that
// goes instead, told when it ends, not one run later.
func TestEngineDroppedPassFoldsTheAgain(t *testing.T) {
	r := newTells()
	h := newHost(t)
	h.g.Put("w", item{Entry: Entry{Events: true, Gate: "cmd"}})
	h.pass["w"] = true
	h.g.Fire("w", r.ev("a", "x", false))
	h.g.Look()                           // passes
	h.g.Fire("w", r.ev("b", "y", false)) // after the pass
	h.g.Update("w", func(e *item) (bool, error) { e.Gate = "cmd2"; return true, nil })
	h.g.Look() // the gate
	h.g.Look() // one run for both
	r.want(t, "a", ToldRan)
	r.want(t, "b", ToldRan)
	if n := h.names(); n != "w" {
		t.Fatalf("runs %s", n)
	}
}

// A run put back (Retry) after the engine stopped is told closed: no
// look comes for it.
func TestEngineRetryAfterStopToldClosed(t *testing.T) {
	r := newTells()
	h := newHost(t)
	h.g.Put("w", item{Entry: Entry{Events: true}})
	h.g.Act = func(f Firing[string, item]) Outcome { h.g.Stop(); return Retry(time.Minute) }
	h.g.Fire("w", r.ev("a", "x", false))
	h.g.Look()
	r.want(t, "a", ToldClosed)
}

// A waiting event is due now (or at its Busy retry), whatever its
// entry's At says: no move, Put, Each or resume strands it or puts it
// off. At is the timer's alone.
func TestEngineWaitingEventIsDue(t *testing.T) {
	r := newTells()
	set := func(h *host, k string, f func(e *item)) {
		h.g.Update(k, func(e *item) (bool, error) { f(e); return true, nil })
	}

	// A move with no pass waiting: At zeroed.
	h := newHost(t)
	h.g.Put("move", item{Entry: Entry{Every: time.Hour, At: h.clk.now().Add(time.Hour)}})
	h.g.Fire("move", r.ev("move", "x", false))
	set(h, "move", func(e *item) { e.Every, e.At = 0, time.Time{} })
	h.g.Look()
	r.want(t, "move", ToldRan)

	// Every 0, At zero, from the start.
	h.g.Put("zero", item{Entry: Entry{Events: true}})
	h.g.Fire("zero", r.ev("zero", "x", false))
	if at, ok := h.g.Earliest(); !ok || at.After(h.clk.now()) {
		t.Fatalf("earliest %v %v", at, ok)
	}
	h.g.Look()
	r.want(t, "zero", ToldRan)

	// Busy, then moved: the event waits for its retry, not At.
	h.g.Put("busy", item{Entry: Entry{Events: true}})
	h.ready["busy"] = Busy
	h.g.Fire("busy", r.ev("busy", "x", false))
	h.g.Look()
	r.want(t, "busy", ToldDeferred)
	set(h, "busy", func(e *item) { e.At = h.clk.now().Add(24 * time.Hour) })
	h.ready["busy"] = Go
	n := len(h.acted)
	h.g.Look() // the retry is not yet
	if len(h.acted) != n {
		t.Fatal("a Busy event ran before its retry")
	}
	h.g.Wake(func(k string, _ item) bool { return k == "busy" })
	h.g.Look()
	if len(h.acted) != n+1 || h.acted[n].Key != "busy" {
		t.Fatalf("the busy event after its turn's end: %s", h.names())
	}

	// A resume moving At an Every on: a forced poke waiting runs now.
	h.g.Put("resume", item{Entry: Entry{Every: time.Hour, Paused: true, At: h.clk.now().Add(time.Hour)}})
	h.g.Fire("resume", r.ev("resume", "poke", true))
	set(h, "resume", func(e *item) { e.Paused, e.At = false, h.clk.now().Add(time.Hour) })
	h.g.Look()
	r.want(t, "resume", ToldRan)

	// A Put on a live slot: the event stays due; a Put that pauses tells it.
	h.g.Put("put", item{Entry: Entry{Events: true}})
	h.g.Fire("put", r.ev("put", "x", false))
	h.g.Put("put", item{Entry: Entry{Every: time.Hour, At: h.clk.now().Add(time.Hour)}})
	h.g.Look()
	r.want(t, "put", ToldRan)
	h.g.Fire("put", r.ev("put-pause", "x", false))
	h.g.Put("put", item{Entry: Entry{Events: true, Paused: true}})
	r.want(t, "put-pause", ToldPaused)

	// Each: a move keeps it due; a pause tells it.
	h.g.Put("each", item{Entry: Entry{Events: true}})
	h.g.Fire("each", r.ev("each", "x", false))
	h.g.Each(func(k string, e *item) (bool, bool) {
		if k == "each" {
			e.At = h.clk.now().Add(time.Hour)
		}
		return true, k == "each"
	})
	h.g.Look()
	r.want(t, "each", ToldRan)
	h.g.Fire("each", r.ev("each-pause", "x", false))
	h.g.Each(func(k string, e *item) (bool, bool) {
		if k == "each" {
			e.Paused = true
		}
		return true, k == "each"
	})
	r.want(t, "each-pause", ToldPaused)
}

// A pause while a gate runs tells the events it took when the gate
// ends: its pass never goes. A forced one runs.
func TestEnginePauseDuringGateTells(t *testing.T) {
	r := newTells()
	h := newHost(t)
	var hold func()
	h.g.Spawn = func(f func()) { hold = f }
	h.g.Put("w", item{Entry: Entry{Events: true, Gate: "cmd"}})
	h.pass["w"] = true
	h.g.Fire("w", r.ev("taken", "x", false))
	h.g.Look() // the gate blocks, the event taken
	h.g.Update("w", func(e *item) (bool, error) { e.Paused = true; return true, nil })
	h.g.Spawn = func(f func()) { f() }
	hold()
	r.want(t, "taken", ToldPaused)
	h.g.Look()
	if n := h.names(); n != "" {
		t.Fatalf("a paused pass ran: %s", n)
	}
	h.g.Fire("w", r.ev("poke", "poke", true))
	h.g.Look()
	h.g.Look()
	r.want(t, "poke", ToldRan)
}

// A burst staggers gated idle loops whose gates passed: one runs per
// look at an instant, the next after Stagger.
func TestEngineIdleBurstStaggers(t *testing.T) {
	h := newHost(t)
	h.g.Idle = func(string, item) bool { return true }
	h.g.IdleCooldown = time.Hour // a's next turn is not at b's
	idle := time.Minute
	for _, k := range []string{"a", "b"} {
		h.g.Put(k, item{Entry: Entry{Idle: &idle, Gate: "cmd"}})
		h.pass[k] = true
	}
	h.g.Look() // no burst yet: both gates run and pass
	h.g.Burst, h.g.Stagger = 1, time.Minute
	h.g.Look() // one goes, one is staggered
	h.g.Look() // the same instant: the staggered one waits
	if n := h.names(); len(h.acted) != 1 {
		t.Fatalf("runs at one instant %q, want 1", n)
	}
	h.clk.add(time.Minute)
	h.g.Look()
	if len(h.acted) != 2 {
		t.Fatalf("after the stagger: %s", h.names())
	}
}

// A put back forgotten with the event it was for: Busy, then a pause
// (the event told paused), then a forced Fire runs now.
func TestEngineRetryForgottenWithItsEvent(t *testing.T) {
	r := newTells()
	h := newHost(t)
	h.g.Put("w", item{Entry: Entry{Events: true}})
	h.ready["w"] = Busy
	h.g.Fire("w", r.ev("a", "x", false))
	h.g.Look()
	r.want(t, "a", ToldDeferred)
	h.g.Update("w", func(e *item) (bool, error) { e.Paused = true; return true, nil })
	h.ready["w"] = Go
	h.g.Fire("w", r.ev("poke", "poke", true))
	h.g.Look()
	r.want(t, "poke", ToldRan)
}

// A gate its host cut (Result.Cut: closing) files nothing: no count, no
// last run, no move, no save of its result; the entry is due as before.
func TestEngineGateCut(t *testing.T) {
	h := newHost(t)
	saves := 0
	h.g.Changed = func() { saves++ }
	at := h.clk.now()
	h.g.Put("l", item{Entry: Entry{At: at, Every: 10 * time.Minute, Gate: "check"}})
	h.g.Gate = func(Firing[string, item], time.Duration) Result {
		return Result{Run: proto.GateRun{Exit: -1, First: "ended"}, Cut: true}
	}
	var hold func()
	h.g.Spawn = func(f func()) { hold = f }
	h.g.Look() // the look's own save; the gate is held
	saves = 0
	hold()
	e, _ := h.g.Get("l")
	if e.Gated != 0 || e.GateLast != nil || !e.At.Equal(at) || h.g.InFlight("l") || saves != 0 || h.names() != "" {
		t.Fatalf("cut: %+v in flight %v saves %d acted %q", e, h.g.InFlight("l"), saves, h.names())
	}
}

// A cut gate's events are told closed, once each: a poke in flight when
// the host stops the engine (Close) and one that came during the gate;
// and a cut that comes before the stop (the host's ctx ended first), the
// stop after it telling nothing again.
func TestEngineGateCutTellsOnce(t *testing.T) {
	cut := func(Firing[string, item], time.Duration) Result {
		return Result{Run: proto.GateRun{Exit: -1}, Cut: true}
	}
	for _, stopFirst := range []bool{true, false} {
		r := newTells()
		h := newHost(t)
		h.g.Gate = cut
		var hold func()
		h.g.Spawn = func(f func()) { hold = f }
		h.g.Put("l", item{Entry: Entry{Events: true, Gate: "cmd"}})
		h.g.Fire("l", r.ev("poke", "poke", true))
		h.g.Look() // the gate is held
		h.g.Fire("l", r.ev("after", "x", false))
		if stopFirst {
			h.g.Stop()
			r.want(t, "after", ToldClosed)
		}
		hold()
		h.g.Stop()
		r.want(t, "poke", ToldClosed)
		r.want(t, "after", ToldClosed)
		if e, _ := h.g.Get("l"); e.Gated != 0 || e.GateLast != nil || h.names() != "" {
			t.Fatalf("stop first %v: filed %+v, acted %q", stopFirst, e, h.names())
		}
	}
}
