# Research: migrate-end → re-pick path — where the intact plan is dropped

## Verdict: the plan is NOT dropped

The plan carries forward intact through all sprints. The issue's premise
("re-plans the same work", "planning cost paid twice") is a **misdiagnosis**.
No fresh plan is created. The real problem is that the plan's subtasks are
never dispatched.

Verified against: aw4 main @04a500f89eb7fb950ed7e0c7bbe755ff87062dc7, and the
aw4 event log for plan p_1m7rms9x07082nnddrvaqn and sprints 66–87.

---

## 1. Code path trace (aw4 main @04a500f8)

### Migrate end → returnUnfinished

`internal/command/sprint.go:1584-1611` — the `ErrVersionMismatch` branch in
`sprintStepOne` calls `c.returnUnfinished(ctx, world, sprintOf(inst),
"migrated", note)` at :1610. The machine `Migrate` to `"Ended"` is the
state-machine definition migration; it does **not** touch plan nodes.

`returnUnfinished` (`internal/command/sprintsubtasks.go:338-434`) does **NOT**
settle, invalidate, or supersede the plan node. It:
- reads `w.Carries(s)`
- for `Unloaded`/`Optional` subtasks calls `c.proposeSubtask` (a follow-up
  proposal, not a settle)
- appends the `sprint.returned` event
- does `w.Returned[...]` bookkeeping

The plan node (`kind implementation_plan`) is **never touched**.

### Carries records plan IDs

`sprint.go:3651-3712` — the `Carry` struct has a `Plans []string` field.
`Carries()` fills it with `w.trace.Plans(l.Issue)` IDs. The
`sprint.returned` payload carries them. Record-keeping only; does not modify
the DAG.

### Plan stays live; Trace.Plans returns it

`sprint.go:283-296` — `Trace.Plans(iid)` returns every live (non-settled,
non-retired) `implementation_plan` node whose `Trace.Node(n.ID) == iid`. The
plan is not settled by the migrate path, so it remains live and
`Plans(issueID)` returns it for the next sprint.

### Candidates: alreadyPlanned guard

`sprint.go:1355-1357`:
```
alreadyPlanned := len(w.trace.Plans(i.ID)) > 0 || w.plannedLink(i.ID) != ""
```
When `alreadyPlanned` is true, the two `!alreadyPlanned` holds (planning-budget
at 1376-1378, delta-plan at 1381) are **skipped**. The stream is NOT held by
planning holds. `alreadyPlanned` is used **only as a guard condition**, never
as a ranking key.

### Pick has no "prefer returned streams" logic

`sprint.go:2092-2124` — `Pick(ranked, n, planning, readyFirst)` is a free
function. Ranking (Candidates order, `sprint.go:1452-1485`): Ready first; then
ValueRank if on; Priority; SerialChain (non-chain first); Cost; Unblocks; age
(`Since.Before`); id. There is **no preference** for a stream returned from a
prior sprint. Caps: when nothing is ready, `n = min(n, planning)`; with
`readyFirst`, `NeedsPlanning` candidates take the front slots.

### plan() loads, does not create fresh

`sprint.go:2830-3020` — `plan()` has **NO fresh-plan-create branch**. It does:
```
plans := w.trace.Plans(iid)
(if live, joins w.plannedLink(iid))
load := w.returnedFirst(w.loadable(plans))
...
if k.why == "" {
    switch {
    case len(plans) == 0:
        k.why = "no plan yet: a tech_lead plans it now"   // :3006
    case len(load) == 0 && w.awaitsTriage(plans): ...
    case len(load) == 0 && w.deadEnd(plans) != "": ...
    case len(load) == 0:
        k.why = "planned; waits for its subtasks and the
                ProjectManager's approval"                // :3012
    }
}
```
The "no plan yet" case fires **only** when `len(plans) == 0`, i.e.
`!alreadyPlanned`. `planRow` (`sprint.go:3980-3995`) requires
`len(w.trace.Plans(iid)) == 0` to dispatch a tech_lead planning session. A
live plan exists, so **no fresh planning session** is dispatched.

### Send-back gates

`sprint.go:3544-3555` — `planApprovalStall`: fires **only** for
`p.Status == plan.Proposed` older than `PlanApprovalStall` (30m,
`sprint.go:1083`). Returns `""` for approved/feasible plans.

`sprint.go:3511-3536` — `feasibilityTimingGate`: consulted only in the
`case len(plans) > 0 && len(load) == 0` branch (2971-2983). For an approved
plan with feasible subtasks, `loadable` is non-empty, so this gate is not
reachable.

Both send-back paths return the stream to the backlog with the slot refilled
(not planless), and `electable` (3726-3743) excludes the stream only for the
current sprint.

### loadable for an approved plan

`sprint.go:3297-3398` + `internal/plan/approval.go:184-191`:
```
loadable keeps nodes passing loads:
  if n.Kind != plan.Subtask || n.Status.Settled() || w.DAG.Unapproved(n.ID)
     { return false }
```
`DAG.Unapproved`: returns `true` when `p.Status == Proposed` (a proposed plan
is a cache: nothing under it dispatches). For an **approved/feasible** plan,
feasible subtasks are **not** unapproved, so `loadable` is **non-empty**.

---

## 2. Event log findings (plan p_1m7rms9x07082nnddrvaqn, sprints 66–87)

### Plan status at sprint-66 end: **approved**, NOT proposed

- **plan.created**, seq 3270921, 2026-11-18 16:54:55.138001 PST, actor
  s_1m7rmg0fhepn9vnz3b3xy8:
  `issue:i_1m5r9bp7x69s1zbt2d2q8d kind:implementation_plan projects:[dun]
   satisfies:[sp_1m7j2d00y7htzza2jqz2jw]
   title:Provider gaps: Mac launchd test, key-via-env fix, and remaining
   provider work`
