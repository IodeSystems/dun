// Package project is where dun keeps what it knows about a directory: the
// project registry and each project's state directory under $DUN_HOME.
package project

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/iodesystems/dun/internal/dunhome"
	"github.com/iodesystems/dun/internal/fsutil"
)

// Per-project state, kept OUT of the repository.
//
// dun used to keep what it knows about a repo inside it: .dun/dun.local.json,
// .dun/agents_read, .dun/worktrees/. That asked every repo dun touched for a
// .gitignore entry, and dun cannot ask that of anyone — a repo is not dun's to
// change. So nothing dun writes goes into a repo. All of it lives in DUN_HOME:
//
//	$DUN_HOME/projects.json                  registry: keys and source dirs → id
//	$DUN_HOME/projects/<id>/dun.json         optional, written by a human
//	$DUN_HOME/projects/<id>/dun.local.json   machine state dun writes (/rag auto)
//	$DUN_HOME/projects/<id>/worktrees/       session worktrees + mount symlinks
//	$DUN_HOME/projects/<id>/overlays/<dir>/  one linked worktree's own state
//
// The id is MINTED the first time dun sees a directory (its name, slugged, plus
// six random hex digits) and stored in the registry. It is not derived from the
// path: a path hash cannot be read by a human, and a bare name collides between
// two checkouts of one repo. Which id a directory has is found by its group,
// its repo's root commit, then its path (identity.go).
//
// A git worktree — dun's own, `git worktree add`, Claude Code's — maps to its
// SOURCE repo's id, found through `git rev-parse --git-common-dir`, so it sees
// the project's state. What dun writes for that worktree directory goes to an
// overlay beside it, which wins over the project's on read.
//
// A repo's committed dun.json, .dun/dun.json and .dun/skills/ are still READ;
// see serverConfigPaths for the order.

// Files dun reads in a repo and in a project's state directory; see
// internal/mcpserver/config.go for the layers.
const (
	// ProjectServersFile is committed and describes the project.
	ProjectServersFile = "dun.json"
	// LocalServersFile is machine state: never committed, written 0600.
	LocalServersFile = "dun.local.json"
	// DunDir is the directory in a repo where a project MAY commit dun.json
	// and skills/. dun reads it and never creates it.
	DunDir = ".dun"
)

// Project is the state location for one directory.
type Project struct {
	ID     string
	Source string // the id's home: the checkout its state is about, a repo's main worktree or a plain dir
	Dir    string // the directory asked about: its git toplevel, or itself
	Repo   string // Dir's main worktree: Source, or another clone of the same repo
	// StateDir is $DUN_HOME/projects/<id>.
	StateDir string
	// OverlayDir is the state of Dir alone, when Dir is not Source (a linked
	// worktree, another clone); "" when Dir is Source.
	OverlayDir string
}

// WriteDir is where state about Dir goes: its overlay when it has one.
func (p *Project) WriteDir() string {
	if p.OverlayDir != "" {
		return p.OverlayDir
	}
	return p.StateDir
}

// WorktreesDir is where dun puts this project's session worktrees, and the
// mount symlinks beside them that make a go.mod "replace => ../x" resolve.
// It is per clone: a worktree belongs to one clone's .git, and its mount
// links point at that clone's siblings.
func (p *Project) WorktreesDir() string {
	if p.Repo == "" || p.Repo == p.Source {
		return filepath.Join(p.StateDir, "worktrees")
	}
	return filepath.Join(OverlayFor(p.StateDir, p.Repo), "worktrees")
}

func projectsRoot() string { return filepath.Join(dunHome(), "projects") }

func registryFile() string { return filepath.Join(dunHome(), "projects.json") }

// dunHome is $DUN_HOME, else ~/.dun (harness.DunHome).
func dunHome() string { return filepath.Clean(dunhome.Dir()) }

// registry is the on-disk shape of projects.json.
type registry struct {
	Projects map[string]string `json:"projects"`         // absolute source dir → id
	Keys     map[string]string `json:"keys,omitempty"`   // "git:<root commit>" or "group:<name>" → id
	Homes    map[string]string `json:"homes,omitempty"`  // id → its home source dir
	Groups   map[string]string `json:"groups,omitempty"` // absolute dir → group name
	Roots    map[string]string `json:"roots,omitempty"`  // source dir → root commit, a cache
	Said     map[string]bool   `json:"said,omitempty"`   // a resolution's note, by its text: said to the user once per registry, not once per process
}

