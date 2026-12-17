package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The commands a model runs through bash: `dunctl plan …`, `dunctl agent
// …`, `dunctl bash …`, `dunctl memory …`, `dunctl loop …`, `dunctl
// session …`, `dunctl sessions`, `dunctl ask` and `dunctl recap`. One table: each
// verb's params are a JSON Schema (Schema), and parsing and every --help
// are made from it, so another front end (an MCP server) can serve the
// same table as tools.

// Cmd is the model-facing command's name: dun's binary run as dunctl
// (cmd/dun: argv[0]'s base name), never the root `dun` command.
const Cmd = "dunctl"

// Param is one param of a verb: a JSON Schema property, and how the
// command line writes it.
type Param struct {
	Name     string // the param's key
	Type     string // "string", "array" (of strings: a comma list on the command line), or "boolean" (a --flag with no value)
	Desc     string
	Required bool
	Enum     []string
	// The command line: Pos is a positional argument (in Schema order);
	// else a --flag named Flag ("" is Name with _ as -). StdinOnly: no
	// argument or flag, only stdin fills it (Verb.Stdin). Show is how
	// usage writes the value.
	Pos       bool
	Flag      string
	StdinOnly bool
	Show      string
	// Repeat: an array flag given once per value (--option A --option B),
	// each value whole (commas kept), not a comma list.
	Repeat bool
	// Follows names another Repeat param: each value belongs to the latest
	// value given of it (--option A --detail "…" --option B), so the list
	// is as long as that one's at the time, "" for a value with none.
	Follows string
}

// Schema is a verb's params, in command-line order. It marshals as a JSON
// Schema object.
type Schema []Param

// MarshalJSON is s as a JSON Schema: {type: object, properties, required,
// additionalProperties: false}.
func (s Schema) MarshalJSON() ([]byte, error) {
	props := map[string]any{}
	required := []string{}
	for _, p := range s {
		m := map[string]any{"type": p.Type, "description": p.Desc}
		if p.Type == "array" {
			m["items"] = map[string]any{"type": "string"}
		}
		if len(p.Enum) > 0 {
			m["enum"] = p.Enum
		}
		props[p.Name] = m
		if p.Required {
			required = append(required, p.Name)
		}
	}
	return json.Marshal(map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false})
}

// flag is p's --flag name; "" for a positional or stdin-only param.
func (p Param) flag() string {
	switch {
	case p.Pos || p.StdinOnly:
		return ""
	case p.Flag != "":
		return p.Flag
	}
	return strings.ReplaceAll(p.Name, "_", "-")
}

// Verb is one command.
type Verb struct {
	Group  string // "plan", "agent", "bash"; "" for a top-level one (ask, recap)
	Name   string
	Method string
	Help   string
	Params Schema
	// Aliases are other names for the verb (models guess `plan done`).
	Aliases []string
	// Default: the group's verb when none is named (`dunctl loop`).
	Default bool
	// FlagAliases map a flag models guess (--title, --desc) to the param
	// it means, positional or stdin-only included.
	FlagAliases map[string]string
	// Example is one complete command, shown with a missing-param error.
	Example string
	// Stdin is the param stdin fills when it is not a terminal ("" none).
	Stdin     string
	StdinShow string
	// ReadFile names a param whose value is a file the command reads (on the
	// caller's side: "-" or none is stdin) into ReadInto; the param is sent
	// as the file's absolute path.
	ReadFile, ReadInto string
	// Timeout is the client's wait (0: DefaultTimeout). DUN_CTL_TIMEOUT overrides.
	Timeout time.Duration
	// WaitParam names a duration param that, when given, is the call's own
	// wait (the client waits that and a margin more).
	WaitParam string
	// WaitEnv names an env var holding the wait when WaitParam is not given
	// (a duration or seconds); it too gets the margin.
	WaitEnv string
	// Progress: while waiting, print a line to stderr every ProgressEvery
	// (the call has no streamed reply; this only shows the client is alive).
	// A signal (timeout(1)'s TERM, ^C) during the call is said, not silent.
	Progress bool
	// Announce names a method called with the same params before the call:
	// its text, when not "", goes to stderr first (plan close: the done-when
	// command it is about to run).
	Announce string
}

// ProgressEvery is how often a Progress verb says it still waits.
const ProgressEvery = 30 * time.Second

// DefaultCheckTimeout bounds a done-when check (plan close, a conductor join).
const DefaultCheckTimeout = 5 * time.Minute

// DefaultTimeout is a verb's wait when it names none.
const DefaultTimeout = 2 * time.Minute

// Wait is how long a call of v waits: DUN_CTL_TIMEOUT (a Go duration, or
// seconds) over the verb's Timeout over DefaultTimeout.
func (v Verb) Wait(getenv func(string) string) time.Duration {
	if e := strings.TrimSpace(getenv("DUN_CTL_TIMEOUT")); e != "" {
		if d, err := time.ParseDuration(e); err == nil && d > 0 {
			return d
		}
		if n, err := strconv.ParseFloat(e, 64); err == nil && n > 0 {
			return time.Duration(n * float64(time.Second))
		}
	}
	if v.Timeout > 0 {
		return v.Timeout
	}
	return DefaultTimeout
}

// waitMargin is how much longer than a WaitParam's duration the client
// waits: the server's own end of the wait answers first.
const waitMargin = 10 * time.Second

// WaitFor is Wait for a call with params: a WaitParam's duration, given,
// over Wait.
func (v Verb) WaitFor(params map[string]any, getenv func(string) string) time.Duration {
	if v.WaitParam != "" {
		if s, _ := params[v.WaitParam].(string); s != "" {
			if d, err := ParseWait(s); err == nil {
				return d + waitMargin
			}
		}
	}
	if v.WaitEnv != "" {
		if d, err := ParseWait(getenv(v.WaitEnv)); err == nil {
			return d + waitMargin
		}
	}
	return v.Wait(getenv)
}

// ParseWait reads a wait: a Go duration (90s, 5m), or seconds.
func ParseWait(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d, nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil && n > 0 {
		return time.Duration(n * float64(time.Second)), nil
	}
	return 0, fmt.Errorf("not a duration: %q (e.g. 90s, 5m, 1h)", s)
}

// AskWait is how long `dunctl ask` waits with no --timeout: in practice
// until the person answers.
const AskWait = 7 * 24 * time.Hour

// stepArg is a step number as a positional argument.
func stepArg(name, desc string) Param {
	return Param{Name: name, Type: "string", Desc: desc, Required: true, Pos: true, Show: "N"}
}

