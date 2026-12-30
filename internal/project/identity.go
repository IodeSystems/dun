package project

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Identity: which project a directory is (Carl 2026-12-09, docs/decisions.md).
//
// A directory is resolved by the first of these keys that applies:
//
//	group:<name>   an explicit assignment of it or an ancestor (Assign)
//	git:<sha>      its repo's root commit, as raglit's project id
//	<source dir>   the directory itself, when it is not a repo with commits
//
// A key names a minted id (registry.Keys; a path is registry.Projects), so a
// moved clone, which keeps its root commit, keeps its state. Two clones of one
// repo share it: the first one dun saw is the id's home, and every other
// checkout writes what is about one directory (switches, paths.json grants,
// session worktrees) to its own overlay, the way a linked worktree always has.
//
// Migration: a key dun has not seen adopts the id the directory already had
// (its path's, from before keys), said once on stderr. A directory whose own
// id holds state never trades it for its repo's silently: it keeps its own
// and says so (relink and group are the ways out).

func gitKey(root string) string    { return "git:" + root }
func groupKey(name string) string  { return "group:" + name }
func isGroupKey(key string) bool   { return strings.HasPrefix(key, "group:") }
func keyName(key string) string    { _, n, _ := strings.Cut(key, ":"); return n }
func shortSHA(sha string) string   { return sha[:min(12, len(sha))] }
func exists(path string) bool      { _, err := os.Stat(path); return err == nil }
func idDir(root, id string) string { return filepath.Join(dunHome(), root, id) }

// resolution is what a directory resolves to under a registry, and what
// Ensure must record for it. It is computed the same way by Resolve, which
// writes nothing, and by Ensure, which saves it.
type resolution struct {
	source, top string // Roots(dir)
	key         string // "group:…", "git:…", or "" (the source path is the key)
	root        string // the repo's root commit, "" when not a repo with commits
	id          string // "" when the directory has no project yet
	home        string // id's home after this resolution
	adopted     bool   // key is new and takes the id the directory had
	pinned      bool   // the directory keeps its own id over its key's
	part        bool   // the group is assigned inside source (a subdirectory, a linked worktree): source's own id is not its
	takeover    string // id's old home, gone, which source replaces
	note        string // what to say once on stderr
}

// groupOf is the group assigned to dir or its nearest assigned ancestor,
// and the directory it is assigned to.
func (reg *registry) groupOf(dir string) (name, at string) {
	for d := dir; ; d = filepath.Dir(d) {
		if g := reg.Groups[d]; g != "" {
			return g, d
		}
		if d == filepath.Dir(d) {
			return "", ""
		}
	}
}

// within reports whether p is dir or below it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// home is the source directory id belongs to: Homes, else (a registry from
// before homes) its one source in Projects, the least when several.
func (reg *registry) home(id string) string {
	if h := reg.Homes[id]; h != "" {
		return h
	}
	best := ""
	for src, got := range reg.Projects {
		if got == id && (best == "" || src < best) {
			best = src
		}
	}
	return best
}

func (reg *registry) resolve(dir string) resolution {
	source, top := Roots(dir)
	r := resolution{source: source, top: top}
	r.root = reg.rootCommit(source)
	if g, at := reg.groupOf(RealPath(dir)); g != "" {
		r.key, r.part = groupKey(g), !within(source, at)
	} else if r.root != "" {
		r.key = gitKey(r.root)
	}
	own := reg.Projects[source]
	if r.part {
		own = "" // a monorepo part's group is its own project, not the repo's
	}
	switch keyed := reg.Keys[r.key]; {
	case r.key == "":
		r.id = own
	case keyed == "":
		// First sight of the key: adopt what the directory had. A new group
		// of a repo's checkout adopts the repo's project.
		r.id = own
		if r.id == "" && isGroupKey(r.key) && !r.part && r.root != "" {
			r.id = reg.Keys[gitKey(r.root)]
		}
		r.adopted = r.id != ""
		if r.adopted {
			r.note = fmt.Sprintf("dun: project %s (%s) is now found by %s, not its path", r.id, source, describeKey(r.key))
		}
	case own != "" && own != keyed && hasState(own):
		if isGroupKey(r.key) {
			r.id = keyed
			r.note = fmt.Sprintf("dun: %s joins group %s (%s); its own state stays under %s, not merged: `dun project list --orphaned` finds it", source, keyName(r.key), keyed, own)
			break
		}
		r.id, r.pinned = own, true
		r.note = fmt.Sprintf("dun: %s is a checkout of %s's repo (root %s) but has state of its own under %s; it keeps %s. "+
			"`dun project group %s <name>` keeps them apart quietly; `dun project relink %s %s` moves it over once %s is empty",
			source, keyed, shortSHA(r.root), own, own, source, own, keyed, keyed)
	default:
		r.id = keyed
	}
	if r.id == "" {
		r.home = source
		return r
	}
	r.home = reg.home(r.id)
	switch {
	case r.home == "":
		r.home = source
	case r.home != source && !exists(r.home) && !exists(OverlayFor(idDir("projects", r.id), source)):
		// The home moved: the checkout that finds the id by its key, with no
		// overlay of its own yet, is where it went.
		r.takeover, r.home = r.home, source
	}
	return r
}

func describeKey(key string) string {
	if isGroupKey(key) {
		return "group " + keyName(key)
	}
	return "its repo's root commit " + shortSHA(keyName(key))
}

// rootCommits caches a source's root commit for the process: rev-list walks
// the whole history, once.
var rootCommits sync.Map

// rootCommit is the first root commit git lists for source's HEAD, "" when
// source is not a repo or has no commits. The registry's Roots cache is used
// when the commit is still in that repo; a repo replaced at the same path is
// asked again.
func (reg *registry) rootCommit(source string) string {
	if v, ok := rootCommits.Load(source); ok {
		return v.(string)
	}
	if !gitCould(source) {
		return "" // git would fail: not asked
	}
	if c := reg.Roots[source]; c != "" && gitOK(source, "cat-file", "-e", c+"^{commit}") {
		rootCommits.Store(source, c)
		return c
	}
	out := GitLine(source, "rev-list", "--max-parents=0", "HEAD")
	c, _, _ := strings.Cut(out, "\n")
	if c != "" {
		rootCommits.Store(source, c)
	}
	return c
}

// hasState reports whether any of id's stores holds a file: a regular file,
// not an empty directory or a worktree's mount symlink. The rag index is
// left out: it is rebuilt from the notes.
func hasState(id string) bool {
	for _, d := range Stores(id)[:4] {
		if filesUnder(d) {
			return true
		}
	}
	return false
}

func filesUnder(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// Stores are the directories under $DUN_HOME named after a project id, the
// state a relink moves: project state (settings, switches, worktrees,
// overlays), sessions, memory notes, strategies (internal/memory), and
// dund's rag indexes of the id (memories, strategies). The first four are
// the state; the index is rebuilt from it.
func Stores(id string) []string {
	return []string{idDir("projects", id), idDir("sessions", id), idDir("memory", id), idDir("strategies", id), filepath.Join(dunHome(), "dund", "rag", id)}
}

// said is the in-process fast path: within one process a note is said once.
// Notes that must survive the process — the pinned-clone note — are marked in
// the registry (registry.Said) before they reach here.
var said sync.Map

func sayOnce(note string) {
	if note == "" {
		return
	}
	if _, dup := said.LoadOrStore(note, true); !dup {
		log.Print(note)
	}
}
