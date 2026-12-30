package trigger

import (
	"log"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Ptr is a host's entry type E as a pointer: its trigger is Trig().
type Ptr[E any] interface {
	*E
	Trig() *Entry
}

// Readiness is whether a due entry may go now.
type Readiness int

const (
	// Go: it may.
	Go Readiness = iota
	// Busy: its session is in a turn; it waits (Pending) for the turn's
	// end, or BusyRetry.
	Busy
	// Gone: its session is gone for good; the entry is dropped.
	Gone
)

// Result is one gate run.
type Result struct {
	Run proto.GateRun
	// Fail: a failure (a watch whose command failed: it backs off), not a
	// closed gate (a loop's: the run is held back and counted).
	Fail bool
	// Cut: the gate did not finish: its host ended it (dund closing or
	// detaching). The entry stays as it was, not saved: no Gated, no
	// GateLast, no move; its events' Dones are told closed (no run of it
	// goes in this host). The next host runs the gate again when it is due.
	Cut bool
	// Out is what the action is given of the gate's output (dund's block).
	Out string
	// Data is the host's own.
	Data any
}

// Passed reports whether the gate lets the action go.
func (r Result) Passed() bool { return r.Run.Passed() && !r.Fail }

type outcome int

const (
	ranOK outcome = iota
	ranFailed
	notRun
	notRunBusy
	dropIt
)

// Outcome is what an action came to.
type Outcome struct {
	k    outcome
	wait time.Duration
}

var (
	// Ran: it went.
	Ran = Outcome{k: ranOK}
	// Failed: it went and failed (a watch's file not written): it backs
	// off as a failed gate does.
	Failed = Outcome{k: ranFailed}
	// Deferred: it could not go because its session went busy meanwhile:
	// put back as if it never went, Pending, and its gate runs again.
	Deferred = Outcome{k: notRunBusy}
	// Drop: its session is gone; the entry goes.
	Drop = Outcome{k: dropIt}
)

// Retry: it could not go (an engine that would not start): put back as if
// it never went, due again after wait.
func Retry(wait time.Duration) Outcome { return Outcome{k: notRun, wait: wait} }

// Event is a trigger from the host: a plan's change, a person's poke.
type Event struct {
	Why, By string
	// Force: run it even paused (a person's poke).
	Force bool
	// Done is told exactly once, on every path (the package doc): when
	// the run this event starts ends (or, during a run, the run after
	// it), or why none will (Told).
	Done func(Told)
}

// Told is why an event's Done was told: how the run it asked for ended,
// or why there is none.
type Told string

const (
	ToldRan      Told = "ran"      // its run went
	ToldFailed   Told = "failed"   // its run went and failed, or its gate failed
	ToldGated    Told = "gated"    // its gate ran and held the run back
	ToldDeferred Told = "deferred" // put back before it went (its session in a turn, the action could not go, the entry moved): it runs later, untold
	ToldGone     Told = "gone"     // its entry was removed
	ToldPaused   Told = "paused"   // its entry is paused and the event was not forced
	ToldClosed   Told = "closed"   // the engine stopped first
)

// done is one event's Done, told once (tell).
type done struct {
	f     func(Told)
	force bool // its event was forced: a pause does not tell it
	told  atomic.Bool
}

// strictTell makes a second tell of one Done panic (the package's tests
// set it); else it is dropped and logged. A second tell is a bug: a
// host's Done may send on a channel buffered for one answer.
var strictTell bool

func newDone(f func(Told), force bool) *done {
	if f == nil {
		return nil
	}
	return &done{f: f, force: force}
}

func (d *done) tell(t Told) {
	if d == nil {
		return
	}
	if !d.told.CompareAndSwap(false, true) {
		if strictTell {
			panic("trigger: an event's Done told twice (" + string(t) + ")")
		}
		log.Printf("trigger: an event's Done told twice (%s): dropped", t)
		return
	}
	d.f(t)
}

func tellAll(ds []*done, t Told) {
	for _, d := range ds {
		d.tell(t)
	}
}

// Firing is one run of an entry, as the gate and the action get it.
type Firing[K comparable, E any] struct {
	Key K
	// E is the entry as it fires: its Iteration and Fired are this run's,
	// its At the time it was due.
	E E
	// Why and By are the event's that made it due ("" the clock's).
	Why, By string
	// Gate is the gate's result, nil when it has none.
	Gate *Result

	prev    time.Time // Fired before this run
	dropped bool      // advance dropped it: a put back puts it back in
	seq     int
	slot    any // the run's *slot[E]: its events, told when it ends even if the entry went
}

// Engine runs a host's entries (package doc). Configure the fields, then
// Start it; Look is one look, for tests and the hosts' own pokes.
type Engine[K comparable, E any, P Ptr[E]] struct {
	// Now is the clock (nil: time.Now).
	Now func() time.Time
	// MaxWait bounds one sleep (0: an hour): the wall clock is read again.
	MaxWait time.Duration
	// Burst is how many entries one look starts (0: all); the rest due
	// then are staggered Stagger apart, Burst at a time.
	Burst   int
	Stagger time.Duration
	// IdleCooldown is an idle loop's wait after it fired or was put back.
	IdleCooldown time.Duration
	// Held: nothing goes now (an upgrade is pending); a due entry stays
	// due. Nil: never.
	Held func() bool
	// Spawn runs a gate off the look (nil: a goroutine).
	Spawn func(func())

	// Ready is asked of each due entry before its gate (nil: Go).
	Ready func(k K, e E) Readiness
	// Idle is an idle loop's predicate, asked when its cooldown is over.
	Idle func(k K, e E) bool
	// Gate runs the entry's gate.
	Gate func(f Firing[K, E], timeout time.Duration) Result
	// GateTimeout is a gate's limit (nil: HalfPace of five minutes).
	GateTimeout func(e *Entry) time.Duration
	// Act carries out a run.
	Act func(f Firing[K, E]) Outcome
	// Retry is when an entry whose gate closed is due again (nil: its
	// interval, else a minute).
	Retry func(e *Entry, now time.Time) time.Duration
	// BusyRetry is when an entry deferred for a busy session is looked at
	// again if no turn's end wakes it first (nil: a minute).
	BusyRetry func(e *Entry) time.Duration
	// Ended is asked after a run that went, the lock held (it may change
	// the host's fields): true ends the entry. The gateway's count is one;
	// a stop condition (until's) would plug in here.
	Ended func(k K, p P) bool
	// Moved is told after a run, a closed or failed gate, or a drop moved
	// the entry (gone: it went), the lock released.
	Moved func(k K, e E, gone bool)
	// Changed is told after anything changed, the lock released: the host
	// saves.
	Changed func()
	// Logf logs (nil: nothing).
	Logf func(format string, args ...any)

	once  sync.Once
	mu    sync.Mutex
	items map[K]*slot[E]
	seq   int
	kick  chan struct{}
	stop  chan struct{}
	wg    sync.WaitGroup
	halt  sync.Once
	// stopped: Stop ran; every event pending then was told closed, and
	// one after it is told closed at once.
	stopped bool
}

type slot[E any] struct {
	e   E
	seq int
	// gating: its gate runs; acting: its action runs. Either way it is
	// not due, and an event waits as again.
	gating, acting bool
	// passed: its gate let it through; it goes at the next look.
	passed *Result
	ev     *Event // the event that made it due (nil: the clock); its Done is in evDones
	again  *Event // one more run after the one under way; its Done is in againDones
	// Each event's Done is in exactly one list: evDones (for the next run
	// to take), againDones (for the run after the one under way), dones
	// (taken by the run under way: told when it ends). Moved, never
	// copied, so each is told once.
	evDones, againDones, dones []*done
	// retryAt: a waiting event runs no sooner (zero: now): set by the
	// engine only, when a run is put back (Busy, Retry, a burst's
	// stagger). At is the timer's alone.
	retryAt time.Time
}

// eventful: an event waits on s (or a pass, its gate run): it is due now,
// or at retryAt, whatever At says.
func (s *slot[E]) eventful() bool { return s.ev != nil || s.passed != nil }

// dueLocked is when s is due and whether it is: a waiting event at
// max(now, retryAt); else its timer's At. An idle loop's own turn comes
// from its predicate (Look). The lock is held.
func (g *Engine[K, E, P]) dueLocked(s *slot[E], now time.Time) (time.Time, bool) {
	if s.eventful() {
		if s.retryAt.After(now) {
			return s.retryAt, true
		}
		return now, true
	}
	at := g.t(s).At
	return at, !at.IsZero()
}

// lookAtLocked is the time a look files s under, and checks again once
// Ready was asked: an idle loop's cooldown, else when it is due (zero:
// not). The lock is held.
func (g *Engine[K, E, P]) lookAtLocked(s *slot[E], now time.Time) time.Time {
	if g.t(s).Idle != nil && s.ev == nil {
		return idleAt(g.t(s), s) // its cooldown, or later if a burst put it back
	}
	at, _ := g.dueLocked(s, now)
	return at
}

// idleAt is an idle loop's no-sooner: its cooldown (At, the timer's) or
// the engine's put back (retryAt, a pass staggered), the later.
func idleAt[E any](t *Entry, s *slot[E]) time.Time {
	if s.retryAt.After(t.At) {
		return s.retryAt
	}
	return t.At
}

// clearRetryLocked forgets a put back once nothing waits on s: no event
// and no pass. The lock is held.
func clearRetryLocked[E any](s *slot[E]) {
	if !s.eventful() {
		s.retryAt = time.Time{}
	}
}

// putBackLocked: s's run waits until at: an event's run by retryAt, a
// timer's by At. The lock is held.
func (g *Engine[K, E, P]) putBackLocked(s *slot[E], at time.Time) {
	if s.eventful() {
		s.retryAt = at
		return
	}
	g.t(s).At = at
}

func (s *slot[E]) inFlight() bool { return s.gating || s.acting }

// forced: an event waiting on s was forced (a person's poke): it runs
// even paused. The one after a run under way counts too, so a pass
// waiting on a paused entry goes and the poke's run follows it.
func (s *slot[E]) forced() bool {
	return (s.ev != nil && s.ev.Force) || (s.again != nil && s.again.Force)
}

// takeAll is every Done waiting on s, its lists emptied: an entry gone,
// or the engine stopped.
func (s *slot[E]) takeAll() []*done {
	out := append(append(append([]*done(nil), s.dones...), s.evDones...), s.againDones...)
	s.dones, s.evDones, s.againDones, s.again = nil, nil, nil, nil
	return out
}

func (g *Engine[K, E, P]) lazy() {
	g.once.Do(func() {
		g.items = map[K]*slot[E]{}
		g.kick = make(chan struct{}, 1)
		g.stop = make(chan struct{})
	})
}

func (g *Engine[K, E, P]) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func trig[E any, P Ptr[E]](s *slot[E]) *Entry { return P(&s.e).Trig() }

func (g *Engine[K, E, P]) t(s *slot[E]) *Entry { return trig[E, P](s) }

func (g *Engine[K, E, P]) logf(format string, args ...any) {
	if g.Logf != nil {
		g.Logf(format, args...)
	}
}

func (g *Engine[K, E, P]) changed() {
	if g.Changed != nil {
		g.Changed()
	}
	g.Poke()
}

// Poke has the engine look again.
func (g *Engine[K, E, P]) Poke() {
	g.lazy()
	select {
	case g.kick <- struct{}{}:
	default:
	}
}

// Start runs the engine until Close.
func (g *Engine[K, E, P]) Start() {
	g.lazy()
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		for {
			g.Look()
			wait := g.MaxWait
			if wait <= 0 {
				wait = time.Hour
			}
			// Held, a due entry stays due: waiting for it would spin. The
			// hold ends with a poke.
			if at, ok := g.Earliest(); ok && (g.Held == nil || !g.Held()) {
				wait = min(wait, max(0, at.Sub(g.now())))
			}
			t := time.NewTimer(wait)
			select {
			case <-g.stop:
				t.Stop()
				return
			case <-g.kick:
			case <-t.C:
			}
			t.Stop()
		}
	}()
}

