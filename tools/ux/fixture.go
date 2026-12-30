package main

// Fixtures (ux/fixtures/<name>/, docs/ux-desk.md "Fixtures"): sessions as
// dund and the gateway really keep them, taken out of one home and put
// into another.
//
//	ux export -home H -out DIR [-session ID]… [-workspace DIR]… [-repo DIR]… [-rewrite FROM=TO]…
//	ux load -home H [-posts-out F] [-repos-only] FIXTURE…
//
// A fixture is
//
//	fixture.json   {"about", "repos": [{"dir", "commits": [{"author", "email",
//	               "date", "message", "files": {path: text}}], "worktree":
//	               {path: text}}], "projects": [dir…], "sessions": [id…]}
//	home/…         the session state, at its own paths under the home:
//	               .dun/sessions/<slug>/<id>.*, .dun/acp/<agent>-<id>/,
//	               .dun/dund/sessions.json, plan-asks.json and decisions.json,
//	               .dun/projects.json,
//	               .config/dun-acp/logs/<agent>/<id>*.jsonl, the gateway's
//	               projects.json, dund-origins.json, …; every text with the
//	               home's path as @HOME@
//
// export takes the files of the sessions chosen (and of every session
// they name: a delegated step's owner, a discussion), index files filtered
// to them, never a secret (tokens, keys, engines, mailboxes, indexes, the
// model's config); load seeds the repositories and writes the files into
// another home, merging the index files of several fixtures.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const homeMark = "@HOME@"

// The dun the sessions ran on, by version: the machine a fixture is loaded
// on has another build, and a session pinned to a dun no longer there asks
// to be continued on the one that is (internal/acpgw pin.go). A fixture's
// sessions ran on "this machine's dun", so its version is a mark too.
const (
	versionMark      = "@DUN_VERSION@"
	shortVersionMark = "@DUN_VERSION_SHORT@"
)

// shortVersion is a version as the desk's labels write it: git describe's
// count, without the commit and -dirty (v0.26.0-rc.2-358-g6ee564a2-dirty
// is v0.26.0-rc.2-358).
func shortVersion(v string) string {
	return regexp.MustCompile(`-g[0-9a-f]{6,}(-dirty)?$`).ReplaceAllString(strings.TrimSuffix(v, "-dirty"), "")
}

// sessionVersions are the dun versions the chosen sessions' gateway logs
// name (their header's agent).
func (e *exporter) sessionVersions() []string {
	seen := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(e.acpHome(), "logs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || e.ownedBy(d.Name()) == "" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		var h struct {
			Agent struct {
				Version string `json:"version"`
			} `json:"agent"`
		}
		line, _ := bufioFirstLine(f)
		if json.Unmarshal(line, &h) == nil && strings.HasPrefix(h.Agent.Version, "v") {
			seen[h.Agent.Version] = true
		}
		return nil
	})
	return sortedKeys(seen)
}

func bufioFirstLine(f *os.File) ([]byte, error) {
	r := bufio.NewReader(f)
	return r.ReadBytes('\n')
}

type fixture struct {
	About    string        `json:"about,omitempty"`
	Repos    []fixtureRepo `json:"repos,omitempty"`
	Projects []string      `json:"projects,omitempty"` // dirs under the home the gateway knows as projects
	Sessions []string      `json:"sessions,omitempty"` // export's: the sessions it took
}

type fixtureRepo struct {
	Dir      string            `json:"dir"` // under the home
	Commits  []fixtureCommit   `json:"commits"`
	Worktree map[string]string `json:"worktree,omitempty"` // changes not committed: path → text
}

type fixtureCommit struct {
	Author  string            `json:"author"`
	Email   string            `json:"email,omitempty"`
	Date    string            `json:"date"` // ISO 8601
	Message string            `json:"message"`
	Files   map[string]string `json:"files"` // path → text ("" with Delete: gone)
	Delete  []string          `json:"delete,omitempty"`
}

// ---- export

// secretName is a file export never takes, whatever names it.
var secretName = regexp.MustCompile(`(?i)(token|\.key$|keypart|secret|\.pem$|share\.json$|push|password|credential)`)

