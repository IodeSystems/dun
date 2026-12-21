// Package enginecmd is what the engine says as data: its slash commands, the
// server states and /mcp info. The engine (--engine) sends them; the TUI and its tests
// read the same lists.
package enginecmd

import (
	"cmp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// configArgs are /config's forms: bare, the settings; reset and effort, the
// TUI roles window's x and e (Carl 2026-12-09).
const configArgs = "[reset <role> | effort <tier> <.0-.9|level|default>]"

// ConfigUsage is /config's usage line, the engine's and the TUI's.
const ConfigUsage = "usage: /config " + configArgs

func choices(pairs ...string) []proto.CommandChoice {
	out := make([]proto.CommandChoice, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, proto.CommandChoice{Value: pairs[i], Description: pairs[i+1]})
	}
	return out
}

// CommandList builds the list from the state it shows: the extensions'
// slash commands (the bundled ones when exts is empty), after dun's own.
func CommandList(servers []harness.ServerState, iso string, exts ...mcpserver.Extension) *proto.Commands {
	if len(exts) == 0 {
		exts = mcpserver.BundledExtensions()
	}
	serverState := func(alias string) (string, string) {
		var st harness.ServerState
		ok := false
		for _, s := range servers {
			if s.ID == alias {
				st, ok = s, true
			}
		}
		if !ok {
			return "off", "not configured"
		}
		detail := ""
		if st.Auto {
			detail = "autostart"
		}
		return textfmt.OnOff(st.Running), detail
	}
	var items []proto.CommandSpec
	for _, e := range exts {
		if e.Slash == nil {
			continue
		}
		state, detail := serverState(e.ID)
		items = append(items, extCommand(e, state, detail))
	}
	return &proto.Commands{Items: append(OwnCommands(iso), items...)}
}

// srvActions are the server switch's actions, as an extension's slash
// command offers them.
var srvActions = []string{"on", "on for this session (--project, --global for wider)", "off", "off for this session (--project, --global for wider)",
	"unset", "clear a --project or --session switch", "restart", "restart it",
	"auto", "on for this project (= on --project)", "manual", "off for this project (= off --project)"}

// extCommand is an extension's slash command: the server switch's actions,
// then the extension's own commands.
func extCommand(e mcpserver.Extension, state, detail string) proto.CommandSpec {
	pairs := append([]string{}, srvActions...)
	usage := "on|off|unset|restart|auto|manual"
	own := ExtOwnCommands(e)
	var names []string
	for i := 0; i+1 < len(own); i += 2 {
		names = append(names, own[i])
	}
	pairs = append(pairs, own...)
	if len(names) > 0 {
		usage += "|" + strings.Join(names, "|")
	}
	usage = "[" + usage + "] [--global|--project|--session]"
	if len(names) > 0 {
		usage += " | <command> [text]"
	}
	return proto.CommandSpec{Name: e.Slash.Name, Usage: usage, Group: "tools", Choices: choices(pairs...),
		Text: len(names) > 0, State: state, Detail: detail, Help: e.Slash.Help,
		Description: dunconfig.FirstNonEmpty(e.Slash.Description, e.Description)}
}

// ExtOwnCommands are e's commands beside the server switch, as name, help
// pairs: the manifest's (by name), then the index commands its roles give it.
func ExtOwnCommands(e mcpserver.Extension) []string {
	var pairs []string
	names := make([]string, 0, len(e.Slash.Commands))
	for n := range e.Slash.Commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := e.Slash.Commands[n]
		help := c.Help
		if help == "" && c.Tool != "" {
			help = "calls " + c.Tool
		}
		pairs = append(pairs, n, help)
	}
	if _, own := e.Slash.Commands["watch"]; !own && ExtIndexVerb(e, "watch") {
		pairs = append(pairs, "watch", "watch a directory into an index of this project: watch <dir> [--index NAME]")
	}
	if _, own := e.Slash.Commands["exclude"]; !own && ExcludeVerb(e.ID, "exclude") {
		pairs = append(pairs, excludeHelp...)
	}
	if _, own := e.Slash.Commands["setup"]; !own && e.ID == mcpserver.ServerDocs {
		pairs = append(pairs, ragSetupHelp...)
		pairs = append(pairs, ragProjectsHelp...)
	}
	if _, own := e.Slash.Commands["attach"]; !own && ExtIndexVerb(e, "attach") {
		pairs = append(pairs, "attach", "search another index too: attach <index>|<project>:<index> [--project|--global]; bare lists",
			"detach", "stop searching an attached index: detach <index> [--project|--global]")
	}
	if _, own := e.Slash.Commands["workspace"]; !own && ExtIndexVerb(e, "workspace") {
		pairs = append(pairs, "workspace", "whether this workspace is read into an index: workspace [on|off] [--session|--project|--global]; off keeps search on other indexes")
	}
	return pairs
}