// Stop stops the engine's goroutine, and waits for nothing. Every event
// waiting is told closed: those for a next run, those after a run under
// way, and a pass waiting for its action. A run under way tells its own
// when it ends.
func (g *Engine[K, E, P]) Stop() {
	g.lazy()
	g.halt.Do(func() {
		close(g.stop)
		g.mu.Lock()
		g.stopped = true
		var ds []*done
		for _, s := range g.items {
			if s.inFlight() {
				ds = append(append(ds, s.evDones...), s.againDones...)
				s.evDones, s.againDones, s.again = nil, nil, nil
				continue
			}
			ds = append(ds, s.takeAll()...)
			s.ev, s.passed = nil, nil
		}
		g.mu.Unlock()
		tellAll(ds, ToldClosed)
	})
}

// Go runs f off the look, on the engine's wait group (Close waits for it):
// the default Spawn.
func (g *Engine[K, E, P]) Go(f func()) {
	g.lazy()
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		f()
	}()
}

// Close stops the engine and waits for its looks and gates, at most d
// (0: as long as they take).
func (g *Engine[K, E, P]) Close(d time.Duration) {
	g.Stop()
	ch := make(chan struct{})
	go func() { g.wg.Wait(); close(ch) }()
	if d <= 0 {
		<-ch
		return
	}
	select {
	case <-ch:
	case <-time.After(d):
	}
}

