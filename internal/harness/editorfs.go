package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"
)

// dun's read and write through the ACP editor's fs (fs/read_text_file,
// fs/write_text_file), when a scope maps them (/mcp map fs) and the editor
// offers them. Off by default: a read through the editor shows a buffer's
// unsaved text, which bash and the tests do not see, and a write the editor
// takes replaces a buffer the person has not saved.
//
// The disk stays the truth. A read runs as before (its access checks, the
// overwrite guard's record); when the editor's text differs from the
// disk's, the result is the editor's, and says so. A write runs as before
// (checks, the disk, then the post-edit diagnostics outside this); then the
// editor is sent the new text, so the IDE has it in its buffer and history.
// A failed editor call leaves the disk's result, with a note. Only paths in
// the editor's workspace (the offer's cwd) go through the editor.

// fsModes are /mcp map fs's values: what goes through the editor.
var fsModes = map[string][2]bool{"off": {false, false}, "read": {true, false}, "write": {false, true}, "both": {true, true}}

// editorFSMode is the nearest scope's fs mode and that scope ("default":
// none sets one; the mode is off).
func (h *Harness) editorFSMode() (mode, from string) {
	for _, sc := range editorScopes {
		if p := h.loadEditorPrefs(sc); p.FS != "" {
			return p.FS, sc
		}
	}
	return "off", "default"
}

// editorFSOn says whether read and write go through the editor now, and
// the editor's workspace.
// A sub-agent's are its root session's.
func (h *Harness) editorFSOn() (read, write bool, cwd string) {
	for h.parent != nil {
		h = h.parent
	}
	if h.cfg.EditorFS == nil {
		return false, false, ""
	}
	o, ok := h.EditorOffer()
	if !ok || o.Cwd == "" {
		return false, false, ""
	}
	mode, _ := h.editorFSMode()
	m := fsModes[mode]
	return m[0] && o.ReadText, m[1] && o.WriteText, o.Cwd
}

// editorFSCmd is /mcp map fs and /mcp unmap fs: args after "fs".
func (h *Harness) editorFSCmd(verb, scope string, args []string) string {
	p := h.loadEditorPrefs(scope)
	switch {
	case verb == "unmap" && len(args) == 0:
		p.FS = "off"
	case verb == "map" && len(args) == 1 && args[0] == "unset":
		p.FS = ""
	case verb == "map" && len(args) == 1 && args[0] != "off":
		if _, ok := fsModes[args[0]]; !ok {
			return mapUsage
		}
		p.FS = args[0]
	default:
		return mapUsage
	}
	path, err := h.saveEditorPrefs(scope, p)
	if err != nil {
		return "mcp " + verb + ": " + err.Error()
	}
	return "fs: " + cmpOr(p.FS, "unset") + " at " + scope + " scope · saved in " + path + "\n" + h.editorFSLines()
}

// editorFSLines are /acp's fs rows.
func (h *Harness) editorFSLines() string {
	o, _ := h.EditorOffer()
	mode, from := h.editorFSMode()
	m := fsModes[mode]
	row := func(name string, offered, mapped bool, tool, arg string) string {
		switch {
		case !offered:
			return fmt.Sprintf("  %-9s %-11s dun's %s: the disk", name, "not offered", tool)
		case !mapped:
			return fmt.Sprintf("  %-9s %-11s dun's %s: the disk (%s, %s) · /mcp map fs %s goes through the editor", name, "offered", tool, mode, from, arg)
		case h.cfg.EditorFS == nil:
			return fmt.Sprintf("  %-9s %-11s dun's %s: the disk (%s, %s, but this engine has no bridge to the editor)", name, "offered", tool, mode, from)
		}
		return fmt.Sprintf("  %-9s %-11s dun's %s: through the editor (%s, %s), the disk if it fails · /mcp unmap fs", name, "offered", tool, mode, from)
	}
	return row("fs read", o.ReadText, m[0], "read", "read") + "\n" + row("fs write", o.WriteText, m[1], "write", "write")
}

