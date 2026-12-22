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
package testwait

import (
	"testing"
	"time"
)

// Limit is how long Until waits by default: long enough for a box under
// heavy load (a deadline is a failure, so a generous one costs nothing
// when the state comes quickly).
const Limit = 20 * time.Second

// first and most are a poll's waits: 1 ms first, doubling to 50 ms.
const (
	first = time.Millisecond
	most  = 50 * time.Millisecond
)

// Until waits until ok holds, failing t (Fatalf, naming what) if it does
// not within limit (0: Limit). ok is called on the test's goroutine.
func Until(t testing.TB, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	if !Within(limit, ok) {
		t.Fatalf("timed out after %s waiting for %s", orLimit(limit), what)
	}
}

// Within is Until without a test: whether ok held within limit (0: Limit).
func Within(limit time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(orLimit(limit))
	d := first
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		t := time.NewTimer(d)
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

// Recv waits for a value on ch, failing t (naming what) after limit
// (0: Limit) or if ch is closed.
func Recv[T any](t testing.TB, what string, limit time.Duration, ch <-chan T) T {
	t.Helper()
	tm := time.NewTimer(orLimit(limit))
	defer tm.Stop()
	select {
	case v, ok := <-ch:
		if !ok {
			t.Fatalf("%s: the channel closed", what)
		}
		return v
	case <-tm.C:
		t.Fatalf("timed out after %s waiting for %s", orLimit(limit), what)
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