func (g *Engine[K, E, P]) spawn(f func()) {
	if g.Spawn != nil {
		g.Spawn(f)
		return
	}
	g.Go(f)
}

// Put adds e under k, or replaces the entry there (its result from a gate
// under way is dropped).
func (g *Engine[K, E, P]) Put(k K, e E) {
	g.lazy()
	var paused []*done
	g.mu.Lock()
	if s, ok := g.items[k]; ok {
		w := wasOf(g.t(s))
		s.e = e
		g.dropPassLocked(s) // a new entry: a pass waiting was for the old one
		paused = g.settleLocked(s, w)
		s.retryAt = time.Time{} // a new entry: the old one's put back is not its
	} else {
		g.seq++
		g.items[k] = &slot[E]{e: e, seq: g.seq}
	}
	g.mu.Unlock()
	tellAll(paused, ToldPaused)
	g.changed()
}

// dropPassLocked drops s's passed gate: its run did not go. The events
// its gate took go back to wait for the run that goes instead (startRun
// takes them again), each still told once. The lock is held.
func (g *Engine[K, E, P]) dropPassLocked(s *slot[E]) {
	if s.passed != nil {
		s.passed = nil
		s.evDones, s.dones = append(s.dones, s.evDones...), nil
		foldAgainLocked(s)
		clearRetryLocked(s)
	}
}

