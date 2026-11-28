package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// SessionStats returns the session-level counters for /context display.
// setSystemBreakdown replaces the context breakdown. Called twice per rebuild:
// once with estimates (immediate) and once with exact counts (when the
// tokenizer answers), so /context is never blank and never blocks setup.
func (h *Harness) setSystemBreakdown(bd SystemBreakdown) {
	h.noteMu.Lock()
	h.systemTokens = bd.Total
	h.systemParts = bd
	cb := h.cfg.OnSystemBreakdown
	h.noteMu.Unlock()
	// Outside the lock: this reaches the TUI, and a callback that blocks would
	// hold the mutex the queue counters share.
	if cb != nil {
		cb(bd)
	}
}

// SystemParts returns the pre-conversation context in parts, with Exact
// telling the caller whether the numbers were measured or estimated. The
// distinction is the point: rendering a guess like a measurement is the failure
// this replaced.
func (h *Harness) SystemParts() SystemBreakdown {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	return h.systemParts
}

// dun's coding-agent persona and what is not about one tool.
//
// Assembled per session rather than fixed, because the tool families are not
// fixed: code and docs are opt-in and can come and go mid-session. Describing a
// family whose tools are absent is worse than saying nothing — the model plans
// around node_query, calls it, and gets "unknown tool".
//
// Each fact is said ONCE (USER 2026-10-27: "reduce the verbosity and
// duplication"). What a dun tool does is in its own description; the system
// prompt keeps the role, the containment, how to choose between tools, how to
// work, and the lines for MCP servers whose descriptions dun does not write.
const (
	systemPreamble = "You are dun (" + Icon + "), a coding agent"

	// systemThinking makes reasoning skimmable: the TUI shows a thought as one
	// line, its latest bold title (thinkTitle). Claude writes these unasked;
	// other models (DeepSeek, Qwen) do not. Fixed text, so it keeps the cache.
	systemThinking = " While you think, open each step with a line that is only its title in bold: `**<what, in a few words>**`."

	systemCode  = "\n- code (poly-lsp-mcp): node_query to find/navigate code by selector (call it with selector \"?\" to learn the grammar), node_read to read a symbol whole, node_edit to edit/rename/refactor. Edits return diagnostics."
	systemShell = "\n- shell (mcpshell): eval runs sandboxed script code for computation, data wrangling, and jailed file ops."
	systemDocs  = "\n- docs_search (raglit, attached indexes): search the document indexes attached to this workspace; get_document to read a full hit."

	systemDocsNote = "\n\nRelevant docs may be pushed to you as [docs] notes — use them."

	// systemFinish ends every run's work line (USER 2026-11-07: hassle the user
	// less by default). Measured on TB2.1, 2026-11-07, at GLM-5.3 low effort:
	// fails that ended within 9 tool calls on the first plausible result, a
	// missing interpreter given up on, a check made by reading code that the
	// tests then ran (torch), and data lost by opening a damaged database with
	// a tool that "repaired" it (db-wal-recovery: the model was sure the
	// command was harmless, so "only when sure" would not have saved it; the
	// data being the only copy would). The brute-force sentence: a
	// Terminal-Bench run spent 33 min on a CPU key search beside a direct
	// method, with no estimate of how long the search would take.
	systemFinish   = "Finish the whole task: a missing tool or package is yours to install. Treat data you were given as the only copy: back it up before anything that could change or delete it. Before a brute-force search, measure its rate and estimate the total time; if that exceeds what a direct method needs or the time you have, use the direct method. Before your final message, check each requirement the task states (paths, names, formats, values) against what you produced, running it where it can run, and fix what does not match; then say briefly what you changed and what remains. Be concise."
	systemWorkCode = "\n\nWork step by step: find with node_query, read what you need, and make minimal precise edits; the diagnostics come back with each edit. Prefer node_edit over rewriting files. " + systemFinish
	systemWork     = "\n\nWork step by step: read what you need before changing it, and make minimal precise edits. " + systemFinish

	// systemFinishCandidate is the arm-B candidate in the done-after-checks
	// A/B (sp_1m7j2ax52fmp3r6wc6n1cv): a stronger work line drafted from the
	// four premature-done failure modes measured on TB2.1
	// (jobs/full-20261106-232928, GLM-5.3-Flash low effort) — a test claimed
	// to have passed that did not (break-filter-js-from-html), a missing
	// interpreter given up on instead of installed (torch-tensor-parallelism),
	// done claimed with the work unfinished (fix-git: files not merged), and a
	// report missing a required key (multi-source-data-merger). Each clause
	// below targets one of them in order. It is a candidate, not a
	// replacement: arm A (systemFinish) is untouched, and the sweep decides
	// what lands.
	//
	// Wording that is AVOIDED, measured on TB2.1 winning-avg-corewars:
	// "check, then give your final message" — it read as a last instruction
	// and the model stopped while admitting a failing requirement. The line
	// therefore commands CONTINUATION on failure ("keep working, and end only
	// once …") and makes an unmet requirement an exception you name, not a
	// step past which the turn is over.
	//
	// It is a candidate, not a replacement: no prompt is built from it yet.
	// TestSystemFinishCandidate_BesideSystemFinish pins that. The sweep
	// (examples/harbor/run.sh, arm B) decides what lands.
	systemFinishCandidate = "Finish the whole task: a missing tool or package is yours to install — a missing interpreter, library, or dependency is not a reason to stop. Work the task states is yours to finish: do not report done with a step left undone. Treat data you were given as the only copy: back it up before anything that could change or delete it. Before a brute-force search, measure its rate and estimate the total time; if that exceeds what a direct method needs or the time you have, use the direct method. Before you finish, check each requirement the task states (paths, names, formats, keys, values) against what you produced, and run the task's own checks — a check you only read is not a check you passed. If a requirement fails or a check is red, keep working: end only once every stated requirement is met and its check passes, or you say which one you cannot meet and why. Be concise."
	// systemAlone is --non-interactive's: no one is there during the run.
	systemAlone = "\n\nThis run is non-interactive: no one reads your messages until you finish, and no one answers questions. You are on your own to reach the goal."

	// systemSlots replaces agentkit's SlotSystemNote (OmitSlotInstructions):
	// the same convention in two sentences instead of six.
	systemSlots = "\n\nTo show the user a tool's output verbatim, write {OUTPUT} (the latest tool result) or {name} " +
		"(a section the tool wrapped in <name>…</name>) instead of retyping it. The user sees the complete output " +
		"there, even when your view of it was clipped."

	// systemSlotsModel is systemSlots for a reply that goes to a model (a
	// sub-agent's parent, an MCP worker's client), not to a person.
	systemSlotsModel = "\n\nTo give a tool's output verbatim, write {OUTPUT} (the latest tool result) or {name} " +
		"(a section the tool wrapped in <name>…</name>) instead of retyping it. The reader gets the complete output " +
		"there, even when your view of it was clipped."
)

