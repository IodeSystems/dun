// Command dun (Slice 1): compose raglit and the user's MCP
// servers into an agentkit loop and work a task in a workspace.
//
//	dun -p [--workspace DIR] [--model M] "your task"  one task headless
//	dun --engine [--workspace DIR] ["first task"]     programmatic: line-delimited
//	                                                  JSON events in/out
//
// The Bubble Tea TUI (Slice 2) is a CONSUMER of the --engine event stream.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/managedrun"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/openurl"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/project"
	"github.com/iodesystems/dun/internal/psview"
	"github.com/iodesystems/dun/internal/spendmeter"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
)

// version is stamped at build time via -ldflags "-X main.version=…" (see the
// Makefile). "dev" for a plain `go build`. Shown by `dun -version` and in the
// TUI header so a stale on-PATH binary is visible at a glance.
var version = "dev"

// commit is the commit a release build was made from, stamped by make dist
// (-X main.commit=<sha>); empty elsewhere, whose version names its own origin.
var commit = ""

func init() {
	buildinfo.Version, buildinfo.Channel, buildinfo.SrcDir, buildinfo.Commit = version, channel, srcDir, commit
}

// defaultDockerImage is the container used when --docker is passed without an
// explicit image. Ubuntu 24.04 is the least surprising environment for an LLM:
// apt, bash, git, and a familiar filesystem.
const defaultDockerImage = "ubuntu:24.04"

// resolveDockerImage turns the raw --docker flag value into a real image name.
// "true" → defaultDockerImage, anything else → as-is, "" → "" (off).
func resolveDockerImage(raw string) string {
	if raw == "true" {
		return defaultDockerImage
	}
	return raw
}

// checkDockerFlag refuses a --docker image other than the bundled one: the
// whole of dun runs in that container, and only the bundled image holds it.
func checkDockerFlag(image string) error {
	if image == "" || image == defaultDockerImage {
		return nil
	}
	return fmt.Errorf("%q is not the bundled image. --docker runs dun itself in the container, "+
		"which only the bundled image (--docker, or --docker=true) can hold. "+
		"To run commands in your own image, start dun without --docker and use: /isolate docker image %s", image, image)
}

// removedFlags are flags that no longer do anything, accepted only to say
// so; --help does not list them. --web-tui and --addr went on 2026-12-12: a
// person's habit, so the refusal names dun-acp (2026-12-17: kept until the
// next stable release after it, then they go too). --lsp and --no-lsp went
// with poly-lsp-mcp on 2026-12-28; an older TUI still passes --lsp through
// dund to this engine, so they are ignored with one line, not refused.
var removedFlags = map[string]bool{"web-tui": true, "addr": true, "lsp": true, "no-lsp": true}

