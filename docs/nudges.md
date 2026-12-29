# Nudges

A nudge is text dun adds to the model's conversation that the model did not
ask for: a cue (advice on a signal: "write the plan now", "recap that
result") or a notice (a fact it needs: a job ended, the tools changed).
Every one is in one registry, `internal/harness/nudges.go` (aw4
i_1m8fkjjp1e66t10r5x499v). The registry is the index and the config; each
nudge's text stays next to its trigger, in the file the table names.

`dun nudges` prints the table with each value in force and its source;
`--json` for a script (its `preset` is the default preset's on; `lean` before 2026-12-17). `--lean` and `--legacy` were dropped 2026-12-17.

## Config

`$DUN_HOME/config.json` (default `~/.dun/config.json`), key `nudges`, one
flat object per nudge: `on` and the knob values. Example:

```json
{
  "nudges": {
    "recap-large":  {"chars": 30000},
    "loop-guard":   {"repeats": 4, "ask_after": 3},
    "settle":       {"delay_ms": 300000},
    "memory-trigger": {"on": true}
  }
}
```

- A knob is a whole number; a `bool` knob takes `true`/`false` (1/0).
- A knob marked zero-off (the plan nudges' thresholds, `settle.delay_ms`,
  `loop-guard.repeats`) turns its nudge off at 0, as the flag and env var do.
- A value dun cannot read, an unknown knob, an unknown name, or `on` on a
  fixed notice is not an error (the rest of config.json still loads);
  `dun nudges` lists them under "not used". A save of config.json by dun
  (/model, /login) drops a value it could not read.
- Read when the nudge is checked, not once at start: an env var keeps the
  timing it had. The file is read live (`dunconfig.Live`,
  `internal/dunconfig/live.go`): at a check, dun stats config.json at
  most once a second and, when its mtime or size changed, reads the whole
  file and swaps it in. An edit applies to a running session within a
  second, mid-turn included; memory-trigger too. Cost: ~0.1 µs a check,
  ~2.6 µs with the stat.
- A file dun cannot read or parse, or an empty one, keeps the last good
  values; dun logs it once. A missing file is no file, as at start.
- dund restarts no engine for an edit to `nudges` alone
  (`dunconfig.LiveKeys`; docs/sessions-and-dund.md "Config edits"); an
  edit to any other key restarts each engine at idle. An engine older
  than this reads the file at start only, so it sees the edit at its next
  restart.

## Precedence

The highest source that says something wins:

- on: fixed notice > an off env var (`DUN_PLAN_ADVANCE=0`) > default preset >
  flag > env var > file > default
- a knob: flag (or `/context config`, for `recap-window.tokens`) > env var
  > file > default

A positive value from a flag or env var turns a zero-off nudge on over the
file's `"on": false`; 0 from either turns it off. Flags: `--settle-delay`.
Env vars: `DUN_SETTLE_DELAY` (a duration), `DUN_LOOP_REPEATS`, `DUN_MEMORY_TRIGGERS`
(`1` on, any other value off). `dun nudges` sees the file and the env, not
a session's flags.

## Limits

`agents`, `jobs` and `plans` are limits, not cues (`Limit` in the registry): always
in force, `on` is not used (a file's `"on"` is listed under "not used"), the
knobs are the setting; `dun nudges` shows `limit` in the on column.
internal/harness/agentlimits.go; docs/sessions.md "One level, and limits".

```json
{"nudges": {"agents": {"max": 4, "budget": 2000000}, "jobs": {"max": 12}}}
```

- `agents.max` (4, `DUN_AGENTS_MAX`): a session's spawned children
  running at once in dund's queue (a step's, a brief's; docs/sessions.md
  "The queue"); past it one waits there. An artifact chat past it is
  refused. In the engine it bounds the step children plan go and the
  conductor start. Discussions do not count. Raised in the file, it is
  read at the next event (a spawn, a child's end, a slot freed in dund):
  no poll; lowered, none stops: the running ones finish. 0 is read as 1.
  `conduct.max` is clamped to it.
  The desk's settings set it per host: "Sub-agents at once", 1 to 16
  (docs/dun-acp.md "Sub-agents at once"), through `dun nudges set`'s
  code.
- `agents.discussions` (4, `DUN_AGENTS_DISCUSSIONS`): a session's open
  discussions, read by dund (docs/sessions.md "Discussions and artifact
  chats"). In no queue: a fifth is refused, naming the cap. Not counted
  against agents.max or plans.running.
- `agents.budget` (0 = none, `DUN_AGENTS_BUDGET`): sub-agent tokens a
  session spends before a spawn is refused (a step's child's as its
  reports said).
- `jobs.max` (8, `DUN_JOBS_MAX`): background jobs per session; at it a
  command past its wait stays in the foreground. 0 is read as 1.
- `jobs.heartbeat` (5, `DUN_JOBS_HEARTBEAT`): minutes of silence between a
  running job's still-running reminders, a fixed interval, 1 to 60 (outside,
  clamped with a warning in `dun nudges`; `dun nudges set` refuses it). A
  job's own wins: bash `heartbeat: "10m"`, `dunctl bash monitor N
  --heartbeat 10m` (a duration or whole minutes, clamped with a note).
- Deleted in 6g: `agents.notice_chars` (the fold of an in-process child's
  reports) and `agents.heartbeat` (its quiet reminder). A spawned child's
  report is a message, and its row says how it runs. A config.json that
  still names one loads; `dun nudges` lists it as an unknown knob.
- `plans.running` (4, `DUN_PLANS_RUNNING`, 0 read as 1): plan owners dund
  runs at once, over every originator. 4, as `agents.max`: at 3 (before
  2026-12-29) a spawner's fourth child could never run. A delivery to an owner past it (its
  kickoff, an answered ask, a scheduled message) waits in dund's queue, and
  the owner starts when a slot frees, oldest first (docs/sessions.md
  "The queue"). One owner works in a folder at a time unless `--worktree`.
  The person's own sessions are never queued, nor is the person's own
  message to an owner. Open plans have no cap: an owner asleep is files,
  not a process (Carl 2026-12-16; it replaced `agents.owners`,
  decisions.md "Tasks: one package, two hosts"). Read by dund, from the
  file and dund's env, at each start: `dun nudges set plans.running 6`
  takes effect at the next owner start, no restart. The rules are
  `internal/plansvc`'s; the default is `plansvc.DefaultRunning`.
- `plans.budget` (200 cents, `DUN_PLANS_BUDGET`, 0 none): a spawned plan's
  or delegated step's spend budget (the one budget's cost) when `dunctl
  plan spawn` gives no `--budget` cost or the step no `budget:`
  (docs/sessions.md "Budgets"). $2: modest, a
  few hours of a mid-priced model's work on a small plan. The spend is the
  cost the gateway reports, which dun meters (internal/spendmeter); dun
  prices nothing itself, so a model that reports no cost cannot trip it
  (the plan row says "spend unknown").

- `box.default` (30 minutes, `DUN_BOX_DEFAULT`, 1 to 1440): the time box of
  a plan step that gives no `time:` estimate, and of a background job
  (docs/product.md "Every task is time-boxed"; internal/harness/box.go). The
  box is a check-in, not a kill. When a running step's box passes (a `[>]`
  step, or a `[!]` one with a watch: a wait), its owner is told at its next
  round boundary, or by the box's timer when no round comes: a running
  sub-agent to check in with its parent (`dunctl ask "check-in, step N:
  done …; left …; it needs about …"`), the main agent for its own step (or
  a step whose child is not running) to say what is done, what is left and
  how much longer, then give more time (`dunctl plan box N 20m`, a new box
  from now), narrow the step or stop it, and to ask the person, as one
  question, when it cannot tell. A job past its box is said once, and wakes
  the session: check it is not hung, `dunctl bash monitor N --box 20m` for
  more, or kill it. Once a box: the same box is never said twice. The clock
  is dun's, in the plan's store, not the file (planfile box.go): a step's
  start and its box's end, which the host's model carries (proto.Task
  `started`, `box_at`). `/limits box 45` sets it for the session. Apart from
  the session's deadline (`deadline`, below), which stays the hard stop.

Precedence for a limit's knob: `/limits` in this session (source
`session`) > flag > env var > file > default. `/limits agents 4` sets it
for the session, `/limits agents default` drops the session's value (the
file, env or default again). `dun nudges set <name>.<knob> <value>` writes
a knob (or `<name>.on true|false` for a cue) into config.json; `dun nudges
reset <name>.<knob>` removes it (and the entry when it is left empty). Both
take effect in a new session; they work for every entry, not only limits.
Their code is `harness.EditNudge` (nudgeedit.go), the one writer of the
file's "nudges": the gateway's `POST /nudges` (the desk's "Sub-agents at
once") calls it too. A running session keeps the value it started with:
dun reads config.json once, at its start.

## Default preset

Every work-style profile (docs/sessions.md "Profiles": vanilla and task-driver) has the default preset over the registry, `nudges` in
nudges.go: `plan-advance` on (dun's plan auto-advance, docs/sessions.md
"Auto-advance"; `DUN_PLAN_ADVANCE=0` still turns it off). Nothing else
differs from the default. The plan nudges (`plan-rounds`, `plan-fails`,
`plan-stall`) and `asks-line` went with the legacy profile: a config entry
for them is reported as not a nudge dun has.

## Task-driver's nudges

Three cues fire only in a task-driver session (internal/harness/taskdriver.go;
docs/modes-plan.md "Nudges"). They are on in the registry, as every cue is,
and a vanilla session never meets their trigger: the profile is fixed when
the session starts. Each is one line, never a refusal: the call it rides
runs as it would have.

- `probe-handoff`: the main session (a session with no parent; a
  sub-agent's churn is its own) counts the tool calls of a turn the person
  started. Past `calls` (2), the next round's results carry "hand the rest
  to a probe", once a turn. An automatic or user-set turn (a job's end, a
  loop) does not count.
- `just-do-it`: a person's message that skips the questions ("just do it",
  "go", "go ahead", "stop asking", "just start", "don't ask";
  `SkipsQuestions`) arms it until their next message. A `dunctl ask` then
  still goes to the person, and its answer carries "they said just do it",
  once a message; the person's row in the history does not show the line.
  A proposal (`dunctl propose`) is never a `dunctl ask`, so it never
  meets this.