// skipDirs are directories export never walks into: processes, indexes,
// caches, other people's mail.
var skipDirs = map[string]bool{"engines": true, "mailboxes": true, "rag": true, "mcp": true, "capabilities": true,
	"stats": true, "run": true, "agents": true, "browser": true, "bin": true, "worktrees": true,
	// a desk's layout is the browser's view of the moment, not the sessions' state:
	// two fixtures' would not merge, and the desk opens without one
	"desks": true}

type exporter struct {
	home      string
	selected  map[string]bool // session ids (dund's), discussions ("<id>.N") by their id
	all       map[string]bool // every session id the home knows
	roots     []string        // the folders kept: workspaces and repos
	rewrites  [][2]string
	versions  [][2]string // the sessions' dun versions → their marks
	out       string
	files     int
	skipped   []string
	sessionWS map[string]string
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	home := fs.String("home", os.Getenv("HOME"), "the home the sessions are in (its .dun and .config/dun-acp)")
	out := fs.String("out", "", "the fixture's directory (its home/ is replaced; fixture.json is updated)")
	var sessions, workspaces, repos, rewrites multi
	fs.Var(&sessions, "session", "a session id to take (repeatable)")
	fs.Var(&workspaces, "workspace", "take the sessions in this folder (repeatable)")
	fs.Var(&repos, "repo", "a repository to take as the fixture's (its HEAD's text files, and what is not committed)")
	fs.Var(&rewrites, "rewrite", "FROM=TO in every text and path, after the home becomes @HOME@ (names, other paths; repeatable)")
	_ = fs.Parse(args)
	if *out == "" {
		return errors.New("-out is required")
	}
	e := &exporter{home: filepath.Clean(*home), out: *out, selected: map[string]bool{}, all: map[string]bool{}, sessionWS: map[string]string{}}
	for _, r := range rewrites {
		from, to, ok := strings.Cut(r, "=")
		if !ok || from == "" {
			return fmt.Errorf("-rewrite %q: want FROM=TO", r)
		}
		e.rewrites = append(e.rewrites, [2]string{from, to})
	}
	if err := e.readRegistry(); err != nil {
		return err
	}
	for _, s := range sessions {
		if !e.all[s] {
			return fmt.Errorf("no session %s in %s", s, e.home)
		}
		e.selected[s] = true
	}
	for _, w := range workspaces {
		w = absUnder(e.home, w)
		e.roots = append(e.roots, w)
		for id, ws := range e.sessionWS {
			if ws == w || strings.HasPrefix(ws, w+"/") {
				e.selected[id] = true
			}
		}
	}
	if len(e.selected) == 0 {
		return errors.New("no session chosen (-session, -workspace)")
	}
	if err := e.closeOver(); err != nil {
		return err
	}
	// Longest first: a short form is a prefix of its long one.
	for _, v := range e.sessionVersions() {
		e.versions = append(e.versions, [2]string{v, versionMark}, [2]string{shortVersion(v), shortVersionMark})
	}
	for id := range e.selected {
		if ws := e.sessionWS[id]; ws != "" {
			e.roots = append(e.roots, ws)
		}
	}
	fx := fixture{}
	if b, err := os.ReadFile(filepath.Join(e.out, "fixture.json")); err == nil {
		if err := json.Unmarshal(b, &fx); err != nil {
			return fmt.Errorf("%s/fixture.json: %w", e.out, err)
		}
	}
	for _, r := range repos {
		r = absUnder(e.home, r)
		e.roots = append(e.roots, r)
		if err := e.exportRepo(&fx, r); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(e.out, "home")); err != nil {
		return err
	}
	if err := e.walk(); err != nil {
		return err
	}
	fx.Sessions = sortedKeys(e.selected)
	b, _ := json.MarshalIndent(fx, "", "  ")
	if err := os.MkdirAll(e.out, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(e.out, "fixture.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("ux export: %d file(s), sessions %s, into %s\n", e.files, strings.Join(fx.Sessions, " "), e.out)
	for _, s := range e.skipped {
		fmt.Println("ux export: not taken:", s)
	}
	return nil
}

func absUnder(home, p string) string {
	if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(home, p)
	}
	return filepath.Clean(p)
}

func sortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (e *exporter) dunHome() string { return filepath.Join(e.home, ".dun") }
func (e *exporter) acpHome() string { return filepath.Join(e.home, ".config", "dun-acp") }

// readRegistry is dund's sessions.json: every id and its workspace.
func (e *exporter) readRegistry() error {
	b, err := os.ReadFile(filepath.Join(e.dunHome(), "dund", "sessions.json"))
	if err != nil {
		return fmt.Errorf("dund's registry: %w", err)
	}
	var reg []struct {
		ID        string `json:"id"`
		Workspace string `json:"workspace"`
	}
	if err := json.Unmarshal(b, &reg); err != nil {
		return fmt.Errorf("dund's registry: %w", err)
	}
	for _, r := range reg {
		e.all[r.ID] = true
		e.sessionWS[r.ID] = r.Workspace
	}
	return nil
}

// closeOver adds every session a chosen one's files name (an owner of a
// step it handed off), until there are no more.
func (e *exporter) closeOver() error {
	for {
		added := false
		for _, f := range e.sessionFiles() {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for id := range e.all {
				if !e.selected[id] && bytes.Contains(b, []byte(id)) {
					e.selected[id] = true
					added = true
				}
			}
		}
		if !added {
			return nil
		}
	}
}

// sessionFiles are the chosen sessions' own files in dund's store.
func (e *exporter) sessionFiles() []string {
	var out []string
	_ = filepath.WalkDir(filepath.Join(e.dunHome(), "sessions"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && e.ownedBy(d.Name()) != "" {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// ownedBy is the chosen session a file or directory name belongs to: it
// is the id, starts with "<id>." (dund's <id>.jsonl, <id>.sub1.jsonl,
// the gateway's escaped <id>%2E1.jsonl), or ends with "-<id>" (the
// session directory <agent>-<id>); "" none.
func (e *exporter) ownedBy(name string) string {
	n := strings.ReplaceAll(name, "%2E", ".")
	for id := range e.selected {
		if n == id || strings.HasPrefix(n, id+".") || strings.HasSuffix(n, "-"+id) || strings.Contains(n, "-"+id+".") {
			return id
		}
	}
	return ""
}

// unselectedIn reports whether b names a session the export leaves out
// and none it takes.
func (e *exporter) unselectedIn(b []byte) bool {
	mine := false
	for id := range e.selected {
		if bytes.Contains(b, []byte(id)) {
			mine = true
			break
		}
	}
	if mine {
		return false
	}
	for id := range e.all {
		if !e.selected[id] && bytes.Contains(b, []byte(id)) {
			return true
		}
	}
	return false
}

// outsideRoots reports whether b names a folder under the home (a
// project's path) and none of the kept folders.
func (e *exporter) outsideRoots(b []byte) bool {
	s := string(b)
	if !strings.Contains(s, e.home+"/") {
		return false
	}
	for _, r := range e.roots {
		if strings.Contains(s, `"`+r+`"`) || strings.Contains(s, `"`+r+"/") || strings.Contains(s, r+`"`) {
			return false
		}
	}
	return true
}

// filterJSON drops from v (decoded JSON) each element or member that
// drop says to; a container that holds both kinds is filtered inside.
func filterJSON(v any, drop func([]byte) bool) any {
	switch x := v.(type) {
	case []any:
		out := []any{}
		for _, el := range x {
			b, _ := json.Marshal(el)
			if drop(b) {
				continue
			}
			out = append(out, filterJSON(el, drop))
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, el := range x {
			b, _ := json.Marshal(map[string]any{k: el})
			if drop(b) {
				continue
			}
			out[k] = filterJSON(el, drop)
		}
		return out
	}
	return v
}

// walk takes the files: the chosen sessions' own, and the index files
// filtered to them.
func (e *exporter) walk() error {
	for _, base := range []string{e.dunHome(), e.acpHome()} {
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == base && errors.Is(err, fs.ErrNotExist) {
					return fs.SkipDir
				}
				return err
			}
			rel, _ := filepath.Rel(base, p)
			name := d.Name()
			if d.IsDir() {
				if p == base {
					return nil
				}
				if skipDirs[name] || strings.HasPrefix(name, ".") && name != ".runs" {
					return fs.SkipDir
				}
				if id := e.ownedBy(name); id != "" {
					return e.copyTree(p)
				}
				return nil
			}
			if secretName.MatchString(name) || strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, ".sock") ||
				strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".pid") || strings.HasSuffix(name, ".sqlite") {
				return nil
			}
			if base == e.dunHome() && rel == "config.json" || base == e.acpHome() && (rel == "config.json" || rel == "agents-cache.json") {
				return nil // the model's address and key, the agents' detection: the machine's, set up at boot
			}
			if e.ownedBy(name) != "" {
				return e.copyFile(p)
			}
			if strings.HasSuffix(name, ".json") {
				return e.copyIndex(p)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *exporter) copyTree(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if secretName.MatchString(d.Name()) || d.Type()&fs.ModeSocket != 0 || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		return e.copyFile(p)
	})
}

// copyIndex takes a JSON file that is no session's own when it names a
// chosen session or a kept folder, filtered to them.
func (e *exporter) copyIndex(p string) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	mentions := false
	for id := range e.selected {
		if bytes.Contains(b, []byte(id)) {
			mentions = true
		}
	}
	if !mentions && e.outsideRoots(b) || !mentions && !bytes.Contains(b, []byte(e.home+"/")) {
		return nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		e.skipped = append(e.skipped, p+": not JSON")
		return nil
	}
	v = filterJSON(v, func(b []byte) bool { return e.unselectedIn(b) || e.outsideRoots(b) })
	if m, ok := v.(map[string]any); ok && filepath.Base(p) == "projects.json" {
		// dun's registry: a key (a repository's root commit) of a project not kept goes too
		homes, _ := m["homes"].(map[string]any)
		if keys, ok := m["keys"].(map[string]any); ok {
			for k, id := range keys {
				if s, _ := id.(string); homes[s] == nil {
					delete(keys, k)
				}
			}
		}
	}
	out, _ := json.MarshalIndent(v, "", "  ")
	return e.write(p, append(out, '\n'))
}

func (e *exporter) copyFile(p string) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if bytes.IndexByte(b, 0) >= 0 {
		e.skipped = append(e.skipped, p+": binary")
		return nil
	}
	return e.write(p, b)
}

// rewrite is s with the home as @HOME@, then the rewrites.
func (e *exporter) rewrite(s string) string {
	s = strings.ReplaceAll(s, e.home, homeMark)
	for _, v := range e.versions {
		s = strings.ReplaceAll(s, v[0], v[1])
	}
	for _, r := range e.rewrites {
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	return s
}

func (e *exporter) write(p string, b []byte) error {
	rel, err := filepath.Rel(e.home, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s is outside the home", p)
	}
	dst := filepath.Join(e.out, "home", e.rewrite(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	e.files++
	return os.WriteFile(dst, []byte(e.rewrite(string(b))), 0o644)
}

// exportRepo takes a repository: its HEAD's text files as one commit
// (unless fixture.json has its history already: the fixture's own), and
// what is not committed as the worktree.
func (e *exporter) exportRepo(fx *fixture, dir string) error {
	rel, err := filepath.Rel(e.home, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("-repo %s is outside the home", dir)
	}
	git := func(args ...string) (string, error) {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		b, err := c.Output()
		return string(b), err
	}
	var r *fixtureRepo
	for i := range fx.Repos {
		if fx.Repos[i].Dir == e.rewrite(rel) {
			r = &fx.Repos[i]
		}
	}
	if r == nil {
		fx.Repos = append(fx.Repos, fixtureRepo{Dir: e.rewrite(rel)})
		r = &fx.Repos[len(fx.Repos)-1]
		files, err := git("ls-files", "-z")
		if err != nil {
			return fmt.Errorf("%s: git ls-files: %w", dir, err)
		}
		c := fixtureCommit{Author: e.rewrite("Sam"), Email: "sam@example.invalid", Date: "2026-12-01T09:00:00", Message: "start " + filepath.Base(dir), Files: map[string]string{}}
		for _, f := range strings.Split(strings.TrimRight(files, "\x00"), "\x00") {
			if f == "" {
				continue
			}
			b, err := git("show", "HEAD:"+f)
			if err != nil || strings.IndexByte(b, 0) >= 0 || len(b) > 256<<10 {
				e.skipped = append(e.skipped, filepath.Join(dir, f)+": binary or large")
				continue
			}
			c.Files[e.rewrite(f)] = e.rewrite(b)
		}
		r.Commits = []fixtureCommit{c}
	}
	r.Worktree = map[string]string{}
	st, err := git("status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("%s: git status: %w", dir, err)
	}
	for _, ent := range strings.Split(strings.TrimRight(st, "\x00"), "\x00") {
		if len(ent) < 4 {
			continue
		}
		f := ent[3:]
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			continue
		}
		r.Worktree[e.rewrite(f)] = e.rewrite(string(b))
	}
	return nil
}

// ---- load

func runLoad(args []string) error {
	fs := flag.NewFlagSet("load", flag.ExitOnError)
	home := fs.String("home", os.Getenv("HOME"), "the home to load into")
	postsOut := fs.String("posts-out", "", "write the gateway posts the fixtures need (projects to mark) here, as JSON")
	version := fs.String("dun-version", "", "the machine's dun version, for the fixtures' "+versionMark)
	reposOnly := fs.Bool("repos-only", false, "seed the repositories and nothing else (bin/ux-desk record: the sessions are made anew)")
	_ = fs.Parse(args)
	var posts []map[string]any
	asks := map[string]string{}
	for _, dir := range fs.Args() {
		b, err := os.ReadFile(filepath.Join(dir, "fixture.json"))
		if err != nil {
			return err
		}
		var fx fixture
		if err := json.Unmarshal(b, &fx); err != nil {
			return fmt.Errorf("%s/fixture.json: %w", dir, err)
		}
		for _, r := range fx.Repos {
			if err := seedRepo(*home, r); err != nil {
				return fmt.Errorf("%s: %s: %w", dir, r.Dir, err)
			}
		}
		if !*reposOnly {
			if err := loadHome(filepath.Join(dir, "home"), *home, *version, dir, asks); err != nil {
				return err
			}
		}
		for _, p := range fx.Projects {
			posts = append(posts, map[string]any{"path": "/projects/mark", "body": map[string]string{"path": filepath.Join(*home, p)}})
		}
		fmt.Printf("ux load: %s (sessions %s)\n", dir, strings.Join(fx.Sessions, " "))
	}
	if *postsOut != "" {
		if posts == nil {
			posts = []map[string]any{}
		}
		b, _ := json.Marshal(posts)
		return os.WriteFile(*postsOut, b, 0o644)
	}
	return nil
}

// seedRepo makes r under home: its commits by their authors at their
// dates, then its worktree.
func seedRepo(home string, r fixtureRepo) error {
	dir := filepath.Join(home, strings.ReplaceAll(r.Dir, homeMark+"/", ""))
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return fmt.Errorf("%s is a repository already", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	sub := func(s string) string { return strings.ReplaceAll(s, homeMark, home) }
	git := func(env []string, args ...string) error {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = append(os.Environ(), append([]string{"GIT_CONFIG_NOSYSTEM=1"}, env...)...)
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %v: %s", args[0], err, out)
		}
		return nil
	}
	if err := git(nil, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	put := func(files map[string]string) error {
		for p, t := range files {
			f := filepath.Join(dir, p)
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if strings.HasPrefix(t, "#!") {
				mode = 0o755 // a script, run as ./name: git keeps the bit
			}
			if err := os.WriteFile(f, []byte(sub(t)), mode); err != nil {
				return err
			}
		}
		return nil
	}
	for _, c := range r.Commits {
		if err := put(c.Files); err != nil {
			return err
		}
		for _, d := range c.Delete {
			_ = os.Remove(filepath.Join(dir, d))
		}
		email := c.Email
		if email == "" {
			email = strings.ToLower(strings.Fields(c.Author + " x")[0]) + "@example.invalid"
		}
		env := []string{"GIT_AUTHOR_NAME=" + c.Author, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=" + c.Author,
			"GIT_COMMITTER_EMAIL=" + email, "GIT_AUTHOR_DATE=" + c.Date, "GIT_COMMITTER_DATE=" + c.Date}
		if err := git(env, "add", "-A"); err != nil {
			return err
		}
		if err := git(env, "commit", "-q", "--allow-empty", "-m", c.Message); err != nil {
			return err
		}
	}
	return put(r.Worktree)
}

// loadHome writes a fixture's home/ into home: a file that is there
// already is merged when it is JSON (an index two fixtures share), else
// it must be the same.
func loadHome(src, home, version, fixtureDir string, asks map[string]string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == src && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipDir
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		b = bytes.ReplaceAll(b, []byte(homeMark), []byte(home))
		if version != "" {
			b = bytes.ReplaceAll(b, []byte(versionMark), []byte(version))
			b = bytes.ReplaceAll(b, []byte(shortVersionMark), []byte(shortVersion(version)))
			rel = strings.ReplaceAll(strings.ReplaceAll(rel, versionMark, version), shortVersionMark, shortVersion(version))
		}
		dst := filepath.Join(home, strings.ReplaceAll(rel, homeMark, home))
		if filepath.Base(rel) == "plan-asks.json" {
			if err := noAskTwice(b, fixtureDir, asks); err != nil {
				return err
			}
		}
		if old, err := os.ReadFile(dst); err == nil {
			if b, err = mergeFile(old, b); err != nil {
				return fmt.Errorf("%s: %s: %w", fixtureDir, rel, err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
}

// noAskTwice refuses two fixtures whose asks have the same id: dund
// numbers them per home (record them in one machine: bin/ux-desk record).
func noAskTwice(b []byte, fixtureDir string, seen map[string]string) error {
	var pa struct {
		Asks    []struct{ ID string } `json:"asks"`
		Decided []struct{ ID string } `json:"decided"`
	}
	if json.Unmarshal(b, &pa) != nil {
		return nil
	}
	for _, a := range append(pa.Asks, pa.Decided...) {
		if other, ok := seen[a.ID]; ok && other != fixtureDir {
			return fmt.Errorf("ask %s is in %s and %s: record them together", a.ID, other, fixtureDir)
		}
		seen[a.ID] = fixtureDir
	}
	return nil
}

// mergeFile merges two copies of an index file: JSON, the later's
// members over the earlier's, arrays joined, numbers the larger.
func mergeFile(old, new []byte) ([]byte, error) {
	if bytes.Equal(old, new) {
		return new, nil
	}
	var a, b any
	if json.Unmarshal(old, &a) != nil || json.Unmarshal(new, &b) != nil {
		return nil, errors.New("two fixtures have this file and it is not JSON to merge")
	}
	out, _ := json.MarshalIndent(mergeJSON(a, b), "", "  ")
	return append(out, '\n'), nil
}

func mergeJSON(a, b any) any {
	switch y := b.(type) {
	case map[string]any:
		x, ok := a.(map[string]any)
		if !ok {
			return b
		}
		out := map[string]any{}
		for k, v := range x {
			out[k] = v
		}
		for k, v := range y {
			if old, ok := out[k]; ok {
				out[k] = mergeJSON(old, v)
			} else {
				out[k] = v
			}
		}
		return out
	case []any:
		x, ok := a.([]any)
		if !ok {
			return b
		}
		out := append([]any{}, x...)
		seen := map[string]bool{}
		for _, v := range x {
			k, _ := json.Marshal(v)
			seen[string(k)] = true
		}
		for _, v := range y {
			if k, _ := json.Marshal(v); !seen[string(k)] {
				out = append(out, v)
			}
		}
		return out
	case float64:
		if x, ok := a.(float64); ok && x > y {
			return x
		}
	}
	return b
}
