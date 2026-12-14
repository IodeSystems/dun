# Attention: notify, aside, and settle

Status: design, 2026-11-07. Part of it is on branch `idle-check` and is marked so.
The rest is a proposal and waits for the owner's decision (see "Open decisions").

The question this document answers: when something happens in a session (a job
ends, a child reports, the plan changes, the user goes away), does dun **wake** the
model, or only **update what the model will see** the next time it runs? A wake
costs a model request. A missed wake costs the work: an agent sleeps while a job is
wedged or a plan node waits for an owner.

`docs/mid-turn-messages.md` explains how a buffered message rides into a tool
result. This document is about which messages exist, when each one may start a
turn, and what changes.

## Principles

1. **Wake only for a decision.** A notify means "the model has something to
   decide now": a job ended, a child asked a question, work is ready with no
   owner. Everything else is information for the next time the model thinks.
2. **State is keyed; events are not.** Information that describes a current state
   (a job is quiet, the plan board, the open paths) is an aside with a key: a newer
   one replaces the older one. An event (a job finished) is a notify, and a
   notify can carry the state with it.
3. **Never wake to say that nothing happened.** A heartbeat about a silent job is
   not news, unless the agent is waiting on that job and no turn comes to carry
   it (see escalation).
4. **The user's message always wins.** It lifts into the running turn, or it
   starts the next one. Queued notifies ride with it; they do not take a turn of
   their own in front of it.
