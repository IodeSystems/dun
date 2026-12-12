package harness

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// A burst of kicks is one run; a kick during a run is one more; runs of a
// key never overlap.
func TestCoalescer(t *testing.T) {
	c := coalescer{delay: 20 * time.Millisecond}
	var runs, inFlight, overlap atomic.Int32
	var wg sync.WaitGroup
	release := make(chan struct{})
	run := func() {
		if inFlight.Add(1) > 1 {
			overlap.Add(1)
		}
		runs.Add(1)
		<-release
		inFlight.Add(-1)
	}
	for i := 0; i < 100; i++ {
		c.kick("s", run)
	}
	waitFor(t, 5*time.Second, func() bool { return runs.Load() == 1 })
	// While it runs: more kicks, one more run after it.
	for i := 0; i < 50; i++ {
		c.kick("s", run)
	}
	wg.Add(1)
	go func() { defer wg.Done(); release <- struct{}{}; release <- struct{}{} }()
	waitFor(t, 5*time.Second, func() bool { return runs.Load() == 2 })
	wg.Wait()
	// The key goes idle (its loop found nothing dirty and ended): no run
	// is left to come.
	testwait.Until(t, "the key idle", 5*time.Second, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.busy["s"]
	})
	if n := runs.Load(); n != 2 || overlap.Load() != 0 {
		t.Errorf("runs %d overlap %d", n, overlap.Load())
	}
	// Idle again: a new kick runs.
	go func() { release <- struct{}{} }()
	c.kick("s", run)
	waitFor(t, 5*time.Second, func() bool { return runs.Load() == 3 })
}