// Roots finds what dir belongs to: source is the directory the id is
// registered for, top is dir's own root. A linked worktree has top != source.
func Roots(dir string) (source, top string) {
	abs := RealPath(dir)
	key := rootsKey(abs)
	if e, ok := rootsCache.Load(key); ok && e.(rootsEntry).valid(abs) {
		e := e.(rootsEntry)
		return e.source, e.top
	}
	if !gitCould(abs) {
		return abs, abs // git would fail: not asked (gitCould)
	}
	t := GitLine(abs, "rev-parse", "--show-toplevel")
	if t == "" {
		return abs, abs // not a repo: the directory is the project (not cached: a git init would change it)
	}
	top = RealPath(t)
	source = top
	if common := GitLine(top, "rev-parse", "--git-common-dir"); common != "" {
		if !filepath.IsAbs(common) {
			common = filepath.Join(top, common)
		}
		common = RealPath(common)
		// <main>/.git is the ordinary case. Anything else (a bare repo, a
		// submodule's .git/modules/x) has no main worktree to name, so the
		// toplevel stands for itself.
		if filepath.Base(common) == ".git" {
			source = filepath.Dir(common)
		}
	}
	if fi, err := os.Stat(filepath.Join(top, ".git")); err == nil {
		rootsCache.Store(key, rootsEntry{source: source, top: top, git: fi})
	}
	return source, top
}

// gitRuns counts GitLine's and gitOK's runs of git, for tests.
var gitRuns atomic.Int64

// gitCould reports whether git could find a repository from dir: dir is
// a directory, and it or a parent has a .git, or a HEAD (a bare repo, a
// git dir), or GIT_DIR or GIT_WORK_TREE is set. false means git would
// fail, so Roots and rootCommit do not ask it. dund's plan listing
// resolves every session's workspace on every read; a removed worktree
// or a plain directory cost two forks of git each (Carl 2026-12-30: an
// ask link slow on a busy box). The walk is a few stats, not cached, so
// a git init is seen at once.
func gitCould(dir string) bool {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return false
	}
	if os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return true
	}
	for d := dir; ; d = filepath.Dir(d) {
		for _, n := range []string{".git", "HEAD"} {
			if _, err := os.Lstat(filepath.Join(d, n)); err == nil {
				return true
			}
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

// rootsCache keeps Roots' answers for a process. An engine's start asked
// git the same two questions about one directory 40 times over (81 of its
// 93 git runs, about half its start, 2026-12-11: docs/notes/test-times.md).
// An entry is used only while what git read to answer is as it was
// (rootsEntry.valid), so a git init, a nested repo or a moved worktree is
// seen at once; a directory that is not a repo is never kept.
var rootsCache sync.Map // rootsKey → rootsEntry

type rootsEntry struct {
	source, top string
	git         os.FileInfo // top/.git when answered
}

// rootsKey is abs with the environment that steers git's discovery.
func rootsKey(abs string) string {
	k := abs
	for _, v := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM"} {
		k += "\x00" + os.Getenv(v)
	}
	return k
}

// valid says git would answer the same for abs: no .git has appeared
// between abs and top (git takes the nearest), and top/.git is the same
// directory, or the same unchanged file (a linked worktree's, naming its
// gitdir).
func (e rootsEntry) valid(abs string) bool {
	if abs != e.top && !strings.HasPrefix(abs, e.top+string(filepath.Separator)) {
		return false
	}
	for d := abs; d != e.top; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return false
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
	fi, err := os.Stat(filepath.Join(e.top, ".git"))
	if err != nil || !os.SameFile(fi, e.git) || fi.IsDir() != e.git.IsDir() {
		return false
	}
	return fi.IsDir() || (fi.ModTime().Equal(e.git.ModTime()) && fi.Size() == e.git.Size())
}

// RealPath is the absolute, symlink-resolved form of p, or the absolute form
// when it cannot be resolved. One directory must have one key: on macOS the
// temp dir is reached both as /var/… and /private/var/….
func RealPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return filepath.Clean(abs)
}