// OwnCommands are dun's own engine commands, which no extension's slash
// command may shadow.
func OwnCommands(iso string) []proto.CommandSpec {
	// In the order a client lists them within a group: /mcp, which a new
	// user adds a server with, before /ext, which explains extensions.
	return []proto.CommandSpec{
		{Name: "mcp", Usage: "[info | help | add [preset] | tools [id] | on|off|enable|disable <id> [--global|--project|--session] | unset <id> --project|--session | mode <id> direct|scripted|unset [--scope] | instance <id> shared|session|agent|unset [--scope] | toggle <id> <tool> on|off|unset [--scope] | add <id> [--scope] <url | command [args]> | remove <id> [--scope] | refresh <id> | login|logout <id> | restart [id] | map [<editor server> [as <id>] | auto on|off] [--scope] | unmap <editor server> [--scope]]", Group: "tools", Text: true,
			Choices: choices("info", "each server's state, mode, tools and tokens; what scripting a heavy one saves",
				"help", "these actions, one line each",
				"add", "add a server: a form — a preset, or an id and a URL or a local command; or add <id> [--project|--session] <url | command args>",
				"on", "turn a server on: this session, or --project / --global", "off", "turn a server off: this session, or --project / --global",
				"unset", "clear a server's --project or --session switch", "restart", "restart servers", "remove", "remove a server: from the catalog, or --project / --session",
				"enable", "the same as on", "disable", "the same as off", "refresh", "re-index a server's docs",
				"mode", "scripted (bash reaches it through mcpx; the default) or direct (its tools also in the model's list), at a scope",
				"instance", "shared (one connection in dund for every session), session (this session's own) or agent (one more per sub-agent), at a scope",
				"toggle", "turn one tool on or off, at a scope",
				"tools", "what each server's tools cost; with an id, list them and turn some off",
				"login", "log in to an oauth server in the browser", "logout", "delete (and revoke) an oauth server's token",
				"map", "connect an ACP editor's MCP server as a dun server (as <id> names it), or auto on|off for the ones no scope names; alone: /acp",
				"unmap", "do not connect an ACP editor's MCP server, at a scope"),
			Description: "tool servers (MCP): see them and turn them on or off; /mcp add adds one",
			Help: "/mcp alone opens a table of every server: on or off, and where that is set (this session, this project, every project).\n" +
				"/mcp add opens a form: a name, and the command or web address you were given. A preset fills the server in from its name: " + PresetIDs() + ".\n" +
				"The same name again replaces it."},
		{Name: "mcpx", Usage: "--list | <server> [--list] | <server> <tool> [--help] [--k=v …]", Group: "tools", Text: true,
			Choices:     choices("--list", "every server's tools: dun's own (bash, read, write), then each MCP server's"),
			Description: "call a tool by hand and read its raw result: /mcpx dun read --path=./ --outline=true",
			Help: "/mcpx --list lists the tools: server dun is dun's own (bash, read, write), the others your MCP servers (a stopped one: /mcpx <server> starts it and lists its tools).\n" +
				"/mcpx <server> <tool> --k=v … calls the tool and opens its result in the pager, with a line of flags ([ok], [error], media, files). " +
				"The flags are dun mcp call's: typed by the tool's schema (--k v and --json '{…}' work too); a bad one shows the tool's flags. <tool> --help lists them.\n" +
				"dun's tools run as the model's calls do (caps, notes, a file-access question), but the call is yours: the model does not see it and the transcript does not show it."},
		{Name: "acp", Group: "tools",
			Description: "what the ACP editor offered this session (capabilities, MCP servers) and what dun does with each",
			Help: "/acp lists what the editor that opened this session (through dun acp) offered: its file and terminal capabilities and its MCP servers, with the env and header names only, never their values.\n" +
				"Beside each offer: what dun does with it now."},
		{Name: "ext", Usage: "[info]", Group: "tools", Choices: choices("info", "the same list"),
			Description: "extensions: where each comes from, its server, commands and hooks"},
		// /docker and /worktree new are /isolate's old words: still routed
		// (routeSlash, isolateAlias), not listed.
		{Name: "isolate", Usage: "[none|worktree|docker|off]", Group: "tools", Choices: isolateChoices,
			State: cmp.Or(iso, harness.IsoNone), Description: "where dun's edits and commands are: in place, a fresh git worktree, or a worktree with commands in Docker; alone shows which",
			Help: "/isolate alone says where this session works now: in place (the checkout itself), a worktree (its path and branch), or docker (a worktree, its commands in a container; the image).\n" +
				"/isolate worktree moves the session into a fresh git worktree on a new branch: your checkout is not touched.\n" +
				"/isolate docker does the same and runs its commands in Docker on the worktree. A container on your own checkout would still change your files, so docker always brings a worktree.\n" +
				"/isolate off (or none) goes back to the checkout. The worktree is kept on disk and the reply says where: merge its branch, or remove it yourself.\n" +
				"/isolate docker image shows the image docker uses (golang:1.23 until you choose). /isolate docker image <image> sets it; a path to a Dockerfile, or to a directory holding one, is built with docker build (tag dun-iso-<hash of the Dockerfile>, not rebuilt while that tag exists) and that tag is set. Sub-agents with isolation docker use it too. Only commands run in it: dun itself stays on the host. Not kept for the next session.\n" +
				"Both need a git repository; docker needs Docker installed."},
		{Name: "worktree", Usage: "[status|commit]", Group: "git", Choices: choices("status", "", "commit", "write the message and ask"),
			Description: "git: alone shows status, commit writes the message and asks; /isolate worktree makes a worktree"},
		{Name: "memories", Usage: "[add memory|strategy|constraint [global] <name> [detail] | rm|important|unimportant|accept|reject <kind:name> | candidates]", Group: "memory",
			Choices: choices("add", "save a memory, strategy or constraint", "rm", "void one (kept on disk)",
				"important", "list one by path in every session", "unimportant", "back to found by search only",
				"candidates", "strategies the learning phase proposed", "accept", "use a candidate", "reject", "void a candidate"),
			Description: "this project's notes, strategies and constraints: alone, each one and what has happened to it"},
		{Name: "remember", Usage: "[text]", Group: "memory", Text: true,
			Description: "save a note for later sessions on this project (needs /rag on); alone: the model picks what to keep"},
		{Name: "rules", Usage: "[full|summary|index [--scope] | on|off|unset <file|glob> [--scope] | add|remove <path> [--scope]]", Group: "session",
			Choices: choices("full", "the rules files and their imports, whole, in the system prompt",
				"summary", "the imports condensed once by the model (root files stay whole)",
				"index", "the imports in raglit's index, surfaced by relevance (needs /rag on)",
				"on", "a file (or glob) back in every request", "off", "a file (or glob) out of every request, still found through raglit's index (/rag on)",
				"unset", "a file's switch at a scope, back to the one below",
				"add", "make a file a root rules file at a scope (session when none is given); ./path with --project or --global names each project's own file",
				"remove", "take back a file /rules add added at a scope"),
			Description: "project rules (AGENTS.md, CLAUDE.md, their @imports): alone, each file's cost, its switch at each scope and the mode; a mode word sets the project's mode"},
		{Name: "context", Usage: "[config [--max N] [--compact-buffer N] [--tool-lod N] [--recap-nudge N] [--budget N] | config loops [off|count|cut | tolerance N|default | tools N|count|default]]", Group: "session",
			Choices: choices("config", "the window, the reply's buffer, tool-result stubs and the recap reminder, saved for this model; bare reports them",
				"config loops", "loop detection in the model's replies: off|count|cut, tolerance N|default, tools N|count|default; saved for every session"),
			Description: "the context window: alone, what fills it (the window, the system prompt) and what shaped it (compaction, recaps, truncation); config: its settings",
			Help: "/context alone shows the window (used of its size, the prompt's budget, the response's reserve), the system prompt's size and parts, what shaped the context (compactions, recaps, tool results cut to a stub) and the settings in force. The TUI opens it as a screen with tabs (context, usage, spend); another client gets it as text.\n" +
				"/context config reports the settings; --max N (the window), --compact-buffer N (the reply's buffer), --tool-lod N (a tool result's chars before it is cut to a stub) and --recap-nudge N set them for this model (a number like 128k, or default); --budget N (money, not tokens) sets the per-model spend budget the run stops at.\n" +
				"/context config loops reports loop detection in the model's replies; off|count|cut, tolerance N|default and tools N|count|default set it for every session."},
		{Name: "model", Usage: "[provider] [name] [--session] | use [<role>] <provider>/<id> [--session] | caps | probe [main|child|vision|embed|segment|identity]", Group: "setup",
			Choices: choices("use", "set a role's model: use [<role>] <provider>/<id> (main when none is named; a tier: high, medium, low); saved, or --session for this session only (main)",
				"caps", "what the session's model is known to do, and how each fact was learned",
				"probe", "check a role's model now, with a few short requests: probe [main|child|vision|embed|segment|identity]"),
			Description: "pick the model of a role; alone, every role's model and where it came from; <provider> <name> switches the session's model and saves it (--session: this session only); use sets a role's",
			Help: "/model alone shows every role (main, the tiers high, medium and low, vision, embed, segment, identity), its model and where it came from, and what each request runs on now with its effort. The TUI opens it as a window to pick from; another client gets it as text.\n" +
				"/model <name> switches the session to that model on its provider; /model <provider> <name> (or use <provider>/<id>) to one on another. The engine restarts on it, on the same conversation, when the turn ends. The pick is saved as the default; --session keeps it to this session.\n" +
				"/model use <role> <provider>/<id> saves a role's model (a tier's: tiers.<tier>, its effort kept); it is used by what starts next.\n" +
				"/model caps says what the session's model is known to do; /model probe [role] checks it now."},
		{Name: "usage", Usage: "[spend [reconcile <usd> | budget <usd>|off | login] | repairs | perf]", Group: "session",
			Choices: choices("spend", "this month's billed spend and budget left, and this machine's",
				"spend budget", "the monthly budget: spend budget <usd>|off",
				"spend reconcile", "take the real figure off the Console: spend reconcile <usd>",
				"spend login", "the Console login for billed spend: in a terminal, dun spend login",
				"repairs", "this month's repairs, retries and tool errors by model, and what they cost",
				"perf", "this month's command times and round latency by model"),
			Description: "what the session used: alone, its tokens, cache, cost and limits, and this month's spend and budget; spend, repairs, perf",
			Help: "/usage alone shows this session's tokens, side calls, cache, cost and limits (the key's budget, rate limits), and this month's spend and budget. The TUI opens it as a screen with tabs (usage, spend, repairs, perf); another client gets it as text.\n" +
				"/usage spend says this month's spend and budget; spend budget <usd>|off sets the monthly budget, spend reconcile <usd> takes the real figure off the Console; spend login is a terminal's: dun spend login.\n" +
				"/usage repairs: this month's repairs, retries and tool errors by model and what they cost. /usage perf: this month's command times and round latency by model (the TUI's frame times are its own screen's)."},
		{Name: "config", Usage: configArgs, Group: "setup",
			Choices: choices("reset", "put a role or a tier back to its default: reset <role> (main, high, medium, low, vision, embed, segment, identity)",
				"effort", "a tier's default effort: effort <tier> <.0-.9|level|default>"),
			Description: "this session's model settings (change with `dun --setup`); reset <role>, effort <tier> <value>",
			Help: "/config alone shows this session's model settings: the provider, its address, the model, whether a key is set, and the file they are saved in.\n" +
				"/config reset <role> removes a role's saved model (or a tier's model and effort): it goes back to its default. /config effort <tier> <value> sets a tier's default effort: .0 to .9 (.0 off, .1 the lowest thinking), a level word, or default. Both are saved and used by what starts next; the TUI's /model window does the same with x and e.\n" +
				"/model picks a model; `dun --setup` in a terminal reconfigures everything."},
		{Name: "login", Usage: "[name]", Group: "setup",
			Description: "connect to an AI service: its address, and a key if it needs one (a form)",
			Help: "/login opens a form for the service's name, address and key; /login <name> for one saved already (an empty key keeps its key). The service is asked for its models with the key before anything is saved, to ~/.dun/config.json, privately.\n" +
				"The key never goes in a message: a /login line with more than a name is refused. The TUI's form masks it; an ACP editor gets a form (elicitation), and an editor that shows no forms is told to run `dun login` in a terminal.\n" +
				"/login rename <old> <new> renames a saved service."},
		{Name: "provider", Usage: "[list | login [name] | logout <name>]", Group: "setup",
			Choices: choices("list", "every service: in use or not, address, key set or not, models",
				"login", "add a service or log in to one again: a form (as /login)",
				"logout", "forget a service's address and key (as /logout)"),
			Description: "the AI services you are logged in to: which one is in use, each one's address and models; login and logout",
			Help: "/provider alone lists every service you are logged in to: the one in use and its model, each one's address, whether it has a key (never the key), and the models it lists, or why it lists none.\n" +
				"/provider login [name] is /login; /provider logout <name> is /logout. /model picks a model from any of them."},
		{Name: "logout", Usage: "<provider>", Group: "setup",
			Description: "log out of an AI service: forget its address and key"},
		{Name: "skill", Usage: "[<name> [text] | drop <name> | on|off|unset <name|glob> [--global|--project|--session] | mode listed|surfaced|unset [--scope] | drafts | show|approve|reject <draft> [--global]]", Group: "tools",
			Choices: choices("drop", "take off a skill the agent wears: drop <name> (the list marks the worn)",
				"on", "switch a skill (or a glob of them) on: on <name|glob> [--global|--project|--session]",
				"off", "switch a skill off: the model may not load it",
				"unset", "a skill's switch at a scope, back to the one below",
				"mode", "listed (every skill's line in every request) or surfaced (when a turn fits): mode listed|surfaced|unset [--scope]",
				"drafts", "the skills extraction drafted, to review",
				"show", "one draft: show <draft>", "approve", "make a draft a skill in .dun/skills (--global: ~/.dun/skills)",
				"reject", "drop a draft"),
			Description: "skills: alone, each one on or off, its source and the mode; <name> [text] asks the model to use one; drop <name> takes off one the agent wears; on/off/unset and mode switch them; drafts, approve, reject review what extraction drafted",
			Help: "/skill alone lists the skills (~/.dun/skills, .dun/skills, ~/.claude/skills, MCP servers): each one on or off and where that was decided, its source, and the mode. The TUI opens it as a list to filter and switch; another client gets it as text.\n" +
				"/skill <name> [text] asks the model to use that skill, for the text; part of a name lists the matches. A skill named like a word below is used, not that word.\n" +
				"/skill drop <name> takes off a skill the agent wears (dunctl skill use put it on): its text leaves the agent's instructions from its next turn on, and the agent is told. The list marks the worn.\n" +
				"/skill on|off|unset <name|glob> [--global|--project|--session] switches skills (this session when no scope is given); /skill mode listed|surfaced|unset [--scope] sets how the model learns of them.\n" +
				"/skill drafts lists what skill extraction drafted; show, approve (--global: ~/.dun/skills) and reject review one."},
		{Name: "status", Group: "session",
			Description: "this session: build, workspace, model, tools and servers",
			Help:        "/status shows this session as of now: the engine's build, the workspace, the model and its effort, the tools and what they cost, each server, the skills, the rules files, the context and the spend. The TUI shows it as its splash's rows, with its own build when that differs; another client gets it as text."},
		{Name: "retry", Usage: "[default|patient|stubborn | attempts N | budget <dur>|unbounded|default | turn <dur>|off|default]", Group: "session",
			Choices: choices("status", "the settings now", "default", RetryPresets[0].about, "patient", RetryPresets[1].about,
				"stubborn", RetryPresets[2].about, "attempts", "how many times a 5xx is retried: attempts N",
				"budget", "how long one request keeps retrying: budget 15m, unbounded or default",
				"turn", "how long a turn whose stream died is re-run: turn 30m, off or default"),
			Description: "how hard dun keeps at a flaky provider: alone picks a preset; saved for every session"},
		{Name: "file", Usage: "[add|remove|off|mode|index <path> …]", Group: "tools", Choices: choices(
			"add", "a file or directory outside the workspace for dun's file tools: read only unless --write, a directory indexed unless --no-index; --global, --project or --session (the default)",
			"remove", "take one back at a scope", "off", "turn one off at a scope, keeping its settings",
			"mode", "<path> read|write at a scope", "index", "<path> on|off: whether a directory is searchable (/rag)"),
			Description: "paths outside the workspace dun may use, like /mcp's servers: alone, the table; each read or write, a directory indexed or not, at the global, project or session scope"},
		{Name: "journal", Usage: "[view <n> | now]", Group: "session",
			Choices:     choices("view", "one entry's text", "now", "the model writes an entry for everything since the last one: one side call"),
			Description: "what the agent did, in time order: folds, /journal now entries, asks and turns; alone, the list, newest first"},
		{Name: "session-review", Usage: "[session id] | extract <n>|all", Group: "session",
			Choices:     choices("extract", "draft the skills the last review proposed: extract 2, extract 1,3, extract all; /skill drafts to review them"),
			Description: "where a session thrashed or churned, why, and what would prevent it: facts from the log, then one model call; alone, this session",
			Help: "/session-review counts from the session log, with no model: failing calls repeated, fail streaks, loop cuts, edits undone or redone, test and build runs that kept failing, retries and timeouts, stretches that changed no file, and each turn's calls, tokens and time.\n" +
				"Then one model call reads those facts and the transcript around them and writes the breakdown: each thrash or churn episode with its turns and root cause, what would prevent it (a skill, a rules line, a harness fix, a prompt change), and what to keep.\n" +
				"The review is shown here and saved beside the session (<session>.reviewN.md). /session-review <id> reviews another session of this project (an id or its prefix).\n" +
				"/session-review extract <n>|all hands the review's skill items to skill extraction: a draft each, which /skill drafts lists and /skill approve makes a skill. Nothing is drafted until you ask."},
		{Name: "plan", Usage: "[mode on|off | approve | tell <id> <text> | clear | unarchive | summary | spawn <plan.md> [--folder <dir>] [--model <m>] [--sandbox <s>]]", Group: "session",
			Choices: choices("mode", "on or off: while on, the model's tools that change files or run commands are refused until you approve",
				"approve", "let the model change things in plan mode", "tell", "tell a node's owner what to change: the plan changes in its file ($DUN_PLAN) alone",
				"clear", "archive every finished tree: out of the view and the model's plan, kept in the file", "unarchive", "bring the archived trees back",
				"summary", "the model says Done / Doing / Next from the plan and the recent session: one side call, beside the turn",
				"spawn", "start a new session that owns a plan file and carries it out (/until plan); it tells you when it is done or blocked on you"),
			Description: "the task plan the model keeps: alone, the graph as a tree to review, and tell a node's owner what to change; the plan's content changes in its file ($DUN_PLAN) alone"},
		{Name: "effort", Usage: "[1.0-3.9|lowest|low|medium|high|highest|<tier>-low|-medium|-high|default]", Group: "session",
			Choices: effortChoices(),
			State:   EffortLevel, Description: "how hard main works, on the effort scale N.F: F the thinking level on its model (.0 off, .1 lowest, .9 highest), N the tier whose model main runs on when it has none of its own; alone picks a point; default sends nothing; saved for every session"},
		{Name: "suggest", Usage: "[on|off|auto]", Group: "session", Choices: choices("on", "always", "off", "never", "auto", "when idle"),
			State: SuggestMode, Description: "next-message suggestions: alone asks for some now, on/off/auto set the mode"},
		{Name: "rephrase", Usage: "[on|off|status | prompt [text|default]]", Group: "session", Choices: choices("on", "rewrite prompts first", "off", "as typed", "status", "", "prompt", "show the rephrasing prompt; prompt <text> sets it, prompt default goes back to dun's"),
			State: textfmt.OnOff(RephraseOn), Description: "rephrase prompts for specificity before acting"},
		{Name: "jobs", Usage: "[kill <n>|kill all|clear]", Group: "session", Choices: choices("kill", "kill a job and everything it started: a number, or all", "clear", "drop finished jobs and stopped or dismissed agents from the list; logs and transcripts are kept"),
			Description: "background jobs: alone lists the running ones, kill <n> ends one and everything it started, kill all ends every one, clear drops finished jobs and stopped or dismissed agents from the list (logs and transcripts kept)"},
		{Name: "artifact", Usage: "chat <file> [message...]", Group: "session", Text: true,
			Choices:     choices("chat", "chat with a linked file as an artifact: chat <file> [message...] — a sub-agent owned by this session, bound to the file"),
			Description: "chat with a file linked from a chat in this session, as an artifact: /artifact chat <file> [message...] spawns a sub-agent owned by this session and bound to the file",
			Help:        "/artifact chat <file> [message...] chats with the file as an artifact: a sub-agent of this session (its id is <this session>.<n>) reads the file and takes the message, so the chat stays owned by the session that carried the link."},
		{Name: "schedule", Usage: "[<when> [--to <session>] <text> | list | push <id> <when>|+<dur> | edit <id> [--gate '<cmd>'] [text] | cancel <id>]", Group: "session", Text: true,
			Choices: choices("list", "what is scheduled, loops too", "push", "move one: push <id> 15:00, or +1h past its time",
				"edit", "replace one's text or a loop's gate (--gate '<cmd>', --gate '' clears it); edit <id> alone puts it in the composer", "cancel", "drop one"),
			Description: "send a message later, to this session or another: /schedule 10m <text>, 15:00, tomorrow 9:00; alone lists",
			Help: "/schedule <when> <text> sends <text> to this session at <when>, as if you typed it then; it arrives marked as scheduled.\n" +
				"<when>: 10m or 2h30m from now, 15:00 (today, or tomorrow once it has passed), tomorrow 9:00, or an RFC3339 time. Your local time.\n" +
				"--to <session> sends it to another of your sessions, by the name /sessions and dun_list give it, or its id.\n" +
				"It arrives with no client attached and after dund restarts: dund keeps it and starts the session if it stopped. A busy session reads it in its running turn.\n" +
				"/schedule lists every pending message and loop; push <id> <when> moves one (+1h: an hour past its time), edit <id> <text> replaces its text, edit <id> --gate '<cmd>' sets a loop's gate (--gate '' clears it), cancel <id> drops it."},
		{Name: "loop", Usage: "[[interval] [--gate '<cmd>'] <prompt> | stop [id]]", Group: "session", Text: true,
			Choices:     choices("stop", "end this session's loop, or loop <id>"),
			Description: "run a prompt again and again: /loop 10m <prompt>; no interval, the model paces it; alone lists",
			Help: "/loop 10m <prompt> runs <prompt> now and then every 10 minutes (1m to 24h), until stopped.\n" +
				"/loop <prompt>, with no interval, lets the model pace it: it sets the next run or stops the loop (`dunctl loop next|stop`); a run that ends without it waits 20m.\n" +
				"--gate '<cmd>' runs <cmd> with bash first, in the session's workspace, as you, outside the session's isolation (5m at most, under half the interval): exit 0 sends the run with the command's output (a large one saved to a file the model can read); anything else skips that run, with no model call. Only you set a gate, not the model.\n" +
				"A run waits while the session is in a turn. /loop lists the loops, /loop stop [id] ends one; /schedule push|edit|cancel work on loops too."},
		{Name: "until", Usage: `[turns <N>] [goal <text> [--check "<cmd>"]] [plan] | off`, Group: "session", Text: true,
			Choices: choices("turns", "stop after N turns: turns 10", "goal", `stop when the goal is met: goal "the tests pass", judged by the model after each turn, or --check "make test" (exit 0 is met)`,
				"plan", "stop when no plan node is ready or under way", "off", "one turn per message again"),
			Description: "you're dun when…: dun keeps starting turns itself until a condition fires; alone, the conditions and the run",
			Help: "/until sets stop conditions; while a run is under way dun starts the next turn itself, and stops at the first condition that fires.\n" +
				"turns <N>: N turns have run. goal <text>: the model, asked after each turn, says the goal is met; with --check \"<cmd>\" the command decides (exit 0 is met; run in the session's exec, 10 minutes at most). plan: no plan node is ready or under way.\n" +
				"Give several at once: /until plan turns 15, /until goal \"tests pass\" --check \"make test\" turns 10. goal or plan without turns stops at the budget's turns (/budget), else 20. turns is the session budget's turns: /budget turns changes it.\n" +
				"A run also stops when you interrupt, a turn fails, or two turns in a row make no progress. A question the model asks you pauses the run; your answer resumes it. Your next message starts the run (or the turn running now is its first); the conditions stay for later messages until /until off, /clear, or a run that settles with the plan done.\n" +
				"Messages you type during a run reach the model as usual. Quote a goal that holds the words turns, plan or goal."},
		{Name: "budget", Usage: "[turns <N>] [time <45m>] [cost <$2>] | off", Group: "session",
			Choices: choices("turns", "<N>|off: the turns a run dun drives itself may take (an /until run); default 20", "time", "<45m>|off: wall time from now; warned at 50/75/90%, stopped at it",
				"cost", "<$2>|off: the session's spend, every model's, as the gateway reports it", "off", "no budget"),
			Description: "the session's one budget, turns, time and cost: alone, each and what is used; reached, the run stops and says so",
			Help: "/budget turns 20 time 45m cost $2 sets any of the three; /budget cost off clears one; /budget off clears all. A change re-arms the limit.\n" +
				"turns caps a run dun drives itself (/until): /until … turns N is the same limit. time is the session's deadline: /limits deadline is the same limit. " +
				"cost is the session's spend in USD, its sub-agents and side calls too; a model that reports no cost cannot reach it. Without one, the model's /context config --budget is the cost.\n" +
				"Kept with the session: a resumed session has the same budget, and its spend so far counts."},
		{Name: "limits", Usage: "[agents|jobs|notice|budget <n>|default | deadline <45m|off|default>]", Group: "session",
			Choices: choices("agents", "<n>|default: sub-agents running at once (default 2); a spawn over it waits its turn",
				"jobs", "<n>|default: background jobs at once (default 8); a command past its wait at the limit stays in the foreground",
				"notice", "<chars>|default: sub-agent report notices one turn reads (default 4000); the rest fold into one line",
				"budget", "<tokens>|default: sub-agent tokens this session spends before new spawns are refused (default 0: none)",
				"deadline", "<45m|RFC3339>|off|default: wall-time budget for the session; the model is warned at 50/75/90% and stops at it"),
			Description: "sub-agent and background job limits: alone, each in force and its source; a change is for this session",
			Help: "/limits alone shows agents.max, conduct.max (clamped to agents.max), jobs.max, the notice budget and the token budget, each with its source (default, file, env, session).\n" +
				"/limits deadline 45m gives the session 45 minutes (or an RFC3339 time); off clears it; default goes back to --deadline / DUN_DEADLINE. At the deadline the model writes a status of what is done and what is left and calls stop running. It is the session budget's time: /budget time 45m is the same.\n" +
				"/limits agents 4 sets one for this session; /limits agents default goes back to config.json, the env or the default. " +
				"dun nudges set agents.max 4 saves one in config.json; dun nudges reset agents.max removes it."},
		{Name: "media", Usage: "[images|audio|video|pdf send|off|auto | cap [<kind>] <size>|default | edge <px>|auto | scale on|off | scaler <path>|auto|none]", Group: "session",
			Choices: choices("images", "send|off|auto: images file_read returns; auto is off for a model that cannot read them and has no vision model",
				"audio", "send|off|auto", "video", "send|off|auto", "pdf", "send|off|auto",
				"cap", "[<kind>] <size>: the largest file a read sends, e.g. cap 20MB, cap video 50MB; default is 5 MiB",
				"edge", "<px>|auto: an image's long side; auto is 1568 for an Anthropic model, 2048 for any other (or DUN_IMAGE_EDGE)",
				"scale", "on|off: shrink an image over its edge or a file over its cap; off sends it as is or not at all",
				"scaler", "<path> of magick, convert, ffmpeg or vipsthumbnail; auto finds one on PATH; none uses dun's own (images only)"),
			Description: "media file_read sends the model (images, audio, video, pdf): alone, each kind, its cap, the image edge, scale and the scaler; a change is for this session",
			Help: "/media alone shows, for this session, whether file_read sends each kind of media, its byte cap, whether it is scaled, and the scaler found.\n" +
				"A model recorded without vision and with no vision model gets images off; with a vision model, an image is described in its place.\n" +
				"/media images off · /media cap 20MB (every kind) · /media cap video 50MB · /media edge 2048 · /media scale off · /media scaler /usr/bin/magick · /media scaler auto.\n" +
				"Each time a limit applies (a file scaled, or not sent) the transcript gets a dim line."},
		{Name: "interrupt", Group: "session", Description: "stop the running turn; what it wrote so far stays, and your next message continues from there"},
		{Name: "clear", Usage: "[keep|drop] [jobs=keep|stop] [plan=keep|drop]", Group: "session",
			Choices: choices("keep", "keep running jobs and open asks and plan items; the new conversation is told about them",
				"drop", "stop running jobs and drop open asks and plan items"),
			Description: "clear the conversation and start a fresh session log; asks first what becomes of running background jobs and open asks and plan items",
			Help: "/clear starts the conversation again, in a fresh session log (the old one is kept beside it).\n" +
				"Background jobs still running, and open asks and plan items, outlive the conversation, so /clear asks first what becomes of them:\n" +
				"jobs=keep (they run on; the new conversation is told which ones, and hears when each ends) or jobs=stop (killed);\n" +
				"plan=keep (carried over; the new conversation is told about them) or plan=drop (dropped with the conversation).\n" +
				"/clear keep keeps both, /clear drop stops and drops both. With nothing running or open it clears at once. A turn running is stopped once you answer."},
		{Name: "discard", Group: "session", Description: "discard this session for good: remove its worktree and branch, forget its transcript; its folded history stays 30 days for the project's other sessions, /discard --forget removes it now (it was /close; /close now exits, USER 2026-10-27)"},
	}
}

