# CF2 conductor: research record

Research for plan p_1mba599zadkdp5cmge71q7, subtask
st_1mba5c9fh5528hry30h8km. Evidence is code read at base
main@8c585fa08. Every claim below names the file and line it was
read from. Where the code does not settle a point, this says so
and names the decision left to the dev subtask.

## 1. Where a root / ask session gets the conduct default today

There is no single default. Conduct is on only if one of two
positive switches says so, in one function:

`internal/harness/conduct.go:372-377`:

```go
// conductOn: conduct is on for this (root) harness.
func (h *Harness) conductOn() bool {
	if h.noSpawn() {
		return false
	}
	return h.cfg.Conduct || h.nudgeOn(nudgeConduct)
}
```

`h.noSpawn()` is `h.cfg.NoSpawn` (`internal/harness/grant.go:12`),
set by dund with `--no-spawn` when a spawned session's grant
withholds the spawn right. There is no parent check in
`conductOn` itself. The comment in `docs/notes/inc6-ischild.md:241`
claims a `h.parent != nil` check at conduct.go:398; that line no
longer holds the check. Do not rely on it.

The two positive switches:

- `--conduct`, a bool flag defaulting to `false`
  (`cmd/dun/main.go:327`), copied to `cfg.Conduct` at
  `cmd/dun/main.go:1157`. There is no `--no-conduct`.
- The `conduct` nudge, `Off: true`, `OnEnv: "DUN_CONDUCT"`
  (`internal/harness/nudges.go:259`), with knob `max`, default 1
  (`internal/harness/nudges.go:262-267`).

`nudgeOn` resolves through `ResolveNudge`
(`internal/harness/nudges.go:483-529`). The on/off switch order is:

1. fixed / limit (not conduct)
2. `OffEnv` (conduct has none)
3. the default preset, `nudges` map
   (`internal/harness/nudges.go:360-364`): only `plan-advance`
4. `OnEnv`: `DUN_CONDUCT` is on only at exactly `"1"`
5. `file.On`: config.json `nudges.conduct.on`
6. default: `!d.Off`, i.e. off for conduct

`nudgeAt` (`internal/harness/nudges.go:538-555`) always passes
`DefaultPreset: true`. Two consequences for a flip:

- Adding `nudgeConduct: true` to the preset would beat both
  `DUN_CONDUCT=0` and config.json `on: false`, because the preset
  case comes first. It would also apply to every session that
  resolves the nudge, child or not.
- Setting `cfg.Conduct = false` does not opt out of anything:
  `conductOn` is an OR. Only a negative switch consulted before
  the nudge can opt out.

Concurrency: `conductMax()` (`internal/harness/conduct.go:380-386`)
takes `cfg.ConductMax`, else the `max` knob, else 1, clamped to
`agents.max`. `ConductSettings` (`internal/harness/conduct.go:88-105`)
refuses `worktree` and `copy` isolation. In a shared tree more
than one child runs at once only on steps whose `files:` write
sets do not overlap (conduct.go header, lines 20-23).

## 2. Which sessions a global flip would conduct

A flip by preset, env, or config file alone reaches every
session that calls `conductOn` and is not `--no-spawn`. That
includes:

- **Step children and brief children.** dund adds their start
  flags in `childRec.flags()` (`internal/dund/briefchild.go:80-99`):
  `--subject`, `--brief-file`, `--effort`, `--skill`,
  `--workspace-rules`, `--step-of`. It adds no `--conduct` and no
  `--no-conduct`. A child therefore inherits a global
  `DUN_CONDUCT=1` or config `on: true` unchanged, and only the
  `--no-spawn` grant gate stops it. A step child whose spawner
  granted it spawn would conduct its own plan.
- **`--plan` imports.** `import.go:80` and `import.go:254-255`
  call `conductOn()`; there is no plan-import exclusion. A
  person-started `--plan` session is a root session, so
  conducting it is consistent with "root/ask sessions only".
  Eval arms that import a plan and expect the main session to
  work steps will flip unless they pass an explicit opt-out.
