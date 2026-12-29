// Package harness is a coding-agent harness: it composes agentkit (the engine) with
// MCP tool servers — poly-lsp-mcp (semantic code), raglit (docs/RAG) and the
// user's own — into one agent that works a task inside an
// isolated workspace.
//
// Slice 1 is the headless composition: spawn the servers, bridge their tools
// into an agent.Session, run the tool loop. The Bubble Tea TUI and the Docker +
// git-worktree isolation layer on top (see docs/design.md).
package harness

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/agent"
	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/bgwork"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/memory"
	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/internal/procstat"
	"github.com/iodesystems/dun/internal/raglit"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/internal/spendmeter"
	"github.com/iodesystems/dun/internal/tokenmeter"
	"github.com/iodesystems/dun/proto"
)

// Config configures a dun harness.
type Config struct {
	Workspace string
	// StartClock, when set, is marked at each phase of Start (phaseclock.go):
	// where an engine's start spent its time. Nil: not timed.
	StartClock *PhaseClock
	// OnTurnPhase, when set, gets a root turn's ledger as each phase
	// before its first model request starts or ends (timings.go); done on
	// the last, when the request goes.
	OnTurnPhase func(t *proto.Timing, done bool)
	// RaglitHome overrides where raglit keeps its index. Empty — the normal
	// case — lets raglit resolve its own home and namespace this workspace by
	// project, so the index survives the session. It used to be a temp dir
	// deleted on exit, which is why nothing indexed ever outlived a run.
	RaglitHome string

	// Servers are what the config files layer over: nil → DefaultServers(
	// Workspace, RaglitHome). A child (Parent set) takes them as given.
	Servers []mcpserver.Server
	// ConfigDir is where dun.json / dun.local.json are looked for. Empty →
	// Workspace. Separated because the workspace may be an isolated worktree
	// while the config lives with the developer's checkout.
	ConfigDir string
	// AutostartOverride forces a server's autostart for THIS run only
	// (dun --rag / --lsp), above both the built-in default and the config
	// files. Nothing is persisted — that is what /rag auto is for.
	AutostartOverride map[string]bool
	Client            agent.LLMRunner // the LLM (e.g. *llm.Client)
	// ClientFor builds a runner for a NAMED model, so a sub-agent can run on a
	// cheaper one than its parent, on this session's provider ("") or another
	// logged-in one (USER 2026-10-30: run the Claude API and manage smaller
	// models). A factory rather than a client, because the dun package does
	// not know the endpoints or the keys — cmd/dun does. nil, or an error, on
	// the session's own provider means the child falls back to Client; on
	// another provider the spawn fails, since it would be billed elsewhere.
	ClientFor func(provider, model string) (ChildClient, error)
	// DataPolicy is the session's data policy (datapolicy.go): what every
	// request this harness sends asks of the provider. cmd/dun builds
	// Client with it; a child's is its parent's or stricter.
	DataPolicy llm.DataPolicy
	// Sandbox is the session's sandbox (sandbox.go): one of
	// agentkit's, by its stamp; zero: none. A child's is its parent's or
	// stricter, never looser.
	Sandbox sandbox.Stamp
	// ClientForPolicy is ClientFor under a data policy: the client carries
	// p on every request. nil: ClientFor, the clients of the session's
	// policy (which a child stricter than its parent cannot use).
	ClientForPolicy func(provider, model string, p llm.DataPolicy) (ChildClient, error)
	// HonoursData says whether a request under p can go to model on
	// provider ("" this session's) without the person's confirmation: it
	// honours p, or the person blessed it (internal/datapolicy.Allowed).
	// nil: every provider can.
	HonoursData func(provider, model string, p llm.DataPolicy) bool
	// PriceOf is provider+model's price per million tokens ("" provider:
	// this session's), ok false when dun's price table does not know it:
	// the model approval's (modelgate.go). nil: no move is asked about for
	// its cost (a harness with no price table, as in most tests).
	PriceOf func(provider, model string) (modelperm.Price, bool)
	// Providers are the logged-in providers a spawn may name, for the agent
	// tool's description.
	Providers []string
	// Spend totals what the gateway reports about money and limits (see
	// spend.go). The CALLER points each llm.Client's OnUsage at Spend.Note —
	// Client and every client ClientFor builds — since only it constructs them.
	// nil → no spend accounting.
	Spend *spendmeter.Meter
	// StatsLedger is where the root session's round stats go (roundstats.go);
	// nil writes none. cmd/dun points it at $DUN_HOME/stats.
	StatsLedger *StatsLedger
	// ChildModel is the default model for spawned sub-agents. Empty = the
	// parent's. A spawn may override it.
	ChildModel string
	// ChildProvider is the provider ChildModel is on; empty = this session's.
	ChildProvider string
	// ChildEffort is the default effort for spawned sub-agents; empty = the
	// saved /effort level. A spawn may override it.
	ChildEffort string
	// Tiers are the model tiers a spawn may name (tiers.go), low, medium and
	// high in order; one with no Model runs on ChildModel. None with a model:
	// the agent tool has no tier param.
	Tiers []Tier
	// DefaultTier is the tier a spawn that names neither a tier nor a model
	// runs on. "" is TierMedium.
	DefaultTier string
	// SideCallTiers is the tier each automatic side call runs on, by kind
	// (noteSideCall's), or "session"; a kind not in it, or a tier with no
	// model, is the session's model.
	SideCallTiers map[string]string
	// Effort is this harness's own effort level, in place of the saved one;
	// a child spawned with an effort has it. Empty = the saved level.
	Effort string
	// The Source fields say where cmd/dun's layers got each value, for the
	// role table (roles.go): EffortSource Effort's ("facets.main", "spawn"),
	// MainSource the session model's, ChildSource ChildModel's,
	// ChildEffortSource ChildEffort's ("--child-effort" or "facets.child"),
	// SideCallSources each side_calls entry's ("config"; absent: default).
	EffortSource, MainSource, ChildSource, ChildEffortSource string
	SideCallSources                                          map[string]string
	// Files configures the built-in file tools (files.go); nil = the defaults
	// (DefaultFileTools: read, edit, write), rooted at Workspace.
	Files *mcpserver.FilesConfig
	// Parent, when set, makes this harness a CHILD of that one: it shares the
	// parent's MCP manager (same worktree root ⇒ same servers, so no second
	// index), reports to it, and gets the child tool set instead of the root's.
	Parent *Harness
	// AgentID is this child's id within its parent. Zero for a root.
	AgentID int
	System  string      // nil → defaultSystem
	Exec    ExecBackend // nil → no exec tool; else adds the built-in exec tool
	// NoExec: the session has no exec tool whatever its backend (dun
	// --no-exec; _meta.dun.exec false): no command runs, so neither does
	// dunctl, nor a sub-agent, which starts through it. A /docker or a
	// /worktree that swaps the backend leaves it off; a child inherits it.
	// The gateway's session review runs so (it edits nothing; exec does
	// not run in a box yet, so a read-only tree cannot bound it).
	NoExec   bool
	Ask      AskFunc   // nil → no ask_user tool; else adds the human-in-the-loop tool
	Worktree *Worktree // the session worktree
	// CommitCfg is how /worktree commit writes its message. nil = the
	// conventional-commits default.
	CommitCfg   *mcpserver.CommitConfig
	SessionFile string // persist the conversation here (resumable); "" = in-memory only
	// DockerImage is the image used when /isolate docker is chosen mid-session.
	// Set from the --docker flag at construction so the runtime toggle has
	// a default. Empty → "golang:1.23".
	DockerImage string
	// DockerNetwork controls whether the container has network access.
	// true (default) → default Docker bridge network (allows package download,
	// toolchain fetch, etc.). false → --network none (no egress).
	DockerNetwork bool
	// ExtraMounts are the mount specs passed at construction, needed when
	// reconfiguring DockerExec mid-session for a worktree switch.
	ExtraMounts []mcpserver.MountSpec
	OnToken     func(string)
	// OnReasoning fires with each delta of the model's reasoning, as it
	// streams, for the turn's own rounds only (see reasoning.go). nil → the
	// stream is not teed at all.
	OnReasoning func(string)
	// OnRequest fires with each turn round's speed and size figures
	// (reqstats.go): at its start, about 4 times a second while it streams,
	// at its end, and when a recap or compaction moves the context. The
	// turn's own rounds only. nil → not measured.
	OnRequest func(RequestStat)
	// OnRound fires after each turn round with the session's cumulative
	// token tally (agentkit's), after the round's last OnRequest: where
	// cmd/dun saves what the next engine seeds from (cmd/dun/tally.go).
	OnRound    func(agent.TokenUsage)
	OnToolCall func(tool string, args map[string]any, result string)
	// OnToolStart and OnToolEnd bracket every dispatched call, paired by
	// call id (toolevents.go): what a client shows a running tool from.
	OnToolStart func(ToolStart)
	OnToolEnd   func(ToolEnd)
	// OnServerStarted reports an added (non-built-in) server that started in
	// the background at session start: err is nil when it is up and its
	// tools have joined the tool set.
	OnServerStarted func(id string, err error)
	// OnServerIndex reports a server's index build ending (indexstate.go):
	// msg is what to tell the person — what dun left out and how to undo
	// it, the post-mortem, a nested checkout — or "" when there is nothing
	// to say beyond the new state in Servers().
	OnServerIndex func(id, msg string)
	// OnPlan says the task plan changed (plan.go), whoever changed it: a
	// screen reads it again with Plan().
	OnPlan func()
	// OnPlanNote is OnPlan with a quiet line for the UI alone (auto-archive:
	// "archived 2 trees"), never put in the model's context.
	OnPlanNote func(msg string)
	// OnEffort says dun changed the main role's effort
	// (advance.go); OnPlanAdvance says auto-advance gave the parent a
	// step.
	OnEffort      func(EffortNote)
	OnPlanAdvance func(PlanAdvanceNote)
	// OnPlanStep says a step's sub-agent work moved: a dispatch, a child
	// done, a join, a reopen, a block (conduct.go).
	OnPlanStep func(PlanStepNote)
	// OnUntil says the stop conditions or their run changed (until.go): a
	// client reads them again with Until().
	OnUntil func()
	// OnMode says the session's mode changed (mode.go): the model's
	// dunctl mode, or the person's set_mode.
	OnMode func(mode string)
	// OnWindow says the context window became known after Start: the
	// startup ask answered (adoptProbes), or a later one did (ensureWindow).
	// A client reads it again with ContextSettings.
	OnWindow func()
	// EditorFS reads (op "read") or writes (op "write") a file through the
	// ACP editor that opened the session (editorfs.go); nil: no way to.
	EditorFS func(ctx context.Context, op, path, content string) (string, error)
	// OnMediaNote is a quiet line for the UI alone when a media limit
	// applied to a file read ("scaled shot.png 4032→1568 px (magick)";
	// mediapolicy.go). Never in the model's context.
	OnMediaNote func(msg string)
	// OnServerSetup says a server's install hint (setupstate.go): one
	// quiet line, at most once per session.
	OnServerSetup func(id, msg string)
	// OnServerActivity says id's activity log has a new line (serverlog.go):
	// a step of a start, a line of its stderr. Often, during a start; a UI
	// coalesces.
	OnServerActivity func(id string)
	// Endpoint is the model in use and its address and key: the context
	// window set for a model is filed under it, and an OpenAI-compatible
	// model list is asked with it (window.go).
	Endpoint Endpoint
	// WearSkills are skills the session starts wearing (skillwear.go): a
	// sub-agent's dunctl agent run --skill.
	WearSkills []string
	// OnSkillNote tells the person a worn skill was put on or taken off
	// (skillwear.go): a line for the transcript.
	OnSkillNote func(msg string)
	// Profile is the session's work-style profile (profiles.go,
	// internal/workstyle), fixed when it started: its section is in the
	// system prompt. "" is vanilla.
	Profile string
	// Outbox: the outbox is on for the session (outbox.go,
	// internal/outbox), fixed when it started: the outbox section, a rule
	// pointing at propose, is in the system prompt.
	Outbox bool
	// PlanGate is the plan gate's mode (plangate.go, plansvc.ParsePlanGate):
	// "" or off, on (the rule in the prompt) or always; fixed when the
	// session starts (DUN_PLAN_GATE).
	PlanGate string
	// SystemNote is appended to the system prompt: what this run's caller
	// expects (dun -p "task": an answer after a delimiter, answer.go).
	SystemNote string
	// Brief is a discussion's brief (discuss.go startDiscussion): what it
	// discusses and its rules, in its system prompt after the child's core
	// section, not in its conversation (Carl 2026-12-27). Fixed from its
	// spawn (its record's Prompt), so the prompt's prefix stays
	// cache-stable; its first message is discussKickoff.
	Brief string
	// NoDir is a session attached to no directory (dun --no-dir, nodir.go):
	// no file tools, no rules, and no server that needs a project directory.
	NoDir bool
	// NonInteractive (--non-interactive): a run no one answers or reads
	// along, such as a script or a benchmark. The system prompt says the
	// model is on its own and leaves out what only a client uses (the
	// thinking titles, the Markdown note); cmd/dun gives it no Ask, so
	// there is no ask_user. {OUTPUT} stays: the engine expands it.
	NonInteractive bool
	// NoSpawn and MCPServers are the session's grant as dund sends it at
	// start (--no-spawn, --mcp-servers; internal/grant): it may not start
	// sessions or sub-agents; it runs only these MCP servers (nil: every
	// one; a built-in is a server id too). They are its limits, not its
	// tool list: bash reaches dunctl, mcpx and the files (grant.go).
	NoSpawn    bool
	MCPServers []string
	// FoldUserIntoToolResult renders a person's mid-turn message into the
	// last tool result instead of as a user message after it, for a chat
	// template that refuses a user message after tool results
	// (dunconfig.ProviderConfig.FoldUserIntoToolResult, midreply.go).
	FoldUserIntoToolResult bool
	// TurnLimit caps tool-call rounds per turn (--tool-call-turn-limit);
	// 0 is DUN_MAX_TURNS, else 400 (turnlimit.go).
	TurnLimit int
	// Deadline is the wall-clock time the session must finish by
	// (--deadline, DUN_DEADLINE; deadline.go); zero is none. DeadlineStart
	// is when the clock began; DeadlineNow is the clock (nil: time.Now).
	Deadline      time.Time
	DeadlineStart time.Time
	DeadlineNow   func() time.Time
	// AsideEscalate is how long a silent job's or child's heartbeat waits
	// for a turn to carry it before it wakes the agent (--aside-escalate-ms;
	// 0 is DUN_ASIDE_ESCALATE_MS, else 5s; negative is off; asidettl.go).
	AsideEscalate time.Duration
	// SettleDelay is how long the person may be away after a turn that used
	// tools before dun makes the agent report (--settle-delay; 0 is
	// DUN_SETTLE_DELAY, else 2m; negative is off; settle.go).
	SettleDelay time.Duration
	// Getenv reads the DUN_* knobs this harness looks up in the environment
	// (the nudge registry's env vars, the context and output budgets). nil
	// is os.Getenv. A child inherits it. Tests set it instead of t.Setenv,
	// which forbids t.Parallel: the harness tests ran one at a time
	// (i_1m7rcydjs33e96z8aghtwq, 2026-12-07).
	Getenv func(string) string
	// Bin is the dun bash runs as dunctl; "" is this binary
	// (binary). A test sets a dun it built, per harness so the test can
	// run in parallel (i_1m7rcydjs33e96z8aghtwq, 2026-12-07).
	Bin string
	// Waits overrides fixed waits for this harness; a zero field is the
	// default. For tests, which used to set package vars and so could not
	// run in parallel (i_1m7rcydjs33e96z8aghtwq, 2026-12-07). A child
	// inherits it.
	Waits Waits
	// Nudges is config.json's "nudges": each nudge's on and knob values
	// (nudges.go, docs/nudges.md). The flags above and the env vars win
	// over it. A child inherits it. Used only when Live is nil (a test, an
	// embedder with no file).
	Nudges map[string]dunconfig.NudgeSetting
	// Live is config.json as it is now (dunconfig live.go): nudgeAt reads
	// its "nudges" at each check, so an edit applies to a running session.
	// nil: Nudges. A child inherits it.
	Live *dunconfig.Live
	// OnNudge fires when a cue or notice in the registry is given (nudges.go
	// fired), with the agent it was given to (0: the root). A child inherits
	// it: --engine's "nudge" event counts every agent's.
	OnNudge func(name string, agent int)
	// NoTools is a plain chat (dun --no-tools): no tool of any kind reaches
	// the model, no server starts, and a call to a tool is refused.
	NoTools bool
	// Version and Provider are what the harness tool and dun session info
	// say (harnessinfo.go): the build and the provider's name.
	Version, Provider string
	// OnLogin shows the person the URL that logs in to an OAuth server
	// (internal/oauth/mcpoauth.go); url "" means another session's login is being waited
	// for. The engine may have no display, so this is the way that always
	// works; OpenBrowser, when set, also tries to open it here.
	OnLogin func(server, url string)
	// OnLoginEnd hears how a login OnLogin showed ended: nil err, it went
	// through.
	OnLoginEnd  func(server string, err error)
	OpenBrowser func(url string) error
	// OAuthBroker, when set, is dund: it holds every OAuth server's token,
	// refreshes it and runs the login (internal/oauth/oauthbroker.go); OnLogin and
	// OpenBrowser are then dund's to do.
	OAuthBroker func(ctx context.Context, req oauth.Request) (oauth.Result, error)
	// Gateway, when set, is dund's MCP gateway (gateway.go): a shared
	// server is reached through it, one connection for every session.
	Gateway MCPGateway
	// OnNotify fires when a plain notification (KindNotification) is injected
	// into the conversation (e.g. a background job's completion).
	OnNotify func(text string)
	// OnMetaNote fires when a model-only note is injected (modelsNote: the
	// turn-end check, an empty-reply or malformed-call repair) — the note
	// the person never sees as a message, and the UI draws as a chip: the
	// tag, and the note's text.
	OnMetaNote func(tag, text string)
	// OnDelivered fires when the person's messages reached the model: after
	// the tool result that carried them is stored, or when a turn takes them
	// as its input (delivery.go).
	OnDelivered func(Delivery)
	// OnDocs fires when the proactive-RAG preparer surfaces relevant documents —
	// one aggregated summary per pass (found/surfaced counts + surfaced docs).
	OnDocs func(DocsNote)
	// OnMemoryTrigger fires when a turn's words ran the memory fork
	// (memtrigger.go), with the line for the user.
	OnMemoryTrigger func(msg string)
	// DisableMemoryTriggers stops that fork from running on its own;
	// /remember and the memory tool still work. Used only when Live is nil:
	// with Live, the memory-trigger nudge in the file as it is now decides
	// (memoryTriggersOff).
	DisableMemoryTriggers bool
	// OnCompaction fires when the Shaper folds history into a summary. Wired
	// because compaction is otherwise INVISIBLE: it is the one operation that
	// destroys conversation, and a session that was compacting on every turn
	// (see shapingBudget) ran for 29 minutes, wrote 154k characters of summary,
	// and left 5 entries alive without a single line of output saying so.
	OnCompaction func(CompactionNote)
	// OnCompacting fires when a fold begins, so a UI can say it is compacting
	// while the summary call runs, and again (Done) when a fold ends without
	// an OnCompaction: nothing was folded, or it failed or was cancelled (Err).
	// Every start is followed by exactly one OnCompaction or one Done.
	OnCompacting func(CompactingNote)
	// OnAgents fires whenever a sub-agent changes — spawned, status, settled,
	// dismissed. The human's only view of what children are costing, since
	// jobs is model-facing and there is no concurrency cap.
	OnAgents func([]AgentInfo)
	// OnAgentEntry fires for each entry a WATCHED sub-agent's transcript gets
	// (Harness.AgentWatch): a person is reading that child's conversation.
	OnAgentEntry func(id int, items []HistoryItem)
	// Persist: the session persists (dund's /persist). Its sub-agents carry
	// the setting: a resume restarts the ones that were running or idle,
	// idle, instead of leaving them stopped (subagent.go, restoreAgents).
	Persist bool
	// OnJobs fires when a background job starts, finishes, or is re-tuned. Same
	// argument as OnAgents: jobs is model-facing, so without this a job
	// the human can see running has no place to be seen from.
	OnJobs func([]JobInfo)
	// OnAgentJobs fires when a child's background job starts, finishes, or
	// is re-tuned: every child's jobs (AgentJobs), the whole list. A child's
	// own OnJobs is chained to this by subAgent.hook, not a substitute.
	OnAgentJobs func([]JobInfo)
	// OnSystemBreakdown fires when the pre-conversation cost is (re)measured:
	// once with estimates the moment tools are built, and again with exact
	// counts when the tokenizer answers.
	//
	// It exists because /context used to learn this number ONLY from the usage
	// event, which is emitted after a completed turn — so a session that had
	// done nothing but tool calls reported "not reported" for a figure the
	// harness had computed at startup. The cost of the context is knowable
	// before the first turn, and that is exactly when somebody asks.
	OnSystemBreakdown func(SystemBreakdown)
	// OnRecap fires when the model rewrites a span of its own history. The UI
	// gets a count and a citation, never the removed content — re-rendering the
	// churn a recap just took out would defeat it.
	OnRecap func(RecapNote)
	// OnRetry fires while dun is waiting on the provider — every backoff, the
	// recovery, and the give-up, at both request and turn scope. Without it the
	// wait is invisible: the retries are logged, and a TUI's logs are not on
	// screen. See RetryNote.
	OnRetry func(RetryNote)
	// OnNetWait fires when the wait for the network (netwait.go) starts,
	// moves its next probe, or ends: NetWait has the state.
	OnNetWait func()
	// Peers reaches the other live dun sessions through dund (peers.go). nil
	// — no dund on the other end of the engine's stdio — refuses dunctl msg
	// and dunctl sessions.
	Peers PeerLink
	// Host carries this session's sub-agents as sessions of their own
	// (childid.go ChildHost): cmd/dun's engine under dund. nil: they are
	// children with no session id of their own (no dund).
	Host ChildHost
	// Loops reaches dund's scheduler, for loop_ctl (loopctl.go). nil with
	// Peers: no dund, no loops.
	Loops LoopLink
	// Rag reaches dund's retrieval, which holds the memory notes' indexes
	// (raglink.go, internal/memory). Set, the session has the memory tool and
	// recalls notes, with dund down too (from the files); nil, neither.
	Rag RagLink
	// RaglitReg is the session's registration with the raglit daemon — the
	// project's namespace and the caller's private and public layers, from
	// /rag on (servers.go, internal/raglit). Set, a memory note uploads to
	// its layer on write (internal/memory); zero, notes stay local.
	RaglitReg raglit.Registration
	// NoCodeSearch turns off the code and docs search through dund
	// (codesearch.go): DUN_CODE_SEARCH=0, as under the Harbor adapter.
	NoCodeSearch bool
	// NoUserRules leaves the user's rules files (~/AGENTS.md, ~/CLAUDE.md,
	// ~/.claude/CLAUDE.md) out of the rules block (rules.go):
	// DUN_USER_RULES=0, as under the Harbor adapter, where a trial must not
	// depend on the machine's home directory.
	NoUserRules bool
	// NoWorkspaceRules leaves the workspace's rules files (AGENTS.md,
	// CLAUDE.md and what they import, and /rules add's files) out of the
	// rules block: DUN_WORKSPACE_RULES=0, and a sub-agent's default
	// (profiles.go).
	NoWorkspaceRules bool
	// StepOf is the spawner's step this session works, `S#N` (6d; dund's
	// --step-of for a step's child): it counts its run (stepTrack) and its
	// turn's end carries it (StepRun). "" for any other session.
	StepOf string
	// SkillExtract is when the session drafts skills (skillextract.go):
	// "" or off, churn, task. The skills section of dun.json, else
	// DUN_SKILL_EXTRACT; cmd/dun resolves it.
	SkillExtract string
	// NoPlanAdvance turns dun's plan auto-advance off (DUN_PLAN_ADVANCE=0,
	// advance.go): the model starts every step itself.
	NoPlanAdvance bool
	// Conduct is --conduct (conduct.go): every ready step goes to a
	// sub-agent and the main session only joins their work. DUN_CONDUCT=1
	// turns it on too (the conduct entry of the nudge registry). ConductMax
	// is --conduct's concurrency (0: DUN_CONDUCT_MAX, else 1); ConductIso the
	// isolation every dispatch takes ("": shared).
	Conduct    bool
	ConductMax int
	ConductIso string
	// SubContext is what a step's sub-agent is given beside its step
	// (DUN_SUB_CONTEXT; "": step+notes; conduct.go).
	SubContext string
	// Worker (--worker): a session an MCP client started with dun_start. Its
	// replies go to that client's model: no answer formatting, no thinking
	// headings, and no dun_list, dun_msg or loop_ctl. ask_user stays: dun_answer
	// answers it.
	Worker bool
	// NoFormatPrompt leaves bubbleteandmd's answer-formatting section out of the
	// system prompt (replyformat.go): DUN_FORMAT_PROMPT=0. A child and a
	// --non-interactive run never have it.
	NoFormatPrompt bool
	// NoTitleForUser leaves title_for_user out of the tools' schemas and its
	// sentence out of the system prompt (titleforuser.go): DUN_TITLE_FOR_USER=0,
	// config.json title_for_user:false (or the provider's). Off already for a
	// child, --non-interactive and --worker.
	NoTitleForUser bool
	// Vision is what images on a user message need: which model Client runs
	// (for the vision probe record) and the vision→text model that describes
	// images for one that cannot read them. See images.go.
	Vision VisionConfig
	// OnRules tells the user something about the project's rules that is not
	// an answer to a command: the offer to make a large rules block cheaper
	// (rules.go).
	OnRules func(msg string)
}