func main() {
	// The startup ledger (timings.go): --timings prints it as it goes.
	timingsInit()
	startClock.Begin("flags and config")
	// dun run as dunctl (a link named dunctl, bash's PATH): the
	// model-facing commands only, over the session's control socket
	// (cmd.go, internal/ctl). Nothing else of dun is reachable as dunctl.
	if isCtlName(os.Args[0]) {
		os.Exit(cmd(os.Args[1:]))
	}
	// `ps --watch` on a terminal is the interactive view (internal/psview).
	dundcli.Interactive = psview.Run
	// `dun dund wake` starts dund as a client does (internal/tui).
	dundcli.Start = tui.DialDund
	// `dun dund …` is the session service (internal/dundcli), in this binary
	// so the service and the engines it runs are always the same build.
	if len(os.Args) > 1 && os.Args[1] == "dund" {
		dundcli.Version = buildinfo.Version
		os.Exit(dundcli.Main(os.Args[2:]))
	}
	// `dun ps`: every process dun runs, by session (dun dund ps; procps).
	if len(os.Args) > 1 && os.Args[1] == "ps" {
		dundcli.Version = buildinfo.Version
		os.Exit(dundcli.Main(os.Args[1:]))
	}
	// The registry's manifests, presets and pins, as cached (registry.go):
	// before anything reads a manifest.
	useRegistry()
	// `dun session <id> info [--context]`: what dun is in that session, as
	// JSON (sessioninfo.go).
	if len(os.Args) > 1 && os.Args[1] == "session" {
		os.Exit(sessionCmd(os.Args[2:]))
	}
	// `dun oauth token --spec …`: an OAuth MCP server's bearer, for a
	// program that runs a command for one (oauthcmd.go).
	if len(os.Args) > 1 && os.Args[1] == "oauth" {
		os.Exit(oauthCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun rag token | login`: the remote-raglit bearer. `token` is
	// RAGLIT_TOKEN_COMMAND for the raglit subprocess (raglogin.go).
	if len(os.Args) > 1 && os.Args[1] == "rag" {
		os.Exit(ragCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun --usage [--json] [--no-net] [--repairs]`: what dun has used, from the stats
	// ledger, and what the provider says is left (usage.go). No session.
	if len(os.Args) > 1 && (os.Args[1] == "--usage" || os.Args[1] == "-usage") {
		os.Exit(usageCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun doctor`: what dun needs, checked (doctor.go); --fix applies the
	// fixes it can run itself.
	if len(os.Args) > 1 && os.Args[1] == "spend" {
		os.Exit(spendCmd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		c := doctorCmd()
		c.SetArgs(os.Args[2:])
		if err := c.Execute(); err != nil {
			fmt.Fprintln(os.Stderr, "dun doctor:", err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	// `dun tools`: the tools against the pinned versions; --upgrade installs
	// them (toolscmd.go, /upgrade).
	if len(os.Args) > 1 && os.Args[1] == "tools" {
		os.Exit(toolsCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun update`: a release build's update, now, with no terminal
	// (updatecmd.go; dun-acp's desk runs it).
	if len(os.Args) > 1 && os.Args[1] == "update" {
		os.Exit(updateCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun project` (or projects): the registry: list, relink, group, forget
	// (projectscmd.go).
	if len(os.Args) > 1 && (os.Args[1] == "projects" || os.Args[1] == "project") {
		os.Exit(projectsCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun sessions`: the sessions of this workspace or all, with status
	// and last request (sessionscmd.go).
	if len(os.Args) > 1 && os.Args[1] == "sessions" {
		os.Exit(sessionsCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun prune`: the session archive, deleted (sessionsact.go).
	if len(os.Args) > 1 && os.Args[1] == "prune" {
		e, err := defaultActEnv(os.Stdout, os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "dun prune:", err)
			os.Exit(1)
		}
		os.Exit(pruneCmd(os.Args[2:], e))
	}
	// `dun msg`: message sessions and listen for messages from a shell (msgcmd.go).
	if len(os.Args) > 1 && os.Args[1] == "msg" {
		os.Exit(msgCmd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	// `dun mcp`: dun's sessions as an MCP server on stdio (mcpserve.go).
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcpCmd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	// `dun acp`: dun as an ACP agent on stdio, for editors (acp.go).
	if len(os.Args) > 1 && os.Args[1] == "acp" {
		os.Exit(acpCmd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	// `dun watch`: a line each time a session ends a turn or asks (watchcmd.go).
	if len(os.Args) > 1 && os.Args[1] == "watch" {
		os.Exit(watchCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun errors`: the turn errors kept beside the sessions (errorscmd.go).
	if len(os.Args) > 1 && os.Args[1] == "errors" {
		os.Exit(errorsCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun nudges`: the nudge registry and its settings in force (nudgescmd.go).
	if len(os.Args) > 1 && os.Args[1] == "nudges" {
		os.Exit(nudgesCmd(os.Args[2:], os.Getenv, os.Stdout, os.Stderr))
	}
	// `dun transcripts check|replay`: finished sessions checked against
	// task-driver's principles, and the cases replayed (transcriptscmd.go).
	if len(os.Args) > 1 && os.Args[1] == "transcripts" {
		os.Exit(transcriptsCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun trace <id>`: where a request's trace id was logged (tracecmd.go).
	if len(os.Args) > 1 && os.Args[1] == "trace" {
		os.Exit(traceCmd(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `dun tmux`: the tmux.conf lines that show dun's window mark (tmux.go).
	if len(os.Args) > 1 && os.Args[1] == "tmux" {
		os.Exit(tmuxCmd(os.Stdout, os.Getenv("TMUX") != "", os.Getenv("LC_TERMINAL") == "iTerm2", execTmuxQuery))
	}
	flag.Usage = usage
	helpAll := flag.Bool("help-all", false, "every flag, the advanced ones too")
	ver := flag.Bool("version", false, "print version and exit")
	setup := flag.Bool("setup", false, "run the interactive setup wizard (LLM url/model/key) and exit")
	// The model flags default to empty: after parse, each role resolves
	// flag > env > facets > the old fields > default (dunconfig/facets.go),
	// so a CLI flag still overrides for a one-off run. There is no built-in
	// provider. See config.go.
	fc := dunconfig.LoadConfig()
	url := flag.String("url", "", "LLM base URL (default: $DUN_URL, else facets.main's provider, else the logged-in one; /login)")
	model := flag.String("model", "", "chat model (must support tool calls; default: $DUN_MODEL, else facets.main, else the saved model; /model)")
	// Key default stays empty so `dun -h` never prints the secret; the real value
	// is resolved after parse (flag > env > config).
	key := flag.String("key", "", "API key (set via $DUN_LLM_KEY or 'dun --setup')")
	ws := flag.String("workspace", ".", "workspace directory (worked in place; --worktree isolates a git repo)")
	docker := flag.String("docker", "", "run the entire process in the bundled Docker image (--docker=true); for commands in your own image, start a session and use /isolate docker image <image|Dockerfile>")
	dockerNetwork := flag.Bool("docker-network", true, "give the Docker container network access (default: on, so Go toolchain downloads work)")
	worktree := flag.Bool("worktree", false, "create a git worktree for isolation (default: work in place); in a session, /isolate worktree")
	childModel := flag.String("child-model", "", "legacy: model for sub-agents whose tier has no model (default: facets.child, else same as --model); set a tier instead (--tier-medium, /model)")
	childProvider := flag.String("child-provider", "", "legacy: logged-in provider --child-model is on (default: facets.child's, else this session's)")
	dataFlag := flag.String("data", "", "the data policy: zero data retention (zdr) is always asked; off only for a model you confirmed without it (dund sets it when you pick one: \"Use it without ZDR\"). A model that cannot honour zdr is refused: \"no ZDR route for <model>\"")
	childEffort := flag.String("child-effort", "", "legacy: effort for spawned sub-agents, over a tier's: "+dunconfig.EffortWords+" (default: the tier's, facets.child's, else the saved /effort level)")
	tierLow := flag.String("tier-low", "", "[provider/]model of the low tier (default: $DUN_TIER_LOW, else tiers.low in config.json)")
	tierMedium := flag.String("tier-medium", "", "[provider/]model of the medium tier (default: $DUN_TIER_MEDIUM, else tiers.medium in config.json)")
	tierHigh := flag.String("tier-high", "", "[provider/]model of the high tier (default: $DUN_TIER_HIGH, else tiers.high in config.json)")
	defaultTier := flag.String("default-tier", "", "tier a sub-agent that names none runs on: low, medium, high (default: $DUN_DEFAULT_TIER, else the repo's default_tier, else config.json's, else medium)")
	cont := flag.Bool("continue", false, "resume the most recent session for this workspace")
	resume := flag.String("resume", "", "resume a specific session id (see --sessions)")
	// Set by dund, like --resume: the session persists, so its sub-agents
	// do too.
	// --persist: dund still passes it, through v0.27.x (an engine of v0.26.x
	// or older restarted its in-process children by it). Read by nothing
	// here; it goes with dund's write after v0.27.x.
	_ = flag.Bool("persist", false, "set by dund; read by nothing since 6g (kept for an older dund through v0.27.x)")
	noDir := flag.Bool("no-dir", false, "a session attached to no directory: talk with dun, its skills and MCP tools; no project files, rules, code or document index (sessions live in $DUN_HOME/nodir)")
	fresh := flag.Bool("new", false, "start a new session, even when this workspace has one no client is attached to (which plain dun resumes)")
	listSessions := flag.Bool("sessions", false, "list this workspace's sessions and exit (same as dun sessions)")
	// -p is the headless run for a person or a script; --engine is the JSON
	// protocol that dund and the TUI drive (USER 2026-11-17). headless and
	// prog are the two; *prog below always means the engine.
	headless := flag.Bool("p", false, "run one task headless and exit: the answer on stdout, the work and the diff on stderr; with no task, the task is read from stdin")
	prog := flag.Bool("engine", false, "engine mode: line-delimited JSON events on stdin/stdout (what dund runs)")
	// Set by dund: the events and commands go over a socket of this
	// engine's own in that directory, so it outlives dund's restart
	// (enginelink.go, docs/engine-adoption.md).
	listen := flag.String("listen", "", "with --engine, set by dund: talk over <dir>/<pid>.sock instead of stdin/stdout")
	asideEscalateMS := flag.Int("aside-escalate-ms", 0, "how long a heartbeat about a silent background job or child waits for a turn to carry it before it wakes the agent (0 is off: heartbeats stay asides; unset: DUN_ASIDE_ESCALATE_MS, else 5000; at most 3 wakes per job or child)")
	deadlineFlag := flag.String("deadline", "", "wall-time budget for the session: an RFC3339 time, or a duration counted from start (unset: DUN_DEADLINE; 0 is off); the model is told it, warned at 50/75/90%, and stops at it")
	turnLimit := flag.Int("tool-call-turn-limit", 0, "the most tool-call rounds one turn may make (0: DUN_MAX_TURNS, else none with --non-interactive and --timeout, 2000 with --non-interactive alone, 400 otherwise); the model is told it, and warned at 80%")
	settleDelay := flag.Duration("settle-delay", 0, "interactive: how long after a turn that used tools, while work is left open, with no reply and no sign of the person at a client, the agent is woken to review it and report what is done, left, or needs them (0 is off; unset: DUN_SETTLE_DELAY, else 2m)")
	nonInteractive := flag.Bool("non-interactive", false, "with --engine: a run no one answers or reads along (a script, a benchmark): no ask_user, and the model is told it is on its own; exits 1 when the last turn failed, 3 when it failed on the model endpoint (retries spent)")
	// Set by dun_start (through dund): a worker's reply goes to the MCP client
	// model, not to a person, and no other session reaches it.
	workerFlag := flag.Bool("worker", false, "with --engine, set by dun_start: a worker for an MCP client. The prompt leaves out the person-facing parts (answer formatting, thinking headings) and the peer and loop tools")
	tuiFlag := flag.Bool("tui", false, "launch the interactive Bubble Tea UI")
	// --web-tui was removed (the TUI in a browser: dun-acp); accepted only to say so.
	serve := flag.Bool("web-tui", false, "removed: use dun-acp")
	flag.String("addr", "", "removed with --web-tui")
	pick := flag.Bool("pick", false, "TUI: start with the session picker open (choose to resume; esc starts a new session)")
	disableExit := flag.Bool("disable-exit", false, "TUI: ctrl+c / esc don't quit (exit via /exit)")
	suggest := flag.Bool("suggest", false, "next-message suggestions (off by default)")
	noSuggest := flag.Bool("no-suggest", false, "no next-message suggestions (the default; wins over --suggest)")
	// A TUI flag: it changes only this client's terminal, so procArgs does
	// not pass it to the engine or dund (iterm.go).
	itermTabs := flag.Bool("exp-iterm-tabcontrol", false, "experimental, iTerm2 only: title and colour the tab by what dun waits on (working, question, done)")
	// Read before the parse (timingsWanted), so the phases before it print
	// too; defined so the parse takes it.
	flag.Bool("timings", false, "print each startup phase and each turn's phases before its first model request to stderr as they end (also DUN_TIMINGS=1); the session's <id>.timings.jsonl keeps them either way, and dun doctor shows the last session's")
	rephrase := flag.Bool("rephrase", false, "rephrase each user prompt for specificity before acting on it (toggle at runtime: /rephrase on)")

	timeout := flag.Duration("timeout", 30*time.Minute, "overall timeout")
	timeoutGrace := flag.Duration("timeout-grace", 0, "after --timeout, time the model gets to wrap up before the cut (0 = 20% of --timeout, 2m-10m; negative = none)")
	replay := flag.String("replay", "", "replay a recorded session trace into the TUI (record one with DUN_TRACE=path)")
	replaySpeed := flag.Float64("replay-speed", 1, "replay: pacing multiplier over the recorded timing (2 = twice as fast)")
	inputDelay := flag.Duration("input-delay", -1, "replay: fixed gap between events, overriding the recording (0 = no delay); negative = use the recorded timing")
	maxGap := flag.Duration("max-gap", 2*time.Second, "replay: compress idle gaps longer than this (0 = replay the recording verbatim)")
	// Tri-state: unset means "whatever /rag auto saved", which a plain bool
	// cannot express (its zero value would silently mean "off").
	var ragFlag, lspFlag tristate
	flag.Var(&ragFlag, "rag", "start the docs server (raglit) this run, or not: --no-rag, the same as --rag=false (default: the saved setting)")
	// --no-rag is --rag=false (noAutostart).
	noRag := flag.Bool("no-rag", false, "do not start the docs server (raglit) this run; same as --rag=false")
	// --lsp and --no-lsp: removed with poly-lsp-mcp (removedFlags).
	flag.Var(&lspFlag, "lsp", "removed with poly-lsp-mcp; ignored")
	noLsp := flag.Bool("no-lsp", false, "removed with poly-lsp-mcp; ignored")
	noTools := flag.Bool("no-tools", false, "a plain chat: the model gets no tools at all, and no tool server starts")
	noExec := flag.Bool("no-exec", false, "no exec tool this session: the model runs no command (nor dunctl, nor a sub-agent); the file tools stay")
	// Set by dund from a spawned session's grant (internal/grant): its
	// limits, read only from here.
	noSpawn := flag.Bool("no-spawn", false, "set by dund: this session's grant withholds the spawn right: it starts no session (plan spawn, delegate) and no sub-agent")
	// Set by dund for a brief's child (dund briefchild.go): its start
	// settings, this session's only, never saved.
	effortFlag := flag.String("effort", "", "set by dund for a brief's child: this session's effort on the scale (as /effort takes it), not saved; unset: the saved /effort")
	skillFlag := flag.String("skill", "", "set by dund for a brief's child: the skills it starts wearing, comma-separated")
	subjectFlag := flag.String("subject", "", "set by dund for a discussion or an artifact chat: <spawner>#<key>, what it is of as its spawner keys it")
	briefFile := flag.String("brief-file", "", "set by dund for a discussion: the file its brief is in, its system prompt's")
	stepOf := flag.String("step-of", "", "set by dund for a step's child: its spawner's step, <session>#<step>; it counts its own run and its turn's end carries it")
	stepFiles := flag.String("step-files", "", "set by dund for a step's child: its spawner's plan's files: entries, comma-separated; it stamps them around each bash call, so a bash write into one is a file it changed")
	workspaceRules := flag.String("workspace-rules", "", "set by dund for a brief's child: off leaves the workspace's rules files out of the prompt (its brief names them); unset: DUN_WORKSPACE_RULES, else on")
	mcpServers := flag.String("mcp-servers", "", "set by dund: the MCP server ids this session's grant names, comma-separated; it runs no other (unset: every server)")
	sandboxFlag := flag.String("sandbox", "", "the session's sandbox, one of agentkit's: open, loose, balanced, secure, paranoid (name@revision pins one: secure@v0.51), or none; kept for the session, its sub-agents at it or stricter")
	profileFlag := flag.String("profile", "", "the session's work-style profile: vanilla (the plain agent) or task-driver (tracked steps, sub-agents doing the churn); every profile has every tool (docs/sessions.md \"Profiles\"). Also DUN_PROFILE; else config.json's profile; else vanilla. Fixed for a session. "+
		"A sandbox's name here is read as --sandbox (deprecated: its flag before 2026-12-17)")
	outboxFlag := flag.String("outbox", "", "the outbox, on or off: on, a rule in the prompt: what publishes as the person (a message, a mail, a comment, a PR, a page) is proposed first (dunctl propose) and published only as approved; off, no such rule (docs/sessions.md \"The outbox\"). Also DUN_OUTBOX; else config.json's outbox; else off. Fixed for a session")
	planFlag := flag.String("plan", "", "start the session with this plan `file` (docs/plan-format.md): it is checked, every problem reported with its line, and becomes the session's plan; its result is written beside it (<name>.result.json, or DUN_PLAN_RESULT) when the session ends. With -p and no task, the task is to carry it out")
	conductFlag := flag.Bool("conduct", false, "conductor mode: every ready step goes to a sub-agent, the main session joins their reports and closes or reopens each step. Also DUN_CONDUCT=1; DUN_CONDUCT_MAX (1, clamped to DUN_AGENTS_MAX), DUN_SUB_CONTEXT (step|step+notes|step+notes+files)")
	var media mediaFlag
	flag.Var(&media, "media", "attach the image `file` (png, jpeg, gif, webp) to the task's first message; repeat for more: dun --media shot.png -p \"what is wrong here\"")
	// `dun completion [shell]` and its `dun __complete sessions`: after the
	// flags are defined (the script lists them), before any server, session
	// or LLM (completion.go).
	if len(os.Args) > 1 && (os.Args[1] == "completion" || os.Args[1] == "__complete") {
		os.Exit(completionCmd(os.Args[1:], flag.CommandLine, os.Stdout, os.Stderr))
	}
	flag.Parse()
	// The engine link first: dund dials it at once, and an error before
	// the session (a bad flag) must reach it as an event, not die on stderr.
	var link *engineLink
	if *prog {
		// Non-dumpable first, before the link and any tool: a tool of the
		// same uid could otherwise write dund's lines into /proc/<pid>/fd/1
		// (nodump_linux.go).
		if err := setNonDumpable(); err != nil {
			fmt.Fprintln(os.Stderr, "dun: engine: could not set non-dumpable:", err)
		}
		// The managed folder this engine runs from stays while it runs
		// (managedrun): the updater keeps a held one.
		if exe, err := os.Executable(); err == nil {
			defer managedrun.Hold(exe)()
		}
	}
	if *prog && *listen != "" {
		home := harness.DunHome()
		l, err := listenLink(*listen, func() bool { _, up := dundcli.Running(home); return up })
		if err != nil {
			fatal(err)
		}
		link = l
		linkExit = l.Close
		defer l.Close()
	}
	if *serve {
		fmt.Fprintln(os.Stderr, "--web-tui was removed: dun-acp serves sessions to a browser (docs/dun-acp.md)")
		os.Exit(2)
	}
	if *helpAll {
		writeUsage(os.Stderr, flag.CommandLine, helpWidth(), true)
		return
	}
	if err := noAutostart(&ragFlag, *noRag, "rag"); err != nil {
		fatal(err)
	}
	if lspFlag.set || *noLsp {
		fmt.Fprintln(os.Stderr, "dun: --lsp is ignored: "+enginecmd.LSPRemoved)
	}
	if len(media) > 0 {
		if *docker != "" {
			fatal(fmt.Errorf("--media does not work with --docker: the file is outside the container"))
		}
		if err := media.resolve(); err != nil {
			fatal(err)
		}
	}

	// The mode and the task, before anything reads *prog (the Docker re-exec,
	// the ship warning): -p from an old dund is the engine (cli.go).
	tty := stdinIsTTY()
	cl := cmdLine{stdin: os.Stdin, tty: tty, oldDund: oldDundSpawn(os.Args, os.Getenv, tty), afterDash: dashBeforeArgs(os.Args, flag.Args())}
	if stderrIsTTY() {
		cl.notice = os.Stderr
	}
	taskArgs := flag.Args()
	if *planFlag != "" && *headless && len(taskArgs) == 0 {
		taskArgs = []string{planTask} // -p --plan f: the task is the plan
	}
	if *planFlag != "" {
		if abs, err := filepath.Abs(*planFlag); err == nil {
			*planFlag = abs
		}
	}
	firstTask, answerMode, err := headlessTask(taskArgs, *headless, prog, cl)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dun:", err)
		os.Exit(2)
	}

	// Full Docker mode: when --docker is set and we are NOT already inside a
	// container, re-exec the ENTIRE process (agent + MCP servers) inside one.
	// This eliminates the split-brain where an MCP server writes on the host
	// but exec runs in a container. Inside the container, --docker is cleared so
	// exec runs natively.
	dockerImg := resolveDockerImage(*docker)
	if dockerImg != "" && os.Getenv("DUN_DOCKER") == "" {
		// Full Docker mode: re-exec the entire process (agent + MCP servers)
		// inside a container. This eliminates the split-brain where an MCP
		// server writes on the host but exec runs in a separate container.
		//
		// When dockerImg is the bundled image (dun:local), we build it from
		// the Dockerfile if it doesn't exist yet. Any other image cannot run
		// the host dun binary (it is not mounted, and is cgo), so it is
		// refused: /isolate docker image uses a custom image for exec only.
		if err := checkDockerFlag(dockerImg); err != nil {
			fmt.Fprintf(os.Stderr, "dun: --docker: %v\n", err)
			os.Exit(2)
		}
		if dockerImg == defaultDockerImage {
			dockerImg = "dun:local"
			if err := ensureDunImage(); err != nil {
				fmt.Fprintf(os.Stderr, "dun: --docker: %v\n", err)
				fmt.Fprintf(os.Stderr, "    Build it manually: tools/build-docker.sh\n")
				os.Exit(1)
			}
		}

		selfPath, err := os.Executable()
		if err != nil {
			selfPath = "dun"
		}
		absWorkspace, err := filepath.Abs(*ws)
		if err != nil {
			fatal(err)
		}
		args := []string{
			"run", "-i", "--rm",
			"-v", absWorkspace + ":/work", "-w", "/work",
			"-e", "DUN_DOCKER=1",
		}
		if *dockerNetwork {
			args = append(args, "--network", "host")
		} else {
			args = append(args, "--network", "none")
		}
		// Use the baked-in binary for our bundled image; for custom images,
		// the host binary may be inside the mounted workspace and would
		// resolve to a stale or wrong copy inside the container.
		if dockerImg == "dun:local" {
			// dun:local has ENTRYPOINT ["dun"], so just pass the args
			args = append(args, dockerImg)
		} else {
			dunInContainer := selfPath
			args = append(args, dockerImg, dunInContainer)
		}
		args = append(args, dockerReexecArgs()...)
		if answerMode && flag.NArg() == 0 {
			args = append(args, "--", firstTask) // read from stdin here; the container's stdin is spent
		}
		cmd := exec.CommandContext(context.Background(), "docker", args...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if link != nil {
			// Not adoptable (docs/engine-adoption.md): dund starts a
			// --docker engine over stdio, as before the link.
			fatal(fmt.Errorf("--listen does not work with --docker: dund runs a docker engine over stdio"))
		}
		if err := cmd.Run(); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				os.Exit(exitErr.ExitCode())
			}
			fatal(fmt.Errorf("docker run: %w", err))
		}
		os.Exit(cmd.ProcessState.ExitCode())
	}
	if len(media) > 0 && (*prog || firstTask == "" || *tuiFlag || *serve) {
		fatal(fmt.Errorf("--media attaches to a one-shot task: dun --media shot.png -p \"what is wrong here\""))
	}

	if *ver {
		fmt.Println("dun " + buildinfo.Version + buildinfo.Detail())
		for _, l := range versionBlock() {
			fmt.Println(l)
		}
		return
	}
	if *setup {
		if !haveTTY() {
			fmt.Fprint(os.Stderr, setupNoTTY)
			os.Exit(2)
		}
		if err := tui.RunSetupTUI(); err != nil {
			fatal(err)
		}
		return
	}
	// Every mode, not just the TUI: the engine is where a turn burns CPU, and
	// it is the process a TUI session would want to profile. Opt-in, loopback.
	startPprof()
	suggestEnabled = *suggest && !*noSuggest // the UI may ASK for next-message suggestions (off by default, Carl 2026-12-18)
	enginecmd.RephraseOn = *rephrase
	if !suggestEnabled {
		enginecmd.SuggestMode = "off"
	}
	// Every model role, resolved once (dunconfig/facets.go). The key: flag >
	// env > the key of the provider at the resolved URL.
	modelFlags = dunconfig.Overrides{
		dunconfig.FacetMain:  {URL: *url, Key: *key, Model: *model},
		dunconfig.FacetChild: {Provider: *childProvider, Model: *childModel, Effort: *childEffort},
	}
	tierFlags = dunconfig.TierFlags{
		Picks:   map[string]string{dunconfig.TierLow: *tierLow, dunconfig.TierMedium: *tierMedium, dunconfig.TierHigh: *tierHigh},
		Default: *defaultTier,
	}
	mainRole := fc.Resolve(dunconfig.FacetMain, modelFlags, os.Getenv)
	childRole := fc.Resolve(dunconfig.FacetChild, modelFlags, os.Getenv)
	if mainRole.Off != "" {
		fmt.Fprintln(os.Stderr, "dun: facets.main: "+mainRole.Off)
	}
	*url, *model = mainRole.URL, mainRole.Model
	effKey := mainRole.Key
	engineModel, engineURL, engineMainSource, engineKeySet = *model, *url, mainRole.Source, effKey != ""
	if p, ok := fc.ProviderAt(*url); ok {
		engineProvider = p.Name
	}
	// The session's effort, on the scale (USER 2026-12-01): the saved
	// /effort value, else facets.main's; a legacy level word in effort.json
	// is rewritten as its point on the session's tier (dun/tiers.go).
	// The child default's effort, off read as none, and where it came from
	// (the role table, harness/roles.go); a value that is no level is said
	// now (dun/tiers.go).
	migrateMainEffort(fc, mainRole, os.Stderr)
	el := resolveEfforts(mainRole, childRole, *childEffort, os.Stderr)
	mainEffort, childEffortLevel, childEffortSrc := el.main, el.child, el.childSrc
	if v, saved := harness.SavedEffort(); saved {
		mainEffort = ""
		enginecmd.EffortLevel = v
	} else if mainEffort != "" {
		enginecmd.EffortLevel = mainEffort
	}
	mainEffortSrc := "facets.main"
	if v := strings.TrimSpace(*effortFlag); v != "" {
		c, err := harness.CanonMainEffort(v)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dun: --effort: %v\n", err)
			os.Exit(2)
		}
		mainEffort, mainEffortSrc = c, "its spawner's call (--effort)"
		enginecmd.EffortLevel = c
	}
	// Dev self-update: if this is a source-stamped build and the tree changed,
	// rebuild in place and re-exec the fresh binary. Skipped for spawned children
	// (DUN_CHILD) and the --engine mode; no-op for released binaries (srcDir="").
	if !*prog {
		// Beside the start (selfupdate.go); a line about it on stderr, but
		// not under the TUI, whose screen it would tear.
		var say func(string)
		if !(*tuiFlag || firstTask == "") {
			say = func(s string) { fmt.Fprintln(os.Stderr, s) }
		}
		selfUpdate(say)
	}
	startClock.Begin("project registry")

	absWS, err := filepath.Abs(*ws)
	if err != nil {
		fatal(err)
	}
	// --no-dir: dun's own directory for such sessions, not this one
	// (dun/nodir.go). A worktree or Docker needs a project to isolate.
	if *noDir {
		if *worktree || *docker != "" {
			fatal(fmt.Errorf("--no-dir has no project to put in a worktree or a container"))
		}
		if absWS, err = harness.NoDirWorkspace(); err != nil {
			fatal(err)
		}
	}

	// Register the workspace as a project on first sight, importing what an
	// older dun left in its .dun/. Everything dun keeps about it lives in
	// $DUN_HOME/projects/<id>/, never in the repo. Not fatal: without it dun
	// still reads the repo's own config, it only cannot save anything.
	//
	// This must run BEFORE any session lookup: RootDir reads the registry to
	// key sessions by project id, and a directory that is not yet registered
	// would fall back to the old path-keyed layout.
	if !*noDir {
		if _, err := project.Ensure(absWS); err != nil {
			fmt.Fprintf(os.Stderr, "dun: %v\n", err)
		}
	}

	if *listSessions {
		// An alias of `dun sessions`; the id is still the first column.
		os.Exit(sessionsRun(sessionsOpts{ws: absWS, n: sessionsDefaultN}, os.Stdout, os.Stderr))
	}

	// Replay: drive the TUI from a recorded trace instead of an engine. No LLM,
	// no subprocess, the same events with the same gaps — which is what makes a
	// UI performance number reproducible instead of anecdotal.
	if *replay != "" {
		pacing := tui.ReplayPacing{Speed: *replaySpeed, Delay: *inputDelay, MaxGap: *maxGap}
		if err := tui.RunReplay(*replay, pacing, tui.TuiOpts{Workspace: absWS, Model: *model, Url: *url}); err != nil {
			fatal(err)
		}
		return
	}

	// TUI mode: a Bubble Tea client of `dun --engine` (through dund).
	//
	// The DEFAULT. `dun` on its own used to print a usage line and exit, which
	// made the interactive UI — the thing you want nine times out of ten — the
	// one mode you had to ask for. `dun -p "task"` runs headless: that is the
	// scripting path and scripts must not suddenly open a UI.
	if *tuiFlag || (firstTask == "" && !*prog) {
		if err := tui.RunTUI(tui.TuiOpts{Workspace: absWS, Model: *model, Url: *url, Key: effKey, Docker: resolveDockerImage(*docker), DockerNetwork: *dockerNetwork, Worktree: *worktree, Cont: *cont, Resume: *resume, DisableExit: *disableExit, Pick: *pick, Suggest: suggestEnabled, Rag: ragFlag.String(), Rephrase: *rephrase, Fresh: *fresh || *planFlag != "", NoDir: *noDir, NoTools: *noTools, Profile: tuiProfile(*profileFlag), Outbox: tuiOutbox(*outboxFlag), Sandbox: sandboxWanted(*sandboxFlag, *profileFlag), ItermTabs: *itermTabs, Flags: modelFlags,
			Plan: *planFlag, Conduct: *conductFlag}); err != nil {
			fatal(err)
		}
		return
	}

	// Main with no model of its own runs on its effort's tier's model
	// (USER 2026-12-01; dun/tiers.go). Here, after the TUI: the TUI's
	// engine resolves it in its own start, as `-p` through dund's does.
	clientModel, clientURL := *model, *url
	if r, ok := mainTierModel(fc, mainRole, enginecmd.EffortLevel); ok {
		mainRole = r
		*url, *model, effKey = r.URL, r.Model, r.Key
		engineModel, engineURL, engineMainSource, engineKeySet = *model, *url, r.Source, effKey != ""
		engineProvider = r.Provider
	}

	// A headless task with nothing to send to stops here, before servers,
	// worktrees or a session: /login cannot be typed here (nologin.go).
	if !*prog {
		if err := dunconfig.ProviderMissing(*url, *model); err != nil {
			fmt.Fprint(os.Stderr, headlessMissing(err))
			os.Exit(2)
		}
	}

	// -p through dund (headless_dund.go), the default; DUN_P_DUND=0: standalone.
	if !*prog && headlessDundWanted() {
		var set []string
		flag.Visit(func(f *flag.Flag) { set = append(set, f.Name) })
		if cut := headlessDundCut(set); cut != "" {
			if headlessDundAsked() {
				fmt.Fprintf(os.Stderr, "dun: DUN_P_DUND: not with %s yet; this run is standalone\n", cut)
			}
		} else {
			var raw []string // the engine's own flags set (--no-exec, --data, proto.ClientRunFlags), as given
			for _, n := range append([]string{"no-exec", "data"}, proto.ClientRunFlags...) {
				if flagGiven(n) {
					raw = append(raw, "--"+n+"="+flag.Lookup(n).Value.String())
				}
			}
			code, err := runHeadlessDund(dundRun{task: firstTask, images: protoImages(media.inputs()), answer: answerMode,
				noTools: *noTools, timeout: *timeout, grace: *timeoutGrace, raw: raw, key: *key,
				opts: tui.TuiOpts{Workspace: absWS, Model: clientModel, Url: clientURL, Suggest: suggestEnabled, Rag: ragFlag.String(), Rephrase: *rephrase,
					NoDir: *noDir, NoTools: *noTools, Profile: tuiProfile(*profileFlag), Outbox: tuiOutbox(*outboxFlag),
					Sandbox: sandboxWanted(*sandboxFlag, *profileFlag), Plan: *planFlag, Conduct: *conductFlag,
					Worktree: *worktree, Docker: resolveDockerImage(*docker), DockerNetwork: *dockerNetwork}})
			var fb errDundFallback
			if !errors.As(err, &fb) {
				os.Exit(code)
			}
			if fb.say || headlessDundAsked() {
				fmt.Fprintf(os.Stderr, "dun: not through dund: %s; this run is standalone\n", fb.why)
			}
		}
	}

	startClock.Begin("session file and profile")
	harness.WarmUp() // what Start reads late, asked now (node's version)
	// Session persistence, scoped by the workspace ROOT (~/.dun/sessions/<id>/).
	var sessionFile, sessionID string
	switch {
	case *resume != "":
		sessionID, sessionFile = *resume, harness.SessionFile(absWS, *resume)
	case *cont:
		if sessionID = harness.LatestSession(absWS); sessionID != "" {
			sessionFile = harness.SessionFile(absWS, sessionID)
		}
	}
	if sessionFile == "" {
		sessionFile, sessionID = harness.NewSessionFile(absWS)
	}
	// One engine writes a transcript: a standalone -p refuses a session an
	// engine runs on, and an engine one a -p runs on (harness.LockSession).
	if err := harness.LockSession(sessionFile, !*prog); errors.Is(err, harness.ErrSessionOpen) {
		fatal(fmt.Errorf("session %s is open in another engine (dund's, or another dun -p): wait for it to end, or start a new session without --continue or --resume", sessionID))
	} else if err != nil {
		fmt.Fprintln(os.Stderr, "dun: "+err.Error()+"; going on unlocked")
	}
	// Every command dun runs knows the session it runs in: dun session info
	// with no id reads it (sessioninfo.go).
	_ = os.Setenv("DUN_SESSION_ID", sessionID)
	// The work-style profile (harness/profiles.go): the session's meta
	// records it, fixed for the session.
	profWant, profAsked, perr := wantedProfile(*profileFlag)
	if perr != nil {
		fatal(perr)
	}
	sessionProfile, pnote, perr := harness.ProfileFor(absWS, sessionID, sessionFile, profWant, profAsked)
	if perr != nil {
		fatal(perr)
	} else if pnote != "" {
		fmt.Fprintln(os.Stderr, "dun: "+pnote)
	}
	// The outbox (harness/outbox.go): the session's meta records it,
	// fixed for the session.
	obWant, obAsked, oerr := wantedOutbox(*outboxFlag)
	if oerr != nil {
		fatal(oerr)
	}
	sessionOutbox, onote, oerr := harness.OutboxFor(absWS, sessionID, sessionFile, obWant, obAsked)
	if oerr != nil {
		fatal(oerr)
	} else if onote != "" {
		fmt.Fprintln(os.Stderr, "dun: "+onote)
	}
	// The plan gate (harness/plangate.go), an evaluated draft: off unless
	// DUN_PLAN_GATE names on or always.
	planGate, pgerr := plansvc.ParsePlanGate(os.Getenv("DUN_PLAN_GATE"))
	if pgerr != nil {
		fatal(fmt.Errorf("DUN_PLAN_GATE: %w", pgerr))
	}
	// The sandbox (harness/sandbox.go): --sandbox (or a --profile that
	// names one, deprecated), else the one the session's meta keeps.
	engineSandbox, err = harness.SandboxFor(absWS, sessionID, sandboxWanted(*sandboxFlag, *profileFlag))
	if err != nil {
		fatal(fmt.Errorf("--sandbox: %w", err))
	}
	// The engine names its session now, before the worktree, the
	// housekeeping, the servers and the provider's probes: dund's create
	// (and an editor's session/new behind it) returns at this event, and a
	// message sent meanwhile waits in the input stream for the first turn
	// (docs/decisions.md, "Startup: instant, and every phase timed"). The
	// phases that follow go to the clients as they run (proto.Phases).
	var em *emitter
	var in *inputStream
	var pr *headlessPrinter // `-p`'s printer of the engine's events (headless.go)
	if !*prog {
		// `-p`: the engine's loop in this process, its events to the
		// printer; no input but an ask's answer, which the printer reads.
		in = newInputStreamFrom(strings.NewReader(""))
		pr = newHeadlessPrinter(answerMode, in.answer)
		em = &emitter{sink: pr.see, halts: true}
		em.setSession(sessionID)
		enginecmd.RephraseOn = false // a -p task is sent as given
	} else {
		em = &emitter{}
		in = newInputStream()
		if link != nil {
			em.w = link
			in = newInputStreamFrom(link.in)
			link.setSession(sessionID)
		}
		em.setSession(sessionID)
		em.emit(&proto.Session{ID: sessionID})
		startClock.OnPhase(phaseEvents(startClock, proto.PhasesStartup, em.emit))
	}
	// No per-session raglit home. It used to be an os.MkdirTemp deleted on exit,
	// which re-embedded the whole workspace every session and discarded it —
	// and made a durable index impossible by construction. raglit now resolves
	// its own home and namespaces this workspace by PROJECT (see
	// harness.DefaultServers), so the index outlives the session and several
	// sessions share one.

	// Resolve extra mounts: local paths that must be accessible from both
	// the worktree (symlink) and the Docker container (volume mount).
	// Loaded from dun.json / dun.local.json and auto-discovered from go.mod.
	mounts := mcpserver.LoadMounts(absWS, absWS)
	startClock.Begin("worktree")

	// Isolation tier 1: a git worktree (with --worktree). The agent's file
	// changes land here on a fresh branch, not on the checked-out branch.
	// Mounts are symlinked into the worktree parent so replace directives resolve.
	// When resuming, try to reuse the previous session's worktree so file edits
	// are preserved across sessions.
	effWS := absWS
	var wt *harness.Worktree
	if *worktree {
		var w *harness.Worktree
		var isRepo bool
		var werr error
		if sessionID != "" {
			// Resuming — try to reuse the old worktree
			meta := harness.LoadSessionMeta(absWS, sessionID)
			w, isRepo, werr = harness.ReuseWorktree(absWS, meta.WorktreePath, meta.Branch, mounts)
		}
		if w == nil {
			w, isRepo, werr = harness.NewWorktree(absWS, mounts)
		}
		if werr != nil {
			fatal(werr)
		}
		wt, effWS = w, w.Path
		// Written NOW, not on the way out. This used to be a deferred call in
		// main, so it only ran on a clean exit — which is the one path that does
		// not happen when the TUI kills its engine or you ctrl+C. Measured: 57
		// sessions on this machine, 0 metadata files, so --resume could never
		// reuse a worktree and nothing could tell which tree belonged to what.
		// There is nothing to learn by waiting: the path and branch are known
		// the moment the worktree exists.
		if sessionID != "" {
			meta := harness.LoadSessionMeta(absWS, sessionID) // keeps what else it records
			meta.WorktreePath, meta.Branch = wt.Path, wt.Branch
			_ = harness.SaveSessionMeta(absWS, sessionID, meta)
		}
		if !isRepo && !*prog {
			fmt.Fprintf(os.Stderr, "dun: %s is not a git repo — working in place (no isolation)\n", absWS)
		}
	} else {
		// Without --worktree: a pass-through worktree on the checked-out
		// directory, so branch and status are known.
		wt, _ = harness.WorktreeInPlace(absWS)
	}

	// Housekeeping, once the live worktree is known so it is never a candidate:
	// remove session trees that hold nothing, drop registrations whose directory
	// is gone, and bound the session history. Anything holding work is reported,
	// never removed — a branch with unpushed commits may exist nowhere else.
	//
	// In the background (Carl 2026-12-11, "dun starting should be INSTANT"):
	// nothing a session needs to start waits on it, and it is repository
	// commands and dund requests (20-60ms measured here, more with many
	// sessions or trees). A headless run that ends first leaves the rest to
	// the next start.
	startClock.Begin("repository root")
	if repoRoot := harness.RepoRoot(absWS); repoRoot != "" {
		go func() {
			defer startClock.Span("housekeeping")()
			live := ""
			if wt != nil {
				live = wt.Path
			}
			res := harness.PruneWorktrees(repoRoot, live)
			gone := harness.PruneSessions(absWS, repoRoot, sessionID)
			// A pruned session's folded history leaves dund's sessions index; its
			// span files stay, as its other archives do (dun.pruneTranscript).
			if link := sessionRag(); link != nil {
				// Closed sessions' folded history is kept 30 days (/discard).
				harness.PruneClosedFolds(link, absWS, time.Now(), mcpserver.SessionKeepDays(absWS))
				for _, id := range gone {
					if err := harness.ForgetSessionFolds(link, absWS, id); err != nil {
						fmt.Fprintf(os.Stderr, "dun: session %s: folded history not yet removed from dund: %v\n", id, err)
					}
				}
			}
			if !*prog {
				reportHousekeeping(res, gone)
			}
		}()
	}

	startClock.Begin("setup")
	// Isolation tier 2: exec runs in a Docker container (--docker IMAGE), or host.
	// --docker=true resolves to the default image (ubuntu:24.04).
	dockerImage := resolveDockerImage(*docker)
	var backend harness.ExecBackend
	if dockerImage != "" {
		backend = harness.DockerExec{Dir: effWS, Image: dockerImage, Network: *dockerNetwork, ExtraMounts: mounts, TmpDir: harness.MkIsoTmp(sessionFile)}
	} else {
		// Persistent shell: exports survive between exec calls, while the
		// working directory resets to the project root each time.
		backend = &harness.HostShell{Dir: effWS}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// --timeout bounds a TURN when the engine is interactive, and the WHOLE RUN
	// when it is one-shot.
	//
	// It used to bound the run either way, which quietly made the session
	// unrecoverable at the 30-minute mark: the running turn died with "context
	// deadline exceeded", every following turn failed instantly on the same dead
	// context, and the reader loop's ctx.Done() case exited the engine — so the
	// TUI's "send a message to retry" was advice that could not work. A wall
	// clock on a session a human is sitting in front of was the wrong thing to
	// measure; a turn that has hung is the thing worth cutting off.
	// Either way the budget is a pausable clock, not a context deadline: time a
	// human spends answering ask_user is not dun working, and must not be
	// charged to dun's budget (see turnclock.go).
	turnGrace = *timeoutGrace
	if *prog && os.Getenv(proto.ClientRunEnv) == "1" {
		// A `dun -p` run through dund (headless_dund.go): --timeout is the
		// run's, as a standalone one-shot's, on a clock every turn of this
		// engine shares (runClock): an ask pauses it, the grace follows.
		go refreshRegistry(ctx)
		runClock = newTurnClock(ctx, *timeout, graceFor(*timeout))
		curClock.Store(runClock)
		defer runClock.Stop()
	} else if *prog {
		go refreshRegistry(ctx) // for the next start
		turnTimeout = *timeout
	} else {
		run := newTurnClock(ctx, *timeout, graceFor(*timeout))
		curClock.Store(run)
		ctx = run.ctx
		defer run.Stop()
	}
	// The Shaper's compaction must not burn the turn's budget clock (dun
	// package, wired from here because the clock is a cmd/dun concern). In
	// one-shot mode curClock is the run's clock and pauseClock is still the
	// right thing to wrap the fold with; in interactive mode it's the running
	// turn's clock.
	harness.CompactionPause = pauseClock

	// started holds the Harness once harness.Start returns, for the callbacks that
	// are installed on cfg before it exists. atomic because the breakdown
	// measurement runs on its own goroutine.
	var started atomic.Value
	// The data policy (internal/datapolicy): zero retention, unless the
	// person confirmed this model without it (--data off, set by dund on
	// that pick). The main client carries it; every other client this
	// engine builds (tiers, sub-agents on other models, side calls) asks
	// for zero retention, always.
	dataPolicy, err := datapolicy.Resolve(*dataFlag)
	if err != nil {
		fatal(fmt.Errorf("--data: %w", err))
	}
	mainProv, _ := fc.ProviderAt(*url)
	if mainProv.URL == "" {
		mainProv.URL = *url
	}
	// A blessed model that cannot honour ZDR runs without it, unasked, as
	// a confirmed pick does: the settings event says off (the weight
	// icon's dot), and no field goes to its gateway.
	dataPolicy = datapolicy.Under(mainProv, *model, dataPolicy)
	engineData = dataPolicy
	client := llm.NewClient(datapolicy.RouteURL(mainProv, *url, dataPolicy), effKey, *model)
	tuneClient(fc, client, *url) // its /effort dialect and retries; the env wins, below
	datapolicy.Client(client, mainProv, dataPolicy)
	tagSession(fc, client, *url, sessionID)
	capsClient = client // /model and /model probe (capscmd.go)
	// Logged out, or no model chosen: a stand-in that refuses every call with
	// what to do, so the engine still starts (a client can /login through it)
	// and nothing is contacted.
	// Money and limits: every response from this client and from every client
	// the per-model cache builds reports into one meter, so the session's spend
	// covers the turn, its side calls and its sub-agents. See dun/spend.go.
	spend := spendmeter.NewMeter()
	// Every response with a cost is also a line in the machine's spend ledger
	// ($DUN_HOME/spend, dun/ledger.go), billed to the provider, a fingerprint
	// of the key (never the key) and the model.
	ledger := spendmeter.NewLedger(harness.DefaultLedgerDir())
	spend.SetLedger(ledger, spendmeter.KeyFingerprint(effKey))
	// Its lines name the session, so the next engine on it seeds the
	// session's money from them (tally.go).
	spend.SetSession(sessionID)
	tally.spend = spend
	// The per-model budget stop (spend.go): when a model's spend reaches the
	// budget set in /context config, the run is stopped and the budget
	// reported as the reason, the way the turn budget's marks do below.
	stopBudgets := &budgetStop{}
	usageFor := func(u, k, model, role string) func(llm.Usage) {
		noteAs := spend.NoteAs(spendmeter.Source{Provider: providerLabel(fc, u), Key: spendmeter.KeyFingerprint(k), Model: model, Role: role})
		note := func(u llm.Usage) {
			noteAs(u)
			// A budget set before the meter knew its currency goes on it
			// now, so the first cost already counts against it.
			if h, ok := started.Load().(*harness.Harness); ok {
				h.ApplyPendingModelBudget()
			}
		}
		return gateUsage(note, stopBudgets, spend, model,
			func(why string) {
				if em != nil {
					em.emit(&proto.Notification{Kind: "budget", Text: why})
				} else {
					fmt.Fprintf(os.Stderr, "\ndun: %s\n", why)
				}
			},
			func(why string) {
				if h, ok := started.Load().(*harness.Harness); ok {
					h.Interrupt(why)
				}
			})
	}
	client.OnUsage = usageFor(*url, effKey, *model, spendmeter.RoleMain)
	var runner agent.LLMRunner = client
	policyClients := clientCachePolicy(fc, *url, effKey, func(c *llm.Client, u string) { tuneClient(fc, c, u); tagSession(fc, c, u, sessionID) },
		func(u, k, model string) func(llm.Usage) { return usageFor(u, k, model, spendmeter.RoleModel) })
	childClients := func(provider, model string) (harness.ChildClient, error) {
		return policyClients(provider, model, dataPolicy)
	}
	if why := dunconfig.ProviderMissing(*url, *model); why != nil {
		runner = noProvider{why}
		childClients = func(string, string) (harness.ChildClient, error) { return harness.ChildClient{}, why }
		policyClients = func(string, string, llm.DataPolicy) (harness.ChildClient, error) { return harness.ChildClient{}, why }
	}
	var providerNames []string
	for _, p := range fc.ProviderList() {
		providerNames = append(providerNames, p.Name)
	}
	// The model tiers and the side calls' (dun/tiers.go), their warnings
	// said now, as facets.main's is.
	tiers, sideTiers := startTiers(fc, absWS, *noDir, os.Stderr)
	engineTiers = tiers
	deadlineStart := time.Now()
	deadlineSpec := *deadlineFlag
	if deadlineSpec == "" {
		deadlineSpec = os.Getenv("DUN_DEADLINE")
	}
	deadline, err := harness.ParseDeadline(deadlineSpec, deadlineStart)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dun: --deadline: %v\n", err)
		os.Exit(2)
	}
	cfg := harness.Config{
		// The context window set for this model is filed under it, and an
		// OpenAI-compatible model list is asked with it (dun/window.go).
		Endpoint: harness.Endpoint{URL: *url, Key: effKey, Model: *model},
		// What the harness tool and dun session info say (dun/harnessinfo.go).
		Version: buildinfo.Version, Provider: engineProvider,
		// The work-style profile, fixed for the session (harness/profiles.go).
		Profile: sessionProfile,
		// The outbox, fixed for the session (harness/outbox.go).
		Outbox:    sessionOutbox,
		PlanGate:  planGate, // harness/plangate.go
		Workspace: effWS,
		Client:    runner,
		// Sub-agents may run on a different model than their parent, and only
		// cmd/dun knows the endpoint and the key — hence a factory rather than a
		// second client. Cached per model so N children on one model share one
		// client, and therefore one retry policy and one rate limit.
		ClientFor:       childClients,
		ClientForPolicy: policyClients,
		DataPolicy:      datapolicy.Default, // the clients it builds; Client carries dataPolicy
		Sandbox:         engineSandbox,
		HonoursData:     honoursData(fc, mainProv),
		PriceOf:         priceOf(fc, mainProv, dunconfig.LoadPrices()),
		Providers:       providerNames,
		Spend:           spend,
		// Each round's tokens, time and cost, for the turn's stats and what a
		// tool server costs (dun/roundstats.go).
		StatsLedger:       harness.NewStatsLedger(harness.DefaultStatsDir()),
		ChildModel:        childRole.Model,
		ChildProvider:     childRole.Provider,
		ChildEffort:       childEffortLevel,
		ChildEffortSource: childEffortSrc,
		ChildSource:       childRole.Source,
		MainSource:        mainRole.Source,
		Tiers:             harnessTiers(tiers),
		DefaultTier:       tiers.Default,
		SideCallTiers:     sideTiers,
		SideCallSources:   sideCallSources(fc),
		Effort:            mainEffort,
		EffortSource:      mainEffortSrc,
		WearSkills:        splitList(*skillFlag),
		Exec:              backend,
		Worktree:          wt,
		CommitCfg:         mcpserver.LoadCommit(absWS),
		Files:             filesConfig(absWS, *noDir),
		NoDir:             *noDir,
		NoTools:           *noTools,
		NoExec:            *noExec,
		NonInteractive:    *nonInteractive && *prog,
		AsksInTurn:        *prog && os.Getenv(proto.ClientRunEnv) == "1", // a `dun -p` run through dund (headless_dund.go)
		NoSpawn:           *noSpawn,
		MCPServers:        grant.Servers(*mcpServers, flagGiven("mcp-servers")),
		Worker:            *workerFlag && *prog,
		TurnLimit:         *turnLimit,
		Deadline:          deadline,
		DeadlineStart:     deadlineStart,
		AsideEscalate:     time.Duration(intFlagOff("aside-escalate-ms", *asideEscalateMS)) * time.Millisecond,
		SettleDelay:       settleDelayFlag(*settleDelay),
		// A template that refuses a user message after tool results.
		FoldUserIntoToolResult: foldUserIntoToolResult(fc, *url),
		// title_for_user in the tools' schemas (harness/titleforuser.go).
		NoTitleForUser: noTitleForUser(fc, *url, os.Getenv("DUN_TITLE_FOR_USER")),
		SessionFile:    sessionFile,
		// The memory-trigger nudge (harness/nudges.go): DUN_MEMORY_TRIGGERS=1,
		// else config.json's nudges, runs the memory fork on its own when a
		// turn's words call for it. Off by default: model calls start only
		// from allowed triggers (user message, dun message, MCP out-of-band).
		DisableMemoryTriggers: !harness.MemoryTriggersOn(fc.Nudges),
		Nudges:                fc.Nudges,
		// config.json as it is now: the nudges (and memory-trigger) apply
		// mid-session, and dund restarts no engine for them
		// (dunconfig.LiveKeys, docs/nudges.md "Config").
		Live: dunconfig.NewLive(dunconfig.ConfigPath(), fc),
		// The workspace's own checkout, not the worktree: /rag auto is a fact
		// about this machine and this project, and must outlive the throwaway
		// worktree this session works in.
		ConfigDir:         absWS,
		AutostartOverride: autostartOverrides(ragFlag),
		// Stored so /isolate can rehoist with the right
		// image and mounts without the TUI knowing about them.
		DockerImage:   resolveDockerImage(*docker),
		DockerNetwork: *dockerNetwork,
		ExtraMounts:   mounts,
		Vision:        visionConfig(fc.Resolve(dunconfig.FacetVision, modelFlags, os.Getenv), *url, *model, func(u, k, m string) func(llm.Usage) { return usageFor(u, k, m, spendmeter.RoleVision) }),
	}
	// An OAuth server's login opens a browser on this machine too — unless
	// DUN_NO_BROWSER is set (a headless box, a test). The URL is shown to
	// the person either way.
	if os.Getenv("DUN_NO_BROWSER") == "" {
		cfg.OpenBrowser = openurl.Open
	}
	// The stats file the next engine on this session seeds from (tally.go).
	// The session's spend after each round, for a client that shows the cost
	// as it grows (the ACP bridge's usage_update); the turn's end sends it
	// again with the usage event.
	cfg.OnRound = func(u agent.TokenUsage) {
		tally.save(lastUsage.total(u))
		if h, _ := started.Load().(*harness.Harness); *prog && em != nil && h != nil {
			em.emit(spendProto(h.Spend(), time.Now()))
		}
	}
	// Memory notes are indexed and recalled through dund's retrieval, dialed
	// on its socket per call: under dund or standalone alike, and with dund
	// down from the note files (dun/memrecall.go). DUN_MEMORY=0: no memory
	// tool and no recall.
	if link := sessionRag(); link != nil {
		cfg.Rag = link
	}
	// The workspace's code and docs are indexed and searched through dund
	// too (dun/codesearch.go). DUN_CODE_SEARCH=0: not (the Harbor adapter's
	// default); DUN_MEMORY=0 turns it off with memory.
	cfg.NoCodeSearch = os.Getenv("DUN_CODE_SEARCH") == "0"
	// The user's rules files are read in every session (dun/rules.go).
	// DUN_USER_RULES=0: not (the Harbor adapter's default).
	cfg.NoUserRules = os.Getenv("DUN_USER_RULES") == "0"
	// The workspace's rules files likewise: DUN_WORKSPACE_RULES=0, not.
	cfg.NoWorkspaceRules = os.Getenv("DUN_WORKSPACE_RULES") == "0" || strings.EqualFold(*workspaceRules, "off")
	cfg.StepOf = strings.TrimSpace(*stepOf)       // a step's child (harness stepchild.go)
	cfg.StepFiles = splitList(*stepFiles)         // its bash writes into the plan's files: (harness stepwatch.go)
	cfg.Subject = strings.TrimSpace(*subjectFlag) // a discussion's or an artifact chat's (harness subject.go)
	if f := strings.TrimSpace(*briefFile); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dun: --brief-file: %v\n", err)
			os.Exit(2)
		}
		cfg.Brief = string(b)
	}
	// dun's plan auto-advance: on, DUN_PLAN_ADVANCE=0 off (docs/sessions.md).
	cfg.NoPlanAdvance = harness.PlanAdvanceOff(os.Getenv("DUN_PLAN_ADVANCE"))
	// Skill extraction (dun/skillextract.go): the skills section of
	// dun.json, DUN_SKILL_EXTRACT over it; off by default.
	cfg.SkillExtract = skillExtract(absWS)
	// Conductor mode and the step sub-agents' context (dun/conduct.go):
	// checked here, so a refused setting stops the run before a session.
	cfg.Conduct = *conductFlag
	if v := os.Getenv("DUN_CONDUCT_MAX"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.ConductMax = n
		} else {
			fatal(fmt.Errorf("DUN_CONDUCT_MAX %q: a whole number of at least 1", v))
		}
	}
	if iso, err := harness.ConductSettings(cfg.ConductMax, os.Getenv("DUN_CONDUCT_ISOLATION")); err != nil {
		fatal(err)
	} else {
		cfg.ConductIso = iso
	}
	if sc, err := harness.ParseSubContext(os.Getenv("DUN_SUB_CONTEXT")); err != nil {
		fatal(err)
	} else {
		cfg.SubContext = sc
	}
	// The answer-formatting prompt (bubbleteandmd's directive forms) is in
	// every session shown to a person. DUN_FORMAT_PROMPT=0: not. A headless
	// task (no --engine) prints the reply as raw text, so the forms are left out.
	cfg.NoFormatPrompt = os.Getenv("DUN_FORMAT_PROMPT") == "0" || !*prog
	var peers *peerLink
	if *prog {
		em.fs = newEditorFS(em.emit)
		cfg.EditorFS = em.fs.call // an ACP editor's fs (harness/editorfs.go)
	}
	// The engine's events, for --engine's clients and -p's printer alike.
	em.turn = newTurnTracker(em, func() *harness.Harness { h, _ := started.Load().(*harness.Harness); return h })
	cfg.OnNetWait = em.turn.netWaitChanged
	// Under dund, the model can see and message the other live sessions
	// (peers.go); standalone, the tools are absent.
	if *prog && underDund() {
		peers = newPeerLink(em)
		// Its replies are read from now on: a server's start in
		// harness.Start waits on one (inputStream.replyFn).
		in.setReplyFn(peers.replyLine)
		if link != nil {
			// Requests open across a dund restart go again to the next
			// dund; the hello says how many gateway grants are held.
			peers.link = link
			link.setHooks(peers.resend, peers.sharedCount)
		}
		if !cfg.Worker {
			cfg.Peers = peers
			cfg.Loops = peers
		}
		cfg.OAuthBroker = peers.oauth // dund holds the OAuth tokens
		cfg.Gateway = peers           // and the shared MCP servers' connections
	}
	cfg.OnToken = func(s string) { em.emit(&proto.Token{Text: s}) }
	cfg.OnReasoning = func(s string) { em.emit(&proto.Reasoning{Text: s}) }
	cfg.OnRequest = func(r harness.RequestStat) { em.emit(requestEvent(tally.reqs, r)) }
	// An autostart server that came up (or did not) after the session
	// was ready. Before Start returns there is no harness to describe;
	// the ready event that follows carries the server list instead.
	cfg.OnServerStarted = func(id string, err error) {
		h, _ := started.Load().(*harness.Harness)
		if h == nil {
			return
		}
		msg := id + ": " + runningSummary(h, id)
		var miss *mcpserver.MissingError
		switch {
		case errors.As(err, &miss): // a setup step, said quietly
			msg = id + " off: " + textfmt.OneLine(err.Error())
		case err != nil:
			msg = id + ": did not start — " + textfmt.OneLine(err.Error())
		}
		em.emit(&proto.ServerEvent{ID: id, Action: "start", Message: msg,
			Servers: enginecmd.ServersProto(h.Servers()), Tools: h.ToolNames(), Background: true})
		em.emit(catalogEvent(h))
		em.emit(commandsEvent(h))
	}
	// A line in a server's activity log (dun/serverlog.go): the server
	// list again, so a client shows a start while it is in flight. A
	// start writes many lines at once (its stderr): one event per
	// activityEvery at most.
	var actMu sync.Mutex
	actDue := false
	cfg.OnServerActivity = func(string) {
		actMu.Lock()
		defer actMu.Unlock()
		if actDue {
			return
		}
		actDue = true
		time.AfterFunc(activityEvery, func() {
			actMu.Lock()
			actDue = false
			actMu.Unlock()
			if h, _ := started.Load().(*harness.Harness); h != nil {
				em.emit(&proto.ServerEvent{Action: "activity", Servers: enginecmd.ServersProto(h.Servers()),
					Tools: h.ToolNames(), Background: true})
			}
		})
	}
	// The task plan changed (dun/plan.go): a screen reads it again.
	cfg.OnPlan = func() {
		if h, _ := started.Load().(*harness.Harness); h != nil {
			em.emit(planEvent(h, ""))
		}
	}
	// The session's mode changed (harness/mode.go): the settings say it.
	cfg.OnMode = func(string) { em.emit(settingsEvent()) }
	// The window, learned after ready: the settings carry it (Context.Max).
	cfg.OnWindow = func() { em.emit(settingsEvent()) }
	// The stop conditions or their run changed (dun/until.go).
	cfg.OnUntil = func() {
		if h, _ := started.Load().(*harness.Harness); h != nil {
			em.emit(untilEvent(h))
		}
	}
	// an effort change and an auto-advance (dun/advance.go).
	cfg.OnEffort = func(n harness.EffortNote) {
		em.emit(&proto.Effort{Level: n.Level, Asked: n.Asked, Source: n.Source, Step: n.Step})
	}
	cfg.OnPlanAdvance = func(n harness.PlanAdvanceNote) {
		em.emit(&proto.PlanAdvance{Step: n.Step, Recommend: n.Recommend, Text: n.Text})
	}
	cfg.OnPlanStep = func(n harness.PlanStepNote) { em.emit(planStepEvent(n)) }
	cfg.OnPlanNote = func(msg string) {
		if h, _ := started.Load().(*harness.Harness); h != nil {
			ev := planEvent(h, "")
			ev.Note = msg
			em.emit(ev)
		}
	}
	// An install hint, once (dun/setupstate.go), and a tool fetch's
	// "fetching …" and its outcome (mcpserver.EnsureCommand): said as
	// quiet lines, in order. Each is said once, so a Harness not yet
	// stored is waited for.
	setupLines := make(chan [2]string, 32)
	go func() {
		for l := range setupLines {
			for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
				if h, _ := started.Load().(*harness.Harness); h != nil {
					em.emit(&proto.ServerEvent{ID: l[0], Action: "setup", Message: l[1],
						Servers: enginecmd.ServersProto(h.Servers()), Tools: h.ToolNames(), Background: true})
					break
				}
			}
		}
	}()
	cfg.OnServerSetup = func(id, msg string) {
		select {
		case setupLines <- [2]string{id, msg}:
		default: // a stuck emitter drops a hint rather than a server start
		}
	}
	cfg.OnNotify = func(text string) { em.emit(&proto.Notification{Text: text, Agent: harness.NoticeAgent(text)}) }
	// A call's dispatch: its write sent it pending, so tool_started says it
	// runs. A call an earlier engine wrote and this one runs again
	// (Replay): its write's event went then, so the call is sent, running,
	// with no record seq.
	cfg.OnToolStart = func(c harness.ToolStart) {
		if c.Again {
			em.emit(&proto.ToolCall{CallID: c.CallID, Tool: c.Tool, Args: c.Args, Agent: c.Agent, TitleForUser: c.TitleForUser})
			return
		}
		em.emit(&proto.ToolStarted{CallID: c.CallID})
	}
	// An entry's event, from its write (recorded.go): a tool call and
	// result, a reply, a user entry's delivered, with its record seq.
	cfg.OnRecorded = em.emitRecorded
	// A model-only note (the turn-end check, a repair): the chip the TUI
	// draws for it live, as the replay's history item draws it. The ACP
	// bridge drops notification kinds it does not know, so the note stays
	// out of an ACP client's transcript.
	cfg.OnMetaNote = func(tag, text string) { em.emit(&proto.Notification{Kind: "meta", Tag: tag, Text: text}) }
	cfg.OnDelivered = func(harness.Delivery) { // each message's delivered went from its write (emitRecorded)
		if h, _ := started.Load().(*harness.Harness); h != nil {
			em.emit(&proto.Queued{Count: h.Queued()})
		}
	}
	cfg.OnLogin = func(server, url string) {
		em.emit(&proto.McpLogin{Server: server, URL: url, Phase: proto.LoginStarted})
	}
	cfg.OnLoginEnd = func(server string, err error) { em.emit(proto.LoginEnd(server, err)) }
	// A memory trigger reports like /remember does, so the UI shows it the
	// same way.
	cfg.OnMemoryTrigger = func(msg string) {
		em.emit(&proto.ControlEvent{ID: "remember", Action: "trigger", Message: msg})
	}
	cfg.OnRules = func(msg string) { em.emit(&proto.ControlEvent{ID: "rules", Action: "offer", Message: msg}) }
	// The whole list every time, not a delta: it is a handful of rows, and a
	// UI that has to reconstruct state from deltas gets it wrong the first
	// time an event is dropped.
	cfg.OnJobs = func(js []harness.JobInfo, quiet bool) { em.emit(&proto.Jobs{Jobs: jobsProto(js), Quiet: quiet}) }
	// started is filled in once harness.Start returns. The breakdown callback is
	// installed BEFORE the Harness exists and fires after it does, and the
	// window division it wants to carry can only come from the Harness — so
	// the reference is late-bound rather than captured. Nil-checked because
	// an estimate can land before the assignment on a slow start.
	cfg.OnSystemBreakdown = func(bd harness.SystemBreakdown) {
		ev := &proto.ContextCost{SystemCost: systemCost(bd, bd.Total)}
		if hp, _ := started.Load().(*harness.Harness); hp != nil {
			w := windowOf(hp.Window())
			ev.Window = &w
		}
		em.emit(ev)
	}
	cfg.OnDocs = func(n harness.DocsNote) {
		em.emit(&proto.Notification{Kind: "docs", Found: n.Found, Surfaced: n.Surfaced, Docs: docsProto(n.Docs),
			Bytes: n.Bytes, Tokens: n.Tokens, LatencyMS: n.LatMS})
	}
	cfg.OnRetry = func(n harness.RetryNote) { em.emit(retryEvent(n)) }
	// A media limit applied to a read (harness/mediapolicy.go): a quiet line.
	cfg.OnMediaNote = func(msg string) { em.emit(&proto.Notification{Kind: "media", Text: msg}) }
	// A skill worn or taken off (harness/skillwear.go): a line, and
	// the catalog again, whose skills say which are worn.
	cfg.OnSkillNote = func(msg string) {
		em.emit(&proto.Notification{Kind: "skill", Text: msg})
		if h, _ := started.Load().(*harness.Harness); h != nil {
			em.emit(catalogEvent(h))
		}
	}
	// The count, the citation and what REPLACED the span — never the removed
	// content itself: re-rendering the churn a recap just took out would
	// defeat the point of it. Recap no longer asks first, so this event is
	// the only place a human learns it happened; it carries enough to judge
	// the rewrite after the fact.
	cfg.OnRecap = func(n harness.RecapNote) {
		em.emit(&proto.Recap{Entries: n.Entries, Chars: n.Chars, Note: n.Note, Detail: n.Detail})
	}
	cfg.OnCompaction = func(n harness.CompactionNote) {
		em.emit(&proto.Compaction{Text: n.String(), Subsumed: n.Subsumed,
			TokensBefore: n.TokensBefore, TokensAfter: n.TokensAfter,
			Turn: n.Turn, SinceLastSecs: n.SinceLastSecs, Cause: n.Cause})
	}
	// Each cue or notice the registry knows of, as it is given: what an
	// eval run received, counted from the stream (harness/nudges.go).
	cfg.OnNudge = func(name string) { em.emit(&proto.Nudge{Name: name}) }
	cfg.OnCompacting = func(n harness.CompactingNote) {
		ev := &proto.Compacting{Phase: proto.CompactingStart}
		if n.Done {
			ev.Phase, ev.Error = proto.CompactingEnd, n.Err
		}
		em.emit(ev)
	}
	ask := engineAsk(em, in)
	// --non-interactive: nobody answers, so no ask_user (a nil Ask offers none).
	if !cfg.NonInteractive {
		cfg.Ask = ask
	}

	if !*prog {
		if answerMode {
			cfg.SystemNote = answerSystem // the answer after a delimiter line (answer.go)
		}
		fmt.Fprintf(os.Stderr, "dun: spawning tool servers for %s …\n", absWS)
	}

	dropKeyEnv(fc, effKey)
	// A configured tier whose spawns now take the tier's built-in effort
	// (fast lowest, think high) where they inherited /effort: said once, now.
	for _, n := range (harness.RoleResolver{Cfg: cfg}).TierDefaultNotes() {
		fmt.Fprintln(os.Stderr, "dun: "+n)
	}

	cfg.StartClock = startClock
	if em != nil {
		// A turn's phases before its first model request, as they run.
		cfg.OnTurnPhase = func(t *proto.Timing, done bool) {
			em.emit(&proto.Phases{Scope: proto.PhasesTurn, Running: t.Running, ElapsedMS: t.TotalMS, Done: done, Timing: t})
		}
	}
	h, err := harness.Start(ctx, cfg)
	if h != nil {
		started.Store(h)
		enginecmd.EngineHarness.Store(h)
		if em != nil {
			em.turn.netWaitChanged() // a wait resumed in Start, before h was known
		}
		// The budget's two marks (turnclock.go): tell the model, then cut.
		budgetHooks.Store(&budgetMarks{
			spent: func(budget, grace time.Duration) {
				h.NoteBudget(budget, grace)
				msg := fmt.Sprintf("turn budget %s spent — the model is told to wrap up; cut in %s",
					textfmt.ShortDur(budget), textfmt.ShortDur(grace))
				if em != nil {
					em.emit(&proto.Notification{Kind: "budget", Text: msg})
				} else {
					fmt.Fprintf(os.Stderr, "\ndun: %s\n", msg)
				}
			},
			cut: h.NoteBudgetCut,
		})
	}
	if err != nil {
		if em != nil {
			// Fatal: there is no session yet, so "send a message to retry" would
			// be advice with nothing to send it to.
			em.emit(&proto.Error{Error: err.Error(), Fatal: true})
		}
		fatal(err)
	}
	defer h.Close()
	startClock.Begin("session history and totals")

	// --plan: the session's plan, before the first turn (import.go).
	if *planFlag != "" {
		if err := importStartPlan(h, *planFlag); err != nil {
			if em != nil {
				em.emit(&proto.Error{Error: err.Error(), Fatal: true})
			}
			h.Close()
			fatal(err)
		}
	}

	// The session's totals so far, from the engines before this one: before
	// the first request, so the first usage and request events carry them
	// (tally.go). Saved after every round from here on (cfg.OnRound).
	seeded := seedTally(&tally, &lastUsage, statsPath(sessionFile), ledger.SessionEntries(sessionID), h.RoundUsages())
	// The seeded meter knows the session's currency now: the model's budget
	// (/context config --budget) goes on it before the first request, so a
	// session resumed over its budget is refused at once, not after one
	// more paid request.
	h.ApplyPendingModelBudget()
	if seeded != seedNone {
		fmt.Fprintf(os.Stderr, "dun: session totals continue (from the %s)\n", seeded)
	}

	if *prog {
		// Replay the loaded conversation so a resuming client rebuilds scrollback
		// (the model already holds it as context; this is pure display).
		if items := h.History(); len(items) > 0 {
			em.emit(&proto.History{Items: historyProto(items)})
		}
	} else if h.Resumed() > 0 {
		fmt.Fprintf(os.Stderr, "dun: resumed session %s (%d entries)\n", sessionID, h.Resumed())
	} else {
		fmt.Fprintf(os.Stderr, "dun: session %s\n", sessionID)
	}

	if wt != nil && wt.Branch != "" {
		if *prog {
			em.emit(&proto.Workspace{Path: effWS, Branch: wt.Branch})
		} else {
			fmt.Fprintf(os.Stderr, "dun: worktree %s (branch %s)\n", effWS, wt.Branch)
		}
	}

	// The last known spend, before any request and before the budget read
	// below: the machine's ledger, the key's last budget, and this month's
	// usage (the splash's spend row).
	if *prog {
		sp := spendProto(h.Spend(), time.Now())
		sp.Month = monthUsage(h, time.Now())
		sp.Models = monthModels(h, time.Now())
		em.emit(sp)
	}

	// What /effort default does on this server, when its model list says
	// (corrallm's thinking_* fields): the settings and the command list
	// again once it is known.
	// A fact learned, or an effort sent other than asked, mid-turn: the
	// settings (the role table's effective levels) and the /effort picker
	// again, when they changed (dun/tiers.go).
	if *prog {
		harness.OnCapsChanged(rolesResend(em.emit, func() any { return commandsEvent(h) }))
	}
	if *prog && dunconfig.ProviderMissing(*url, *model) == nil {
		go func() {
			defer harness.RecoverSide("learn_thinking")
			if h.LearnServerThinking(ctx) {
				em.emit(settingsEvent())
				em.emit(commandsEvent(h))
			}
		}()
	}

	// The key's budget: read at start, every few minutes and after a turn, on
	// its own goroutine — never on the turn path. An endpoint with none stops
	// the poller after one probe per documented path.
	if dunconfig.ProviderMissing(*url, *model) == nil {
		go spend.PollBudget(ctx, client, spendmeter.BudgetPollEvery, spendmeter.BudgetPollGap, func() {
			if em != nil {
				em.emit(spendProto(h.Spend(), time.Now()))
			}
		})
	}

	cc := closeCtx{workspace: absWS, sessionID: sessionID, sessionFile: sessionFile, wt: wt, rag: cfg.Rag}
	if *prog {
		if code := runProgrammatic(ctx, h, em, in, peers, firstTurn{task: firstTask}, cc); code != 0 {
			// os.Exit skips the defers: what they would do, first.
			h.Close()
			_, why := exitStatus(em.lastEnd())
			fmt.Fprintln(os.Stderr, why)
			exitLink()
			os.Exit(code)
		}
		return
	}
	// -p: the same loop, its events printed (headless.go).
	imgs := protoImages(media.inputs())
	runProgrammatic(ctx, h, em, in, nil, firstTurn{task: firstTask, images: imgs,
		ready: func() { headlessStart(h, firstTask, imgs, *noTools) }}, cc)
	if why := pr.finish(); why != "" {
		// The conversation is on disk, so this is recoverable — say how, since the
		// retries already visible above have run out and the alternative is a user
		// starting the whole task again.
		fmt.Fprint(os.Stderr, "\n"+resumeHint(absWS, "--continue", *worktree))
		fatal(errors.New(why))
	}

	// Report the changes the agent made in the isolated worktree.
	if wt != nil && wt.Branch != "" {
		if d := strings.TrimSpace(wt.Diff()); d != "" {
			fmt.Fprintf(os.Stderr, "\ndun: changes on branch %s (worktree %s):\n%s\n", wt.Branch, effWS, textfmt.Clip(d, 4000))
		} else {
			fmt.Fprintf(os.Stderr, "\ndun: no file changes. remove the worktree with: git worktree remove %s\n", effWS)
		}
	}
}

// runProgrammatic drives dun over line-delimited JSON events. Input is read by
// the inputStream's goroutine (so an `ask` inside a turn can consume `answer`
// events while this loop is blocked in a turn); this loop just handles `user`
// messages.
//
// Two ways the input ends, and they mean different things:
//
//   - EOF (a one-shot `dun --engine 'task'` with nothing on stdin): the caller has
//     nothing more to say, so DRAIN — keep running turns until the background
//     jobs the agent started have reported in. Returning early would exit with
//     those jobs still in flight and their notifications never delivered.
//   - An explicit stop/quit event: the caller asked to be let go NOW. Return
//     without waiting on anything.
//
// closeCtx is what /close needs and the harness cannot supply: which workspace
// and which session this engine is serving, plus the worktree it made.
type closeCtx struct {
	workspace   string
	sessionID   string
	sessionFile string // its timings file beside it (timings.go)
	wt          *harness.Worktree
	rag         harness.RagLink // nil: DUN_MEMORY=0
}

// sessionRag is the session's link to dund's retrieval, nil with
// DUN_MEMORY=0.
func sessionRag() harness.RagLink {
	if os.Getenv("DUN_MEMORY") == "0" {
		return nil
	}
	return harness.DundRag(dundcli.Socket(harness.DunHome()))
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "dun: %v\n", err)
	exitLink()
	os.Exit(1)
}

// exitLink flushes and closes the engine link before an os.Exit, which
// skips main's defer.
func exitLink() {
	if linkExit != nil {
		linkExit()
	}
}

// filesConfig is the workspace's file-tool settings; none for a --no-dir
// session, which has no project files (dun/nodir.go).
func filesConfig(ws string, noDir bool) *mcpserver.FilesConfig {
	if noDir {
		return &mcpserver.FilesConfig{Tools: []string{}}
	}
	return mcpserver.LoadFiles(ws)
}

// flagGiven reports whether flag name was given on the command line.
func flagGiven(name string) bool {
	set := false
	flag.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// intFlagOff is an int flag for a Config field where 0 means "unset" and a
// negative value is off: a flag given as 0 is off.
func intFlagOff(name string, v int) int {
	if flagGiven(name) && v == 0 {
		return -1
	}
	return v
}

// settleDelayFlag turns --settle-delay into Config.SettleDelay, where 0 means
// "unset" and a negative value is off: a flag given as 0 is off (dun/settle.go).
func settleDelayFlag(d time.Duration) time.Duration {
	set := false
	flag.Visit(func(f *flag.Flag) { set = set || f.Name == "settle-delay" })
	if set && d == 0 {
		return -1
	}
	return d
}

// askTimedOut is the answered event's value for a question whose own
// timeout passed: nobody answered it.
const askTimedOut = "(no answer: the question timed out)"

// askSkipped is the answered event's value for a question the person
// skipped (proto.Answer.Skip).
const askSkipped = "(skipped)"

// newAskEvent builds the proto.Ask the engine closure emits. Extracted so a
// unit test can assert the NoCustom field is set from the parameter.
func newAskEvent(callID, question string, options []string, multi, noCustom bool, recommended []string) *proto.Ask {
	a := &proto.Ask{
		AskID:          harness.NewMessageID(),
		CallID:         callID,
		Question:       question,
		Options:        options,
		Multi:          multi,
		NoCustom:       noCustom,
		RecommendedAll: recommended,
	}
	if len(recommended) > 0 {
		a.Recommended = recommended[0]
	}
	return a
}

// wantedProfile resolves --profile, DUN_PROFILE and config.json's profile
// (harness.ProfileWanted): the profile, and whether the flag or the env
// var asked.
func wantedProfile(profile string) (name string, asked bool, err error) {
	var profSet bool
	flag.Visit(func(f *flag.Flag) {
		profSet = profSet || f.Name == "profile"
	})
	if sandboxRef(profile) != "" {
		profSet = false // a sandbox (sandboxRef, deprecated), not the tool profile
	}
	return harness.ProfileWanted(profSet, profile, os.Getenv("DUN_PROFILE"), dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Profile)
}

// wantedOutbox resolves --outbox, DUN_OUTBOX and config.json's outbox
// (harness.OutboxWanted): on or off, and whether the flag or the env var
// asked.
func wantedOutbox(v string) (on, asked bool, err error) {
	var set bool
	flag.Visit(func(f *flag.Flag) { set = set || f.Name == "outbox" })
	return harness.OutboxWanted(set, v, os.Getenv("DUN_OUTBOX"), harness.OutboxConfigured())
}

// tuiOutbox is the TUI engine's --outbox value when something asked for
// one, "" otherwise.
func tuiOutbox(v string) string {
	on, asked, err := wantedOutbox(v)
	if err != nil {
		fatal(err)
	}
	if !asked {
		return ""
	}
	return outbox.Word(on)
}

// tuiProfile is the profile name for the TUI's engine when something asked
// for one, "" otherwise.
func tuiProfile(profile string) string {
	name, asked, err := wantedProfile(profile)
	if err != nil {
		fatal(err)
	}
	if !asked {
		return ""
	}
	return name
}

// skillExtract is Config.SkillExtract: DUN_SKILL_EXTRACT, else the skills
// section of dun.json's layers; off by default. A bad value is said on
// stderr and stands as off (env) or as the layer below (a file).
func skillExtract(ws string) string {
	if v := os.Getenv("DUN_SKILL_EXTRACT"); v != "" {
		out, err := mcpserver.ParseSkillExtract(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, "dun: DUN_SKILL_EXTRACT: "+err.Error()+"; off")
		}
		return out
	}
	sc, warn := mcpserver.LoadSkills(ws)
	for _, w := range warn {
		fmt.Fprintln(os.Stderr, "dun: "+w)
	}
	if sc.Extract == "" {
		return mcpserver.SkillExtractOff
	}
	return sc.Extract
}
