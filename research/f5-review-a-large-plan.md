# Research: F5 Review a large plan — what already exists

CF5 (`f_1majctrd8fjrj20btkrhvw`), five specs. Findings are from code
and docs at base `8c585fa08` only; no log events are cited.

## u1 — What plan-version, graph, approval and owner-chat machinery exists

### Plan versions: per-step rev numbers, no plan history

- `internal/plansvc/store.go`: `Store.Load` / `Store.Update` keep one
  current `Data` (graph) per plan id. `FileStore` writes
  `<session>.plan.json`; `MapStore` is in memory. No snapshot,
  previous-version or history store was found in `internal/plansvc`,
  `internal/planfile` or `proto`.
- `internal/planfile/rev.go`: each step carries a `rev` in
  `Node.Meta["rev"]` (not in the file); `Stamp` bumps changed/new
  steps to `Rev(stored)+1`, `RevLine` writes `<!-- rev N -->` into
  the file, `Stale` refuses a whole-file write from an older rev
  that would undo a step changed since, using `LineDiff` (LCS line
  diff of one step's section). This is a concurrency guard, not a
  version picker or a between-versions diff: only the current graph
  and the incoming text are compared, and only for steps changed
  since the writer's rev.

### Graph: one plan as mermaid, desk shows a list

- `internal/plansvc/mermaid.go` `PlanMermaid(g)`: one `flowchart TD`
  for one graph — a node per step (`id · title`, coloured by
  `WaitClass`), an edge per internal need, and a stadium node per
  external need (`planfile.XLabel`, dotted edge, coloured by
  waiting/met/lost). Rendered as `plan.mmd` by `internal/plansvc/live.go`
  on each plan change, and shown folded as an artifact in
  `desk/src/plans/Living.tsx`.
- `desk/src/plans/PlansWin.tsx` `PlanView`: the plan view is a
  linear `<ol class="plSteps">` of steps with marks, owner and
  origin. No graph view, no version picker.
- `internal/acpgw/plans.go` `GET /plans`: one `planRow` per session
  with `steps` (id, title, status, needs, `xneeds` rows: plan,
  step, title, stepTitle, state) and `asks`. No combined
  all-plans graph payload.

### Cross-plan needs: id addresses only, no slugs

- `internal/planfile/xneeds.go`: a need on another plan is
  `<session>#<step>` only (`IsRef`, `XNeeds`, `XStates` in
  `Node.Meta["xneeds state"]`: title, stepTitle, state
  waiting/met/lost, why). `proto/address.go` `ParseAddress` parses
  session ids only; no slug or title form exists anywhere in
  `internal/planfile`.
- `internal/plansvc/xneeds.go` `Resolve` (via `Refs`): refuses an
  unknown plan or step, a dropped target, a need on the plan itself,
  and a cycle through the union graph, naming the problem; sets the
  need's state at once (met when the other step is done).
  `Sync` delivers changes to the owning engine. This is the
  resolver a slug refusal (spec 4) would extend — today a slug
  such as `fix-login#3` parses as a session id and fails with
  "no plan", listing no candidate plans.
- Gateway `planStepRow` carries no context (folder) or ask text per
  step; the plan row carries the session's `cwd` via `planSession`.
  The desk `PlanView` shows step id, title and state only.

### Approval: proposals are versioned; plans are not

- `internal/plansvc/revise.go`: a pending *proposal* (an ask with
  artifacts) is revised in place by `PutAsk` — same id, `Version`
  bumped, a `proto.ProposalEdit` kept with Before/After
  `ProposalFace`; `FaceDiff` renders the change in words;
  `staleErr` refuses an approval naming an older version and says
  what changed. `internal/plansvc/asks.go` `ProposalDecision`
  records the person's answer (status, note, artifacts as
  proposed, doc hash, edits). `proto/planask.go` carries
  `Version`/`Edits` on `StepAsk`.
- `internal/acpgw/plans.go`: `askRow` exposes `version`/`edits`;
  `POST /plans/answer` is the one answer path. Desk
  `AskAnswerBar.tsx` / `ProposalDoc.tsx` show "changed to vN",
  disable Approve until the new version is shown, and send
  `{id, version, approve}`.
- Nothing approves a whole plan or a plan version: approval binds
  one proposal step's artifacts, not the plan graph. The
  version/diff/stale-approval pattern is reusable, the binding is
  not.

### Owner chat: discussion exists; it creates no plan version

- `desk/src/plans/Discussion.tsx` `ItemDiscussion` / `useItemChat`:
  one discussion per item, a sub-agent session spawned by the
  owner, first message queued at once, found again on reopen.
  `store.discuss` is the gateway/dund entry. The owner's chat is
  loaded, not shown. This is the chat a revision request would go
  through.
- Changing a plan is editing its file (`docs/graphs/desk-plans.yaml`
  cites decision "One way to change a plan: edit its file"). No
  path was found from a chat message to a stored new plan version:
  there is no version store to write to. A revision today is just
  the owner editing the plan file; the next `Stamp` bumps step
  revs, which no view shows.

