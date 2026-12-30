# Watch and deadline (F23)

source: Carl 2026-12-29 ("watches that check, status on things, and escalate or alternate on
deadlines"), docs/product.md F23. Graph: docs/graphs/watch-and-deadline.yaml. Code:
internal/planfile/deadline.go, internal/plansvc/deadline.go, internal/dund/live.go.

- **Step fields, not a record kind.** A watch is a step field already (`watch:`, `every:`,
  `on change:`). The deadline joins it: `deadline:`, `warn:`, `on deadline:`, `fallback:`. The
  step is the ask's edge into the plan (`asks set --step N`), so an ask's watch and deadline are
  its steps'. The plan file is the store, `.runs/<key>/state.json` the clock. A record kind
  would need its own store, owner rules, desk view and spawn path; nothing it adds needs one.
- **The deadline.** `deadline: 2026-12-30 17:00` (local; RFC3339 reads too), or a duration
  (`4h`) from when dun first saw the field on the step. `warn: 30m`: a check-in before it. `on
  deadline:` a comma list of `tell` (the default), `escalate`, `alternate`. `fallback: <step
  id>`: the step `alternate` opens, required with it, written `[!]` or `[-]` until then.
- **Met early cancels.** A done or dropped step has no deadline: Livings leaves it out, the
  engine's entry goes, nothing fires. An escalation ask still open closes with its step
  (StillOpen). A changed deadline is a new one: what fired for the old due fires again.
- **One engine.** The deadline is an entry of Live's trigger engine with no gate and an instant
  (`At`: the warning, then the due), beside the step's watch. No new loop, no timer of its own.
- **At the deadline, unasked**, the plan named when it was made runs, and the step's
  `.runs/deadline-<step>/` keeps what ran:
  - `tell`: the owner is woken with the watch's status and the time it passed (one turn).
  - `escalate`: dund's own ask on the step, the existing ask card (StepAsk.Deadline, as a
    budget ask is dund's): the status, the choices, a recommendation by rule (a named fallback:
    switch to it; none: give it 1h more). The owner is told, not woken. The person's answer is
    told to the owner, woken, which carries it out: the owner has full control.
  - `alternate`: dund sends the engine the control `plan-deadline`: the step is dropped (reason
    "deadline passed: switched to step F"), the fallback opened `[ ]`, and steps that needed the
    step need the fallback. The plan event runs the queue as any edit does. The owner is told.
    The engine answers ok, or refused with the reason; dund reads the answer on the session's
    log (no timer). Refused, or no answer (the send or its start failed, no engine runs after it,
    its EngineState says stopped, gave up or restarting, dund closed), escalates: the
    same ask, the reason in its why, and the owner woken.
  - both: the switch, then the ask, which says it was made.
- **Status, no turn.** Each watch run writes its status line (the output's first non-empty
  line, 120 runes at most; a failed run "check failed: <why>") to its state.json. The history
  is the runs kept (`.runs/<key>/`, folded in the plan's view). Your asks shows, per item, its
  first linked step's status line and its earliest open deadline, computed at list time as
  `waiting` is: not kept on the item.
- **Cost per tick.** A watch tick: one `bash -c` (60 s at most, 256 KiB kept), two small files;
  no model turn. A turn runs only on a changed output (the owner woken, as before), at a
  `warn:`, at a `tell`, and on the person's answer. A deadline costs no process before it is
  due: one instant on the engine's timer.
- **Desk.** The ask's meta line gains two parts: the status line, and the time left ("2h left",
  "due in 20m", "deadline passed: escalated"). No chip, border or divider.
- **What other builders own.** No queue code changes: the switch is a plan edit, which the
  queue reads as any other. dund's session.go, planslots.go and peer.go are unchanged; the
  escalation uses the ask store's `AskPerson`, the switch `planHost.WriteCommands`.

## Gaps

- The gateway's Live has no escalate or switch hook: there, `escalate` and `alternate` wake the
  owner to do it (the notice says so).
- An ask with no step has no deadline; a watch runs on a schedule only (an event-fed watch,
  such as another ask's state change, is a command run on its interval).
- The escalation goes to the person, not owner first: the deadline is the person's line.
- The person's own tasks and waits on another person still have no box (product.md gap row).
