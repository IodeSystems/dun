---
question: Where does the predecessor-landed already-done check belong: aw4 dispatch gate, tech_lead dispatch checklist, or both?
source: research subtask st_1mb8zcjmwfp4c0mk0yp817, plan p_1mb8zakq8abnar67gapzct; aw4 main@1f045376a908e8564f9af67eb15a5b42e71c0715, read via two research sessions
---

Answer: the aw4 dispatch gate only. A tech_lead dispatch checklist is
not an enforcement point, and none exists.

## What dispatch does today

Dispatch is decided by the machine, not by a tech_lead.
`internal/command/command.go:8610` calls `orchestrator.Next`
(`internal/orchestrator/orchestrator.go:502`), which calls `NodeRows`
(`:1049`). `NodeRows` applies the parent-approval hold
(`HeldByParent`, `:1121-1125`), then the requires hold
(`len(dag.DispatchBlocked(n.ID)) > 0`, `:1402`), then calls `wants()`
(`:1765`, defined `:3203`).

A feasible dev subtask is offered to its executor, never to a
tech_lead as a pre-dispatch check: `wants` collects rows out of
`feasible` — `start` (executor) and `invalidated` (tech_lead),
`docs/transitions.md:145,147` — and takes the first, executor
(`orchestrator_test.go:1141-1147`). The only tech_lead routing from
`feasible` is the stuck-escalation arm (`EscalateTo`, `:4629`), which
is not a pre-dispatch check.

## No already-done check exists at dispatch

The requires test in the dispatch path is release status only:
`DAG.DispatchBlocked` → `requiresNotReleased`
(`internal/plan/dag.go:2298-2302`) tests only `!other.Released()`
(`:2332-2335`). `Released()` (`:2187-2206`) requires `Closed` or
`SignedOff` **and** `OnBase`, `!Branched`, or a non-delivered close
(plus invalidated/superseded). A closed-but-unlanded predecessor
still blocks. No code in `internal/orchestrator`, `internal/plan`,
`internal/tool`, or `internal/agent` compares a predecessor's diff
against a dependent's spec.

The only already-done mechanism is post-dispatch and manual:
`internal/agent/claims.go:12-20` states "There is no automatic
detection of 'was this done already'"; a dev files `already_done`
from `active` with evidence (base sha plus file:line or test name),
and a reviewer verifies it in `in_review` (`claims.go:36-44`). It
runs after `start`, so it cannot stop a redundant dispatch.

No tech_lead dispatch checklist exists. `checklist` hits in aw4 are
the dev pre-submit checklist and reviewer checklists only.

## Smallest gate that would run the check

An aw4-side gate in `NodeRows`, before `wants()` and alongside
`DispatchBlocked` (`:1402`), with a new transition row out of
`feasible`. A hold that only returns empty rows would starve the
node, so the hold must lease a verifier instead of returning nothing:

1. Trigger: a `Requires` dep becomes `Released()` by landing on
   base (`OnBase`). A dep released by invalidation or supersession
   has no landed diff and does not trigger the check.
2. The hold leases a reviewer — the existing judge for
   `already_done` — to record a verdict against the dependent's
   `Satisfies` specs and proving tests (`dag.go:1170-1174`): the
   predecessor's landed diff, mapped clause by clause.
3. Verdicts: fully covered → close as already-done; not covered →
   release the node to the dev `start` row; partially covered →
   route to the tech_lead to restate the node to the residual gap
   only, keeping its `Requires` edge. No dev lease happens before
   the verdict.

This is gate plus verdict row, not gate plus checklist. The
`HeldByParent` approval hold (`internal/plan/rules.go:441-456`,
`requires_parent='approved'`) stays separate and earlier in
`NodeRows`; both holds must clear before `wants()` runs.

## Who implements it

aw4-project dev sessions, not dun: dun only consumes aw4. Expected
files: `internal/orchestrator/orchestrator.go` (hold and tests),
`internal/plan/dag.go` (predicate, if needed), a new
`internal/migrate/files/<new>_{up,down}.sql` for the `feasible`
verifier row, the verifier tool/transition handling in
`internal/agent` / `internal/command`, and `docs/transitions.md`.
Nothing is built in plan p_1mb8zakq8abnar67gapzct; file it as an
aw4 issue from this note.