// CompactionPause, if the host sets it, is called before the Shaper's
// compaction LLM call and returns the resume func. The host wires it to its
// turn budget clock so the fold STOPs the clock while it runs: compaction is
// bookkeeping, not model work, so it must not burn the turn's time budget.
// nil (one-shot mode, or a host with no per-turn clock) leaves the fold on the
// caller's context and budget as-is. See the Shaper.Pause field.
var CompactionPause func() (resume func())

// Harness is a running dun: the MCP manager + an agent Session over its tools.
type Harness struct {
	// moves are the model approvals the person gave or refused for this
	// session (modelgate.go): the root's.
	moves moveApprovals
	// media is the session's /media choices (mediapolicy.go).
	media mediaSettings
	// control is control mode's state (ctl.go): the control socket, the
	// token, the plan file's last valid text.
	control controlState
	// skill is skill extraction's state (skillextract.go): the root's
	// episodes, calls by step and stats; skillStreak this agent's own
	// failure streak.
	skill       skillState
	skillStreak skillStreak
	// recapsSince counts recaps applied since the last main round's stat.
	recapsSince atomic.Int32
	// cdLines counts cd-nudge lines asked for (execcd.go).
	cdLines atomic.Int32
	// procs samples background jobs' process groups (bgjob.go usage). A
	// zero value is unusable, so Start sets &procstat.Sampler{} (see
	// Start); a test may stand in a deterministic reading.
	procs       procSampler
	jobsPollOut string
	// The turn in flight's cancel and what its round has streamed (interrupt.go).
	interruptState
	// The session's /journal (journal.go) and the last /plan summary
	// (plansummary.go).
	journal journalState
	planSum planSummaryState
	// /session-review's (sessionreview.go). The root's.
	review reviewState
	// The turn ledger (ledger.go). The root session's only.
	ledger ledgerState
	// The session's task plan (plan.go), read from its sidecar on first use.
	planMu sync.Mutex
	plan   *planState
	// idleSug is the idle suggestion call, once per idle (suggest.go).
	idleSug idleSuggest
	// serverWaited is set when a request-scope retry note of the turn
	// attempt in flight carried the server's own Retry-After; runTurn clears
	// it before each attempt. It exempts the attempt from the same-error
	// guard (retry.go). Written from the request's goroutine.
	serverWaited atomic.Bool

	mgr     *mcpmgr.Manager
	Session *agent.Session
	Tools   []mcpmgr.MCPTool
	store   *sessionStore
	client  agent.LLMRunner // kept for its retry policy (see turnRetryPolicy)
	onRetry func(RetryNote)
	// ticket is the id a fair-share proxy issued for the turn in flight, so a
	// turn-scope retry can present it and keep the place in line the earlier
	// attempt earned. Guarded because it is written from the request's
	// goroutine (the llm client's retry hook) and read from the turn's.
	ticketMu sync.Mutex
	ticket   string
	wake     chan struct{} // signals a driver to run a Continue turn (bg job done)
	wakes    serverWakes   // servers that may start a turn (serverwake.go)
	bgMu     sync.Mutex
	bgSeq    int
	bgRun    int            // background jobs still running
	bgJobs   map[int]*bgJob // every job this session started, by id (see bgjob.go)
	// bgLive is every job not yet finished, numbered or not: a command still
	// inside its grace has no id yet, and /jobs kill all and an interrupt
	// must still find it (see bgkill.go).
	bgLive map[*bgJob]struct{}

	// Sub-agents (see subagent.go and docs/decisions.md, "Sub-agents"). agMu guards both.
	// ownsMgr is false for a CHILD: it shares its parent's manager, and closing
	// that from a child would stop the servers out from under the parent.
	agMu  sync.Mutex
	agSeq int
	// spawnQ holds the spawns over agents.max, limits /limits's values
	// (agentlimits.go; the root's).
	spawnQ spawnQueue
	limits sessionLimits
	// triggerWg waits for the turn-end memory-trigger goroutines (turnThenTriggers).
	triggerWg sync.WaitGroup

	// trace names each model request (trace.go). nil in a bare test harness.
	trace *tracer
	// bg is the work a plan change starts off its caller's goroutine (the
	// word to the originator, its needs resolved): Close waits for it, with
	// no bound, so a slow word is not lost.
	bg bgwork.Group
	// spawnWork is the sub-agents' starts, and a given-up start's dismissal
	// and onFail (agentlimits.go): they write the plan and the child's
	// files. Close waits for it at most agentCloseGrace: a start that
	// ignores its ctx must not hang Close.
	spawnWork bgwork.Group

	// rounds is what each model round cost, the open turn's totals and the
	// endpoint's prefill speed (roundstats.go). The root session's only.
	rounds     roundStats
	repairs    repairState // this Turn's repairs, for their outcomes (repairs.go)
	agents     map[int]*subAgent
	ownsMgr    bool
	parent     *Harness      // nil for a root
	agentID    int           // this harness's id within its parent; 0 for a root
	self       *subAgent     // this harness's own record IN its parent; nil for a root
	stepTrack  *track        // a step's child's own run (Config.StepOf; stepchild.go); nil else
	turnRounds turnRounds    // this turn's tool-call rounds, for the turn limit
	deadline   deadlineState // the wall-time deadline's warnings said (deadline.go)
	box        boxState      // the plan steps' time boxes: timers and check-ins said (box.go)
	idle       idleState     // changes since this turn's last check (idlecheck.go)
	signal     signalState   // this turn's signaled state (signal.go)
	mid        midReply      // the reply a mid-turn message is owed (midreply.go)
	settle     settleState   // the delayed end-of-turn report (settle.go)
	until      untilState    // the stop conditions and their run (until.go)
	mode       modeState     // the session's mode, a hint (mode.go)
	sbud       sessionBudget // the session's budget: turns, time, cost (sessionbudget.go)
	td         tdState       // the task-driver nudges (taskdriver.go)
	owner      planOwnerMem  // a spawned plan owner's originator and words sent (planspawn.go)
	pending    pendingState  // the question a restart asks again (replay.go)
	auto       autoState     // turn origins and the automatic-turn budget (autoturn.go)
	netWait    netWaitState  // waiting for the network after a turn gave up (netwait.go)
	gate       TurnGate      // how a message enters while a turn runs (turngate.go)
	noteMu     sync.Mutex
	queue      []queued // messages not yet delivered to the model
	// heldReports are sub-agent reports whose spawning conversation was
	// cleared before they settled, held under that conversation's id
	// (clearwork.go): never queued into a successor. Guarded by noteMu.
	heldReports map[string][]string
	// clearedFiles maps a cleared conversation's id to the transcript
	// file Reset moved aside, so a held report can be appended there
	// too. Guarded by noteMu.
	clearedFiles map[string]string
	// childNoticeUsed is the chars of sub-agent report notices this turn
	// delivered (foldChildNotices, agents.notice_chars). Under noteMu.
	childNoticeUsed int
	// lifted are the person's messages the next stored tool result carries
	// (delivery.go). Guarded by noteMu.
	lifted []queued
	// toolCur is the dispatched call's shown result (toolevents.go).
	toolCur toolCur
	// liveCalls are the calls running now, each one endable (toolend.go).
	liveCalls liveCalls
	// userWaitCh is closed by Say, so a tool sitting in a wait can stop and let
	// the message reach the model now. Guarded by noteMu; see userWaiting.
	userWaitCh chan struct{}
	// endWaitCh is closed when a background job or a sub-agent's run ends, so
	// an exec waiting out its grace hands over at once. Guarded by noteMu; see
	// workEnded.
	endWaitCh chan struct{}
	// budgetNote is the budget notice waiting for the next model call (see
	// budget.go). Guarded by noteMu.
	budgetNote string
	// docsPrep is the proactive search's preparer, nil while no docs server
	// runs. The Session's Preparer wraps it (withBudgetNotice), so is never nil.
	docsPrep agent.NotificationPreparer

	// files is the built-in file toolset for the current working tree, and
	// filesKey what it was built from (see fileTools). Touched only under
	// turnMu, by rebuildTools.
	files    *filetools.Toolset
	filesKey string
	// sideCalls accumulates the per-kind stats for the non-turn LLM calls
	// (suggest, rephrase, commit, rescue) — see sidecall.go.
	sideCalls *sideCallStats
	// sideWarned holds the side-call failures already logged (sideguard.go).
	sideWarned sync.Map
	// proposals are the root's proposal ids by their step (propose.go), so
	// a refused second proposal names the one to revise; an engine
	// restarted names it by its step.
	proposals sync.Map
	// personMsgs counts the person's messages (SayAs, AskAs): a job whose
	// progress reports hit their hourly cap wakes the agent again after the
	// next one (bgjob.go, sendReport).
	personMsgs atomic.Uint64
	// surfacing accumulates what proactive RAG appends and re-sends — see
	// surfacing.go.
	surfacing *surfacingStats
	// cache files each round's cache hit under the kind of build that preceded
	// it, and counts prefix rewrites by cause — see cachestats.go.
	cache *cacheStats
	// forcedToolCalls are tool calls queued by the host  that
	// should be injected into the next LLM response's tool_calls, so they
	// appear as if the model made them. Guarded by noteMu.
	forcedToolCalls []llm.ToolCall

	// Servers can start and stop mid-session (/rag on, /lsp off), which means
	// the tool set is not fixed at construction: srvMu guards the spec list and
	// the last-error map, and every change ends in applyTools rebuilding the
	// Session's tools, dispatcher, system prompt and doc preparer.
	cfg   Config
	srvMu sync.Mutex
	// builtinMu guards builtinDefs: dun's own tool definitions at the last
	// rebuild, switched off or not, for /mcp's built-in rows (builtins.go).
	builtinMu   sync.Mutex
	builtinDefs []llm.ToolDef
	specs       []mcpserver.Server       // every configured server, running or not
	lastErr     map[string]string        // id → why its last start attempt failed
	missing     map[string]bool          // id → lastErr is a MissingError
	lastStart   map[string]time.Duration // id → how long its last start took
	// starting is the servers a start is in flight for, and since when: a
	// slow one (poly-lsp indexing a big repo takes a minute) is said to be
	// starting rather than off, and is not started a second time. The token
	// is the start's generation (startGen): a cancelled start's late delete
	// must not clear the marker of the start that replaced it.
	starting map[string]startMark
	// startGen counts starts, giving each a token (servers_runtime.go).
	startGen atomic.Uint64
	// srvLogs is each server's activity log (serverlog.go); closed is closed
	// by Close, which ends the log's stderr readers.
	srvLogs serverLogs
	// startStop cancels a start in flight (startServer), with why: a
	// server switched off while it starts stops starting. gen is the
	// start's token (startMark): a cancelled start's late delete must not
	// remove the cancel function of the start that replaced it.
	startStop map[string]startStopEntry
	// starts counts startServer calls in flight. Close cancels them and waits
	// (startsClose): a server still starting is not yet in the manager, so
	// the manager's Close alone would leave its process running after us.
	starts sync.WaitGroup
	// startsClosed is set by Close under srvMu: no start begins after it.
	startsClosed bool
	// reloads counts reloadServers calls in flight, starts included: what
	// follows a reload (indexstate.go's retry) waits for none to be.
	reloads atomic.Int32
	// churn counts what switching servers cost this session: connections
	// stopped and started, and shell restarts (a mode change must cost
	// none of them).
	churn struct{ stops, starts, shellRestarts atomic.Int32 }
	// effort is /effort's level (effort.go), applied on every request.
	effort atomic.Value
	// offNoted is set once the person was told their model cannot turn
	// reasoning off (reasoningoff.go).
	offNoted atomic.Bool
	// thinking is what the server's model list says /effort default does
	// (effort.go); nil until it says.
	thinking atomic.Pointer[ServerThinking]
	// effortSrc is where effort came from, for the role table (roles.go):
	// "/effort", "facets.main" or "default".
	effortSrc atomic.Value
	// sentEffort is the main role's level as the last request was sent
	// (sessionOpts), for its request events.
	sentEffort atomic.Value
	// sentBudget is the thinking budget the last request was sent with
	// (stepBudgetOpts); 0 none. The request event's budget.
	sentBudget atomic.Int64
	// sentPhase is the phase that budget was for (thinkStep, thinkPlan,
	// thinkBetween); "" none.
	sentPhase atomic.Value
	// effortHere: the person set /effort in this session (SetEffort); dun's
	// step effort does not apply then (effortctl.go).
	effortHere atomic.Bool
	// windows caches the windows of other clients' models (runnerRoleModel,
	// rolemodel.go): provider+model to tokens, 0 unknown.
	windows sync.Map
	// windowSrc is where the window in force came from (window.go).
	windowSrc string
	closed    chan struct{}
	closeOnce sync.Once
	// infoMu: a harness.json write holds it; Close takes it after marking
	// closed, so no write lands after Close returns (harnessinfo.go).
	infoMu     sync.Mutex
	infoClosed bool
	// ingestNote is the last workspace ingest's summary, for /rag and the
	// ready hint, and ingestID the server it went to. Guarded by srvMu.
	ingestNote string
	ingestID   string
	// index is each server's index state (indexstate.go); indexSeen the
	// servers that sent an index notification this session; indexRetried
	// the ones dun has restarted with excludes once. Guarded by srvMu.
	index        map[string]*indexState
	indexSeen    map[string]bool
	indexRetried map[string]bool
	// indexAsked: servers whose not-a-project line was said this session.
	// Not forgotten on a fold (forget.go): a question to the person, once per session.
	indexAsked map[string]bool
	// codeGuards are the poly-lsp servers under the root guard
	// (codeguard.go), by id. Guarded by srvMu.
	codeGuards map[string]*codeGuard
	// setup is each server's install-hint report (setupstate.go); setupSaid
	// the servers whose one line has been said. Guarded by srvMu. setupSaid is
	// not forgotten on a fold (forget.go): the person sees the line, once per session.
	setup     map[string]*SetupReport
	setupSaid map[string]bool
	// exts are the loaded extensions and extErrs the manifests that did not
	// load (extension.go). Fixed at Start.
	exts    []mcpserver.Extension
	extErrs []mcpserver.ExtError
	// sessSw is this session's own server switches (mcpscope.go), saved in
	// the session's .mcp.json sidecar. Guarded by srvMu. reconMu orders the
	// reloads that apply a switch change.
	sessSw  map[string]mcpserver.SessionServer
	reconMu sync.Mutex
	// editor is what an ACP editor offered this session (editor.go).
	editor editorState
	// oauth is each OAuth server's login, kept across restarts of the server
	// so a cached token and a running login are not lost. Its own lock:
	// Servers() reads it while holding srvMu.
	oauthMu sync.Mutex
	// authMu guards authCache: Servers' recent OAuth auth states.
	authMu     sync.Mutex
	authCache  map[string]authEntry
	authFlight map[string]chan struct{} // refreshes in flight, one per server
	authGen    int                      // bumped by forgetAuth
	oauth      map[string]oauthEntry
	// added is the /file grants as file toolsets (addedWriters), read by
	// each file call: a path the person adds in a turn is open to that
	// turn's next call, though the tool set waits for the turn's end.
	// Dropped by every edit of a paths file (editPathsFile).
	addedMu sync.Mutex
	added   *addedSets
	// shared is each server reached through dund's gateway: its grant
	// (servers_share.go). Guarded by srvMu.
	shared map[string]ShareGrant
	// ownMgr is a child's own instances (servers_share.go childOwn): an
	// agent instance, and for a child isolated in a tree of its own each
	// server keyed on {{workspace}}. own names them; every other server is
	// its parent's, in mgr. Set in Start, before any turn.
	ownMgr *mcpmgr.Manager
	own    map[string]bool
	// restarts is each local server restarted after it exited during a
	// call (serverrestart.go), on the harness that runs it.
	restarts restartLog
	// raglit's keys for this session, on the root (raglitauth.go).
	ragMu              sync.Mutex
	ragSession, ragKey string
	// sessIdx is where folds and recaps put what left the context
	// (sessionindex_dund.go), on the root; nil without a dund link.
	// touched is the files the session read and wrote, on the root (ragboost.go).
	touched     touchSet
	sessIdxOnce sync.Once
	sessIdx     *dundSessionIndex
	// turnMu is held for the length of a turn. A server command arrives on
	// another goroutine (the --engine reader), and swapping the Session's tools out
	// from under a running turn is a data race — so a rebuild that cannot take
	// the lock sets applyPending and the turn applies it on the way out.
	turnMu       sync.Mutex
	applyPending atomic.Bool
	// toolNames is the tool set's names as of the last rebuild, sorted.
	toolNames atomic.Pointer[[]string]
	// handDispatch is the last rebuild's dispatch, for a call the person
	// makes by hand (byhand.go); nil with no tools.
	handDispatch atomic.Pointer[agent.ToolDispatcher]
	// alias is call id -> the alias name the model sent (aliases),
	// held from withNames to withToolEvents.
	alias sync.Map
	// showOff: a provider refused title_for_user's schema; off for the rest of
	// the session (titleforuser.go). show is the rest of what it knows.
	showOff atomic.Bool
	show    showState

	// memory is the note store when the session has a RagLink, else nil.
	// Set by rebuildTools; read by /remember from another goroutine.
	memory atomic.Pointer[memory.Store]
	// memLinkOnce makes memLinkV, the notes' link to dund, once per harness
	// (a child uses its parent's).
	memLinkOnce sync.Once
	memLinkV    *memory.Link
	// strategies is the strategies and constraints store, beside memory
	// (internal/memory); stratLink its link to dund. listed is the files the
	// standing list of the system prompt shows, as of the last rebuild.
	strategies    atomic.Pointer[memory.Store]
	stratLinkOnce sync.Once
	stratLinkV    *memory.Link
	// codeLinkOnce makes codeLinkV, the link to the code and docs indexes
	// (codesearch.go), once per harness (a child uses its parent's).
	codeLinkOnce sync.Once
	codeLinkV    *codeLink
	// codeRootOnce makes codeRootV, the root the code index takes: the
	// workspace, or "" when the root guard keeps it out (codeIndexRoot).
	codeRootOnce sync.Once
	codeRootV    string
	listed       atomic.Pointer[map[string]bool]
	// catalog is what each started server offers besides tools: skills and
	// prompts (skills.go). Guarded by srvMu.
	catalog map[string]mcpCatalog

	// The skills the session wears (skillwear.go), in the order put on,
	// and their texts as last read.
	wornMu    sync.Mutex
	worn      []string
	wornCache map[string]string

	// The local skills as last seen by CheckSkills.
	skillMu    sync.Mutex
	skillSeen  bool
	skillSig   string
	skillNames []string

	// What syncSkillIndex last put in the skills index: SKILL.md → size+mtime.
	skillIdxMu sync.Mutex
	skillIdx   map[string]string
	skillDocs  map[string]skillHit // indexed file → its skill, for surfacing

	// The project's rules (rules.go): rulesMu guards the state file,
	// rulesIdxMu orders index syncs, rulesDocsMu guards rulesDocs — the
	// imported files in the rules index, for surfacing. Not forgotten on a
	// fold (forget.go): it classifies docs, it does not record one as sent.
	rulesMu     sync.Mutex
	rulesIdxMu  sync.Mutex
	rulesDocsMu sync.Mutex
	rulesDocs   map[string]bool
	// trigMark is the CreatedAt of the newest entry the memory triggers have
	// looked at (memtrigger.go).
	trigMu   sync.Mutex
	trigMark int64
	// toolsInit is false until the first rebuild, so the initial tool set is
	// not announced as a CHANGE — the system prompt already describes it.
	toolsInit bool
	// loop is the run of consecutive identical tool calls, for the guard that
	// refuses one that cannot return anything new. See loopguard.go.
	loop loopGuard
	// near is the recent calls and the run of near-copies (nearloop.go).
	near nearLoop
	// recapNudged is the window size at the last recap reminder, so the same
	// line is not repeated on every chat round past the threshold.
	// recapNudgedBig is the largest item it named (entryKey): the same one is
	// not news at the growth knob.
	recapMu        sync.Mutex
	recapNudged    int
	recapNudgedBig string
	recapSeen      map[string]bool // suggestions already made, so none repeats; a fold or recap forgets them (forget.go)
	// capped memoizes the clip by content, so the model and the UI get the same
	// text and one spill rather than two.
	capped map[string]string
	// bashStubs is where each old bash result's stub says its text is
	// (bashstub.go).
	bashStubs bashStubs
	// execVerdicts is how each exec call ended, by tool call id, for the
	// stub a recap leaves (recapstub.go).
	execVerdicts map[string]string
	// foldMu serializes everything that folds or rewrites the history: a
	// build (the Shaper may rehead and fold inside it, and the cold-cache
	// fold runs before it), the turn-end boundary fold, the rescue and
	// overflow folds, and a recap. Builds run outside a turn too (the idle
	// suggestion call, without turnMu) and the turn-end and rescue folds run
	// outside turnMu, so without it two folds could each read the store,
	// wait on their summary calls, and commit over each other. Order:
	// turnMu, then foldMu.
	foldMu sync.Mutex
	// Compaction counters. compactTurn resets each turn: how many folds this
	// turn, for the note. It is not the thrash signal (foldWeakRun is).
	compactMu   sync.Mutex
	compactTurn int
	// compactOverflow counts the folds THIS TURN that the overflow policy asked
	// for, so the thrash warning does not blame the budget for them.
	compactOverflow int
	// compactBoundary counts the folds THIS TURN that a boundary trigger asked
	// for (turn-end 0.7×ceiling, cold-cache TTL gap), for the same reason.
	compactBoundary int
	compactLast     time.Time
	// foldWeakRun counts the weak folds in a row (foldWeak, compaction.go),
	// across turns: back to back they are thrashing. compactThrashSaid is
	// whether a thrash warning went out this turn.
	foldWeakRun       int
	compactThrashSaid bool
	// foldBackoffAt: after a weak fold, the history size (foldBackoffTokens)
	// below which a build does not fold again (foldbackoff.go); 0 none.
	foldBackoffAt int
	// foldOpen: a fold has begun and neither its CompactionNote nor its end
	// has gone out (foldBegin, foldEnd).
	foldOpen atomic.Bool
	// foldUse is what the summary calls since the last fold line cost: the
	// fold or fold_failed line carries it (fold.go).
	foldUse foldUsage
	// foldNoModel, while set, is why the fold runner writes summaries from
	// dun's records instead of calling the model (foldfallback.go).
	foldNoModel atomic.Pointer[string]
	// foldDumps numbers the DUN_FOLD_DUMP files (foldfixdump.go); under
	// foldMu, as every fold is.
	foldDumps int
	// ask is the latest user message a fold has seen (fold.go noteAsk).
	askMu sync.Mutex
	ask   foldAsk
	// Session-level counters for /context stats. Guarded by noteMu alongside
	// the queue, since they are incremented when items are drained from it.
	// meter is the chars-per-token ratio measured from the provider's own usage
	// reports. It is the Shaper's estimator AND the Session's, so the budget the
	// context is shaped to and the window size reported to the user are the same
	// number by construction. See internal/tokenmeter.
	meter tokenmeter.Meter
	// req measures the turn's requests for a status bar (reqstats.go); nil
	// when nothing listens.
	req *reqMeter
	// window is the endpoint's whole context, prompt and response together, or 0
	// when nobody could state one. Kept because the response's budget is the
	// window MINUS this round's prompt, which is a per-round subtraction the
	// startup-time shaping budget cannot stand in for.
	//
	// atomic because it is no longer written once at startup: a session that
	// began without a window adopts one mid-flight (see ensureWindow), from the
	// turn's goroutine, while /context reads it from the UI's.
	window atomic.Int64
	// windowAsks / windowSkip drive that retry: how many times the endpoint has
	// been asked since startup, and how many builds to let pass before asking
	// again. Touched only from the context builder, which is one goroutine.
	windowAsks int
	windowSkip int
	// windowRunner is the LLM, kept so the window can be re-asked. nil once
	// there is nothing left to ask (a window is known, or asking was given up).
	// Written by adoptProbes before it closes probes.done, then only by
	// whoever waited for that (awaitProbes).
	windowRunner any
	// probes are the startup asks Start does not wait for (probes.go): the
	// window and the replay decision, adopted when they answer. nil in a
	// harness Start did not make.
	probes *startupProbes
	// shaper is the Shaper for boundary folds (turn-end, cold-cache). Set in
	// Start; nil in tests that do not call Start.
	shaper *agent.Shaper
	// Overflow counters for /context: rounds the endpoint ended for room, and
	// how many of those were answered by folding history. Guarded by noteMu
	// alongside the other session-level counters.
	overflowCuts        int
	overflowFolds       int
	lastDeliberation    deliberationCut           // the last round deliberation.go stopped
	systemTokens        int                       // system prompt + tool schemas; exact when the endpoint can tokenize
	systemParts         SystemBreakdown           // the same total, broken down and labelled exact/estimated
	systemGen           atomic.Int64              // the latest build of the system prompt: an exact count for an older one is dropped
	turnSeq             int                       // the root turns run, for the turn ledger (timings.go)
	turnTiming          atomic.Pointer[turnClock] // the running turn's ledger, to its first request
	tokenizerProbed     chan struct{}             // closed when the tokenizer discovery started with the session is done; nil when none was (probes.go)
	forcedCallsTotal    int                       // total forced tool calls injected this session
	notificationsLifted int                       // notifications delivered via liftQueued (smuggled)
}

