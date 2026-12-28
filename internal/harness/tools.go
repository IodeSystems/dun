package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

// The tool set (docs/sessions.md "Tools"): bash (exec), read
// (file_read), write and the built-in interactivity tool (signal_state,
// signal.go), nothing else. Built once, at the session's start,
// and never changed: the MCP servers' tools are not in it (bash reaches
// them through mcpx, mcpctl.go), so nothing joins or leaves, and there is
// no toolSetDelta aside; a server's change is a notice (mCPAnnounce).
//
// The calls run through the same chain as the default set: exec's job
// hand-off, the file tools' access checks, the cap and spill, the lifted
// queue, the loop guard, the edits record, tool events and the ledger. The
// model's names are mapped to dun's outermost (withNames), so all of
// that sees exec and file_read as before.

const (
	toolBash  = "bash"
	toolRead  = "read"
	toolWrite = "write"
)

// toolNames maps the model's names to the tools that run them.
var toolNames = map[string]string{toolBash: "exec", toolRead: "file_read"}

// clientToolName is the name clients are shown for a call (the live tool
// events and the history's items): dun's bash, read and write as the
// tools that ran them, so the TUI, the web client and an ACP editor draw
// them as they draw exec, file_read, file_write and file_edit. write is
// file_write for {path, content}; file_edit for {path, old, new}, a
// section, a node, and any write of the plan file (plan: its path, "" for
// none; "$DUN_PLAN" is the plan too). Any other name is unchanged: the
// model's own names stay in the session file (docs/sessions.md "Tools").
func clientToolName(tool string, args map[string]any, plan string) string {
	tool = canon(tool, args)
	if n, ok := toolNames[tool]; ok {
		return n
	}
	if tool != toolWrite {
		return tool
	}
	for _, k := range []string{"old", "new", "section", "node"} {
		if _, ok := args[k]; ok {
			return "file_edit"
		}
	}
	if p, _ := args["path"].(string); p == "$DUN_PLAN" || p == "${DUN_PLAN}" || (plan != "" && filepath.Clean(p) == filepath.Clean(plan)) {
		return "file_edit"
	}
	return "file_write"
}

// aliases are names models use for dun's tools (seen in the logs of
// other tools' prompts). A call by one runs as the model's tool; the session
// file keeps the name as the model sent it.
var aliases = map[string]string{
	"shell": toolBash, "exec": toolBash, "run": toolBash, "terminal": toolBash,
	"file_read": toolRead, "cat": toolRead, "view": toolRead,
	"file_write": toolWrite, "file_edit": toolWrite, "edit": toolWrite, "str_replace": toolWrite,
}

// canon is tool as dun's name for it: an alias is mapped when it can
// be (a write alias only with args that fit write's shapes), else tool.
func canon(tool string, args map[string]any) string {
	c, ok := aliases[tool]
	if !ok {
		return tool
	}
	if c == toolWrite {
		if p, _ := args["path"].(string); p == "" {
			return tool
		}
		_, content := args["content"]
		_, section := args["section"]
		_, old := args["old"]
		_, nw := args["new"]
		if !(content || section || (old && nw)) {
			return tool
		}
	}
	return c
}

// bashArgs is args with cmd or script as command, when command is
// not sent: the required-argument check runs before exec's own parsing.
func bashArgs(args string) string {
	var m map[string]any
	if json.Unmarshal([]byte(args), &m) != nil {
		return args
	}
	if _, ok := m["command"]; ok {
		return args
	}
	for _, k := range []string{"cmd", "script"} {
		if v, ok := m[k]; ok {
			m["command"] = v
			delete(m, k)
			b, err := json.Marshal(m)
			if err != nil {
				return args
			}
			return string(b)
		}
	}
	return args
}

