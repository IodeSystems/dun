package harness

import (
	"sync"
	"time"
)

// listChangedDelay is how long a server's tools/list_changed waits for
// more of the same before its tools are listed again (a var for tests).
var listChangedDelay = 2 * time.Second

// coalescer runs a key's work at most once per delay, and never twice at
// once: kicks that arrive while one waits or runs make one more run, not
// one each (a server that sends tools/list_changed in a loop costs one
// refresh per delay).
type coalescer struct {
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
	go func() {
		for {
			time.Sleep(listChangedDelay)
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
		}
	}()
}
