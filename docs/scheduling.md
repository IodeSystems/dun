# Scheduled messages and loops

Why `/schedule`, `/loop` and `dunctl loop` are built the way they are. Code:
`internal/trigger` (the engine: the clock, gates, the runner),
`internal/dund/schedule.go` (dund's store and rules on it),
`cmd/dun/schedule.go` (the commands, the time parser),
`internal/harness/loop.go` (`dunctl loop`), `internal/harness/loopctl.go`
(the link to dund; the legacy tool is gone), `proto/schedule.go` (the wire
types).

## One engine

Request (Carl, 2026-12-17, the simplification pass): one trigger engine,
hosted the same way in dund and the gateway. "A watch is a loop with a
gate. A living artifact is a watch whose output is a file."

- **An entry is a when, an optional gate, and an action**
  (`trigger.Entry`, embedded in each host's entry type). The when is an
  interval, a cron expression, an idle trigger, self-paced, one instant (a
  message for later), or the host's word only (`Events`: a plan's
  change, a poke). The gate is a command; the action is the host's.
- **What is an entry:**

  | host | entries | gate | action | store |
  |---|---|---|---|---|
  | dund | `/schedule`, `/loop`, `dunctl loop set` | `--gate` (where it runs follows who set it) | a user message, or a plan firing (`LoopFire`) | schedule.json |
  | gateway | `dun_loop` | `gate` (the person allows it) | a turn (`promptAs`) | loops.json |
  | dund, gateway | a plan's watches, scripted artifacts, plan.mmd (`plansvc.Live`) | the watch's or render's command | tell the step's worker / write the file | `.runs/<key>/` |
  | dund, gateway | a step's deadline (`plansvc.Live`, deadline.go) | none: an instant, the warning then the deadline | tell the owner, escalate (dund's ask), alternate (the fallback opened) | `.runs/deadline-<step>/` |