// Verbs is every command.
var Verbs = []Verb{
	{Group: "plan", Name: "add", Method: "plan.add", Help: "Add a step, as todo. The step's body (context, links, notes) is read from stdin when stdin is a file or a pipe.",
		Params: Schema{
			{Name: "title", Type: "string", Desc: "the step's title", Required: true, Pos: true, Show: `"<title>"`},
			{Name: "effort", Type: "string", Desc: "how hard the step is, on the scale N.F (1.0-3.9): N the tier its sub-agent runs on (1 low, 2 medium, 3 high), F the thinking level on that tier's model (.0 lowest, .9 highest); words are points: lowest 1.0, low 1.5, medium 2.5, high 3.5, highest 3.9, <tier>-low N.0, <tier>-medium N.5, <tier>-high N.9; a bare 1, 2 or 3 is the tier at its default effort", Show: "1.0-3.9|low|medium|high|…"},
			{Name: "needs", Type: "array", Desc: "the steps it waits on; another plan's step as <plan>#<step> (a task's id or title slug)", Show: "1,2"},
			{Name: "done_when", Type: "string", Desc: "the check that says it is done: a `command` in backticks that fails until the step is done (single-quote the flag in bash); dun runs it on close", Required: true, Show: `'<check>'`},
			{Name: "report", Type: "string", Desc: "what a sub-agent's report on it must contain (default: files changed, how done when was checked, what is left)", Show: `"<what to report>"`},
			{Name: "files", Type: "array", Desc: "the paths it may touch (a dir/, a glob): a change outside them is a deviation", Show: "a.go,pkg/"},
			{Name: "risks", Type: "string", Desc: "what could go wrong, one line", Show: `"<risk>"`},
			{Name: "agent", Type: "string", Desc: "who works it: main (you, the default) or sub (a sub-agent: dunctl plan go hands it off)", Show: "main|sub"},
			{Name: "isolation", Type: "string", Desc: "where a sub-agent works it: shared (the default) or worktree", Show: "shared|worktree"},
			{Name: "skills", Type: "array", Desc: "skills a sub-agent on it starts wearing (as agent run --skill): each must be one dunctl skill ls lists", Show: "<name>[,<name>]"},
			{Name: "body", Type: "string", Desc: "the step's body: context, links, notes (--note)", StdinOnly: true},
		}, Stdin: "body", StdinShow: "[< body.md]",
		FlagAliases: map[string]string{"desc": "body", "description": "body", "summary": "body", "details": "body", "note": "body", "notes": "body",
			"done": "done_when", "check": "done_when", "risk": "risks", "file": "files", "skill": "skills"},
		Example: "dunctl plan add \"Fix the parser\" --effort medium --done-when '`go test ./parser` passes'"},
	{Group: "plan", Name: "start", Method: "plan.start", Help: "Mark a step [>] doing. Every step it needs must be done.",
		Params: Schema{stepArg("id", "the step")}},
	{Group: "plan", Name: "close", Aliases: []string{"done"}, Method: "plan.close", Help: "Mark a step [x] done, with an account of how its done-when check was met. " +
		"dun first runs the step's done-when command (up to --check-timeout, default 5m), says so on stderr, and closes the step only if it passes. " +
		"Do not run that command yourself beside it, and do not wrap close in timeout: a killed close kills the check and the step stays open.",
		Params: Schema{stepArg("id", "the step"),
			{Name: "account", Type: "string", Desc: "how the check was met", Required: true, Show: `"<what was done>"`},
			{Name: "check_timeout", Type: "string", Desc: "how long the done-when check may run (default 5m, DUN_CHECK_TIMEOUT); dun bounds it: do not wrap close in timeout", Show: "5m"}},
		Timeout: DefaultCheckTimeout + waitMargin, WaitParam: "check_timeout", WaitEnv: "DUN_CHECK_TIMEOUT", Progress: true, Announce: "plan.check_command",
		FlagAliases: map[string]string{"why": "account", "summary": "account", "result": "account"},
		Example:     `dunctl plan close 1 --account "go test ./parser passes"`},
	{Group: "plan", Name: "block", Method: "plan.block", Help: "Mark a step [!] blocked, with why. start takes it back. --blocked-by says who or what it waits on: you (the person: it shows as waiting on them), a name, step N or child N.",
		Params: Schema{stepArg("id", "the step"),
			{Name: "reason", Type: "string", Desc: "what it waits on", Required: true, Show: `"<why>"`},
			{Name: "blocked_by", Type: "string", Desc: "who or what it waits on: you, a person's name, step N, child N", Show: "you|<name>|step N"},
			{Name: "ready_when", Type: "string", Desc: "what unblocks it", Show: `"<condition>"`}},
		FlagAliases: map[string]string{"by": "blocked_by", "blocker": "blocked_by", "waiting_on": "blocked_by", "until": "ready_when"}},
	{Group: "plan", Name: "ask", Method: "plan.ask", Help: "Ask the person something a step waits on, WITHOUT holding your turn: the step goes [!] blocked by you with the ask attached, " +
		"the person answers it in their Asks inbox (the desk) when they can, and the call returns at once. Go on with the other ready steps; " +
		"the answer arrives as a message (\"[plan ask] step N: …\"), is recorded in the step's body, and the step is unblocked. " +
		"Kinds: answer (--option, at least two, a --detail after each, --recommend one; the person may answer in their own words), " +
		"approve (--doc: a file in this folder or the plan dir, shown rendered; they approve it or ask for changes with a note), " +
		"choose (--pick: two or more images side by side, pick one), text (their words only). The kind is inferred from what you give. " +
		"Always give --why: what you weighed and what you recommend, so the person can judge the ask without the chat.",
		Params: Schema{stepArg("id", "the step it waits on"),
			{Name: "question", Type: "string", Desc: "the question, one line", Required: true, Pos: true, Show: `"<question>"`},
			{Name: "options", Type: "array", Flag: "option", Repeat: true, Desc: "an answer to offer (kind answer); once per option, at least two", Show: `"<choice>"`},
			{Name: "details", Type: "array", Flag: "detail", Repeat: true, Follows: "options", Desc: "right after an --option: its tradeoff, one short line", Show: `"<tradeoff>"`},
			{Name: "recommend", Type: "string", Desc: "the option you would pick, as written", Show: `"<choice>"`},
			{Name: "doc", Type: "string", Desc: "a document to approve (kind approve): markdown (.md) is rendered, anything else shown as plain text (a mail draft)", Show: "<file>"},
			{Name: "picks", Type: "array", Flag: "pick", Desc: "images to choose from (kind choose), a comma list", Show: "<a.png,b.png>"},
			{Name: "kind", Type: "string", Desc: "answer, approve, choose or text (default: inferred)", Enum: []string{"answer", "approve", "choose", "text"}, Show: "answer|approve|choose|text"},
			{Name: "why", Type: "string", Desc: "why you ask: what you weighed, and what you recommend and why (shown with the ask, so the person can judge it)", Show: `"<what you weighed; your recommendation>"`},
		},
		FlagAliases: map[string]string{"opt": "options", "rec": "recommend", "recommended": "recommend", "desc": "details", "image": "picks", "images": "picks", "document": "doc"},
		Example:     `dunctl plan ask 5 "Landing hero: pick one" --pick hero-a.png,hero-b.png,hero-c.png`},
	{Group: "plan", Name: "answer", Method: "plan.answer", Help: "Only in an ask's discussion (a session forked from an ask on a plan step), and only once the person has told you their answer in so many words: " +
		"send it to the owner. It shows the person what would be sent and sends it only on their confirmation; the answer is on the working copy as it is now.",
		Params: Schema{
			{Name: "approve", Type: "boolean", Desc: "they approve the document as it is now", Show: ""},
			{Name: "reject", Type: "boolean", Desc: "they reject it (the reason, if they gave one, in --note); not for approving an outbox item, which only they do, in their Outbox", Show: ""},
			{Name: "changes", Type: "boolean", Desc: "the old word for --reject", Show: ""},
			{Name: "choice", Type: "string", Desc: "the option they chose, as written", Show: `"<option>"`},
			{Name: "pick", Type: "string", Desc: "the image they chose, 1 for the first", Show: "N"},
			{Name: "note", Type: "string", Desc: "their words: the reason for a rejection, or what goes with the answer", Show: `"<their words>"`},
		},
		Example: `dunctl plan answer --approve --note "send it Monday"`, Timeout: AskWait},
	{Group: "plan", Name: "drop", Method: "plan.drop", Help: "Mark a step [-] dropped, with why. Steps are dropped, never deleted.",
		Params: Schema{stepArg("id", "the step"),
			{Name: "reason", Type: "string", Desc: "why it is not needed", Required: true, Show: `"<why>"`}}},
	{Group: "plan", Name: "needs", Method: "plan.needs", Help: "Set the steps step N waits on, replacing its needs (a dropped or blocked need holds a step forever); or, with --on, add another plan's step to them. " +
		"Another plan's step is <plan>#<step>: the plan is a task's id (or its last digits) or a slug of its title. Step N starts only once that step is done: this session is woken then, with the step's account. No polling, no watch. " +
		"A cycle through the plans, or a plan or step dund does not know, is refused.",
		Params: Schema{stepArg("id", "the step"),
			{Name: "set", Type: "array", Desc: "the steps it waits on now, replacing its needs (another plan's as <plan>#<step>); none for none", Show: "1,3|none"},
			{Name: "on", Type: "array", Desc: "another plan's step to add to its needs, <plan>#<step>", Show: "<plan>#<step>"}},
		Example: "dunctl plan needs 4 --on write-the-parser#1"},
	{Group: "plan", Name: "import", Method: "plan.import", Help: "Make a plan file the session's plan (docs/plan-format.md). Every problem is reported at once, with its line, and nothing is imported. A plan that has steps already is kept unless --replace. The result file goes beside the file (<name>.result.json).",
		Params: Schema{
			{Name: "path", Type: "string", Desc: "the plan file (- or none: stdin)", Pos: true, Show: "<file>"},
			{Name: "replace", Type: "boolean", Desc: "replace a plan that has steps (refused while a sub-agent works one)", Show: ""},
			{Name: "text", Type: "string", Desc: "the plan's text (the file's, or stdin)", StdinOnly: true},
		}, Stdin: "text", ReadFile: "path", ReadInto: "text",
		Example: "dunctl plan import plan.md"},
	{Group: "plan", Name: "spawn", Method: "plan.spawn", Help: "Start a NEW session that owns a plan file (docs/plan-format.md) and carries it out to completion (/until plan): it closes its own steps as their checks pass, " +
		"and tells this session when the plan is done, when a step is blocked on someone, or when its run stops short (a [scheduled … from session …] message). " +
		"It runs at this session's isolation profile or a stricter one. Spawn as many as there are plans: dund runs plans.running owners at once (3) and queues the rest, one owner at a time in a folder, " +
		"and pauses a plan whose spend reaches its budget, with an ask to the person.",
		Params: Schema{
			{Name: "path", Type: "string", Desc: "the plan file (- or none: stdin)", Pos: true, Show: "<plan.md|->"},
			{Name: "folder", Type: "string", Desc: "the folder it works in (default: this session's)", Show: "<dir>"},
			{Name: "model", Type: "string", Desc: "its model (default: dun's default)", Show: "<model>"},
			{Name: "profile", Type: "string", Desc: "its isolation profile: this session's (the default) or a stricter one", Show: "<profile>"},
			{Name: "budget", Type: "string", Desc: "its spend budget in USD, as the gateway reports cost (default: plans.budget, $2; 0: none)", Show: "<$>"},
			{Name: "worktree", Type: "boolean", Desc: "it works in a git worktree of its own, so it need not wait for another owner in its folder", Show: ""},
			{Name: "text", Type: "string", Desc: "the plan's text (the file's, or stdin)", StdinOnly: true},
		}, Stdin: "text", ReadFile: "path", ReadInto: "text", Timeout: 3 * time.Minute,
		Example: "dunctl plan spawn release.md --folder ../site"},
	{Group: "task", Name: "create", Method: "task.create", Help: "Create a task: a one-goal plan owned by a NEW session, which carries it out to completion and may break it into steps (plan spawn's machinery). " +
		"It is done only when its done-when passes; with no backticked command in it, the person approves the owner's account (an approve ask). " +
		"The owner tells this session when the task is done, blocked on someone, or stopped short; it runs when a running slot is free (plans.running), and pauses at its spend budget with an ask to the person.",
		Params: Schema{
			{Name: "title", Type: "string", Desc: "the task, one line", Pos: true, Required: true, Show: `"<title>"`},
			{Name: "done_when", Type: "string", Desc: "how it is known done: a backticked command that must pass (default: the person approves the account)", Show: `"<check>"`},
			{Name: "context", Type: "string", Desc: "a file of what the owner needs to know (-: stdin)", Show: "<file|->"},
			{Name: "folder", Type: "string", Desc: "the folder it works in (default: this session's)", Show: "<dir>"},
			{Name: "model", Type: "string", Desc: "its model (default: dun's default)", Show: "<model>"},
			{Name: "budget", Type: "string", Desc: "its spend budget in USD, as the gateway reports cost (default: plans.budget, $2; 0: none)", Show: "<$>"},
			{Name: "profile", Type: "string", Desc: "its isolation profile: this session's (the default) or a stricter one", Show: "<profile>"},
			{Name: "worktree", Type: "boolean", Desc: "it works in a git worktree of its own, so it need not wait for another owner in its folder", Show: ""},
			{Name: "for", Type: "string", Desc: "a step of this plan that is to need the task: it starts once the task is done, and this session is woken then with its account", Show: "N"},
			{Name: "context_text", Type: "string", Desc: "the context's text (the file's, or stdin)", StdinOnly: true},
		}, Stdin: "context_text", ReadFile: "context", ReadInto: "context_text", Timeout: 3 * time.Minute,
		Example: "dunctl task create \"Answer the vendor's contract email\" --done-when \"`test -f reply.md`\""},
	{Group: "plan", Name: "result", Method: "plan.result", Help: "Write the plan's result file now: per step its status, report, check, tokens, rounds and reopens, and totals (docs/plan-format.md). The session's end writes it too.",
		Params: Schema{{Name: "path", Type: "string", Desc: "where (default: DUN_PLAN_RESULT, else beside the imported plan, else the plan dir)", Show: "<file>"}}},
	{Group: "plan", Name: "reopen", Method: "plan.reopen", Help: "Send step N back to a sub-agent with why, and its previous report. After 2 reopens the step is blocked instead, and it is yours to decide.",
		Params: Schema{stepArg("id", "the step"),
			{Name: "reason", Type: "string", Desc: "what is wrong with the work", Required: true, Show: `"<why>"`}},
		FlagAliases: map[string]string{"why": "reason"},
		Example:     `dunctl plan reopen 2 --reason "go test ./parser fails: TestEmpty"`},
	{Group: "plan", Name: "show", Method: "plan.show", Help: "Print the plan (one line per step, then what is ready), or step N's whole section.",
		Params: Schema{{Name: "id", Type: "string", Desc: "the step (default: the whole plan)", Pos: true, Show: "N"}}},
	{Group: "plan", Name: "go", Method: "plan.go", Help: "Start a sub-agent on every step that can go now: ready (todo, needs done) or the [>] step dun just gave you, with an effort, and no sub-agent on it. " +
		"Prints each step with the tier, model and effort its sub-agent gets, as agent run --step N would start it; at most agents.max at once, the rest listed as left. " +
		"Steps whose files: overlap still start, with a note per collision. A plan with no needs: or files: starts one sub-agent (it has nothing to order or separate steps by); raise the limit with plan set-agent-max. " +
		"Nothing else starts sub-agents: writing effort: or owner: in the plan starts nothing (owner: is dun's).",
		Params:  Schema{{Name: "dry", Type: "boolean", Desc: "print the list only; start nothing", Show: ""}},
		Example: "dunctl plan go --dry"},
	{Group: "plan", Name: "set-agent-max", Method: "plan.set-agent-max", Help: "Set how many sub-agents run at once (agents.max) for this session; with no number, show the limit and where it comes from. The same limit as /limits agents.",
		Params:  Schema{{Name: "n", Type: "string", Desc: "the limit, at least 1 (default: show it)", Pos: true, Show: "<n>"}},
		Example: "dunctl plan set-agent-max 4"},
	{Group: "agent", Name: "run", Method: "agent.run", Help: "Start a sub-agent on step N: its brief is the step's section (title, done when, body). It works with bash, read and write, at the step's effort. Its report arrives as a notice; you check it and close the step.",
		Params: Schema{{Name: "step", Type: "string", Desc: "the step it works", Required: true, Show: "N"},
			{Name: "tier", Type: "string", Desc: "the model tier (default: the step's effort picks it; the old names fast, work, think are read)", Show: "low|medium|high"},
			{Name: "model", Type: "string", Desc: "a model, above the tier ([provider/]model)", Show: "<id>"},
			{Name: "effort", Type: "string", Desc: "on the scale, as a step's effort (2.5: the medium tier at its model's .5 level; --tier, when given, wins over the integer); provider level words (xhigh) are refused (default: the step's effort)", Show: "1.0-3.9|low|medium|high|…"},
			{Name: "skill", Type: "array", Desc: "skills the sub-agent starts wearing (as dunctl skill use): their text is in its instructions for the whole run", Show: "<name>[,<name>]"},
			{Name: "profile", Type: "string", Desc: "its isolation profile: the session's (default) or a stricter one; a looser one is refused (only the person widens the session's)", Show: "open|loose|balanced|secure|paranoid"}}},
	{Group: "agent", Name: "tell", Method: "agent.tell", Help: "Send a message to the sub-agent on step N: more work, or the answer to its question.",
		Params: Schema{stepArg("step", "the sub-agent's step"),
			{Name: "message", Type: "string", Desc: "the message", Required: true, Pos: true, Show: `"<msg>"`}}},
	{Group: "agent", Name: "stop", Method: "agent.stop", Help: "Stop the sub-agent on step N. The step stays as it is.",
		Params: Schema{stepArg("step", "the sub-agent's step")}},
	{Group: "agent", Name: "ls", Method: "agent.ls", Help: "List the sub-agents: step, child, state (running, waiting-job: its turn ended and its jobs run, waiting-on-ask, done, stopped), effort, runtime, its last report's first line."},
	{Group: "bash", Name: "ls", Method: "bash.ls", Help: "List your background jobs: id, pid, state, runtime, command, output and stdin paths, monitor."},
	{Group: "bash", Name: "kill", Method: "bash.kill", Help: "End background job N and everything it started. Its end arrives as a notice.",
		Params: Schema{stepArg("id", "the job"),
			{Name: "signal", Type: "string", Desc: "the signal (default TERM: then KILL after a grace)", Show: "TERM|INT|HUP|KILL|…"}}},
	{Group: "bash", Name: "monitor", Method: "bash.monitor", Help: "Set when background job N tells you about itself; with no flags, show it. Reports say how much it wrote to stdout/stderr, not what.",
		Params: Schema{stepArg("id", "the job"),
			{Name: "every", Type: "string", Desc: "a report of new output at most this often, at least 60s; 0 off", Show: "60s"},
			{Name: "every_bytes", Type: "string", Desc: "a report each N more bytes written; 0 off", Show: "N"},
			{Name: "mute", Type: "string", Desc: "on: no reports and no end notice; it keeps running", Enum: []string{"on", "off"}, Show: "on|off"},
			{Name: "match", Type: "string", Desc: "a notice when a complete output line matches this regex, with 2 lines of context", Show: "RE"},
			{Name: "ignore", Type: "string", Desc: "output lines matching this regex are noise: never a match, and not output for reports or for how long the job has been quiet", Show: "RE"},
			{Name: "heartbeat", Type: "string", Desc: "a still-running reminder after this much silence, 1m to 60m (default 5m)", Show: "5m"},
		}},
	{Group: "skill", Name: "ls", Method: "skill.ls", Help: "List the skills you can use: name and one-line description, (worn) on the ones you wear. Skills the user switched off are not listed; --all lists every skill with its state and source, and every SKILL.md that is not a skill here, with why.",
		Params: Schema{{Name: "all", Type: "boolean", Desc: "every skill with its state (on, off, the user's to start, worn) and where it is from, then the SKILL.md files skipped and why (bad frontmatter, a name clash, a disabled plugin)", Show: ""}}},
	{Group: "skill", Name: "show", Method: "skill.show", Help: "Print a skill's instructions and the paths of its other files. Follow what it says.",
		Params: Schema{{Name: "name", Type: "string", Desc: "the skill's name", Required: true, Pos: true, Show: "<name>"}}},
	{Group: "skill", Name: "use", Aliases: []string{"wear"}, Method: "skill.use", Help: "Wear a skill: its text goes into your instructions and stays there, through compaction and resume, until skill drop. Prints the text now. For a skill that should shape all your work from here on; skill show is for one look.",
		Params:  Schema{{Name: "name", Type: "string", Desc: "the skill's name", Required: true, Pos: true, Show: "<name>"}},
		Example: "dunctl skill use code-review"},
	{Group: "skill", Name: "drop", Method: "skill.drop", Help: "Take off a skill you wear: its text leaves your instructions from your next turn on.",
		Params: Schema{{Name: "name", Type: "string", Desc: "the skill's name", Required: true, Pos: true, Show: "<name>"}}},
	{Group: "skill", Name: "drafts", Method: "skill.drafts", Help: "List the skill drafts dun extracted from this project's sessions (main session only). A draft is not a skill until the user approves it with /skill approve <name>: tell the user when there are drafts; you cannot approve or reject them."},
	{Group: "memory", Name: "search", Method: "memory.search", Help: "Search the notes saved for this project and every project (and the strategies and constraints): one line per hit, its id (kind:name) and question. read memory:<name> prints a note.",
		Params:  Schema{{Name: "query", Type: "string", Desc: "what to look for, in words", Required: true, Pos: true, Show: `"<query>"`}},
		Example: `dunctl memory search "how to deploy"`},
	{Group: "memory", Name: "add", Method: "memory.add", Help: "Save a note for later sessions on this project; it comes back unasked when a later conversation is about it. " +
		"Save ONLY what a later session needs and cannot get from the code, the git history or the docs: the user's preferences and corrections, " +
		"decisions and their reasons, pitfalls found the hard way. Not code facts, file contents or task progress. One fact per note, written to stand alone; " +
		"no reason or consequence nobody stated, no dates. When the user asked you to remember it, dun asks them where to keep it " +
		"(this session, this project, or everywhere); do not ask them yourself. Prints the note's id.",
		Params: Schema{
			{Name: "content", Type: "string", Desc: "the note: the fact and where it applies", Required: true, Pos: true, Show: `"<note>"`},
			{Name: "question", Type: "string", Desc: "the question it answers, in the words a later user would ask it", Show: `"<question>"`},
			{Name: "kind", Type: "string", Desc: "memory (a fact, default); strategy (an approach that worked); constraint (a rule the user set, only when the user states it)", Enum: []string{"memory", "strategy", "constraint"}, Show: "memory|strategy|constraint"},
			{Name: "name", Type: "string", Desc: "a short name, a few words (required for strategy and constraint)", Show: `"<name>"`},
			{Name: "tags", Type: "array", Desc: "a few short topic words", Show: "build,deploy"},
			{Name: "scope", Type: "string", Desc: "where it holds: session (this session and its sub-agents), project (default), global (every project: how the user works)", Enum: []string{"session", "project", "global"}, Show: "session|project|global"},
			{Name: "global", Type: "boolean", Desc: "same as --scope global", Show: ""},
		},
		FlagAliases: map[string]string{"text": "content", "note": "content", "tag": "tags"},
		Example:     `dunctl memory add "Deploys go through make site-push, never a manual copy" --question "how do I deploy the site?"`},
	{Group: "memory", Name: "rm", Aliases: []string{"void"}, Method: "memory.rm", Help: "Void a note that no longer holds, with the evidence. It is kept on disk, out of search. To correct one: rm it, then add the corrected note.",
		Params: Schema{{Name: "id", Type: "string", Desc: "the note: memory:<name> (strategy:<name>, constraint:<name>) as search prints it, or its file path", Required: true, Pos: true, Show: "<id>"},
			{Name: "why", Type: "string", Desc: "the evidence: the user's own words, or the file you read and what it says", Required: true, Show: `"<evidence>"`},
			{Name: "source", Type: "string", Desc: "who says so: the user, or the code as it is now", Required: true, Enum: []string{"user", "code"}, Show: "user|code"},
		},
		Example: `dunctl memory rm memory:deploy-path --why "the Makefile has no site-push target now" --source code`},
	{Group: "loop", Name: "ls", Default: true, Method: "loop.ls", Help: "List this session's loops (/loop): id, pace, runs, next run, gate, prompt. Also: dunctl loop. " +
		"The user makes a loop with /loop; you make yours with `dunctl loop set`. A loop the user set stands against " +
		"`dunctl loop stop`, `next` and `gate`: those are refused on it, and it fires on as it is. " +
		"To wait on a condition (CI green, a server up, a file there) without spending turns, " +
		"suggest they type /loop <interval> --gate '<cmd>' <prompt>: dund runs the command each interval and wakes you, " +
		"with its output, only when it exits 0."},
	{Group: "loop", Name: "stop", Method: "loop.stop", Help: "Stop this session's loop that fired last (the one whose prompt you are answering). " +
		"A loop the user set stands: this is refused on it.",
		Params: Schema{{Name: "reason", Type: "string", Desc: "a few words for the user", Show: `"<why>"`}}},
	{Group: "loop", Name: "next", Method: "loop.next", Help: "Set when this session's loop that fired last runs next, from now (1m to 24h; outside that it is clamped). " +
		"A loop the user set stands: this is refused on it.",
		Params: Schema{{Name: "interval", Type: "string", Desc: "time until the next run, e.g. 15m, 2h", Required: true, Pos: true, Show: "<interval>"},
			{Name: "reason", Type: "string", Desc: "a few words for the user", Show: `"<why>"`}},
		Example: `dunctl loop next 30m --reason "the build takes about that long"`},
	{Group: "loop", Name: "gate", Method: "loop.gate", Help: "Set a gate on this session's loop that fired last (the one whose prompt you are answering): a bash command " +
		"dund runs before the loop's next run, and the loop fires only when it exits 0. \"\" removes this loop's own gate. " +
		"It is recorded as yours — the user sees model-set gates in /schedule list. A gate the user set stands: this is refused on it.",
		Params: Schema{{Name: "gate", Type: "string", Desc: "the command to run before the next run; \"\" removes this loop's own gate", Required: true, Pos: true, Show: "<cmd>"},
			{Name: "reason", Type: "string", Desc: "a few words for the user", Show: `"<why>"`}},
		Example: `dunctl loop gate "make check"`},
	{Group: "loop", Name: "set", Method: "loop.set", Help: "Set a new loop of this session, recorded against it as yours (the model's): one trigger — " +
		"--every <interval> (1m to 24h), --cron \"<expr>\" (5 fields, the local zone) or --idle <after> (none: you pace it with `dunctl loop next`) — " +
		"and the action: the <prompt>, or --plan [--step N] (a plan firing: starts ready steps with no model call; it needs a trigger). " +
		"You keep one: a new `dunctl loop set` replaces your last. It never replaces a loop the user set, and the user's own loops stand against `dunctl loop stop`, `next` and `gate`; " +
		"a loop you set you may pace, stop and gate.",
		Params: Schema{
			{Name: "text", Type: "string", Desc: "what the loop runs: the prompt (none with --plan)", Pos: true, Show: "<prompt>"},
			{Name: "every", Type: "string", Desc: "the interval, e.g. 15m; with no trigger you pace it with `dunctl loop next`", Show: "<interval>"},
			{Name: "cron", Type: "string", Desc: "a 5-field cron expression in the local zone, firing at each minute it names", Show: `"<expr>"`},
			{Name: "idle", Type: "string", Desc: "fire once the session has been out of a turn this long (0s: as soon as a turn ends)", Show: "<after>"},
			{Name: "plan", Type: "boolean", Desc: "the action is a plan firing, not a prompt: with step, starts that step's sub-agent when it is ready; alone, every ready agent: sub step up to agents.max", Show: ""},
			{Name: "step", Type: "string", Desc: "with --plan: the step to start (\"\": every ready agent: sub step)", Show: "N"},
			{Name: "reason", Type: "string", Desc: "a few words for the user", Show: `"<why>"`},
		},
		Example: `dunctl loop set --every 30m "check the deploy"`},
	{Group: "session", Name: "show", Default: true, Method: "session.show", Help: "This session: id, name, workspace, profile, model, state, task; a sub-agent's parent and step; background jobs. Also: dunctl session."},
	{Group: "session", Name: "parent", Method: "session.parent", Help: "A sub-agent's parent: the session that started it, its task and state, and the plan step this sub-agent works."},
	{Name: "sessions", Method: "sessions", Help: "The user's other live root sessions under dund (not sub-agents): name, id, idle or busy, last activity, workspace, task. Read only."},
	{Name: "search", Method: "search", Help: "Search this project's code and docs, the saved notes and this session's folded history: ranked hits, each its file:lines, symbol, score and up to 3 snippet lines. read <path> takes the rest. " +
		"With dund down, code, docs and history say so (use grep); notes still answer.",
		Params: Schema{
			{Name: "query", Type: "string", Desc: "what to look for, in words or an identifier", Required: true, Pos: true, Show: `"<query>"`},
			{Name: "in", Type: "string", Desc: "where to look, a comma list (default: all)", Show: "code,docs,sessions,memory"},
			{Name: "limit", Type: "string", Desc: "hits per source (default 6, at most 20)", Show: "N"},
			{Name: "path", Type: "string", Desc: "only files matching this glob under the workspace: src/**/*.go, or a bare *_test.go for any directory", Show: "<glob>"},
		},
		Example: `dunctl search "retry backoff" --in code --path 'internal/**/*.go'`},
	{Name: "ask", Method: "ask", Help: "Ask the user one question and wait. Prints the option picked (with --multi one line per pick); " +
		"words of their own are marked as such; a skip or a timeout says to decide yourself and say what you decided. " +
		"Give at least two options, a --detail after each (its tradeoff, one line), and --recommend the one you would pick. " +
		"The user can always type something else (--closed: not for a closed set like yes/no) or skip. " +
		"One question per call: ask the next after this answer. Run it alone as the bash command: then a dun restart while it waits asks it again. " +
		"From a sub-agent it is a question to the agent that started it (options and flags are sent with it): then end your turn, the answer is your next message.",
		Params: Schema{
			{Name: "question", Type: "string", Desc: "the question", Required: true, Pos: true, Show: `"<question>"`},
			{Name: "options", Type: "array", Flag: "option", Repeat: true, Desc: "a choice; once per option, at least two", Show: `"<choice>"`},
			{Name: "details", Type: "array", Flag: "detail", Repeat: true, Follows: "options", Desc: "right after an --option: its tradeoff, one short line", Show: `"<tradeoff>"`},
			{Name: "recommended", Type: "array", Flag: "recommend", Repeat: true, Desc: "the one option you recommend, as written (once; with --multi optional)", Show: `"<choice>"`},
			{Name: "multi", Type: "boolean", Desc: "the user may pick several options", Show: ""},
			{Name: "closed", Type: "boolean", Desc: "the options are the only answers: no row for the user's own words", Show: ""},
			{Name: "timeout", Type: "string", Desc: "stop waiting after this long, then decide yourself (default: until answered)", Show: "5m"},
		},
		FlagAliases: map[string]string{"options": "options", "opt": "options", "recommended": "recommended", "rec": "recommended", "details": "details", "desc": "details"},
		Example:     `dunctl ask "Which database?" --option SQLite --detail "one file, no server; one writer" --option Postgres --detail "a server to run; scales" --recommend SQLite`,
		Timeout:     AskWait, WaitParam: "timeout"},
	{Name: "recap", Method: "recap", Help: "Replace this turn's work, since the latest message to you, with a summary: what happened and what is true now, " +
		"standing on its own. Your own context only: a parent's or a sub-agent's. Each removed call stays as a one-line stub with the path " +
		"of its result, to read again. The summary is read from stdin when stdin is a file or a pipe, else from --summary.",
		Params: Schema{
			{Name: "summary", Type: "string", Desc: "the account that replaces the span (or on stdin)", Show: `"<what is true now>"`},
			{Name: "from", Type: "string", Desc: "start later: after the entry in this turn that has this exact phrase", Show: `"<phrase>"`},
			{Name: "keep", Type: "array", Desc: "results to keep word for word, by a phrase from the call", Show: `"<phrase>,…"`},
			{Name: "drop", Type: "array", Desc: "calls to remove with no stub, named as for keep", Show: `"<phrase>,…"`},
		}, Stdin: "summary", StdinShow: "[< summary.md]"},
}

