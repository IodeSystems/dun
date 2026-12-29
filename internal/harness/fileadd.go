package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// /file (USER 2026-10-27, scoped 2026-10-28): files and directories outside
// the workspace that dun's file tools may use, switched like /mcp's servers.
// Each scope — global ($DUN_HOME/paths.json), project (its state dir's
// paths.json), session (<session>.paths.json) — may name a path, and for it:
//
//	on     whether it is open (/file off turns it off at a scope)
//	mode   "read" (the default) or "write": a read-only path refuses edits
//	index  whether a directory is searchable (the default): raglit watches it
//	       into an index of its own, switched on in /rag at the same scope
//
// The nearest scope that sets a field decides it: session, then project,
// then global. A file grants that file alone, not its directory. Asked for
// one it has not been given, a file tool answers the model with the command
// for the person to run, and the person sees it on the call's row.
//
// The session's grants used to be a list in <session>.files.json, all of
// them read and write; it is read once into the session's paths.json.

const pathsKind = "paths"

// PathEntry is one scope's say about a path; nil and "" are unset.
type PathEntry struct {
	On    *bool  `json:"on,omitempty"`
	Mode  string `json:"mode,omitempty"`  // "read" or "write"
	Index *bool  `json:"index,omitempty"` // a directory: raglit watches it
	// IndexName is the raglit index it was watched into ("project:name"),
	// once it was.
	IndexName string `json:"index_name,omitempty"`
}

type pathsFile struct {
	Paths map[string]PathEntry `json:"paths,omitempty"`
	// Workspace is this scope's mode for the session's own working tree,
	// "read" or "write" ("" unset): the /file table's first row (USER
	// 2026-10-28). Unset at every scope, dun.json's files.read_only decides.
	Workspace string `json:"workspace,omitempty"`
}

// FilesAside is what the model is told after the user changes which paths the
// file tools may use: every open path with its mode, not just the change. A
// model told only "on" or "taken back" could not tell read from write (USER
// 2026-11-07). An aside: it rides the next turn or tool result, and never
// starts a turn.
func (h *Harness) FilesAside() string {
	write, _ := h.workspaceWrite()
	mode := map[bool]string{true: "read and write", false: "read only"}
	var b strings.Builder
	fmt.Fprintf(&b, "[files] The user changed the paths dun's file tools may use. Now open: the workspace %s (%s)", h.cfg.Workspace, mode[write])
	for _, a := range h.AddedEntries() {
		if a.On {
			fmt.Fprintf(&b, "; %s (%s)", a.Path, mode[a.Write])
		}
	}
	b.WriteString(". Nothing else outside the workspace is open.")
	return b.String()
}

// AddedPath is a path as the scopes decide it.
type AddedPath struct {
	Path      string
	On        bool
	Write     bool
	Index     bool
	IndexName string
	From      string            // the scope that decided On
	Scopes    map[string]string // scope → "on", "off" or ""
	Dir       bool
}

func (h *Harness) pathsFile(scope string) string { return h.switchFile(pathsKind, scope) }

func (h *Harness) loadPaths(scope string) map[string]PathEntry { return h.loadPathsResolved(scope) }

// sessionChain is this session's paths file and each ancestor's, nearest
// first: a sub-agent's session scope resolves through the parent chain, so
// the root's session-scope grants reach it (USER 2026-12-10: the root asked,
// the root's grants are the sub-agent's too — as grantUp already writes).
// A discussion or an artifact chat (6e: a spawned session, Config.Subject)
// reads its spawner's next: a review's discussion keeps its host's
// read-only workspace.
func (h *Harness) sessionChain() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for x := h; x != nil; x = x.parent {
		add(x.pathsFile(mcpserver.ScopeSession))
	}
	if spawner, _ := h.subjectParts(); spawner != "" && h.cfg.SessionFile != "" {
		add(strings.TrimSuffix(filepath.Join(filepath.Dir(h.cfg.SessionFile), spawner+".jsonl"), ".jsonl") + "." + pathsKind + ".json")
	}
	return out
}

