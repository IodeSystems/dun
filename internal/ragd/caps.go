package ragd

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/iodesystems/raglit"

	"github.com/iodesystems/dun/proto"
)

// Caps on the open project sets (docs/rag.md, "Caps"). A project set is a
// project's code and docs indexes and their worktree branches: the indexes
// that grow with a repository. Memories, strategies and sessions are prose,
// one each per project, and stay open. A close frees memory only; the next
// search or rag_index of the project reopens the set from disk.

// Caps are the limits. A zero field is its default (DefaultCaps).
type Caps struct {
	MaxOpen   int           // project sets open at once; over it the least recently used closes
	IdleClose time.Duration // a set with no search and no job this long closes
	BudgetPct int           // percent of RAM dund's RSS may use; over it the largest set closes
}

// DefaultCaps are 4 open sets, 10 minutes idle, 25% of RAM (poly-lsp-mcp's
// fleet defaults, taken as they were).
func DefaultCaps() Caps { return Caps{MaxOpen: 4, IdleClose: 10 * time.Minute, BudgetPct: 25} }

func (c Caps) filled() Caps {
	d := DefaultCaps()
	if c.MaxOpen <= 0 {
		c.MaxOpen = d.MaxOpen
	}
	if c.IdleClose <= 0 {
		c.IdleClose = d.IdleClose
	}
	if c.BudgetPct <= 0 {
		c.BudgetPct = d.BudgetPct
	}
	return c
}

// setUse is one open project set's use. busy counts operations in flight
// (hold); last is when one last started or ended.
type setUse struct {
	last time.Time
	busy int
}

// capStats are the close counters and the index times, for Status.
type capStats struct {
	closed    map[string]int // by reason: lru, idle, memory
	skipped   int            // sweeps that wanted a close and found every set busy
	indexed   map[string]indexStat
	files     map[string]fileStat // document counts of open sets, refreshed at most every filesEvery
	rssSource func() uint64       // dund's resident set size in bytes; 0 unknown
	ramSource func() uint64       // the machine's RAM in bytes; 0 unknown
	sweeps    atomic.Int64
}

type fileStat struct {
	n  int64
	at time.Time
}

// filesEvery bounds how often a set's documents are counted for dun ps: the
// count lists every path of its code and docs indexes.
const filesEvery = 30 * time.Second

type indexStat struct {
	took time.Duration
	at   time.Time
}

// SetCaps sets the limits and applies them now.
func (h *Host) SetCaps(c Caps) {
	h.mu.Lock()
	h.caps = c.filled()
	h.mu.Unlock()
	h.Sweep()
}

// capped reports whether the index key is one a project set owns, and its
// project.
func capped(name string) (project string, ok bool) {
	project, _, _ = cutProject(name)
	if project == "" || project == Global {
		return "", false
	}
	k := indexOf(name)
	return project, k == "code" || k == "docs"
}

func cutProject(name string) (string, string, bool) {
	for i := 0; i < len(name); i++ {
		if name[i] == '/' {
			return name[:i], name[i+1:], true
		}
	}
	return name, "", false
}

// hold marks project's set busy until the returned func is called: a search
// or an ingest holds the Store it was handed, so Sweep never closes it. For
// an index the project does not cap, it does nothing.
func (h *Host) hold(project, index string) func() {
	if project == "" || (index != "code" && index != "docs") {
		return func() {}
	}
	h.mu.Lock()
	u := h.useLocked(project)
	u.busy++
	u.last = h.now()
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		u.busy--
		u.last = h.now()
		h.mu.Unlock()
	}
}

func (h *Host) useLocked(project string) *setUse {
	u := h.sets[project]
	if u == nil {
		u = &setUse{last: h.now()}
		h.sets[project] = u
	}
	return u
}

// setNamesLocked is the open code and docs keys (branches too) of project.
func (h *Host) setNamesLocked(project string) []string {
	var out []string
	for n := range h.stores {
		if p, ok := capped(n); ok && p == project {
			out = append(out, n)
		}
	}
	return out
}

// setBusyLocked: an operation is in flight, a backfill runs, or a job is
// queued or running in any of the set's stores.
func (h *Host) setBusyLocked(project string) bool {
	if u := h.sets[project]; u != nil && u.busy > 0 {
		return true
	}
	for _, n := range h.setNamesLocked(project) {
		if h.filling[n] {
			return true
		}
		st := h.stores[n]
		for _, state := range []string{"running", "pending"} {
			if js, err := st.Jobs(state, 1); err != nil || len(js) > 0 {
				return true // an unreadable queue is treated as busy
			}
		}
	}
	return false
}

