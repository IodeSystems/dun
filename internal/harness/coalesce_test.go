package harness

import (
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/vclock"
)

// A burst of kicks is one run, not before the delay and at it; a kick
// during a run is one more, a delay after the run ends; then the key goes
// idle, and a new kick starts it again. On a fake clock: exact, and no
// real wait (i_1m9ktqh59cpyntnz7b23v9).
func TestCoalescer(t *testing.T) {
	parallel(t)
	clk := vclock.NewFake(time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	c := coalescer{clock: clk} // delay 0: listChangedDelay
	d := listChangedDelay
	runs := 0
	var during func() // called inside the next run
	run := func() {
		runs++
		if f := during; f != nil {
			during = nil
			f()
		}
	}
	for i := 0; i < 100; i++ {
		c.kick("s", run)
	}
	if n := clk.Pending(); n != 1 {
		t.Fatalf("100 kicks armed %d waits, want 1", n)
	}
	clk.Advance(d - time.Millisecond)
	if runs != 0 {
		t.Fatalf("%d runs before the delay", runs)
	}
	// The first run gets 50 more kicks while it runs.
	during = func() {
		for i := 0; i < 50; i++ {
			c.kick("s", run)
		}
		if n := clk.Pending(); n != 0 {
			t.Errorf("a kick during the run armed a wait (%d): runs would overlap", n)
		}
	}
	clk.Advance(time.Millisecond)
	if runs != 1 {
		t.Fatalf("%d runs at the delay, want 1", runs)
	}
	clk.Advance(d - time.Millisecond)
	if runs != 1 {
		t.Fatalf("%d runs before the second delay, want 1", runs)
	}
	clk.Advance(time.Millisecond)
	if runs != 2 {
		t.Fatalf("%d runs after the kicks during the run, want 2", runs)
	}
	// A wait with no kick ends the key's turn: nothing armed, not busy.
	clk.Advance(d)
	c.mu.Lock()
	busy := c.busy["s"]
	c.mu.Unlock()
	if runs != 2 || busy || clk.Pending() != 0 {
		t.Fatalf("after a quiet wait: %d runs, busy %v, %d armed", runs, busy, clk.Pending())
	}
	// Idle again: a new kick runs, a delay later.
	c.kick("s", run)
	clk.Advance(d)
	if runs != 3 {
		t.Fatalf("%d runs after a new kick, want 3", runs)
	}
}
