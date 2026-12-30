package dund

import "sync"

// coalescer runs a job per key off the caller's goroutine, coalesced: at
// most one run of a key in flight and one more owed after it. A request
// during a run makes that one more; any number of them make one.
type coalescer struct {
	mu      sync.Mutex
	running map[string]bool
	again   map[string]bool
}

// run asks for a run of f for key on go_ (the service's bg.Go). It
// returns at once. go_ false (dund closing): nothing runs, nothing owed.
func (c *coalescer) run(key string, go_ func(func()) bool, f func()) {
	c.mu.Lock()
	if c.running == nil {
		c.running, c.again = map[string]bool{}, map[string]bool{}
	}
	if c.running[key] {
		c.again[key] = true
		c.mu.Unlock()
		return
	}
	c.running[key] = true
	c.mu.Unlock()
	started := go_(func() {
		for {
			f()
			c.mu.Lock()
			if !c.again[key] {
				delete(c.running, key)
				c.mu.Unlock()
				return
			}
			delete(c.again, key)
			c.mu.Unlock()
		}
	})
	if !started {
		c.mu.Lock()
		delete(c.running, key)
		delete(c.again, key)
		c.mu.Unlock()
	}
}