func (h *Harness) SessionStats() (systemTokens, forcedCalls, notificationsLifted int) {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	return h.systemTokens, h.forcedCallsTotal, h.notificationsLifted
}

// startBackground lives in bgjob.go, with the job registry and the monitor.

// WarmUp asks, in the background, what Start reads late and costs a
// process to learn (`node --version`, 30-60ms): a host calls it as early
// as it knows a session will start, so Start does not wait for it.
func WarmUp() { go nodeTakesImport() }

// Start spawns the servers, waits for tool discovery, and builds the Session.
func Start(ctx context.Context, cfg Config) (*Harness, error) {
	// `node --version` (once a process) is read when exec's environment is
	// built, late in Start: asked now, it runs beside the work before it
	// (63 ms of an engine's start, 2026-12-11).
	go nodeTakesImport() // a no-op when WarmUp asked already
	cfg.StartClock.Begin("config")
	// The servers are the built-ins (or a caller's Go-level ones) under the
	// layered config files, under this session's own switches (mcpscope.go)
	// and the --rag/--lsp flags. A child takes its parent's resolved list
	// as given: it shares the parent's manager and switches nothing.
	servers := cfg.Servers
	var sessSw map[string]mcpserver.SessionServer
	extDir := cfg.ConfigDir
	if extDir == "" {
		extDir = cfg.Workspace
	}
	// Pinned: every reader of ConfigDir falls back to Workspace, and
	// Rehoist (/isolate) moves Workspace into a worktree; the config, and
	// the directory /isolate off goes back to, stay the checkout's.
	cfg.ConfigDir = extDir
	// Extensions: the bundled ones and the user's and project's manifests
	// (extension.go). Their servers join the base the files layer over.
	exts, extErrs := mcpserver.LoadExtensions(extDir)
	for _, e := range extErrs {
		log.Printf("dun: extension %v", e)
	}
	if cfg.Parent == nil {
		dir := extDir
		base := cfg.Servers
		if base == nil {
			base = mcpserver.DefaultServers(cfg.Workspace, cfg.RaglitHome)
		}
		base = mcpserver.ExtServers(base, exts)
		sessSw = mcpserver.LoadSessionServers(cfg.SessionFile)
		// unset global is off; once, keep what was on for being scripted
		if on, path, err := mcpserver.MigrateGlobalOn(base); err != nil {
			log.Printf("dun: servers' global switches not migrated: %v", err)
		} else if len(on) > 0 {
			log.Printf("dun: %s on at global in %s (they were on for being scripted)", strings.Join(on, ", "), path)
		}
		var err error
		servers, err = mcpserver.Resolve(dir, cfg.Workspace, cfg.RaglitHome, base, sessSw, cfg.AutostartOverride)
		servers = withoutDirServers(servers, cfg)
		if err != nil {
			return nil, err
		}
	}
	// A CHILD shares its parent's manager. Same worktree root means the same
	// servers answer the same questions, so spawning a second set would pay for
	// a second poly-lsp index and a second raglit ingest to get identical
	// answers. It also must not start or stop them: that is the parent's.
	//
	// The exception is the child's own instances (childOwn): a server with
	// instance agent, and, for a child isolated in a tree of its own, each
	// server keyed on {{workspace}}. They run in a manager of the child's,
	// under the same ids, so the tool names the model sees do not change.
	cfg.StartClock.Begin("session")
	mgr, ownsMgr := cfg.Parent.managerFor()
	var own map[string]bool
	if cfg.Parent != nil {
		servers, own = childOwn(cfg.Parent, cfg, servers)
	}
	store, err := openSessionStore(cfg.SessionFile)
	if err != nil {
		if ownsMgr {
			mgr.Close()
		}
		return nil, fmt.Errorf("dun: open session: %w", err)
	}
	store.onNotify = cfg.OnNotify
	store.onMetaNote = cfg.OnMetaNote
	// The engine writes the session's record (record.go): seeded or caught
	// up with the transcript here, before anything is appended.
	store.openRecord()
	h := &Harness{mgr: mgr, store: store, client: cfg.Client,
		onRetry: cfg.OnRetry, wake: make(chan struct{}, 16),
		cfg: cfg, specs: servers, sessSw: sessSw, exts: exts, extErrs: extErrs, lastErr: map[string]string{}, lastStart: map[string]time.Duration{}, starting: map[string]startMark{}, closed: make(chan struct{}),
		ownsMgr: ownsMgr, parent: cfg.Parent, agentID: cfg.AgentID,
		sideCalls: &sideCallStats{}, surfacing: &surfacingStats{}, cache: &cacheStats{},
		procs: &procstat.Sampler{}}
	store.onToolResult = h.deliverLifted
	if cfg.StepOf != "" && cfg.Parent == nil {
		h.stepTrack = &track{} // a step's child counts its own run (stepchild.go)
	}
	h.control.listChanged.delay = cfg.Waits.ListChanged
	// Every request's trace id (trace.go): a child's are its parent's ids.
	if cfg.Parent != nil {
		h.trace = cfg.Parent.trace.child(cfg.AgentID)
	} else {
		h.trace = newTracer(sessionOfFile(cfg.SessionFile))
	}
	// /effort's saved level (effort.go), unless this harness was given its
	// own: a child spawned with an effort keeps it, and does not save it.
	if cfg.Effort != "" {
		h.effort.Store(cfg.Effort)
		h.effortSrc.Store(orStr(cfg.EffortSource, "facets.main"))
	} else if l, saved := SavedEffort(); saved {
		h.effort.Store(l)
		h.effortSrc.Store(srcEffort)
	} else {
		h.effort.Store(l)
	}
	if cfg.Parent == nil {
		// /context config, saved for this model (window.go). Its budget
		// reaches the spend meter once the meter knows its currency: cmd/dun
		// applies it after seeding the session's spend, and at each usage
		// note (ApplyPendingModelBudget).
		applyContextConfig(savedContext(cfg.Endpoint))
	}
	// The window, the replay decision and the tokenizer, asked of the
	// provider now, beside the servers' start; Start waits for none of
	// them (adoptProbes, probes.go).
	probes := h.startProbes(ctx)
	// A resumed session's history is not this session's to act on: the
	// memory triggers look only at what arrives from here on.
	h.markTriggerScan()
	h.settleResume() // a settle owed when the session stopped (settle.go)
	h.untilResume()  // stop conditions, and a run under way (until.go)
	if cfg.Parent == nil {
		h.budgetLoad()      // the session budget, and a deadline it set (sessionbudget.go)
		h.applyCostBudget() // its cost on the meter
	}
	h.untilWrapAsk()
	h.pendingWrapAsk() // a question asked again after a restart (replay.go)
	// Saved output readable by path again, after a reboot wiped /tmp (isotmp.go).
	h.restoreIsoTmp()
	// Every response the engine's clients get reaches the root session's
	// round stats, and its stats ledger (roundstats.go). A child shares the
	// parent's meter and leaves the hook to it.
	if cfg.Parent == nil {
		h.rounds.ledger = cfg.StatsLedger
		if cfg.StatsLedger != nil {
			processCaps.ledger.Store(cfg.StatsLedger) // capability clamps (repairs.go)
		}
		if cfg.Spend != nil {
			cfg.Spend.SetRoundHook(h.noteRound)
			cfg.Spend.SetAttributor(h.attribution)
		}
	}
	// agentkit's repair notices and the tool results that are errors are
	// ledger lines, for a root and a sub-agent alike (repairs.go).
	store.setOnRecord(h.recordEntry)

	// Server→client push. Only the OWNER registers: a child shares its
	// parent's manager, and registering again would replace the parent's sink
	// with one pointed at the child's conversation. Must precede any
	// StartServer — handlers attach at spawn.
	if ownsMgr {
		mgr.SetNotificationHandler(h.noteServerNotification)
	}
	if len(own) > 0 {
		h.ownMgr, h.own = mcpmgr.NewManager(), own
		h.ownMgr.SetNotificationHandler(h.noteServerNotification)
	}

	// Autostart is best-effort by design: a missing binary or a server that
	// refuses to run is worth SAYING (it lands in Servers()[i].Err, which the
	// UI reports), but it is not worth refusing to start the session over. The
	// user can fix the binary and /rag on without losing the session.
	//
	// Every server starts in the background, all at once. The session waits
	// for them up to serverGrace: one that answers by then is in the
	// first prompt's server list, and one that does not — poly-lsp indexing
	// a big repo took a minute, a remote server behind a login gate burns
	// its whole discovery timeout — does not hold the session up. It joins
	// when it is up (mCPAnnounce), and OnServerStarted reports it.
	// Servers() says it is starting until then.
	var starting sync.WaitGroup
	for _, s := range servers {
		if !s.Autostart || (!ownsMgr && !own[s.ID]) {
			continue
		}
		h.markStarting(s.ID)
		// Every one, up to the grace: the prompt lists the servers as they
		// are once the session starts (mcpctl.go).
		starting.Add(1)
		go func() {
			defer starting.Done()
			span := cfg.StartClock.Span("server " + s.ID)
			err := h.startServer(ctx, s)
			span()
			var miss *mcpserver.MissingError
			// Not installed: the UI says it, once. Stopped by Close: nothing to say.
			if err != nil && !errors.As(err, &miss) && !errors.Is(err, errStartsClosed) {
				log.Printf("dun: %s did not start: %s", s.ID, mcpserver.Redact(s, err.Error()))
			}
			if cfg.OnServerStarted != nil && ownsMgr { // the session's servers, not a child's
				cfg.OnServerStarted(s.ID, err)
			}
		}()
	}
	cfg.StartClock.Begin("built-in servers")
	// Measured 2026-11-24: a slow poly-lsp takes the whole grace, 1.5s of a
	// 1.76s start. Not moved to the first turn: code that runs while a
	// built-in starts (the code guard, index-anyway) counts on the session
	// not existing until the grace is over.
	waitGrace(&starting, h.serverGrace())
	cfg.StartClock.Begin("tools: the session's shaping")
	// Carry the client's own retry narration out to the UI. Without this the
	// waiting is only ever logged, and a TUI's log is not on screen.
	applyRetryPolicy(cfg.Client)
	wireRetry(cfg.Client, h.clientRetry, h.noteTicket)

	// The window is subtracted from all session long: the prompt's budget on
	// every build, the response's cap on every round. It was asked for with
	// the probes above and is not waited for here: the first prompt build is
	// the first thing that needs it, and it waits for the probes' answers
	// (awaitProbes) before ensureWindow. A slow endpoint (4.8 s on one start,
	// 2026-12-27) delays the first request, not the session's open. When the
	// endpoint cannot say yet, it is asked again as the session runs: see
	// ensureWindow for why one missed request must not disarm a whole session.

	// Context shaping. The Shaper's algorithm is a LADDER, and every rung needs
	// its own policy field — setting BudgetTokens alone disables the cheap rungs
	// and leaves only the expensive one:
	//
	//   0. pristine tail   PreserveLastMessages / PreserveLastToolCalls
	//   1. LOD stubs       LODTruncateAboveChars  (render-time; no writes)
	//   2. compaction      runs ONLY if LOD still leaves it over budget
	//
	// Measured the hard way: a policy with only BudgetTokens set skipped rungs 0
	// and 1, so every build compacted and preserved nothing — 11 entries
	// survived from 97 tool calls, and rewriting the prefix each turn
	// invalidated the KV cache for 8.5x the processed tokens and 3x the wall
	// clock.
	//
	// LODTruncateAboveChars is the important one here: tool results ARE the
	// context in a coding agent (measured: 122k of a 180k window, one gradle log
	// 19.8k chars). Stubbing older oversized results is render-time and lossless
	// on disk, and it is what keeps compaction from ever being needed.
	shaper := &agent.Shaper{
		// Store is set below to the store as the Shaper reads it: old large
		// bash results stubbed (bashstub.go).
		Runner: cfg.Client,
		// Not agentkit's CharsByFour default: on this endpoint's own traffic
		// that is 31% low, which puts the shape target above the whole window
		// and makes every rung below unreachable. See internal/tokenmeter.
		Estimate: &h.meter,
		Policy:   shaperPolicy(h.windowTokens(), cfg.FoldUserIntoToolResult),
		// Compaction is bookkeeping, not model work: stop the turn's budget
		// clock for the fold so a slow endpoint + a long compaction cannot run
		// the turn past its budget mid-fold and cancel the worker with a bare
		// "context canceled". Set by the host (cmd/dun) from its turn clock;
		// nil (one-shot / no clock) means the fold runs on the budget as-is.
		// foldPause also says the fold has begun (OnCompacting).
		Pause: h.foldPause,
		// Which end of an old, oversized result its stub keeps. exec output
		// opens with what failed and closes with the verdict and [exit:N]; a
		// head-only stub drops the line that says whether it passed (aw4
		// measured this on its suite runs). Every other tool keeps the head.
		ToolLOD: toolLOD(),
		// Stub the older copy of a read made again — once, just before a fold,
		// when the prefix is rewritten anyway. See rehead.go.
		Rehead: h.rehead,
		// A fold thinks nothing and is told the session's state and what is
		// in flight; its summary is sized by agentkit to the fold (fold.go).
		// What a fold deletes stays searchable in dund's sessions index
		// (sessionindex_dund.go); nothing is put without a dund link.
		Index: lateSessionIndex{h},
	}
	shaper.Store = h.shaperStore(shaper)
	h.foldWire(shaper)
	shaper.Runner = h.traced("fold", shaper.Runner)
	h.shaper = shaper
	h.probes = probes
	go h.adoptProbes(probes) // the window and the replay decision, as they answer
	// A sub-agent's first user message IS its task (the parent's brief), so it
	// must survive folds. Not for a root session: its first message may be
	// "hi" or a pasted log, and a pinned entry rides every round for good.
	shaper.Policy.PinFirstUser = h.isChild()
	// The turn's ask survives a tool-heavy fold: without this the tail fills
	// with tool entries and the user message is summarized (fold.go keeps a
	// copy in the plan and the summary; this keeps it verbatim).
	shaper.Policy.PinLatestUser = true
	// The turn's reasoning goes back within its tool loop when the model's
	// capability says so, never across user turns (replayreasoning.go;
	// Carl 2026-12-07). ReplayReasoning is set from the probes' answer
	// (adoptProbes).
	// Old media: a label, read back by its media:<hex> (mediapolicy.go).
	setMediaStub(&shaper.Policy)
	shaper.Policy.MediaReadTool = toolRead // dun's read tool; file_read is not one of its tools
	sess := &agent.Session{
		// agentkit derives prompt_cache_key from it: one shared value would put
		// every dun session on one endpoint in one cache slot.
		SessionID: h.cacheSessionID(),
		// dun writes the {OUTPUT} convention itself, shorter (systemSlots).
		OmitSlotInstructions: true,
		OnCompactionComplete: h.noteCompaction,
		// A call a cancel skipped says who stopped the turn (interrupt.go).
		UnrunResult: unrunResult,
		// Images in a tool result, for a model that cannot read them (toolmedia.go).
		PrepareToolResult: h.prepareToolResult,
		Store:             store,
		Runner:            h.teeTurn(cfg.Client, cfg.OnReasoning),
		OnAssistantToken:  cfg.OnToken,
		OnUsage:           h.noteUsage,
		MaxTurns:          h.turnLimit(),
		Build:             measuredBuild(shaper, h),
		ToolFormat:        toolFormat(),
		// The same estimator the Shaper uses, so `Active` and the budget cannot
		// disagree about how big the context is.
		Estimate: &h.meter,
		// The caps applyGeneration writes on every round. Non-nil from the start
		// so the Session has something to copy; the values arrive with the first
		// build, which runs before the first request.
		ChatOpts: &llm.ChatOpts{},
		// finish_reason=length: decide between shedding history and telling the
		// model what it hit. See overflow.go.
		OnOverflow: h.onOverflow,
		// Where the turn would end: a check, or the open plan (idlecheck.go).
		OnIdle: h.onIdle,
		// Why the Turn stopped: the outcome of each repair it ran, and a
		// MaxTurns cut, in the rounds ledger (repairs.go).
		OnTurnEnd: h.noteTurnEnd,
		// A round the provider ended with a failure finish_reason is resent;
		// each resend shows as a retry line (retry.go providerFailNote).
		OnProviderFailRetry: func(r agent.ProviderFailRetry) {
			h.noteRoundEvent(RoundEvent{Kind: "provider_fail_retry", Finish: r.FinishReason, NativeFinish: r.NativeFinishReason,
				Attempt: r.Attempt, Max: r.Max, WaitMS: r.Wait.Milliseconds(), Trace: h.trace.Last()})
			h.retry(providerFailNote(r))
		},
	}
	// $DUN_HARNESS in exec's environment, and the file it names written
	// before the first request (harnessinfo.go).
	// The session's control socket and token (ctl.go), before exec's
	// environment names them.
	cfg.StartClock.Begin("tools: control socket")
	if err := h.start(); err != nil {
		if ownsMgr {
			mgr.Close()
		}
		return nil, err
	}
	// withExecEnv reads the backend under srvMu (mcpxBase), and a server
	// that came up in the grace may be announcing already.
	cfg.StartClock.Begin("tools: exec environment")
	ex := h.withExecEnv(h.cfg.Exec)
	h.srvMu.Lock()
	h.cfg.Exec = ex
	h.srvMu.Unlock()
	cfg.StartClock.Begin("tools: harness info")
	h.writeHarnessInfo()
	// Tools, Dispatch, System and Preparer all depend on WHICH servers are
	// running, and that changes mid-session (/rag on, /lsp off). applyTools
	// owns those four fields; nothing else may set them.
	//
	// The Session is published under turnMu: a server still starting in the
	// background rebuilds the tools from its own goroutine, under the same
	// lock, and must see either no Session or this one.
	h.loadWorn() // the worn skills, before the first system prompt (skillwear.go)
	h.turnMu.Lock()
	h.Session = sess
	h.applyPending.Store(false)
	cfg.StartClock.Begin("tools") // the tool list and the system prompt
	h.rebuildTools()
	h.turnMu.Unlock()
	if h.applyPending.Load() { // a server came up while the lock was held
		h.applyTools()
	}
	cfg.StartClock.Begin("index")
	// The workspace into dund's code and docs indexes, in the background
	// (codesearch.go); again at each turn end.
	h.codeReindex()
	// Folded history written while dund was down, and forgets it did not
	// take (sessionindex_dund.go): at start and on resume, in the background.
	if !h.isChild() {
		if x := h.sessionIndex(); x != nil {
			x.startSync()
		}
	}
	// Children of a resumed session are gone as processes but their transcripts
	// are not. Register them (restarted, in a session that persists; else
	// stopped) and SAY so — a model that spawned an agent last session must
	// not assume it is still working.
	cfg.StartClock.Begin("sub-agents")
	if !ownsMgr {
		return h, nil // a child does not have children: depth stays at 1
	}
	// Once, at start: which children came back, and how.
	if note := h.restoredAgentsNote(h.restoreAgents()); note != "" {
		h.Aside(note)
		h.agentsChanged()
	}
	// What dun is in this session, for dun session <id> info (harnessinfo.go).
	// Not on a goroutine: a write landing after the caller closed the session
	// (a test's temp dir removed) fails its cleanup.
	h.writeHarnessInfo()
	h.netWaitResume() // a wait for the network the last engine left on (netwait.go)
	cfg.StartClock.End()
	return h, nil
}