### Agent reading its plan: bounded by construction, untested for CF5

- An agent's own plan is its own graph; another plan enters only as
  a `<session>#<step>` ref plus its `XState` (title, step title,
  state, why) in `Node.Meta` — other steps of that plan are never
  in the graph. `internal/plansvc/query.go` `Query` expands by
  `depth`/`depsDepth` only: a need reaches the one target step,
  and `QueryNode` carries only its address, title and state.
  `GET /plans` likewise returns each plan's own steps only.
  Structurally this matches spec 5, but no test named for CF5
  proves that a plan read or a query cannot surface another
  plan's other steps.

## u2 — The blind trial does not exist

- `ux/goals/review-a-large-plan.md` is absent (no match in the
  tree). No fixture for it exists either.
- Analogues to copy the shape from: `ux/goals/approve-proposal.md`
  (front matter `fixture: perf`, `## Task`, `## Checks` with
  `ux check …`, `## Script: old`), plus `ux/goals/new-ask.md`,
  `discuss-artifact.md`, `finished-ask.md` named in
  `docs/graphs/README.md`. A new goal needs a fixture with: a plan
  at two versions with a visible change, two plans with
  same-titled steps in different contexts/asks, and two plans
  whose titles slug to the same name.

## Per-spec gap

| Spec | What exists | Gap class | First work |
|---|---|---|---|
| `sp_1majctt0a8tpd5rtk1cft9` whole graph, diff, owner-chat revision, approve | `PlanMermaid` (one plan, current only); `rev.go` step revs + `LineDiff`; proposal version/diff/stale-approval (`revise.go`, `AskAnswerBar`); per-item owner discussion (`Discussion.tsx`) | **Mix** — dund/plansvc (plan-version store + diff + plan approval record) first, then gateway payload, then desk view | Store immutable plan versions on write; diff between two versions; desk version picker over the mermaid graph; approval binds a version (reuse stale-approval shape) |
| `sp_1majctt0a863034sh1v7fd` every open plan in one graph, needs as edges | `GET /plans` lists all open plans with `xneeds`; `PlanMermaid` draws xneed nodes for one plan | **Mix** — gateway (combined graph payload) + desk (render it); plansvc mermaid logic mostly reusable | One combined graph payload (all plans, xneed edges), desk graph view |
| `sp_1majctt0a1w7fnr1ska58f` same-titled steps told apart by context and ask | Plan row has session `cwd`; step rows have id/title only; no context/ask per step in payload or `PlanView` | **Gateway + desk** — plansvc already has the data (session folder, step ask) | Add context + ask text to the step payload; show beside title in the graph/list |
| `sp_1majctt0ab8ejtbjdzbd3c` slug matching two plans refused, both listed by id | Id-only addressing (`proto/address.go`, `planfile/xneeds.go`); `xneeds.go` `Resolve`/`known` already lists candidate plans by id in refusals | **dund/plansvc (host resolver)** — desk only displays the refusal | Slug resolution in `Resolve`: two matches → refuse, listing both plan ids; one match → resolve; zero → current error |
| `sp_1majctt0a3m9p79z8t0t75` agent reads only own plan + its edges | Own-graph-only structure; `query.go` depth-bounded, need reaches one step (title/state only) | **Mostly exists — test** (audit gateway `planRow` stays per-plan) | Named tests: plan read and `Query` never include another plan's other steps |

## Decomposition (ordered, one dev turn each)

1. **Plan-version store + diff (dund/plansvc).** Immutable snapshot
   of the graph on each accepted write that changes it (keyed by
   plan id + rev); diff between two versions reusing the
   `LineDiff`/`FaceDiff` word-diff shape. Spec 1 data layer.
   Test: write v1, change a step, diff names the changed step.
2. **Combined all-plans graph payload (gateway, plansvc).** One
   payload: all open plans' steps with context and ask, internal
   needs and xneed edges. Specs 2, 3.
3. **Slug need refusal (plansvc/planfile).** Spec 4. Test: two
   plans titled `fix-login`, need `fix-login#3` refused with both
   ids; unambiguous slug resolves.
4. **Desk whole-graph view + version picker + diff (desk).** Render
   the combined graph; picker over stored versions; diff view.
   Specs 1, 2, 3. Needs 1 and 2.
5. **Plan approval binding a version (plansvc + gateway + desk).**
   Approval names the version shown; stale approval refused with
   what changed (reuse `revise.go` shape). Spec 1. Needs 1.
6. **Owner-chat revision produces a new version (desk + dund).**
   Discussion message → owner edits plan → snapshot (from 1)
   appears as a new version in the picker. Spec 1. Needs 1, 4.
7. **Agent-read isolation tests (plansvc/proto).** Spec 5.
8. **Blind trial last.** `ux/goals/review-a-large-plan.md` +
   fixture (two versions, same-titled steps, slug collision);
   phone and desktop widths. Needs 1–6.

Out of scope confirmed: no change to live machine definitions or
timer settings; new behaviour is driven from the command layer
with existing triggers (version capture hooks the existing plan
write/`Stamp` path, not a new timer).
