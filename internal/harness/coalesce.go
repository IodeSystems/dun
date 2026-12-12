package harness

import (
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/vclock"
)

// listChangedDelay is how long a server's tools/list_changed waits for
// more of the same before its tools are listed again.
var listChangedDelay = 2 * time.Second

// coalescer runs a key's work at most once per delay, and never twice at
// once: kicks that arrive while one waits or runs make one more run, not
// one each (a server that sends tools/list_changed in a loop costs one
// refresh per delay).
type coalescer struct {
	// delay is the wait; 0 is listChangedDelay. Set before the first kick.
	// The tests set it, not the var: a run in flight read the var while a
	// test put it back, a data race (i_1m7x2eyh3ds49p8tnnts27, 2026-12-07).
	delay time.Duration
	// clock arms the waits; nil is the real one. A test sets a
	// vclock.Fake and advances it past the delay instead of waiting it
	// out (i_1m9ktqh59cpyntnz7b23v9). Set before the first kick.
	clock vclock.Clock
	mu    sync.Mutex
	busy  map[string]bool
	dirty map[string]bool
}

// kick asks for run under key; run happens after the delay.
func (c *coalescer) kick(key string, run func()) {
	c.mu.Lock()
	if c.busy == nil {
		c.busy, c.dirty = map[string]bool{}, map[string]bool{}
	}
	c.dirty[key] = true
	if c.busy[key] {
		c.mu.Unlock()
		return
	}
	c.busy[key] = true
	c.mu.Unlock()
	c.arm(key, run)
}

// arm waits the delay, then runs run if the key was kicked since the last
// run, and waits again; a wait that finds no kick ends the key's turn.
func (c *coalescer) arm(key string, run func()) {
	vclock.Or(c.clock).AfterFunc(orDefault(c.delay, listChangedDelay), func() {
		c.mu.Lock()
		if !c.dirty[key] {
			delete(c.busy, key)
			delete(c.dirty, key)
			c.mu.Unlock()
			return
		}
		c.dirty[key] = false
		c.mu.Unlock()
		run()
		c.arm(key, run)
	})
}