- **plan.transitioned**, seq 3365997, 2026-11-19 16:56:37.162112 PST, actor
  s_1m7v66ey00eg1yx5grap7k:
  `by:s_1m7v66ey00eg1yx5grap7k from:draft to:feasible verdict:feasible
   note:chained into plan.approve: the decomposition verdict is rendered by
   the machine at auto-approve`
- **plan.approved**, 2026-11-24 08:19 PST, 5 tasks:
  st_1m7rn4rcy79y3g34cy5n9w, st_1m875ax3wasmdwkyq547e9,
  st_1m875b26v6584jzw7r66f0, st_1m875b4cg2hd7n9a1ebyry,
  st_1m875b6pm6bs1xtxdt489n

At the sprint 66 end (11-25 05:55), the plan's last state-changing event was
**plan.approved** (11-24 08:19), ~21 hours prior. The plan was **APPROVED**,
not proposed.

### Sprint 66 end reason: **"timebox"**, NOT "migrated"

**sprint.returned**, seq 3858007, 2026-11-25 05:55:00.072097 PST, actor aw4:
```
phase:Ended
reason:timebox: ran 1h9m0s, the single_sprint timebox for share 1 is 1h3m36s
streams:[map[issue:i_1m5r9bp7x69s1zbt2d2q8d plans:[p_1m7rms9x07082nnddrvaqn]]]
```
The `reason` field is **"timebox"**, not "migrated". (The
`machine.transitioned` event carrying `trigger:migrate` is the one-time
state-machine definition migration, orthogonal to the sprint end reason.)

### Sprint 67: stream **WAS re-picked** with the same plan

**machine.started**, seq 3860078, 2026-11-25 06:16:22:
```
context:map[... project:dun streams:[i_1m5r9bp7x69s1zbt2d2q8d]]
machine:sprint instance:sprint_dun_67
```
**sprint.returned**, seq 3865905, 2026-11-25 07:20:03:
```
reason:timebox: ran 1h4m0s, the single_sprint timebox for share 1 is 1h3m36s
streams:[map[issue:i_1m5r9bp7x69s1zbt2d2q8d plans:[p_1m7rms9x07082nnddrvaqn]]]
```
**No `stream.defer`, no `planApprovalStall` note, no send-back event** for
this stream in sprint 67. The stream was picked, the sprint ran to its
timebox, and the stream was returned with the **same plan**.

### The pattern repeats

The same plan `p_1m7rms9x07082nnddrvaqn` appears in the `sprint.returned`
streams array of sprints 66, 67, 68, 75, 76, 77, 78, 79, 80, 81, 82, 84, 85,
87 (at minimum). **No re-planning occurs in any of them.**

---

## 3. Issue claims vs findings

| Issue claim | Finding |
|---|---|
| "Sprint 66 … migrated with zero execution" | End reason was **"timebox"**, not "migrated". Zero execution is consistent with 0 landed. |
| "plan … 4 subtasks, 2 feasible" | Last approval (11-24 08:19) names **5 tasks**, not 4. (May reflect an earlier shape before the 11-24 restatement.) |
| "Re-picking it in sprint 67 will require the tech_lead to re-plan … paying the planning cost twice" | **FALSE.** Stream was re-picked with the same plan. `planRow` requires `len(trace.Plans(iid)) == 0` to dispatch a planning session; the live plan precludes it. No second planning session was dispatched. |
| "the intact plan is dropped" | **FALSE.** `returnUnfinished` never settles the plan node; `Trace.Plans` returns it; `plan()` loads it; no fresh plan is created. |

---

## 4. The real problem

The stream is re-picked every sprint; the plan's subtasks are **not
dispatched** (the sprint ends with 0 landed; no dispatch of the plan's
subtasks is observed in the sprint 67 window); the sprint hits its timebox;
the stream is returned. **Finding (not yet verified against a dispatch
log):** the most likely cause is dispatch / admission / slot-contention —
sibling streams occupying the execution slots — not a planning problem.
The plan already carries forward intact.

---

## 5. Implication for the dev subtask

The dev subtask ("Make the fix so the intact plan is loaded on re-pick after
a migrate end, skipping the planning phase") rests on a **false premise**:
the plan IS already loaded on re-pick, and no planning phase is re-run. No
change to `Candidates`/`Pick`/`plan()` is needed to "carry the plan forward".
If the project wants the stream to make progress, the fix target is dispatch
admission / slot allocation / timebox sizing — a different (larger) question
than the one the plan asks.

---

## 6. Test coverage notes

- **Carries**: `TestAnUnfinishedStreamCarriesItsPlanAndProposesItsOptionalSubtasks`
  (`internal/orchestrator/sprintsubtasks_test.go:294`)
- **Carry-back holds**: `TestAStreamCarriedBackThreeConsecutiveSprintsIsHeld`
  (`sprintcarryback_test.go:68`), `TestAStreamWhoseWorkLandedIsNotHeldByCarryBack`
  (`:97`), `TestAStreamCarriedBackTwiceIsNotHeld` (`:158`)
- **Re-pick with existing plan**: `TestASprintLoadsADraftSubtaskOfAnApprovedPlanWithItsReview`
  (`sprint_test.go:1160`), `TestASprintLoadsTheReadyStreamsAndReturnsTheRest`
  (`sprint_test.go:633`), `TestASprintEndsAndReturnsItsLeftovers` (`:537`)
- **Sprint-definition-migrate end path** (`ErrVersionMismatch` branch):
  **NO test found** in `internal/command`. A test named "migrate" in
  `internal/command` is about branch-base migration, not sprint definition
  migration.