// systemRecap is when to recap, in the system prompt rather than a cue
// (USER 2026-11-06: "put it in the system context. I think it's worth it").
// Every request after a recap is smaller by what it folded; measured on the
// 2026-11-06 Terminal-Bench run, one recap mid-task would have saved 7-26% of
// the input of the four long tasks. At the END of a turn it saves nothing and
// costs a request (2 of 8 one-shot runs, USER 2026-10-27): hence "while work
// remains".
const systemRecap = "\n\nWhile work remains in a turn, recap what is settled (failed attempts, finished " +
	"exploration, big results you have used): every later request is smaller by it. Not at the end of a turn."

// systemSessionSearch is said with session_search (sessionindex_dund.go): a
// summary that replaced a span reads as all there is, unless the model is
// told the detail is still there.
const systemSessionSearch = "\n\nDetail that a fold or recap summarized out of your context is still searchable with session_search."

// systemExecCap quotes the clip limit, which must be the one number the code
// enforces. Only with exec: the file it names is read with file_read, and the
// clipping is exec's (execInlineMax).
//
// "Do not claim" stays: models reported what was in the elided middle.
var systemExecCap = "\n\nA tool result over " + fmt.Sprintf("%d", execInlineMax) + " characters reaches you clipped " +
	"to its start and end; the gap names the file it was saved to, and file_read reads the rest. That is not a failure, and re-running " +
	"only clips it again. Do not claim to have seen the clipped part."

