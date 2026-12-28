package harness

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// nudges.go — the registry of every cue dun injects into a conversation
// (docs/nudges.md, USER 2026-11-27). One table: each nudge's stable name,
// what it says and when, its knobs and whether it may be turned off. The
// text stays next to its trigger; this file is the index and the config.
//
// Two kinds of entry:
//   - a cue (Fixed false): advice dun adds on a signal. It has an on/off
//     and knobs, set by config.json's "nudges" (dunconfig.NudgeSetting), and
//     the flags and env vars that predate the registry.
//   - a notice (Fixed true): a fact the model needs to go on (a job ended,
//     the tool set changed, a fold dropped what was running). Listed so the
//     table is complete; always on, no knobs here.
//
// Precedence, the highest that says something wins:
//
//	on:    a fixed notice > the default preset > a flag > an env var > the file > the default
//	knobs: a flag (or /context config) > an env var > the file > the default
//
// A knob marked ZeroOff turns its nudge off at 0, from any source but the
// default: --plan-nudge-rounds 0, DUN_PLAN_NUDGE_ROUNDS=0, "rounds": 0.
// A positive value from a flag or env var turns it on, over the file's
// "on": false.
//
// Each cue's state is resolved at the call (nudgeAt), not once at Start: an
// env var is read where it was read before the registry, so nothing that
// set one mid-session (a test) sees a change; the file is read as it is
// now (Config.Live), so an edit applies to a running session.

// The sources of a value, as dun nudges prints them.
const (
	NudgeSrcDefault = "default"
	NudgeSrcFile    = "file"
	NudgeSrcEnv     = "env"
	NudgeSrcFlag    = "flag"
	NudgeSrcContext = "context" // /context config, per model (window.go)
	NudgeSrcProfile = "profile" // the session profile's preset (nudges)
	NudgeSrcFixed   = "fixed"   // a notice: always on
	NudgeSrcLimit   = "limit"   // a limit: always in force, its knobs set it
	NudgeSrcSession = "session" // /limits in this session (agentlimits.go)
)

// NudgeKnob is one setting of a nudge.
type NudgeKnob struct {
	Name    string
	Unit    string // rounds, chars, tokens, calls, ms, percent, bool
	Default int
	Desc    string
	// Env is the env var that sets it ("" none); ParseEnv reads its value
	// (nil: a whole number ≥ 0), false when the value is ignored.
	Env      string
	ParseEnv func(string) (int, bool)
	// Flag is the value a flag (or /context config) set on cfg, and its
	// source; "" when not set.
	Flag    func(cfg *Config) (int, string)
	ZeroOff bool // 0 turns the nudge off
	// Min and Max bound a set value (0: no bound): one outside is clamped,
	// with a warning, and dun nudges set refuses it.
	Min, Max int
}

// NudgeDef is one nudge.
type NudgeDef struct {
	Name    string
	Desc    string // what the model is told
	Trigger string // when
	Where   string // the file that holds its text and trigger
	Fixed   bool   // a notice: always on
	// Limit: a limit (agents, jobs; agentlimits.go), not a cue: always in
	// force, its knobs are the setting; "on" is not used. /limits sets a
	// knob for the session, above every other source.
	Limit bool
	Off   bool   // off by default
	OnEnv string // an env var that turns it on at "1", off at any other value
	// OffEnv is an env var that turns it off at 0, false, off or no; it
	// is above the default preset (DUN_PLAN_ADVANCE=0).
	OffEnv string
	Knobs  []NudgeKnob
}