// OverlayFor is the state directory of top, a linked worktree of the
// project whose state is stateDir.
func OverlayFor(stateDir, top string) string {
	sum := sha256.Sum256([]byte(top))
	return filepath.Join(stateDir, "overlays", Slug(filepath.Base(top))+"-"+hex.EncodeToString(sum[:4]))
}

func newProject(r resolution) *Project {
	p := &Project{ID: r.id, Source: r.home, Dir: r.top, Repo: r.source, StateDir: filepath.Join(projectsRoot(), r.id)}
	if r.top != r.home {
		p.OverlayDir = OverlayFor(p.StateDir, r.top)
	}
	return p
}

// Resolve is the project dir belongs to, or nil when dun has never seen
// it. It creates nothing: reading config must not be what registers a
// directory.
func Resolve(dir string) *Project {
	reg, err := readRegistry()
	if err != nil {
		return nil
	}
	r := reg.resolve(dir)
	if r.id == "" {
		return nil
	}
	return newProject(r)
}

// Ensure is Resolve that registers dir on first sight: it mints
// the id, creates the state directory (and dir's overlay, when dir is not
// the id's home), and imports state an older dun left in the repo.
func Ensure(dir string) (*Project, error) {
	r, minted, err := register(dir)
	if err != nil {
		return nil, err
	}
	p := newProject(r)
	if err := os.MkdirAll(p.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("dun: create %s: %w", p.StateDir, err)
	}
	if minted {
		importLegacyState(r.source, p.StateDir)
	}
	if r.takeover != "" {
		repairWorktrees(r.source, worktreesIn(filepath.Join(p.StateDir, "worktrees")))
	}
	if p.OverlayDir != "" {
		if _, err := os.Stat(p.OverlayDir); os.IsNotExist(err) {
			if err := os.MkdirAll(p.OverlayDir, 0o700); err != nil {
				return nil, fmt.Errorf("dun: create %s: %w", p.OverlayDir, err)
			}
			importLegacyState(r.top, p.OverlayDir)
		}
	}
	return p, nil
}

// register resolves dir and saves what it resolved to, minting an id when
// it has none. The registry is read and written under an exclusive lock: two
// dun processes started in two new repos at once would otherwise each write a
// registry missing the other's entry, and a lost entry is a project whose
// worktrees and settings are silently orphaned on the next start.
func register(dir string) (r resolution, minted bool, err error) {
	unlock, err := lockedRegistry()
	if err != nil {
		return r, false, err
	}
	defer unlock()
	reg, err := readRegistry()
	if err != nil {
		return r, false, err
	}
	if err := finishRelink(reg); err != nil {
		sayOnce(err.Error()) // dun still starts; the relink waits for a hand
		if reg, err = readRegistry(); err != nil {
			return r, false, err
		}
	}
	r = reg.resolve(dir)
	if r.id == "" {
		name := filepath.Base(r.source)
		if isGroupKey(r.key) {
			name = keyName(r.key)
		}
		if r.id, err = mintID(reg, name); err != nil {
			return r, false, err
		}
		minted = true
	}
	// The resolution's note is said once per registry, not once per process:
	// mark it here, under the lock this function holds, so the mark rides the
	// save below — or forces one, record not counting it as a change. A note
	// an older dun said through the process-local map is said once more after
	// the upgrade: that is the one-time cost of persisting the mark.
	sayNote := r.note != "" && !reg.Said[r.note]
	if sayNote {
		if reg.Said == nil {
			reg.Said = map[string]bool{}
		}
		reg.Said[r.note] = true
	}
	if r.record(reg) || sayNote {
		if err := saveRegistry(reg); err != nil {
			return r, false, err
		}
	}
	if sayNote {
		sayOnce(r.note)
	}
	if r.takeover != "" {
		sayOnce(fmt.Sprintf("dun: %s is gone; %s is now project %s's home", r.takeover, r.source, r.id))
	}
	return r, minted, nil
}