// loadPathsResolved reads a scope's paths; the session scope reads the whole
// chain, farthest file first and each nearer one over it: a field the nearer
// file sets decides it, the farther one's otherwise — the nearest-scope rule
// extended up the parent chain. Project and global files are unchanged.
func (h *Harness) loadPathsResolved(scope string) map[string]PathEntry {
	if scope != mcpserver.ScopeSession {
		return h.loadPathsFile(scope).Paths
	}
	h.migrateAdded() // as loadPathsFile does: an old <session>.files.json is read in first
	out := map[string]PathEntry{}
	files := h.sessionChain()
	for i := len(files) - 1; i >= 0; i-- { // farthest first, nearest last over it
		f := readPathsFileAt(files[i])
		for p, e := range f.Paths {
			cur := out[p]
			if e.On != nil {
				cur.On = e.On
			}
			if e.Mode != "" {
				cur.Mode = e.Mode
			}
			if e.Index != nil {
				cur.Index = e.Index
			}
			if e.IndexName != "" {
				cur.IndexName = e.IndexName
			}
			out[p] = cur
		}
	}
	return out
}

func (h *Harness) loadPathsFile(scope string) pathsFile {
	if scope == mcpserver.ScopeSession {
		h.migrateAdded()
	}
	var f pathsFile
	if p := h.pathsFile(scope); p != "" {
		f = readPathsFileAt(p)
	}
	if f.Paths == nil {
		f.Paths = map[string]PathEntry{}
	}
	return f
}

// readPathsFileAt reads one paths file; missing or unreadable is empty.
func readPathsFileAt(p string) pathsFile {
	var f pathsFile
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	if f.Paths == nil {
		f.Paths = map[string]PathEntry{}
	}
	return f
}

// workspaceWrite is whether the file tools may change the working tree, and
// the scope that decided it ("" : dun.json's files.read_only, or the default).
func (h *Harness) workspaceWrite() (write bool, from string) {
	for _, sc := range []string{mcpserver.ScopeSession, mcpserver.ScopeProject, mcpserver.ScopeGlobal} {
		if sc == mcpserver.ScopeSession {
			// The chain, nearest first: a root's session workspace mode
			// reaches its sub-agents like its grants do.
			for _, p := range h.sessionChain() {
				if m := readPathsFileAt(p).Workspace; m != "" {
					return m == "write", sc
				}
			}
			continue
		}
		if p := h.pathsFile(sc); p == "" {
			continue
		}
		if m := h.loadPathsFile(sc).Workspace; m != "" {
			return m == "write", sc
		}
	}
	c := h.cfg.Files
	return c == nil || c.ReadOnly == nil || !*c.ReadOnly, ""
}

// SetWorkspaceMode sets the working tree's mode at scope: "read", "write",
// or "" to unset it there.
func (h *Harness) SetWorkspaceMode(scope, mode string) (string, error) {
	if mode != "read" && mode != "write" && mode != "" {
		return "", fmt.Errorf("mode %q: want read or write", mode)
	}
	if err := h.editPathsFile(scope, func(f *pathsFile) { f.Workspace = mode }); err != nil {
		return "", err
	}
	h.applyTools()
	write, from := h.workspaceWrite()
	what := map[bool]string{true: "read and write", false: "read only"}[write]
	if from == "" {
		from = "dun.json"
	} else {
		from = scopeWords(from)
	}
	return fmt.Sprintf("files: the workspace %s is %s (decided %s)", h.cfg.Workspace, what, from), nil
}

// isWorkspace reports whether p (as typed) names the session's working tree.
func (h *Harness) isWorkspace(p string) bool {
	p = strings.TrimSpace(p)
	if p == "." || p == "./" {
		return true
	}
	abs, err := cleanAdded(p)
	return err == nil && h.cfg.Workspace != "" && abs == filepath.Clean(h.cfg.Workspace)
}

func (h *Harness) editPaths(scope string, edit func(map[string]PathEntry)) error {
	p := h.pathsFile(scope)
	if p == "" {
		return fmt.Errorf("there is no %s scope here (an in-memory session)", scope)
	}
	return h.editPathsFile(scope, func(f *pathsFile) { edit(f.Paths) })
}

func (h *Harness) editPathsFile(scope string, edit func(*pathsFile)) error {
	p := h.pathsFile(scope)
	if p == "" {
		return fmt.Errorf("there is no %s scope here (an in-memory session)", scope)
	}
	f := h.loadPathsFile(scope)
	edit(&f)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	defer h.dropAdded()
	return fsutil.WriteAtomic(p, append(b, '\n'), 0o600)
}

