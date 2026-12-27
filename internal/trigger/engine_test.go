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

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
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
	h.g.Fire("w", Event{Why: "plan change", Done: func() { done++ }})
	h.g.Look()
	h.g.Fire("w", Event{Why: "poke", By: "you", Force: true, Done: func() { done += 10 }})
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