// Groups are the verb groups, in order.
var Groups = []string{"plan", "task", "agent", "bash", "skill", "memory", "loop", "session"}

func (v Verb) full() string {
	if v.Group == "" {
		return Cmd + " " + v.Name
	}
	return Cmd + " " + v.Group + " " + v.Name
}

// Usage is the verb's one-line form.
func (v Verb) Usage() string {
	parts := []string{v.full()}
	for _, p := range v.Params {
		switch {
		case p.Pos && p.Required:
			parts = append(parts, p.Show)
		case p.Pos:
			parts = append(parts, "["+p.Show+"]")
		case p.flag() != "" && p.Type == "boolean":
			parts = append(parts, "[--"+p.flag()+"]")
		case p.flag() != "":
			s := "--" + p.flag() + " " + p.Show
			if !p.Required {
				s = "[" + s + "]"
			}
			if p.Repeat {
				s += "…"
			}
			parts = append(parts, s)
		}
	}
	if v.StdinShow != "" {
		parts = append(parts, v.StdinShow)
	}
	return strings.Join(parts, " ")
}

// HelpText is the verb's --help.
func (v Verb) HelpText() string {
	var b strings.Builder
	b.WriteString(v.Usage() + "\n  " + v.Help + "\n")
	for _, p := range v.Params {
		if f := p.flag(); f != "" && p.Type == "boolean" {
			fmt.Fprintf(&b, "  --%s  %s\n", f, p.Desc)
		} else if f != "" {
			fmt.Fprintf(&b, "  --%s %s  %s\n", f, p.Show, p.Desc)
		}
	}
	b.WriteString("  --session <id>  the session (default $DUN_SESSION)\n")
	return b.String()
}

