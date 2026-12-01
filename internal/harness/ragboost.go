package harness

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/iodesystems/dun/proto"
)

// ragboost.go — what the session touched ranks higher in `dunctl search`
// (docs/rag.md, "Priority: what the session touched"). The root and every
// child note the files they read and write in one set on the root. A search
// asks raglit for ragBoostPool times the hits it shows, multiplies a touched
// file's hits by its boost, and cuts. The boost is a share of the factor and
// halves every ragBoostHalfLife turns.

const (
	ragBoostPool     = 3    // the pool asked of raglit, in times the limit
	ragBoostRead     = 1.3  // factor for a file read this turn
	ragBoostWritten  = 1.5  // factor for a file written this turn
	ragBoostHalfLife = 10.0 // turns for the excess over 1 to halve
	ragProbeMax      = 3    // files probed per search, under DUN_RAG_BOOST_PROBE
)

// touchSet is the files a session read and wrote, with the turn of the last.
// Zero turn: never.
type touchSet struct {
	mu    sync.Mutex
	files map[string]touch
	stats BoostStats
	// indexed is, by file, the mtime (ns) of the bytes dund last said it
	// holds (settle).
	indexed map[string]int64
}

type touch struct{ read, written int }

// BoostStats says how the pool of a boosted search did. Outside counts
// session-set files that match the query yet were outside the pool; it is
// measured only when DUN_RAG_BOOST_PROBE=1 (one extra search per file).
type BoostStats struct {
	Searches int // code and docs searches
	Touched  int // searches while the session set was not empty
	Rescued  int // searches where a touched file moved into the shown hits
	Probed   int // touched files probed
	Outside  int // probed files that matched but were outside the pool
}

// touchTurn is the root's current turn, at least 1.
func (h *Harness) touchTurn() int {
	r := h.ragRoot()
	r.ledger.mu.Lock()
	defer r.ledger.mu.Unlock()
	return max(r.ledger.count, 1)
}

// noteTouch records that the session read or wrote abs. Called for the root
// and for children alike.
func (h *Harness) noteTouch(abs string, write bool) {
	turn := h.touchTurn()
	t := &h.ragRoot().touched
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.files == nil {
		t.files = map[string]touch{}
	}
	e := t.files[filepath.Clean(abs)]
	if write {
		e.written = turn
	} else {
		e.read = turn
	}
	t.files[filepath.Clean(abs)] = e
}

// boost is the factor for path at turn now: 1 for a file not touched.
func (t *touchSet) boost(path string, now int) float64 {
	t.mu.Lock()
	e, ok := t.files[path]
	t.mu.Unlock()
	if !ok {
		return 1
	}
	f := 1.0
	if e.written > 0 {
		f = max(f, decayed(ragBoostWritten, now-e.written))
	}
	if e.read > 0 {
		f = max(f, decayed(ragBoostRead, now-e.read))
	}
	return f
}

// decayed is 1 + (base-1) halved once per ragBoostHalfLife turns of age.
func decayed(base float64, age int) float64 {
	return 1 + (base-1)*math.Pow(0.5, float64(max(age, 0))/ragBoostHalfLife)
}

// BoostStats is the session's search boost figures.
func (h *Harness) BoostStats() BoostStats {
	t := &h.ragRoot().touched
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stats
}