// The registry's names, for the call sites.
const (
	nudgePlanLine     = "plan-line"
	nudgeRecapRepeat  = "recap-repeat"
	nudgeRecapLarge   = "recap-large"
	nudgeRecapWindow  = "recap-window"
	nudgeWholeRead    = "whole-read"
	nudgeTurnLimit    = "turn-limit-warn"
	nudgeBudget       = "budget-notice"
	nudgeSettle       = "settle"
	nudgeDeadline     = "deadline"
	nudgeMidTurn      = "mid-turn-reply"
	nudgeLoopGuard    = "loop-guard"
	nudgeNearLoop     = "near-loop"
	nudgeCd           = "cd-nudge"
	nudgeEffortStepUp = "effort-step-up"
	nudgeDeliberation = "reply-deliberation"
	NudgeMemoryTrig   = "memory-trigger"
	nudgeFoldRestore  = "fold-restore"
	nudgeClearKept    = "clear-kept"
	nudgeToolSetDelta = "tool-set-delta"
	nudgeSkills       = "skills-changed"
	nudgeIndexFail    = "index-failure"
	nudgePlanAdvance  = "plan-advance"
	nudgeConduct      = "conduct"
	nudgeAgents       = "agents"
	nudgeJobs         = "jobs"
	nudgeBox          = "box"
	nudgePlans        = "plans"
	nudgeProbe        = "probe-handoff"
	nudgeJustDoIt     = "just-do-it"
	nudgeTrack        = "offer-track"
)

// envCount is ParseEnv for a whole number ≥ 0.
func envCount(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}

// envBool is ParseEnv for a switch: 1, true, on, yes are 1; 0, false, off,
// no are 0.
func envBool(s string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes":
		return 1, true
	case "0", "false", "off", "no":
		return 0, true
	}
	return 0, false
}

// envMs is ParseEnv for a duration (DUN_SETTLE_DELAY=2m), in ms.
func envMs(s string) (int, bool) {
	d, err := time.ParseDuration(s)
	ms := int(d / time.Millisecond)
	if d > 0 && ms == 0 {
		ms = 1 // under a millisecond is still on
	}
	return ms, err == nil && d >= 0
}

