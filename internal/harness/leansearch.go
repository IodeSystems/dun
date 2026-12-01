package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/memory"
	"github.com/iodesystems/dun/proto"
)

// `dunctl search <query> [--in code,docs,sessions,memory] [--limit N]
// [--path <glob>]` is the lean model's (and its children's) one search verb
// over what dund indexes: the workspace's code and docs (codeLink), the
// notes (leanFinders) and this session's folded history (sessionIndex).
// The hits are compact: where, symbol, score, up to 3 snippet lines. A
// follow-up `read` takes the rest. DUN_CODE_SEARCH=0 takes code and docs
// out (and the verb's prompt line with them when nothing else is left).

// leanSearchSources are the --in names, in output order.
var leanSearchSources = []string{"code", "docs", "memory", "sessions"}

const (
	leanSearchDefault = 6    // hits per source
	leanSearchMax     = 20   // most hits per source
	leanSearchBytes   = 7000 // the whole reply, then clipped with a note
	leanSearchLines   = 3    // snippet lines per hit
	leanSearchWidth   = 110  // a snippet line's runes
	leanSearchFetch   = 4    // over-fetch factor under --path
	leanSearchPathCap = 60   // most hits asked of an index under --path
)

type leanSearchParams struct {
	Query string `json:"query"`
	In    string `json:"in"`
	Path  string `json:"path"`
	Limit any    `json:"limit"`
}

// leanSearchAvail are the sources this session can search.
func (h *Harness) leanSearchAvail() []string {
	var out []string
	if h.codeLink() != nil {
		out = append(out, "code", "docs")
	}
	if len(h.leanFinders()) > 0 {
		out = append(out, "memory")
	}
	if h.sessionIndex() != nil {
		out = append(out, "sessions")
	}
	// A source switched off for this project (rag.sources) is not searched.
	return slices.DeleteFunc(out, func(s string) bool { return !h.sourceOn(s) })
}

// sourceOn says the project index's source (code, docs, sessions, memory) is
// on for this workspace: rag.sources, user file then the project's.
func (h *Harness) sourceOn(source string) bool {
	return h.cfg.Workspace == "" || mcpserver.SourceOn(h.cfg.Workspace, source)
}

// leanSearchLine is the root's prompt line naming the verb, "" when no
// source can be searched (Harbor: DUN_CODE_SEARCH=0 and DUN_MEMORY=0).
func (h *Harness) leanSearchLine() string {
	av := h.leanSearchAvail()
	if len(av) == 0 {
		return ""
	}
	what := map[string]string{"code": "code", "docs": "docs", "memory": "notes", "sessions": "past turns"}
	var names []string
	for _, s := range av {
		if s != "docs" || !contains(av, "code") {
			names = append(names, what[s])
		}
	}
	if contains(av, "code") && contains(av, "docs") {
		names[0] = "code and docs"
	}
	return "\nSearch: `dunctl search \"<words>\" [--in " + strings.Join(av, ",") + "] [--path <glob>]` finds " + strings.Join(names, ", ") + "; `read` the hit."
}

func (h *Harness) leanSearchHandler(srv *ctl.Server) {
	srv.Handle("search", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p leanSearchParams
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
		}
		out, err := ch.leanSearch(ctx, p)
		if err != nil {
			return nil, err
		}
		return text(out), nil
	})
}

func (p leanSearchParams) limit() (int, error) {
	n := leanSearchDefault
	switch v := p.Limit.(type) {
	case nil:
	case float64:
		n = int(v)
	case string:
		if strings.TrimSpace(v) != "" {
			i, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return 0, fmt.Errorf("--limit %q is not a number", v)
			}
			n = i
		}
	}
	if n < 1 {
		return 0, errors.New("--limit must be at least 1")
	}
	return min(n, leanSearchMax), nil
}

