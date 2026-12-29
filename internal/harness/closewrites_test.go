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
