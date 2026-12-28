// Package bgwork is the goroutines a service starts off its callers' and
// waits for as it closes: what one writes (a registry, a plan's files, a
// log) is written before Close returns, never after (i_1ma14cjed9pg41rrvaxzef:
// a test's temp dir removed under a late write).
package bgwork

import (
	"sync"
	"time"
)

// Group runs goroutines until Close; the zero value is ready.
type Group struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
}

// Go runs f on a goroutine of its own, and reports whether it did: once
// Close has begun nothing more starts (the service is going; what f would
// do is not done).
func (g *Group) Go(f func()) bool {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return false
	}
	g.wg.Add(1)
	g.mu.Unlock()
	go func() {
		defer g.wg.Done()
		f()
	}()
	return true
}

// Closed reports whether Close has begun.
func (g *Group) Closed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.closed
}

// Close starts nothing more and waits for what runs. Not from one of the
// group's own goroutines: it would wait for itself.
func (g *Group) Close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.wg.Wait()
}

// CloseWithin is Close for at most d, a wedge guard: false when something
// still runs at d. What runs then goes on; nothing more starts.
func (g *Group) CloseWithin(d time.Duration) bool {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}