- **TUI and headless `-p`.** Both pass the flag through only
  when given: TUI at `cmd/dun/main.go:627` and
  `internal/tui/tui_engine.go:259-260`; `-p` through dund at
  `cmd/dun/main.go:672`. dund's `allowedFlags`
  (`internal/dund/engine.go:157`) allows `--conduct` as a bool,
  and dund injects no default. So today the TUI and `-p` get the
  default only from the nudge, never from the spawn.
- **dun-acp / desk.** No `conduct` reference exists in
  `internal/acpgw` (grep: no matches). The gateway and desk
  have no conduct control today; a root session started through
  them would get whatever the harness nudge resolves to, and
  children would get the same, subject only to the spawn gate.
- **Workers and non-interactive runs.** `Config.Worker`
  (`internal/harness/harness.go:477-482`) has no conduct
  exclusion in `conductOn`. Neither does any headless marker
  visible in `conductOn`.

### Decision for subtask 1

Do not flip the registry preset. Put the default in a root
predicate inside `conductOn`, and add an explicit opt-out
consulted before the nudge:

1. Opt-out first: a new `--no-conduct` flag, `DUN_CONDUCT` set
   to any value other than `1`, and config.json
   `nudges.conduct.on: false` must each turn conduct off even
   when a default would turn it on. Today none of the three
   can, for the reasons in section 1.
2. Root predicate: conduct by default only when the session is
   not a child and not a worker and not non-interactive. The
   harness already carries child markers dund sets at spawn:
   `StepOf` (`--step-of`), `Subject` (`--subject`), `Brief`
   (`--brief-file`). A plain act child with none of those
   markers is not excluded by markers alone, so dund must also
   pass `--no-conduct` to every session it spawns (brief
   children in `childRec.flags`, act children, plan owners
   spawned by another session). Marker predicate and dund
   flag are belt and braces; the flag is the one that covers
   act children.
3. `--plan` imports: treat as root. Subtask 1 must make the
   eval arms that need main-agent work pass `--no-conduct`
   explicitly, and audit for arms that relied on the absence
   of a flag rather than on `Conduct: false`, which never
   opted out.
4. `conduct.max` stays 1 by default. The knob default is 1,
   shared isolation runs more than one child only on disjoint
   write sets, and the other isolations are refused until
   phase 2. Raising the default to 4 would change what an eval
   measures (parallelism, timing, join order) and is not
   justified by the code read here. `DUN_CONDUCT_MAX` and the
   config knob remain the way to raise it per run.

## 3. Main-agent tool calls: enforced today, or only prompted?

Not enforced by tool name. `conductOn` call sites found:

- `advance.go:222`, `go.go:188`, `go.go:247`,
  `loopfire.go:54`, `planfile.go:475` (`NoStart`),
  `planverbs.go:170`, `profiles.go:247`,
  `stepchild.go:225`, `stepchild.go:597`, `import.go:80`,
  `import.go:254`, `conduct.go:643`, `conduct.go:422`
  (the `PlanStepNote.Conduct` stamp).

These change plan behaviour, dispatch, and prompt text. The
only refusal found is at `conduct.go:643`, on starting a todo
step whose agent is not `sub` when conduct is off. No site
refuses a tool call by name when conduct is on. The conduct
nudge text (`nudges.go:259-261`) is the only instruction that
the main session does not work steps. The main agent can
still call research and task tools today.

### Where the gate and the count belong

One place, at tool dispatch in the harness, checked before the
tool runs, only when `conductOn()` and the root predicate hold.
Children are exempt because the predicate excludes them, not
because of a separate exemption list. If the gate lives in
prompt text or in `dunctl` it can be routed around.

Allowlist for the root session in conduct mode, by tool family
as named in the codebase:

- Plan edits: the `plan.*` tools (e.g. `plan.add`, seen in
  `internal/harness/agentnode_test.go:44` and
  `advance_test.go:105`), plus reading the session's own plan.
- Hand-offs: `dunctl agent run` / the `plan_spawn` verb
  (hand-off recommendation in `nudges.go:253-256`; step
  dispatch in `stepchild.go`).
- Person messaging: `dunctl ask` / `ask_user` (named in
  `nudges.go:308-310` and `cmd/dun/main.go:316`).

