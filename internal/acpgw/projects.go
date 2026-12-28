package acpgw

// Projects (docs/dun-acp.md "Projects (as built)"; Carl 2026-12-11: "A
// project folder with subfolders, and I can create a new subfolder from a
// prompt ... nested arbitrarily, backed on a host in a folder somewhere").
//
//   - A project is a folder on this host the gateway was told about: marked
//     by the person, or made by "New subproject from a prompt". They are
//     kept in <home>/projects.json (host-local paths, title, prompt, status,
//     sessions); nothing is written into the folders. The tree is their
//     paths' nesting: a project's parent is the nearest project above it.
//   - Under the user's home only, unless projects.json says
//     "allowOutsideHome": true (set by hand on the host; no route widens it).
//   - How a project's subprojects start and finish is the project's own
//     text: a "## Subprojects" section of its AGENTS.md (or CLAUDE.md) with
//     "### Startup" and "### Teardown", inherited from the nearest folder up
//     that has one (projectsrun.go).
//   - Status: active; finishing (its teardown runs); done. Done is a process
//     when there is a teardown: the agent reports the outcome with
//     dun_project_status, and only "done" ends it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/iodesystems/dun/proto"
)

const (
	maxGoalPrompt  = 64 << 10 // a prompt the gateway takes
	maxShownPrompt = 4 << 10  // a prompt in the tree
	goalBranchPref = "goal/"
	// projectsFresh is how long the tree (and the instructions read for it)
	// is reused; any change the gateway makes drops it.
	projectsFresh = 3 * time.Second
)

const (
	statusActive    = "active"
	statusFinishing = "finishing"
	statusDone      = "done"
)

var (
	errNotProject = errors.New("not in a project")
	errExists     = errors.New("already exists")
	slugRE        = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
)

// projectsFile is <home>/projects.json.
type projectsFile struct {
	Projects []*projectEntry `json:"projects"`
	// AllowOutsideHome lets a project be anywhere on the host. Set by hand.
	AllowOutsideHome bool `json:"allowOutsideHome,omitempty"`
}

// projectEntry is one project or subproject.
type projectEntry struct {
	Path    string    `json:"path"`
	Title   string    `json:"title,omitempty"`
	Prompt  string    `json:"prompt,omitempty"` // what it was made from
	Status  string    `json:"status,omitempty"` // active, finishing, done
	Created time.Time `json:"created"`
	Done    time.Time `json:"done,omitzero"`
	Agent   string    `json:"agent,omitempty"`
	Branch  string    `json:"branch,omitempty"` // the worktree the gateway made, with no startup instructions
	// StartedBy is the session whose dun_subproject made it
	// ("<agent>:<session>"); "" for the person's own, and before it.
	StartedBy string `json:"startedBy,omitempty"`
	// Sessions started for it, "<agent>:<session id>", oldest first.
	Sessions []string        `json:"sessions,omitempty"`
	Teardown *teardownState  `json:"teardown,omitempty"`
	Outcome  *projectOutcome `json:"outcome,omitempty"` // the last one an agent reported
}

// teardownState is a teardown that runs: in which session, since when, and
// whether that session's turn ended with no outcome reported.
type teardownState struct {
	Session string    `json:"session"`
	Started time.Time `json:"started"`
	From    string    `json:"from"` // the file its instructions came from
	Stalled bool      `json:"stalled,omitempty"`
}

// projectOutcome is what an agent reported with dun_project_status.
type projectOutcome struct {
	Status string    `json:"status"` // done, open, blocked
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"` // the session's name
}

