package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/dunhome"
	"github.com/iodesystems/dun/internal/outline"
)

// Lean read's outline and node arguments, and write's node
// (docs/outline.md): a file's structure as ids, one part read or replaced
// by its id. The parsing is internal/outline's; this file finds the file,
// the rules layers and the ignore rules, and turns a node read into a
// ranged file_read, so the read's checks, caps and format are the usual.

// outlineMax is the largest file outlined: the whole file is parsed in
// memory.
const outlineMax = 16 << 20

// rulesFile is the rules file's name, in $DUN_HOME and in the workspace's
// .dun/. dun reads it and never writes it.
const rulesFile = "read_tree_rules.json"

// leanOutlineReadDef is read's definition with outline and node.
func leanOutlineReadDef(td llm.ToolDef) llm.ToolDef {
	params, _ := td.Function.Parameters.(map[string]any)
	props, _ := params["properties"].(map[string]any)
	if props == nil {
		return td
	}
	np := make(map[string]any, len(props)+2)
	for k, v := range props {
		np[k] = v
	}
	np["outline"] = map[string]any{"type": "boolean", "description": "The structure, one line a part: id, kind, lines, size. " +
		"A directory: its tree (without outline: one level, as ls). With offset/limit: the parts in those lines; with node: that part's. With grep: only the parts/files that match."}
	np["node"] = map[string]any{"type": "string", "description": "A part's id from outline: its lines."}
	pc := make(map[string]any, len(params))
	for k, v := range params {
		pc[k] = v
	}
	pc["properties"] = np
	td.Function.Parameters = pc
	return td
}

type outlineArgs struct {
	Path    string          `json:"path"`
	Outline json.RawMessage `json:"outline"`
	Node    string          `json:"node"`
	Offset  json.RawMessage `json:"offset"`
	Limit   json.RawMessage `json:"limit"`
	Grep    string          `json:"grep"`
	Pattern string          `json:"pattern"`
	Glob    string          `json:"glob"`
	Context json.RawMessage `json:"context"`

	IgnoreCase json.RawMessage `json:"ignore_case"`
}

// truthy is a boolean argument, as a model sends it: true or "true".
func truthy(raw json.RawMessage) bool {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	return s == "true" || s == "1"
}

func intArg(raw json.RawMessage) int {
	var n int
	_, _ = fmt.Sscan(strings.Trim(strings.TrimSpace(string(raw)), `"`), &n)
	return n
}

// outlineFile is a file (or directory) to outline: where it is, its path
// relative to the workspace for the rules' globs.
type outlineFile struct {
	abs, rel string
	dir      bool
	src      []byte
}

// outlineOpen resolves p inside the workspace and reads it.
func outlineOpen(ft *filetools.Toolset, p string) (outlineFile, error) {
	return outlineOpenAt(ft, nil, p, "outline and node work on files in the workspace")
}

// outlineOpenAt resolves p under route's root and reads it. only, when
// set, are the files a file set (an added file's directory) holds open:
// another one there is refused, as route's read refuses it.
func outlineOpenAt(route *filetools.Toolset, only map[string]bool, p, where string) (outlineFile, error) {
	if strings.TrimSpace(p) == "" {
		return outlineFile{}, fmt.Errorf("a path is needed")
	}
	abs, err := filetools.Under(route.Root(), p)
	if err != nil {
		return outlineFile{}, fmt.Errorf("%v (%s)", err, where)
	}
	if _, open := only[abs]; only != nil && !open {
		return outlineFile{}, fmt.Errorf("%s: only the files added from %s are open (ask the user: /file add %s)", abs, route.Root(), abs)
	}
	f := outlineFile{abs: abs, rel: filepath.ToSlash(p)}
	if r, err := filepath.Rel(resolveExisting(route.Root()), abs); err == nil {
		f.rel = filepath.ToSlash(r)
	}
	st, err := os.Stat(abs)
	if err != nil {
		return f, fmt.Errorf("%s: %v", p, err)
	}
	if st.IsDir() {
		f.dir = true
		return f, nil
	}
	if st.Size() > outlineMax {
		return f, fmt.Errorf("%s is %s, over the %dMB outline limit; read a range or grep it", p, humanBytes(st.Size()), outlineMax>>20)
	}
	if f.src, err = os.ReadFile(abs); err != nil {
		return f, err
	}
	if outline.Binary(f.src) {
		return f, fmt.Errorf("%s is a binary file: no text to outline", p)
	}
	return f, nil
}

func humanBytes(n int64) string { return fmt.Sprintf("%.1fMB", float64(n)/(1<<20)) }

