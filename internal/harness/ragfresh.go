package harness

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/iodesystems/dun/proto"
)

// ragfresh.go — the not-yet-indexed window of `dunctl search` (docs/rag.md,
// "Search priority"). A file the session wrote is queued at turn end and
// reaches the index when raglit's runner gets to it. Until dund says the
// file's current bytes are in the index, search reads the file itself.

const (
	freshReadMax  = 256 << 10 // bytes read per touched file
	freshFilesMax = 24        // touched files scanned per search
	freshContext  = 3         // lines in a scanned hit
)

var freshDocExts = map[string]bool{
	".md": true, ".markdown": true, ".mdx": true,
	".txt": true, ".rst": true, ".adoc": true, ".pdf": true,
}

// settle records that dund holds the bytes of paths as they were at mt
// (mtime ns, by path): a rag_index of them queued nothing.
func (t *touchSet) settle(mt map[string]int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.indexed == nil {
		t.indexed = map[string]int64{}
	}
	for p, m := range mt {
		t.indexed[p] = m
	}
}

// pendingFiles is the touched files under ws whose current bytes dund has
// not said it holds: never settled, or changed since. Written files first,
// then the latest turn, at most freshFilesMax.
func (h *Harness) pendingFiles(index string) []string {
	ws := filepath.Clean(h.cfg.Workspace)
	var out []string
	t := &h.ragRoot().touched
	for _, f := range h.touchedFirst(ws) {
		if fresh := freshDocExts[strings.ToLower(filepath.Ext(f))]; fresh != (index == "docs") {
			continue
		}
		fi, err := os.Stat(f)
		if err != nil {
			continue
		}
		t.mu.Lock()
		m, ok := t.indexed[f]
		t.mu.Unlock()
		if ok && m == fi.ModTime().UnixNano() {
			continue
		}
		out = append(out, f)
		if len(out) == freshFilesMax {
			break
		}
	}
	return out
}

// scanFresh is the lexical hits of query in the pending touched files of
// index: one per file, the best window of freshContext lines, at most limit,
// best first. A file matches when it holds at least half the query's terms
// (one for a short query) on one line.
func (h *Harness) scanFresh(index, query string, limit int, pm *pathMatch) []proto.RagHit {
	terms := queryTerms(query)
	if len(terms) == 0 {
		return nil
	}
	need := max(1, (len(terms)+1)/2)
	var hits []proto.RagHit
	for _, f := range h.pendingFiles(index) {
		if !pm.ok(f) {
			continue
		}
		fh, ok := bestWindow(f, terms, need)
		if ok {
			hits = append(hits, fh)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// queryTerms are the lower-cased words of q of 2 or more runes, once each.
func queryTerms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}) {
		if len([]rune(w)) < 2 || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

// bestWindow reads up to freshReadMax bytes of path and returns the hit at
// the line holding the most terms, if that is at least need.
func bestWindow(path string, terms []string, need int) (proto.RagHit, bool) {
	f, err := os.Open(path)
	if err != nil {
		return proto.RagHit{}, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, freshReadMax))
	if err != nil || strings.IndexByte(string(b), 0) >= 0 { // unreadable or binary
		return proto.RagHit{}, false
	}
	lines := strings.Split(string(b), "\n")
	best, at := 0, -1
	for i, ln := range lines {
		l := strings.ToLower(ln)
		n := 0
		for _, t := range terms {
			if strings.Contains(l, t) {
				n++
			}
		}
		if n > best {
			best, at = n, i
		}
	}
	if best < need {
		return proto.RagHit{}, false
	}
	end := min(at+freshContext, len(lines))
	return proto.RagHit{
		Path:      "file://" + path,
		StartLine: at + 1,
		EndLine:   end + 1, // half-open
		Text:      strings.Join(lines[at:end], "\n"),
		Score:     float64(best) / float64(len(terms)),
		Matched:   best,
		Terms:     len(terms),
	}, true
}