func (h *Harness) leanSearch(ctx context.Context, p leanSearchParams) (string, error) {
	q := strings.TrimSpace(p.Query)
	if q == "" {
		return "", errors.New(`a query: dunctl search "<words>" [--in code,docs,sessions,memory] [--limit N] [--path <glob>]`)
	}
	limit, err := p.limit()
	if err != nil {
		return "", err
	}
	want := map[string]bool{}
	if strings.TrimSpace(p.In) == "" {
		for _, s := range leanSearchSources {
			want[s] = true
		}
	} else {
		for _, s := range strings.Split(p.In, ",") {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "note" || s == "notes" {
				s = "memory"
			}
			if s == "session" {
				s = "sessions"
			}
			if s == "" {
				continue
			}
			if !contains(leanSearchSources, s) {
				return "", fmt.Errorf("--in %q: one of %s", s, strings.Join(leanSearchSources, ","))
			}
			want[s] = true
		}
	}
	pm, err := newPathMatch(p.Path, h.cfg.Workspace)
	if err != nil {
		return "", err
	}
	explicit := strings.TrimSpace(p.In) != ""
	var parts, notes []string
	for _, src := range leanSearchSources {
		if !want[src] {
			continue
		}
		if !h.sourceOn(src) { // rag.sources: not searched, and said when asked for by name
			if explicit {
				notes = append(notes, src+": off for this project (rag.sources)")
			}
			continue
		}
		var lines []string
		var err error
		switch src {
		case "code", "docs":
			lines, err = h.leanSearchIndex(ctx, src, q, limit, pm)
		case "memory":
			lines, err = h.leanSearchNotes(ctx, q, limit)
		case "sessions":
			lines, err = h.leanSearchSessions(ctx, q, limit)
		}
		switch {
		case errors.Is(err, errSearchOff):
			if explicit {
				notes = append(notes, src+": "+err.Error())
			}
		case err != nil:
			notes = append(notes, src+": "+err.Error())
		case len(lines) > 0:
			parts = append(parts, src+":\n"+strings.Join(lines, "\n"))
		}
	}
	out := strings.Join(parts, "\n")
	if out == "" {
		out = "No hits."
	}
	if len(notes) > 0 {
		out += "\n(" + strings.Join(notes, "; ") + ")"
	}
	if len(out) > leanSearchBytes {
		out = safeCutBytes(out, leanSearchBytes) + "\n… clipped: narrow with --in, --path or --limit"
	}
	return out, nil
}

// errSearchOff: a source this session does not have.
var errSearchOff = errors.New("search is off here")

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func safeCutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 { // not mid-rune
		n--
	}
	return s[:n]
}

