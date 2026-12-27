// Package testwait is how a test waits for something it cannot be told
// about: it looks at the state until the state holds, and a deadline is a
// failure, never a pass. Tests do not call time.Sleep (Carl, 2026-12-11:
// "we want to drop out all time.Sleep ... bad in test"; tools/testlint
// keeps them out): a sleep that waits for X waits for X here, or on the
// channel or clock that says X; a sleep that proves nothing happened is a
// sync point and then an assertion, or Never below.
//
// The order of preference (Carl, 2026-12-21: "pause or delay is a
// fundamental antipatern, favoring subscription and events to poll looping
// where possible"; the premise is a shorter test runtime):
//
//  1. an event or subscription the code gives: a channel, a hook, a call's
//     return (Recv here); add a small one where it is cheap;
//  2. an injected clock or window the test advances;
//  3. Until, only where the code gives no event and adding one would be
//     invasive, with the reason beside the call.
//
// Never a real delay: no time.Sleep, no time.After as a pause, no ticker.
//
// # The test's deadline is the only deadline
//
// Carl, 2026-12-26, after CI failed on a different 10 s wait each run at
// load averages of 40-130: "We should be acceptable of that - I don't like
// test timers, but busy systems are allowed to be sluggish." And: "We want
// fast tests and fast build/gen steps, but we need to be reasonable about
// loaded systems."
//
// So a test fails on a wrong state or on a hang, never on a slow state.
// Until, Eventually, Recv, After and Ctx wait until the state comes or until the
// test's own deadline (go test -timeout, t.Deadline) less Margin, so the
// failure names what it waited for before go test panics with every
// stack; with no deadline (-timeout 0, or a testing.TB with none) they
// wait NoDeadline. A wait costs nothing when the state comes quickly:
// events return at once and a poll starts at 1 ms. Speed stays a goal,
// measured (tools/testbudget reports the slowest tests beside the load
// average), not a pass/fail on a busy box.
//
// Never and Within keep their windows: Never proves something does not
// happen within a window (a busy box makes it pass more easily, not
// fail), and Within is a bounded check whose false is not a failure.
package testwait

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Limit was how long Until waited by default. Deprecated: a wait now ends
// at the test's deadline (Deadline); Limit is kept for Within's default.
const Limit = 20 * time.Second

// Margin is how long before the test's deadline a wait gives up, so its
// failure (naming what it waited for) is reported before go test's
// -timeout panic.
const Margin = 20 * time.Second

// NoDeadline is how long a wait lasts when the test has no deadline.
const NoDeadline = 4 * time.Minute

// first and most are a poll's waits: 1 ms first, doubling to 50 ms.
const (
	first = time.Millisecond
	most  = 50 * time.Millisecond
)

// Deadline is when a wait in t gives up: t's deadline less Margin (less a
// quarter of what is left, when that is under Margin*4), or NoDeadline from
// now when t has none. Use it where an API takes a time (a conn's read
// deadline, context.WithDeadline).
func Deadline(t testing.TB) time.Time {
	if d, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if dl, ok := d.Deadline(); ok {
			left := time.Until(dl)
			return dl.Add(-min(Margin, left/4))
		}
	}
	return time.Now().Add(NoDeadline)
}

// After is a channel closed at Deadline(t): the failure case of a select
// that waits for an event (case <-testwait.After(t): t.Fatal(...)). It is
// one channel and one timer per test, however often it is called (a read
// loop calls it per message), stopped when t ends.
func After(t testing.TB) <-chan struct{} {
	if ch, ok := afters.Load(t); ok {
		return ch.(chan struct{})
	}
	ch := make(chan struct{})
	if prev, loaded := afters.LoadOrStore(t, ch); loaded {
		return prev.(chan struct{})
	}
	tm := time.AfterFunc(time.Until(Deadline(t)), func() { close(ch) })
	t.Cleanup(func() {
		tm.Stop()
		afters.Delete(t)
	})
	return ch
}

// afters is each running test's After channel.
var afters sync.Map

// Ctx is a context that ends at Deadline(t), or when t ends: the deadline
// for a call that takes a context.
func Ctx(t testing.TB) context.Context {
	ctx, cancel := context.WithDeadline(context.Background(), Deadline(t))
	t.Cleanup(cancel)
	return ctx
}

// Until waits until ok holds, failing t (Fatalf, naming what) if it has
// not by Deadline(t). ok is called on the test's goroutine. limit is
// deprecated and ignored: pass 0.
func Until(t testing.TB, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	start := time.Now()
	if !poll(Deadline(t), ok) {
		t.Fatalf("waited %s (to the test's deadline) for %s", time.Since(start).Round(time.Millisecond), what)
	}
}

// Eventually is Until for a caller that names its own failure: whether ok
// held by Deadline(t) (if !testwait.Eventually(t, ok) { t.Fatalf(...) }).
func Eventually(t testing.TB, ok func() bool) bool {
	return poll(Deadline(t), ok)
}

// Within is Until without a test: whether ok held within limit (0: Limit).
// Its false is an answer, not a failure: a test that fails on it is a
// deadline, and waits with Until instead.
func Within(limit time.Duration, ok func() bool) bool {
	return poll(time.Now().Add(orLimit(limit)), ok)
}

func poll(deadline time.Time, ok func() bool) bool {
	d := first
	for {
		if ok() {
			return true
		}
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		t := time.NewTimer(min(d, left))
		<-t.C
		d = min(2*d, most)
	}
}

// Never checks that ok stays false for d, failing t (naming what) the
// moment it holds. For "nothing happened" where nothing can say so: use it
// with a short d, after a sync point that makes the event, had it come,
// already due.
func Never(t testing.TB, what string, d time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	w := first
	for {
		if ok() {
			t.Fatalf("%s happened", what)
		}
		if time.Now().After(deadline) {
			return
		}
		tm := time.NewTimer(w)
		<-tm.C
		w = min(2*w, most)
	}
}

// Recv waits for a value on ch, failing t (naming what) if none has come
// by Deadline(t) or if ch is closed. limit is deprecated and ignored:
// pass 0.
func Recv[T any](t testing.TB, what string, limit time.Duration, ch <-chan T) T {
	t.Helper()
	start := time.Now()
	tm := time.NewTimer(time.Until(Deadline(t)))
	defer tm.Stop()
	select {
	case v, ok := <-ch:
		if !ok {
			t.Fatalf("%s: the channel closed", what)
		}
		return v
	case <-tm.C:
		t.Fatalf("waited %s (to the test's deadline) for %s", time.Since(start).Round(time.Millisecond), what)
	}
	var zero T
	return zero
}

func orLimit(d time.Duration) time.Duration {
	if d <= 0 {
		return Limit
	}
	return d
}