// Ask injects a user message and runs the tool loop to completion.
//
// Sending a message is also how a user RESUMES a session that died on the
// provider: prepareTurn runs first, so an interrupted tool call is paired off
// before the new message is appended (appending it between a call and its result
// would be the one order the provider rejects), and the turn then retries the
// transport for as long as the policy allows.
func (h *Harness) Ask(ctx context.Context, task string) (agent.TurnResult, error) {
	return h.AskAs(ctx, NewMessageID(), task)
}

// AskAs is Ask for a message whose id the caller gave out already (the user
// event's): the entry it becomes keeps it, so history names it the same.
func (h *Harness) AskAs(ctx context.Context, id, task string) (agent.TurnResult, error) {
	// A message dun or dund sent in the person's place ("[automatic] …")
	// is an automatic turn. A [loop] or [scheduled] firing is the person's
	// earlier word: no settle.
	origin := textOrigin(task)
	if origin == originUserSet {
		task = loopText(task) // a loop's bracket names dunctl loop (loop.go)
	}
	person := origin == originPerson
	if person {
		h.planGoal(task) // the plan's goal, from the first message (planfile.go)
	}
	h.beginTurnClock() // the turn's work before its first request, timed (timings.go)
	ctx, end := h.interruptible(ctx)
	defer end()
	h.clearBudgetNotes()
	if person {
		h.personMsgs.Add(1)
		h.netWaitCancel() // their message runs; it is not waited on (netwait.go)
	}
	if person {
		h.appendTurnOutcome(task) // the previous turn's outcome, with this message as the reaction
		h.tdPerson(task)          // did it skip the questions (taskdriver.go)
	}
	st := h.settleBegin(person)
	h.turnBegin(origin)
	if person { // a turn the person starts archives; dun's and dund's messages (the rename nudge, a resolution) do not (docs/taskplan.md "Archive")
		h.turnPhase("plan archive")
		h.planAutoArchive(ctx)
	}
	h.turnPhase("prepare turn")
	h.prepareTurn(ctx)
	h.turnPhase("turn ledger")
	h.ledgerBegin()
	h.turnPhase("the message into the session")
	h.store.publish(agent.Entry{
		ID: id, Kind: agent.KindUser, Content: task, CreatedAt: time.Now().UnixNano(),
	})
	h.turnPhase("turn start")
	res, err := h.turnThenTriggers(ctx)
	h.settleEnd(person, st, err)
	res, err = h.finishInterrupt(ctx, res, err)
	h.untilTurnEnd(res, err)
	h.skillAfterTurn(ctx, err)
	h.ledgerEnd(ctx, err)
	h.netWaitAfter(err)
	return res, err
}