// addedSets is addedWriters' answer, kept until a paths file changes.
// Built once and not changed after: a caller may keep it.
type addedSets struct {
	stamp    string // the paths files' sizes and times when built (pathsStamp)
	ts       []*filetools.Toolset
	readOnly map[*filetools.Toolset]bool            // a directory's toolset: open for reading only
	writable map[*filetools.Toolset]map[string]bool // a file set's toolset: file → open for writing
}

// readOnlyAt reports whether p, routed to t, is open for reading only. A
// toolset that is no grant's (the workspace, tmp) is not.
func (s *addedSets) readOnlyAt(t *filetools.Toolset, p string) bool {
	if w, ok := s.writable[t]; ok {
		write, open := w[filepath.Clean(p)]
		return open && !write // not open at all: the set's Resolve says so
	}
	return s.readOnly[t]
}

// addedNow is the grants as the file tools route them: built once, then
// kept until a paths file changes, here or in another session (Carl
// 2026-12-10: a project or global grant one session got was asked about no
// more in another running one, whose tools still refused the path).
func (h *Harness) addedNow() *addedSets {
	stamp := h.pathsStamp()
	h.addedMu.Lock()
	defer h.addedMu.Unlock()
	if h.added == nil || h.added.stamp != stamp {
		h.added = h.addedWriters()
		h.added.stamp = stamp
	}
	return h.added
}

// pathsStamp is the paths files' sizes and modification times: it changes
// when any is written, by this session or another. The session scope is the
// whole chain, nearest first: once ancestor session files decide a
// sub-agent's grants (sessionChain), a root's grant change must invalidate
// a running child's cache too, not only its own session's file.
func (h *Harness) pathsStamp() string {
	var b strings.Builder
	for _, sc := range []string{mcpserver.ScopeSession, mcpserver.ScopeProject, mcpserver.ScopeGlobal} {
		if sc == mcpserver.ScopeSession {
			files := h.sessionChain()
			if len(files) == 0 {
				b.WriteString("-;")
				continue
			}
			for _, p := range files {
				if st, err := os.Stat(p); err == nil {
					fmt.Fprintf(&b, "%d.%d;", st.Size(), st.ModTime().UnixNano())
					continue
				}
				b.WriteString("-;")
			}
			continue
		}
		p := h.pathsFile(sc)
		if p == "" {
			b.WriteString("-;")
			continue
		}
		st, err := os.Stat(p)
		if err != nil {
			b.WriteString("-;")
			continue
		}
		fmt.Fprintf(&b, "%d.%d;", st.Size(), st.ModTime().UnixNano())
	}
	return b.String()
}

// dropAdded forgets the grants, and the loop guard's run: a call refused
// for want of a grant is the one to try again once it is given.
func (h *Harness) dropAdded() {
	h.addedMu.Lock()
	h.added = nil
	h.addedMu.Unlock()
	h.loop.reset()
}

// statAdded is os.Stat for a path to open, except that a file not there yet
// in a directory that is opens as a file (nil info): the model asked to
// create it.
func statAdded(p string) (os.FileInfo, error) {
	st, err := os.Stat(p)
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		if d, derr := os.Stat(filepath.Dir(p)); derr == nil && d.IsDir() {
			return nil, nil
		}
	}
	return st, err
}

// migrateAdded reads the old <session>.files.json list into the session's
// paths.json, as read-and-write and unindexed (what it granted), once.
func (h *Harness) migrateAdded() {
	if h.cfg.SessionFile == "" {
		return
	}
	old := strings.TrimSuffix(h.cfg.SessionFile, ".jsonl") + ".files.json"
	b, err := os.ReadFile(old)
	if err != nil {
		return
	}
	var list []string
	if json.Unmarshal(b, &list) != nil {
		return
	}
	p := h.pathsFile(mcpserver.ScopeSession)
	var f pathsFile
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	if f.Paths == nil {
		f.Paths = map[string]PathEntry{}
	}
	on, no := true, false
	for _, path := range list {
		if _, ok := f.Paths[path]; !ok {
			f.Paths[path] = PathEntry{On: &on, Mode: "write", Index: &no}
		}
	}
	nb, _ := json.MarshalIndent(f, "", "  ")
	if fsutil.WriteAtomic(p, append(nb, '\n'), 0o600) == nil {
		_ = os.Remove(old)
	}
}