// bashDef is bash: exec's parameters, a description of its own. graceMax
// caps a model-set timeout (0: execGraceMax); chat, the root of a chat
// with the person, is told to run long work as a job.
func bashDef(b ExecBackend, graceMax time.Duration, chat bool) llm.ToolDef {
	graceMax = orDefault(graceMax, execGraceMax)
	td := execToolDef(false, b)
	td.Function.Name = toolBash
	td.Function.Description = fmt.Sprintf("Run a shell command: build, test, git, installs, and `dunctl plan` / `dunctl agent`. "+
		"Returns stdout and stderr together and [exit: N]. A command still running after `timeout` seconds (default %d, "+
		"at most %d) keeps running as background job N: the notice gives its pid and its files "+
		"%s/$DUN_SESSION/N.out (output) and N.in (its stdin, with stdin:true); use tail, kill and "+
		"`echo … > N.in`. Its end arrives as a notice: do not sleep, poll or re-run the command to check. ", int(execGrace.Seconds()), int(graceMax.Seconds()), filepath.Join(os.TempDir(), "dun-jobs")) + execWhere(b)
	if chat {
		td.Function.Description += " The person waits on your turn: run long work (a deploy, a full test run) as a job from the start (timeout 0), say so and go on; `dunctl bash monitor N` sets its reports and box."
	}
	props := td.Function.Parameters.(map[string]any)["properties"].(map[string]any)
	if graceMax != execGraceMax {
		props["timeout"] = map[string]any{"type": "integer", "description": fmt.Sprintf("seconds to wait for the command before it becomes a background job (default %d, at most %d; 0: a job at once)", int(execGrace.Seconds()), int(graceMax.Seconds()))}
	}
	props["stdin"] = map[string]any{"type": "boolean", "description": "true: the command reads its stdin from the job's N.in FIFO. Default false (/dev/null)"}
	props["heartbeat"] = map[string]any{"type": "string", "description": "if it becomes a job: a still-running reminder after this much silence, 1m to 60m (default 5m)"}
	return td
}

// readDef is file_read's definition, named read.
func readDef(ft *filetools.Toolset) (llm.ToolDef, bool) {
	for _, d := range wholeReadDefs(ft.Defs(), ft.Name(filetools.Read)) {
		if d.Function.Name == ft.Name(filetools.Read) {
			d.Function.Name = toolRead
			return d, true
		}
	}
	return llm.ToolDef{}, false
}

// writeDef is write's three forms in one schema.
func writeDef() llm.ToolDef {
	var td llm.ToolDef
	td.Type = "function"
	td.Function.Name = toolWrite
	td.Function.Description = "Write a file, one of three ways: {path, content} creates or replaces it whole; " +
		"{path, old, new} replaces one exact string, which must occur exactly once; " +
		"{path, section, content} replaces a Markdown section by its heading id (a plan step's id, else the heading's " +
		"slug), heading included when content starts with one. Parent directories are created. " +
		"Output is capped per reply: for a large file, write a skeleton, then fill it with {old, new}. " +
		"A write to the plan file is checked first; a refused one changes nothing and lists the problems. " +
		"It starts no sub-agent (`dunctl plan go` does) and may not set owner: (dun's)."
	td.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":    map[string]any{"type": "string", "description": "File, relative to the project dir or absolute."},
			"content": map[string]any{"type": "string", "description": "The whole file, or with section the section's new text."},
			"old":     map[string]any{"type": "string", "description": "Exact text to replace (with new)."},
			"new":     map[string]any{"type": "string", "description": "Its replacement; empty deletes it."},
			"section": map[string]any{"type": "string", "description": "A Markdown heading's id: a plan step's id (\"3\"), or the heading's slug."},
		},
		"required": []string{"path"},
	}
	return td
}