// PlanFileNote heads `dunctl plan --help`: the file is the edit surface,
// the verbs are for what the file may not do (docs/sessions.md "Plan file").
const PlanFileNote = "The plan is the file $DUN_PLAN: edit it to add, change, start [>] or block [!] steps. " +
	"close, drop and reopen are verbs only; go (or agent run --step N) starts sub-agents."

// GroupHelp is a group's --help: each verb's usage and help.
func GroupHelp(group string) string {
	var b strings.Builder
	if group == "plan" {
		b.WriteString(PlanFileNote + "\n")
	}
	for _, v := range Verbs {
		if v.Group == group {
			b.WriteString(v.Usage() + "\n  " + v.Help + "\n")
		}
	}
	b.WriteString("Each verb takes --help, and --session <id> (default $DUN_SESSION).\n")
	return b.String()
}

// Help is `dunctl --help`: every verb's usage and the first sentence of
// its help.
func Help() string {
	var b strings.Builder
	b.WriteString(Cmd + ": this dun session's plan, tasks, sub-agents, background jobs, skills, memory, loops, session info, search, ask, recap and MCP servers.\n")
	for _, v := range Verbs {
		first, _, _ := strings.Cut(v.Help, ". ")
		b.WriteString(v.Usage() + "\n  " + strings.TrimSuffix(first, ".") + ".\n")
	}
	b.WriteString(MCPHelp)
	b.WriteString("Each command takes --help.\n")
	return b.String()
}

