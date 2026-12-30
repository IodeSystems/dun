package ctl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	// OneLineMissing reports a missing or blank required positional as
	// one line naming the usage, instead of usage plus example: the
	// form itself is the fix (rename).
	OneLineMissing bool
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
}

// DefaultCheckTimeout bounds a done-when check (a close in the plan file, a conductor join).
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
// sandboxAlias reads --profile as --sandbox: its name before 2026-12-17
// (deprecated).
var sandboxAlias = map[string]string{"profile": "sandbox"}

var Verbs = []Verb{
	{Group: "plan", Name: "import", Method: "plan.import", Help: "Make a plan file the session's plan (docs/plan-format.md). Every problem is reported at once, with its line, and nothing is imported. A plan that has steps already is kept unless --replace. The result file goes beside the file (<name>.result.json).",
		Params: Schema{
			{Name: "path", Type: "string", Desc: "the plan file (- or none: stdin)", Pos: true, Show: "<file>"},
			{Name: "replace", Type: "boolean", Desc: "replace a plan that has steps (refused while a sub-agent works one)", Show: ""},
			{Name: "text", Type: "string", Desc: "the plan's text (the file's, or stdin)", StdinOnly: true},
		}, Stdin: "text", ReadFile: "path", ReadInto: "text",
		Example: "dunctl plan import plan.md"},
	{Group: "plan", Name: "spawn", Method: "plan.spawn", Help: "Start a NEW session that owns a plan file (docs/plan-format.md) and carries it out to completion (/until plan): it closes its own steps as their checks pass, " +
		"and tells this session when the plan is done, when a step is blocked on someone, or when its run stops short (a [scheduled … from session …] message). " +
		"It runs at this session's sandbox or a stricter one. Spawn as many as there are plans: dund runs plans.running owners at once (3) and queues the rest, one owner at a time in a folder, " +
		"and pauses a plan whose spend reaches its budget, with an ask to the person.",
		Params: Schema{
			{Name: "path", Type: "string", Desc: "the plan file (- or none: stdin)", Pos: true, Show: "<plan.md|->"},
			{Name: "folder", Type: "string", Desc: "the folder it works in (default: this session's)", Show: "<dir>"},
			{Name: "model", Type: "string", Desc: "its model (default: dun's default)", Show: "<model>"},
			{Name: "sandbox", Type: "string", Desc: "its sandbox: this session's (the default) or a stricter one; dund gives a looser one this session's", Show: "<sandbox>"},
			{Name: "budget", Type: "string", Desc: "its budget: a cost in USD as the gateway reports it (default: plans.budget, $2; 0: none), or any of turns <N> (its run's cap), time <2h>, cost <$2>", Show: `<$|"turns N time D cost $X">`},
			{Name: "worktree", Type: "boolean", Desc: "it works in a git worktree of its own, so it need not wait for another owner in its folder", Show: ""},
			{Name: "text", Type: "string", Desc: "the plan's text (the file's, or stdin)", StdinOnly: true},
		}, Stdin: "text", ReadFile: "path", ReadInto: "text", Timeout: 3 * time.Minute, FlagAliases: sandboxAlias,
		Example: "dunctl plan spawn release.md --folder ../site"},
	{Group: "plan", Name: "result", Method: "plan.result", Help: "Write the plan's result file now: per step its status, report, check, tokens, rounds and reopens, and totals (docs/plan-format.md). The session's end writes it too.",
		Params: Schema{{Name: "path", Type: "string", Desc: "where (default: DUN_PLAN_RESULT, else beside the imported plan, else the plan dir)", Show: "<file>"}}},
	{Group: "plan", Name: "show", Method: "plan.show", Help: "Print the plan (one line per step, then what is ready), or step N's whole section.",
		Params: Schema{{Name: "id", Type: "string", Desc: "the step (default: the whole plan)", Pos: true, Show: "N"}}},
	{Group: "plan", Name: "go", Method: "plan.go", Help: "Start a sub-agent on every step that can go now: ready (todo, needs done) or the [>] step dun just gave you, with an effort, and no sub-agent on it. " +
		"Prints each step with the tier, model and effort its sub-agent gets, as agent run --step N would start it; at most agents.max at once, the rest listed as left. " +
		"Steps whose files: overlap still start, with a note per collision. A plan with no needs: or files: starts one sub-agent (it has nothing to order or separate steps by); raise the limit with plan set-agent-max. " +
		"Nothing else starts sub-agents: writing effort: or owner: in the plan starts nothing (owner: is dun's).",
		Params:  Schema{{Name: "dry", Type: "boolean", Desc: "print the list only; start nothing", Show: ""}},
		Example: "dunctl plan go --dry"},
	{Group: "plan", Name: "box", Method: "plan.box", Help: "Give running step N a new time box from now: more time, after its check-in (docs/product.md \"Every task is time-boxed\"). Its time: line says the new box; at its end it checks in again.",
		Params: Schema{{Name: "id", Type: "string", Desc: "the step", Required: true, Pos: true, Show: "N"},
			{Name: "time", Type: "string", Desc: "the new box, from now (20m, 1h30m)", Required: true, Pos: true, Show: "<20m>"}},
		Example: "dunctl plan box 3 20m"},
	{Group: "plan", Name: "set-agent-max", Method: "plan.set-agent-max", Help: "Set how many sub-agents run at once (agents.max) for this session; with no number, show the limit and where it comes from. The same limit as /limits agents.",
		Params:  Schema{{Name: "n", Type: "string", Desc: "the limit, at least 1 (default: show it)", Pos: true, Show: "<n>"}},
		Example: "dunctl plan set-agent-max 4"},
	{Group: "agent", Name: "run", Method: "agent.run", Help: "Start a sub-agent: on step N (its brief is the step's section: title, done when, body) or on --brief \"…\" (or a brief on stdin) with no plan step. It works with bash, read and write, at the step's effort (a brief's: the tier, model and effort flags, else the default). Its report arrives as a notice; you check it and close the step (a brief has no step to close).",
		Params: Schema{{Name: "step", Type: "string", Desc: "the step it works (not with --brief)", Show: "N"},
			{Name: "brief", Type: "string", Desc: "the brief it works, with no plan step (not with --step; stdin fills it when piped)", Show: `"<brief>"`},
			{Name: "tier", Type: "string", Desc: "the model tier (default: the step's effort picks it; the old names fast, work, think are read)", Show: "low|medium|high"},
			{Name: "model", Type: "string", Desc: "a model, above the tier ([provider/]model)", Show: "<id>"},
			{Name: "effort", Type: "string", Desc: "on the scale, as a step's effort (2.5: the medium tier at its model's .5 level; --tier, when given, wins over the integer); provider level words (xhigh) are refused (default: the step's effort)", Show: "1.0-3.9|low|medium|high|…"},
			{Name: "skill", Type: "array", Desc: "skills the sub-agent starts wearing (as dunctl skill use): their text is in its instructions for the whole run", Show: "<name>[,<name>]"},
			{Name: "sandbox", Type: "string", Desc: "its sandbox: the session's (default) or a stricter one; a looser one is refused (only the person widens the session's)", Show: "open|loose|balanced|secure|paranoid"},
			{Name: "budget", Type: "string", Desc: "its budget: a cost from what its responses report, and/or time (\"time 20m cost $1\"); at either the sub-agent is stopped (default: no cost; its time is this session's left less 10%); its spend counts toward this session's too", Show: `$<amount>|"time D cost $X"`}},
		Stdin: "brief", StdinShow: "[< brief]",
		FlagAliases: sandboxAlias},
	{Group: "agent", Name: "stop", Method: "agent.stop", Help: "Stop the sub-agent on step N, or child N with --child N (a brief's child has no step). The step stays as it is.",
		Params: Schema{{Name: "step", Type: "string", Desc: "the sub-agent's step (not with --child)", Pos: true, Show: "N"},
			{Name: "child", Type: "string", Desc: "the sub-agent's child number, as agent ls lists it (not with --step)", Show: "N"}}},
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
			{Name: "box", Type: "string", Desc: "a new time box from now; past it you are told once, so a hang is seen (default: box.default, 30m, from its start)", Show: "20m"},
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
	{Name: "q", Method: "q", Help: "What an address reaches, read only: a session (<id>), a step of its plan (<id>#<step>), an ask (ask:ya3, ask:pa67). " +
		"A session's chain up to its root and the person comes first (up: <parent> › … › you). " +
		"?depth=N|all follows containment N levels (an ask's steps, a session's plan's steps and its children, a delegated step's owner's steps); &depsDepth=N|all follows needs N levels from each. " +
		"One line per node (address · state · title), then one per edge (contains, needs).",
		Params: Schema{{Name: "address", Type: "string", Desc: "the address, with its query: [ask:]<id>[#<step>][?depth=N|all&depsDepth=N|all]", Required: true, Pos: true, Show: "'<address>'"},
			{Name: "json", Type: "boolean", Desc: "the answer as JSON: address, chain, nodes, edges", Show: ""}},
		Example: "dunctl q 'ask:ya3?depth=2&depsDepth=2'"},
	{Name: "msg", Method: "msg", Help: "Send a message to any agent of the person's: a session, another coordinator, your parent, your sub-agent, a sibling's or a cousin's; your sub-agents' addresses are in their notices. " +
		"A message is not a change: the receiver decides what to do. It is told who sent it and how to reply (dunctl msg <your address>); an idle one is woken, one whose session is not running is started for it. " +
		"More work for a sub-agent, the answer to its question, a note to your parent: each is a message.",
		Params: Schema{{Name: "to", Type: "string", Desc: "the agent: [<kind>:]<id>[#<step>][@<host>], a session's id or name (dunctl sessions lists them), a sub-agent's <session>.<n>", Required: true, Pos: true, Show: "<address>"},
			{Name: "message", Type: "string", Desc: "the words", Required: true, Pos: true, Show: `"<words>"`}},
		Example: `dunctl msg 20261228-101010.2 "also run the build"`},
	{Name: "sessions", Method: "sessions", Help: "The user's other live root sessions under dund (not sub-agents): name, id, idle or busy, last activity, workspace, task. Read only."},
	{Name: "rename", Method: "session.rename", Help: "Rename this session to the given title (a positional argument, or --title).",
		Params: Schema{
			{Name: "title", Type: "string", Desc: "the session's new title", Required: true, Pos: true, Show: `"<title>"`},
		}, OneLineMissing: true},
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
		"It reaches them as a briefing (docs/asks.md): --tldr (the decision in two lines), at least two options (at most 5) each followed by its --pros, --cons and --risks, " +
		"--recommend the one you would pick and --why, and --link or --file for what you read (paths, PRs, issues, runs). Many items (ten PRs) are one ask: your plan for each, approve or discuss. " +
		"In a session with a plan, the main agent does not ask: it adds an ask step that a spawned owner briefs (the refusal says how). " +
		"The user can always type something else (--closed: not for a closed set like yes/no) or skip. " +
		"One question per call: ask the next after this answer. Run it alone as the bash command: then a dun restart while it waits asks it again. " +
		"From a sub-agent it is a question to the agent that started it (options and flags are sent with it): then end your turn, the answer is your next message. " +
		"A plan owner a session spawned asks that session first, which answers it (dunctl answer) or forwards it up to the person.",
		Params: Schema{
			{Name: "question", Type: "string", Desc: "the question", Required: true, Pos: true, Show: `"<question>"`},
			{Name: "options", Type: "array", Flag: "option", Repeat: true, Desc: "a choice; once per option, at least two", Show: `"<choice>"`},
			{Name: "details", Type: "array", Flag: "detail", Repeat: true, Follows: "options", Desc: "right after an --option: its tradeoff, one short line (optional beside --pros, --cons, --risks)", Show: `"<tradeoff>"`},
			{Name: "pros", Type: "array", Flag: "pros", Repeat: true, Follows: "options", Desc: "right after an --option: what is good about it", Show: `"<pros>"`},
			{Name: "cons", Type: "array", Flag: "cons", Repeat: true, Follows: "options", Desc: "right after an --option: what is bad about it", Show: `"<cons>"`},
			{Name: "risks", Type: "array", Flag: "risks", Repeat: true, Follows: "options", Desc: "right after an --option: what could go wrong (\"none\", said so)", Show: `"<risks>"`},
			{Name: "recommended", Type: "array", Flag: "recommend", Repeat: true, Desc: "the one option you recommend, as written (once; with --multi optional)", Show: `"<choice>"`},
			{Name: "tldr", Type: "string", Desc: "the decision in two lines", Show: `"<tl;dr>"`},
			{Name: "why", Type: "string", Desc: "why you recommend it", Show: `"<why>"`},
			{Name: "links", Type: "array", Flag: "link", Repeat: true, Desc: "a link that matters (a PR, an issue, a run); once per link", Show: "<url>"},
			{Name: "files", Type: "array", Flag: "file", Repeat: true, Desc: "a file that matters (a path); once per file", Show: "<path>"},
			{Name: "multi", Type: "boolean", Desc: "the user may pick several options", Show: ""},
			{Name: "closed", Type: "boolean", Desc: "the options are the only answers: no row for the user's own words", Show: ""},
			{Name: "timeout", Type: "string", Desc: "stop waiting after this long, then decide yourself (default: until answered)", Show: "5m"},
		},
		FlagAliases: map[string]string{"options": "options", "opt": "options", "recommended": "recommended", "rec": "recommended", "details": "details", "desc": "details"},
		Example: `dunctl ask "Which database?" --tldr "The cache needs a store; SQLite keeps it one file." --option SQLite --pros "one file, no server" --cons "one writer" --risks "none" ` +
			`--option Postgres --pros "scales" --cons "a server to run" --risks "a new dependency in CI" --recommend SQLite --why "one writer is all the cache has" --file internal/cache/store.go`,
		Timeout: AskWait, WaitParam: "timeout"},
	{Name: "recap", Method: "recap", Help: "Replace this turn's work, since the latest message to you, with a summary: what happened and what is true now, " +
		"standing on its own. Your own context only: a parent's or a sub-agent's. Each removed call stays as a one-line stub with the path " +
		"of its result, to read again. The summary is read from stdin when stdin is a file or a pipe, else from --summary.",
		Params: Schema{
			{Name: "summary", Type: "string", Desc: "the account that replaces the span (or on stdin)", Show: `"<what is true now>"`},
			{Name: "from", Type: "string", Desc: "start later: after the entry in this turn that has this exact phrase", Show: `"<phrase>"`},
			{Name: "keep", Type: "array", Desc: "results to keep word for word, by a phrase from the call", Show: `"<phrase>,…"`},
			{Name: "drop", Type: "array", Desc: "calls to remove with no stub, named as for keep", Show: `"<phrase>,…"`},
		}, Stdin: "summary", StdinShow: "[< summary.md]"},
	{Name: "propose", Method: "propose", Help: "Propose artifacts for a use, for the person to approve: one or more real drafts (--link and --version: a PR's head sha, a page's version, a hash of a mail draft's text) " +
		"or texts (--text, or stdin; --name optional; --mime its type when it is not plain text and the name's extension does not say it: text/markdown, text/html), or several with --artifacts '[{\"link\":…,\"version\":…},{\"text\":…,\"name\":…,\"mime\":…}]'; --use says what will be done with them (where, in reply to what), --why why, --tldr what is proposed in two lines and --risks what could go wrong once approved. " +
		"Prints {\"id\", \"status\": \"pending\"} at once and does not wait: the answer arrives as a message (approved, rejected with or without a reason, or the person talks it through with you). " +
		"--status <id> prints the proposal's status from dun's record (pending, approved, rejected; changed when an artifact given with it is not the one approved): check it before using an approval. " +
		"A sub-agent's proposal, and a plan owner's that a session spawned, goes to that parent first: it forwards it to the person, sends it back or refuses it; only the person approves.",
		Params: Schema{
			{Name: "link", Type: "string", Desc: "a draft's link", Show: "<url>"},
			{Name: "version", Type: "string", Desc: "the draft's version there", Show: "<sha|version|hash>"},
			{Name: "text", Type: "string", Desc: "a text artifact (or on stdin)", Show: `"<text>"`},
			{Name: "name", Type: "string", Desc: "the text's name, a few words", Show: `"<name>"`},
			{Name: "mime", Type: "string", Desc: "the text's MIME type when not plain (text/markdown, text/html); default: its name's extension's", Show: "<type>"},
			{Name: "artifacts", Type: "string", Desc: "several artifacts, a JSON list of {link, version} or {text, name, mime}", Show: "'[…]'"},
			{Name: "use", Type: "string", Desc: "what will be done with them: where, in reply to what", Show: `"<use>"`},
			{Name: "why", Type: "string", Desc: "why, one line", Show: `"<why>"`},
			{Name: "tldr", Type: "string", Desc: "what is proposed, in two lines", Show: `"<tl;dr>"`},
			{Name: "risks", Type: "string", Desc: "what could go wrong once it is approved (\"none\", said so)", Show: `"<risks>"`},
			{Name: "status", Type: "string", Desc: "the proposal whose status to print (with the artifacts as they are now, to check them)", Show: "<id>"},
		}, Stdin: "text", StdinShow: "[< text]",
		Example: `dunctl propose --link https://github.com/o/r/pull/12 --version 3f2a9c1 --use "mark it ready for review" --why "the fix is done" --tldr "PR 12 fixes the login redirect; CI is green." --risks "none: it is a draft until merged"`},
	{Name: "answer", Method: "answer", Help: "Answer an ask that waits on you: a plan owner you spawned asked you first (owner first), and its notice names the ask's id (ask:pa7). " +
		"Type the answer as the ask's kind takes it: --approve (done) or --reject --note \"what is missing\" for an approval, --choice <option> for a choice, --note \"…\" for words. " +
		"Or --forward \"<why>\" hands it up your own chain, unanswered, to the person at the top. " +
		"A proposal's approval is the person's only: forward it, or reject it with what to change. The first answer takes the ask; a later one is refused.",
		Params: Schema{
			{Name: "id", Type: "string", Desc: "the ask's id, as its notice names it", Required: true, Pos: true, Show: "<pa7>"},
			{Name: "approve", Type: "boolean", Desc: "an approval's yes: done", Show: ""},
			{Name: "reject", Type: "boolean", Desc: "an approval's no, or a proposal sent back: say what is missing with --note", Show: ""},
			{Name: "choice", Type: "string", Desc: "the option chosen", Show: `"<option>"`},
			{Name: "note", Type: "string", Desc: "the answer in words, or a rejection's reason", Show: `"<words>"`},
			{Name: "forward", Type: "string", Desc: "why it goes up unanswered", Show: `"<why>"`},
			{Name: "hash", Type: "string", Desc: "an approval of a document: the hash of the text you read, as the ask's notice names it; another is refused, the text changed", Show: "<sha256:…>"},
		},
		Example: `dunctl answer pa7 --reject --note "the changelog is missing"`},
	{Name: "revise", Method: "revise", Help: "Revise a pending proposal or question in place: the same item, the next version (never a second item beside it). " +
		"Give the step (or the proposal's id) and the proposal as it should be now: its artifacts, --use, --why, --tldr and --risks, as dunctl propose takes them; " +
		"a question: --question and/or --option, once per option. " +
		"The person sees the edit (old → new) on the item; an approval of the version before is refused. A discussion revises the item it discusses, and its parent is told.",
		Params: Schema{
			{Name: "id", Type: "string", Desc: "the item's step (or a proposal's id)", Required: true, Pos: true, Show: "<step>"},
			{Name: "question", Type: "string", Desc: "a question's new text", Show: `"<question>"`},
			{Name: "options", Type: "array", Flag: "option", Repeat: true, Desc: "a question's new choice; once per option (none: its options stay)", Show: `"<choice>"`},
			{Name: "recommend", Type: "string", Desc: "a question's recommended option", Show: `"<choice>"`},
			{Name: "link", Type: "string", Desc: "a draft's link", Show: "<url>"},
			{Name: "version", Type: "string", Desc: "the draft's version there", Show: "<sha|version|hash>"},
			{Name: "text", Type: "string", Desc: "a text artifact (or on stdin)", Show: `"<text>"`},
			{Name: "name", Type: "string", Desc: "the text's name, a few words", Show: `"<name>"`},
			{Name: "mime", Type: "string", Desc: "the text's MIME type when not plain (text/markdown, text/html); default: its name's extension's", Show: "<type>"},
			{Name: "artifacts", Type: "string", Desc: "several artifacts, a JSON list of {link, version} or {text, name, mime}", Show: "'[…]'"},
			{Name: "use", Type: "string", Desc: "what will be done with them: where, in reply to what", Show: `"<use>"`},
			{Name: "why", Type: "string", Desc: "why, one line", Show: `"<why>"`},
			{Name: "tldr", Type: "string", Desc: "what is proposed, in two lines", Show: `"<tl;dr>"`},
			{Name: "risks", Type: "string", Desc: "what could go wrong once it is approved", Show: `"<risks>"`},
		}, Stdin: "text", StdinShow: "[< text]",
		Example: `dunctl revise 3 --text "Friday: shipped the login fix." --name post --use "post to #team" --why "Carl asked for one line" --tldr "a one-line post for #team" --risks "none"`},
	{Name: "withdraw", Method: "withdraw", Help: "Withdraw a pending proposal: it is kept as withdrawn, with its discussion, and the person and the others are told the reason. " +
		"For one no longer wanted; to change one, dunctl revise it. A proposal of a session you started is withdrawn by its id, as its parent: its proposer is told.",
		Params: Schema{
			{Name: "id", Type: "string", Desc: "the proposal's step (or its id)", Required: true, Pos: true, Show: "<step>"},
			{Name: "reason", Type: "string", Desc: "why, one line", Required: true, Show: `"<reason>"`},
		},
		Example: `dunctl withdraw 3 --reason "the post went out by hand"`},
	{Name: "decide", Method: "decide", Help: "Record a call you made for the person, one they could have made: the open question, what you chose, why, and what you went by. " +
		"For the obvious calls you decide rather than ask; a contested one is theirs (dunctl ask). The person sees it in Decided for you and may reverse it: " +
		"a reversal arrives as a message naming the decision, with their words; undo or redo what it led to.",
		Params: Schema{
			{Name: "question", Type: "string", Desc: "what was open, as a question to the person", Required: true, Show: `"<question>"`},
			{Name: "choice", Type: "string", Desc: "what you chose", Required: true, Show: `"<choice>"`},
			{Name: "why", Type: "string", Desc: "why, one line", Required: true, Show: `"<why>"`},
			{Name: "evidence", Type: "array", Flag: "evidence", Repeat: true, Desc: "a path, link or id you went by; once each", Show: `"<path|url>"`},
			{Name: "step", Type: "string", Desc: "your plan's step the call is on", Show: "<step>"},
		},
		Example: `dunctl decide --question "Which date format in the export?" --choice "ISO 8601" --why "the importer parses only ISO" --evidence internal/export/csv.go`},
	{Name: "interpret", Method: "interpret", Help: "In a proposal's or a question's own chat: record what the person's words about it mean, citing their message. " +
		"approved is their approval (the record says approved and cites the message); withdrawn withdraws it (--note the reason); revised or retargeted: revise it (dunctl revise) or retarget it first. " +
		"A question: answered, their words are its answer and close it (--note: your draft answer, when their words are their yes to it). " +
		"The words must be theirs, quoted as they wrote them; when they could mean more than one thing, ask once and record after. Your parent is told.",
		Params: Schema{
			{Name: "as", Type: "string", Desc: "what they mean", Required: true, Show: "approved|revised|retargeted|withdrawn|answered"},
			{Name: "words", Type: "string", Desc: "the person's words, quoted from their message", Required: true, Show: `"<their words>"`},
			{Name: "note", Type: "string", Desc: "one line more: the reason for withdrawn, what changed for revised, the draft their words confirm for answered", Show: `"<note>"`},
		},
		Example: `dunctl interpret --as approved --words "go, ship it"`},
	{Name: "discuss", Method: "discuss", Help: "The person's words about a pending proposal or question, said in your chat: hand them to the item's own chat (started if there is none), which reads what they mean and records it. " +
		"Do not approve, answer, change or drop the item yourself on their words; you are told the reading.",
		Params: Schema{
			{Name: "id", Type: "string", Desc: "the item's step (or a proposal's id)", Required: true, Pos: true, Show: "<step>"},
			{Name: "say", Type: "string", Desc: "the person's words about it, quoted from their message", Required: true, Show: `"<their words>"`},
		},
		Example: `dunctl discuss 3 --say "looks good, go"`},
	{Group: "asks", Name: "add", Method: "asks.add", Help: "Record what the person's message asks of you that needs tracking, as you read it: each request for work, and each question whose answer is significant or takes research, in their exact words (--ask, once per item, then its --kind). A greeting, a small statement or a question your reply answers is no item: do not call. " +
		"A message that holds several is several items; one that only refines an earlier item names it (--refines <id>) instead of making a new one; --from links an item to the one it came from (an id, or #N: the Nth --ask of this call). " +
		"A request has a done when: what makes it done (--done-when, else the project's default). One call per message that has items, every item in it; prints each item's id. They are the person's list (Your asks): move them with asks set. Not for your questions to them (dunctl ask).",
		Params: Schema{
			{Name: "asks", Type: "array", Flag: "ask", Repeat: true, Required: true, Desc: "one item: the person's words, quoted exactly from their message (the part that asks it)", Show: `"<their words>"`},
			{Name: "kinds", Type: "array", Flag: "kind", Repeat: true, Follows: "asks", Desc: "right after an --ask: question (closed by your answer) or request (closed when the work is done)", Show: "question|request"},
			{Name: "refines", Type: "array", Flag: "refines", Repeat: true, Follows: "asks", Desc: "right after an --ask: the earlier item it only refines (its id); no --kind then", Show: "<id>"},
			{Name: "froms", Type: "array", Flag: "from", Repeat: true, Follows: "asks", Desc: "right after an --ask: the item it came from: an id, or #N for this call's Nth --ask", Show: "<id>|#N"},
			{Name: "done_whens", Type: "array", Flag: "done-when", Repeat: true, Follows: "asks", Desc: "right after a request's --ask: what makes it done, checkable, from their words (\"merged to dev and deployed on prod\"; a `command` in it is run); none: the project's asks.done_when", Show: `"<condition>"`},
		},
		FlagAliases: map[string]string{"item": "asks", "words": "asks", "type": "kinds"},
		Example:     `dunctl asks add --ask "why is CI red on dev?" --kind question --ask "and fix it" --kind request --from '#1'`},
	{Group: "asks", Name: "set", Method: "asks.set", Help: "Move one of the person's items: --state working (with the --step and --agent on it, and --progress: what of its done when is met so far), answered (a question: --resolution is the answer in a line or two) " +
		"or done (a request: its done when met, with the --evidence that shows it: the commit on dev, the CI run, the deploy check; a `command` in the done when is run and must pass), with a --source for each commit, link or file. " +
		"Accepting or dropping is the person's: they read the resolution and decide.",
		Params: Schema{
			{Name: "id", Type: "string", Desc: "the item", Required: true, Pos: true, Show: "<id>"},
			{Name: "state", Type: "string", Desc: "its state now", Enum: []string{"heard", "working", "answered", "done"}, Show: "working|answered|done"},
			{Name: "resolution", Type: "string", Desc: "the answer, or what was done, in a line or two", Show: `"<resolution>"`},
			{Name: "sources", Type: "array", Flag: "source", Repeat: true, Desc: "a commit, link or file it rests on; once per source", Show: "<sha|url|path>"},
			{Name: "steps", Type: "array", Flag: "step", Repeat: true, Desc: "a plan step on it; once per step", Show: "N"},
			{Name: "agents", Type: "array", Flag: "agent", Repeat: true, Desc: "a sub-agent on it (its number); once per sub-agent", Show: "N"},
			{Name: "progress", Type: "string", Desc: "what of its done when is met so far, while it is not (\"merged, not yet deployed\")", Show: `"<so far>"`},
			{Name: "evidence", Type: "array", Flag: "evidence", Repeat: true, Desc: "what shows its done when met: a commit on dev, a CI run, a deploy check; once per piece", Show: "<sha|url|check>"},
			{Name: "done_when", Type: "string", Desc: "a sharper done when, from the person's words (not one they set themselves)", Show: `"<condition>"`},
			{Name: "report", Type: "string", Desc: "an investigation's report, a file: required to set one done; dun puts it on the item, in front of the person", Show: "<file>"},
		},
		Example: `dunctl asks set ya3 --state answered --resolution "the config watcher restarted the engine a second time" --source internal/dund/configwatch.go`},
	{Group: "asks", Name: "suggest", Method: "asks.suggest", Help: "In a discussion of one of the person's asks: suggest a change to it, its --words, its condensed answer (--resolution) or its --done-when, with --why. " +
		"It is shown on the item; the person applies it or not. Nothing of it is the item's before they do. Only the item's discussion suggests.",
		Params: Schema{
			{Name: "id", Type: "string", Desc: "the item (the one you discuss)", Pos: true, Show: "[<id>]"},
			{Name: "words", Type: "string", Desc: "the item's words as they should read", Show: `"<words>"`},
			{Name: "resolution", Type: "string", Desc: "the condensed answer as it should read, in a line or two", Show: `"<resolution>"`},
			{Name: "done_when", Type: "string", Desc: "the done when as it should read", Show: `"<condition>"`},
			{Name: "why", Type: "string", Desc: "why, in a line: what the person said, what you found", Show: `"<why>"`},
		},
		Example: `dunctl asks suggest ya3 --done-when "merged to dev and deployed on hz" --why "they said hz, not prod"`},
	{Group: "asks", Name: "ls", Default: true, Method: "asks.ls", Help: "List the person's open items of this session: id, kind, state, their words, the resolution. Also: dunctl asks. " +
		"--all: every session's open items, each with its session and folder (reading is open; you change only your own).",
		Params: Schema{{Name: "all", Type: "boolean", Desc: "every session's open items, not this session's alone", Show: ""}}},
	{Name: "mode", Method: "mode", Help: "Say which mode you are in: research, thesis (shaping the plan), grilling (testing it) or execute. " +
		"Switch when what you are doing changes; the person sees it and can switch it too. A hint: it hides nothing and changes nothing you may do. " +
		"Bare, the mode now and the others. Only a task-driver session has modes.",
		Params:  Schema{{Name: "name", Type: "string", Desc: "the mode to switch to", Pos: true, Show: "[research|thesis|grilling|execute]"}},
		Example: "dunctl mode execute"},
}