// Nudges is the registry, in the order dun nudges prints it.
var Nudges = []NudgeDef{
	{Name: nudgePlanLine, Where: "plan.go",
		Desc:    "[plan] the open plan nodes",
		Trigger: "a turn starts, or the main agent's plan changes (main agent)"},
	{Name: nudgeRecapRepeat, Where: "recap.go",
		Desc:    "Context note: you have called a tool N times in a row; recap it",
		Trigger: "calls identical-tool calls in a row whose results cost cost_chars",
		Knobs: []NudgeKnob{
			{Name: "calls", Unit: "calls", Default: repeatCalls, Desc: "calls of one tool in a row"},
			{Name: "cost_chars", Unit: "chars", Default: repeatWorthRemoving, Desc: "what the run's results must cost"}}},
	{Name: nudgeRecapLarge, Where: "recap.go",
		Desc:    "Context note: a large result earlier in this turn is still in context; recap it",
		Trigger: "a tool call after a result of chars in the same turn",
		Knobs:   []NudgeKnob{{Name: "chars", Unit: "chars", Default: largeResultChars, Desc: "a result this large"}}},
	{Name: nudgeRecapWindow, Where: "recap.go",
		Desc:    "Context note: the context is ~N tokens, its 3 largest items this turn, and this turn's results by tool; recap them",
		Trigger: "the window reaches tokens, with an item of min_item_chars this turn; again after growth more if the largest item is another, else after a quarter more",
		Knobs: []NudgeKnob{
			{Name: "tokens", Unit: "tokens", Default: recapNudgeTokens, Desc: "window size (/context config --recap-nudge)",
				Flag: func(*Config) (int, string) {
					if n := ctxOverride.recapNudge.Load(); n > 0 {
						return int(n), NudgeSrcContext
					}
					return 0, ""
				}},
			{Name: "growth", Unit: "tokens", Default: recapNudgeGrowth, Desc: "growth before it is said again"},
			{Name: "min_item_chars", Unit: "chars", Default: recapMinItem, Desc: "the largest item's size, under which nothing is said"}}},
	{Name: nudgeWholeRead, Where: "wholeread.go",
		Desc:    "This read is N tokens; take what you need, then recap it",
		Trigger: "a whole-file read over tokens is served",
		Knobs: []NudgeKnob{{Name: "tokens", Unit: "tokens", Default: wholeSmallTokens,
			Desc: "a read this large gets the cue (the refusal's limit stays the default)"}}},
	{Name: nudgeTurnLimit, Where: "turnlimit.go",
		Desc:    "[turn limit] N of this turn's rounds are used; write your result now (also a system prompt line)",
		Trigger: "the turn reaches warn_pct of the tool-call round limit, once a turn",
		Knobs: []NudgeKnob{{Name: "warn_pct", Unit: "percent", Default: turnLimitWarnPct,
			Desc: "share of the limit; the system prompt quotes the round"}}},
	{Name: nudgeBudget, Where: "budget.go",
		Desc:    "[dun] this turn has used its time budget; finish or checkpoint now",
		Trigger: "a turn's --budget is spent (the cut comes after the grace either way)"},
	{Name: nudgeSettle, Where: "settle.go", Off: true, // Carl 2026-12-18: off; it woke a main agent waiting on an ask (decisions.md)
		Desc:    "[settle] the user has been away; compare, finish, then end with a status (a turn of its own)",
		Trigger: "delay_ms after the person's turn that used tools, while plan work is stalled or blocked or news unread, with no reply or presence (main agent, interactive)",
		Knobs: []NudgeKnob{{Name: "delay_ms", Unit: "ms", Default: int(defaultSettleDelay / time.Millisecond), ZeroOff: true,
			Env: "DUN_SETTLE_DELAY", ParseEnv: envMs,
			Flag: func(c *Config) (int, string) {
				switch d := c.SettleDelay; {
				case d < 0:
					return 0, NudgeSrcFlag
				case d > 0:
					return max(int(d/time.Millisecond), 1), NudgeSrcFlag
				}
				return 0, ""
			},
			Desc: "the wait (--settle-delay)"}}},
	{Name: nudgeDeadline, Where: "deadline.go",
		Desc:    "[deadline] <X> left of <D>, with advice (also a system prompt line); in effect only with a deadline (--deadline, DUN_DEADLINE, /limits deadline)",
		Trigger: "the session's clock crosses a warn percentage of the deadline, at the next round boundary, once each; past it, one notice, then calls are not run (sub-agents get the parent's remaining time less 10%)",
		Knobs: []NudgeKnob{
			{Name: "warn1", Unit: "percent", Default: 50, Desc: "first warning, share of the time used (0: none)"},
			{Name: "warn2", Unit: "percent", Default: 75, Desc: "second warning: finish the step"},
			{Name: "warn3", Unit: "percent", Default: 90, Desc: "third warning: stop exploring"}}},
	{Name: nudgeMidTurn, Where: "midreply.go",
		Desc:    "The person asked you something mid-turn; reply to them now.",
		Trigger: "the round after a mid-turn delivery wrote no text"},
	{Name: nudgeLoopGuard, Where: "loopguard.go",
		Desc:    "ERROR: this call was NOT run (byte-identical repeat); a refusal in place of the result",
		Trigger: "repeats identical calls in a row; at repeats+ask_after the person is asked",
		Knobs: []NudgeKnob{
			{Name: "repeats", Unit: "calls", Default: defaultLoopRepeats, ZeroOff: true, Env: "DUN_LOOP_REPEATS",
				Desc: "identical calls refused at"},
			{Name: "ask_after", Unit: "calls", Default: loopAskAfter, Desc: "further refusals before the person is asked"}}},
	{Name: nudgeNearLoop, Where: "nearloop.go",
		Desc: "[loop] your last N calls were near-copies with the same output; reason about why, then one different experiment or another approach; " +
			"at 2×calls again, firmer, and the effort steps up; from 3×calls a near-copy is NOT run",
		Trigger: "calls calls in a row, each like one of the 4 before it (same tool, arguments and result at least similarity alike)",
		Knobs: []NudgeKnob{
			{Name: "calls", Unit: "calls", Default: defaultNearLoopCalls, ZeroOff: true, Env: "DUN_NEAR_LOOP",
				Desc: "near-copies in a row that give the note"},
			{Name: "similarity", Unit: "percent", Default: defaultNearLoopSimilarity, Min: 50, Max: 100,
				Desc: "how alike arguments and results must be (token-set Jaccard)"}}},
	{Name: nudgeCd, Where: "execcd.go",
		Desc:    "Each exec starts in the project dir; cd'ing into it is not needed",
		Trigger: "an exec command that cd's into the dir it starts in, up to max lines a session",
		Knobs:   []NudgeKnob{{Name: "max", Unit: "lines", Default: cdNudgeMax, Desc: "lines a session (a fold or recap allows more)"}}},
	{Name: nudgeEffortStepUp, Where: "effortctl.go",
		Desc:    "(silent) the request's effort one level up; no text is sent",
		Trigger: "after failed tool results in a row, until the step changes",
		Knobs: []NudgeKnob{
			{Name: "after", Unit: "results", Default: stepUpAfter, Desc: "failed results in a row"},
			{Name: "notify", Unit: "bool", Default: 0, Desc: "tell the model (not wired: no text yet)"}}},
	{Name: nudgeDeliberation, Where: "deliberation.go",
		Desc: "dun stopped your last reply after N tokens of working-out with no thinking and no tool call; it stays in context: " +
			"act on it now (the round is stopped and run again with this)",
		Trigger: "a round streams pct of its output cap as reply text with no reasoning and no tool call",
		Knobs: []NudgeKnob{{Name: "pct", Unit: "percent", Default: defaultDeliberationPct, ZeroOff: true, Max: 100,
			Env: "DUN_REPLY_DELIBERATION_PCT", Desc: "share of the round's output cap"}}},
	{Name: nudgePlanAdvance, Where: "advance.go", Off: true, OffEnv: "DUN_PLAN_ADVANCE",
		Desc:    "[plan] step N is now yours: <title> · effort; a hand-off recommendation for a low or medium step",
		Trigger: "a plan change leaves the parent with no [>] step and one is ready",
		Knobs: []NudgeKnob{{Name: "handoff", Unit: "bool", Default: 1, Env: "DUN_PLAN_HANDOFF", ParseEnv: envBool,
			Desc: "1: the notice for a low or medium step offers the hand-off (dunctl agent run --step N); 0: it does not (the parent works every step)"}}},
	{Name: nudgeConduct, Where: "conduct.go", Off: true, OnEnv: "DUN_CONDUCT",
		Desc:    "[conduct] a step's report with dun's join of it (check, files, deviations) and how to close or reopen; every step closed: verify the goal",
		Trigger: "--conduct or DUN_CONDUCT=1: every ready step goes to a sub-agent; a child's run ends",
		Knobs: []NudgeKnob{{Name: "max", Unit: "agents", Default: 1, Env: "DUN_CONDUCT_MAX",
			Flag: func(c *Config) (int, string) {
				if c.ConductMax > 0 {
					return c.ConductMax, NudgeSrcFlag
				}
				return 0, ""
			},
			Desc: "sub-agents at once (more than 1 needs an isolation other than shared)"}}},
	{Name: nudgeAgents, Where: "agentlimits.go", Limit: true,
		Desc: "queued: N running (limit M); it starts when one finishes (then the start is a notice); past notice_chars, " +
			"K more sub-agents finished: dunctl agent ls; at budget a spawn is refused",
		Trigger: "a sub-agent spawn (dunctl agent run, the agent tool, the conductor); a parent turn's sub-agent notices",
		Knobs: []NudgeKnob{
			{Name: "max", Unit: "agents", Default: defaultAgentsMax, Env: "DUN_AGENTS_MAX",
				Desc: "sub-agents running at once (0 is read as 1); conduct.max is clamped to it"},
			{Name: "notice_chars", Unit: "chars", Default: defaultNoticeChars, Env: "DUN_AGENTS_NOTICE_CHARS",
				Desc: "sub-agent report notices a parent turn reads, in chars; the rest fold into one line (0: no fold)"},
			{Name: "budget", Unit: "tokens", Default: 0, Env: "DUN_AGENTS_BUDGET",
				Desc: "sub-agent tokens a session spends before new spawns are refused (0: none); running ones go on"},
			{Name: "heartbeat", Unit: "minutes", Default: defaultHeartbeatMin, Env: "DUN_AGENTS_HEARTBEAT", Min: 1, Max: 60,
				Desc: "a quiet sub-agent's still-there reminder, every this many minutes (1 to 60; outside, clamped)"},
			{Name: "idle_open", Unit: "seconds", Default: defaultIdleOpenSecs, Env: "DUN_AGENTS_IDLE_OPEN",
				Desc: "a sub-agent idle with its step still open: after this long it is nudged once, then the parent is woken once (0: off)"}}},
	{Name: nudgePlans, Where: "dund planslots.go", Limit: true,
		Desc: "a plan owner past plans.running, or in a folder another owner works in, is queued (the desk's plan row says queued) and starts when a slot frees; " +
			"a plan whose spend reaches its budget pauses, and an ask goes to you",
		Trigger: "a plan owner's first message, an answered ask or a scheduled message, with plans.running owners working; its spend reported past its budget",
		Knobs: []NudgeKnob{
			{Name: "running", Unit: "sessions", Default: defaultPlansRunning, Env: "DUN_PLANS_RUNNING",
				Desc: "plan owners dund runs at once, over every originator (0 is read as 1); the person's own sessions are never queued"},
			{Name: "budget", Unit: "cents", Default: defaultPlanBudgetCents, Env: "DUN_PLANS_BUDGET",
				Desc: "a spawned plan's spend budget in US cents when dunctl plan spawn gives no --budget (0: none); a model that reports no cost cannot trip it"}}},
	{Name: nudgeJobs, Where: "agentlimits.go", Limit: true,
		Desc:    "a command past its wait with max jobs in the background stays in the foreground, with a note, until it ends or one ends",
		Trigger: "a command outlives its wait",
		Knobs: []NudgeKnob{{Name: "max", Unit: "jobs", Default: defaultJobsMax, Env: "DUN_JOBS_MAX",
			Desc: "background jobs at once, per session (0 is read as 1)"},
			{Name: "heartbeat", Unit: "minutes", Default: defaultHeartbeatMin, Env: "DUN_JOBS_HEARTBEAT", Min: 1, Max: 60,
				Desc: "a quiet job's still-running reminder, every this many minutes (1 to 60; outside, clamped); a job's own (bash heartbeat, dunctl bash monitor --heartbeat) wins"}}},
	{Name: nudgeBox, Where: "box.go", Limit: true,
		Desc: "[box] step N has run X, past its D box: check in (done, left, how much longer), then more time (dunctl plan box N 20m), narrow it or stop it; " +
			"a sub-agent is told to check in with its parent (dunctl ask); a job past its box: check it is not hung",
		Trigger: "a running step's box (its time: estimate, else default) or a background job's passes: at the next round boundary, or its timer; once a box",
		Knobs: []NudgeKnob{{Name: "default", Unit: "minutes", Default: defaultBoxMin, Env: "DUN_BOX_DEFAULT", Min: 1, Max: 1440,
			Desc: "the box of a step with no time: estimate, and of a background job, in minutes (1 to 1440)"}}},
	{Name: nudgeProbe, Where: "taskdriver.go",
		Desc:    "[task-driver] that is N tool calls this turn: hand the rest to a probe sub-agent, which brings back only the conclusion",
		Trigger: "task-driver only: the main session (no parent) passes calls tool calls in one turn of the person's; once a turn",
		Knobs:   []NudgeKnob{{Name: "calls", Unit: "calls", Default: 2, ZeroOff: true, Desc: "tool calls a person's turn takes before the line"}}},
	{Name: nudgeJustDoIt, Where: "taskdriver.go",
		Desc:    "[task-driver] they said just do it: decide the next question yourself and state your working assumption (on the ask's answer; the ask still goes)",
		Trigger: "task-driver only: the person's last message skipped questions (just do it, go, stop asking, just start) and the agent runs dunctl ask; once a message"},
	{Name: nudgeTrack, Where: "taskdriver.go",
		Desc:    "[task-driver] the plan has passed N steps since they said just do it: say so once and offer to track it",
		Trigger: "task-driver only: after a message that skipped questions, the plan passes steps steps with none tracked; once a message",
		Knobs:   []NudgeKnob{{Name: "steps", Unit: "steps", Default: 3, ZeroOff: true, Desc: "plan steps past which it is said"}}},
	{Name: NudgeMemoryTrig, Where: "memtrigger.go", Off: true, OnEnv: "DUN_MEMORY_TRIGGERS",
		Desc:    "(no model text) runs the memory fork; the person sees a line",
		Trigger: "a turn's words call for memory"},

	// Notices: facts the model needs to go on. Always on.
	{Name: "overflow-hint", Where: "overflow.go", Fixed: true,
		Desc: "your last response was cut off: the request ran out of context, or the response reached the output token cap (the hint says which)", Trigger: "a response cut for length; the retry carries it"},
	{Name: "exec-clip", Where: "exec.go", Fixed: true,
		Desc:    "a result over 20000 chars is clipped to its ends, the gap names the saved file (quoted in the system prompt)",
		Trigger: "any tool result over execInlineMax"},
	{Name: nudgeFoldRestore, Where: "compaction.go, fold.go", Fixed: true,
		Desc: "what a fold may have dropped: the current ask, jobs and agents in flight", Trigger: "a fold applied"},
	{Name: nudgeClearKept, Where: "clearwork.go", Fixed: true,
		Desc: "[clear] jobs, asks and plan items kept across /clear", Trigger: "the first turn after a /clear that kept any"},
	{Name: "docs-surfacing", Where: "notify.go", Fixed: true,
		Desc: "documents proactive RAG found for the message", Trigger: "a message whose search clears the floors (its own switches: /rag)"},
	{Name: nudgeToolSetDelta, Where: "servers_runtime.go", Fixed: true,
		Desc: "the tools added, removed or moved", Trigger: "the tool set is rebuilt after the first build"},
	{Name: nudgeSkills, Where: "skills.go", Fixed: true,
		Desc: "skills added, gone or edited", Trigger: "the skills dir changed"},
	{Name: nudgeIndexFail, Where: "indexstate.go", Fixed: true,
		Desc: "[<server> index] the index failed", Trigger: "a code index failed"},
	{Name: "restored-agents", Where: "subagent.go", Fixed: true,
		Desc: "the sub-agents a resume restarted", Trigger: "a resumed session with agents"},
	{Name: "job-notice", Where: "bgjob.go, jobsctl.go", Fixed: true,
		Desc: "a job was handed off, or ended, with its tail", Trigger: "a command outlived its wait; a job ended"},
	{Name: "job-heartbeat", Where: "bgjob.go", Fixed: true,
		Desc: "a running job's progress", Trigger: "every_secs set on a job"},
	{Name: "agent-notice", Where: "subagent.go, agents.go", Fixed: true,
		Desc: "a sub-agent started, or its report, question or heartbeat", Trigger: "a step's child starts, settles, asks, or reports progress"},
	{Name: "aside-escalate", Where: "asidettl.go", Fixed: true,
		Desc: "an aside that waited too long wakes a turn", Trigger: "--aside-escalate-ms / DUN_ASIDE_ESCALATE_MS"},
	{Name: "peer-message", Where: "peers.go", Fixed: true,
		Desc: "a message from another session (under dund)", Trigger: "a peer writes"},
	{Name: "server-wake", Where: "serverwake.go", Fixed: true,
		Desc: "a tool server's message; it starts a turn only with \"wake\": true in mcp.json (rate limited)", Trigger: "a server speaks"},
	{Name: "plan-revert", Where: "planfile.go", Fixed: true,
		Desc: "[plan] the plan file was not valid and was put back", Trigger: "the model wrote a bad plan file"},
}

