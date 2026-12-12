package vclock

import (
	"slices"
	"testing"
	"time"
)

// Advance runs what came due, in due order, ties in arming order, with the
// clock at each one's time; a timer armed inside runs in the same Advance
// when due within it; a stopped one never runs.
func TestFakeAdvance(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	c := NewFake(t0)
	var got []string
	at := func(name string) func() {
		return func() { got = append(got, name+"@"+c.Now().Sub(t0).String()) }
	}
	c.AfterFunc(2*time.Second, at("b"))
	c.AfterFunc(time.Second, at("a"))
	c.AfterFunc(2*time.Second, at("c"))
	stopped := c.AfterFunc(time.Second, at("stopped"))
	c.AfterFunc(1500*time.Millisecond, func() { at("chain")(); c.AfterFunc(100*time.Millisecond, at("chained")) })
	if !stopped.Stop() || stopped.Stop() {
		t.Fatal("Stop: true once, then false")
	}
	if c.Pending() != 4 {
		t.Fatalf("pending %d", c.Pending())
	}
	c.Advance(time.Second - time.Nanosecond)
	if len(got) != 0 {
		t.Fatalf("before 1s: %v", got)
	}
	c.Advance(time.Second + time.Nanosecond)
	want := []string{"a@1s", "chain@1.5s", "chained@1.6s", "b@2s", "c@2s"}
	if !slices.Equal(got, want) || c.Now() != t0.Add(2*time.Second) || c.Pending() != 0 {
		t.Fatalf("got %v at %v, %d pending; want %v", got, c.Now().Sub(t0), c.Pending(), want)
	}
}

// WaitPending returns once a timer is armed on another goroutine, and
// false when none is within the limit.
func TestFakeWaitPending(t *testing.T) {
	c := NewFake(time.Time{})
	if c.WaitPending(1, time.Millisecond) {
		t.Fatal("nothing armed, yet true")
	}
	go c.AfterFunc(time.Second, func() {})
	if !c.WaitPending(1, 20*time.Second) {
		t.Fatal("the armed timer was not seen")
	}
}
