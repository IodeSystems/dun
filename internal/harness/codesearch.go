package harness

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// Code and docs search through dund (docs/rag.md, "Session code and doc
// search"; USER 2026-11-09).
//
// dund's code and docs indexes of the project hold the workspace's files
// (rag_index). The session keeps them in step and searches them:
//
//   - index: rag_index for the workspace when the session starts and again
//     when each turn ends, in the background (codeLink.reindex). rag_index is
//     incremental: a file the index holds with the same bytes is not read
//     again. This is the interim trigger, until raglit watches the tree
//     itself: reindex is the one seam a raglit watcher replaces.
//   - search: the `search` tool (raglit's, with /rag on, is docs_search) and
//     the proactive search (codeFinder), each a rag_search of
//     both indexes, under the workspace's path, with the workspace as its
//     root: in a linked worktree dund searches the worktree's branch of
//     each index, over the main checkout's (docs/rag.md, "Worktrees").
//
// On by default, with no /rag on; DUN_CODE_SEARCH=0 turns it off (the
// Harbor adapter does). dund down: the session says once that search is
// degraded, and the model has what a session without it has (exec with
// grep, poly-lsp-mcp's node_query).

// codeLink is a session's way to the code and docs indexes. One per root
// harness; a child uses its parent's.
type codeLink struct {
	link   RagLink
	notice func(string)           // says, once per outage, that search is degraded
	settle func(map[string]int64) // dund holds these files' bytes (mtime ns by path)

	mu      sync.Mutex
	running bool // an index call is in flight
	again   string
	againP  []string // the touched files of the folded run
	said    bool
	meta    map[string]codeHitMeta // per DocID, from the latest proactive searches
}

type codeHitMeta struct {
	meta    hitMeta
	meaning bool
	index   string // "<project>/code" or "<project>/docs"
	group   string
}

func newCodeLink(link RagLink, notice func(string)) *codeLink {
	return &codeLink{link: link, notice: notice, meta: map[string]codeHitMeta{}}
}

// codeIndexTimeout bounds one rag_index: dund walks the root and reads each
// file's bytes to compare them; the ingest itself is queued.
const codeIndexTimeout = 2 * time.Minute

// reindex sends rag_index for root in the background. A call while one is
// in flight is folded into one more run when it ends (the newest root), so
// turn ends that come quickly cost one walk, not a queue of them.
//
// The seam for raglit's tree watcher: when raglit watches a root, the
// session start sends one rag_index (or a watch request) and the turn-end
// call goes.
//
// first are the session's touched files, written first (touchedFirst): they
// go to dund as their own small rag_index (Paths) before the walk, so their
// jobs are queued ahead of the walk's.
func (l *codeLink) reindex(root string, first []string) {
	if l == nil || root == "" {
		return
	}
	l.mu.Lock()
	if l.running {
		l.again, l.againP = root, first
		l.mu.Unlock()
		return
	}
	l.running = true
	l.mu.Unlock()
	go func() {
		for {
			l.indexFirst(root, first)
			l.indexOnce(root, first)
			l.mu.Lock()
			next, nextP := l.again, l.againP
			l.again, l.againP = "", nil
			if next == "" {
				l.running = false
				l.mu.Unlock()
				return
			}
			l.mu.Unlock()
			root, first = next, nextP
		}
	}()
}

// indexFirst queues the touched files alone, a small job ahead of the bulk
// walk. A failure is the walk's to report: it follows at once.
func (l *codeLink) indexFirst(root string, first []string) {
	if len(first) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), codeIndexTimeout)
	defer cancel()
	mt := mtimes(first)
	r, err := l.link.Index(ctx, proto.RagIndex{Project: mcpserver.RaglitProject(root), Root: root, Paths: first})
	switch {
	case err != nil && !errors.Is(err, ErrRagDown):
		log.Printf("dun: code search: index touched files of %s: %v", root, err)
	case err == nil:
		l.settleIf(r, mt)
	}
}

// mtimes is the modified time, in ns, of each file that can be read.
func mtimes(files []string) map[string]int64 {
	out := make(map[string]int64, len(files))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			out[f] = fi.ModTime().UnixNano()
		}
	}
	return out
}

// settleIf records mt as in the index when r queued, failed and deferred
// nothing: every file the call looked at was current. (Files a call queued
// stay unsettled until a later call finds them current.)
func (l *codeLink) settleIf(r *proto.RagIndexed, mt map[string]int64) {
	if l.settle != nil && r != nil && r.Queued == 0 && r.Failed == 0 && r.Deferred == 0 {
		l.settle(mt)
	}
}