// systemExecDir is the rule against a leading `cd <start dir>` (execcd.go).
// The exec description names the dir; the rule is said here only.
func systemExecDir(exec ExecBackend) string {
	return execDirRule("exec", exec)
}

// systemHostExecDir is systemExecDir when exec is Host.exec in eval
// (hostfuncs.go).
func systemHostExecDir(exec ExecBackend) string {
	return execDirRule("Host.exec", exec)
}

func execDirRule(name string, exec ExecBackend) string {
	dir := execStartDir(exec)
	if dir == "" {
		dir = "the project root"
	}
	return "\n\nEach " + name + " starts in the project dir " + dir + "; never begin a command with `cd " + dir +
		"`. Only cd if the directory you want is not the project dir."
}

// HostedLine is the system prompt's sentence naming the servers hosted in
// the shell, "" for none: what scripting a server costs in every request
// (/mcp info prices it).
func HostedLine(hosted []string) string {
	if len(hosted) == 0 {
		return ""
	}
	return fmt.Sprintf(" MCP servers hosted in the shell, called inside eval as <ns>.<tool>({…}): %s — help(%q) lists one's commands.",
		strings.Join(hosted, ", "), hosted[0])
}

// systemFor describes only the tool families actually present. files is the
// file tools' line (systemFiles), "" when they are off. dun's own tools
// (exec, ask_user, recap, agent, jobs, session) are described by their
// definitions alone.
//
// hosted are the MCP servers the shell carries as eval namespaces. mcpshell's
// eval description is fixed text that names none of them, so without this
// line the model has no way to know they exist.
//
// alone (--non-interactive): no one answers or reads along, which systemAlone
// says, and no client shows the thinking, so the heading convention for the
// TUI's thought line is left out.
func systemFor(tools []mcpmgr.MCPTool, exec ExecBackend, wt *Worktree, files string, alone bool, hosted ...string) string {
	return systemBuild(tools, exec, wt, files, alone, !alone, hosted...)
}

// systemBuild is systemFor with the thinking titles chosen apart from
// alone: a sub-agent and an MCP worker are read by a model, so they have
// neither (their reasoning reaches no TUI).
func systemBuild(tools []mcpmgr.MCPTool, exec ExecBackend, wt *Worktree, files string, alone, thinking bool, hosted ...string) string {
	have := map[string]bool{}
	for _, t := range tools {
		have[t.ServerID] = true
	}
	var b strings.Builder
	b.WriteString(systemPreamble)
	// Tell the agent about its containment so it knows what it's working with.
	// Only a real worktree (one with a branch of its own) isolates anything:
	// the pass-through one dun makes without --worktree is the directory
	// itself, and calling it a worktree told the model it was isolated when
	// it worked in place.
	var containment []string
	if wt != nil && wt.Path != "" && wt.Branch != "" {
		containment = append(containment, "git worktree at "+wt.Path)
	}
	if _, ok := exec.(DockerExec); ok {
		containment = append(containment, "Docker container")
	}
	if len(containment) > 0 {
		b.WriteString(", working inside an isolated workspace. Containment: " + strings.Join(containment, " + ") + ".")
	} else {
		b.WriteString(".")
	}
	if thinking {
		b.WriteString(systemThinking)
	}
	var fam strings.Builder
	if have[mcpserver.ServerCode] {
		fam.WriteString(systemCode)
	}
	if have[mcpserver.ServerShell] {
		fam.WriteString(systemShell)
		fam.WriteString(HostedLine(hosted))
	}
	if have[mcpserver.ServerDocs] {
		fam.WriteString(systemDocs)
	}
	if fam.Len() > 0 {
		b.WriteString("\n\nTool servers:" + fam.String())
	}
	b.WriteString(files)
	if exec != nil {
		b.WriteString(systemExecDir(exec))
		b.WriteString(systemExecCap)
	}
	if have[mcpserver.ServerDocs] {
		b.WriteString(systemDocsNote)
	}
	if have[mcpserver.ServerCode] {
		b.WriteString(systemWorkCode)
	} else {
		b.WriteString(systemWork)
	}
	if alone {
		b.WriteString(systemAlone)
	}
	return b.String()
}