// inEditor says whether abs is in the editor's workspace cwd.
func inEditor(cwd, abs string) bool {
	rel, err := filepath.Rel(filepath.Clean(cwd), filepath.Clean(abs))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// withEditorFS runs read and write through the editor when they are
// mapped (above). Inside withFiles' caller: the file access checks and the
// toolset run first, as for any call.
func withEditorFS(inner agent.ToolDispatcher, h *Harness, ft *filetools.Toolset) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		bare := ft.Bare(tc.Function.Name)
		if bare != filetools.Read && bare != filetools.Write && bare != filetools.Edit {
			return inner(ctx, tc)
		}
		read, write, cwd := h.editorFSOn()
		if (bare == filetools.Read && !read) || (bare != filetools.Read && !write) {
			return inner(ctx, tc)
		}
		var args map[string]any
		if json.Unmarshal([]byte(tc.Function.Arguments), &args) != nil {
			return inner(ctx, tc)
		}
		p, _ := args["path"].(string)
		p = strings.TrimSpace(p)
		if p == "" {
			return inner(ctx, tc)
		}
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(ft.Root(), p)
		}
		abs = filepath.Clean(abs)
		if !inEditor(cwd, abs) {
			return inner(ctx, tc)
		}
		if bare == filetools.Read {
			for k := range args {
				if k != "path" && k != "offset" && k != "limit" {
					return inner(ctx, tc) // grep, at, an outline, a node: the disk's
				}
			}
		}
		out, err := inner(ctx, tc)
		if err != nil || strings.HasPrefix(out.Text, "ERROR") || len(out.Parts) > 0 {
			return out, err
		}
		disk, derr := os.ReadFile(abs)
		if derr != nil || len(disk) > editorFSMax {
			return out, err // a file past the cap: its text would ride one event line both ways
		}
		if bare != filetools.Read {
			if _, ferr := h.editorFSCall(ctx, "write", abs, string(disk)); ferr != nil {
				text := "\n[the editor was not sent this write (" + oneLine(ferr.Error(), 200) + "): the file is written on disk; the editor may ask to reload it]"
				out.Text += text
				// The note rides the tool_result event too, as the model got it.
				h.toolCur.appendShown(tc.ID, text)
			}
			return out, err
		}
		text, ferr := h.editorFSCall(ctx, "read", abs, "")
		switch {
		case ferr != nil:
			t := "\n[the editor's copy was not read (" + oneLine(ferr.Error(), 200) + "): this is the file on disk]"
			out.Text += t
			// The note rides the tool_result event too, as the model got it.
			h.toolCur.appendShown(tc.ID, t)
		case text != string(disk):
			display, rerr := filepath.Rel(ft.Root(), abs)
			if rerr != nil {
				display = abs
			}
			offset, _ := args["offset"].(float64)
			limit, _ := args["limit"].(float64)
			out.Text = numberedText(display, text, int(offset), int(limit)) +
				"\n[the editor's buffer: it has changes not saved to disk; bash, the tests and write's {old, new} see the disk]"
		}
		return out, err
	}
}

// editorFSMax is the largest file that goes through the editor: the text
// rides an event line to the bridge or back (dund and the engine read lines
// of up to 8 MiB).
const editorFSMax = 1 << 20

// editorReadMax bounds the editor's text shown in one read, as the
// toolset's ranged reads are bounded.
const editorReadMax = 100 << 10

// numberedText is text as the read tool shows a file: a header, then the
// lines numbered (offset from 1, negative from the end; limit lines).
func numberedText(display, text string, offset, limit int) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		return display + ": empty (0 bytes)"
	}
	total := len(lines)
	start := 1
	switch {
	case offset < 0:
		start = max(1, total+offset+1)
	case offset > total:
		return fmt.Sprintf("ERROR: offset %d is past the end of %s, which has %d lines (the editor's buffer)", offset, display, total)
	case offset > 0:
		start = offset
	}
	end := total
	if limit > 0 {
		end = min(total, start+limit-1)
	}
	var b strings.Builder
	used, last := 0, start-1
	for i := start; i <= end; i++ {
		s := strings.TrimSuffix(lines[i-1], "\r")
		if used+len(s) > editorReadMax && last >= start {
			break
		}
		used += len(s)
		b.WriteString(strconv.Itoa(i) + "\t" + s + "\n")
		last = i
	}
	head := fmt.Sprintf("%s: lines %d-%d of %d\n", display, start, last, total)
	if start == 1 && last == total {
		head = fmt.Sprintf("%s: %d lines\n", display, total)
	}
	out := head + strings.TrimRight(b.String(), "\n")
	if last < end {
		out += fmt.Sprintf("\n[cut: %s has %d lines. Continue with offset=%d]", display, total, last+1)
	}
	return out
}

// editorFSCall is the root session's EditorFS.
func (h *Harness) editorFSCall(ctx context.Context, op, path, content string) (string, error) {
	for h.parent != nil {
		h = h.parent
	}
	return h.cfg.EditorFS(ctx, op, path, content)
}