// AddedEntries is every path a scope names, decided, sorted by path.
func (h *Harness) AddedEntries() []AddedPath {
	layers := []struct {
		scope string
		m     map[string]PathEntry
	}{{mcpserver.ScopeSession, h.loadPaths(mcpserver.ScopeSession)}, {mcpserver.ScopeProject, h.loadPaths(mcpserver.ScopeProject)}, {mcpserver.ScopeGlobal, h.loadPaths(mcpserver.ScopeGlobal)}}
	names := map[string]bool{}
	for _, l := range layers {
		for p := range l.m {
			names[p] = true
		}
	}
	var out []AddedPath
	for p := range names {
		a := AddedPath{Path: p, Index: true, Scopes: map[string]string{}}
		onSet, modeSet, idxSet := false, false, false
		for _, l := range layers {
			e, ok := l.m[p]
			if !ok {
				continue
			}
			if e.On != nil {
				a.Scopes[l.scope] = map[bool]string{true: "on", false: "off"}[*e.On]
				if !onSet {
					a.On, a.From, onSet = *e.On, l.scope, true
				}
			}
			if e.Mode != "" && !modeSet {
				a.Write, modeSet = e.Mode == "write", true
			}
			if e.Index != nil && !idxSet {
				a.Index, idxSet = *e.Index, true
			}
			if a.IndexName == "" {
				a.IndexName = e.IndexName
			}
		}
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			a.Dir = true
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// AddedPaths is the paths open to the file tools, sorted.
func (h *Harness) AddedPaths() []string {
	var out []string
	for _, a := range h.AddedEntries() {
		if a.On {
			out = append(out, a.Path)
		}
	}
	return out
}

// PathOptions is /file add's flags.
type PathOptions struct {
	Write   bool
	NoIndex bool
}

// AddPath opens p at scope: on, read (or write), indexed unless NoIndex.
func (h *Harness) AddPath(p, scope string, o PathOptions) (string, error) {
	abs, err := cleanAdded(p)
	if err != nil {
		return "", err
	}
	st, err := statAdded(abs)
	if err != nil {
		return "", fmt.Errorf("%s: %v", p, err)
	}
	isDir := st != nil && st.IsDir()
	on := true
	mode := "read"
	if o.Write {
		mode = "write"
	}
	idx := !o.NoIndex && isDir
	if err := h.editPaths(scope, func(m map[string]PathEntry) {
		e := m[abs]
		e.On, e.Mode, e.Index = &on, mode, &idx
		m[abs] = e
	}); err != nil {
		return "", err
	}
	h.applyTools()
	what := "the file"
	if isDir {
		what = "the directory, and everything under it,"
	}
	msg := fmt.Sprintf("files: %s — %s open to dun's file tools for %s, %s", abs, strings.TrimPrefix(what, "the "), scopeWords(scope),
		map[bool]string{true: "read and write", false: "read only (/file mode " + abs + " write lets dun change it)"}[o.Write])
	if isDir {
		msg += " · " + h.indexPath(abs, scope, idx)
	}
	return msg + " · /file remove " + abs + " takes it back", nil
}

// RemovePath unsets p at scope.
func (h *Harness) RemovePath(p, scope string) (string, error) {
	abs, err := cleanAdded(p)
	if err != nil {
		return "", err
	}
	had := false
	name := ""
	if err := h.editPaths(scope, func(m map[string]PathEntry) {
		var e PathEntry
		e, had = m[abs]
		name = e.IndexName
		delete(m, abs)
	}); err != nil {
		return "", err
	}
	if !had {
		return "", fmt.Errorf("%s is not added for %s (/file lists them)", abs, scopeWords(scope))
	}
	if name != "" {
		_, _, _, _ = h.SetIndex(context.Background(), mcpserver.ServerDocs, name, scope, nil)
	}
	h.applyTools()
	return "files: " + abs + " taken back for " + scopeWords(scope), nil
}

// SetPathOn turns p on or off at scope (off keeps its other settings).
func (h *Harness) SetPathOn(p, scope string, on bool) (string, error) {
	abs, err := cleanAdded(p)
	if err != nil {
		return "", err
	}
	if err := h.editPaths(scope, func(m map[string]PathEntry) {
		e := m[abs]
		e.On = &on
		m[abs] = e
	}); err != nil {
		return "", err
	}
	h.applyTools()
	return fmt.Sprintf("files: %s %s for %s", abs, map[bool]string{true: "on", false: "off"}[on], scopeWords(scope)), nil
}

// SetPathMode sets p's mode, "read" or "write", at scope.
func (h *Harness) SetPathMode(p, scope, mode string) (string, error) {
	if mode != "read" && mode != "write" {
		return "", fmt.Errorf("mode %q: want read or write", mode)
	}
	if h.isWorkspace(p) {
		return h.SetWorkspaceMode(scope, mode)
	}
	abs, err := cleanAdded(p)
	if err != nil {
		return "", err
	}
	if err := h.editPaths(scope, func(m map[string]PathEntry) {
		e := m[abs]
		e.Mode = mode
		m[abs] = e
	}); err != nil {
		return "", err
	}
	h.applyTools()
	return fmt.Sprintf("files: %s is %s for %s", abs, map[string]string{"read": "read only", "write": "read and write"}[mode], scopeWords(scope)), nil
}

// SetPathIndex sets whether directory p is indexed, at scope.
func (h *Harness) SetPathIndex(p, scope string, on bool) (string, error) {
	abs, err := cleanAdded(p)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s: only a directory is indexed", abs)
	}
	if err := h.editPaths(scope, func(m map[string]PathEntry) {
		e := m[abs]
		e.Index = &on
		m[abs] = e
	}); err != nil {
		return "", err
	}
	return "files: " + abs + " · " + h.indexPath(abs, scope, on), nil
}

// indexPath watches directory abs into its own raglit index and switches it
// on in /rag at scope, or switches it off there. It says what happened; a
// failure to index does not take the path back.
func (h *Harness) indexPath(abs, scope string, on bool) string {
	var name string
	for _, a := range h.AddedEntries() {
		if a.Path == abs {
			name = a.IndexName
		}
	}
	if !on {
		if name == "" {
			return "not indexed"
		}
		if _, _, _, err := h.SetIndex(context.Background(), mcpserver.ServerDocs, name, scope, ptrBool(false)); err != nil {
			return "not indexed (" + err.Error() + ")"
		}
		return "not searched: " + name + " off in /rag for " + scopeWords(scope) + " (its index is kept)"
	}
	if name == "" {
		idx, _, err := h.WatchDir(context.Background(), mcpserver.ServerDocs, abs, pathIndexName(abs))
		if err != nil {
			return "not indexed: " + err.Error()
		}
		if s, err := h.knownServer(mcpserver.ServerDocs); err == nil {
			name = h.ownProject(s) + ":" + idx
		}
		_ = h.editPaths(scope, func(m map[string]PathEntry) {
			e := m[abs]
			e.IndexName = name
			m[abs] = e
		})
	}
	if _, _, _, err := h.SetIndex(context.Background(), mcpserver.ServerDocs, name, scope, ptrBool(true)); err != nil {
		return "indexed as " + name + ", but not switched on: " + err.Error()
	}
	return "indexed as " + name + " (raglit keeps it fresh), on in /rag for " + scopeWords(scope)
}

// pathIndexName is the index a directory is watched into: its name and a
// short hash of its path, so two directories of one name do not share one.
func pathIndexName(abs string) string {
	sum := sha256.Sum256([]byte(abs))
	return "file-" + mcpserver.NormalizeProject(filepath.Base(abs)) + "-" + hex.EncodeToString(sum[:3])
}

func ptrBool(b bool) *bool { return &b }

func cleanAdded(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("which file or directory? /file add <path>")
	}
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[2:])
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if abs == "/" {
		return "", fmt.Errorf("not the whole filesystem")
	}
	return abs, nil
}