// turnThenTriggers runs a turn, then — in the background, once the turn has
// let go of turnMu — the memory triggers over what it added.
func (h *Harness) turnThenTriggers(ctx context.Context) (agent.TurnResult, error) {
	if err := h.budgetRefusal(); err != nil { // the model's spend budget is reached (window.go)
		return agent.TurnResult{}, err
	}
	res, err := h.runTurnWithRescue(ctx, h.Session.Turn)
	if h.store.anySuspended() {
		// The engine's stop cut a question: the call waits for the next
		// engine with no result, so nothing may fold or follow (replay.go).
		return res, ErrSuspended
	}
	err = h.describeTurnError(err) // an empty reply or a stall, said plainly (turnerrors.go)
	h.noteEmptyReply(err)
	h.noteTurnError(ctx, err) // <session>.errors.jsonl, for dun errors (turnerrors.go)
	// The turn's edits into the code and docs indexes (codesearch.go), with
	// or without an error: a failed turn can have written files too.
	h.codeReindex()
	if err == nil {
		// Turn-end boundary fold: the prompt is over 0.7 × the shape target
		// and nothing is in flight, so fold the earlier turns now, keeping
		// the cached prefix intact. The mid-turn budget fold remains as the
		// safety rung.
		h.turnEndBoundaryFold(ctx)
		// Not the turn's ctx: the caller cancels it once the turn returns,
		// which is before the fork has started (live, every trigger failed
		// "context canceled").
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), triggerTimeout)
		h.triggerWg.Add(1)
		go func() {
			defer h.triggerWg.Done()
			defer cancel()
			if msg := h.checkMemoryTriggers(fctx); msg != "" {
				h.Aside("[memory] " + msg)
				if h.cfg.OnMemoryTrigger != nil {
					h.cfg.OnMemoryTrigger(msg)
				}
			}
		}()
	}
	return res, err
}

