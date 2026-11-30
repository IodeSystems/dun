# Research: aw4 base-note mechanism — storage, stale predicate, refresh insertion point

Answers the four mechanism questions in plan p_1m8mzkw1606ec8ftcbmrm7 so the dev
subtask can be written.

## Provenance and a hard caveat

The aw4 source is **not in this checkout**. This is the `dun` repo
(module `github.com/iodesystems/dun`); aw4 is a separate repo and is **not a
declared dependency** of dun (no aw4 module in go.mod), so it is unreadable
here by `dun.dep.read` or any read tool. I verified that:
- `dun.base.grep "base note"` on dun main@cfb61bb05 → **not on base**.
- `dun.dir.grep "orchestrator"` in dun → only docs/testplans prose, no Go.

Therefore the file:line pins below are **carried from a prior research claim in
the graph**, not re-verified by me:

> [dun/researcher] aw4: baseNoteGate + BaseView/BaseNote seam
> (main tip after **b1794cebeca8**, 2026-11-29)

and a companion claim on the grounding write site:

> [fleet-ops/researcher] aw4 plan.grounded write site (2026-10-29)

**The dev subtask MUST re-pin these in an aw4 session at build time** (it has
aw4 access; this research session does not). Nothing here is load-bearing as a
verified pin — it is load-bearing as a *shape* of the mechanism, which is what
the four questions ask for.

---

## Q1 — The exact type and storage of the base note

The "base note" is **`plan.grounded`**: the base commit a plan node was
validated against.

- The **reader seam** exposed to the sprint machine is a callback, not a field:
  `SprintWorld.BaseNote func(ctx context.Context, project, planID string)
  (note, tip string, ok bool)` at `internal/orchestrator/sprint.go:706`.
- It is **wired in** at `(c *Commands).sprintWorld`,
  `internal/command/sprint.go:751`, by reading `c.Grounding(ctx, planID)` (the
  stored grounded commit) and `project.BaseTip(ctx, p)` (the current base tip),
  and returning both.
- The **note itself** (`plan.grounded`) is **written by exactly one path**:
  `(c *Commands).recordGrounding` at `internal/command/grounding.go:112`,
  called once from `groundPlan` (`grounding.go:95`), which is called from
  `command.CreateNode` (`command.go:1587`) **only for a `plan.PlanNode` that
  has a session**.
- Readers: `(c *Commands).Grounding` at `grounding.go:145`;
  `PlanStaleness` at `grounding.go:177`.

Consequence: **there is no code path that rewrites or refreshes
`plan.grounded` after creation.** It is written once, at plan-node creation,
and never again.

## Q2 — The stale-detection predicate

`func (w *SprintWorld) baseNoteGate(project string, plans []plan.Node) string`
at `internal/orchestrator/sprint.go:1787`.

- Returns `"base note %s is stale: current base tip is %s"` when
  **`note != tip`** — a **pure commit-equality check** between the stored
  grounded commit and the current base tip.
- Called in the `w.plan()` switch at `sprint.go:2990`; on a non-empty result the
  stream is `sendBack` at `sprint.go:2995`.

There is **no "dead" sub-predicate** inside the gate: staleness is *only*
"grounded commit ≠ current base tip." Nothing else marks a note dead.

## Q3 — Where a refresh/re-validate can be inserted *before* the pick is charged

This is the load-bearing architectural fact for the dev subtask:

- **The pick is charged BEFORE the gate runs.** `s.Streams` is filled by
  `Pick`/`Next` (`sprint.go:2338`); `plan()` then **iterates `s.Streams`**
  (`sprint.go:2887`) and the `baseNoteGate` runs **inside** that loop.
  `sendBack` frees the slot **after** the loop. So today a stale stream is
  picked (slot taken, sprint counts it) and only then sent back — exactly the
  charged-and-deferred bug.
- **A pre-pick hook with base-tip access already exists** in
  `SprintWorld.Candidates` (`sprint.go:1326`) via `OnBase` (`:1346`) and
  `FileOnBase`. **No per-stream base-note check runs there today.**

So the insertion point for "don't charge a stale stream" is **`Candidates`**
(the pick path), *not* `plan()`. A check/refresh placed in `plan()` is
structurally too late — the slot is already charged. The existing
`OnBase`/`FileOnBase` callbacks in `Candidates` are the natural seam.