// rebuild is rebuildTools for a session.
func (h *Harness) rebuild() {
	h.toolsInit = true
	h.Tools = nil
	cfg := h.cfg
	report := h.cappedReporter(cfg.OnToolCall)
	var defs, inner []llm.ToolDef // what the model is offered; the same by dun's names
	// The direct servers' tools (direct.go): after bash, read and
	// write in the list, and innermost in the chain.
	mcpTools := h.directTools()
	mcpNames := toolNameSet(mcpTools)
	dispatch := h.mCPDispatch(mcpTools, report)
	if cfg.Exec != nil && !cfg.NoExec {
		bd := bashDef(cfg.Exec, h.execGraceMax(), h.inChat())
		defs = append(defs, bd)
		bd.Function.Name = "exec"
		inner = append(inner, bd)
		startJob := func(command, stdinPath string) *bgJob { return h.startJobStdin(cfg.Exec, command, stdinPath) }
		dispatch = withExec(dispatch, cfg.Exec, report, startJob, h.spillExec, h.userWaiting, h.workEnded, h.execGraceMax())
		dispatch = h.cdNudged(dispatch, execStartDir(cfg.Exec))
		dispatch = withRecap(dispatch, h)       // dunctl recap, applied as its bash call returns (recapctl.go)
		dispatch = withAsk(dispatch, h, report) // a bash call that is only dunctl ask (askctl.go)
	}
	ft := h.fileTools()
	if ft != nil {
		if rd, ok := readDef(ft); ok {
			rd = outlineReadDef(rd)
			defs = append(defs, rd)
			rd.Function.Name = ft.Name(filetools.Read)
			inner = append(inner, rd)
		}
		tmp := h.tmpReaders()
		dispatch = withFiles(dispatch, ft, tmp, h, h.readWhole, report)
		dispatch = withOutline(dispatch, h, ft, tmp) // read's outline and node (outline.go)
		dispatch = withEditorFS(dispatch, h, ft)     // read and write through an ACP editor (editorfs.go)
		wd := nodeWriteDef(writeDef())
		defs, inner = append(defs, wd), append(inner, wd)
	}
	// The built-in interactivity tool (signal.go): the model signals the
	// state its turn ends in. It needs no file tools, so it joins the set
	// whatever ft is.
	sd := signalDef()
	defs, inner = append(defs, sd), append(inner, sd)
	builtin := slices.Clone(defs)
	mcpDefs := mcpToolDefs(mcpTools)
	defs, inner = append(defs, mcpDefs...), append(inner, mcpDefs...)
	// The interactivity tool records what the session signals (signal.go).
	dispatch = withSignal(dispatch, h)
	dispatch = withWatch(dispatch, h) // the plan file's check, the step-up's count
	dispatch = withCap(dispatch, h)
	dispatch = withLiftedQueue(dispatch, h) // notices ride the next result (queue.go)
	dispatch = withRequiredArgs(dispatch, func() []llm.ToolDef { return inner })
	dispatch = withNearLoop(dispatch, h) // near-copies with the same result (nearloop.go)
	dispatch = withLoopGuard(dispatch, h)
	dispatch = withInterrupt(h.withDeadline(dispatch), h) // h: the cut-short note rides the tool_result event (interrupt.go)
	dispatch = withEdits(dispatch, h, ft)
	if ft != nil {
		dispatch = withWrite(dispatch, h, ft) // outside the edits record: it sees file_write and file_edit
		// write's node, as a whole write (outlinewrite.go)
		dispatch = withNodeWrite(dispatch, h, ft)
	}
	dispatch = withItemGuard(dispatch, h) // an item discussion's write over a version it has not read (discussitem.go)
	dispatch = withEndable(dispatch, h)   // End call: one call ends, the turn goes on (toolend.go)
	dispatch = withToolEvents(dispatch, h)
	dispatch = withLedger(dispatch, h)
	dispatch = withCallInfo(dispatch, h)
	dispatch = withTrack(dispatch, h)                // a child's reads and writes (conduct.go)
	dispatch, memF, stratF := h.openMemory(dispatch) // the notes' stores; read memory:<name> (memoryctl.go)
	dispatch = withNames(dispatch, h, mcpNames)
	// title_for_user in every tool's schema, taken out of the arguments before
	// anything above reads them (titleforuser.go). Taken out when off too: a
	// model that fills it unasked (from its history) does not reach a tool
	// that did not declare it.
	withShow, native := injectShow(defs)
	if h.showOn() {
		defs = withShow
	}
	h.show.setNative(native)
	dispatch = withTitleForUser(dispatch, native)
	h.Tools = mcpTools

	sys := cfg.System
	if sys == "" {
		sys = h.system()
	}
	h.Session.Tools = defs
	names := make([]string, len(defs))
	for i, t := range defs {
		names[i] = t.Function.Name
	}
	sort.Strings(names)
	h.toolNames.Store(&names)
	h.builtinMu.Lock()
	h.builtinDefs = builtin
	h.builtinMu.Unlock()
	h.Session.Dispatch = dispatch
	h.handDispatch.Store(&dispatch)
	h.Session.System = sys
	h.Session.OnToolCalls = h.mergeForcedToolCalls
	est := measureSystem(context.Background(), nil, sys, "", "", defs, nil)
	gen := h.systemGen.Add(1)
	h.setSystemBreakdown(est)
	// The exact count, off the setup path: `go h.set(measureSystem(...))`
	// measured on this goroutine, under turnMu, and only the set was
	// concurrent (the tokenizer's probes, 4 requests, before ready). A
	// later build's count replaces it; this one, landing after, does not.
	client, probed := h.client, h.tokenizerProbed
	go func() {
		if probed != nil {
			<-probed // the tokenizer's discovery, started with the session (probes.go)
		}
		bd := measureSystem(context.Background(), client, sys, "", "", defs, nil)
		if h.systemGen.Load() == gen {
			h.setSystemBreakdown(bd)
		}
	}()
	docs := h.recall(memF, stratF) // nil with no notes
	h.docsPrep = docs
	h.Session.Preparer = h.withBudgetNotice(docs)
	// A server started or stopped, or a direct server's tools joined or
	// left the list: the model is told, once (mcpctl.go, direct.go).
	h.mCPAnnounce(h.directDelta(mcpTools))
}