// was is an entry's fields a host's change is checked against (settle).
type was struct {
	at     time.Time
	gate   string
	paused bool
}

func wasOf(t *Entry) was { return was{t.At, t.Gate, t.Paused} }

// settleLocked files a host's change to s's entry, from w: a move (its
// time or gate) drops a pass waiting (its output is for the old one); a
// pause drops it too and returns every waiting event not forced, to be
// told paused (forced ones stay and run). The lock is held.
func (g *Engine[K, E, P]) settleLocked(s *slot[E], w was) []*done {
	t := g.t(s)
	if !t.At.Equal(w.at) || t.Gate != w.gate {
		g.dropPassLocked(s)
	}
	if t.Paused && !w.paused {
		return g.pauseLocked(s)
	}
	return nil
}

// pauseLocked: s's entry is paused. A pass waiting is dropped; every
// waiting event not forced is returned, to be told paused; a forced one
// stays and runs. A run under way tells its own when it ends. The lock
// is held.
func (g *Engine[K, E, P]) pauseLocked(s *slot[E]) []*done {
	g.dropPassLocked(s)
	var told []*done
	split := func(ds []*done) (keep []*done) {
		for _, d := range ds {
			if d.force {
				keep = append(keep, d)
			} else {
				told = append(told, d)
			}
		}
		return keep
	}
	if !s.inFlight() {
		s.evDones = split(s.evDones)
		if s.ev != nil && !s.ev.Force {
			s.ev = nil
		}
	}
	s.againDones = split(s.againDones)
	if s.again != nil && !s.again.Force {
		s.again = nil
	}
	clearRetryLocked(s)
	return told
}

// Get is k's entry.
func (g *Engine[K, E, P]) Get(k K) (E, bool) {
	g.lazy()
	g.mu.Lock()
	defer g.mu.Unlock()
	if s, ok := g.items[k]; ok {
		return s.e, true
	}
	var zero E
	return zero, false
}

// Update runs f on k's entry, the lock held; f returning keep false
// removes it, an error leaves it as f left it. A change of its time or
// gate drops a result from a gate under way. found is false when there is
// no such entry (f is not run).
func (g *Engine[K, E, P]) Update(k K, f func(p P) (keep bool, err error)) (out E, found bool, err error) {
	g.lazy()
	g.mu.Lock()
	s, ok := g.items[k]
	if !ok {
		g.mu.Unlock()
		return out, false, nil
	}
	w := wasOf(g.t(s))
	keep, err := f(P(&s.e))
	if err != nil {
		g.mu.Unlock()
		return out, true, err
	}
	paused := g.settleLocked(s, w)
	out = s.e
	var gone []*done
	if !keep {
		delete(g.items, k)
		gone = g.goneLocked(s)
	}
	g.mu.Unlock()
	tellAll(paused, ToldPaused)
	tellAll(gone, ToldGone)
	g.changed()
	return out, true, nil
}