// Groups are the verb groups, in order.
var Groups = []string{"plan", "agent", "bash", "skill", "memory", "loop", "session", "asks"}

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

// PlanFileNote heads `dunctl plan --help` (and a verb it does not have):
// the file is the one way to change a plan's content; the verbs are for
// what an edit cannot do (docs/sessions.md "Plan file").
const PlanFileNote = "The plan is the file $DUN_PLAN: edit it to change the plan; each save applies whole or not at all. " +
	"A new \"## N [ ] <title>\" section adds a step; [>] starts it; [x] with account: closes it (dun runs its done when first); " +
	"[!] with reason: blocks it; [-] with reason: drops it; [ ] with reason: on a done step reopens it; needs: is what it waits on; " +
	"[!] with blocked by: you and ask: asks the person. The verbs below do what an edit cannot."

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
				if v.OneLineMissing {
					return v, nil, "", "", fmt.Errorf("%s: --%s needs a value: %s", v.full(), name, v.Usage())
				}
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
	// With an optional positional before a required one (a step before a
	// message, when a flag names the target instead), positionals
	// that fit the required ones go to those, not to the optional one.
	reqPos := 0
	for _, p := range v.Params {
		if p.Pos && p.Required {
			reqPos++
		}
	}
	onlyRequired := reqPos > 0 && len(pos) <= reqPos
	n, pi := 0, 0
	for _, p := range v.Params {
		if !p.Pos {
			continue
		}
		if _, given := params[p.Name]; given && pi >= len(pos) {
			// by a flag: --title "x"
		} else if onlyRequired && !p.Required {
			// addressed by a flag (--child): this positional is not it
		} else if pi < len(pos) {
			params[p.Name] = pos[pi]
			pi++
		} else if p.Required {
			return v, nil, "", "", v.missingPosErr(p)
		}
		n++
	}
	// A required positional given as "" or blanks is missing too.
	if v.OneLineMissing {
		for _, p := range v.Params {
			if p.Pos && p.Required {
				if s, ok := params[p.Name].(string); ok && strings.TrimSpace(s) == "" {
					return v, nil, "", "", v.missingPosErr(p)
				}
			}
		}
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

// missingPosErr is a required positional's missing error: one line
// naming the usage for OneLineMissing verbs, else usage plus example.
func (v Verb) missingPosErr(p Param) error {
	if v.OneLineMissing {
		return fmt.Errorf("%s: missing %s: %s", v.full(), p.Show, v.Usage())
	}
	return fmt.Errorf("%s: missing %s\n%s%s", v.full(), p.Show, v.Usage(), v.exampleLine())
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
	ctx, cancel := context.WithTimeout(context.Background(), v.WaitFor(params, getenv))
	defer cancel()
	rep, err := Call(ctx, env.Sock, Request{ID: 1, Method: v.Method, Token: env.Token, Session: env.Session, Params: raw})
	if err != nil {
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