// RephraseOn is the engine-side /rephrase toggle: when true, every user message
// is rephrased for specificity before it starts a turn (see harness.Harness.
// Rephrase). Off by default — the extra LLM round-trip is only worth it when
// asked for. Set by the `rephrase` control command and --rephrase; the TUI keeps
// its own copy for the bare /rephrase status, so the engine's copy only has to
// be right when a turn actually runs.
var RephraseOn bool

// SuggestMode is when a client shows suggestions: on (always), off, auto
// (idle with an empty input). One value per session, shared by every client;
// /suggest on|off|auto sets it.
var SuggestMode = "off"

// EffortLevel is /effort's value (a scale value, or default), for the
// command list's state (harness/effort.go).
var EffortLevel = harness.LoadEffort()

// EffortWords is an effort level in words: for default, what this
// engine's server does when its model list says (harness.Harness.EffortWords).
func EffortWords(level string) string {
	if h, _ := EngineHarness.Load().(*harness.Harness); h != nil {
		return h.EffortWords(level)
	}
	return harness.EffortAbout[level]
}

// effortChoices are the /effort picker's rows: default and the scale's
// named points (planfile.MainPoints), each with its tier and the level it
// sends on the session's model (harness.Harness.EffortPicker). Before the
// harness is up, each point's name and tier.
func effortChoices() []proto.CommandChoice {
	h, _ := EngineHarness.Load().(*harness.Harness)
	if h == nil {
		out := []proto.CommandChoice{{Value: harness.EffortDefault, Description: EffortWords(harness.EffortDefault)}}
		for _, p := range planfile.MainPoints {
			out = append(out, proto.CommandChoice{Value: p.Value, Description: p.Name})
		}
		return out
	}
	var out []proto.CommandChoice
	for _, p := range h.EffortPicker() {
		d := p.About
		if p.Unavailable != "" {
			d = "unavailable on this model: sent as " + p.Unavailable
		}
		out = append(out, proto.CommandChoice{Value: p.Level, Description: d})
	}
	return out
}