// WaitTriggers blocks until every turn-end memory-trigger goroutine has
// finished. Safe to call: each goroutine is bounded by triggerTimeout.
func (h *Harness) WaitTriggers() {
	h.triggerWg.Wait()
}

// Close shuts down the MCP servers.
// Close stops this harness's children, then its servers.
//
// Children first, and unconditionally: a session that ends KILLS them (see
// docs/decisions.md, "Sub-agents"), and a child left running after its parent's servers are
// gone would keep working against tools that no longer answer.
func (h *Harness) Close() {
	h.markClosed()
	h.infoMu.Lock()
	h.infoClosed = true // writeHarnessInfo writes nothing from here on
	h.infoMu.Unlock()
	h.settleClose()
	h.netWaitClose()
	h.end()             // the plan's result file (import.go)
	h.spawnQueueClose() // nothing queued starts now (agentlimits.go)
	h.box.close()       // no box's check-in from here on (box.go)
	h.closeAgents()
	h.close() // the control socket (ctl.go)
	// The sub-agents' starts (spawnQueueClose gave them up) end here,
	// bounded as closeAgents is: a start that ignores its ctx (one did, for
	// days: agentlimits.go) must not hang Close. Then what a plan change
	// began off its caller's, unbounded, and the rounds still waiting for
	// their trace id are written: nothing of this session's is written
	// after Close.
	if !h.spawnWork.CloseWithin(agentCloseGrace) {
		logGoroutines(fmt.Sprintf("Close: a sub-agent's start still runs after %s", agentCloseGrace))
	}
	h.bg.Close()
	if !h.isChild() && h.trace != nil {
		h.trace.hub.close()
	}
	// A sync of folded history in flight gets a moment, so a one-shot run
	// that folded does not exit before its spans reach dund.
	if !h.isChild() && h.sessIdx != nil {
		h.sessIdx.wait(sessionSyncGrace)
	}
	// Starts still in flight are cancelled and waited for before the managers
	// close: a server not yet in a manager would outlive the harness.
	h.startsClose()
	// The shell this harness owns. A child's is its own (see childConfig), so
	// closing it here does not touch the parent's.
	if hs, ok := h.cfg.Exec.(*HostShell); ok {
		hs.Close()
	}
	// A child does not own the manager it borrowed. Closing it here would stop
	// the servers out from under the parent that lent them. Its own instances
	// are its own: they stop with it (a shared one's client is released).
	if h.ownsMgr {
		h.mgr.Close()
	}
	if h.ownMgr != nil {
		h.ownMgr.Close()
	}
}

