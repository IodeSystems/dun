package ragd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// Sources: a project's code, docs, sessions and memory (the notes and
// strategies) can each be switched off (docs/rag.md, "Sources"). The switch
// is config, which dund does not own: dund asks the gate (SetSourceGate),
// by project and index, and the gate says off. Off means Index, Ingest and
// Sync skip that index and Search answers nothing from it; what is on disk
// stays until Drop.

// SetSourceGate installs the question "is this index off for this
// project". nil: nothing is off. It may be called while dund serves.
func (h *Host) SetSourceGate(off func(project, index string) bool) {
	h.mu.Lock()
	h.gate = off
	h.mu.Unlock()
}

// NoteRoot records the directory a project's config is read from (the root
// of an Index call), for a gate that needs it.
func (h *Host) NoteRoot(project, root string) {
	h.mu.Lock()
	h.roots[project] = root
	h.mu.Unlock()
}

// RootOf is the directory last noted for project, "" when none.
func (h *Host) RootOf(project string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.roots[project]
}

// sourceOff says index of project is switched off. The global set and an
// unknown index are never off.
func (h *Host) sourceOff(project, index string) bool {
	h.mu.Lock()
	g := h.gate
	h.mu.Unlock()
	return g != nil && project != "" && project != Global && g(project, index)
}

// errSourceOff is what a write to a switched-off index answers.
func errSourceOff(project, index string) error {
	return fmt.Errorf("rag: the %s source is off for %s (rag.sources in its config); /rag projects switches it on", sourceOfIndex(index), project)
}

func sourceOfIndex(index string) string {
	if index == "memories" || index == "strategies" {
		return "memory"
	}
	return index
}

// sourceIndexes are the indexes of each source.
var sourceIndexes = map[string][]string{
	"code": {"code"}, "docs": {"docs"}, "sessions": {"sessions"}, "memory": {"memories", "strategies"},
}

// sourceBytes is project's size on disk per source, its branches included;
// a source with no bytes is absent.
func (h *Host) sourceBytes(project string) map[string]int64 {
	out := map[string]int64{}
	for src, ixs := range sourceIndexes {
		var n int64
		for _, ix := range ixs {
			n += dirBytes(filepath.Join(h.root, project, ix))
			if src == "code" || src == "docs" {
				bs, _ := filepath.Glob(filepath.Join(h.root, project, branchesDir, "*", ix))
				for _, b := range bs {
					n += dirBytes(b)
				}
			}
		}
		if n > 0 {
			out[src] = n
		}
	}
	return out
}

// Drop deletes project's index from disk, with its worktree branches. It
// refuses while a job is queued or running in it (an ingest in flight would
// be cut off). Nothing else changes: the other indexes and the notes' files
// stay, and the next ingest builds this one again from scratch.
func (h *Host) Drop(q proto.RagDrop) (*proto.RagDropped, error) {
	name, err := Name(q.Project, q.Index)
	if err != nil {
		return nil, err
	}
	if q.Project == "" {
		return nil, errors.New("rag: drop needs a project")
	}
	out := &proto.RagDropped{Project: q.Project, Index: q.Index}
	h.mu.Lock()
	defer h.mu.Unlock()
	var names []string
	for n := range h.stores {
		if p, _, _ := cutProject(n); p == q.Project && indexOf(n) == q.Index {
			names = append(names, n)
		}
	}
	for _, n := range names {
		if h.filling[n] {
			return nil, fmt.Errorf("rag: %s is being embedded; drop it when that is done", n)
		}
		for _, state := range []string{"running", "pending"} {
			if js, err := h.stores[n].Jobs(state, 1); err != nil || len(js) > 0 {
				return nil, fmt.Errorf("rag: %s has jobs queued or running; drop it when they are done", n)
			}
		}
	}
	// Branches first: a branch is open over its parent.
	slices.SortFunc(names, func(a, b string) int {
		return strings.Count(b, "/") - strings.Count(a, "/")
	})
	for _, n := range names {
		st := h.stores[n]
		_ = st.Close()
		delete(h.stores, n)
		delete(h.meterOf, st)
		delete(h.stale, n)
	}
	dirs := []string{filepath.Join(h.root, name)}
	bs, _ := filepath.Glob(filepath.Join(h.root, q.Project, branchesDir, "*", q.Index))
	sort.Strings(bs)
	dirs = append(dirs, bs...)
	for _, d := range dirs {
		if _, err := os.Stat(d); err != nil {
			continue
		}
		out.Bytes += dirBytes(d)
		if err := os.RemoveAll(d); err != nil {
			return nil, fmt.Errorf("rag: drop %s: %w", d, err)
		}
		out.Removed = true
	}
	delete(h.stats.files, q.Project)
	if out.Removed {
		h.logf("dund: rag: dropped %s/%s (%d bytes)", q.Project, q.Index, out.Bytes)
	}
	return out, nil
}