// rerank multiplies each hit's score by its file's boost and sorts, best
// first; ties keep raglit's order. It reports whether a touched hit moved
// into the first limit from beyond it.
func (t *touchSet) rerank(hits []proto.RagHit, limit, now int) (out []proto.RagHit, rescued bool) {
	out = make([]proto.RagHit, len(hits))
	copy(out, hits)
	type key struct {
		path  string
		start int
	}
	was := map[key]int{}
	for i, hit := range out {
		was[key{hit.Path, hit.StartLine}] = i
	}
	for i := range out {
		out[i].Score *= t.boost(trimFile(out[i].Path), now)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	for i := 0; i < limit && i < len(out); i++ {
		if was[key{out[i].Path, out[i].StartLine}] >= limit && t.boost(trimFile(out[i].Path), now) > 1 {
			rescued = true
		}
	}
	return out, rescued
}

func trimFile(p string) string {
	const pre = "file://"
	if len(p) > len(pre) && p[:len(pre)] == pre {
		return filepath.Clean(p[len(pre):])
	}
	return p
}

// boostSearch is the code or docs search of leanSearchIndex with the
// session set applied: it asks for the pool, reranks, and returns the hits
// in the new order (not yet cut to limit).
func (h *Harness) boostSearch(ctx context.Context, l *codeLink, q proto.RagSearch, limit int) ([]proto.RagHit, error) {
	q.Limit = max(q.Limit, limit*ragBoostPool)
	r, err := l.link.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	root := h.ragRoot()
	t := &root.touched
	now := h.touchTurn()
	t.mu.Lock()
	n := len(t.files)
	files := make([]string, 0, n)
	for f := range t.files {
		files = append(files, f)
	}
	t.stats.Searches++
	if n > 0 {
		t.stats.Touched++
	}
	t.mu.Unlock()
	hits, rescued := t.rerank(r.Hits, limit, now)
	if rescued {
		t.mu.Lock()
		t.stats.Rescued++
		t.mu.Unlock()
	}
	if os.Getenv("DUN_RAG_BOOST_PROBE") == "1" && n > 0 {
		h.probeOutside(ctx, l, q, r.Hits, files, now)
	}
	return hits, nil
}

// probeOutside counts the most recent touched files that match the query but
// are not in the pool: a search whose path prefix is the file itself.
func (h *Harness) probeOutside(ctx context.Context, l *codeLink, q proto.RagSearch, pool []proto.RagHit, files []string, now int) {
	in := map[string]bool{}
	for _, hit := range pool {
		in[trimFile(hit.Path)] = true
	}
	t := &h.ragRoot().touched
	t.mu.Lock()
	sort.Slice(files, func(i, j int) bool {
		a, b := t.files[files[i]], t.files[files[j]]
		return max(a.read, a.written) > max(b.read, b.written)
	})
	t.mu.Unlock()
	probed := 0
	for _, f := range files {
		if probed == ragProbeMax {
			break
		}
		if in[f] || !isUnder(h.cfg.Workspace, f) {
			continue
		}
		probed++
		p := q
		p.Limit = 1
		p.Filter.PathPrefix = "file://" + f
		r, err := l.link.Search(ctx, p)
		t.mu.Lock()
		t.stats.Probed++
		if err == nil && len(r.Hits) > 0 && trimFile(r.Hits[0].Path) == f {
			t.stats.Outside++
		}
		t.mu.Unlock()
	}
}

func isUnder(ws, p string) bool {
	rel, err := filepath.Rel(filepath.Clean(ws), p)
	return err == nil && rel != ".." && !(len(rel) > 2 && rel[:3] == "../")
}

// BoostSummary is the search boost as /rag shows it: constants today, not
// config keys.
func BoostSummary() string {
	return fmt.Sprintf("file read ×%.1f · file written ×%.1f · the excess halves every %.0f turns", ragBoostRead, ragBoostWritten, ragBoostHalfLife)
}

// touchedFirstMax bounds the files sent ahead of a walk.
const touchedFirstMax = 64

// touchedFirst is the session's touched files under root in the order they
// should be indexed: written before read, the latest turn first, at most
// touchedFirstMax. Only files that exist.
func (h *Harness) touchedFirst(root string) []string {
	t := &h.ragRoot().touched
	t.mu.Lock()
	type ent struct {
		path string
		e    touch
	}
	var es []ent
	for f, e := range t.files {
		if isUnder(root, f) {
			es = append(es, ent{f, e})
		}
	}
	t.mu.Unlock()
	sort.Slice(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if (a.e.written > 0) != (b.e.written > 0) {
			return a.e.written > 0
		}
		if ta, tb := max(a.e.written, a.e.read), max(b.e.written, b.e.read); ta != tb {
			return ta > tb
		}
		return a.path < b.path
	})
	var out []string
	for _, x := range es {
		if fi, err := os.Stat(x.path); err == nil && fi.Mode().IsRegular() {
			out = append(out, x.path)
			if len(out) == touchedFirstMax {
				break
			}
		}
	}
	return out
}
