package dund

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/proto"
)

// ragAutoTick is how often dund re-reads the caps and looks for a pinned
// project that is due.
const ragAutoTick = 30 * time.Second

// ragAutoCfg is the global rag keys of the user's dun.json (docs/rag.md,
// "Caps"), with defaults applied.
type ragAutoCfg struct {
	Caps   ragd.Caps
	Pinned []string
	Every  time.Duration
	MaxMB  int64
}

func ragAutoConfig(c *mcpserver.RagConfig) ragAutoCfg {
	out := ragAutoCfg{Every: time.Hour, MaxMB: 1024}
	if c == nil {
		out.Caps = ragd.DefaultCaps()
		return out
	}
	out.Caps = ragd.Caps{MaxOpen: c.MaxOpen, IdleClose: time.Duration(c.IdleCloseMin) * time.Minute, BudgetPct: c.RSSBudgetPct}
	out.Pinned = c.Pinned
	if c.AutoloadEveryMin > 0 {
		out.Every = time.Duration(c.AutoloadEveryMin) * time.Minute
	}
	if c.AutoloadMaxMB > 0 {
		out.MaxMB = int64(c.AutoloadMaxMB)
	}
	return out
}

// ragAuto indexes the pinned projects: each at start and then every
// Every, one at a time, and only while no job waits in any code or docs
// index (a session's job, or the previous pinned one). It also applies the
// caps each tick.
type ragAuto struct {
	h       *ragd.Host
	load    func() ragAutoCfg
	index   func(root string) error
	setCaps func(ragd.Caps)
	queued  func() bool             // a job waits in a code or docs index
	size    func(slug string) int64 // a project's index on disk, bytes
	now     func() time.Time
	logf    func(string, ...any)
	due     map[string]time.Time // root → next index; absent: due now
}

func newRagAuto(h *ragd.Host) *ragAuto {
	a := &ragAuto{now: time.Now, logf: log.Printf, due: map[string]time.Time{}}
	a.load = func() ragAutoCfg { return ragAutoConfig(mcpserver.LoadRagGlobal()) }
	a.setCaps = h.SetCaps
	a.queued = func() bool { return h.Queued(nil) }
	a.size = h.SetBytes
	a.index = func(root string) error {
		_, err := ragIndex(h, proto.RagIndex{Root: root})
		return err
	}
	return a
}

// StartRagAuto runs the pinned auto-load and the caps' tick until the
// returned stop is called. Call stop before h.Close.
func StartRagAuto(h *ragd.Host) (stop func()) {
	a := newRagAuto(h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(ragAutoTick)
		defer t.Stop()
		for {
			a.tick()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

// tick applies the caps, then indexes at most one due pinned project.
func (a *ragAuto) tick() {
	cfg := a.load()
	a.setCaps(cfg.Caps)
	if len(cfg.Pinned) == 0 || a.queued() {
		return
	}
	now := a.now()
	for _, root := range cfg.Pinned {
		root = fsutil.Canon(root)
		if d, ok := a.due[root]; ok && now.Before(d) {
			continue
		}
		a.due[root] = now.Add(cfg.Every)
		if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
			a.logf("dund: rag: pinned %s is not a directory: skipped", root)
			continue
		}
		if mb := a.size(harness.ProjectSlug(root)) >> 20; mb > cfg.MaxMB {
			a.logf("dund: rag: pinned %s: its index is %d MB, over autoload_max_mb %d: skipped", root, mb, cfg.MaxMB)
			continue
		}
		if err := a.index(root); err != nil {
			a.logf("dund: rag: pinned %s: %v", root, err)
		}
		return // one per tick; the next waits for this one's jobs
	}
}