// noExecReply is a command's result in a session with no exec (NoExec).
const noExecReply = "ERROR: this session runs no commands: it has no bash tool (started with no exec). Use read to look at files; do not try to run anything."

// withNames runs bash as exec and read as file_read, and reads a read
// or write path of "$DUN_PLAN" (the prompt's name for the plan file) as
// the plan file's path. A direct server's tool (direct, by model name)
// passes as it is: no alias reroutes it.
func withNames(inner agent.ToolDispatcher, h *Harness, direct map[string]bool) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if direct[tc.Function.Name] {
			return inner(ctx, tc)
		}
		if tc.Function.Name != toolBash && tc.Function.Name != toolRead && tc.Function.Name != toolWrite {
			var m map[string]any
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &m)
			if c := canon(tc.Function.Name, m); c != tc.Function.Name {
				if h.cfg.OnToolStart != nil || h.cfg.OnToolEnd != nil {
					h.alias.Store(tc.ID, tc.Function.Name) // read (and deleted) by withToolEvents
				}
				tc.Function.Name = c
			}
		}
		if tc.Function.Name == toolBash && h.cfg.NoExec {
			return llm.TextResult(noExecReply), nil
		}
		if tc.Function.Name == toolBash {
			tc.Function.Arguments = bashArgs(tc.Function.Arguments)
		}
		if n := tc.Function.Name; n == toolRead || n == toolWrite {
			tc.Function.Arguments = expandPlan(tc.Function.Arguments, h.planPath())
		}
		n, ok := toolNames[tc.Function.Name]
		switch {
		case ok:
			tc.Function.Name = n
		case tc.Function.Name == proto.ToolSignalState:
			// The interactivity tool runs under its own name.
		case tc.Function.Name != toolWrite:
			// dun's own names (exec, file_edit, …) are not dun's tools.
			return llm.TextResult(noTool(tc.Function.Name, direct)), nil
		}
		return inner(ctx, tc)
	}
}

// expandPlan is args with a path of $DUN_PLAN or ${DUN_PLAN} as plan.
func expandPlan(args, plan string) string {
	var m map[string]any
	if json.Unmarshal([]byte(args), &m) != nil {
		return args
	}
	p, _ := m["path"].(string)
	if p != "$DUN_PLAN" && p != "${DUN_PLAN}" {
		return args
	}
	m["path"] = plan
	b, err := json.Marshal(m)
	if err != nil {
		return args
	}
	return string(b)
}

// withCap is the cap of every result (recap.go capOnce), without
// recap's suggestions: dun has no recap.
func withCap(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		out, err := inner(ctx, tc)
		if err != nil {
			return out, err
		}
		out.Text = h.capOnce(tc.Function.Name+" "+oneLine(tc.Function.Arguments, 120), out.Text)
		return out, err
	}
}