// EngineHarness is this engine's harness, once started, for settingsEvent.
var EngineHarness atomic.Value

// ExtIndexVerb reports whether /<slash> <verb> is one of the index commands
// e's roles give it (dun/attach.go): watch with an index CLI, attach and
// detach with a search role. An extension's own command of the same name
// wins (routeSlash asks it first).
func ExtIndexVerb(e mcpserver.Extension, verb string) bool {
	switch verb {
	case "watch":
		return e.Roles.Index != nil && e.Roles.Index.CLI != ""
	case "attach", "detach":
		return e.Roles.Search != nil
	case "workspace": // whether the workspace is read into an index (dun/ragworkspace.go)
		return e.Roles.Search != nil && e.Subscribes(mcpserver.HookWorkspaceOpen)
	}
	return false
}

// ExcludeVerb reports whether /<slash> <verb> is an exclude command: the
// code server's, whose index takes --exclude.
func ExcludeVerb(id, verb string) bool {
	return id == mcpserver.ServerCode && (verb == "exclude" || verb == "include" || verb == "budget" || verb == "index-anyway")
}

// excludeHelp is exclude's and include's lines in the palette and in bare
// /lsp.
var excludeHelp = []string{
	"exclude", "DIR — leave a directory (relative to the workspace) out of the code index, for this project; the server restarts. The repository is not changed",
	"include", "DIR — put an excluded directory back in the code index (the undo of exclude, and of what dun excluded when the index did not fit its budget)",
	"index-anyway", "on|off — index a root that is not a project (the home directory, a directory of clones) anyway, for this project; the server restarts; bare shows it",
	"budget", "Nms|Nops|0|default — the code index's startup budget, for this project (0: none; default: the server's, 30000ms); bare shows it",
}