// addedWriters is a toolset per open directory, and one per directory
// holding open files, held to those files; configured like the workspace's.
// A directory's toolset is read only or not as a whole; a file set's mode
// is each file's own (writable): one file open for writing does not open
// its neighbours, which a read prompt (fileaccess.go) leaves open read only.
// An edit or a write to a path open for reading only is refused (withFiles).
func (h *Harness) addedWriters() *addedSets {
	s := &addedSets{readOnly: map[*filetools.Toolset]bool{}, writable: map[*filetools.Toolset]map[string]bool{}}
	cfg, ok := h.filesConfig()
	if !ok {
		return s
	}
	var dirs []AddedPath
	files := map[string]map[string]bool{} // directory → its open files → write
	for _, a := range h.AddedEntries() {
		if !a.On {
			continue
		}
		st, err := statAdded(a.Path)
		switch {
		case err != nil:
		case st != nil && st.IsDir():
			dirs = append(dirs, a)
		default:
			d := filepath.Dir(a.Path)
			if files[d] == nil {
				files[d] = map[string]bool{}
			}
			files[d][a.Path] = a.Write
		}
	}
	add := func(root string, resolve func(string) (string, error)) *filetools.Toolset {
		c := cfg
		c.ExtraIgnore, c.Root, c.Resolve = nil, root, resolve
		ts, err := filetools.New(c)
		if err != nil {
			return nil
		}
		s.ts = append(s.ts, ts)
		return ts
	}
	for _, d := range dirs {
		root := d.Path
		if ts := add(root, func(rel string) (string, error) { return filetools.Under(root, rel) }); ts != nil {
			s.readOnly[ts] = !d.Write
		}
	}
	for d, set := range files {
		root, allowed := d, set
		ts := add(root, func(rel string) (string, error) {
			got, err := filetools.Under(root, rel)
			if _, open := allowed[got]; err == nil && !open {
				return "", fmt.Errorf("%s: only the files added from %s are open (ask the user: /file add %s)", got, root, got)
			}
			return got, err
		})
		if ts != nil {
			s.writable[ts] = allowed
		}
	}
	return s
}