// nudges is the session's preset over the registry (docs/sessions.md): on,
// plan-advance. The one place the profile turns a nudge on or off.
var nudges = map[string]bool{
	nudgePlanAdvance: true,
}

// NudgePreset is nudges, sorted by name, for dun nudges and docs.
func NudgePreset() []string {
	var out []string
	for n, on := range nudges {
		out = append(out, n+"="+onOff(on))
	}
	sort.Strings(out)
	return out
}

// NudgeInput is what a nudge's state is resolved from.
type NudgeInput struct {
	File          map[string]dunconfig.NudgeSetting // config.json's "nudges"
	Getenv        func(string) string               // nil: os.Getenv
	Cfg           *Config                           // the flags; nil: none
	DefaultPreset bool                              // the default preset applies
}

// KnobStatus is one knob's value in force.
type KnobStatus struct {
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Default int    `json:"default"`
	Value   int    `json:"value"`
	Source  string `json:"source"`
	Env     string `json:"env,omitempty"`
	Desc    string `json:"desc"`
}

// NudgeStatus is one nudge's state in force.
type NudgeStatus struct {
	Name     string       `json:"name"`
	Desc     string       `json:"desc"`
	Trigger  string       `json:"trigger"`
	Where    string       `json:"where"`
	Fixed    bool         `json:"fixed,omitempty"`
	Limit    bool         `json:"limit,omitempty"`
	On       bool         `json:"on"`
	OnSource string       `json:"on_source"`
	Knobs    []KnobStatus `json:"knobs,omitempty"`
	// Warnings are the file's keys that were not used: an unknown knob, a
	// value not read, an "on" on a fixed notice.
	Warnings []string `json:"warnings,omitempty"`
}