- `offer-track`: in the same stretch, once the plan has more than `steps`
  (3) steps and none is tracked (`track:` or delegated), the round's
  results carry "offer to track it", once a message.

`recap-window` is said once per real change (i_1m99g3s3m9qw91121yv5f0,
2026-12-07): at ~195k tokens the growth knob is a few bash results, and the
same note, naming the same largest item, rode almost every tool result. It
is said again after `growth` only when the largest item is another one,
else after the window grows by a quarter. It names the three largest items
this turn and this turn's tool results by tool ("bash 102,000 characters in
7 results, file_read 25,000 in 1"): one item named alone pointed at a read
while a dozen mid-sized bash outputs made the bulk.

The recap cues (`recap-repeat`, `recap-large`, `recap-window`,
`whole-read`) name `dunctl recap` in place of the recap tool
(`recapAdvice`, `wholeAside*`).

## Events

`dun --engine` emits `{"type":"nudge","name":"<registry name>","agent":N}`
each time a nudge is given (agent 0, left out, is the root; a sub-agent's
are its id), so an eval can count what each run received. Cues emit on
every firing. Of the fixed notices, `fold-restore`, `clear-kept`,
`tool-set-delta` and `skills-changed` emit; the others do
not yet (their text is built in several places).

## The table

On: the default. Fixed: a notice, always on, no knobs. Limit: always in force, set by its knobs.

