// Package heartbeat is the "still there" reminder for work that runs outside a
// turn: a background job or a sub-agent.
package heartbeat

import (
	"sync"
	"time"
)

// "Still there" — the reminder that separates working from wedged.
//
// Two things in dun run outside a turn and are unbounded by design: a
// background job (exempt from the foreground deadline, because being long IS
// the point) and a sub-agent (resident until dismissed, with no concurrency
// cap). Both were SILENT while they ran, and silence is the one signal that
// cannot distinguish progress from a hang. The foreground deadline solves this
// by killing; neither of these may be killed, so they have to speak instead.
//
// Two properties make it a heartbeat rather than noise:
//
//   - It is DEBOUNCED by anything the thing itself said. A job reporting
//     progress, a child setting a status, an answer arriving — each is already
//     evidence of life, so each resets the clock. A chatty job never triggers a
//     reminder at all, which is the correct amount of reminding for something
//     you are already hearing from.
//   - It runs at a FIXED interval while quiet: every 5m by default, settable
//     per job (bash heartbeat, dunctl bash monitor --heartbeat) and per
//     session (jobs.heartbeat, agents.heartbeat), from 1m to 60m (USER
//     2026-12-01). It replaced a backoff (1m, 5m, 10m, 30m, 1h, then hourly):
//     a long build was reported at 1m, 6m and 16m, and then hardly at all.
//
// It carries no output. One line saying what it is and how long it has been
// quiet; reading what it actually produced stays an explicit ask (jobs).

// Default is the interval when nothing sets one; Min and Max bound a set one.
const (
	Default = 5 * time.Minute
	Min     = time.Minute
	Max     = 60 * time.Minute
)

// Clamp is d within [Min, Max], and whether it had to be moved. d <= 0 is
// Default, not clamped.
func Clamp(d time.Duration) (time.Duration, bool) {
	switch {
	case d <= 0:
		return Default, false
	case d < Min:
		return Min, true
	case d > Max:
		return Max, true
	}
	return d, false
}

// Beat tracks when something last spoke and fires while it does not.
//
// The interval is per-instance rather than read from a package var at fire
// time: a test shortens it by constructing one, never by writing to a global
// that a running goroutine is reading. The first version did the latter and
// -race caught it. Every is read under mu (SetEvery changes it while Run
// runs); it is a field so a test can construct one.
type Beat struct {
	Every time.Duration

	mu   sync.Mutex
	Last time.Time
	// gen is bumped only by Spoke(), so the loop can tell "it said something
	// while I was waiting" (wait again) from "I fired". spoke is when it last
	// spoke (zero: since Last was first set), what a reminder measures.
	gen   int
	spoke time.Time

	// Now and Sleep are the clock; nil is the real one. A test sets both to
	// step the loop by hand: real sleeps of a few milliseconds failed CI
	// when a loaded runner held the writer past a reminder interval.
	Now   func() time.Time
	Sleep func(time.Duration)
}

func (b *Beat) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Beat) sleep(d time.Duration) {
	if b.Sleep != nil {
		b.Sleep(d)
		return
	}
	time.Sleep(d)
}

// New is a Beat that fires every d of silence (Default for d <= 0; the
// caller clamps).
func New(d time.Duration) *Beat {
	if d <= 0 {
		d = Default
	}
	return &Beat{Every: d, Last: time.Now()}
}

// SetEvery changes the interval. It applies from the next reminder: the
// wait under way is not cut short.
func (b *Beat) SetEvery(d time.Duration) {
	b.mu.Lock()
	b.Every = d
	b.mu.Unlock()
}

// Interval is the interval in force.
func (b *Beat) Interval() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.intervalLocked()
}

func (b *Beat) intervalLocked() time.Duration {
	if b.Every <= 0 {
		return Default
	}
	return b.Every
}

// Spoke records that the thing produced something on its own, which resets
// the timer: it has just proved it is alive.
func (b *Beat) Spoke() {
	b.mu.Lock()
	b.Last, b.gen = b.now(), b.gen+1
	b.spoke = b.Last
	b.mu.Unlock()
}

// Run fires until done reports true. fire is given how long the thing has been
// quiet (since it last spoke, or since Run began), which is the only number
// the reminder is actually about.
func (b *Beat) Run(done func() bool, fire func(quiet time.Duration)) {
	b.mu.Lock()
	if b.spoke.IsZero() {
		b.spoke = b.Last
	}
	b.mu.Unlock()
	for {
		b.mu.Lock()
		last, gen, iv := b.Last, b.gen, b.intervalLocked()
		b.mu.Unlock()

		if wait := last.Add(iv).Sub(b.now()); wait > 0 {
			b.sleep(wait)
		}
		if done() {
			return
		}

		b.mu.Lock()
		spoke, quiet := b.gen != gen, b.now().Sub(b.spoke)
		if !spoke {
			// Measure the NEXT interval from this reminder, not from the silence
			// that earned it, or every later check would fire at once. Not a
			// Spoke(): the thing itself still has not said anything.
			b.Last = b.now()
		}
		b.mu.Unlock()
		if spoke {
			continue // debounced: it is alive, wait a whole interval again
		}
		fire(quiet)
	}
}