// withWatch checks the plan file after every call (a bash edit that
// does not validate is put back, and the result says so), and counts
// failed results for the effort step-up (effortctl.go).
func withWatch(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		o := &execOutcome{}
		// A child's bash call is counted while it runs: a plan file change
		// another check finds meanwhile is checked as the child's.
		bashing := h.parent != nil && toolNames[toolBash] == tc.Function.Name

		if bashing {
			h.root().bashing(h, 1)
		}
		out, err := inner(context.WithValue(ctx, execOutcomeKey{}, o), tc)
		if bashing {
			h.root().bashing(h, -1)
		}
		failed := err != nil || o.failed || strings.HasPrefix(out.Text, "ERROR")
		if !byHand(ctx) { // the model's counts (byhand.go)
			h.noteResult(failed)
			h.skillNoteCall(tc, out.Text, failed) // skill extraction's episodes (skillextract.go)
			if o.verdict != "" {
				h.noteExecVerdict(tc.ID, o.verdict)
			}
		}
		if err == nil {
			note := ""
			if h.parent == nil {
				note = h.planCheckCtx(ctx)
			} else {
				note = h.planCheckChild()
			}
			if note != "" {
				h.noteShown(tc.ID, &out, "\n\n"+note)
			}
		}
		return out, err
	}
}

type writeArgs struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
	Old     *string `json:"old"`
	New     *string `json:"new"`
	Section *string `json:"section"`
}

// withWrite runs write: content alone as file_write, old/new as
// file_edit, section as a file_write of the file with the section
// replaced. A write to the plan file is validated against the last valid
// plan and saved by dun (planWrite), never half-applied.
func withWrite(inner agent.ToolDispatcher, h *Harness, ft *filetools.Toolset) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.Function.Name != toolWrite {
			return inner(ctx, tc)
		}
		var a writeArgs
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &a); err != nil {
			return llm.TextResult("ERROR: write: arguments are not JSON: " + err.Error()), nil
		}
		if strings.TrimSpace(a.Path) == "" {
			return llm.TextResult("ERROR: write needs a path"), nil
		}
		abs := a.Path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(h.Workspace(), abs)
		}
		plan := filepath.Clean(abs) == filepath.Clean(h.planPath())
		mode, err := a.mode()
		if err != nil {
			return llm.TextResult("ERROR: write: " + err.Error()), nil
		}
		// The new whole text, where dun makes it: a section, or the plan.
		var whole string
		switch {
		case mode == "edit" && !plan:
			args, _ := json.Marshal(map[string]any{"path": a.Path, "edits": []map[string]string{{"old": *a.Old, "new": *a.New}}})
			tc.Function.Name, tc.Function.Arguments = ft.Name(filetools.Edit), string(args)
			out, err := inner(ctx, tc)
			if err == nil && !strings.HasPrefix(out.Text, "ERROR") {
				if b, rerr := os.ReadFile(abs); rerr == nil {
					if d := h.postWriteDiag(ctx, abs, string(b)); d != "" {
						h.noteShown(tc.ID, &out, "\n"+d)
					}
				}
			}
			return out, err
		case mode == "whole" && !plan:
			args, _ := json.Marshal(map[string]any{"path": a.Path, "content": *a.Content, "overwrite": true})
			tc.Function.Name, tc.Function.Arguments = ft.Name(filetools.Write), string(args)
			out, err := inner(ctx, tc)
			if err == nil && !strings.HasPrefix(out.Text, "ERROR") {
				if d := h.postWriteDiag(ctx, abs, *a.Content); d != "" {
					h.noteShown(tc.ID, &out, "\n"+d)
				}
			}
			return out, err
		case mode == "whole":
			whole = *a.Content
		case plan:
			// A part: put into the file as it is when dun keeps it.
			build := func(cur string) (string, error) {
				if mode == "edit" {
					return replaceOnceWS(cur, *a.Old, *a.New, a.Path)
				}
				return replaceSection(cur, *a.Section, *a.Content)
			}
			if err := h.planWriteEdit(ctx, build); err != nil {
				return llm.TextResult("ERROR: write: the plan was not changed:\n" + err.Error()), nil
			}
			return llm.TextResult(strings.TrimRight("Wrote the plan "+a.Path+"."+h.readyLine()+h.lint()+"\n"+h.takeMoveNote(), "\n")), nil
		default:
			cur, rerr := os.ReadFile(abs)
			if rerr != nil {
				return llm.TextResult("ERROR: write: " + rerr.Error()), nil
			}
			if mode == "edit" {
				if whole, err = replaceOnce(string(cur), *a.Old, *a.New, a.Path); err != nil {
					return llm.TextResult("ERROR: write: " + err.Error()), nil
				}
			} else {
				whole, err = replaceSection(string(cur), *a.Section, *a.Content)
				if err != nil {
					return llm.TextResult("ERROR: write: " + err.Error()), nil
				}
			}
		}
		if plan {
			// dun writes the plan, not the file tools: its edit is recorded
			// here, as withEdits records theirs.
			before := snapFile(abs)
			if err := h.planWriteCtx(ctx, whole); err != nil {
				return llm.TextResult("ERROR: write: the plan was not changed:\n" + err.Error()), nil
			}
			if e, ok := diffSnap(abs, before, snapFile(abs)); ok {
				h.noteCallEdits(tc.ID, []FileEdit{e})
			}
			return llm.TextResult(strings.TrimRight("Wrote the plan "+a.Path+"."+h.readyLine()+h.lint()+"\n"+h.takeMoveNote(), "\n")), nil
		}
		args, _ := json.Marshal(map[string]any{"path": a.Path, "content": whole, "overwrite": true})
		tc.Function.Name, tc.Function.Arguments = ft.Name(filetools.Write), string(args)
		out, err := inner(ctx, tc)
		if err == nil && !strings.HasPrefix(out.Text, "ERROR") {
			if d := h.postWriteDiag(ctx, abs, whole); d != "" {
				h.noteShown(tc.ID, &out, "\n"+d)
			}
		}
		return out, err
	}
}