// record writes r into reg and reports whether anything changed.
func (r *resolution) record(reg *registry) bool {
	before := string(mustJSON(reg))
	if !r.pinned {
		if !r.part {
			reg.Projects[r.source] = r.id
		}
		if r.key != "" {
			reg.Keys[r.key] = r.id
		}
	}
	if r.root != "" {
		reg.Roots[r.source] = r.root
	}
	reg.Homes[r.id] = r.home
	if r.takeover != "" && reg.Projects[r.takeover] == r.id {
		delete(reg.Projects, r.takeover)
	}
	return string(mustJSON(reg)) != before
}

func mintID(reg *registry, name string) (string, error) {
	for range 10 {
		cand := Slug(name) + "-" + randomHex(3)
		if _, err := os.Stat(filepath.Join(projectsRoot(), cand)); os.IsNotExist(err) && !idTaken(reg, cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("dun: could not mint a project id for %s", name)
}

func saveRegistry(reg *registry) error {
	return fsutil.WriteAtomic(registryFile(), mustJSON(reg), 0o600)
}

func idTaken(reg *registry, id string) bool {
	for _, v := range reg.Projects {
		if v == id {
			return true
		}
	}
	return false
}

// Entry is one registry row: an id and the source directory it is
// registered for.
type Entry struct {
	ID     string
	Source string
}

// SessionDir is where a project's session transcripts live:
// $DUN_HOME/sessions/<id>. It reads the registry and creates nothing.
func SessionDir(id string) string {
	return filepath.Join(dunHome(), "sessions", id)
}

// List is every registry entry, sorted by id then source; an id two clones
// share has a row for each. It reads the registry and creates nothing.
func List() ([]Entry, error) {
	reg, err := readRegistry()
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(reg.Projects))
	for source, id := range reg.Projects {
		entries = append(entries, Entry{ID: id, Source: source})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ID != entries[j].ID {
			return entries[i].ID < entries[j].ID
		}
		return entries[i].Source < entries[j].Source
	})
	return entries, nil
}

// Find is id's entry, its home as the source, or nil when no such id is
// registered.
func Find(id string) *Entry {
	reg, err := readRegistry()
	if err != nil || !reg.registered(id) {
		return nil
	}
	return &Entry{ID: id, Source: reg.home(id)}
}

// registered reports whether any source or key names id.
func (reg *registry) registered(id string) bool {
	return id != "" && (idTaken(reg, id) || slices.Contains(slices.Collect(maps.Values(reg.Keys)), id))
}

// drop removes every registry mention of id.
func (reg *registry) drop(id string) {
	maps.DeleteFunc(reg.Projects, func(_, v string) bool { return v == id })
	maps.DeleteFunc(reg.Keys, func(_, v string) bool { return v == id })
	delete(reg.Homes, id)
}

// Forget removes id's registry entries: its sources and its keys. The
// project's state directory — sessions, memory, worktrees — is left in
// place: the id is what files are named after, and deleting it would make
// them unfindable. It is an error when no such id exists.
func Forget(id string) error {
	if id == "" {
		return fmt.Errorf("dun: a project id is required")
	}
	return update(func(reg *registry) error {
		if !reg.registered(id) {
			return fmt.Errorf("dun: no project %q in the registry", id)
		}
		reg.drop(id)
		return nil
	})
}

// Repoint moves id's entry from its registered source to newSource: the id,
// and everything filed under it, follows the directory. newSource must not
// already be registered to a different id — that directory is somebody
// else's project. The old source is removed from the registry; its state is
// the same state, so nothing is copied. Relink is the form that also takes
// the new directory's key.
func Repoint(id, newSource string) error {
	if id == "" {
		return fmt.Errorf("dun: a project id is required")
	}
	if newSource == "" {
		return fmt.Errorf("dun: a new source directory is required")
	}
	newSource = RealPath(newSource)
	return update(func(reg *registry) error {
		if !idTaken(reg, id) {
			return fmt.Errorf("dun: no project %q in the registry", id)
		}
		if other, taken := reg.Projects[newSource]; taken && other != id {
			return fmt.Errorf("dun: %s is already registered to project %q", newSource, other)
		}
		maps.DeleteFunc(reg.Projects, func(_, v string) bool { return v == id })
		reg.Projects[newSource] = id
		reg.Homes[id] = newSource
		return nil
	})
}

