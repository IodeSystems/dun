package harness

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/std/testwait"
)

// Nothing of a session's is written after Close returns. A queued sub-agent's
// start under way at Close is given up (spawnQueueClose), and its start, its
// dismissal and its onFail (the step put back, a plan write) end before
// Close returns. Before 2026-12-28 they ran on goroutines nobody waited for:
// onFail wrote the plan's .tmp file into a TempDir being removed
// (TestLimits_SessionSetAndDefault on CI at a load of 100-200).
func TestClose_WaitsForAQueuedStart(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	pinAgentsMax(t, h, 2) // the queue at 2 (the default is 4)
	addSteps(t, h, "a", "b", "c")
	for _, id := range []string{"1", "2", "3"} {
		ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id})
	}
	if !h.spawnQueuedFor("3") {
		t.Fatal("step 3 not queued")
	}
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var returned atomic.Bool
	h.spawnQ.mu.Lock()
	h.spawnQ.testHook = func(ctx context.Context) {
		if stepOfStart(ctx) != "3" {
			return
		}
		entered <- struct{}{}
		<-ctx.Done() // Close gives it up
		<-release
		returned.Store(true)
	}
	h.spawnQ.mu.Unlock()
	if _, err := h.LimitsCmd("agents 3"); err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, "step 3's start", 0, entered)
	closed := make(chan bool, 1)
	go func() {
		h.Close()
		closed <- returned.Load()
	}()
	// Close has given the start up and waits for its background work.
	testwait.Until(t, "Close at the starts", 0, h.spawnWork.Closed)
	close(release)
	if !testwait.Recv(t, "Close", 0, closed) {
		t.Fatal("Close returned before the start it gave up ended")
	}
	if s := stepStatus(h, "3"); s != taskgraph.Todo {
		t.Errorf("step 3 is %s after Close; its onFail puts it back to todo", s)
	}
}

// heldWindow answers the window when the test lets it.
type heldWindow struct {
	*scriptRunner
	hold chan struct{}
}

func (w heldWindow) ContextWindow(context.Context) (int, bool) {
	<-w.hold
	return 65536, true
}

// A window that answers after Close is not adopted, and the engine is not
// told (Config.OnWindow); the session's files are as Close left them.
func TestClose_WindowAfterCloseAdoptsNothing(t *testing.T) {
	parallel(t)
	hold := make(chan struct{})
	var told atomic.Int32
	h, _ := harness(t, func(c *Config) {
		c.Client = heldWindow{&scriptRunner{}, hold}
		c.OnWindow = func() { told.Add(1) }
	})
	dir := filepath.Dir(h.cfg.SessionFile)
	h.Close()
	before := dirState(t, dir)
	close(hold)
	testwait.Until(t, "the startup asks", 0, h.probesIn)
	if n := told.Load(); n != 0 {
		t.Errorf("OnWindow called %d times after Close", n)
	}
	if n := h.windowTokens(); n != 0 {
		t.Errorf("window %d adopted after Close", n)
	}
	if after := dirState(t, dir); after != before {
		t.Errorf("the session dir changed after Close:\nbefore %s\nafter  %s", before, after)
	}
}

// dirState is every file under dir with its size and modification time.
func dirState(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			out = append(out, p+" "+fi.ModTime().String()+" "+strconv.FormatInt(fi.Size(), 10))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, "\n")
}