// Queued reports whether any open set of a project other than those skip
// names has a job queued or running: a session's work the pinned auto-load
// yields to.
func (h *Host) Queued(skip func(project string) bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for n, st := range h.stores {
		p, ok := capped(n)
		if !ok || (skip != nil && skip(p)) {
			continue
		}
		for _, state := range []string{"running", "pending"} {
			if js, err := st.Jobs(state, 1); err != nil || len(js) > 0 {
				return true
			}
		}
	}
	return false
}

// OpenSets is the projects whose sets are open, sorted.
func (h *Host) OpenSets() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.openSetsLocked()
}

func (h *Host) openSetsLocked() []string {
	seen := map[string]bool{}
	for n := range h.stores {
		if p, ok := capped(n); ok {
			seen[p] = true
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// closeSetLocked closes project's set: branches first, then their parents
// (closeStores' order). The caller has checked it is not busy.
func (h *Host) closeSetLocked(project, reason string) {
	names := h.setNamesLocked(project)
	sort.Slice(names, func(i, j int) bool { // branches before parents
		return (parentOf(names[i]) != names[i]) && (parentOf(names[j]) == names[j])
	})
	for _, n := range names {
		st := h.stores[n]
		_ = st.Close()
		delete(h.stores, n)
		delete(h.meterOf, st)
		delete(h.stale, n)
	}
	delete(h.sets, project)
	h.stats.closed[reason]++
	h.logf("dund: rag: closed the %s set (%s); the next search or index reopens it", project, reason)
}

// Sweep applies the caps: idle sets close, then the least recently used
// ones over MaxOpen, then, over the memory budget, the largest. A busy set
// is never closed: over the cap it stays open and the sweep says so. Called
// when a set opens and by dund's 30 second tick (SetCaps).
func (h *Host) Sweep() { h.sweep("") }

// sweep is Sweep with keep, the project being opened, exempt.
func (h *Host) sweep(keep string) {
	rss, ram := h.stats.rssSource(), h.stats.ramSource()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(keep, rss, ram)
}

// sweepLocked is sweep under h.mu, with RSS and RAM read.
func (h *Host) sweepLocked(keep string, rss, ram uint64) {
	h.stats.sweeps.Add(1)
	if h.closed {
		return
	}
	now := h.now()
	idle := func(p string) bool {
		u := h.sets[p]
		return p != keep && u != nil && now.Sub(u.last) >= h.caps.IdleClose && !h.setBusyLocked(p)
	}
	for _, p := range h.openSetsLocked() {
		if idle(p) {
			h.closeSetLocked(p, "idle")
		}
	}
	for {
		open := h.openSetsLocked()
		if len(open) <= h.caps.MaxOpen {
			break
		}
		var lru string
		for _, p := range open {
			if p == keep || h.setBusyLocked(p) {
				continue
			}
			if lru == "" || h.useLocked(p).last.Before(h.useLocked(lru).last) {
				lru = p
			}
		}
		if lru == "" {
			h.stats.skipped++
			h.logf("dund: rag: %d sets open, over max_open %d, and every other set is busy: left open", len(open), h.caps.MaxOpen)
			break
		}
		h.closeSetLocked(lru, "lru")
	}
	// One close per sweep for memory: a close does not lower RSS at once.
	if ram > 0 && rss > ram/100*uint64(h.caps.BudgetPct) {
		var big string
		var bigN int64 = -1
		for _, p := range h.openSetsLocked() {
			if p == keep || h.setBusyLocked(p) {
				continue
			}
			if n := h.setBytes(p); n > bigN {
				big, bigN = p, n
			}
		}
		if big != "" {
			h.closeSetLocked(big, "memory")
		}
	}
}

// setBytes is the on-disk size of project's code, docs and branch indexes:
// what ranks sets by size for the memory budget (an open set's own memory
// is not measurable per set).
func (h *Host) setBytes(project string) int64 {
	var n int64
	for _, d := range []string{"code", "docs", branchesDir} {
		n += dirBytes(filepath.Join(h.root, project, d))
	}
	return n
}

// SetBytes is the size on disk of project's code, docs and branch indexes.
func (h *Host) SetBytes(project string) int64 { return h.setBytes(project) }

func dirBytes(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, e := d.Info(); e == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// noteIndexed records how long an Index call of project took.
func (h *Host) noteIndexed(project string, took time.Duration) {
	h.mu.Lock()
	h.stats.indexed[project] = indexStat{took: took, at: h.now()}
	h.mu.Unlock()
}

// sets is the caps' state for dun ps.
func (h *Host) capsStatus() *proto.ProcRagSets {
	rss, ram := h.stats.rssSource(), h.stats.ramSource()
	h.mu.Lock()
	defer h.mu.Unlock()
	out := &proto.ProcRagSets{Open: len(h.openSetsLocked()), Max: h.caps.MaxOpen,
		IdleCloseMin: int(h.caps.IdleClose / time.Minute), BudgetPct: h.caps.BudgetPct,
		RSSMB: int64(rss >> 20), RAMMB: int64(ram >> 20), Closed: map[string]int{}, Sweeps: h.stats.sweeps.Load()}
	if ram > 0 {
		out.BudgetMB = int64(ram/100*uint64(h.caps.BudgetPct)) >> 20
	}
	for k, v := range h.stats.closed {
		out.Closed[k] = v
	}
	out.Skipped = h.stats.skipped
	for p, s := range h.stats.indexed {
		out.Indexed = append(out.Indexed, proto.ProcRagSetIndexed{Project: p, Ms: s.took.Milliseconds(), At: s.at})
	}
	sort.Slice(out.Indexed, func(i, j int) bool { return out.Indexed[i].Project < out.Indexed[j].Project })
	out.Projects = h.projectsLocked()
	return out
}

var _ raglit.Hit

// holdIndex holds both of project's capped indexes for an Index call, and
// records how long it took.
func (h *Host) holdIndex(project string) func() {
	a, b, start := h.hold(project, "code"), h.hold(project, "docs"), h.now()
	return func() {
		h.noteIndexed(project, h.now().Sub(start))
		a()
		b()
	}
}

// setMtime is the newest index file mtime of project's code and docs.
func (h *Host) setMtime(project string) time.Time {
	var t time.Time
	for _, ix := range []string{"code", "docs"} {
		if fi, err := os.Stat(raglit.Home(filepath.Join(h.root, project, ix)).IndexPath()); err == nil && fi.ModTime().After(t) {
			t = fi.ModTime()
		}
	}
	if now := h.now(); t.IsZero() || t.After(now) {
		return now
	}
	return t
}

// projectsLocked is every project with a code or docs index on disk or open,
// sorted by name, for /rag. The caller holds h.mu.
func (h *Host) projectsLocked() []proto.ProcRagProject {
	names := map[string]bool{}
	for _, n := range onDisk(h.root) {
		// Any index counts: a project with only sessions or notes is a row
		// too, with its sources' sizes.
		if p, _, _ := cutProject(n); p != "" && p != Global {
			names[p] = true
		}
	}
	open := map[string]bool{}
	for _, p := range h.openSetsLocked() {
		names[p], open[p] = true, true
	}
	out := make([]proto.ProcRagProject, 0, len(names))
	now := h.now()
	for p := range names {
		r := proto.ProcRagProject{Project: p, State: "closed", Files: -1, Bytes: h.setBytes(p), SourceBytes: h.sourceBytes(p)}
		if open[p] {
			r.State = "idle"
			if h.setBusyLocked(p) {
				r.State = "open"
			}
			fs, ok := h.stats.files[p]
			if !ok || now.Sub(fs.at) >= filesEvery {
				fs = fileStat{at: now}
				for _, n := range h.setNamesLocked(p) {
					if paths, err := h.stores[n].DocumentPaths(); err == nil && !strings.Contains(n, branchesDir) {
						fs.n += int64(len(paths))
					}
				}
				h.stats.files[p] = fs
			}
			r.Files = fs.n
		}
		if s, ok := h.stats.indexed[p]; ok {
			r.LastIndex = s.at
		} else {
			for _, ix := range []string{"code", "docs"} {
				if fi, err := os.Stat(raglit.Home(filepath.Join(h.root, p, ix)).IndexPath()); err == nil && fi.ModTime().After(r.LastIndex) {
					r.LastIndex = fi.ModTime()
				}
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Project < out[j].Project })
	return out
}