// ProjectNode is a project in /projects' tree.
type ProjectNode struct {
	Path     string          `json:"path"`
	Name     string          `json:"name"`          // the folder's
	Rel      string          `json:"rel,omitempty"` // from its parent, when that is more than one folder up
	Title    string          `json:"title"`
	Root     bool            `json:"root,omitempty"` // no project above it
	Status   string          `json:"status"`
	Created  time.Time       `json:"created"`
	Done     time.Time       `json:"done,omitzero"`
	Agent    string          `json:"agent,omitempty"`
	Prompt   string          `json:"prompt,omitempty"`
	Branch   string          `json:"branch,omitempty"`
	Sessions []nodeSession   `json:"sessions,omitempty"`
	Teardown *teardownState  `json:"teardown,omitempty"`
	Outcome  *projectOutcome `json:"outcome,omitempty"`
	Git      *gitInfo        `json:"git,omitempty"`
	// Where its subprojects' startup and its own teardown come from ("" none).
	StartupFrom  string         `json:"startupFrom,omitempty"`
	TeardownFrom string         `json:"teardownFrom,omitempty"`
	Missing      bool           `json:"missing,omitempty"` // the folder is gone
	Children     []*ProjectNode `json:"children,omitempty"`
}

// nodeSession is a session started for a project, as the gateway holds it.
type nodeSession struct {
	Agent string `json:"agent"`
	ID    string `json:"sessionId"`
	// State: working, asking (an ask waits on the person), idle, asleep, or
	// gone (the gateway does not hold it).
	State string `json:"state"`
}

// gitInfo is where a folder is in git: the checkout's top, its branch, and
// whether that top is a linked worktree.
type gitInfo struct {
	Top      string `json:"top"`
	Branch   string `json:"branch,omitempty"`
	Worktree bool   `json:"worktree,omitempty"`
}

type projectHub struct {
	home func() string
	mu   sync.Mutex // projects.json and the cache
	tree []*ProjectNode
	at   time.Time
	cmu  sync.Mutex // one create at a time: names stay unique
	// changed is called after each save (outside the lock): the host's
	// model reads a subproject's state from the file (outcomes).
	changed func()
}

func newProjectHub(home func() string) *projectHub { return &projectHub{home: home} }

func (h *projectHub) file() string {
	if h.home() == "" {
		return ""
	}
	return filepath.Join(h.home(), "projects.json")
}

func (h *projectHub) load() projectsFile {
	var f projectsFile
	if p := h.file(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &f)
		}
	}
	return f
}

func (h *projectHub) save(f projectsFile) error {
	p := h.file()
	if p == "" {
		return errors.New("this gateway has no home to keep projects in")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	sort.Slice(f.Projects, func(i, j int) bool { return f.Projects[i].Path < f.Projects[j].Path })
	b, _ := json.MarshalIndent(f, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	h.tree = nil
	return os.Rename(tmp, p)
}

// update changes the projects under the lock and saves them.
func (h *projectHub) update(f func(*projectsFile) error) error {
	err := h.updateLocked(f)
	if err == nil && h.changed != nil {
		h.changed()
	}
	return err
}

func (h *projectHub) updateLocked(f func(*projectsFile) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	pf := h.load()
	if err := f(&pf); err != nil {
		return err
	}
	return h.save(pf)
}

// outcomes is each session started for a subproject ("<agent>:<session>")
// and its subproject's state for the host's model (proto.Outcome*): done
// when its status is, else the last outcome told, else active (none yet).
// Read from the file at each call, so a restarted gateway reads the same
// (docs/notes/stream-children.md, phase e).
func (h *projectHub) outcomes() map[string]string {
	f := h.load()
	out := map[string]string{}
	for _, e := range f.Projects {
		st := proto.OutcomeActive
		switch {
		case e.Status == statusDone:
			st = proto.OutcomeDone
		case e.Outcome != nil && (e.Outcome.Status == proto.OutcomeOpen || e.Outcome.Status == proto.OutcomeBlocked):
			st = e.Outcome.Status
		}
		for _, ref := range e.Sessions {
			out[ref] = st
		}
	}
	return out
}

func (f *projectsFile) find(path string) *projectEntry {
	for _, e := range f.Projects {
		if e.Path == path {
			return e
		}
	}
	return nil
}

// owner is the deepest project holding path (itself included), or nil.
func (f *projectsFile) owner(path string) *projectEntry {
	var best *projectEntry
	for _, e := range f.Projects {
		if within(e.Path, path) && (best == nil || len(e.Path) > len(best.Path)) {
			best = e
		}
	}
	return best
}

// rootOf is the top project holding path.
func (f *projectsFile) rootOf(path string) *projectEntry {
	var best *projectEntry
	for _, e := range f.Projects {
		if within(e.Path, path) && (best == nil || len(e.Path) < len(best.Path)) {
			best = e
		}
	}
	return best
}

// cleanPath is p as projects name it: absolute and clean, an existing
// folder, under the home unless allowed. Symlinks are kept as written (a
// session's cwd is as the person typed it); the check is on the real path.
func (f *projectsFile) cleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q: the path must be absolute", p)
	}
	p = filepath.Clean(p)
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", p)
	}
	if !f.AllowOutsideHome {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		rh, err := filepath.EvalSymlinks(home)
		if err != nil {
			rh = home
		}
		if !within(rh, real) {
			return "", fmt.Errorf("%s: %w (projects are under %s, unless projects.json on the host says \"allowOutsideHome\": true)", p, errOutside, home)
		}
		if real == rh {
			return "", fmt.Errorf("%s is the home folder: mark a folder in it", p)
		}
	}
	return p, nil
}