// goneLocked is what is told gone when s's entry is removed: every event
// waiting on it, and the run's own when none is under way (a pass
// waiting); a run under way tells its own when it ends. The lock is held.
func (g *Engine[K, E, P]) goneLocked(s *slot[E]) []*done {
	if s.inFlight() {
		ds := append(append([]*done(nil), s.evDones...), s.againDones...)
		s.evDones, s.againDones, s.again = nil, nil, nil
		return ds
	}
	return s.takeAll()
}

// Remove drops k's entry.
func (g *Engine[K, E, P]) Remove(k K) (E, bool) {
	e, found, _ := g.Update(k, func(P) (bool, error) { return false, nil })
	return e, found
}

// Each runs f on every entry in the order they were put, the lock held: f
// may change an entry's fields, and must not call the engine. f returning
// false removes it. It reports whether any was removed or changed (f's
// changed).
func (g *Engine[K, E, P]) Each(f func(k K, p P) (keep, changed bool)) bool {
	g.lazy()
	g.mu.Lock()
	any := false
	var gone, paused []*done
	for _, k := range g.keysLocked() {
		s := g.items[k]
		w := wasOf(g.t(s))
		keep, ch := f(k, P(&s.e))
		paused = append(paused, g.settleLocked(s, w)...)
		if !keep {
			delete(g.items, k)
			gone = append(gone, g.goneLocked(s)...)
		}
		any = any || !keep || ch
	}
	g.mu.Unlock()
	tellAll(paused, ToldPaused)
	tellAll(gone, ToldGone)
	if any {
		g.changed()
	}
	return any
}

// All is every entry, in the order they were put.
func (g *Engine[K, E, P]) All() []E {
	g.lazy()
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]E, 0, len(g.items))
	for _, k := range g.keysLocked() {
		out = append(out, g.items[k].e)
	}
	return out
}

func (g *Engine[K, E, P]) keysLocked() []K {
	ks := make([]K, 0, len(g.items))
	for k := range g.items {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return g.items[ks[i]].seq < g.items[ks[j]].seq })
	return ks
}

// InFlight reports whether k's gate or action runs now.
func (g *Engine[K, E, P]) InFlight(k K) bool {
	g.lazy()
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.items[k]
	return ok && s.inFlight()
}

// Fire makes k due now on the host's word: during a run (its gate or
// action under way, or its gate passed and its action not yet run), one
// more run after it (its Done told after that one). A paused entry runs only
// forced. It reports whether k is there and took it.
func (g *Engine[K, E, P]) Fire(k K, ev Event) bool {
	g.lazy()
	d := newDone(ev.Done, ev.Force)
	ev.Done = nil // the slot keeps the Done in its lists
	g.mu.Lock()
	s, ok := g.items[k]
	switch {
	case g.stopped:
		g.mu.Unlock()
		d.tell(ToldClosed)
		return false
	case !ok:
		g.mu.Unlock()
		d.tell(ToldGone)
		return false
	case g.t(s).Paused && !ev.Force:
		g.mu.Unlock()
		d.tell(ToldPaused)
		return false
	}
	// A run whose gate passed is under way until its action ran: its
	// events were taken when its gate started (startRun), and its output
	// is from before this event. The event is one more run after it.
	if s.inFlight() || s.passed != nil {
		switch {
		case s.again == nil:
			c := ev
			s.again = &c
		case ev.Force:
			s.again.Why, s.again.By, s.again.Force = ev.Why, ev.By, true
		}
		if d != nil {
			s.againDones = append(s.againDones, d)
		}
		g.mu.Unlock()
		if ev.Force {
			g.Poke() // a pass waiting on a paused entry goes now (forced)
		}
		return true
	}
	if s.ev != nil {
		ev.Force = ev.Force || s.ev.Force
	}
	s.ev = &ev
	if d != nil {
		s.evDones = append(s.evDones, d)
	}
	g.mu.Unlock()
	g.Poke()
	return true
}

// Wake makes every Pending entry match picks due now: its session's turn
// ended. It reports how many.
func (g *Engine[K, E, P]) Wake(match func(k K, e E) bool) int {
	g.lazy()
	n := 0
	now := g.now()
	g.mu.Lock()
	for k, s := range g.items {
		if t := g.t(s); t.Pending && !s.inFlight() && match(k, s.e) {
			g.putBackLocked(s, now) // due now: a waiting event's retry, or the timer's
			n++
		}
	}
	g.mu.Unlock()
	if n > 0 {
		g.changed()
	}
	return n
}