// replaceOnce is cur with old, which must occur once, replaced by new.
func replaceOnce(cur, old, new, path string) (string, error) {
	if n := strings.Count(cur, old); n != 1 {
		return "", errors.New(editMissHint(path, old, cur, n))
	}
	return strings.Replace(cur, old, new, 1), nil
}

// replaceOnceWS is replaceOnce for the plan file: old may differ from the
// file only by line whitespace — indentation, runs of spaces/tabs within
// a line, trailing whitespace. An exact occurrence, which replaceOnce
// already accepts (including an old that ends mid-line), wins unchanged;
// only when there is none are each line normalised (runs of whitespace to
// one space, ends trimmed) and the unique line-range of cur matching old
// spliced with new in place of those lines. The contract is replaceOnce's:
// 0 or >1 matches is an error with the same hint, and non-plan file edits
// keep exact match.
func replaceOnceWS(cur, old, new, path string) (string, error) {
	if s, err := replaceOnce(cur, old, new, path); err == nil {
		return s, nil
	}
	fl := strings.Split(cur, "\n")
	ol := strings.Split(strings.TrimRight(old, "\n"), "\n")
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	var at []int
	for i := 0; i+len(ol) <= len(fl); i++ {
		ok := true
		for j := range ol {
			if norm(fl[i+j]) != norm(ol[j]) {
				ok = false
				break
			}
		}
		if ok {
			at = append(at, i)
		}
	}
	if len(at) != 1 {
		return "", errors.New(editMissHint(path, old, cur, len(at)))
	}
	var nl []string
	if new != "" {
		nl = strings.Split(new, "\n")
	}
	out := append(append(append([]string{}, fl[:at[0]]...), nl...), fl[at[0]+len(ol):]...)
	return strings.Join(out, "\n"), nil
}

// mode is which of write's forms the call is.
func (a writeArgs) mode() (string, error) {
	switch {
	case a.Old != nil:
		if a.New == nil {
			return "", errors.New("old needs new (an empty new deletes the text)")
		}
		if *a.Old == "" {
			return "", errors.New("old is empty; it must be text in the file")
		}
		return "edit", nil
	case a.Section != nil:
		if a.Content == nil {
			return "", errors.New("section needs content: the section's new text")
		}
		return "section", nil
	case a.Content != nil:
		return "whole", nil
	}
	return "", errors.New("give {path, content}, {path, old, new} or {path, section, content}")
}