// isolateChoices are /isolate's values, for the palette and /help.
var isolateChoices = choices(
	harness.IsoNone, "in place: the checkout itself, commands on this machine",
	harness.IsoWorktree, "a fresh git worktree on a new branch; commands on this machine",
	harness.IsoDocker, "a fresh git worktree, its commands in a Docker container on it",
	"off", "back in place, as none; a worktree is kept on disk, never deleted")

// PresetIDs lists the presets for a hint.
func PresetIDs() string {
	ids := make([]string, len(mcpserver.Presets()))
	for i, p := range mcpserver.Presets() {
		ids[i] = p.ID
	}
	return strings.Join(ids, ", ")
}

// ragSetupHelp is setup's line in the palette and in bare /rag.
var ragSetupHelp = []string{"setup", "pick a model for each role (embeddings, summaries, vision, segment, audio) from your providers; none turns one off"}

// ragProjectsHelp is projects' line in the palette and in bare /rag.
var ragProjectsHelp = []string{"projects", "dund's project indexes: state, size, last index; pin a project, index it now, how long closed sessions' history is kept"}

type retryPreset struct {
	Name, about  string
	Attempts     int
	Budget, Turn time.Duration
}

var RetryPresets = []retryPreset{
	{"default", "5 tries · a request up to 5m · a dead stream re-run for 5m", 0, 0, 0},
	{"patient", "10 tries · a request up to 15m · a dead stream re-run for 30m", 10, 15 * time.Minute, 30 * time.Minute},
	{"stubborn", "20 tries · a request up to 1h · a dead stream re-run for 2h", 20, time.Hour, 2 * time.Hour},
}