// Earliest is the soonest any entry is due on the clock. An idle loop has
// no time of its own, and an entry in flight is not due.
func (g *Engine[K, E, P]) Earliest() (time.Time, bool) {
	g.lazy()
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	var at time.Time
	for _, s := range g.items {
		t := g.t(s)
		if s.inFlight() || t.Paused && !s.forced() || t.Idle != nil && s.ev == nil {
			continue
		}
		if d, ok := g.dueLocked(s, now); ok && (at.IsZero() || d.Before(at)) {
			at = d
		}
	}
	return at, !at.IsZero()
}

type due[K comparable, E any] struct {
	k   K
	e   E
	at  time.Time
	seq int
}

// Look starts every entry due now, earliest first (ties in the order they
// were put), and returns the runs that went to their action. Held, it
// starts nothing and moves nothing.
func (g *Engine[K, E, P]) Look() []Firing[K, E] {
	g.lazy()
	if g.Held != nil && g.Held() {
		return nil
	}
	now := g.now()
	g.mu.Lock()
	var ds, idle []due[K, E]
	for k, s := range g.items {
		t := g.t(s)
		if s.inFlight() || t.Paused && !s.forced() {
			continue
		}
		at, ok := g.dueLocked(s, now)
		d := due[K, E]{k: k, e: s.e, at: g.lookAtLocked(s, now), seq: s.seq}
		if t.Idle != nil && s.ev == nil {
			// Its turn comes from the predicate, asked with the lock
			// released; At, when set, is only the cooldown.
			if d.at.IsZero() || !d.at.After(now) {
				idle = append(idle, d)
			}
			continue
		}
		if ok && !at.After(now) {
			ds = append(ds, d)
		}
	}
	g.mu.Unlock()
	for _, d := range idle {
		if g.Idle != nil && g.Idle(d.k, d.e) {
			ds = append(ds, d)
		}
	}
	if len(ds) == 0 {
		return nil
	}
	sort.Slice(ds, func(i, j int) bool {
		if !ds[i].at.Equal(ds[j].at) {
			return ds[i].at.Before(ds[j].at)
		}
		return ds[i].seq < ds[j].seq
	})
	ready := make([]Readiness, len(ds))
	if g.Ready != nil {
		for i, d := range ds {
			ready[i] = g.Ready(d.k, d.e)
		}
	}
	var gates, fired []Firing[K, E]
	var gone []due[K, E]
	var goneDones, deferred []*done
	taken := 0
	g.mu.Lock()
	for i, d := range ds {
		s, ok := g.items[d.k]
		if !ok || s.inFlight() {
			continue // removed or started meanwhile
		}
		if !g.lookAtLocked(s, now).Equal(d.at) {
			continue // moved meanwhile
		}
		t := g.t(s)
		switch ready[i] {
		case Busy:
			// A pass is run again when the turn is over: its output
			// would be stale.
			t.Pending = true
			g.dropPassLocked(s)
			g.putBackLocked(s, now.Add(g.busyRetry(t)))
			deferred = append(deferred, s.evDones...) // it runs when the turn ends, untold; its event (Force too) stays
			s.evDones = nil
			continue
		case Gone:
			delete(g.items, d.k)
			gone = append(gone, due[K, E]{k: d.k, e: s.e})
			goneDones = append(goneDones, s.takeAll()...)
			continue
		}
		if g.Burst > 0 && taken >= g.Burst {
			g.putBackLocked(s, now.Add(g.Stagger*time.Duration((taken-g.Burst)/g.Burst+1)))
			taken++
			continue
		}
		taken++
		f := Firing[K, E]{Key: d.k, seq: s.seq, slot: s}
		if s.ev != nil {
			f.Why, f.By = s.ev.Why, s.ev.By
		}
		if t.Gate != "" && s.passed == nil {
			s.gating = true
			g.startRun(s)
			f.E = s.e
			gates = append(gates, f)
			continue
		}
		f.Gate, s.passed = s.passed, nil
		gated := t.Gated // the firing says how many runs were held back
		if f.Gate != nil {
			t.Gated = 0
		}
		if f.Gate == nil { // a gated run began when its gate did
			g.startRun(s)
		}
		f.prev = t.Fired
		t.Pending = false
		fire, keep := t.advance(now, g.IdleCooldown)
		if !fire {
			g.logf("trigger: %v: cron %q names no next instant; dropped", d.k, t.Cron)
			delete(g.items, d.k)
			goneDones = append(goneDones, s.takeAll()...)
			continue
		}
		f.E = s.e
		g.t2(&f.E).At, g.t2(&f.E).Gated = d.at, gated
		if !keep {
			f.dropped = true
			delete(g.items, d.k)
		}
		s.acting = true
		fired = append(fired, f)
	}
	g.mu.Unlock()
	tellAll(goneDones, ToldGone)
	tellAll(deferred, ToldDeferred)
	for _, d := range gone {
		g.moved(d.k, d.e, true)
	}
	for _, f := range gates {
		g.spawn(func() { g.runGate(f) })
	}
	g.changedNoPoke()
	for _, f := range fired {
		g.finish(f, g.act(f), now)
	}
	if len(fired) > 0 {
		g.changedNoPoke()
	}
	return fired
}