Everything else is refused: exec/bash, file read/write/edit,
web and research tools, memory and skill tools, probe
sub-agents, and peer messaging other than asking the person.
Subtask 2 must enumerate the exact registered tool names from
the tool registration code before writing the allowlist; the
family list above is the decision, the registration is the
enumeration. The refusal must name the hand-off verb that
replaces the refused tool.

Count: record at the same dispatch point, one classification
per call (allowed plan edit, allowed hand-off, allowed
person message, refused), aggregated per ask (the root
session's current ask) and emitted on the existing session
event path. Do not add a second counting mechanism. No
existing per-ask main-agent tool-call count was found; the
feature-tree spec `sp_1majctns1fwdsa9688d1sr` named in the
plan brief has no match in this repository, so subtask 2
creates the measurement rather than wiring an existing one.
The recorded classification is what proves the CF2 tool-call
scenario; a prompt line does not.

## 4. Producing a three-task DAG (subtask 3)

`internal/harness/conduct_test.go` already proves a two-step
imported plan: step 2 needs step 1, only step 1 dispatches
(`conduct_test.go:120`). `stepchild_test.go:110-116` proves
two children at once under `ConductMax: 2` on disjoint steps.
What is not proved is a chain of three or more needs, each
with an owner and a done-when, dispatched to a sub-agent
with no person input, with a dependent held until its need
is done. Subtask 3 extends the `stepHarness` pattern to a
three-step needs chain and asserts: dispatch order respects
`needs:`, each step's record names an owner (`agent: sub`)
and a `done_when`, and a step does not dispatch while its
need is open. Step recording already exists: `stepStat`,
`stepNote` (`conduct.go:418-424`), and the import result
(`import.go:254`). If the new test exposes a recording gap,
fix only that gap.

## 5. Proving CF2 blind (subtask 4)

The goal format is in `tools/ux/goal.go:1-42` and
`parseGoal` (`goal.go:60-109`): a `#` title, `fixture:`,
`## Task` (the only text the driver gets), `## Checks` lines
of the form `- <what>: \`command\``, where a command is an
`ux check …` machine check or a `screen "..."` / `screen -not
"..."` screen check, and `## Script: old` whose lines must be
trial commands (`look`, `click`, `type`, `key`, `back`,
`scroll`, `done`, `wait`), starting with `look`.

`TestGoals_ParseWithADeskScript` (`tools/ux/goal_test.go:14-42`)
globs `ux/goals/*.md`, requires at least 4 goals, a
`ux/fixtures/<fixture>/fixture.json`, an `old` script of at
least two lines starting with `look`, and no `asks` script.
It parses only. As `goal.go:6-7` states, a goal's `target:`
is optional and "nothing gates on it" in `go test`. The trial
itself runs with `bin/ux-desk` at phone and desktop widths.

Blindness rules for `ux/goals/make-an-ask.md`:

- The `## Task` must state only the ask and the context the
  person added. It must not name conduct, DAG, sub-agent,
  owner, or done-when: those are what is checked, and naming
  them tells the driver the answer shape.
- The ask must need three or more tasks, with at least one
  task needing another, so a flat list of independent tasks
  fails the DAG check.
- Checks must observe the result, not the prompt: a machine
  check on the plan file or events for the needs chain, an
  owner on every task, a done-when on every task, and a
  sub-agent start for each task with no person input after
  the ask. Screen checks alone do not prove owners or
  done-whens unless the desk shows them; subtask 4 must use
  `ux check` verbs that read the plan or the session events
  and must not invent a verb `tools/ux` does not have.
- The `## Script: old` is the harness's own desk script for
  the same goal: add the context, make the ask, look at the
  result. It is not the blind trial's driver text.

## Open questions left to the dev subtasks

- Subtask 1: the exact non-interactive marker. No such
  marker was found in `conductOn`; cmd/dun must set one, or
  pass `--no-conduct` on the headless paths, before the
  default can exclude them.
- Subtask 2: the exact registered tool names for the
  allowlist, and the existing session-event hook the count
  should ride. Both need a read of the tool registration
  code, which this research did not open.
- Subtask 4: which `ux check` verbs read a plan file or
  session events. `goal.go` names the command shapes, not
  the verbs.