| name | on | what the model is told | when | knobs (default, env) | where |
|------|----|------------------------|------|----------------------|-------|
| `plan-line` | on | [plan] the open plan nodes | a turn starts, or the main agent's plan changes (main agent) | - | plan.go |
| `recap-repeat` | on | Context note: you have called a tool N times in a row; recap it | calls identical-tool calls in a row whose results cost cost_chars | `calls` 3 calls, `cost_chars` 4000 chars | recap.go |
| `recap-large` | on | Context note: a large result earlier in this turn is still in context; recap it | a tool call after a result of chars in the same turn | `chars` 20000 chars | recap.go |
| `recap-window` | on | Context note: the context is ~N tokens, its 3 largest items this turn, and this turn's results by tool; recap them | the window reaches tokens, with an item of min_item_chars this turn; again after growth more if the largest item is another, else after a quarter more | `tokens` 20000 tokens, `growth` 15000 tokens, `min_item_chars` 4000 chars | recap.go |
| `whole-read` | on | This read is N tokens; take what you need, then recap it | a whole-file read over tokens is served | `tokens` 5000 tokens | wholeread.go |
| `turn-limit-warn` | on | [turn limit] N of this turn's rounds are used; write your result now (also a system prompt line) | the turn reaches warn_pct of the tool-call round limit, once a turn | `warn_pct` 80 percent | turnlimit.go |
| `budget-notice` | on | [dun] this turn has used its time budget; finish or checkpoint now | a turn's --budget is spent (the cut comes after the grace either way) | - | budget.go |
| `settle` | on | [settle] the user has been away; compare, finish, then end with a status (a turn of its own) | delay_ms after the person's turn that used tools, while plan work is stalled or blocked or news unread, with no reply or presence (main agent, interactive) | `delay_ms` 120000 ms (`DUN_SETTLE_DELAY`) | settle.go |
| `deadline` | on | [deadline] <X> left of <D>. advice (50%: keep to the plan; 75%: finish the current step, skip optional work; 90%: wrap up); at the deadline: the budget is spent, write a status; also a system prompt line naming the budget | a deadline is set and the clock crosses a warn percentage, at the next round boundary, once each (a jump says the highest only); past it, once a turn | `warn1` 50 percent, `warn2` 75 percent, `warn3` 90 percent (0: skip that one) | deadline.go |
| `mid-turn-reply` | on | The person asked you something mid-turn; reply to them now. | the round after a mid-turn delivery wrote no text | - | midreply.go |
| `loop-guard` | on | ERROR: this call was NOT run (byte-identical repeat); a refusal in place of the result | repeats identical calls in a row; at repeats+ask_after the person is asked | `repeats` 3 calls (`DUN_LOOP_REPEATS`), `ask_after` 2 calls | loopguard.go |
| `near-loop` | on | [loop] your last N calls were near-copies with the same output; reason about why, then one different experiment or another approach; at 2×calls again, firmer, and the effort steps up; from 3×calls a near-copy is NOT run | calls calls in a row, each like one of the 4 before it (same tool, arguments and result at least similarity alike) | `calls` 6 calls (`DUN_NEAR_LOOP`; 0 off), `similarity` 80 percent (50 to 100) | nearloop.go |
| `cd-nudge` | on | Each exec starts in the project dir; cd'ing into it is not needed | an exec command that cd's into the dir it starts in, up to max lines a session | `max` 3 lines | execcd.go |
| `effort-step-up` | on | (silent) the request's thinking budget one rung up (not its effort level); no text is sent | after failed tool results in a row, until the step changes | `after` 2 results, `notify` 0 bool | effortctl.go |
| `reply-deliberation` | on | dun stopped your last reply after N tokens of working-out with no thinking and no tool call; it stays in context: act on it now (the round is stopped and run again with this) | a round streams pct of its output cap as reply text with no reasoning and no tool call | `pct` 50 percent (`DUN_REPLY_DELIBERATION_PCT`; 0 off) | deliberation.go |
| `plan-advance` | off | [plan] step N is now yours: <title> · effort; a hand-off recommendation for a low or medium step | a plan change leaves the parent with no [>] step and one is ready | `handoff` 1 (`DUN_PLAN_HANDOFF`; 0 drops the hand-off sentence) (`DUN_PLAN_ADVANCE=0` off) | advance.go |
| `conduct` | off | [conduct] a step's report with dun's join of it (check, files, deviations) and how to close or reopen; every step closed: verify the goal | --conduct or DUN_CONDUCT=1: every ready step goes to a sub-agent; a child's run ends | `max` 1 agents (`DUN_CONDUCT_MAX`; clamped to `agents.max`; in a shared tree only steps whose `files:` do not overlap run at once) (`DUN_CONDUCT=1` on) | conduct.go |
| `complete-ask` | on | the person's first ask, lacking a part, runs on its rewrite (the person sees "Working from a completed brief: … Reply to change it."; their next message changes it); only a BLOCKING open question holds it, asked alone with a recommendation. A brief to a sub-agent lacking one: `agent run --brief` refused with the parts (missing: done-when, files); the same brief again spawns | a root session's first person message (more than 2 words, no slash, with dund); `dunctl agent run --brief`. One side call (`complete`) each | - (`DUN_COMPLETE_ASK=0` off) | completeask.go |
| `agents` | limit | agents.max: N running (limit M): a step's child waits in dund's queue, an artifact chat is refused; the budget refusal | a sub-agent spawn (dunctl agent run, the conductor) | `max` 4 agents (`DUN_AGENTS_MAX`), `discussions` 4 chats (`DUN_AGENTS_DISCUSSIONS`), `budget` 0 tokens (`DUN_AGENTS_BUDGET`) | agentlimits.go |
| `plans` | limit | (no model text) a plan owner past `running`, or in a folder another owner works in, is queued (the desk's plan row: queued) and starts when a slot frees; a plan whose spend reaches its budget pauses and asks you | a plan owner's first message, an answered ask, a scheduled message; its reported spend reaching its budget | `running` 4 sessions (`DUN_PLANS_RUNNING`, 0 read as 1), `budget` 200 cents (`DUN_PLANS_BUDGET`, 0 none) | plansvc (queue.go, budget.go), dund planslots.go, planspawn.go |
| `jobs` | limit | [jobs] it stayed in the foreground past its wait: N background jobs were running | a command outlives its wait at the limit | `max` 8 jobs (`DUN_JOBS_MAX`), `heartbeat` 5 minutes (`DUN_JOBS_HEARTBEAT`, 1 to 60) | agentlimits.go, childmon.go |
| `box` | limit | [box] step N has run X, past its D box: check in (done, left, how much longer), then more time (`dunctl plan box N 20m`), narrow it or stop it; ask the person when you cannot tell. A running sub-agent: check in with your parent (`dunctl ask`). A job: check it is not hung (`dunctl bash monitor N --box`, `dunctl bash kill N`); also a system prompt line (estimate each step with `time:`) | a running step's box (its `time:`, else default) or a background job's passes: at the next round boundary of any agent of the session, or the box's timer; once a box | `default` 30 minutes (`DUN_BOX_DEFAULT`, 1 to 1440) | box.go |
| `probe-handoff` | on | [task-driver] that is N tool calls this turn: hand the rest to a probe sub-agent (a plan step, then dunctl agent run N), which brings back only the conclusion | task-driver only: the main session (no parent) passes calls tool calls in one turn of the person's; once a turn | `calls` 2 calls (0 off) | taskdriver.go |
| `just-do-it` | on | [task-driver] they said just do it: decide the next question yourself and state your working assumption (on the ask's answer; the ask still goes) | task-driver only: the person's last message skipped questions and the agent runs dunctl ask; once a message | - | taskdriver.go |
| `offer-track` | on | [task-driver] the plan has passed N steps since they said just do it: say so once and offer to track it | task-driver only: after a message that skipped questions, the plan passes steps steps with none tracked; once a message | `steps` 3 steps (0 off) | taskdriver.go |
| `memory-trigger` | off | (no model text) runs the memory fork; the person sees a line | a turn's words call for memory | - | memtrigger.go |
| `overflow-hint` | fixed | your last response was cut off: the request ran out of context, or the response reached the output token cap (agentkit's finish reason and `MaxTokens` pick which) | a response cut for length; the retry carries it | - | overflow.go |
| `exec-clip` | fixed | a result over 20000 chars is clipped to its ends, the gap names the saved file (quoted in the system prompt) | any tool result over execInlineMax | - | exec.go |
| `fold-restore` | fixed | what a fold may have dropped: the current ask, jobs and agents in flight | a fold applied | - | compaction.go, fold.go |
| `clear-kept` | fixed | [clear] jobs, asks and plan items kept across /clear | the first turn after a /clear that kept any | - | clearwork.go |
| `docs-surfacing` | fixed | documents proactive RAG found for the message | a message whose search clears the floors (its own switches: /rag) | - | notify.go |
| `tool-set-delta` | fixed | the tools added, removed or moved | the tool set is rebuilt after the first build | - | servers_runtime.go |
| `skills-changed` | fixed | skills added, gone or edited | the skills dir changed | - | skills.go |
| `restored-agents` | fixed | the sub-agents a resume restarted | a resumed session with agents | - | subagent.go |
| `job-notice` | fixed | a job was handed off, or ended, with its tail | a command outlived its wait; a job ended | - | bgjob.go, jobsctl.go |
| `job-heartbeat` | fixed | a running job's progress | every_secs set on a job | - | bgjob.go |
| `agent-notice` | fixed | a sub-agent started, or its report, question or heartbeat | a step's child starts, settles, asks, or reports progress | - | subagent.go, agents.go |
| `aside-escalate` | fixed | an aside that waited too long wakes a turn | --aside-escalate-ms / DUN_ASIDE_ESCALATE_MS | - | asidettl.go |
| `peer-message` | fixed | a message from another session (under dund) | a peer writes | - | peers.go |
| `server-wake` | fixed | a tool server's message; it starts a turn only with "wake": true in mcp.json (rate limited) | a server speaks | - | serverwake.go |
| `plan-revert` | fixed | [plan] the plan file was not valid and was put back | the model wrote a bad plan file | - | planfile.go |

Notes:

- `deadline` is the one budget's wall time (docs/sessions.md "Budgets"),
  beside the turn limit, in effect only when set: `/budget time 45m`,
  `--deadline <RFC3339|duration>`, `DUN_DEADLINE` (a duration counts from
  session start; `0` is off) or `/limits deadline
  <45m|RFC3339|off|default>` (above the flag; `/limits` and `/budget` show
  it). Kept beside the session from when it is first set. Warnings
  come at round boundaries like the turn limit's. At the deadline the call
  running finishes, the next round carries one notice (write the status:
  done, left), and calls after that are not run; a model that keeps calling
  (6 refused) is interrupted. The next turn starts the same way. A
  sub-agent's deadline is the parent's remaining time less 10%, so it ends
  first. Unset: no prompt line, no notice. The notice is an aside under one
  key: an undelivered one is replaced by the next.
  Kept apart from the turn limit: that counts one turn's rounds and resets
  each turn; this is a session clock, changed at run time and inherited.
- `whole-read.tokens` sets when the cue is given; the whole-read refusal's
  limit (wholeVerdict) stays 5000 tokens. The cue's "over a quarter of the
  room" wording is fixed, so its room share is not a knob.
- `turn-limit-warn` is also a system prompt line ("at N you are warned");
  `warn_pct` changes the N, and off drops the warning from the line. The
  turn limit itself (`--tool-call-turn-limit`, `DUN_MAX_TURNS`) is a cut,
  not a nudge.
- `effort-step-up` is silent: `notify` is listed, not wired to any text.
- `memory-trigger` gives the model no text; it runs the memory fork, and
  the person sees a line.
- `exec-clip`'s 20000 is quoted in the system prompts,
  so it is fixed here; making it a knob changes both prompts' text paths.
