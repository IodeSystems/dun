package ragd

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// capsHost is a Host on a fake clock, with the memory source stubbed.
type capsHost struct {
	*Host
	t        *testing.T
	clock    time.Time
	rss, ram uint64
}

func newCapsHost(t *testing.T, c Caps) *capsHost {
	t.Helper()
	ch := &capsHost{Host: open(t, t.TempDir()), t: t, clock: time.Unix(1_700_000_000, 0)}
	ch.mu.Lock()
	ch.now = func() time.Time { return ch.clock }
	ch.stats.rssSource = func() uint64 { return ch.rss }
	ch.stats.ramSource = func() uint64 { return ch.ram }
	ch.mu.Unlock()
	ch.SetCaps(c)
	return ch
}

func (c *capsHost) advance(d time.Duration) {
	c.mu.Lock()
	c.clock = c.clock.Add(d)
	c.mu.Unlock()
}

// set makes project's docs index hold a document of n bytes, and waits for it.
func (c *capsHost) set(project string, n int) {
	c.t.Helper()
	ingest(c.t, c.Host, proto.RagIngest{Project: project, Index: "docs",
		Path: writeDoc(c.t, "d.md", "# t\n\n"+strings.Repeat("alpha beta ", n)), Tags: nil})
}

func (c *capsHost) closed(reason string) int { return c.capsStatus().Closed[reason] }

func (c *capsHost) open() string { return strings.Join(c.OpenSets(), ",") }

func TestCapsLRU(t *testing.T) {
	c := newCapsHost(t, Caps{MaxOpen: 2})
	c.set("a", 10)
	c.advance(time.Minute)
	c.set("b", 10)
	c.advance(time.Minute)
	c.set("c", 10) // opening c: a is the least recently used
	if got := c.open(); got != "b,c" || c.closed("lru") != 1 {
		t.Fatalf("open %s, lru closes %d; want b,c and 1", got, c.closed("lru"))
	}
	c.advance(time.Minute)
	// A search reopens a from disk, with its data; b is now the oldest.
	if r := search(t, c.Host, proto.RagSearch{Project: "a", Index: "docs", Query: "alpha"}); len(r.Hits) == 0 {
		t.Fatal("a's data is gone after its close")
	}
	if got := c.open(); got != "a,c" || c.closed("lru") != 2 {
		t.Fatalf("open %s, lru closes %d; want a,c and 2", got, c.closed("lru"))
	}
}

func TestCapsIdleClose(t *testing.T) {
	c := newCapsHost(t, Caps{MaxOpen: 10, IdleClose: 10 * time.Minute})
	c.set("a", 10)
	c.advance(9 * time.Minute)
	c.Sweep()
	if c.open() != "a" {
		t.Fatalf("closed after 9 minutes: %s", c.open())
	}
	// A search is use: the clock restarts.
	search(t, c.Host, proto.RagSearch{Project: "a", Index: "docs", Query: "alpha"})
	c.advance(9 * time.Minute)
	c.Sweep()
	if c.open() != "a" {
		t.Fatalf("a search did not restart the idle clock: %s", c.open())
	}
	c.advance(2 * time.Minute)
	c.Sweep()
	if c.open() != "" || c.closed("idle") != 1 {
		t.Fatalf("open %q, idle closes %d; want none and 1", c.open(), c.closed("idle"))
	}
}

func TestCapsBusyNeverClosed(t *testing.T) {
	c := newCapsHost(t, Caps{MaxOpen: 1, IdleClose: time.Minute})
	c.set("a", 10)
	release := c.hold("a", "docs") // a search in flight
	c.advance(time.Hour)
	c.set("b", 10) // opening b is over max_open, and a, the only other set, is busy
	if c.open() != "a,b" || c.capsStatus().Skipped != 1 {
		t.Fatalf("a busy set was closed or the skip not counted: open %s, %+v", c.open(), c.capsStatus())
	}
	c.Sweep() // b is not the one being opened now, and is idle: b goes, a stays
	if c.open() != "a" || c.closed("lru") != 1 {
		t.Fatalf("open %s, lru closes %d; want a and 1", c.open(), c.closed("lru"))
	}
	c.advance(time.Hour)
	c.Sweep()
	if c.open() != "a" {
		t.Fatalf("busy a idled out: %s", c.open())
	}
	release()
	c.advance(time.Minute)
	c.Sweep()
	if c.open() != "" {
		t.Fatalf("after release both are idle: open %s", c.open())
	}
}

func TestCapsMemoryBudgetClosesLargest(t *testing.T) {
	c := newCapsHost(t, Caps{MaxOpen: 10, BudgetPct: 25})
	c.set("small", 10)
	c.set("big", 3000)
	c.ram, c.rss = 1000<<20, 100<<20
	c.Sweep()
	if c.open() != "big,small" {
		t.Fatalf("under budget: closed something: %s", c.open())
	}
	c.rss = 300 << 20 // over 25% of 1000 MB
	c.Sweep()
	if c.open() != "small" || c.closed("memory") != 1 {
		t.Fatalf("open %s, memory closes %d; want small and 1", c.open(), c.closed("memory"))
	}
	if st := c.capsStatus(); st.BudgetMB != 250 || st.RSSMB != 300 {
		t.Fatalf("status budget %d rss %d MB", st.BudgetMB, st.RSSMB)
	}
}

// capsStatus lists every project with an index on disk: open with its
// document count, closed (not counted) after a close, never indexed absent.
func TestCapsProjectsTable(t *testing.T) {
	c := newCapsHost(t, Caps{MaxOpen: 1})
	c.set("a", 10)
	c.advance(time.Minute)
	c.set("b", 10) // over max_open 1: a closes
	byName := map[string]proto.ProcRagProject{}
	for _, p := range c.capsStatus().Projects {
		byName[p.Project] = p
	}
	if len(byName) != 2 {
		t.Fatalf("projects %+v; want a and b", byName)
	}
	if a := byName["a"]; a.State != "closed" || a.Files != -1 || a.Bytes == 0 || a.LastIndex.IsZero() {
		t.Errorf("a (closed): %+v", a)
	}
	if b := byName["b"]; b.State == "closed" || b.Files != 1 || b.Bytes == 0 {
		t.Errorf("b (open, one document): %+v", b)
	}
}
