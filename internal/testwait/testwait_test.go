package testwait

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestWithin(t *testing.T) {
	var n atomic.Int32
	if !Within(time.Second, func() bool { return n.Add(1) >= 3 }) {
		t.Fatal("a state that comes was not seen")
	}
	if Within(20*time.Millisecond, func() bool { return false }) {
		t.Fatal("a state that never comes was seen")
	}
}

func TestRecv(t *testing.T) {
	ch := make(chan int, 1)
	ch <- 7
	if got := Recv(t, "seven", time.Second, ch); got != 7 {
		t.Fatalf("got %d", got)
	}
}

func TestNever(t *testing.T) {
	Never(t, "false", 10*time.Millisecond, func() bool { return false })
}

// fakeTB is a test with a deadline of its own, recording a failure.
type fakeTB struct {
	testing.TB
	dl       time.Time
	failed   string
	cleanups []func()
}

func (f *fakeTB) Helper()                                 {}
func (f *fakeTB) Fatalf(format string, args ...any)       { f.failed = format }
func (f *fakeTB) Cleanup(fn func())                       { f.cleanups = append(f.cleanups, fn) }
func (f *fakeTB) Deadline() (deadline time.Time, ok bool) { return f.dl, !f.dl.IsZero() }

// A wait ends at the test's deadline less the margin, whatever limit is
// passed: a limit of 1 ns does not fail a state that comes later.
func TestUntil_TheTestsDeadlineIsTheOnlyDeadline(t *testing.T) {
	var n atomic.Int32
	Until(t, "the third look", time.Nanosecond, func() bool { return n.Add(1) >= 3 })

	f := &fakeTB{dl: time.Now().Add(200 * time.Millisecond)}
	start := time.Now()
	Until(f, "never", time.Nanosecond, func() bool { return false })
	if f.failed == "" {
		t.Fatal("a state that never comes did not fail")
	}
	if took := time.Since(start); took < 100*time.Millisecond { // a lower bound only: a busy box is slow, never fast
		t.Fatalf("gave up after %s, want at the deadline less a quarter (150ms)", took)
	}
}

func TestDeadline(t *testing.T) {
	far := time.Now().Add(time.Hour)
	if got := Deadline(&fakeTB{dl: far}); !got.Equal(far.Add(-Margin)) {
		t.Fatalf("an hour away: %s, want the deadline less Margin", time.Until(got))
	}
	if got := time.Until(Deadline(&fakeTB{})); got < NoDeadline-time.Minute || got > NoDeadline {
		t.Fatalf("no deadline: %s, want NoDeadline", got)
	}
}

func TestRecvAndAfter_AtTheDeadline(t *testing.T) {
	f := &fakeTB{dl: time.Now().Add(100 * time.Millisecond)}
	Recv(f, "nothing", time.Nanosecond, make(chan int))
	if f.failed == "" {
		t.Fatal("a value that never comes did not fail")
	}
	f = &fakeTB{dl: time.Now().Add(100 * time.Millisecond)}
	<-After(f) // fires: the test would hang otherwise, bounded by -timeout
	if ctx := Ctx(f); ctx.Err() == nil {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("Ctx has no deadline")
		}
	}
	if After(f) != After(f) {
		t.Fatal("After made a second channel for the same test")
	}
	if len(f.cleanups) != 2 {
		t.Fatalf("%d cleanups, want After's and Ctx's", len(f.cleanups))
	}
}
