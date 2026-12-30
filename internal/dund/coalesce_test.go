package dund

import (
	"sync/atomic"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// Asks during a run make one run more, however many: a 200-item flush's
// saves are one in flight and one after it, not 200.
func TestCoalescer_AsksDuringARunMakeOneMore(t *testing.T) {
	var c coalescer
	var runs atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	f := func() {
		if runs.Add(1) == 1 {
			started <- struct{}{}
			<-gate
		}
	}
	goNow := func(g func()) bool { go g(); return true }
	c.run("", goNow, f)
	<-started
	for range 200 {
		c.run("", goNow, f)
	}
	close(gate)
	testwait.Until(t, "the runs done", 0, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.running[""]
	})
	if n := runs.Load(); n != 2 {
		t.Fatalf("%d runs, want 2", n)
	}
}