// outlineRules are the rules layers, lowest first: built in, $DUN_HOME's,
// the workspace's. A file that does not load is left out, and the note
// says so the first time this process sees that file with that error.
func outlineRules(workspace string) ([]*outline.Rules, string) {
	layers := []*outline.Rules{&outline.Builtin}
	var notes []string
	for _, f := range []string{filepath.Join(dunhome.Dir(), rulesFile), filepath.Join(workspace, ".dun", rulesFile)} {
		r, err := outline.Load(f)
		if err != nil {
			if _, seen := rulesWarned.LoadOrStore(f+"\x00"+err.Error(), true); !seen {
				notes = append(notes, fmt.Sprintf("[rules file not used: %v. That layer's rules are the defaults until it is fixed]", err))
			}
			continue
		}
		if r != nil {
			layers = append(layers, r)
		}
	}
	return layers, strings.Join(notes, "\n")
}

var rulesWarned sync.Map

// outlineTree parses f, the format a rules glob names first.
func outlineTree(name string, f outlineFile, layers []*outline.Rules) *outline.Tree {
	return outline.Parse(name, f.src, outline.FormatFor(layers, f.rel))
}

// readRouted is a read's path where a plain read of it goes (fileRoute:
// the workspace, the session's tmp dirs, a path the person added), with
// the same access check, so outline, node and a directory's ls are
// allowed wherever read is. out is the refusal read would give.
func readRouted(ctx context.Context, h *Harness, ft *filetools.Toolset, tmp []*filetools.Toolset, tc llm.ToolCall) (route *filetools.Toolset, path string, only map[string]bool, out string) {
	route, args, out, _, sets := h.fileRoute(ctx, ft, tmp, tc.Function.Name, tc.Function.Arguments)
	if out != "" {
		return route, "", nil, out
	}
	if sets != nil {
		only = sets.writable[route] // a file set: its files only
	}
	return route, argPath(args, "path"), only, ""
}

// withLeanOutline answers a read with outline or node. A node read is the
// file_read of the node's lines; the rest pass through.
func withLeanOutline(inner agent.ToolDispatcher, h *Harness, ft *filetools.Toolset, tmp []*filetools.Toolset) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.Function.Name != ft.Name(filetools.Read) {
			return inner(ctx, tc)
		}
		var a outlineArgs
		if json.Unmarshal([]byte(tc.Function.Arguments), &a) != nil {
			return inner(ctx, tc)
		}
		wantOutline, node := truthy(a.Outline), strings.TrimSpace(a.Node)
		if !wantOutline && node == "" {
			if ls, ok := leanList(ctx, ft, tmp, h, a, tc); ok {
				return llm.TextResult(ls), nil
			}
			return inner(ctx, tc)
		}
		route, p, only, out := readRouted(ctx, h, ft, tmp, tc)
		if out != "" {
			return llm.TextResult(out), nil
		}
		f, err := outlineOpenAt(route, only, p, "outline and node work where read does")
		if err != nil {
			return llm.TextResult("ERROR: read: " + err.Error()), nil
		}
		layers, note := outlineRules(h.Workspace())
		g, err := newOutlineGrep(a)
		if err != nil {
			return llm.TextResult("ERROR: read: " + err.Error()), nil
		}
		var text string
		switch {
		case f.dir && node != "":
			return llm.TextResult(fmt.Sprintf("ERROR: read: %s is a directory; node names a part of a file. "+
				"A directory's ids are paths: read one of them", a.Path)), nil
		case f.dir:
			set := dirSettings(layers, f.rel, f.abs)
			if g != nil && wantOutline {
				text = g.dir(a.Path, f.abs, dirEntries(f.abs, set), set)
				break
			}
			text = outline.Render(outline.Dir(a.Path, dirEntries(f.abs, set)), set)
		default:
			tree := outlineTree(a.Path, f, layers)
			set := outline.Resolve(layers, f.rel, tree.Format)
			view := tree
			from, to := 0, 0
			if node != "" {
				n, err := tree.Find(node)
				if err != nil {
					return llm.TextResult("ERROR: read: " + err.Error()), nil
				}
				if !wantOutline {
					// The node's lines, as a ranged read returns them.
					args, _ := json.Marshal(map[string]any{"path": a.Path, "offset": n.Start, "limit": n.End - n.Start + 1})
					tc.Function.Arguments = string(args)
					return inner(ctx, tc)
				}
				view = tree.Sub(n)
				from, to = n.Start, n.End
			} else if off := intArg(a.Offset); off > 0 {
				end := 0
				if lim := intArg(a.Limit); lim > 0 {
					end = off + lim - 1
				}
				view = tree.Window(off, end)
				from, to = off, end
			}
			if g != nil {
				text = g.file(view, set, f.src, from, to)
				break
			}
			text = outline.Render(view, set)
		}
		if note != "" {
			text += "\n" + note
		}
		return llm.TextResult(text), nil
	}
}

// dirSettings are the rules for the directory abs. A directory on the skip
// list, read by its own path, is outlined one level deep.
func dirSettings(layers []*outline.Rules, rel, abs string) outline.Settings {
	set := outline.Resolve(layers, rel, "dir")
	if set.SkipReason(filepath.Base(abs), func(f string) bool { return exists(filepath.Join(abs, f)) }) != "" {
		set.MaxDepth = 1
	}
	return set
}