var (
	mdHeading = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	stepHead  = regexp.MustCompile(`^(\S+)\s+\[.\]`)
	slugDrop  = regexp.MustCompile(`[^\p{L}\p{N}\s-]`)
)

// headingID is a heading's id: a plan step's id, else its GitHub-style
// slug.
func headingID(text string) (step, slug string) {
	if m := stepHead.FindStringSubmatch(text); m != nil {
		step = m[1]
	}
	s := strings.ToLower(strings.TrimSpace(slugDrop.ReplaceAllString(text, "")))
	return step, strings.Join(strings.Fields(s), "-")
}

// replaceSection replaces the section whose heading has id: from its
// heading to the next heading of its level or above. Content that starts
// with a heading replaces the heading too; else the heading stays and the
// body is content.
func replaceSection(text, id, content string) (string, error) {
	id = strings.TrimSpace(id)
	lines := strings.Split(text, "\n")
	start, level := -1, 0
	var ids []string
	fence := false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
		}
		if fence {
			continue
		}
		m := mdHeading.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if start >= 0 && len(m[1]) <= level {
			return spliceSection(lines, start, i, content), nil
		}
		if start >= 0 {
			continue
		}
		step, slug := headingID(m[2])
		if step != "" {
			ids = append(ids, step)
		} else {
			ids = append(ids, slug)
		}
		if id == step || id == slug || strings.TrimPrefix(id, "#") == slug {
			start, level = i, len(m[1])
		}
	}
	if start >= 0 {
		return spliceSection(lines, start, len(lines), content), nil
	}
	return "", fmt.Errorf("no section %q (sections: %s)", id, strings.Join(ids, ", "))
}

func spliceSection(lines []string, from, to int, content string) string {
	body := strings.TrimRight(content, "\n")
	var repl []string
	if !mdHeading.MatchString(strings.SplitN(body, "\n", 2)[0]) {
		repl = append(repl, lines[from])
	}
	repl = append(repl, strings.Split(body, "\n")...)
	if to < len(lines) {
		repl = append(repl, "") // a blank line before the next heading
	}
	out := append(append(append([]string{}, lines[:from]...), repl...), lines[to:]...)
	s := strings.Join(out, "\n")
	if to >= len(lines) && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s
}

// editMissHint says why old did not match exactly once in body (n
// matches): for several, their line numbers; for none, the closest lines
// with theirs. agentkit's editMiss is not exported; this is its short form.
func editMissHint(path, old, body string, n int) string {
	fl := strings.Split(body, "\n")
	ol := strings.Split(strings.TrimRight(old, "\n"), "\n")
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if n > 1 {
		var at []string
		for off := 0; len(at) < 20; {
			i := strings.Index(body[off:], old)
			if i < 0 {
				break
			}
			at = append(at, strconv.Itoa(1+strings.Count(body[:off+i], "\n")))
			off += i + max(1, len(old))
		}
		return fmt.Sprintf("old appears %d times in %s (lines %s); it must occur exactly once — add lines around it", n, path, strings.Join(at, ", "))
	}
	// The window of len(ol) lines with the most lines equal modulo whitespace.
	best, bestAt := 0, -1
	for i := range fl {
		m := 0
		for j := range ol {
			if i+j < len(fl) && norm(fl[i+j]) == norm(ol[j]) && norm(ol[j]) != "" {
				m++
			}
		}
		if m > best {
			best, bestAt = m, i
		}
	}
	if bestAt < 0 {
		return fmt.Sprintf("old does not appear in %s. Re-read the file and copy a short anchor from it.", path)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "old does not appear in %s exactly. Closest: lines %d-%d, %d of %d lines equal (ignoring whitespace):\n",
		path, bestAt+1, min(len(fl), bestAt+len(ol)), best, len(ol))
	for i := bestAt; i < min(len(fl), bestAt+len(ol), bestAt+12); i++ {
		l := fl[i]
		if len(l) > 200 {
			l = l[:200]
		}
		fmt.Fprintf(&b, "%d\t%s\n", i+1, l)
	}
	b.WriteString("Copy the anchor exactly as read shows it.")
	return b.String()
}