func isGroup(name string) bool {
	for _, g := range Groups {
		if g == name {
			return true
		}
	}
	return false
}

// groupDefault is the group's Default verb.
func groupDefault(group string) (Verb, bool) {
	for _, v := range Verbs {
		if v.Group == group && v.Default {
			return v, true
		}
	}
	return Verb{}, false
}

func find(group, name string) (Verb, bool) {
	for _, v := range Verbs {
		if v.Group == group && (v.Name == name || slices.Contains(v.Aliases, name)) {
			return v, true
		}
	}
	return Verb{}, false
}

// refused are verbs ("group name") and flags ("group --flag") that a model
// reaches for and may not have, with the reason, so the refusal says why
// rather than "no verb". `loop gate` is a real verb; a --gate flag on the
// other loop verbs is not: the gate rides `dunctl loop gate`.
var refused = map[string]string{
	"loop --gate": loopGateRefusal,
}

const loopGateRefusal = "a loop's gate is `dunctl loop gate '<cmd>'` on this session's own loop, not a flag here. " +
	"A gate the user set stands: only the user changes or removes it (/loop --gate, /schedule edit <id> --gate)"

// Parse reads args (after "dunctl") into the verb and its params, the
// --session flag and whether help was asked. A help request returns the
// text to print in help.
func Parse(args []string) (v Verb, params map[string]any, session, help string, err error) {
	if len(args) == 0 {
		return v, nil, "", "", fmt.Errorf("no command\n%s", Help())
	}
	if isHelp(args[0]) {
		return v, nil, "", Help(), nil
	}
	rest := args[1:]
	var ok bool
	if v, ok = find("", args[0]); !ok {
		group := args[0]
		if !isGroup(group) {
			return v, nil, "", "", fmt.Errorf("%s: no command %q\n%s", Cmd, group, Help())
		}
		if len(rest) > 0 && isHelp(rest[0]) {
			return v, nil, "", GroupHelp(group), nil
		}
		if len(rest) == 0 || strings.HasPrefix(rest[0], "--") {
			// `dunctl loop`, `dunctl session --session X`: the group's default verb.
			if v, ok = groupDefault(group); !ok {
				if len(rest) == 0 {
					return v, nil, "", GroupHelp(group), nil
				}
				return v, nil, "", "", fmt.Errorf("%s %s: no verb %q\n%s", Cmd, group, rest[0], GroupHelp(group))
			}
		} else if v, ok = find(group, rest[0]); !ok {
			if why, ok := refused[group+" "+rest[0]]; ok {
				return v, nil, "", "", fmt.Errorf("%s %s %s: refused: %s", Cmd, group, rest[0], why)
			}
			return v, nil, "", "", fmt.Errorf("%s %s: no verb %q\n%s", Cmd, group, rest[0], GroupHelp(group))
		} else {
			rest = rest[1:]
		}
	}
	params = map[string]any{}
	var pos []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if isHelp(a) {
			return v, nil, "", v.HelpText(), nil
		}
		if !strings.HasPrefix(a, "--") || a == "--" {
			pos = append(pos, a)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if why, ok := refused[v.Group+" --"+name]; ok && v.Group != "" {
			return v, nil, "", "", fmt.Errorf("%s: --%s refused: %s", v.full(), name, why)
		}
		if bp, ok := v.param(name); ok && bp.Type == "boolean" && !bp.Pos && !bp.StdinOnly {
			on := true
			if hasVal {
				on = val == "true" || val == "1" || val == "yes"
			}
			params[bp.Name] = on
			continue
		}
		if !hasVal {
			if i+1 >= len(rest) {
				return v, nil, "", "", fmt.Errorf("%s: --%s needs a value\n%s", v.full(), name, v.Usage())
			}
			i++
			val = rest[i]
		}
		if name == "session" {
			session = val
			continue
		}
		p, ok := v.param(name)
		if !ok {
			return v, nil, "", "", fmt.Errorf("%s: unknown flag --%s\n%s", v.full(), name, v.Usage())
		}
		if p.Pos || p.StdinOnly {
			params[p.Name] = val // --title "x" for the positional title, --desc "x" for the body
			continue
		}
		if p.Follows != "" {
			lead, _ := params[p.Follows].([]string)
			list, _ := params[p.Name].([]string)
			fl := "--" + p.Follows
			if lp, ok := v.param(p.Follows); ok {
				fl = "--" + lp.flag()
			}
			switch {
			case len(lead) == 0:
				return v, nil, "", "", fmt.Errorf("%s: --%s goes after the %s it is about\n%s", v.full(), p.flag(), fl, v.Usage())
			case len(list) >= len(lead):
				return v, nil, "", "", fmt.Errorf("%s: one --%s per %s, right after it\n%s", v.full(), p.flag(), fl, v.Usage())
			}
			for len(list) < len(lead)-1 {
				list = append(list, "")
			}
			params[p.Name] = append(list, val)
		} else if p.Type == "array" && p.Repeat {
			list, _ := params[p.Name].([]string)
			params[p.Name] = append(list, val)
		} else if p.Type == "array" {
			var list []string
			for _, x := range strings.Split(val, ",") {
				if x = strings.TrimSpace(x); x != "" {
					list = append(list, x)
				}
			}
			params[p.Name] = list
		} else {
			params[p.Name] = val
		}
	}
	n := 0
	for _, p := range v.Params {
		if !p.Pos {
			continue
		}
		if _, given := params[p.Name]; given && n >= len(pos) {
			// by a flag: --title "x"
		} else if n < len(pos) {
			params[p.Name] = pos[n]
		} else if p.Required {
			return v, nil, "", "", fmt.Errorf("%s: missing %s\n%s%s", v.full(), p.Show, v.Usage(), v.exampleLine())
		}
		n++
	}
	if len(pos) > n {
		return v, nil, "", "", fmt.Errorf("%s: too many arguments (quote a title or a message)\n%s", v.full(), v.Usage())
	}
	for _, p := range v.Params {
		if _, ok := params[p.Name]; p.Required && !p.Pos && !ok {
			return v, nil, "", "", fmt.Errorf("%s: --%s is required\n%s%s", v.full(), p.flag(), v.Usage(), v.exampleLine())
		}
	}
	return v, params, session, "", nil
}

