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

	"github.com/iodesystems/std/testwait"
)

// Nothing of a session's is written after Close returns. An in-process
// start under way at Close is given up (spawnQueueClose), and it ends
// before Close returns. Before 2026-12-28 starts ran on goroutines nobody
// waited for, and wrote into a TempDir being removed (CI at a load of
// 100-200).
func TestClose_WaitsForAStart(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.Client = newGate(); c.NoPlanAdvance = true })
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var returned atomic.Bool
	h.spawnQ.mu.Lock()
	h.spawnQ.testHook = func(ctx context.Context) {
		entered <- struct{}{}
		<-ctx.Done() // Close gives it up
		<-release
		returned.Store(true)
	}
	h.spawnQ.mu.Unlock()
	go func() {
		_, _ = h.spawnGated(&queuedSpawn{what: "artifact chat", start: func(ctx context.Context, _ bool) (string, error) {
			_, err := h.spawnAgentFor(ctx, "x", "", "", "", "", "", "")
			return "", err
		}})
	}()
	testwait.Recv(t, "the start", 0, entered)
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