// update runs fn on the registry under its lock and saves it when fn
// changed it; an error from fn saves nothing.
func update(fn func(*registry) error) error {
	unlock, err := lockedRegistry()
	if err != nil {
		return err
	}
	defer unlock()
	reg, err := readRegistry()
	if err != nil {
		return err
	}
	if err := finishRelink(reg); err != nil {
		return err
	}
	before := string(mustJSON(reg))
	if err := fn(reg); err != nil {
		return err
	}
	if string(mustJSON(reg)) == before {
		return nil
	}
	return saveRegistry(reg)
}

// lockedRegistry takes the registry's exclusive lock and MkdirAll's
// DUN_HOME, and returns the unlock.
func lockedRegistry() (func(), error) {
	if err := os.MkdirAll(dunHome(), 0o700); err != nil {
		return nil, fmt.Errorf("dun: create %s: %w", dunHome(), err)
	}
	unlock, err := fsutil.LockFile(registryFile() + ".lock")
	if err != nil {
		return nil, err
	}
	return unlock, nil
}

func readRegistry() (*registry, error) {
	reg := &registry{}
	b, err := os.ReadFile(registryFile())
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("dun: read %s: %w", registryFile(), err)
	}
	if err == nil {
		if err := json.Unmarshal(b, reg); err != nil {
			// Refuse rather than start over: an empty registry would mint every
			// project a new id and orphan everything filed under the old ones.
			return nil, fmt.Errorf("dun: parse %s: %w", registryFile(), err)
		}
	}
	for _, m := range []*map[string]string{&reg.Projects, &reg.Keys, &reg.Homes, &reg.Groups, &reg.Roots} {
		if *m == nil {
			*m = map[string]string{}
		}
	}
	return reg, nil
}

func mustJSON(v any) []byte {
	b, _ := json.MarshalIndent(v, "", "  ")
	return append(b, '\n')
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Slug is name reduced to what reads well in a path: lower-case letters,
// digits, '-', '_' and '.', at most 32 characters.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.'
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-.")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-.")
	}
	if s == "" {
		return "project"
	}
	return s
}

// legacyState is what an older dun wrote into <dir>/.dun/ and the name it has
// in a state directory now.
var legacyState = []string{LocalServersFile}

// importLegacyState copies what an older dun left in dir/.dun/ into stateDir.
// A COPY: the original is the user's file in the user's tree, and dun no
// longer writes there. It says once (this runs only when stateDir is new)
// that the repo copy can go.
func importLegacyState(dir, stateDir string) {
	for _, name := range legacyState {
		from := filepath.Join(dir, DunDir, name)
		to := filepath.Join(stateDir, name)
		if _, err := os.Stat(to); err == nil {
			continue // never overwrite state that is already here
		}
		if err := copyFile(from, to, 0o600); err != nil {
			if !os.IsNotExist(err) {
				log.Printf("dun: could not import %s: %v", from, err)
			}
			continue
		}
		log.Printf("dun: imported %s into %s — dun no longer writes in the repo; the repo copy can be removed", from, to)
	}
}

func copyFile(from, to string, perm os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(to, data, perm)
}

// GitLine runs a git command in dir and returns its single-line output, or "".
func GitLine(dir string, args ...string) string {
	gitRuns.Add(1)
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// gitOK reports whether a git command in dir succeeds.
func gitOK(dir string, args ...string) bool {
	gitRuns.Add(1)
	return exec.Command("git", append([]string{"-C", dir}, args...)...).Run() == nil
}

// worktreesIn are the session worktrees in dir: its subdirectories with a
// .git file.
func worktreesIn(dir string) []string {
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if st, err := os.Stat(filepath.Join(p, ".git")); e.IsDir() && err == nil && !st.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// repairWorktrees reconnects wts with their repo after a move, best effort:
// main moved, so main is asked to repair them by their paths; main "" means
// the worktrees moved, and each repairs itself.
func repairWorktrees(main string, wts []string) {
	if len(wts) == 0 {
		return
	}
	if main != "" {
		_ = exec.Command("git", append([]string{"-C", main, "worktree", "repair"}, wts...)...).Run()
		return
	}
	for _, w := range wts {
		_ = exec.Command("git", "-C", w, "worktree", "repair").Run()
	}
}