5. **No guessing from text.** Triggers come from facts dun has (a timer, a job's
   process group, the plan graph, the user's input), not from parsing commands or
   the model's prose. A replay on 2026-11-07 showed how brittle the text route is:
   a "changed but never ran it" detector over shell commands first misread
   `2>&1` as a file write, and after the fix it still nagged 22% of passing turns
   to catch 62% of failing ones.

## What exists

### The queue (`internal/harness/queue.go`)

Every message for the model goes into one buffer, `h.queue`. The kinds and
whether each may start a turn (`queuedPolicies`, field `causesTurn`):

| Kind | Who queues it | Starts a turn |
|---|---|---|
| `Say` (queuedUser) | the user, mid-turn | yes |
| `Notify` (queuedNotification) | jobs, children, the plan, MCP out-of-band | yes |
| `Aside` (queuedAside) | the session itself: tool set changed, recap nudge, heartbeats, plan line | **no** |
| peer, peer quiet, service | other dun sessions, dund | yes, no, yes |

Delivery, cheapest first:

1. **Lift.** `withLiftedQueue` → `liftQueued` appends everything queued to the
   next tool result the model reads. This needs no extra request.
2. **Turn injection.** `prepareTurn` publishes what is left at the start of the
   next turn: notifies as inbox arrivals (`flushQueued`), asides silently
   (`flushSilent`).
3. **Wait.** An aside with no tool result to ride and no turn coming waits
   indefinitely.

A notify starts a turn through `h.wake`: the engine's loop, and in `--engine` mode
`drainStep` (cmd/dun/engine.go), block on it while background work runs.

### Keyed, escalating and turn-scoped asides (branch `idle-check`, `internal/harness/asidettl.go`)

`AsideWith(text, AsideOpts{Key, EscalateAfter, TurnScoped})`:

- **Key.** A newer aside with the same key replaces the queued one. In use for
  job and child heartbeats, the plan line, the recap nudge, the turn-limit
  warning. A replacement keeps the earlier escalation time, so a stream of
  updates cannot postpone a wake forever.
- **EscalateAfter.** If the aside is still undelivered after this long, it
  becomes a notify and wakes the agent. Used only by the job and child
  heartbeats (`--aside-escalate-ms`, default 5 s, 0 is off), at most 3 times
  per job or child, and never for an idle child. If it is delivered first
  (lifted mid-turn), it never escalates. This closed a gap measured on the
  design: an agent that ended its turn to wait on a job that then went silent
  was never told, because "still running, quiet for 5m" could not wake it.
- **TurnScoped.** Dropped when the next turn starts. Used by the turn-limit
  warning, which describes only the turn that queued it.

### Background jobs (`internal/harness/bgjob.go`, `internal/harness/jobs.go`)

| Trigger | The model gets | Kind |
|---|---|---|
| the job ends | exit status, duration, log path | notify |
| `every_bytes: N` | "+N bytes, +M lines written since the last report", no output text | notify |
| `every_secs: N` | the same, at most every N seconds (N is at least 60) | notify |
| a 13th report within an hour | either report above | aside, until the person's next message |
| quiet for 1m, 5m, ... | "STILL RUNNING, quiet for 5m", plus a process sample: CPU and IO rates and a verdict from `procstat.Usage.Verdict` (waiting on disk or IO, only zombies left, nothing running, asleep) | keyed aside, escalates |
| `mute`, `kill` | no more reports; end it | |

Gaps: the stall verdict is computed only on the quiet heartbeat, so a job that
keeps printing (a spinner) while doing no work is never flagged. There is no
trigger on an error line; the pattern filter was removed in the jobs rework, and
`every_bytes` is the coarse stand-in.

### Child agents (`internal/harness/subagent.go`)

- A child's report (it finished, or it asks something) is a notify to the parent.
- While it works, a quiet reminder with its status is a keyed aside that
  escalates, like a job's. An idle child's reminder never escalates.
- `agent({id, tell})` steers it.

### The plan (`internal/harness/plan.go`, `docs/taskplan.md`)

- At the start of each turn, the open plan is an aside, "[plan] ...", keyed
  "plan" (on `idle-check`).
- A child's change to nodes the main agent owns is an aside to the main agent
  (`planTell`). The user's change to a child's nodes is a notify to that child.
- `/plan approve`, edit and drop are notifies: the user asks the model to act.
- When a child publishes plan nodes, the main agent gets a notify that names
  the nodes now ready and says to hand them to an agent (`planFromChild`). So
  part of "the frontier moved" exists. Nothing wakes the main agent when a node
  becomes ready in another way (a dependency done by the main agent or a child
  that publishes nothing), when a node becomes blocked, or when the whole plan
  is done.
- The user's `/plan edit` and `/plan drop` are said to the main agent as an
  event beside the board (keyed per node and field, so a second edit replaces
  the first): the board cannot show what the user changed, and a dropped node
  only disappears from it.

### End of turn (`internal/harness/idlecheck.go`, agentkit `Session.OnIdle`; branch `idle-check`)

- `--non-interactive`: when a turn that used tools tries to end, the model gets
  the checklist once: list each stated requirement, check each by running it
  where it can run, and keep working while one is unmet and can still be
  fixed. The wording matters: "check, then give your final message" made a
  TB2.1 trial stop while it admitted a failing requirement.
- Both modes, main agent: open plan items at the end of a turn get one note.
- Interactive: no checklist.
- Bounds (USER 2026-11-18): no check in an automatic turn that made no tool
  call; a blocked node is not listed; the open nodes are not listed again
  while the plan (ask nodes included) is unchanged since the last check, in
  this turn or an earlier one; the count is the turn's, not the attempt's, so
  a retried turn gets no new checks.

### Unrequested turns (`internal/harness/autoturn.go`; USER 2026-11-18)

- **Origin.** Each turn is the person's (a message they typed, or one typed
  mid-turn that a Continue carries, or a `dun msg` from a shell), user-set (a
  `[loop …]` or `[scheduled …]` firing) or automatic (a job's finish or
  report, an escalated heartbeat, a child's report, a server's or a peer's
  wake, the settle, dund's `[automatic]` continue).
- **Budget.** While an ask is open (todo or doing), automatic turns run as
  before. With none open (a blocked ask is not open), at most 3 automatic
  turns start in a rolling hour. Past that a wake starts no turn: what it
  brought is written into the conversation (claimed, so nothing is pending),
  counted, and shown as `idle: N notes waiting` (turn_state's
  `notes_waiting`: TUI status line, web header, `dun ps` session row). The
  person's next message resets the count and reads the notes. User-set
  firings are not counted and never held; they open no ask and arm no settle.
- **No questions in rounds dun added.** After the turn-end check, the round
  right after a plan nudge or stall, and every round of an automatic turn
  with no open ask: `ask_user` returns a tool error that says to block the ask
  (`plan_close` outcome `block`, the question as the reason). The tool stays
  in the set (a set that changes per round re-reads the prompt). The blocked
  node shows its question (`why`) in the TUI and web plan views.
- **Idle suggestion once per idle.** The engine makes the call once between
  two turns, whichever client asks; a later ask gets the same answer. After a
  turn the person did not start, none until a presence ping.
- **Peers** (dund `peer.go`). 20 wakes an hour per sender → target; and when
  A woke B, B's reply to A is delivered with wake false unless a person wrote
  in A or B since. The sender's tool result says why it did not wake.

### Other session messages

- Slash-command echoes to the model (`[control/...]`) are gone. A setting is
  not a request; the plan gate's refusal says what plan mode means.
- `/file` changes are an aside listing every open path and its mode, because a
  model told only "on" could not tell read from write.

## What would change

### 1. Delayed settle (interactive)

Built on branch `settle` (`internal/harness/settle.go`; `--settle-delay`, `DUN_SETTLE_DELAY`, control `presence`).

The quiet wake reviews work that is open and inactive while the person is
idle; it is not a check after every tool-using turn (Carl 2026-12-09,
`decisions.md` "The quiet wake reviews open work only"). When the person's
turn that used tools ends, the session is eligible for one settle. The
settle timer (2 minutes) runs only while there is **open work**
(`settleOpen`):

- a plan node ready (todo, its needs done) or doing that no child works: its
  owner is the main agent and no background job of the session runs, or its
  owner is a child that is not running and has no spawn queued for it (an
  idle child holding a finished step counts: the parent has to review it);
- a blocked node: a decision waits;
- news queued that no turn has read (a job's or child's report, a peer's
  message).

Archived nodes are not counted. Open work is checked at both ends: as any turn
ends while the session is eligible (a job's wake turn may leave a node
stalled: that arms it), and again as the timer fires (a child may have taken
the node meanwhile). With nothing open at the fire there is no wake and nothing
is owed, and the session stays eligible. The prompt ends with what is open
("Open now: plan node(s) 3, 4 with no one working them; blocked node(s) 5.").
A tool turn that leaves nothing open arms nothing.

- **The user replies first:** the timer is cancelled. The user is the check, and
  nothing is spent.
- **The user is active at a client:** the timer restarts. The engine never sees
  keystrokes; a client sends control `presence`, at most every 10 s, and the
  engine only restarts a running timer.
  - **TUI:** a keystroke, a paste or a wheel scroll (which covers reading in a
    pane), once a turn has ended in it (`internal/tui/presence.go`).
  - **webterm** runs the TUI in a pty (`internal/dundcli/web.go`), so its
    keys and scrolls reach the same code.
  - **Web and mobile** (`mobile/src/lib/presence.ts`): typing in the
    composer, scrolling the transcript, focusing the composer, the app
    becoming active again; only while the session is idle.
  - **ACP** has no keystroke stream, so anything the editor sends for the
    session counts (`internal/acp/session.go`, `presence`): a prompt, a
    cancel, a permission or form answer, a config change, a `session/load`.
  - A client with no person (a `--engine` or `-p` script, a peer, dund) sends
    no pings, and only a reply cancels the timer.
- **Typing does not cut a settle turn that has started.** Only a sent message
  does (head chop, below): keystrokes are not a reply.
- **The timer fires:** one settle turn. The model compares what it did with the
  request, finishes what it can without the user, and ends with a status report
  that offers four outcomes:
  - **done:** what was done;
  - **remaining:** what is left, and that it continues;
  - **needs you:** a decision only the user can make;
  - **waiting on:** a job or an agent by id, and what for. The model ends the
    turn; the job's finish wakes it. It sets reports (`every_secs`,
    `every_bytes`) only if it must act on progress before the end.
