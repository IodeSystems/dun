package project

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iodesystems/dun/internal/fsutil"
)

// Relink: give an orphaned project's state back to a directory, or rename it
// to another id.
//
// To a directory, nothing moves: the registry maps the directory's key and
// path to the old id, in one atomic write. To an id, each store (Stores) is
// renamed in turn, under the registry lock, with a journal ($DUN_HOME/
// relink.json) written first and removed last. A crash between leaves the
// journal; the next dun to take the lock (any Ensure, any relink) finishes it:
// every step skips what is already done.
//
// Either way a target that already holds state is refused: two states are
// never merged. dund must be down (the caller checks): it holds the rag
// indexes of an id open.

// RelinkResult says what a relink did.
type RelinkResult struct {
	From, To string // ids
	Dir      string // the directory the id now resolves from, to a directory
	Dropped  string // the target's empty id, given up for From
	Moved    []string
}

type journal struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func journalFile() string { return filepath.Join(dunHome(), "relink.json") }

// idOf is the id s names: a registered id or one with a state directory,
// else the id of the path s, registered even though it is gone.
func (reg *registry) idOf(s string) string {
	if reg.registered(s) || (Slug(s) == s && exists(idDir("projects", s))) {
		return s
	}
	if id := reg.Projects[RealPath(s)]; id != "" {
		return id
	}
	abs, _ := filepath.Abs(s)
	return reg.Projects[filepath.Clean(abs)]
}

// Relink moves project old's state to target. old is an id or the path it
// was registered for. target is an existing directory, which then resolves
// to old's id, or an id, which old's stores are renamed to.
func Relink(old, target string) (*RelinkResult, error) {
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		return relinkDir(old, target)
	}
	if Slug(target) != target {
		return nil, fmt.Errorf("dun: %s is neither a directory nor a project id", target)
	}
	return relinkID(old, target)
}

func relinkDir(old, dir string) (*RelinkResult, error) {
	res := &RelinkResult{}
	err := update(func(reg *registry) error {
		from := reg.idOf(old)
		if from == "" {
			return fmt.Errorf("dun: no project %q: not an id nor a registered path (dun project list --orphaned)", old)
		}
		r := reg.resolve(dir)
		res.From, res.To, res.Dir = from, from, r.source
		switch {
		case r.id == from:
			return fmt.Errorf("dun: %s is already project %s", r.source, from)
		case r.id != "" && hasState(r.id):
			return fmt.Errorf("dun: %s is project %s, which holds state of its own; two states are not merged. "+
				"`dun project forget %s` first (its files stay on disk), then relink", r.source, r.id, r.id)
		case r.id != "":
			reg.drop(r.id)
			res.Dropped = r.id
		}
		maps.DeleteFunc(reg.Projects, func(src, id string) bool { return id == from && !exists(src) })
		reg.Projects[r.source] = from
		if r.key != "" {
			reg.Keys[r.key] = from
		}
		if r.root != "" {
			reg.Roots[r.source] = r.root
		}
		reg.Homes[from] = r.source
		return nil
	})
	if err != nil {
		return nil, err
	}
	if res.Dropped != "" {
		for _, d := range Stores(res.Dropped) {
			_ = os.RemoveAll(d) // no file in it: hasState said so
		}
	}
	repairWorktrees(res.Dir, worktreesIn(filepath.Join(idDir("projects", res.From), "worktrees")))
	return res, nil
}

func relinkID(old, to string) (*RelinkResult, error) {
	res := &RelinkResult{To: to}
	err := update(func(reg *registry) error {
		from := reg.idOf(old)
		switch {
		case from == "":
			return fmt.Errorf("dun: no project %q: not an id nor a registered path (dun project list --orphaned)", old)
		case from == to:
			return fmt.Errorf("dun: %s is already project %s", old, to)
		case hasState(to):
			return fmt.Errorf("dun: project %s holds state of its own; two states are not merged", to)
		}
		res.From = from
		j := journal{From: from, To: to}
		b, _ := json.Marshal(j)
		if err := os.WriteFile(journalFile(), b, 0o600); err != nil {
			return err
		}
		moved, err := j.apply(reg)
		res.Moved = moved
		return err
	})
	if err != nil {
		return nil, err
	}
	_ = os.Remove(journalFile())
	repairWorktrees("", movedWorktrees(to))
	rewriteSessionWorktreePaths(res.From, to)
	return res, nil
}