func (l *codeLink) indexOnce(root string, first []string) {
	mt := mtimes(first)
	ctx, cancel := context.WithTimeout(context.Background(), codeIndexTimeout)
	defer cancel()
	r, err := l.link.Index(ctx, proto.RagIndex{Project: mcpserver.RaglitProject(root), Root: root})
	switch {
	case errors.Is(err, ErrRagDown):
		l.down()
	case err != nil:
		log.Printf("dun: code search: index %s: %v", root, err)
	default:
		l.up()
		l.settleIf(r, mt)
		if r.Queued > 0 || r.Removed > 0 {
			log.Printf("dun: code search: %s: %d files queued, %d removed, %d current", root, r.Queued, r.Removed, r.Current)
		}
	}
}

// codeDegraded is what the session says once when dund cannot be reached.
const codeDegraded = "code search: dund is not reachable — search of this project's code and docs is degraded: " +
	"find code with exec (grep) or node_query instead; it comes back when dund does"

func (l *codeLink) down() {
	l.mu.Lock()
	say := !l.said
	l.said = true
	l.mu.Unlock()
	if say {
		log.Printf("dun: %s", codeDegraded)
		if l.notice != nil {
			l.notice(codeDegraded)
		}
	}
}

func (l *codeLink) up() {
	l.mu.Lock()
	l.said = false
	l.mu.Unlock()
}

// codeHit is one fragment of a code or docs search.
type codeHit struct {
	index   string // "code" or "docs"
	path    string // absolute
	start   int    // 1-based; 0: no span (a window of text)
	end     int    // the last line, inclusive
	symbol  string
	text    string
	score   float64
	sim     *float64
	matched int
	terms   int
	meaning bool // its index searched by meaning
}

// codeLink is the harness's link to the code and docs indexes: nil without
// a RagLink, with DUN_CODE_SEARCH=0 (NoCodeSearch), with no workspace
// (--no-dir), or in the home directory or / (too much to index unasked). A
// child shares its parent's.
func (h *Harness) codeLink() *codeLink {
	h.codeLinkOnce.Do(func() {
		if p := h.cfg.Parent; p != nil {
			h.codeLinkV = p.codeLink()
			return
		}
		if h.cfg.Rag == nil || h.cfg.NoCodeSearch || h.cfg.NoDir || !codeSearchRoot(h.cfg.Workspace) ||
			!h.sourceOn("code") && !h.sourceOn("docs") { // both switched off: nothing to index or search
			return
		}
		h.codeLinkV = newCodeLink(h.cfg.Rag, h.cfg.OnNotify)
		h.codeLinkV.settle = h.ragRoot().touched.settle
	})
	return h.codeLinkV
}

// codeSearchRoot: a workspace that is indexed without asking. Not the home
// directory or the file system's root.
func codeSearchRoot(ws string) bool {
	if ws == "" || !filepath.IsAbs(ws) {
		return false
	}
	ws = filepath.Clean(ws)
	if ws == string(filepath.Separator) {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == ws {
		return false
	}
	return true
}

// codeReindex is the trigger: at session start and at each turn end of a
// root session (a child's turns end inside its parent's). The root guard's
// count runs off the caller's goroutine, once per session (codeIndexRoot).
func (h *Harness) codeReindex() {
	if h.isChild() {
		return
	}
	if l := h.codeLink(); l != nil {
		go func() {
			if root := h.codeIndexRoot(); root != "" {
				l.reindex(root, h.touchedFirst(root))
			}
		}()
	}
}

// codeIndexRoot is the root rag_index takes: the workspace, or "" when the
// root guard (rootguard.go) finds it too big — 3 or more repositories, or
// over 50,000 files — which is then not indexed wholesale, said once in the
// log. Such a workspace is no repository dund could take instead: one
// inside a repository is too big by its own files, and the repository
// holds them.
func (h *Harness) codeIndexRoot() string {
	h.codeRootOnce.Do(func() {
		ws := filepath.Clean(h.cfg.Workspace)
		scan := scanRootCached(ws)
		if !scan.TooBig() {
			h.codeRootV = ws
			return
		}
		log.Printf("dun: code search: %s holds %s: not indexed (dun's root guard; took %s)", ws, scanSummary(scan), scan.Took.Round(time.Millisecond))
	})
	return h.codeRootV
}

// codeSearchLimit is the hits a search tool call returns by default.
const codeSearchLimit = 8

type searchArgs struct {
	Query string `json:"query"`
	Path  string `json:"path"`
	Limit int    `json:"limit"`
}

// codeSnippetLines is how much of a hit's text a search result shows.
const codeSnippetLines = 6

// The proactive search's groups of a code and a docs hit.
const (
	groupCode = "code"
	groupDocs = "workspace-docs"
)

// codeFinder is the proactive search's finder over the code and docs
// indexes: a hit is a fragment, named by its file and lines.
type codeFinder struct {
	l    *codeLink
	root func() string
}

// codeFindLimit is the hits asked of the two indexes per pass.
const codeFindLimit = 8