// Knob is the value of knob name; 0 when there is no such knob.
func (s NudgeStatus) Knob(name string) int {
	for _, k := range s.Knobs {
		if k.Name == name {
			return k.Value
		}
	}
	return 0
}

// clampKnob is v within k's Min and Max (a 0 bound is none).
func clampKnob(k NudgeKnob, v int) int {
	if k.Min > 0 && v < k.Min {
		return k.Min
	}
	if k.Max > 0 && v > k.Max {
		return k.Max
	}
	return v
}

// nudgeDef is the registry's entry for name.
func nudgeDef(name string) (NudgeDef, bool) {
	i := slices.IndexFunc(Nudges, func(d NudgeDef) bool { return d.Name == name })
	if i < 0 {
		return NudgeDef{}, false
	}
	return Nudges[i], true
}

// NudgeByName is the registry's entry for name.
func NudgeByName(name string) (NudgeDef, bool) { return nudgeDef(name) }

// ResolveNudge is d's state from in.
func ResolveNudge(d NudgeDef, in NudgeInput) NudgeStatus {
	getenv := in.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	st := NudgeStatus{Name: d.Name, Desc: d.Desc, Trigger: d.Trigger, Where: d.Where, Fixed: d.Fixed, Limit: d.Limit}
	file, hasFile := in.File[d.Name]
	for _, b := range file.Bad {
		st.Warnings = append(st.Warnings, "not read: "+b)
	}
	// The knobs, and the on/off a ZeroOff knob says.
	var zeroOn *bool
	var zeroSrc string
	var fileZeroOff bool
	for _, k := range d.Knobs {
		ks := KnobStatus{Name: k.Name, Unit: k.Unit, Default: k.Default, Value: k.Default, Source: NudgeSrcDefault, Env: k.Env, Desc: k.Desc}
		set := false
		if k.Flag != nil && in.Cfg != nil {
			if v, src := k.Flag(in.Cfg); src != "" {
				ks.Value, ks.Source, set = v, src, true
			}
		}
		if !set && k.Env != "" {
			if s := getenv(k.Env); s != "" {
				parse := k.ParseEnv
				if parse == nil {
					parse = envCount
				}
				if v, ok := parse(s); ok {
					ks.Value, ks.Source, set = v, NudgeSrcEnv, true
				}
			}
		}
		if !set {
			if v, ok := file.Knobs[k.Name]; ok {
				ks.Value, ks.Source, set = v, NudgeSrcFile, true
				fileZeroOff = fileZeroOff || (k.ZeroOff && v == 0)
			}
		}
		if k.ZeroOff && (ks.Source == NudgeSrcFlag || ks.Source == NudgeSrcEnv || ks.Source == NudgeSrcContext) && zeroOn == nil {
			on := ks.Value > 0
			zeroOn, zeroSrc = &on, ks.Source
		}
		if v := clampKnob(k, ks.Value); v != ks.Value {
			st.Warnings = append(st.Warnings, fmt.Sprintf("%s %d (%s) is outside %d to %d: %d is used", k.Name, ks.Value, ks.Source, k.Min, k.Max, v))
			ks.Value = v
		}
		st.Knobs = append(st.Knobs, ks)
	}
	for k := range file.Knobs {
		if !slices.ContainsFunc(d.Knobs, func(n NudgeKnob) bool { return n.Name == k }) {
			st.Warnings = append(st.Warnings, "unknown knob: "+k)
		}
	}
	sort.Strings(st.Warnings)
	switch {
	case d.Fixed:
		st.On, st.OnSource = true, NudgeSrcFixed
		if hasFile && file.On != nil {
			st.Warnings = append(st.Warnings, "on: a fixed notice is always on")
		}
	case d.Limit:
		st.On, st.OnSource = true, NudgeSrcLimit
		if hasFile && file.On != nil {
			st.Warnings = append(st.Warnings, "on: a limit is always in force; set its knobs")
		}
	case d.OffEnv != "" && PlanAdvanceOff(getenv(d.OffEnv)):
		st.On, st.OnSource = false, NudgeSrcEnv
	case in.DefaultPreset && has(d.Name):
		st.On, st.OnSource = nudges[d.Name], NudgeSrcProfile
	case zeroOn != nil:
		st.On, st.OnSource = *zeroOn, zeroSrc
	case d.OnEnv != "" && getenv(d.OnEnv) != "":
		st.On, st.OnSource = getenv(d.OnEnv) == "1", NudgeSrcEnv
	case file.On != nil:
		st.On, st.OnSource = *file.On, NudgeSrcFile
	case fileZeroOff:
		st.On, st.OnSource = false, NudgeSrcFile
	default:
		st.On, st.OnSource = !d.Off, NudgeSrcDefault
	}
	return st
}

