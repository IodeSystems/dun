# Grill of /home/nthalk/tmp/modes-plan.md

Source checked: /home/nthalk/local/src/iodesystems/dun (worktree
.claude/worktrees/agent-ad25634e670e1380b has the same tree).
Verdicts: **survives** / **wrong** / **underspecified**.

## 1. "until plan drained is absolute" — WRONG

The plan's motivating premise (§4: "no longer 'drain the plan' (absolute…)")
misdescribes what exists.

- `OwnerUntil(steps)` returns `"plan turns N"` with
  `N = min(max(untilMin=20, untilPerStep=4 * steps), untilMax=200)` —
  `internal/tasksvc/owners.go:193-206`. It is a **turn budget scaled by step
  count**, not an absolute drain condition.
- It already suspends on asks and resumes: `Harness.untilWrapAsk`,
  `untilAskEnd`, `untilAsking` (`internal/harness/until.go:193-237`), and
  clears when open plans reach 0 — "until: cleared (…) · the run settled with
  its plan done" (`internal/harness/until.go:389`).

**Change:** restate §4's motivation as "the budget is step-count-scaled and
mode-blind", not "absolute". Do not build a replacement for a stop condition
that already handles blocking.

## 2. "Many plans per session" — UNDERSPECIFIED (storage model contradicts it)

- The plan is a **sidecar of the session file**: `plansvc.SessionFile(sessionFile)`
  (`internal/plansvc/data.go:128-130`); `harness.PlanFile`/`PlanOf` read it
  per session (`internal/dund/planasks.go:104-110`).
- `PlanList` is **per principal across all their sessions**, not per session
  (`internal/dund/planasks.go:88-120`).
- `spawnOwner` registers a **new session** per spawn; `plans.running` caps how
  many start (`internal/dund/planowners.go:35-60`).

So today "many plans" already means "many sessions" — which is exactly what
§0's scenario wants (main thread stays clear). §5's "the session tracks them
as a list" implies a storage change the plan never budgets for.

**Change:** keep one-plan-per-session and say so. §0 works with the main
session spawning one sub-agent per plan; "many plans per session" should be
dropped or reworded as "many plans per conversation, one per owning session".

## 3. "Spawned sub-agent executes, main thread clear" — SURVIVES, but it exists already

- The hand-off nudge is already in the owner's advance text: "Self-contained
  (clear done when, few files)? Hand it off: `dunctl agent run --step %s`"
  (`internal/harness/advance.go:72`).
- `plan_report` carries an owner's word to its originator
  (`internal/dund/planowners.go:122-129`).
- `plan go` starts sub-agents on ready steps and reports which can go
  (`internal/harness/go.go:273-279`).

**Change:** §5 should cite these as existing machinery to use, not present
the flow as greenfield. Implementation risk if left: someone builds a second
hand-off path.

## 4. "No ask inbox, no MCP ask surfaces" — SURVIVES for grilling; the plumbing cannot go

- Ask suspend/resume is load-bearing: `untilWrapAsk` / `untilAskEnd` /
  `untilAsking` (`internal/harness/until.go:193-237`), and `PlanList` drops an
  ask whose step moved on (`internal/dund/planasks.go:88-91, 217, 268`).

**Change:** the proposal is about *where the question is asked* (chat turn,
not an MCP surface), not deleting suspend/resume. Name the cost of removing
the inbox: the desk loses its "what is waiting on me" view
(`StepAsk`/`PlanListing`, `internal/dund/planasks.go`).

## 5. Killing tasksvc — SURVIVES

- `CreateTask` / `ListTasks` / `AnswerTask` are one-line aliases of
  `PlanSpawn` / `PlanList` / `PlanAnswer` (`internal/dund/planowners.go:146-186`).
- `TaskPlan` generates the one-step plan text; `TaskStep = "1"`; the default
  done-when is "the person approves the account of what was done"
  (`internal/tasksvc/task.go:29-58`).
- `Ratchet` is ~20 lines: a done-when with a backticked command is checked by
  plansvc's close; one without needs the person's approval
  (`internal/tasksvc/task.go:60-80`).

**Change:** none — fold the ratchet rule into `plan close` and delete the
package as §7 says.

## 6. Modes are underspecified where it matters

- **Sentiment → mode has no failure mode.** §3 lists signal words but says
  nothing about what happens when the signals disagree (a goal stated as a
  question: "should we do X?"). Hysteresis covers flip-flopping, not
  contradiction. Add a tie-break: an explicit goal wins over a question form.
- **"Grilling is conversational, never an ask" collides with the blocked-step
  machinery.** A step blocked on the person *is* an ask in this codebase
  (§4 above). §2 and §6 must say: grilling questions are chat turns; blocked
  steps still use the ask plumbing, reported in chat. Otherwise implementers
  delete the wrong thing.
- **Mode as session state is asserted, not designed.** §8 leans "one enum
  field, LLM-set via a tool call" — but `until` reads the stop condition from
  the session's queued commands (`internal/dund/planslots.go:376, 391`), so a
  mode change mid-plan needs a path into that. Unspecified.
- **Skip rule has no audit trail.** "Stated in one line when it happens" is
  fine for the chat, but nothing records that grilling was skipped, so a
  later review cannot tell a skipped grill from a passed one.

## Strongest objections

1. §4's premise is factually wrong — the stop condition is a step-scaled turn
   budget that already suspends on asks (`tasksvc/owners.go:193-206`,
   `harness/until.go:193-237`). Fix the motivation before fixing the
   machinery.
2. §5's "many plans per session" contradicts the storage model (plan is a
   per-session sidecar, `plansvc/data.go:128-130`); as written it is an
   unbudgeted storage change.
3. §2's "never an ask" vs §4's blocked-on-person asks is an unresolved
   collision in the same document.
4. The hand-off path already exists (`harness/advance.go:72`,
   `dund/planowners.go:122-129`); presenting it as new risks a duplicate.