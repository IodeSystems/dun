package harness

import (
	"context"
	"encoding/json"
	"fmt"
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
		"A directory: its tree (without outline: one level, as ls). With offset/limit: the parts in those lines; with node: that part's."}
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
	if strings.TrimSpace(p) == "" {
		return outlineFile{}, fmt.Errorf("a path is needed")
	}
	abs, err := filetools.Under(ft.Root(), p)
	if err != nil {
		return outlineFile{}, fmt.Errorf("%v (outline and node work on files in the workspace)", err)
	}
	f := outlineFile{abs: abs, rel: filepath.ToSlash(p)}
	if r, err := filepath.Rel(resolveExisting(ft.Root()), abs); err == nil {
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

// withLeanOutline answers a read with outline or node. A node read is the
// file_read of the node's lines; the rest pass through.
func withLeanOutline(inner agent.ToolDispatcher, h *Harness, ft *filetools.Toolset) agent.ToolDispatcher {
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
			if ls, ok := leanList(ft, h, a); ok {
				return llm.TextResult(ls), nil
			}
			return inner(ctx, tc)
		}
		f, err := outlineOpen(ft, a.Path)
		if err != nil {
			return llm.TextResult("ERROR: read: " + err.Error()), nil
		}
		layers, note := outlineRules(h.Workspace())
		var text string
		switch {
		case f.dir && node != "":
			return llm.TextResult(fmt.Sprintf("ERROR: read: %s is a directory; node names a part of a file. "+
				"A directory's ids are paths: read one of them", a.Path)), nil
		case f.dir:
			tree := outline.Dir(a.Path, dirEntries(f.abs))
			text = outline.Render(tree, outline.Resolve(layers, f.rel, "dir"))
		default:
			tree := outlineTree(a.Path, f, layers)
			set := outline.Resolve(layers, f.rel, tree.Format)
			view := tree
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
			} else if off := intArg(a.Offset); off > 0 {
				end := 0
				if lim := intArg(a.Limit); lim > 0 {
					end = off + lim - 1
				}
				view = tree.Window(off, end)
			}
			text = outline.Render(view, set)
		}
		if note != "" {
			text += "\n" + note
		}
		return llm.TextResult(text), nil
	}
}

// leanList is a plain read of a workspace directory, as ls: one level,
// the tree's ignore rules and summary (outline.List). ok=false: not that
// (a file, grep or glob, a path outside the workspace): file_read's.
func leanList(ft *filetools.Toolset, h *Harness, a outlineArgs) (string, bool) {
	if a.Grep != "" || a.Pattern != "" || a.Glob != "" || strings.TrimSpace(a.Path) == "" {
		return "", false
	}
	abs, err := filetools.Under(ft.Root(), a.Path)
	if err != nil {
		return "", false
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", false
	}
	rel := filepath.ToSlash(a.Path)
	if r, err := filepath.Rel(resolveExisting(ft.Root()), abs); err == nil {
		rel = filepath.ToSlash(r)
	}
	layers, note := outlineRules(h.Workspace())
	out := outline.List(outline.Dir(a.Path, dirEntries(abs)), outline.Resolve(layers, rel, "dir"))
	if note != "" {
		out += "\n" + note
	}
	return out, true
}

// dirEntries are the files under dir, as git lists them (tracked, and
// untracked ones .gitignore does not exclude), else a walk that honors
// .gitignore files; other agents' worktree copies left out.
func dirEntries(dir string) []outline.Entry {
	entries, _, ok := gitEntries(dir)
	if !ok {
		entries, _, _ = walkEntries(dir, &globRules{}, &globRules{}, &junkJudge{ws: dir, memo: map[string]string{}})
	}
	out := make([]outline.Entry, 0, len(entries))
	for _, e := range entries {
		if inSkipped(e.rel, workspaceCopies) {
			continue
		}
		out = append(out, outline.Entry{Rel: e.rel, Size: e.size})
	}
	return out
}
