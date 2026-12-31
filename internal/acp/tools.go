package acp

import (
	"fmt"
	"path/filepath"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// A dun tool call as an ACP tool call: its kind (the editor's icon), a
// title, the files it names (locations, the editor follows them), and at its
// result the text and the file edits as diff content.

// toolKinds maps dun's tool names to ACP's kinds. A name not here is
// "other"; an MCP server's tool ("<server>__<tool>") is looked up by its own
// name. bash, read and write are dun's names, which the engine sends as
// exec, file_read and file_write/file_edit (harness clientToolName); an
// older engine sent them as they are.
var toolKinds = map[string]sdk.ToolKind{
	"file_read": sdk.ToolKindRead, "node_read": sdk.ToolKindRead, "file_list": sdk.ToolKindRead,
	"file_edit": sdk.ToolKindEdit, "file_write": sdk.ToolKindEdit, "node_edit": sdk.ToolKindEdit, "node_refactor": sdk.ToolKindEdit,
	"file_delete": sdk.ToolKindDelete, "node_delete": sdk.ToolKindDelete,
	"file_move": sdk.ToolKindMove, "node_rename_file": sdk.ToolKindMove,
	"file_grep": sdk.ToolKindSearch, "node_query": sdk.ToolKindSearch, "search": sdk.ToolKindSearch,
	"docs_search": sdk.ToolKindSearch, "lookup": sdk.ToolKindSearch,
	"exec": sdk.ToolKindExecute, "eval": sdk.ToolKindExecute,
	"recap": sdk.ToolKindThink, "asks": sdk.ToolKindThink, "plan_add": sdk.ToolKindThink, "plan_update": sdk.ToolKindThink,
	"plan_close": sdk.ToolKindThink, "plan_show": sdk.ToolKindThink,
	"fetch": sdk.ToolKindFetch, "web_fetch": sdk.ToolKindFetch,
	"bash": sdk.ToolKindExecute, "read": sdk.ToolKindRead, "write": sdk.ToolKindEdit,
}

// toolKind is a call's kind: its tool's, and for a shell command that runs
// dunctl, the dunctl command's (dunctlKind).
func toolKind(name string, args map[string]any) sdk.ToolKind {
	if name == "exec" || name == "bash" {
		if k, ok := dunctlKind(argCommand(args)); ok {
			return k
		}
	}
	return nameKind(name)
}

func nameKind(name string) sdk.ToolKind {
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	if k, ok := toolKinds[name]; ok {
		return k
	}
	if strings.HasSuffix(name, "_search") {
		return sdk.ToolKindSearch
	}
	return sdk.ToolKindOther
}

func argCommand(args map[string]any) string {
	s, _ := args["command"].(string)
	return s
}

// dunctlKind is the kind of a command line that is a dunctl command (docs/
// sessions.md "Commands"): plan, recap and agent are dun's bookkeeping
// (think); bash works on jobs (execute); mcp <server> <tool> is its tool's
// kind. ok=false: not dunctl, or a dunctl command not named here.
func dunctlKind(cmd string) (sdk.ToolKind, bool) {
	f := strings.Fields(cmd)
	if len(f) < 2 || filepath.Base(f[0]) != "dunctl" {
		return "", false
	}
	switch f[1] {
	case "plan", "recap", "agent":
		return sdk.ToolKindThink, true
	case "bash":
		return sdk.ToolKindExecute, true
	case "mcp":
		if len(f) < 4 || strings.HasPrefix(f[3], "-") {
			return sdk.ToolKindOther, true
		}
		return nameKind(f[3]), true
	}
	return "", false
}

// titleArgs are the arguments a title shows, the first one present.
var titleArgs = []string{"command", "path", "file", "node", "query", "pattern", "to", "question", "code"}

// titleNames are the names a title gives tools: exec runs bash.
var titleNames = map[string]string{"exec": "bash"}

// toolTitle is the tool's name and its main argument, on one line.
func toolTitle(tool string, args map[string]any, cwd string) string {
	if c, _ := args["command"].(string); c != "" {
		if q := dunctlAskQuestion(c); q != "" {
			return "Asked you: " + clip(q, 80)
		}
		if u := dunctlProposeUse(c); u != "" {
			return "Proposed: " + clip(u, 80)
		}
	}
	if n, ok := titleNames[tool]; ok {
		tool = n
	}
	for _, k := range titleArgs {
		s, _ := args[k].(string)
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if k == "path" || k == "file" || k == "to" {
			if isPlanFile(s) {
				return tool + ": the plan"
			}
			if rel, err := filepath.Rel(cwd, s); err == nil && filepath.IsAbs(s) && !strings.HasPrefix(rel, "..") {
				s = rel
			}
		}
		s, _, _ = strings.Cut(s, "\n")
		if r := []rune(s); len(r) > 80 {
			s = string(r[:79]) + "…"
		}
		return tool + ": " + s
	}
	return tool
}

// isPlanFile reports whether path p is a session's plan file, $DUN_PLAN:
// <session root>/<agent>-<id>/plan.md (plansvc.SessionDir). Its title says
// "the plan": its path is a timestamped directory the person never chose,
// and the walks found it the loudest thing on a finished screen.
func isPlanFile(p string) bool {
	if p == "$DUN_PLAN" {
		return true
	}
	return filepath.IsAbs(p) && filepath.Base(p) == "plan.md" && filepath.Dir(filepath.Dir(p)) == plansvc.SessionRoot()
}

// locationArgs are the arguments that name a file.
var locationArgs = []string{"path", "file", "to", "node"}

// toolLocations are the files a call's arguments name, absolute (a relative
// path is under cwd); a node ("file#Symbol") names its file.
func toolLocations(args map[string]any, cwd string) []sdk.ToolCallLocation {
	var out []sdk.ToolCallLocation
	seen := map[string]bool{}
	for _, k := range locationArgs {
		s, _ := args[k].(string)
		if k == "node" {
			s, _, _ = strings.Cut(s, "#")
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.ContainsAny(s, "\n*?") {
			continue
		}
		if !filepath.IsAbs(s) {
			if cwd == "" {
				continue
			}
			s = filepath.Join(cwd, s)
		}
		s = filepath.Clean(s)
		if !seen[s] {
			seen[s] = true
			out = append(out, sdk.ToolCallLocation{Path: s})
		}
	}
	return out
}

// startCall is a tool_call update for a call that began.
func startCall(c *proto.ToolCall, cwd string) sdk.SessionUpdate {
	status := sdk.ToolCallStatusInProgress // a release's engine, a replayed call: it runs now
	if c.Pending {
		status = sdk.ToolCallStatusPending // until its tool_started (startedCall)
	}
	opts := []sdk.ToolCallStartOpt{
		sdk.WithStartKind(toolKind(c.Tool, c.Args)),
		sdk.WithStartName(c.Tool),
		sdk.WithStartStatus(status),
	}
	if l := toolLocations(c.Args, cwd); len(l) > 0 {
		opts = append(opts, sdk.WithStartLocations(l))
	}
	if c.Args != nil {
		opts = append(opts, sdk.WithStartRawInput(c.Args))
	}
	return sdk.StartToolCall(sdk.ToolCallId(c.CallID), callTitle(c, cwd), opts...)
}

// callTitle is a call's title: its title_for_user, the line the model wrote
// for the person watching, when it sent one; else the tool and its main
// argument (toolTitle). The arguments stay in rawInput either way.
func callTitle(c *proto.ToolCall, cwd string) string {
	if s := strings.TrimSpace(c.TitleForUser); s != "" {
		return s
	}
	return toolTitle(c.Tool, c.Args, cwd)
}

// startedCall is the tool_call_update for a pending call's dispatch: it
// runs now. The desk times the call from it.
func startedCall(p *proto.ToolStarted) sdk.SessionUpdate {
	return sdk.UpdateToolCall(sdk.ToolCallId(p.CallID), sdk.WithUpdateStatus(sdk.ToolCallStatusInProgress))
}

// endCall is the tool_call_update for a call's result: completed or
// failed, its text, and a diff per file it changed.
func endCall(r *proto.ToolResult) sdk.SessionUpdate {
	status := sdk.ToolCallStatusCompleted
	if r.IsError {
		status = sdk.ToolCallStatusFailed
	}
	return sdk.UpdateToolCall(sdk.ToolCallId(r.CallID),
		sdk.WithUpdateStatus(status),
		sdk.WithUpdateContent(resultContent(r.Result, r.Edits)))
}

// resultContent is a result's text, then its edits: a diff for each file
// with texts, a line of text for each one whose texts were left out.
func resultContent(result string, edits []proto.FileEdit) []sdk.ToolCallContent {
	var out []sdk.ToolCallContent
	if strings.TrimSpace(result) != "" {
		out = append(out, sdk.ToolContent(sdk.TextBlock(result)))
	}
	for _, e := range edits {
		switch {
		case e.Skipped != "":
			out = append(out, sdk.ToolContent(sdk.TextBlock(fmt.Sprintf("%s changed; no diff (%s)", e.Path, e.Skipped))))
		case e.Created:
			out = append(out, sdk.ToolDiffContent(e.Path, e.NewText))
		default:
			out = append(out, sdk.ToolDiffContent(e.Path, e.NewText, e.OldText))
		}
	}
	return out
}

// dunctlAskQuestion is the question a `dunctl ask "…" --tldr …` command
// asks the person, "" for any other command. Its call's title says that
// question (the side bar's line under a session, any editor's card)
// rather than the command and its flags: "bash: dunctl ask "Which
// greeting… --tldr …" read as a command the person had to run (Carl's
// first desk round, 2026-12-19).
func dunctlAskQuestion(cmd string) string {
	i := strings.Index(cmd, "dunctl ask ")
	if i < 0 || (i > 0 && !strings.ContainsRune(" \t;&|(", rune(cmd[i-1]))) {
		return ""
	}
	return shellWord(cmd[i+len("dunctl ask "):])
}

// dunctlProposeUse is what a `dunctl propose … --use "…"` command puts to
// the person (its use, the proposal's question), "" for any other
// command: its title says that, as an ask's says its question (the
// desk-proposals walk's first round showed "bash: dunctl propose --n…").
func dunctlProposeUse(cmd string) string {
	i := strings.Index(cmd, "dunctl propose ")
	if i < 0 || (i > 0 && !strings.ContainsRune(" \t;&|(", rune(cmd[i-1]))) {
		return ""
	}
	rest := cmd[i:]
	for _, flag := range []string{" --use=", " --use "} {
		if j := strings.Index(rest, flag); j >= 0 {
			return shellWord(rest[j+len(flag):])
		}
	}
	return ""
}

// shellWord is the first shell word of s (quoted or bare, its quotes off),
// on one line; "" for a flag.
func shellWord(s string) string {
	rest := strings.TrimLeft(s, " \t")
	var b strings.Builder
	for j := 0; j < len(rest); j++ {
		ch := rest[j]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\n':
			j = len(rest)
		case ch == '\'':
			k := strings.IndexByte(rest[j+1:], '\'')
			if k < 0 {
				k = len(rest) - j - 1
			}
			b.WriteString(rest[j+1 : j+1+k])
			j += k + 1
		case ch == '"':
			for j++; j < len(rest) && rest[j] != '"'; j++ {
				if rest[j] == '\\' && j+1 < len(rest) {
					j++
				}
				b.WriteByte(rest[j])
			}
		case ch == '\\' && j+1 < len(rest):
			j++
			b.WriteByte(rest[j])
		default:
			b.WriteByte(ch)
		}
	}
	q := strings.TrimSpace(b.String())
	if strings.HasPrefix(q, "-") {
		return ""
	}
	q, _, _ = strings.Cut(q, "\n")
	return q
}

// clip cuts s to n runes, an ellipsis at the cut.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