func (g *Engine[K, E, P]) t2(e *E) *Entry { return P(e).Trig() }

func (g *Engine[K, E, P]) changedNoPoke() {
	if g.Changed != nil {
		g.Changed()
	}
}

// startRun: a run begins; it takes the events that made it due, told
// when it ends.
func (g *Engine[K, E, P]) startRun(s *slot[E]) {
	s.dones, s.evDones = append(s.dones, s.evDones...), nil
	s.retryAt = time.Time{}
}

// endRun: the run under way ended: its events are returned to be told
// (after the lock), and one that came during it makes the entry due
// again. The lock is held.
func (g *Engine[K, E, P]) endRun(s *slot[E]) (dones []*done, again bool) {
	dones, s.dones, s.ev = s.dones, nil, nil
	if s.again != nil {
		s.ev, s.again = s.again, nil
		s.evDones, s.againDones = s.againDones, nil
		again = true // due now: an event waits
	}
	return dones, again
}

// deferLocked puts s's run back before it went: its events are returned
// to be told deferred; the event itself (its Force) stays for the run
// that goes instead, and one that came during it joins that run. The
// lock is held.
func (g *Engine[K, E, P]) deferLocked(s *slot[E]) []*done {
	ds := s.dones
	s.dones = nil
	foldAgainLocked(s)
	return ds
}

// foldAgainLocked joins the event after a run that did not go to the one
// that goes instead (its Force too). The lock is held.
func foldAgainLocked[E any](s *slot[E]) {
	if s.again == nil {
		return
	}
	if s.ev == nil {
		s.ev = s.again
	} else if s.again.Force {
		s.ev.Force = true
	}
	s.evDones, s.again, s.againDones = append(s.evDones, s.againDones...), nil, nil
}

func (g *Engine[K, E, P]) act(f Firing[K, E]) Outcome {
	if g.Act == nil {
		return Ran
	}
	return g.Act(f)
}

func (g *Engine[K, E, P]) busyRetry(t *Entry) time.Duration {
	if g.BusyRetry != nil {
		return g.BusyRetry(t)
	}
	return time.Minute
}

func (g *Engine[K, E, P]) moved(k K, e E, gone bool) {
	if g.Moved != nil {
		g.Moved(k, e, gone)
	}
}

// finish files what f's action came to, and tells the run's events how
// it went.
func (g *Engine[K, E, P]) finish(f Firing[K, E], o Outcome, now time.Time) {
	g.mu.Lock()
	s := f.slot.(*slot[E])
	cur, ok := g.items[f.Key]
	live := ok && cur == s
	if !ok && f.dropped && (o.k == notRun || o.k == notRunBusy) {
		// A one-shot that could not go is put back.
		s.e = f.E
		g.items[f.Key] = s
		live = true
	}
	s.acting = false
	if !live { // removed (or replaced) while it ran: its events are told now
		ds := s.takeAll()
		g.mu.Unlock()
		t := ToldGone
		switch o.k {
		case ranOK:
			t = ToldRan
		case ranFailed:
			t = ToldFailed
		}
		tellAll(ds, t)
		return
	}
	t := g.t(s)
	gone := false
	told := ToldRan
	var dones []*done
	again := false
	switch o.k {
	case ranOK:
		t.Fails = 0
		if g.Ended != nil && g.Ended(f.Key, P(&s.e)) {
			delete(g.items, f.Key)
			gone = true
		}
	case ranFailed:
		t.failed(now)
		told = ToldFailed
	case notRun, notRunBusy:
		wait := o.wait
		if o.k == notRunBusy {
			wait, t.Pending = g.busyRetry(t), true
		}
		ft := g.t2(&f.E)
		t.At, t.Awaiting = now.Add(wait), false
		if t.Loop() || t.Events {
			t.Iteration, t.Fired = ft.Iteration-1, f.prev // it did not run
		}
		told = ToldDeferred
	case dropIt:
		delete(g.items, f.Key)
		gone = true
		told = ToldGone
	}
	if f.dropped && o.k == ranOK {
		gone = true
	}
	var rest []*done // told restTold: no run comes for them
	restTold := ToldGone
	switch {
	case told == ToldDeferred:
		dones = g.deferLocked(s)
		if s.eventful() {
			s.retryAt = t.At // its event waits no sooner than the run put back
		}
	case gone:
		dones, s.dones = s.dones, nil // the run's own: how it went
		rest = s.takeAll()            // the ones after it: the entry is gone
	default:
		dones, again = g.endRun(s)
	}
	if g.stopped && told == ToldDeferred { // no look comes: it never goes
		told = ToldClosed
	}
	if g.stopped && (again || told == ToldClosed) { // no look comes: the run after it never goes
		rest, restTold, again = s.takeAll(), ToldClosed, false
		s.ev = nil
	}
	e := s.e
	g.mu.Unlock()
	tellAll(dones, told)
	tellAll(rest, restTold)
	if o.k == ranOK || o.k == ranFailed || gone {
		g.moved(f.Key, e, gone)
	}
	if again {
		g.Poke()
	}
}

