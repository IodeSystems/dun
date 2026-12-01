package heartbeat

import (
	"sync"
	"testing"
	"time"
)

func TestClamp(t *testing.T) {
	for _, c := range []struct {
		in, want time.Duration
		moved    bool
	}{
		{0, Default, false},
		{30 * time.Second, Min, true},
		{time.Minute, time.Minute, false},
		{10 * time.Minute, 10 * time.Minute, false},
		{60 * time.Minute, 60 * time.Minute, false},
		{2 * time.Hour, Max, true},
	} {
		if got, moved := Clamp(c.in); got != c.want || moved != c.moved {
			t.Errorf("Clamp(%s) = %s, %v; want %s, %v", c.in, got, moved, c.want, c.moved)
		}
	}
	if b := New(0); b.Interval() != Default {
		t.Errorf("New(0) interval %s, want %s", b.Interval(), Default)
	}
}

// fakeClock is a clock whose Sleep advances it at once.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Sleep(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// The reminders come at a fixed interval, each saying the whole silence;
// SetEvery applies from the next one.
func TestRun_FixedInterval(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	b := &Beat{Every: 5 * time.Minute, Last: clk.Now(), Now: clk.Now, Sleep: clk.Sleep}
	var quiet []time.Duration
	b.Run(func() bool { return len(quiet) >= 4 }, func(q time.Duration) {
		quiet = append(quiet, q)
		if len(quiet) == 2 {
			b.SetEvery(10 * time.Minute)
		}
	})
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute}
	for i := range want {
		if quiet[i] != want[i] {
			t.Fatalf("reminders at %v, want %v", quiet, want)
		}
	}
}