- **The engine keeps** (`trigger.Engine`): one goroutine, one timer on
  the earliest entry, never past a minute (below); one run of an entry at
  once, a trigger during it making one more after; `Ready` before the
  gate (a busy session defers a loop, `Pending`, and the turn's end wakes
  it: `Wake`); a burst staggered; a gate off the look, its result filed
  only for the entry as it was, a pass going at the next look; a closed
  gate counted (`Gated`) and moved on by the pace, a failed one (a
  watch's) backing off; a run that could not go put back as if it never
  went; the cron, idle and self-paced arithmetic. **The hosts keep** their
  stores (each file loads as it did: the entry's JSON is the old one,
  field for field) and their rules: who may change what, what a firing
  says, where a gate runs.
- **One runner** (`trigger.Shell`): bash in its own session and process
  group, killed with the group past its time and once it exits, streams
  apart (a render's stdout is its file) or one pipe in order (a gate's).
  dund's gates, the gateway's gates and done-when checks, and plansvc's
  `ShellRunner` all run on it.
- **An instance per store**, not one per host: dund runs two (its
  schedule and its Live), as does the gateway (its loops and its Live).
  An instance is one entry type, so the engine is typed (generic) and a
  host's tests drive its own clock; the two in a host share nothing to
  coordinate.
- **A deadline costs nothing before it is due**: one instant on the
  engine's timer, no process. A watch's tick is one `bash -c` (60 s at
  most) and two small files; a model turn runs only on a changed output,
  a warning, a `tell`, and the person's answer to an escalation
  (docs/notes/watch-and-deadline.md). A deadline's clock is the engine's
  (`time.Now`), so the instant and the check agree.
- **Where a stop condition plugs in**: `Engine.Ended`, asked after each
  run that went, may end the entry; the gateway's `count` is one.
  `/until` (`internal/harness/until.go`) stays the engine-side turn
  budget for now; the single budget replacing it would end a loop
  through `Ended`, not through a second clock.

Request (USER, 2026-10-27): "managers might need to push scheduled events or
change messaging if needed" → "Push the send date, alter message"; "same
with /loop (like claude it installs a loop_ctl() tool)".

## Where it lives: dund

- **The scheduler is in dund, not in an engine or a client.** A message set
  for tomorrow 9:00 is set so the person can leave: no client is attached
  when it fires, and the engine has been stopped by the idle reaper (30
  minutes of nothing) long before. dund outlives both, and already starts an
  engine again on a command (`session.send` → `ensureRunning` with
  `--resume`). So a firing is just a command, and nothing new is needed to
  wake a session.
- Entries are kept in `<dund dir>/schedule.json`, beside `sessions.json`,
  written whole to a temp file and renamed, as the registry is. They survive
  a dund restart. A session with an entry scheduled into it is not forgotten
  for being empty (`dropIfEmpty`, `New`): that message is what will be asked
  in it. Forgetting a session drops its entries.
- **One goroutine, one timer on the earliest entry** (the engine's), and
  every operation a scan. Entries are typed by a person one at a time; an
  index would be a second thing to keep right.
- **The timer is never trusted past a minute** (`schedMaxWait`). A monotonic
  timer does not count time a laptop slept, and does not see the wall clock
  move (NTP, DST). Waking once a minute to read the wall clock makes "15:00"
  mean the wall clock's 15:00.
- The scheduler takes no other lock while holding its own; `busy` and
  `deliver` reach into sessions and are called with it released.

## Delivery

- **A firing is a user message** sent with `session.send`, the path every
  typed message takes. A busy session therefore queues it into the running
  turn (mid-turn messages, `mid-turn-messages.md`); dund adds no queue of its
  own.
- **It is marked by a text prefix**, as dund's `[automatic] ` resume is:
  `[scheduled 14:02 for 15:00] <text>`, with ` from session <name>` when it
  was set in another session, and `due 15:00, sent 15:42` when it went more
  than a minute late (dund was down): the model must not take "the deploy at
  15:00" to be now. The TUI shows such a row with a ⏲ mark (`userRowAt`).
  The bracket is one short line because every first request is measured.
- A firing whose engine would not start is put back a minute later
  (`schedRetry`); one whose session is gone is dropped and logged.
- **Nothing fires while a dund upgrade is pending** (Carl 2026-11-10;
  `scheduler.held`): a firing starts or extends a turn, which the restart
  would wait for. The entry keeps its time, so it is due when the hold ends
  — in the next dund, or at once after a failed upgrade — and goes once,
  with the "due …, sent …" bracket when it is late.
- Target: this session by default; `--to <address|name|id>` names another
  of the owner's sessions. Names are dun_list's (`<folder>:<hhmmss>`),
  computed over every session of the owner, not only the loaded ones (a
  message may be for a session asleep until it arrives); the live-only names
  are tried too. An address is docs/notes/coordinators-and-asks.md's
  grammar. `resolveSession` is the one resolver: `dunctl msg` takes its
  target the same way, and is delivered the same way, at once
  (docs/sessions.md "Messages").
- Times are parsed in the engine (`parseWhen`), which runs as the person, in
  the local zone: `10m`, `2h30m`, `15:00` (tomorrow once passed), `tomorrow
  9:00`, RFC3339. dund only sees instants. `push <id> +1h` is relative to
  the entry's current time; `push <id> 1h` to now.

## Loops

- **A loop is a repeating entry**, not a second mechanism: `Every > 0` moves
  its time on by `Every` each run; `Every = -1` (`proto.SelfPaced`) is paced
  by the model. `/schedule list|push|edit|cancel` apply to loops as well.
- **A cron trigger** (`/loop cron "<expr>" <prompt>`) replaces the interval:
  five fields (minute hour day-of-month month day-of-week, Vixie dialect —
  ranges, steps, `*/k`, names and uniquely-abbreviated month/weekday names),
  in the local zone, parsed in the engine by `internal/cron` like `parseWhen`
  parses a time. dund keeps the expression on the entry (`SchedEntry.Cron`,
  so an old schedule.json loads unchanged) and computes the next named
  minute after each run — the first one strictly after this run — so the
  expression's wall-clock minutes keep across a sleep and across a DST
  change: a minute the spring-forward gap swallows is skipped, not shifted,
  and a fall-back minute is counted first. An expression naming no instant
  within 8 years is refused at add; one from a save that names none is
  dropped with a log line. An interval and a cron expression together are
  refused.
- **An idle trigger** (`/loop idle [after] <prompt>`) replaces both: the
  loop has no firing time of its own (`At` is a cooldown, not a run). The
  minute tick asks the session's idle predicate (`session.loopIdle`, wired
  in `service.New` beside `busy`): out of a turn for `after` (default 0: as
  soon as a turn ends — the clock runs from the last turn's end, `noteTurnEnd`,
  else from the session's last engine event; a session with neither, which
  is every session a restarted dund loads, starts the clock at the first
  look and is not idle at it, so a restart does not fire every idle loop at
  once) and with no child of it running or waiting (`proto.AgentBusy`) —
  the measurement covers the session and its children, because the purpose
  is to follow the work, not the clock, and a plan firing while children run
  would over-dispatch. A firing moves the entry to the `schedRetry`
  cooldown, and a prompt loop then waits for a turn to end after its
  firing (the turn the firing starts), so an engine slow to start cannot
  fire it twice; a plan firing starts no turn and keeps the cooldown alone.
  A firing that could not be delivered puts its `Fired` back. An interval, a cron expression and an idle trigger are
  never two at once, and a negative `after` is refused.
- The first run is at once (as Claude Code's `/loop`). The next is counted
  from when a run actually went, so a dund that was down for an hour fires
  one late run, not a burst.
- **A loop run waits while its session is in a turn**: a loop prompt
  stacked on its own previous run, still going, is the one message nobody
  wants. It is `Pending`, and the turn's end (`loopTurnEnded` →
  `Engine.Wake`) makes it due at once, as the gateway's always did; it is
  rechecked a minute later besides, should no end be seen. A one-shot
  message goes anyway; it is news.
- **Self-paced**: a run leaves the entry with no time (`Awaiting`) until the
  session's turn ends (dund sees `done`/`error` in the event reader). If the
  model ran `dunctl loop next` in that turn, its time is set already; if not, the
  default (`selfPaceDefault`, 20m) applies and a `schedule` notification in
  the session says so. A dund restart while one is awaiting applies the
  default, since the new dund will never see that turn end. So does an
  engine that exits mid-turn (`/exit` stops it, or it crashes): found live,
  a `/loop` typed just before `/exit` was left waiting with no time at all.
- "Busy" is in a turn AND loaded. dund reads busy from the engine's events,
  and an engine stopped mid-turn sends no `done`; found live, a loop was
  deferred twice for a session with no engine.
- Interval bounds 1m..24h (`loopMin`, `loopMax`), also the clamp on
  `dunctl loop next <interval>` (`loop_ctl`'s `next_in`): faster is a busy-wait paid in model calls, slower
  is a reminder, which `/schedule` is for.

## Gates

Request (Carl, 2026-12-09): "/loop needs to support bash gate. something
that runs the cmd and if is successful it triggers the llm side of the loop
w/ a reference to the last command's exec out dir if the output is large,
otherwise, it supplies the output as a part of the llm trigger". Code:
`internal/dund/schedgate.go`.

```
/loop 10m --gate 'curl -sf localhost:8080/health' say what changed
/loop --gate "make check" fix what broke          (self-paced)
/schedule edit 3 --gate 'test -s out.log'         (set; --gate '' clears)
```

- **The gate runs in dund, before the firing.** A closed gate costs no
  engine start and no model call: that is the point of a gate, and why it
  is not something the model runs at the top of each run. A person's gate
  runs as the person (dund's user), `bash -c`, in the session's workspace
  (the folder it was started in; a `--worktree` session's worktree is not
  known to dund across restarts on this path, so not that), stdin
  /dev/null, stdout and stderr into one buffer in order, as exec captures
  them (8 MiB kept in memory). Where a model's gate runs is below.
- **Its time limit** is 5m (`gateTimeoutMax`), and for a fixed loop under
  half its interval (a 1m loop's gate gets 30s; `trigger.HalfPace`, the
  gateway's rule too): a gate that ran into the next run's time would
  stack runs. A timed-out gate's process group is killed
  (`trigger.Shell`) and counts as closed. A gate under way when dund
  closes or detaches (an upgrade) is killed the same way and is cut
  (`trigger.Result.Cut`): the entry stays as it was, no run counted, not
  moved, so the next dund runs the gate again when it is due. Close waits
  for it; Detach at most `stopGrace` (a docker gate ends by `docker stop`,
  which a hung daemon never answers). Nothing saves the schedule after
  either; a gate that ends past Detach's bound saves nothing.
- **Exit 0 fires; anything else skips the run.** No message: the entry
  moves on by its interval, a self-paced one by the last `dunctl loop next`
  interval (`schedEntry.Pace`), else `selfPaceDefault` (20m) — the model's
  own pace is its best guess at how often to look. The entry counts the
  runs skipped since it last fired (`Gated`) and keeps the last gate run
  (`GateLast`: time, exit, timed out, first line); `/schedule list` and
  `/loop` show both, `dunctl loop ls` the command.
- While a gate runs the entry is not due (`gating`); its result is filed
  only if the entry still has the time and gate it ran for (a push, cancel
  or re-gate meanwhile drops it). A pass is fired at the scheduler's next
  look, through the same path as any run, so a session that went busy
  meanwhile defers the run and the gate runs again then: its output would
  be stale. Neither map is persisted: a dund restart runs the gate again.
- **The firing carries the output.** The bracket says so briefly —
  `[loop 3, run 2, every 10m, gate passed (exit 0; 2 runs gated out): …]`
  — then the prompt, then `Gate output (exit 0):` and a fence holding
  `$ <cmd>` and the output. Up to `execInlineMax` (20k) it is whole. Past
  it, `harness.CapExecOutput` clips it as exec clips a foreground result
  (head and tail on line boundaries, the one-long-line case paged by
  offset), and the whole is saved as `gate-<loop>-<run>.out` in the
  session's jobs dir, `harness.JobsDir(harness.SessionFile(workspace, id))`
  — `<temp>/dun-<uid>/jobs/<session>/` (`harness.MkJobsDir`, private),
  the dir dun's job output goes to, which the model reads with no grant (`sessionReadDirs`). dund calls the
  harness's own functions for the clip and the path rather than copying
  them: dund already imports harness (`SessionFile`, `PersonText`).
  An engine before v0.27 (no `private-tmp` in its link hello or ready)
  reads `<temp>/dun-jobs/<session>/`: the output goes there when that dir
  is this user's, else it is not saved and the block says why
  (`gateJobsDir`; remove after v0.27.x). With no engine running, the
  private dir: dund's next start is its own build.
- **Old saves**: the newest 5 per loop are kept (`gateKeep`), older ones
  removed when a new one is written. A loop only needs its latest; a few
  more let the model compare runs.
- **Whoever set the gate, the entry keeps** (`SchedEntry.GateBy`:
  `person` from `/loop` or `/schedule edit`, `model` from `dunctl loop
  gate`; anything but `model` is the person's). `/schedule list` and `/loop` show the model's gates as such.
  A gate the person set stands: `loop_ctl` (and so `dunctl loop gate`)
  changing or removing it is refused with `harness.ErrLoopGate`, which
  says the person sets or clears it with `/loop --gate` or `/schedule
  edit`. The model's gate is its own loop's.
- **Where it runs follows who set it.** A person's gate runs on the host,
  as above. A model's gate runs inside the session's own isolation
  (`session.isolation`, read from its start args and where its engine last
  said it works — no engine need be live to answer, so a closed gate costs
  no engine start here as on the person's path): a `--docker` session's
  gate is a bare `docker run` of the session's isolation
  (`harness.DockerExec` with its image, network setting and mounts),
  stopped with the run when the bound passes. The PRESENCE of `--docker`
  is the docker kind, not its value: a flag carrying no image, or dun's
  `true` sentinel, runs the gate in dun's default image `ubuntu:24.04`
  (cmd/dun's own `defaultDockerImage` for `--docker=true`), because dund
  does not see the engine's image resolution — persisting that into
  session state so the gate can run the engine's image is a question of
  its own. Egress follows the engine's `--docker-network` default (on):
  args that never mention it still get egress, and only an explicit
  `--docker-network=false` gives the gate container `--network none`.
  The container carries none of the session's own setup — no dunctl, no
  plan dir, none of the session's env — so a gate command in a docker
  session must be self-contained. A `--worktree` session whose engine has
  reported a worktree runs `bash -c` in it;
  anything else runs `bash -c` in the workspace, exactly as a person's
  gate does. The bound, the kill, the clip and the spill into the jobs dir
  are the person gate's, whoever set the gate
  (`TestModelGateRunsInsideSessionIsolation`,
  `TestModelGateBoundedAsPersonGate`).
- Wire: new optional fields only (`SchedReq.Gate`, a pointer so `""`
  clears; `SchedEntry.Gate`, `Gated`, `GateLast`), so schedule.json from
  before gates loads, and no `v` bump.

## Plan actions

A loop's action is a prompt (above) or `plan [<step>]`, which makes no
model call at all: the firing picks the work in dund's engine and starts
the steps.

```
/loop cron "0 2 * * *" --gate 'make check' plan 4   (step 4's sub-agent, when it is ready)
/loop idle 10m --gate 'test -s queue.txt' plan      (every ready agent: sub step)
```

- **The firing is a command, not a message.** A plan loop delivers each
  firing to its engine as a `proto.LoopFire` (loop id, step, the gate's
  output) instead of the user message a prompt loop sends: the engine
  dispatches through the paths a person's `dunctl` uses — `agent run
  --step` for `plan <step>`, the go picks (`goPlan`, up to agents.max)
  for plan alone — and answers on the session's stream with a
  `proto.LoopFireDone`. Nothing is queued for the model, so a plan
  firing starts no turn and asks no question (`internal/harness/
  loopfire.go`, `cmd/dun/engine.go`). The conduct trigger stays behind
  `--conduct`; this reuses its pieces, not its trigger.
- **A run that cannot go is skipped, and counts as gated.** Nothing
  ready, the step already has a child, the step is done or dropped or not
  `agent: sub`, agents.max is full, conduct is on: `LoopFireDone` says
  `Skipped` with why, and dund counts that run in the entry's `Gated`
  exactly as a closed gate's would — the count answers "how often could
  the work not go", whatever stopped it. A second agent on a running
  step would break node ownership, so `plan <step>` on a step a child
  already works is one of the skips.
- **The typed action is kept as the entry's text** (`plan 4`), so the
  list shows what the person asked for; the firing carries the step.
  Wire: new optional fields only (`SchedReq.Plan`/`.Step`,
  `SchedEntry.Plan`/`.Step`, the two new payloads), so an old
  schedule.json loads unchanged. A step is only for a plan action and a
  plan action is only for a loop; both are refused at add otherwise.
- **The gate's output rides the step's brief** ("Gate output", `briefFor`),
  as a prompt firing's rides its message, and **a loop bound to a step
  ends when the step's done-when passes after its join** (`BindPlanLoop`,
  `loopStepDone`), skipped runs and all.
- **The action is the whole of it**: `plan`, or `plan` and one step id. A
  prompt that only starts with the word (`/loop 30m plan the next
  release`) stays a prompt.
- **A plan loop needs a trigger.** Self-paced waits for the model's
  `dunctl loop next`, and a plan firing starts no turn, so nothing would
  pace it: refused at add, in `/loop` and in `dunctl loop set`.
- **Nobody is there to answer a firing.** The engine runs it off its
  input loop, one at a time, and a step whose sub-agent needs a move the
  person must approve (a costlier model, one without zero retention) is
  refused, not asked, and the run is skipped with why. A firing checks
  the plan file first, as a `dunctl plan` call does. A run that started
  steps clears the entry's held-back count, as a passed gate does.

## dunctl loop

dun has no loop_ctl tool; the model runs (aw4
i_1m8qf95g0f3arfwb6kwye5, D4):

```
dunctl loop [ls]                          this session's loops: id, pace, runs, next run, gate, prompt
dunctl loop next <interval> [--reason …]  the loop that fired last runs next <interval> from now (clamped 1m..24h)
dunctl loop stop [--reason …]             the loop that fired last ends
dunctl loop gate '<cmd>' [--reason …]     the loop that fired last carries this gate; '' removes its own
dunctl loop set [trigger] <prompt>        the model's own loop (--every, --cron, --idle; --plan [--step N])
```

- `loop set` (`loop_set` in `SchedReq`) records the loop as the model's
  (`SetBy`), which the model may pace, stop and gate; a loop the person set
  stands against `next`, `stop` and `gate`. A session keeps one model-set
  loop: a new `loop set` replaces the model's last (as the gateway's
  `dun_loop` keeps one per session), never a person's. It must make a loop
  (no trigger is self-paced; a plan loop needs one).

- Same link (`Config.Loops`, the engine's peer link) and the same dund
  operation as loop_ctl (`loop_ctl` in `SchedReq`): next and stop act on the
  session's loop that fired last, no id. ls is the `list` operation, kept to
  the asking session's loops (`peerLink.LoopList`).
- The root's: a child may list (its root's loops), not pace or stop, as a
  child never had loop_ctl.
- Nothing in the system prompt. dund's firing bracket says it
  (`scheduledText`): ``[loop 3, run 2, self-paced: `dunctl loop next
  <interval>` sets the next run (else 20m), `dunctl loop stop` ends it]``,
  ``[loop 3, run 2, every 10m: `dunctl loop stop` ends it]``. The engine
  still rewrites loop_ctl's words in a bracket from a dund of an earlier
  build (`loopText`, until the next stable release after 2026-12-17).

## Plumbing

- `/schedule` and `/loop` are engine slash commands (`routeSlash`), so the
  TUI, the web palette and the phone all have them. The engine reaches dund
  the way `dunctl sessions` and `dunctl msg` do: a `peer_request` with op `sched`, answered
  by `peer_reply`. No new channel. The rest of the line goes as typed (case,
  spacing, newlines): the TUI hands the raw line for these two
  (`slashLine`), since its fields have lost them.
- `dun --engine` with no dund has no peer link; both commands say they need dund.
- A client lists every entry of its owner's, every session's at once, with
  `sched_list` on dund's main socket (no session): `SchedListing{entries}`.
  dun-acp reads it for the desk's Scheduled section (docs/dun-acp.md "The
  side bar's data").
- `/schedule edit <id>` with no text puts `/schedule edit <id> <text>` in the
  composer of the TUI that asked (control `schedule-edit`, like `unqueue`);
  other clients see the text as a line.
