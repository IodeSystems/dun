package harness

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// A step's child sees its bash writes into the plan's files: (docs/sessions.md
// "Plan hand-off and conductor"). The write tool's writes are its tool
// calls (withTrack); a write through bash (`echo two >> a.txt`) is none, so
// the child stamps the files the plan's steps name (Config.StepFiles, from
// its spawner: every step's files: at the dispatch) before and after each
// bash call, by size, mtime and sha256. A file whose content differs after
// the call is one it changed: its run's Written, and so its report's files
// changed, which the parent's join and crossWrite read.
//
// Around each call, not at the child's start and its report: in a shared
// tree another step's child writes its own files at the same time, and a
// start-to-report window would put that sibling's writes on this child.
// A change between two calls is no one's (the stamp absorbs it). Not
// seen: a background job's writes after its handoff, and a bash write
// outside every step's files:.

// stepWatchMax bounds the files one stamp reads (a bare `*.go` entry walks
// the whole workspace): past it the rest are not watched.
const stepWatchMax = 10000

// fileStamp is one watched file as last seen.
type fileStamp struct {
	size int64
	mod  time.Time
	hash string
}

// stepWatch stamps the files entries name under root.
type stepWatch struct {
	mu      sync.Mutex
	root    string
	entries []string
	seen    map[string]fileStamp // absolute path → stamp
}

// newStepWatch is the watch of entries (files: entries, workspace-relative)
// under root, stamped once now; nil when there are none.
func newStepWatch(root string, entries []string) *stepWatch {
	var es []string
	for _, e := range entries {
		if e = strings.TrimSpace(e); e != "" && !slices.Contains(es, e) {
			es = append(es, e)
		}
	}
	if len(es) == 0 || root == "" {
		return nil
	}
	w := &stepWatch{root: root, entries: es}
	w.stamp()
	return w
}

// files are the files the entries name now, absolute.
func (w *stepWatch) files() []string {
	var out []string
	seen := map[string]bool{}
	add := func(abs string) bool {
		if !seen[abs] {
			seen[abs] = true
			out = append(out, abs)
		}
		return len(out) < stepWatchMax
	}
	for _, e := range w.entries {
		e = filepath.ToSlash(strings.TrimPrefix(e, "./"))
		// The part before the first wildcard is where to look (as
		// scopesOverlap compares a glob).
		base := e
		if i := strings.IndexAny(e, "*?["); i >= 0 {
			base = e[:i]
			if j := strings.LastIndex(base, "/"); j >= 0 {
				base = base[:j+1]
			} else {
				base = ""
			}
		}
		start := filepath.Join(w.root, filepath.FromSlash(base))
		if fi, err := os.Stat(start); err == nil && !fi.IsDir() {
			if rel, err := filepath.Rel(w.root, start); err == nil && inScope(filepath.ToSlash(rel), []string{e}) {
				if !add(start) {
					return out
				}
			}
			continue
		}
		full := false
		_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(w.root, p)
			if err != nil || !inScope(filepath.ToSlash(rel), []string{e}) {
				return nil
			}
			if !add(p) {
				full = true
				return filepath.SkipAll
			}
			return nil
		})
		if full {
			return out
		}
	}
	return out
}

// stamp stamps the files now and returns those whose content changed
// since the last stamp: new, gone, or another sha256. A file whose size
// and mtime are as before is not read again.
func (w *stepWatch) stamp() []string {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	first := w.seen == nil
	next := map[string]fileStamp{}
	var changed []string
	for _, abs := range w.files() {
		fi, err := os.Stat(abs)
		if err != nil {
			continue
		}
		old, had := w.seen[abs]
		st := fileStamp{size: fi.Size(), mod: fi.ModTime()}
		if had && old.size == st.size && old.mod.Equal(st.mod) {
			next[abs] = old
			continue
		}
		st.hash = fileHash(abs)
		next[abs] = st
		if !first && (!had || old.hash != st.hash) {
			changed = append(changed, abs)
		}
	}
	if !first {
		for abs := range w.seen {
			if _, ok := next[abs]; !ok {
				changed = append(changed, abs) // removed
			}
		}
	}
	w.seen = next
	slices.Sort(changed)
	return changed
}
