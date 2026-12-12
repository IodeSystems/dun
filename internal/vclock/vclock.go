// Package vclock is a clock a component takes instead of calling time
// directly, so a test can move it. Real is the time package; Fake is a
// time that moves only when the test calls Advance.
//
// A component whose behaviour is a wait (a debounce, a grace) takes a
// Clock, Real by default. Its test then proves "not before the wait" and
// "once after it" exactly, by advancing to just short of the wait and to
// just past it, instead of waiting it out in real time (Carl, 2026-12-11:
// "dund's 2s change-notification delay can't be shortened in tests:
// virtual clock?").
package vclock

import (
	"sort"
	"sync"
	"time"
)

// Clock is the part of the time package a component uses.
type Clock interface {
	Now() time.Time
	// AfterFunc calls f after d, as time.AfterFunc.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is an AfterFunc's timer.
type Timer interface {
	// Stop prevents the call, as time.Timer.Stop: false when it already
	// ran or was stopped.
	Stop() bool
}

// Real is the time package.
var Real Clock = realClock{}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Or is c, or Real when c is nil.
func Or(c Clock) Clock {
	if c == nil {
		return Real
	}
	return c
}

// Fake is a Clock that moves only when Advance moves it. Its AfterFunc
// funcs run inside Advance, on the caller's goroutine, so when Advance
// returns every func that came due has run and returned: a test asserts on
// their effects with no wait.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	seq     int
	timers  []*fakeTimer
	changed chan struct{} // closed and replaced when a timer is armed
}

type fakeTimer struct {
	c   *Fake
	at  time.Time
	seq int // arming order: timers due at once run in it
	f   func()
}

// NewFake is a Fake at start.
func NewFake(start time.Time) *Fake {
	return &Fake{now: start, changed: make(chan struct{})}
}

// Now is the fake time.
func (c *Fake) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AfterFunc arms f to run when Advance reaches now+d. d <= 0 runs at the
// next Advance (of any length, 0 included).
func (c *Fake) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	t := &fakeTimer{c: c, at: c.now.Add(d), seq: c.seq, f: f}
	c.timers = append(c.timers, t)
	close(c.changed)
	c.changed = make(chan struct{})
	return t
}

func (t *fakeTimer) Stop() bool {
	c := t.c
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, o := range c.timers {
		if o == t {
			c.timers = append(c.timers[:i], c.timers[i+1:]...)
			return true
		}
	}
	return false
}

// Pending is how many timers are armed and not yet run or stopped.
func (c *Fake) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// Advance moves the clock d forward, running each timer that comes due, in
// due order (arming order at a tie), with the clock at its due time while
// it runs. A timer a func arms runs in the same Advance when it comes due
// within it.
func (c *Fake) Advance(d time.Duration) {
	c.mu.Lock()
	end := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		sort.SliceStable(c.timers, func(i, j int) bool {
			a, b := c.timers[i], c.timers[j]
			if !a.at.Equal(b.at) {
				return a.at.Before(b.at)
			}
			return a.seq < b.seq
		})
		if len(c.timers) == 0 || c.timers[0].at.After(end) {
			c.now = end
			c.mu.Unlock()
			return
		}
		t := c.timers[0]
		c.timers = c.timers[1:]
		if t.at.After(c.now) {
			c.now = t.at
		}
		c.mu.Unlock()
		t.f()
	}
}

// WaitPending waits until at least n timers are armed, or limit passes;
// it reports whether they were. It is the sync point before an Advance: a
// component that arms its timer on another goroutine has armed it.
func (c *Fake) WaitPending(n int, limit time.Duration) bool {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		got, ch := len(c.timers), c.changed
		c.mu.Unlock()
		if got >= n {
			return true
		}
		select {
		case <-ch:
		case <-deadline.C:
			return false
		}
	}
}
