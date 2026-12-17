package trigger

import (
	"sort"
	"sync"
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
	// Done is told when the run this event starts ends (or, during a run,
	// the run after it).
	Done func()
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
}

type slot[E any] struct {
	e   E
	seq int
	// gating: its gate runs; acting: its action runs. Either way it is
	// not due, and an event waits as again.
	gating, acting bool
	// passed: its gate let it through; it goes at the next look.
	passed *Result
	ev     *Event   // the event that made it due (nil: the clock)
	again  *Event   // one more run after the one under way
	dones  []func() // told when the run under way ends
}

func (s *slot[E]) inFlight() bool { return s.gating || s.acting }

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

// Stop stops the engine's goroutine, and waits for nothing.
func (g *Engine[K, E, P]) Stop() {
	g.lazy()
	g.halt.Do(func() { close(g.stop) })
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
	g.mu.Lock()
	if s, ok := g.items[k]; ok {
		s.e, s.passed = e, nil
	} else {
		g.seq++
		g.items[k] = &slot[E]{e: e, seq: g.seq}
	}
	g.mu.Unlock()
	g.changed()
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
	t := g.t(s)
	at, gate := t.At, t.Gate
	keep, err := f(P(&s.e))
	if err != nil {
		g.mu.Unlock()
		return out, true, err
	}
	if !t.At.Equal(at) || t.Gate != gate {
		s.passed = nil
	}
	out = s.e
	if !keep {
		delete(g.items, k)
	}
	g.mu.Unlock()
	g.changed()
	return out, true, nil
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
	for _, k := range g.keysLocked() {
		s := g.items[k]
		keep, ch := f(k, P(&s.e))
		if !keep {
			delete(g.items, k)
		}
		any = any || !keep || ch
	}
	g.mu.Unlock()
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

// Fire makes k due now on the host's word: during a run, one more run
// after it (its Done told after that one). A paused entry runs only
// forced. It reports whether k is there and took it.
func (g *Engine[K, E, P]) Fire(k K, ev Event) bool {
	g.lazy()
	g.mu.Lock()
	s, ok := g.items[k]
	if !ok || (g.t(s).Paused && !ev.Force) {
		g.mu.Unlock()
		return false
	}
	if s.inFlight() {
		switch {
		case s.again == nil:
			c := ev
			s.again = &c
		default:
			if ev.Force {
				s.again.Why, s.again.By, s.again.Force = ev.Why, ev.By, true
			}
			s.again.Done = chain(s.again.Done, ev.Done)
		}
		g.mu.Unlock()
		return true
	}
	if s.ev != nil {
		ev.Done = chain(s.ev.Done, ev.Done)
		ev.Force = ev.Force || s.ev.Force
	}
	s.ev = &ev
	g.t(s).At = g.now()
	g.mu.Unlock()
	g.Poke()
	return true
}

func chain(a, b func()) func() {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return func() { a(); b() }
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
			t.At = now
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
	var at time.Time
	for _, s := range g.items {
		t := g.t(s)
		forced := s.ev != nil && s.ev.Force
		if (t.Idle == nil || s.ev != nil) && !t.At.IsZero() && !s.inFlight() && (!t.Paused || forced) && (at.IsZero() || t.At.Before(at)) {
			at = t.At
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
		if s.inFlight() || t.Paused && (s.ev == nil || !s.ev.Force) {
			continue
		}
		d := due[K, E]{k: k, e: s.e, at: t.At, seq: s.seq}
		if t.Idle != nil && s.ev == nil {
			// Its turn comes from the predicate, asked with the lock
			// released; At, when set, is only the cooldown.
			if t.At.IsZero() || !t.At.After(now) {
				idle = append(idle, d)
			}
			continue
		}
		if !t.At.IsZero() && !t.At.After(now) {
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
	taken := 0
	g.mu.Lock()
	for i, d := range ds {
		s, ok := g.items[d.k]
		if !ok || s.inFlight() || !g.t(s).At.Equal(d.at) { // removed, moved or started meanwhile
			continue
		}
		t := g.t(s)
		switch ready[i] {
		case Busy:
			// A pass is run again when the turn is over: its output
			// would be stale.
			t.At, t.Pending, s.passed = now.Add(g.busyRetry(t)), true, nil
			continue
		case Gone:
			delete(g.items, d.k)
			gone = append(gone, due[K, E]{k: d.k, e: s.e})
			continue
		}
		if g.Burst > 0 && taken >= g.Burst {
			t.At = now.Add(g.Stagger * time.Duration((taken-g.Burst)/g.Burst+1))
			taken++
			continue
		}
		taken++
		f := Firing[K, E]{Key: d.k, seq: s.seq}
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
			g.endRun(s)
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

// startRun: a run begins; the event that made it due is told when it ends.
func (g *Engine[K, E, P]) startRun(s *slot[E]) {
	if s.ev != nil && s.ev.Done != nil {
		s.dones = append(s.dones, s.ev.Done)
	}
}

// endRun: the run under way ended: its events are told (after the lock),
// and one that came during it makes the entry due again. The lock is held.
func (g *Engine[K, E, P]) endRun(s *slot[E]) (dones []func(), again bool) {
	dones, s.dones, s.ev = s.dones, nil, nil
	if s.again != nil {
		s.ev, s.again = s.again, nil
		g.t(s).At = g.now()
		again = true
	}
	return dones, again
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

// finish files what f's action came to.
func (g *Engine[K, E, P]) finish(f Firing[K, E], o Outcome, now time.Time) {
	g.mu.Lock()
	s, ok := g.items[f.Key]
	if !ok && f.dropped && (o.k == notRun || o.k == notRunBusy) {
		// A one-shot that could not go is put back.
		s = &slot[E]{e: f.E, seq: f.seq, acting: true}
		g.items[f.Key] = s
		ok = true
	}
	if !ok {
		g.mu.Unlock()
		return
	}
	s.acting = false
	t := g.t(s)
	gone := false
	switch o.k {
	case ranOK:
		t.Fails = 0
		if g.Ended != nil && g.Ended(f.Key, P(&s.e)) {
			delete(g.items, f.Key)
			gone = true
		}
	case ranFailed:
		t.failed(now)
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
	case dropIt:
		delete(g.items, f.Key)
		gone = true
	}
	if f.dropped && o.k == ranOK {
		gone = true
	}
	dones, again := g.endRun(s)
	e := s.e
	g.mu.Unlock()
	for _, d := range dones {
		d()
	}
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
	s, ok := g.items[f.Key]
	if !ok {
		g.mu.Unlock()
		g.Poke()
		return
	}
	s.gating = false
	t := g.t(s)
	if !t.At.Equal(ft.At) || t.Gate != ft.Gate {
		dones, _ := g.endRun(s)
		g.mu.Unlock()
		for _, d := range dones {
			d()
		}
		g.Poke()
		return
	}
	run := r.Run
	t.GateLast = &run
	var dones []func()
	moved := false
	switch {
	case r.Passed():
		// It goes at the next look, through Ready like any run: a session
		// gone busy meanwhile defers it, and the gate runs again then.
		s.passed = &r
	case r.Fail:
		t.failed(now)
		dones, _ = g.endRun(s)
		moved = true
	default:
		t.Gated++
		t.At = now.Add(g.retry(t, now))
		t.Pending = false
		dones, _ = g.endRun(s)
		moved = true
	}
	e := s.e
	g.mu.Unlock()
	for _, d := range dones {
		d()
	}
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