// leanSearchIndex is a rag_search of the code or docs index under the
// workspace (the worktree's branch of it, in a linked worktree).
func (h *Harness) leanSearchIndex(ctx context.Context, index, q string, limit int, pm *pathMatch) ([]string, error) {
	l := h.codeLink()
	if l == nil {
		if h.cfg.NoCodeSearch {
			return nil, fmt.Errorf("%w: DUN_CODE_SEARCH=0; use grep through bash", errSearchOff)
		}
		return nil, fmt.Errorf("%w: no dund link or no indexed workspace; use grep through bash", errSearchOff)
	}
	ws := filepath.Clean(h.cfg.Workspace)
	ask := limit
	if pm != nil {
		ask = min(limit*leanSearchFetch, leanSearchPathCap)
	}
	ask = max(ask, limit*ragBoostPool)
	prefix := ws
	if pm != nil && pm.prefix != "" {
		prefix = pm.prefix
	}
	hits, err := h.boostSearch(ctx, l, proto.RagSearch{Project: mcpserver.RaglitProject(ws), Index: index, Query: q, Limit: ask,
		Root: ws, Filter: proto.RagFilter{PathPrefix: "file://" + prefix}}, limit)
	if errors.Is(err, ErrRagDown) {
		l.down()
		return nil, errors.New("dund is not reachable; use grep through bash")
	}
	if err != nil {
		return nil, err
	}
	// Touched files dund may not hold yet: read from disk, ahead of the rest;
	// the index's older hits of those files are dropped.
	var out []string
	skip := map[string]bool{}
	for _, hit := range h.scanFresh(index, q, limit, pm) {
		path := strings.TrimPrefix(hit.Path, "file://")
		skip[path] = true
		out = append(out, searchHitNote(h.displayWS(path), hit, " (not yet indexed)"))
	}
	for _, hit := range hits {
		path := strings.TrimPrefix(hit.Path, "file://")
		if !pm.ok(path) || skip[path] {
			continue
		}
		out = append(out, searchHit(h.displayWS(path), hit))
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// displayWS is path relative to the workspace when under it.
func (h *Harness) displayWS(path string) string {
	if rel, err := filepath.Rel(h.cfg.Workspace, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

// searchHit is "path:12-30 Symbol [0.83]" and up to 3 indented snippet lines.
func searchHit(path string, hit proto.RagHit) string { return searchHitNote(path, hit, "") }

// searchHitNote is searchHit with note after the score.
func searchHitNote(path string, hit proto.RagHit, note string) string {
	where := path
	switch {
	case hit.StartLine > 0 && hit.EndLine > hit.StartLine+1: // end is half-open
		where += fmt.Sprintf(":%d-%d", hit.StartLine, hit.EndLine-1)
	case hit.StartLine > 0:
		where += fmt.Sprintf(":%d", hit.StartLine)
	case hit.Page > 0:
		where += fmt.Sprintf(" p%d", hit.Page)
	}
	if hit.Symbol != "" {
		where += " " + oneLine(hit.Symbol, 80)
	}
	return where + fmt.Sprintf(" [%.2f]", hit.Score) + note + snippet(hit.Text)
}

// snippet is the first leanSearchLines non-blank lines of s, clipped, each
// on its own indented line.
func snippet(s string) string {
	var b strings.Builder
	n := 0
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(strings.ReplaceAll(ln, "\t", " "))
		if ln == "" {
			continue
		}
		b.WriteString("\n    " + oneLine(ln, leanSearchWidth))
		if n++; n == leanSearchLines {
			break
		}
	}
	return b.String()
}

// leanSearchNotes is the notes (and strategies), as `memory search`.
func (h *Harness) leanSearchNotes(ctx context.Context, q string, limit int) ([]string, error) {
	fs := h.leanFinders()
	if len(fs) == 0 {
		return nil, fmt.Errorf("%w: this session keeps no notes", errSearchOff)
	}
	var lines []string
	seen := map[string]bool{}
	for _, f := range fs {
		hits, err := f.Find(ctx, []string{q})
		if err != nil {
			return nil, err
		}
		for _, hit := range hits {
			if seen[hit.DocID] || len(lines) >= limit {
				continue
			}
			seen[hit.DocID] = true
			ref, title, ok := memory.ItemRef(hit.DocID)
			if !ok {
				ref, title = hit.DocID, hit.Title
			}
			lines = append(lines, ref+" — "+oneLine(title, 120))
		}
	}
	return lines, nil
}

// leanSearchSessions is this session's folded history, then the project's
// other sessions' (closed ones too, until pruned): below this session's own.
// A hit names its span file, which read takes.
func (h *Harness) leanSearchSessions(ctx context.Context, q string, limit int) ([]string, error) {
	x := h.sessionIndex()
	if x == nil {
		return nil, fmt.Errorf("%w: no folded history here", errSearchOff)
	}
	hits, err := x.Search(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, hit := range hits {
		out = append(out, fmt.Sprintf("%s %s [%.2f]%s", filepath.Join(x.dir, foldFileName(hit.Key)),
			oneLine(hit.Name, 80), hit.Score, snippet(hit.Snippet)))
	}
	if len(out) >= limit {
		return out, nil
	}
	others, err := x.searchOthers(ctx, q, limit-len(out))
	if err != nil {
		if len(out) > 0 {
			return out, nil // this session's hits stand; the rest is a bonus
		}
		return nil, err
	}
	for _, hit := range others {
		out = append(out, fmt.Sprintf("%s %s (past session) [%.2f]%s", strings.TrimPrefix(hit.Path, "file://"),
			oneLine(hit.Title, 80), hit.Score, snippet(hit.Text)))
	}
	return out, nil
}

// pathMatch is --path: a glob over the workspace-relative path. With no
// "/" it matches the file's name anywhere. prefix is the literal directory
// head, which narrows the index search; nil matches everything.
type pathMatch struct {
	re     *regexp.Regexp
	prefix string
	ws     string
}

func newPathMatch(glob, ws string) (*pathMatch, error) {
	glob = strings.TrimSpace(glob)
	if glob == "" {
		return nil, nil
	}
	glob = strings.TrimPrefix(glob, "./")
	pm := &pathMatch{ws: filepath.Clean(ws)}
	var b strings.Builder
	if !strings.Contains(glob, "/") {
		b.WriteString("(?:.*/)?")
	} else if head := glob[:strings.IndexAny(glob+"*?[", "*?[")]; head != "" {
		pm.prefix = filepath.Join(pm.ws, head[:strings.LastIndex(head+"/", "/")]) // whole directories only
	}
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '*':
			if i+1 < len(glob) && glob[i+1] == '*' {
				i++
				if i+1 < len(glob) && glob[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	re, err := regexp.Compile("^" + b.String() + "$")
	if err != nil {
		return nil, fmt.Errorf("--path %q: %v", glob, err)
	}
	pm.re = re
	return pm, nil
}

// ok: path (absolute) is under the workspace and matches.
func (pm *pathMatch) ok(path string) bool {
	if pm == nil {
		return true
	}
	rel, err := filepath.Rel(pm.ws, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return false
	}
	return pm.re.MatchString(filepath.ToSlash(rel))
}