// rewriteSessionWorktreePaths fixes the meta sidecars of the sessions an
// id relink moved: a worktreePath under dunHome()/projects/<from>/ now
// lives under dunHome()/projects/<to>/, the worktrees having moved with
// the rename. Everything else in the meta is left as it was. The prefix is
// exact, so a legacy in-repo worktree (<repo>/.dun/worktrees/) is never
// rewritten. A meta that cannot be read, parsed or written is reported,
// never fatal: the relink itself succeeded.
func rewriteSessionWorktreePaths(from, to string) {
	oldPrefix := filepath.Join(dunHome(), "projects", from) + string(filepath.Separator)
	newPrefix := filepath.Join(dunHome(), "projects", to) + string(filepath.Separator)
	metas, _ := filepath.Glob(filepath.Join(idDir("sessions", to), "*.meta.json"))
	for _, m := range metas {
		b, err := os.ReadFile(m)
		if err != nil {
			log.Printf("dun: relink: %s: %v", m, err)
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b, &fields); err != nil {
			log.Printf("dun: relink: %s: %v", m, err)
			continue
		}
		raw, ok := fields["worktreePath"]
		if !ok {
			continue
		}
		var p string
		if err := json.Unmarshal(raw, &p); err != nil || !strings.HasPrefix(p, oldPrefix) {
			continue // not this relink's to rewrite
		}
		raw, err = json.Marshal(newPrefix + strings.TrimPrefix(p, oldPrefix))
		if err != nil {
			log.Printf("dun: relink: %s: %v", m, err)
			continue
		}
		fields["worktreePath"] = raw
		out, err := json.Marshal(fields)
		if err != nil {
			log.Printf("dun: relink: %s: %v", m, err)
			continue
		}
		if err := fsutil.WriteAtomic(m, out, 0o600); err != nil {
			log.Printf("dun: relink: %s: %v", m, err)
		}
	}
}

// apply renames j.From's stores to j.To's and remaps the registry in reg,
// which the caller saves. Each step is skipped when done, so a journal left
// by a crash is applied again from the start.
func (j journal) apply(reg *registry) (moved []string, err error) {
	from, to := Stores(j.From), Stores(j.To)
	for i := range from {
		if !exists(from[i]) {
			continue
		}
		if exists(to[i]) {
			if filesUnder(to[i]) {
				return moved, fmt.Errorf("dun: relink %s → %s: %s and %s both hold files; resolve by hand, then remove %s", j.From, j.To, from[i], to[i], journalFile())
			}
			if err := os.RemoveAll(to[i]); err != nil {
				return moved, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(to[i]), 0o700); err != nil {
			return moved, err
		}
		if err := os.Rename(from[i], to[i]); err != nil {
			return moved, fmt.Errorf("dun: relink: %w", err)
		}
		moved = append(moved, to[i])
	}
	for _, m := range []map[string]string{reg.Projects, reg.Keys} {
		for k, v := range m {
			if v == j.From {
				m[k] = j.To
			}
		}
	}
	if h := reg.Homes[j.From]; h != "" {
		if reg.Homes[j.To] == "" {
			reg.Homes[j.To] = h
		}
		delete(reg.Homes, j.From)
	}
	return moved, nil
}

// finishRelink applies a journal a crash left, under the registry lock.
func finishRelink(reg *registry) error {
	b, err := os.ReadFile(journalFile())
	if os.IsNotExist(err) {
		return nil
	}
	var j journal
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	if err == nil && (j.From == "" || j.To == "") {
		err = fmt.Errorf("names no ids")
	}
	if err != nil {
		return fmt.Errorf("dun: %s: %v", journalFile(), err)
	}
	if _, err := j.apply(reg); err != nil {
		return err
	}
	if err := saveRegistry(reg); err != nil {
		return err
	}
	log.Printf("dun: finished an interrupted relink of %s to %s", j.From, j.To)
	_ = os.Remove(journalFile())
	repairWorktrees("", movedWorktrees(j.To))
	rewriteSessionWorktreePaths(j.From, j.To)
	return nil
}

// movedWorktrees are id's session worktrees, its home's and every clone's.
func movedWorktrees(id string) []string {
	wts := worktreesIn(filepath.Join(idDir("projects", id), "worktrees"))
	overlays, _ := filepath.Glob(filepath.Join(idDir("projects", id), "overlays", "*", "worktrees"))
	for _, o := range overlays {
		wts = append(wts, worktreesIn(o)...)
	}
	return wts
}

// Orphan is a project whose state no directory resolves to.
type Orphan struct {
	ID     string
	Source string // where it was, "" when no registry entry names it
	Why    string
}

// Orphans are the registered projects none of whose paths exist, and the
// state directories no registry entry names. It creates nothing.
func Orphans() ([]Orphan, error) {
	reg, err := readRegistry()
	if err != nil {
		return nil, err
	}
	var out []Orphan
	live := map[string]bool{}
	for src, id := range reg.Projects {
		if exists(src) {
			live[id] = true
		}
	}
	seen := map[string]bool{}
	for _, id := range reg.Projects {
		if live[id] || seen[id] {
			continue
		}
		seen[id] = true
		o := Orphan{ID: id, Source: reg.home(id), Why: "path gone"}
		for k, v := range reg.Keys {
			if v == id && !isGroupKey(k) {
				o.Why = "path gone; a clone of its repo (root " + shortSHA(keyName(k)) + ") takes it up by itself"
			}
		}
		out = append(out, o)
	}
	dirs, _ := os.ReadDir(projectsRoot())
	for _, d := range dirs {
		if id := d.Name(); d.IsDir() && !reg.registered(id) && hasState(id) {
			out = append(out, Orphan{ID: id, Why: "not in the registry"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