// managerFor gives a child its parent's manager, or a root a fresh one. The
// bool is whether the caller OWNS it, which is what decides who may close it.
// A child's own instances are in a manager of its own (Harness.ownMgr).
func (h *Harness) managerFor() (*mcpmgr.Manager, bool) {
	if h == nil {
		return mcpmgr.NewManager(), true
	}
	return h.mgr, false
}

// Reset clears the session store, starting a fresh conversation log,
// and returns the new conversation's id: the one the session now
// carries. The bump comes after store.Reset has moved the transcript
// aside, so the cleared conversation keeps its entries beside the
// session while the new one starts under a new id.
func (h *Harness) Reset() string {
	h.settleCancel() // a settle owed to the cleared conversation must not fire on the new one
	h.untilClearReset()
	old := h.ConversationID()
	if cleared := h.store.Reset(); cleared != "" && old != "" {
		h.noteMu.Lock()
		if h.clearedFiles == nil {
			h.clearedFiles = map[string]string{}
		}
		h.clearedFiles[old] = cleared
		h.noteMu.Unlock()
	}
	h.clearAsk() // the ask belonged to the conversation just cleared
	return h.bumpConversation()
}

// bumpConversation records the next conversation for this session and
// returns it; a session with no file-backed id keeps the derived id.
func (h *Harness) bumpConversation() string {
	if h.cfg.SessionFile == "" {
		return FirstConversationID(h.SessionID())
	}
	return BumpSessionConversation(h.cfg.Workspace, h.SessionID())
}