// exampleLine is the verb's example as an error's last line ("" none).
func (v Verb) exampleLine() string {
	if v.Example == "" {
		return ""
	}
	return "\nExample: " + v.Example
}

// param is the flag param named name (its --flag or its key).
func (v Verb) param(name string) (Param, bool) {
	if to, ok := v.FlagAliases[name]; ok {
		name = to
	}
	for _, p := range v.Params {
		if f := p.flag(); f != "" && (f == name || p.Name == name) {
			return p, true
		}
		if (p.Pos || p.StdinOnly) && p.Name == name {
			return p, true
		}
	}
	return Param{}, false
}

func isHelp(a string) bool { return a == "--help" || a == "-h" || a == "help" }

// MCP is `dunctl mcp …` (internal/mcpx/cli, set by the binary): its
// commands are made at run time from the servers' schemas, not from
// Verbs. stdin is nil when it holds no data.
var MCP func(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int

// MCPHelp is `dunctl --help`'s line for mcp.
const MCPHelp = Cmd + " mcp [<server> [<tool> [flags]]] [--help]\n  This session's MCP servers: list them, a server's tools, a tool's flags; call a tool.\n"

// Run is the command line: parse args, call the session's socket, print
// the answer. stdin is read for a verb's Stdin param when stdinData is
// true (stdin is a file or a pipe). The exit code: 0 done, 1 refused or
// failed, 2 a usage error.
func Run(args []string, getenv func(string) string, stdin io.Reader, stdinData bool, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "mcp" && MCP != nil {
		if !stdinData {
			stdin = nil
		}
		return MCP(args[1:], getenv, stdin, stdout, stderr)
	}
	v, params, session, help, err := Parse(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if help != "" {
		fmt.Fprint(stdout, help)
		return 0
	}
	if v.ReadFile != "" {
		if p, _ := params[v.ReadFile].(string); p != "" && p != "-" {
			b, err := os.ReadFile(p)
			if err != nil {
				fmt.Fprintf(stderr, "%s: %v\n", v.full(), err)
				return 1
			}
			params[v.ReadInto] = string(b)
			if abs, err := filepath.Abs(p); err == nil {
				params[v.ReadFile] = abs
			}
		} else {
			delete(params, v.ReadFile)
		}
	}
	if _, has := params[v.Stdin]; v.Stdin != "" && !has && stdinData && stdin != nil {
		if b, err := io.ReadAll(io.LimitReader(stdin, MaxLine/2)); err == nil && strings.TrimSpace(string(b)) != "" {
			params[v.Stdin] = string(b)
		}
	}
	env := FromEnv(session, getenv)
	if env.Sock == "" {
		fmt.Fprintf(stderr, "%s: no control socket: run it from a dun session's bash (DUN_CTL, DUN_SESSION)\n", v.full())
		return 1
	}
	raw, _ := json.Marshal(params)
	if v.Announce != "" {
		actx, acancel := context.WithTimeout(context.Background(), 5*time.Second)
		rep, err := Call(actx, env.Sock, Request{ID: 1, Method: v.Announce, Token: env.Token, Session: env.Session, Params: raw})
		acancel()
		var t Text
		if err == nil && rep.Error == nil && json.Unmarshal(rep.Result, &t) == nil && strings.TrimSpace(t.Text) != "" {
			fmt.Fprintf(stderr, "%s: %s\n", v.full(), strings.TrimSpace(t.Text))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), v.WaitFor(params, getenv))
	defer cancel()
	var sig chan os.Signal
	if v.Progress {
		stop := progress(v, params, stderr)
		defer stop()
		sig = make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(sig)
		go func() {
			if _, ok := <-sig; ok {
				cancel()
			}
		}()
	}
	rep, err := Call(ctx, env.Sock, Request{ID: 1, Method: v.Method, Token: env.Token, Session: env.Session, Params: raw})
	if err != nil {
		if sig != nil && errors.Is(ctx.Err(), context.Canceled) {
			// timeout(1) or ^C: said, so a killed close does not read as a quiet success.
			fmt.Fprintf(stderr, "%s: stopped by a signal before dun answered: what it was running was killed, and nothing was changed\n", v.full())
			return 143
		}
		fmt.Fprintf(stderr, "%s: %v\n", v.full(), err)
		return 1
	}
	if rep.Error != nil {
		fmt.Fprintf(stderr, "%s: %s\n", v.full(), rep.Error.Message)
		return 1
	}
	if rep.V > ProtocolVersion {
		fmt.Fprintf(stderr, "%s: the socket speaks protocol v%d; this dunctl knows v%d\n", v.full(), rep.V, ProtocolVersion)
		return 1
	}
	var t Text
	if json.Unmarshal(rep.Result, &t) == nil && t.Text != "" {
		fmt.Fprint(stdout, strings.TrimRight(t.Text, "\n")+"\n")
	}
	return 0
}

// progress prints a line to stderr every ProgressEvery until stop: a long
// call (a close's check) is seen to be alive.
func progress(v Verb, params map[string]any, stderr io.Writer) (stop func()) {
	done := make(chan struct{})
	id, _ := params["id"].(string)
	go func() {
		t := time.NewTicker(ProgressEvery)
		defer t.Stop()
		start := time.Now()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				fmt.Fprintf(stderr, "%s %s: still checking (%ds); dun bounds the check, do not wrap this in timeout\n", v.full(), id, int(time.Since(start).Seconds()))
			}
		}
	}()
	return func() { close(done) }
}