func has(name string) bool { _, ok := nudges[name]; return ok }

// NudgeTable is every nudge's state, in registry order, and the file's
// names that are not in the registry.
func NudgeTable(in NudgeInput) (rows []NudgeStatus, unknown []string) {
	for _, d := range Nudges {
		rows = append(rows, ResolveNudge(d, in))
	}
	for n := range in.File {
		if _, ok := nudgeDef(n); !ok {
			unknown = append(unknown, n)
		}
	}
	sort.Strings(unknown)
	return rows, unknown
}

// nudgeAt is nudge name's state in force for this harness. A name not in
// the registry is a programming error: it reads as on with no knobs.
func (h *Harness) nudgeAt(name string) NudgeStatus {
	d, ok := nudgeDef(name)
	if !ok {
		return NudgeStatus{Name: name, On: true, OnSource: NudgeSrcDefault}
	}
	var cfg *Config
	if h != nil {
		cfg = &h.cfg
	}
	in := NudgeInput{Cfg: cfg}
	if cfg != nil {
		in.File, in.DefaultPreset, in.Getenv = cfg.nudgeFile(), true, cfg.Getenv
	}
	st := ResolveNudge(d, in)
	if h != nil {
		h.root().limits.apply(&st) // /limits, this session (agentlimits.go)
	}
	return st
}