// ConversationID is the conversation this session is in now: the id
// its meta carries, or the first id derived from the session id when
// it has never been cleared (or its meta predates conversation ids).
func (h *Harness) ConversationID() string {
	if h == nil {
		return ""
	}
	if h.cfg.SessionFile == "" {
		return FirstConversationID(h.SessionID())
	}
	return SessionConversationID(h.cfg.Workspace, h.SessionID())
}

// HistoryForConversation is the history to offer under conversation
// id: the session's entries when id is the conversation it is in now,
// nothing otherwise. Entries belong to the conversation that wrote
// them, so a cleared conversation's entries are not offered under the
// id that replaced it (or vice versa).
func (h *Harness) HistoryForConversation(id string) []HistoryItem {
	if id == "" || id != h.ConversationID() {
		return nil
	}
	return h.History()
}

// ExecBackend returns the current exec backend.
func (h *Harness) ExecBackend() ExecBackend {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return h.cfg.Exec
}

// Workspace returns the workspace directory.
func (h *Harness) Workspace() string {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return h.cfg.Workspace
}

// configDir is where this session's config files are looked for.
func (h *Harness) configDir() string {
	if h.cfg.ConfigDir != "" {
		return h.cfg.ConfigDir
	}
	return h.cfg.Workspace
}

// Mounts are the extra local paths this session was started with — the go.mod
// replace directives and any dun.json `mounts` entries, already resolved to
// absolute source paths.
//
// Exposed because a worktree created MID-SESSION needs the same list the one
// created at startup got. Reusing the resolved list rather than re-loading it
// is what keeps the symlinks in the worktree parent and the Docker volume
// mounts describing the same set: two loads of the same config can disagree if
// a file changed underneath, and then a build works in one isolation tier and
// not the other.
func (h *Harness) Mounts() []mcpserver.MountSpec {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return h.cfg.ExtraMounts
}

// Worktree returns the current worktree (may be nil).
func (h *Harness) Worktree() *Worktree {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return h.cfg.Worktree
}

// AskUser puts a question to the human attached to this session and returns
// their answer. It is the ask_user tool's path, exposed for the parts of the
// COMMAND layer that need a decision (/worktree commit showing a message before
// it writes it) rather than a turn.
//
// CALLER BEWARE: this blocks until the human answers, and in the -p/TUI engine
// the goroutine that reads control commands is the same one that reads answer
// events. Calling this from a control-command callback deadlocks — run it on
// its own goroutine. See setCtrlCmd in cmd/dun/main.go.
func (h *Harness) AskUser(ctx context.Context, question string, options []string, noCustom bool, recommended string) (string, error) {
	h.srvMu.Lock()
	ask := h.cfg.Ask
	h.srvMu.Unlock()
	if ask == nil {
		return "", fmt.Errorf("nobody to ask — this session has no human attached")
	}
	var rec []string
	if recommended != "" {
		rec = []string{recommended}
	}
	return ask(ctx, question, options, false, noCustom, rec)
}

// Home is the directory the session works in when it is in place: the
// developer's checkout (Config.ConfigDir), not a worktree it moved into.
// /isolate off goes back here.
func (h *Harness) Home() string {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return h.configDir()
}

// NoDir reports a session attached to no directory (dun --no-dir).
func (h *Harness) NoDir() bool { return h.cfg.NoDir }

// ToolNames lists the agent's tool names (MCP tools + the built-in exec), sorted.
//
// Read from the snapshot rebuildTools leaves, not from Session.Tools: a
// server that comes up late rebuilds the tools on its own goroutine while
// a client is asking.
func (h *Harness) ToolNames() []string {
	if p := h.toolNames.Load(); p != nil {
		return slices.Clone(*p)
	}
	return nil
}