// leanList is a plain read of a directory, as ls: one level, the tree's
// ignore rules and summary (outline.List). Any directory read may open
// (readRouted); one it may not is read's refusal. ok=false: not that (a
// file, grep or glob): file_read's.
func leanList(ctx context.Context, ft *filetools.Toolset, tmp []*filetools.Toolset, h *Harness, a outlineArgs, tc llm.ToolCall) (string, bool) {
	if a.Grep != "" || a.Pattern != "" || a.Glob != "" || strings.TrimSpace(a.Path) == "" {
		return "", false
	}
	cand := strings.TrimSpace(a.Path)
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(ft.Root(), cand)
	}
	if st, err := os.Stat(cand); err != nil || !st.IsDir() {
		return "", false
	}
	route, p, only, out := readRouted(ctx, h, ft, tmp, tc)
	if out != "" {
		return out, true
	}
	abs, err := filetools.Under(route.Root(), p)
	if err != nil || only != nil { // a file set's directory: read refuses it
		return "", false
	}
	rel := filepath.ToSlash(a.Path)
	if r, err := filepath.Rel(resolveExisting(route.Root()), abs); err == nil {
		rel = filepath.ToSlash(r)
	}
	layers, note := outlineRules(h.Workspace())
	set := dirSettings(layers, rel, abs)
	out = outline.List(outline.Dir(a.Path, dirEntries(abs, set)), set)
	if note != "" {
		out += "\n" + note
	}
	return out, true
}

// dirEntries are the files under dir, as git lists them (tracked, and
// untracked ones .gitignore does not exclude), else a walk that honors
// .gitignore files; other agents' worktree copies left out. A directory
// below dir on the skip list (set.SkipReason) is one entry: what it holds,
// counted (the walk stops counting at skipCountMax).
func dirEntries(dir string, set outline.Settings) []outline.Entry {
	memo := map[string]string{}
	reason := func(rel string) string { // rel: a directory below dir, slash
		if why, ok := memo[rel]; ok {
			return why
		}
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		why := set.SkipReason(filepath.Base(abs), func(f string) bool { return exists(filepath.Join(abs, f)) })
		memo[rel] = why
		return why
	}
	var out []outline.Entry
	if entries, _, ok := gitEntries(dir); ok {
		skipped := map[string]*outline.Entry{}
		subdirs := map[string]map[string]bool{}
		for _, e := range entries {
			if inSkipped(e.rel, workspaceCopies) {
				continue
			}
			top := ""
			for i := 0; i < len(e.rel); i++ {
				if e.rel[i] == '/' && reason(e.rel[:i]) != "" {
					top = e.rel[:i]
					break
				}
			}
			if top == "" {
				out = append(out, outline.Entry{Rel: e.rel, Size: e.size})
				continue
			}
			s := skipped[top]
			if s == nil {
				s = &outline.Entry{Rel: top, Skipped: reason(top)}
				skipped[top] = s
				subdirs[top] = map[string]bool{}
				out = append(out, outline.Entry{Rel: top}) // its place; filled below
			}
			s.Files++
			s.Size += e.size
			for d := filepath.ToSlash(filepath.Dir(e.rel)); d != top && d != "."; d = filepath.ToSlash(filepath.Dir(d)) {
				subdirs[top][d] = true
			}
		}
		for i, e := range out {
			if s := skipped[e.Rel]; s != nil && e.Size == 0 && e.Skipped == "" {
				s.Dirs = len(subdirs[e.Rel])
				out[i] = *s
			}
		}
		return out
	}
	ign := &globRules{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable corner costs that corner
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				ign.addFile("", filepath.Join(p, ".gitignore"))
				return nil
			}
			if ign.matches(rel, true) || workspaceCopies[rel] {
				return filepath.SkipDir
			}
			if why := reason(rel); why != "" {
				e := skipCount(p)
				e.Rel, e.Skipped = rel, why
				out = append(out, e)
				return filepath.SkipDir
			}
			ign.addFile(rel, filepath.Join(p, ".gitignore"))
			return nil
		}
		if !d.Type().IsRegular() || ign.matches(rel, false) {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			out = append(out, outline.Entry{Rel: rel, Size: fi.Size()})
		}
		return nil
	})
	return out
}

// skipCountMax bounds the count of a skipped directory: a node_modules can
// hold a million files.
const skipCountMax = 10000

// skipCount counts what dir holds, up to skipCountMax entries.
func skipCount(dir string) outline.Entry {
	var e outline.Entry
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		if n++; n > skipCountMax {
			e.More = true
			return filepath.SkipAll
		}
		if d.IsDir() {
			e.Dirs++
			return nil
		}
		e.Files++
		if fi, err := d.Info(); err == nil {
			e.Size += fi.Size()
		}
		return nil
	})
	return e
}