// nudgeFile is config.json's "nudges" in force: the file as it is now
// (Live), else the start value (Nudges).
func (cfg *Config) nudgeFile() map[string]dunconfig.NudgeSetting {
	if cfg.Live != nil {
		return cfg.Live.Config().Nudges
	}
	return cfg.Nudges
}

// nudgeOn reports whether nudge name is on.
func (h *Harness) nudgeOn(name string) bool { return h.nudgeAt(name).On }

// nudgeKnob is knob of nudge name, in force.
func (h *Harness) nudgeKnob(name, knob string) int { return h.nudgeAt(name).Knob(knob) }

// fired reports that nudge name was given (Config.OnNudge: the engine's
// "nudge" event), for eval analysis to count what each run received.
func (h *Harness) fired(name string) {
	if h == nil {
		return
	}
	if cb := h.cfg.OnNudge; cb != nil {
		cb(name, h.cfg.AgentID)
	}
}

// MemoryTriggersOn is the memory-trigger nudge's on/off from the file and
// the env (DUN_MEMORY_TRIGGERS), for cmd/dun's Config.DisableMemoryTriggers:
// the harness's own zero Config runs them, so the product's default (off)
// is set there.
func MemoryTriggersOn(file map[string]dunconfig.NudgeSetting) bool {
	d, _ := nudgeDef(NudgeMemoryTrig)
	return ResolveNudge(d, NudgeInput{File: file}).On
}