- Work a running child or job carries is not open: its end is a notify that
  wakes the model, and that turn's end checks again. "Waiting on" covers
  what is still running when a settle does fire for other open work.
- **Once per user message.** The settle turn never schedules another one:
  firing ends the eligibility. Only the person's message makes the session
  eligible: not a `[scheduled]`, `[loop]`, `[automatic]` or other dun-sent
  message (USER 2026-11-18). A turn that delivers the person's message
  counts whichever way the message came: a
  `user` turn, a continuation that publishes a message typed during the last
  turn, or any turn whose tool result the message rode
  (i_1m6wcq3zqank88eyxjjnbp, 2026-12-08; before then only the first did).
- **Head chop.** If the user writes during the settle turn, it is cut at the next
  tool boundary (the interrupt that exists). Its work stays in the history. The
  settle prompt is turn-scoped and is dropped. The drop only ever has to reach a
  queued notification at turn start, because the settle prompt can only be
  delivered that way: if a settle prompt were ever lifted into a tool result
  mid-turn, nothing would drop it later, and a tag-aware drop of tool results
  would be needed. It cannot happen today (the settle never fires during a
  turn); noted for that case (i_1m6wcq3zqank88eyxjjnbp, gap 2).
- **Resume.** A settle that was owed when the session stopped is recorded in the
  session file. On resume the first user message carries one line: say briefly
  what was done and what remains. No extra request is sent for it.
- `--non-interactive` keeps its immediate checklist: no one is coming back.
- **No /until run.** A settle turn starts no `/until` run: the person did not
  ask for it (`untilTurnBegin`). One that falls inside a running run counts as
  its turn.