// pathsSwitchKind is /file's table: every path a scope names, on, off or
// unset at each scope; its mode and index in the row.
func (h *Harness) pathsSwitchKind() switchKind {
	return switchKind{name: pathsKind, slash: "file", view: h.pathsView, set: h.setPathSwitch}
}

func (h *Harness) pathsView() SwitchView {
	v := SwitchView{Kind: pathsKind, Slash: "file", Modes: map[string]string{}}
	// The working tree first: always open, its mode switchable.
	if ws := h.cfg.Workspace; ws != "" {
		write, from := h.workspaceWrite()
		src := map[bool]string{true: "read and write", false: "read"}[write] + " · this workspace, always open"
		if from == "" {
			src += " · mode from dun.json"
		}
		v.Items = append(v.Items, SwitchState{SwitchItem: SwitchItem{Name: filepath.Clean(ws), Source: src}, On: true, From: from})
	}
	for _, a := range h.AddedEntries() {
		src := "read"
		if a.Write {
			src = "read and write"
		}
		if a.Dir {
			if a.Index {
				src += " · indexed"
				if a.IndexName != "" {
					src += " (" + a.IndexName + ")"
				}
			} else {
				src += " · not indexed"
			}
		} else {
			src += " · a file"
		}
		v.Items = append(v.Items, SwitchState{
			SwitchItem: SwitchItem{Name: a.Path, Source: src},
			On:         a.On, From: a.From,
			Global: a.Scopes[mcpserver.ScopeGlobal], Project: a.Scopes[mcpserver.ScopeProject], Session: a.Scopes[mcpserver.ScopeSession],
		})
	}
	v.Status = []string{"/file add <path> [--global|--project|--session] [--write] [--no-index] · /file mode <path> read|write · /file index <path> on|off",
		"the nearest scope that says decides · ctrl+g/p/s on → off → unset · / or ~ starts a path to add"}
	return v
}

// setPathSwitch is the table's switch on a path at scope: on, off, or unset
// (nil: the scope no longer names it).
func (h *Harness) setPathSwitch(name, scope string, on *bool) (string, error) {
	if h.isWorkspace(name) {
		return "", fmt.Errorf("the workspace is always open — ctrl+w, or /file mode . read|write, sets what the tools may do in it")
	}
	if on == nil {
		return h.RemovePath(name, scope)
	}
	return h.SetPathOn(name, scope, *on)
}