// mark makes path a project: a top one, or a subproject of the project
// holding it. Nothing on disk changes.
func (h *projectHub) mark(path string) (string, error) {
	var out string
	err := h.update(func(f *projectsFile) error {
		p, err := f.cleanPath(path)
		if err != nil {
			return err
		}
		if f.find(p) != nil {
			return fmt.Errorf("%s is a project already: %w", p, errExists)
		}
		f.Projects = append(f.Projects, &projectEntry{Path: p, Title: filepath.Base(p), Status: statusActive, Created: time.Now().UTC()})
		out = p
		return nil
	})
	return out, err
}

// unmark forgets a project (its subprojects stay, under the next one up).
func (h *projectHub) unmark(path string) error {
	return h.update(func(f *projectsFile) error {
		p := filepath.Clean(path)
		for i, e := range f.Projects {
			if e.Path == p {
				f.Projects = append(f.Projects[:i], f.Projects[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("%s is not a project: %w", p, fs.ErrNotExist)
	})
}

// forget drops the cached tree.
func (h *projectHub) forget() {
	h.mu.Lock()
	h.tree = nil
	h.mu.Unlock()
}

// trees is the projects as a tree, with their sessions' states (states:
// "agent:sid" → state).
func (h *projectHub) trees(states func(refs []string) map[string]string) []*ProjectNode {
	h.mu.Lock()
	if h.tree == nil || time.Since(h.at) > projectsFresh {
		h.tree = buildTree(h.load())
		h.at = time.Now()
	}
	tree := h.tree
	h.mu.Unlock()
	var refs []string
	walkNodes(tree, func(n *ProjectNode) {
		for _, s := range n.Sessions {
			refs = append(refs, s.Agent+":"+s.ID)
		}
	})
	st := map[string]string{}
	if states != nil && len(refs) > 0 {
		st = states(refs)
	}
	return withStates(tree, st)
}

func walkNodes(ns []*ProjectNode, f func(*ProjectNode)) {
	for _, n := range ns {
		f(n)
		walkNodes(n.Children, f)
	}
}

// withStates is a copy of the tree with the sessions' states filled in.
func withStates(ns []*ProjectNode, st map[string]string) []*ProjectNode {
	out := make([]*ProjectNode, len(ns))
	for i, n := range ns {
		c := *n
		c.Sessions = make([]nodeSession, len(n.Sessions))
		for j, s := range n.Sessions {
			s.State = st[s.Agent+":"+s.ID]
			if s.State == "" {
				s.State = "gone"
			}
			c.Sessions[j] = s
		}
		c.Children = withStates(n.Children, st)
		out[i] = &c
	}
	return out
}

// buildTree nests the projects by path; each reads its git state and where
// its instructions come from.
func buildTree(f projectsFile) []*ProjectNode {
	es := append([]*projectEntry(nil), f.Projects...)
	sort.Slice(es, func(i, j int) bool { return es[i].Path < es[j].Path })
	byPath := map[string]*ProjectNode{}
	var roots []*ProjectNode
	for _, e := range es {
		n := &ProjectNode{Path: e.Path, Name: filepath.Base(e.Path), Title: e.Title, Status: e.Status, Created: e.Created, Done: e.Done,
			Agent: e.Agent, Prompt: cutText(e.Prompt, maxShownPrompt), Branch: e.Branch, Teardown: e.Teardown, Outcome: e.Outcome}
		if n.Title == "" {
			n.Title = n.Name
		}
		if n.Status == "" {
			n.Status = statusActive
		}
		for _, r := range e.Sessions {
			if a, id, ok := strings.Cut(r, ":"); ok {
				n.Sessions = append(n.Sessions, nodeSession{Agent: a, ID: id})
			}
		}
		if fi, err := os.Stat(e.Path); err != nil || !fi.IsDir() {
			n.Missing = true
		} else {
			n.Git = gitOf(e.Path)
		}
		var parent *ProjectNode
		for d := filepath.Dir(e.Path); ; d = filepath.Dir(d) {
			if p := byPath[d]; p != nil {
				parent = p
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
		top := e.Path
		if parent != nil {
			if rel, err := filepath.Rel(parent.Path, e.Path); err == nil && strings.Contains(rel, "/") {
				n.Rel = rel
			}
			parent.Children = append(parent.Children, n)
			top = f.rootOf(e.Path).Path
		} else {
			n.Root = true
			roots = append(roots, n)
		}
		if !n.Missing {
			if _, from := effectiveSection(e.Path, top, "startup"); from != "" {
				n.StartupFrom = from
			}
			if parent != nil { // a section describes a project's subprojects: its own teardown is from above
				if _, from := effectiveSection(filepath.Dir(e.Path), top, "teardown"); from != "" {
					n.TeardownFrom = from
				}
			}
		}
		byPath[e.Path] = n
	}
	return roots
}

// nodeAt is the node at path in trees, or nil.
func nodeAt(trees []*ProjectNode, path string) *ProjectNode {
	var out *ProjectNode
	walkNodes(trees, func(n *ProjectNode) {
		if n.Path == path {
			out = n
		}
	})
	return out
}

func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && s[len(s)-1]&0xC0 == 0x80 {
		s = s[:len(s)-1]
	}
	if len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s + "…"
}

func readHead(p string, n int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

// gitOf is the checkout dir is in, found by looking for .git upward (git
// is not run): its top, its branch, and whether it is a linked worktree.
func gitOf(dir string) *gitInfo {
	for d := dir; ; {
		g := filepath.Join(d, ".git")
		if fi, err := os.Lstat(g); err == nil {
			info := &gitInfo{Top: d}
			gitDir := g
			if !fi.IsDir() {
				info.Worktree = true
				if b, err := readHead(g, 4096); err == nil {
					if v, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:"); ok {
						gitDir = strings.TrimSpace(v)
						if !filepath.IsAbs(gitDir) {
							gitDir = filepath.Join(d, gitDir)
						}
					}
				}
			}
			if b, err := readHead(filepath.Join(gitDir, "HEAD"), 4096); err == nil {
				if v, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: refs/heads/"); ok {
					info.Branch = v
				}
			}
			return info
		}
		up := filepath.Dir(d)
		if up == d {
			return nil
		}
		d = up
	}
}

// ---- names and titles

var stopWords = map[string]bool{
	"a": true, "an": true, "the": true, "to": true, "and": true, "or": true, "of": true, "for": true, "in": true,
	"on": true, "with": true, "please": true, "can": true, "you": true, "we": true, "i": true, "it": true, "is": true,
	"be": true, "that": true, "this": true, "our": true, "my": true, "so": true, "at": true, "by": true, "from": true,
	"let": true, "lets": true, "should": true, "could": true, "would": true, "want": true, "need": true,
}

// slugOf is a folder name from a prompt: its first sentence's words, lower
// case, letters and digits, filler words dropped, joined by "-", at most
// five words and 40 bytes; "goal" when nothing is left. No model is asked:
// the person edits it before creating.
func slugOf(prompt string) string {
	first := strings.TrimSpace(prompt)
	if i := strings.IndexAny(first, "\n.?!"); i > 0 {
		first = first[:i]
	}
	split := func(s string) []string {
		var words []string
		var cur strings.Builder
		flush := func() {
			if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
		}
		for _, r := range strings.ToLower(s) {
			switch {
			case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
				cur.WriteRune(r)
			case r == '\'' || r == '’':
			default:
				flush()
			}
		}
		flush()
		return words
	}
	words := split(first)
	if len(words) == 0 {
		words = split(prompt)
	}
	var kept []string
	for _, w := range words {
		if !stopWords[w] {
			kept = append(kept, w)
		}
	}
	if len(kept) == 0 {
		kept = words
	}
	var out []string
	n := 0
	for _, w := range kept {
		if len(out) == 5 || n+len(w)+len(out) > 40 {
			break
		}
		out = append(out, w)
		n += len(w)
	}
	if len(out) == 0 && len(kept) > 0 {
		out = []string{kept[0][:min(40, len(kept[0]))]}
	}
	if len(out) == 0 {
		return "goal"
	}
	return strings.Join(out, "-")
}

// validSlug reports whether s may name a subproject's folder and a branch.
func validSlug(s string) bool { return len(s) <= 64 && slugRE.MatchString(s) }

// titleOf is a project's title from its prompt: the first line, its
// Markdown marks dropped, at most 80 characters.
func titleOf(prompt string) string {
	t := strings.TrimSpace(prompt)
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(strings.TrimLeft(t, "#*->` "))
	if r := []rune(t); len(r) > 80 {
		cut := string(r[:80])
		if i := strings.LastIndexByte(cut, ' '); i > 40 {
			cut = cut[:i]
		}
		t = cut + "…"
	}
	if t == "" {
		t = "Goal"
	}
	return t
}

// ---- git, for the one case the gateway makes a worktree itself

func gitRun(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func branchExists(ctx context.Context, dir, branch string) bool {
	_, err := gitRun(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// addWorktree makes the empty folder path a worktree of parent's repository
// on a new branch goal/<slug> from parent's HEAD, and keeps it out of the
// parent's checkout: its path goes in the repository's info/exclude (local,
// never committed), so the parent's git status and git add -A pass it by.
// Nested where the subproject is, the tree and the agents' walk up for
// AGENTS.md/CLAUDE.md hold as for a plain folder.
func addWorktree(ctx context.Context, parent, path, slug string) (string, error) {
	branch := goalBranchPref + slug
	if _, err := gitRun(ctx, parent, "worktree", "add", "-b", branch, path); err != nil {
		return "", err
	}
	top, err1 := gitRun(ctx, parent, "rev-parse", "--show-toplevel")
	excl, err2 := gitRun(ctx, parent, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err1 != nil || err2 != nil {
		return branch, nil
	}
	rtop, _ := filepath.EvalSymlinks(top)
	rpath, _ := filepath.EvalSymlinks(path)
	rel, err := filepath.Rel(rtop, rpath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return branch, nil
	}
	line := "/" + filepath.ToSlash(rel) + "/"
	if b, err := os.ReadFile(excl); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(l) == line {
				return branch, nil
			}
		}
	}
	_ = os.MkdirAll(filepath.Dir(excl), 0o755)
	if f, err := os.OpenFile(excl, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		_, _ = fmt.Fprintf(f, "# a dun-acp subproject's worktree (branch %s)\n%s\n", branch, line)
		f.Close()
	}
	return branch, nil
}

// ---- the routes

// serveProjects serves /projects (GET: the tree) and /projects/…:
//
//	POST mark {path}             a folder is a project (or a subproject of the one holding it)
//	POST unmark {path}           forget it (nothing on disk changes)
//	GET  slug?parent=&prompt=&slug=  the name a prompt gives, or whether a typed one is free
//	GET  instructions?path=      the startup and teardown in effect there
//	POST new (subprojectReq)     New subproject from a prompt
//	POST status {path, action}   done (runs the teardown), retry, force-done, reopen
func (s *Server) serveProjects(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	h := s.projects
	rest := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/projects"), "/")
	answer := func() { writeJSON(w, http.StatusOK, s.projectsState()) }
	body := func(v any) bool {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "POST", http.StatusMethodNotAllowed)
			return false
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, maxGoalPrompt+8192)).Decode(v); err != nil {
			http.Error(w, "the body: "+err.Error(), http.StatusBadRequest)
			return false
		}
		return true
	}
	var p projectArgs
	switch rest {
	case "":
		if r.Method != http.MethodGet {
			http.Error(w, "GET", http.StatusMethodNotAllowed)
			return
		}
		answer()
	case "mark":
		if !body(&p) {
			return
		}
		ans, e := s.projectDo(r.Context(), "mark", p)
		if e != nil {
			e.write(w)
			return
		}
		writeJSON(w, http.StatusOK, ans)
	case "unmark":
		if !body(&p) {
			return
		}
		ans, e := s.projectDo(r.Context(), "unmark", p)
		if e != nil {
			e.write(w)
			return
		}
		writeJSON(w, http.StatusOK, ans)
	case "slug":
		q := r.URL.Query()
		c, err := h.checkSlug(r.Context(), filepath.Clean(q.Get("parent")), q.Get("prompt"), strings.TrimSpace(q.Get("slug")))
		if err != nil {
			projectError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	case "instructions":
		in, err := h.instructions(filepath.Clean(r.URL.Query().Get("path")))
		if err != nil {
			projectError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, in)
	case "new":
		var req subprojectReq
		if !body(&req) {
			return
		}
		res, err := s.newSubproject(r.Context(), req)
		if err != nil {
			projectErr(err).write(w)
			return
		}
		writeJSON(w, http.StatusOK, res)
	case "status":
		if !body(&p) {
			return
		}
		ans, e := s.projectDo(r.Context(), "status", p)
		if e != nil {
			e.write(w)
			return
		}
		writeJSON(w, http.StatusOK, ans)
	default:
		http.NotFound(w, r)
	}
}

// projectsAnswer is GET /projects' answer, and its writes'. Projects is
// the tree as JSON: its depth has no bound, and a GraphQL selection has
// one.
type projectsAnswer struct {
	Host             string          `json:"host"`
	Home             string          `json:"home"`
	Projects         json.RawMessage `json:"projects" doc:"[ProjectNode], each with its children."`
	AllowOutsideHome bool            `json:"allowOutsideHome"`
	Stored           bool            `json:"stored"`
}

func (s *Server) projectsState() projectsAnswer {
	h := s.projects
	home, _ := os.UserHomeDir()
	tree, _ := json.Marshal(h.trees(s.sessionStates))
	return projectsAnswer{Host: s.Name, Home: home, Projects: tree, AllowOutsideHome: h.load().AllowOutsideHome, Stored: h.file() != ""}
}

// projectArgs is POST /projects/{mark,unmark,status}'s body and the
// mutations': the folder, and status's action.
type projectArgs struct {
	Path   string `json:"path"`
	Action string `json:"action,omitempty" doc:"status's: done, retry, force-done or reopen."`
}

// projectDo is POST /projects/<act> (mark, unmark, status) and its
// mutation: then the projects.
func (s *Server) projectDo(ctx context.Context, act string, p projectArgs) (projectsAnswer, *opErr) {
	h := s.projects
	var err error
	switch act {
	case "mark":
		_, err = h.mark(p.Path)
	case "unmark":
		err = h.unmark(p.Path)
	case "status":
		_, err = s.projectAction(ctx, filepath.Clean(p.Path), p.Action, "the person")
	default:
		return projectsAnswer{}, &opErr{http.StatusNotFound, "no projects act " + act}
	}
	if err != nil {
		return projectsAnswer{}, projectErr(err)
	}
	return s.projectsState(), nil
}

func projectError(w http.ResponseWriter, err error) { projectErr(err).write(w) }

// projectErr is err's status for a projects route or op.
func projectErr(err error) *opErr {
	code := http.StatusBadRequest
	switch {
	case errors.Is(err, errOutside), errors.Is(err, errNotProject):
		code = http.StatusForbidden
	case errors.Is(err, errExists):
		code = http.StatusConflict
	case errors.Is(err, fs.ErrNotExist):
		code = http.StatusNotFound
	}
	return &opErr{code, err.Error()}
}