### 2. The plan board, and plan notifies

- The plan board is **one keyed aside**, replaced on every change by anyone,
  never a pile of change notes. Built on branch `settle` (`planBoard`, `internal/harness/plan.go`).
- These plan events become **notifies**, because each needs a decision:
  - a node became ready and no child owns it (the frontier moved);
  - a node is blocked;
  - the whole plan is done (this ends in the settle report).
- The settle reads the same states, as state rather than events (Carl
  2026-12-09): a ready or doing node no child works and a blocked node are
  open work, and arm it; a plan that is done is not, and arms nothing. As of
  2026-12-09 the three notifies above are not built beyond `planFromChild`
  (see "What exists"); the settle is what reviews such a node once the
  person is idle.
- Everything else about the plan stays an aside.
- Children never notify the user. The user hears from the orchestrator, through
  its settle report and its "needs you" outcome.

This is the orchestrator pattern: the main agent may delegate planning to a
child, hands out the nodes, and talks with the user. It must know when there is
work to hand out or a decision to make, and it must not be woken by every node
a child marks done.

### 3. Notify debounce

Notifies that arrive within a few seconds of each other go out as one wake.
Three children that finish together cost one turn, not three. Build this only if
bursts show up in practice.

### 4. Notify plus state

A notify can carry the current state as a keyed aside. For example, "job #3
ended" (notify) arrives together with the jobs board (aside, keyed "jobs"), so the
model sees the event and where everything stands, in one delivery, and the board
does not pile up.

### 5. Stall verdict in progress reports

The process sample already taken for the quiet heartbeat also goes into the
`every_bytes` and `every_secs` reports, so "+2 KB written; CPU 0%, IO idle 4m"
tells the model that output continues but work does not. The sample exists, so
the cost is small.

## Not doing

- **A text detector for "changed but not checked".** It is brittle (see Principle 5).
  The reliable signal is a wrapped file system: `git status` in a worktree,
  `docker diff` under Docker isolation, a watcher or a capped mtime scan
  otherwise. That is a separate design.
- **A general "asides wake after N ms on idle".** It would buy a request to read
  slash-command echoes or recap nudges. Escalation per aside replaces it.
- **A trigger on error lines in job output.** It was removed in the jobs rework
  on purpose; it is not brought back here.

## Is it a good idea

Yes, as two steps.

1. **Settle and the plan board as one keyed aside.** These are small. They use
   pieces that exist (timer, interrupt, turn-scoped and keyed asides, the session
   file). They give the interactive user the end-of-turn report that the
   benchmark showed is needed: on TB2.1 at GLM-5.3 low effort, models in both dun
   and pi declared victory after a few steps. pi's failing trials ended after 2 to
   6 rounds, and dun's end-of-turn check turned some of those into passes.
2. **Plan notifies, debounce and the stall verdict,** only after step 1 is
   measured.

Risks:

- **Cost.** At most one settle turn per user message the user walks away
  from, and since 2026-12-09 only when work is left open. Most are short: a
  few hundred tokens, mostly cached.
- **A settle that fires while the user reads.** Two minutes may be too short for
  a long reply. The delay must be easy to change, and measured.
- **The orchestrator woken too often.** That is why only actionable plan events
  notify, and debounce exists.
- **Complexity.** Each piece is small, but together they are a policy. That is why
  this document exists, and why the measurements below decide step 2.

## Measurements

- **Settle yield.** The share of settle turns that lead to more work (tool calls)
  instead of only a report. Near 0%, the delay is too short or the turns are
  already complete. High, the settle is worth its cost.
- **Wakes per orchestrated task,** and how many of them led to a dispatch or a
  decision.
- **Notify bursts:** how often two or more notifies arrive within 5 s. This
  decides whether debounce is built.

## Open decisions (owner)

1. **The settle delay:** 2 minutes of no reply and no client activity is a
   guess, and settle yield is still unmeasured. Kept at 2 minutes on
   2026-12-09: narrowing the trigger to open work changes what a settle
   costs, not how long a reader needs.
2. **Is a settle turn allowed to start a turn?** The rule is: only a user message,
   a dun message or an MCP out-of-band event may start a turn. A settle is a
   dun-originated wake. This document counts it as a dun message.
3. **Does the settle report stay in the context?** It is a summary for the user.
   It can be folded like any other entry, or dropped after the user's next message.
4. **Children and the user:** children never notify the user directly; only the
   orchestrator does. This document assumes that.