// runGate runs f's gate (off the look) and files its result for the entry
// as it was when the gate started: a pass goes at the next look; a closed
// gate moves the entry on by its pace; a failed one backs off. An entry
// removed, moved or re-gated meanwhile ignores the result.
func (g *Engine[K, E, P]) runGate(f Firing[K, E]) {
	ft := g.t2(&f.E)
	timeout := 5 * time.Minute
	if g.GateTimeout != nil {
		timeout = g.GateTimeout(ft)
	} else {
		timeout = HalfPace(ft, timeout)
	}
	var r Result
	if g.Gate != nil {
		r = g.Gate(f, timeout)
	}
	now := g.now()
	if r.Run.At.IsZero() {
		r.Run.At = now
	}
	g.mu.Lock()
	s := f.slot.(*slot[E])
	s.gating = false
	if cur, ok := g.items[f.Key]; !ok || cur != s { // removed (or replaced) while its gate ran
		ds := s.takeAll()
		g.mu.Unlock()
		tellAll(ds, ToldGone)
		g.Poke()
		return
	}
	t := g.t(s)
	if r.Cut { // its host ended it, closing: the entry stays as it was, and no run of it goes here
		ds := s.takeAll()
		s.ev = nil
		g.mu.Unlock()
		tellAll(ds, ToldClosed)
		g.Poke()
		return
	}
	if !t.At.Equal(ft.At) || t.Gate != ft.Gate { // moved meanwhile: the result is for the old one
		ds := g.deferLocked(s)
		told := ToldDeferred
		if g.stopped {
			ds, told = append(ds, s.takeAll()...), ToldClosed
			s.ev = nil
		}
		g.mu.Unlock()
		tellAll(ds, told)
		g.Poke()
		return
	}
	run := r.Run
	t.GateLast = &run
	var dones, rest []*done
	told := ToldGated
	moved := false
	switch {
	case r.Passed():
		// It goes at the next look, through Ready like any run: a session
		// gone busy meanwhile defers it, and the gate runs again then.
		s.passed = &r
		switch {
		case g.stopped: // no look comes for it
			s.passed = nil
			dones, told = s.takeAll(), ToldClosed
		case t.Paused && !s.forced(): // paused while its gate ran
			dones, told = g.pauseLocked(s), ToldPaused
		}
	case r.Fail:
		t.failed(now)
		dones, _ = g.endRun(s)
		told, moved = ToldFailed, true
	default:
		t.Gated++
		t.At = now.Add(g.retry(t, now))
		t.Pending = false
		dones, _ = g.endRun(s)
		moved = true
	}
	if g.stopped && len(s.evDones) > 0 { // the run after it never goes
		rest = s.takeAll()
	}
	e := s.e
	g.mu.Unlock()
	tellAll(dones, told)
	tellAll(rest, ToldClosed)
	if moved {
		g.moved(f.Key, e, false)
	}
	g.changed()
}

func (g *Engine[K, E, P]) retry(t *Entry, now time.Time) time.Duration {
	if g.Retry != nil {
		return g.Retry(t, now)
	}
	if t.Every > 0 {
		return t.Every
	}
	return time.Minute
}