## Q4 — What a refresh means operationally (cheapest correct option)

This is where the plan's assumed shape runs into the code. "Refresh the note"
is **not** a lightweight commit-bump:

- `plan.grounded` records a **validation**, not a timestamp. It says "this plan
  was checked against base commit X." Bumping it to the current tip without
  re-checking the plan's contents against the new base files would be **unsound**
  — it would declare the plan validated against a base it was never checked
  against.
- The only existing writer (`groundPlan` → `recordGrounding`) is
  **best-effort and session-triggered**: it needs a session, a git checkout,
  reads, and non-zero blob-resolved files. With any of those missing it leaves
  the plan **ungrounded** (warn log, never fails). Crucially it fires from
  `CreateNode` — **at plan-creation time, not at sprint-load time.**

So at sprint load there is **no grounding pass to re-run.** A re-validate before
pick (option the issue asks for) requires a **new grounding path at load time**,
which is the *expensive* option — it needs a checkout per candidate stream.

The two defensible options, cheapest-first:

1. **Move the base-note check to `Candidates` (pre-charge) + lazy re-ground.**
   Do not pick/charge a stream whose note is stale; leave it in the backlog
   where it gets re-grounded at its next session (the existing `groundPlan`
   path), and pick it once fresh. No new grounding machinery; it pairs directly
   with the fall-through delta d_1m8d2dg3 (a second stream is picked in the
   meantime). This is the cheapest correct option and closes the charged-and-
   deferred hole.
2. **Re-validate at load, before pick** (the issue's literal ask). Correct but
   requires a new load-time grounding pass (checkout per candidate) — the
   expensive option, and it does not help a stream whose re-ground cannot
   succeed (see Q-open below).

**Recommendation for the dev subtask:** option 1. It is the root-cause fix for
the *charging* defect (a stale stream is never picked, so it is never
charged-then-deferred) without inventing a load-time grounding pass, and it
delegates the "nothing to pick in the meantime" case to the already-scoped
fall-through delta.

---

## The open question folded into the plan

> Is "refresh the note" always correct, or are some stale notes a genuine
> "stream is dead" signal (deferral right, fall-through is the fix)?

**Answer: the predicate has no "dead" case, but the *ability to refresh at
load* is not guaranteed — and that gap is exactly the dead case.**

- The gate (Q2) is a pure commit-equality check. Every stale note is in
  principle **re-readable**: re-grounding re-reads the base tip and re-validates.
  Nothing in the predicate marks a stream dead.
- **But** re-grounding (Q4) is session-triggered and best-effort. At sprint
  load there is no grounding session, so a re-ground **cannot run there.** A
  stream whose note is stale and which cannot be re-grounded at load stays
  stale every load.
- That is precisely the **raglit degenerate form** in the issue: 47 sprints in
  24h, all wallMin=0, all 0 landed, because the only pickable stream is
  deferred on a stale note **every single load**. It is stale every load
  *because* no re-ground happens at load.

So the answer to the plan's open question is **not** "stale note always means
re-readable." It is: **the root-cause fix (refresh/re-validate at load) is only
complete for streams that can be re-grounded at load time; streams that cannot
(the raglit form) are the "dead at load" case and must be handled by the
fall-through delta.** Option 1 above (don't charge + lazy re-ground +
fall-through for the gap) is the design that covers both.

## What the dev subtask needs to do

1. In `SprintWorld.Candidates` (aw4 `internal/orchestrator/sprint.go`, ~:1326),
   using the existing `OnBase`/`FileOnBase` seam, **refuse to admit to `ranked`**
   (or explicitly hold) any stream whose `BaseNote` reports `note != tip`, so
   the pick is never charged for a stale note.
2. Keep the existing `baseNoteGate` in `plan()` as a backstop (defense in depth:
   base can move between pick and load).
3. Test: a stream whose note is stale at load is **not picked/charged** and is
   re-grounded at its next session and picked once fresh; a second (fresh)
   stream is picked in the meantime (the fall-through delta's territory, but
   the pick-must-not-charge assertion is this plan's).
4. **Re-pin every file:line in an aw4 session before building** — none are
   re-verified from this dun checkout.

## What I could not settle

- I could not read any aw4 source from this checkout (not a dep, not present).
  All aw4 pins are the prior researcher's, carried verbatim from the graph; they
  are a shape, not a re-measured fact.
