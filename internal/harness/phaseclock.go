package harness

import (
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// PhaseClock times an operation in named phases: the engine's start (from
// its process start to ready), a turn's work before its first model
// request, and a /clear. Each phase has its start (an offset from the
// clock's start) and its duration, so a reader sees both what took the
// time and when. A client shows where the time went (proto.Timing,
// proto.Phases). Safe on any goroutine; the zero value is not ready, use
// NewPhaseClock. Cheap enough to be always on: a phase is a lock and an
// append.
//
// Two ways to mark the sequential phases: Begin names the phase that starts
// now (and ends the one before it), so a listener can say what is running;
// Mark names the phase that ends now (the time since the last boundary).
// Span times a phase that runs beside the others (in the background, off
// the critical path).
type PhaseClock struct {
	mu        sync.Mutex
	start     time.Time
	last      time.Time
	open      string // the phase Begin started and nothing has ended yet
	phases    []proto.Phase
	now       func() time.Time
	listeners []func(PhaseNote)
}

// PhaseNote is a phase starting (Done false) or ending, for a listener: a
// --timings line, a client's "Starting dun: <phase>…".
type PhaseNote struct {
	Name    string
	StartMS int64 // from the clock's start
	MS      int64 // the phase's own time; 0 while it runs
	TotalMS int64 // the clock's time so far
	Done    bool  // the phase ended
	Bg      bool  // a Span: beside the critical path
}

// NewPhaseClock starts a clock at start.
func NewPhaseClock(start time.Time) *PhaseClock {
	return &PhaseClock{start: start, last: start, now: time.Now}
}

// SetNow replaces the clock's time source (a test's injected clock).
func (c *PhaseClock) SetNow(now func() time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// OnPhase adds a listener, called (off the clock's lock, in order on the
// caller's goroutine) at each phase's start and end. Nil-safe.
func (c *PhaseClock) OnPhase(f func(PhaseNote)) {
	if c == nil || f == nil {
		return
	}
	c.mu.Lock()
	c.listeners = append(c.listeners, f)
	c.mu.Unlock()
}

// Begin ends the phase running (Begin's or the time since the last mark,
// when it has a name) and starts name. Nil-safe.
func (c *PhaseClock) Begin(name string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	now := c.now()
	var notes []PhaseNote
	if c.open != "" {
		notes = append(notes, c.addLocked(c.open, c.last, now, false))
	}
	c.open, c.last = name, now
	notes = append(notes, PhaseNote{Name: name, StartMS: now.Sub(c.start).Milliseconds(), TotalMS: now.Sub(c.start).Milliseconds()})
	ls := c.listeners
	c.mu.Unlock()
	tellPhase(ls, notes)
}

// End ends the phase Begin started; nothing when none runs. Nil-safe.
func (c *PhaseClock) End() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.open == "" {
		c.mu.Unlock()
		return
	}
	now := c.now()
	n := c.addLocked(c.open, c.last, now, false)
	c.open, c.last = "", now
	ls := c.listeners
	c.mu.Unlock()
	tellPhase(ls, []PhaseNote{n})
}

// Mark ends the phase name: the time since the last mark is its (a phase
// Begin started ends first, under its own name). A phase marked twice adds
// up. Nil-safe.
func (c *PhaseClock) Mark(name string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	now := c.now()
	var notes []PhaseNote
	if c.open != "" {
		notes = append(notes, c.addLocked(c.open, c.last, now, false))
		c.open = ""
	}
	notes = append(notes, c.addLocked(name, c.last, now, false))
	c.last = now
	ls := c.listeners
	c.mu.Unlock()
	tellPhase(ls, notes)
}

// Span starts a phase that runs beside the others (a background job, a
// concurrent server start): it does not move the sequential phases'
// boundary. The returned func ends it; once. Nil-safe.
func (c *PhaseClock) Span(name string) (end func()) {
	if c == nil {
		return func() {}
	}
	c.mu.Lock()
	from := c.now()
	ls := c.listeners
	c.mu.Unlock()
	tellPhase(ls, []PhaseNote{{Name: name, StartMS: from.Sub(c.start).Milliseconds(), TotalMS: from.Sub(c.start).Milliseconds(), Bg: true}})
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			n := c.addLocked(name, from, c.now(), true)
			ls := c.listeners
			c.mu.Unlock()
			tellPhase(ls, []PhaseNote{n})
		})
	}
}

// addLocked records [from, to) as name: a phase recorded twice adds up and
// keeps its first start.
func (c *PhaseClock) addLocked(name string, from, to time.Time, bg bool) PhaseNote {
	d := to.Sub(from).Milliseconds()
	startMS := from.Sub(c.start).Milliseconds()
	total := to.Sub(c.start).Milliseconds()
	for i := range c.phases {
		if c.phases[i].Name == name {
			c.phases[i].MS += d
			return PhaseNote{Name: name, StartMS: c.phases[i].StartMS, MS: c.phases[i].MS, TotalMS: total, Done: true, Bg: bg}
		}
	}
	c.phases = append(c.phases, proto.Phase{Name: name, StartMS: startMS, MS: d, Bg: bg})
	return PhaseNote{Name: name, StartMS: startMS, MS: d, TotalMS: total, Done: true, Bg: bg}
}

func tellPhase(ls []func(PhaseNote), notes []PhaseNote) {
	for _, n := range notes {
		for _, f := range ls {
			f(n)
		}
	}
}

// Timing is the clock read now: the total since start, the phases ended so
// far, and the one running. Nil-safe (nil).
func (c *PhaseClock) Timing() *proto.Timing {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return &proto.Timing{TotalMS: c.now().Sub(c.start).Milliseconds(), Phases: append([]proto.Phase(nil), c.phases...), Running: c.open}
}

// Elapsed is the time since the clock's start. Nil-safe (0).
func (c *PhaseClock) Elapsed() time.Duration {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now().Sub(c.start)
}
