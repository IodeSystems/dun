# Hosted sub-agent: its own plan, and live echo of a queued tell

Research only — no code changed. Read at `main@5e7451945` (branch replayed
onto it; the branch had no commits of its own). Two questions, for the
devs behind "Hosted sub-agent has a plan of its own" and "A tell told
mid-turn echoes live in the hosted sub-agent's session":

1. What plan does a hosted child actually have — step children and
   brief children alike — and where is acceptance visible?
2. When a tell arrives mid-turn and is queued, does the child's own
   session echo it live?

Short answers: **(1) there is one plan graph, the root's; a child edits
it through the root, guarded to its own step's details, and nothing
emits a plan on the child's session — the child's plan screen is the
parent's, or empty. (2) No. A queued text tell gets no `UserEcho` at
queue time, and none later either when it is lifted or flushed; only
an idle tell and a held (images) tell echo, at turn start.**

## 1. The plan

### One graph, owned by the root

- `root()` walks `parent` to the harness that "owns the socket and the
  plan" (`internal/harness/ctl.go:140`). `stored()`/`currentPlan()`
  read the root's store (`planfile.go:115,210`).
- `planEdit` runs on the root and saves through the root's
  `planStore` (`planfile.go:215`), whose `Update` calls
  `planChanged()` → `cfg.OnPlan()` on the root (`plan.go:142-155`).
  The engine's `OnPlan` closure emits `planEvent(h)` for the
  *started parent* harness on the parent emitter
  (`cmd/dun/main.go:1139-1144`); dund's `*proto.Plan` case acts on
  `s.id` (`internal/dund/session.go:289`). There is no child-scoped
  `proto.Plan` emission anywhere.
- A child's own `planNow()` is keyed by its own `SessionFile`
  (`.sub<N>.jsonl`, `subagent.go:607`) and lazily reads that file's
  sidecar (`plan.go:93-114`). Nothing in the spawn path copies the
  parent's graph into it. Consequence: `/plan` view/clear/unarchive,
  which use `h.planNow()` (`plan.go:291-350`), read the child's own
  (initially empty) sidecar, while `$DUN_PLAN` — `planPath()` uses
  `h.root().cfg.SessionFile` (`planfile.go:56-60`) — is the parent's
  plan file. The two disagree for a child by construction.

### Step children: scoped brief, scoped edits, parent-visible acceptance

- Spawn: `agentStart` (`conduct.go:718`) marks the step `Doing`,
  records `control.steps[id]`, `owner: child N`, a `stepRun` and a
  `stepNote` (parent-visible via `OnPlanStep`). The brief is
  `briefFor` → `brief(pl, id)` (`agents.go:357-387`): only
  `planfile.Section(pl, id)` — the step's own section — plus the plan
  goal, the titles/statuses of its `Needs`, and the report format.
  Non-`SubContextStep` modes add the preamble, risks of `Needs`,
  gate output, reopen reason/previous report, and hashes of files
  earlier steps changed. The whole graph is never sent.
- `cfg.Step` is set only here: `stepChildConfig` (`agents.go:500-506`)
  from the `stepSpawn` carried in the spawn context
  (`spawnAgentFor`, `subagent.go:844`).
- Plan-file edits from a child go through `writer()` →
  `who{child:true, step: h.cfg.Step}` (`planguard.go:23-29`) and
  `plansvc.CheckText` → `childGuard` (`internal/plansvc/edit.go:447`):
  a step child may change **only the details of its own step** — not
  goal, preamble, step set/order, any other step, nor its own
  step's status/owner/needs/title/done-when/effort/report/result.
  So a step child cannot add plan nodes for itself from the plan
  file; `docs/taskplan.md:210-212` ("child adds nodes under its own
  in the parent's plan", `childPlanTool`, `planAssign`) describes
  code that does not exist in this tree (`childPlanTool`/`planAssign`
  have zero matches). `owed()` (`subagent.go:1343-1356`) still reads
  the *parent* plan for nodes owned `agent:N`, which is the leftover
  shape of that older design.
- Acceptance is therefore parent-side only: the parent checks the
  report notice and closes the step; the child's session shows the
  brief as its first `UserEcho`, tokens, tool calls and its own
  reply — never a plan.

### Brief children: no step, no plan surface at all

- `agentRunBrief`/`agentStartBrief` (`agents.go:53-114`) start a
  child with `stepSpawn{step: ""}` (the field is simply absent),
  `spawnChoice("", d)`, and explicitly: "No plan edit, owner line,
  step registry or step note: there is no step." The brief text is
  the whole first message.
- `childConfig` still calls `stepChildConfig` because `cc.step` is a
  non-nil pointer (`subagent.go:735-737`), so `cfg.Step` ends up `""`
  — distinguished from a step child by the empty value, not by the
  pointer.
- For a brief child `childGuard` refuses *any* plan-file edit:
  `own == ""` → "it has no step" (`edit.go:447-457`). A brief child
  has no spawning step to scope a plan to, and no code falls back to
  emitting the parent's whole plan for it (nor for a step child).

### What the plan-of-its-own dev must decide

1. **Source of truth.** Today the graph is the root's and edits are
   root-routed. A child's own plan must either (a) stay the root
   graph but be *viewed* scoped (spawning step + nodes it owns), or
   (b) be a separate store — which contradicts `planEdit`/`root()`
   and `owed()`. Option (a) needs no new store, but the view must be
   computed from `cfg.Step`/ownership at emission time.
2. **Emission point.** `childConfig` copies the parent's `cfg` and
   nils `OnToken`, `OnToolStart`, `OnDelivered`, `OnAgents`, etc.
   (`subagent.go:654-737`) — but **not** `OnPlan`/`OnPlanStep`/
   `OnPlanNote`/`OnPlanAdvance`, and `Wire` (`cmd/dun/childhost.go:78-95`)
   sets only token/reasoning/tool/notify/meta/retry/Ask. A child plan
   event needs a child-scoped callback wired in `Wire` (or in
   `childConfig`), emitting `planEvent` for the *child* harness on
   the child's emitter — the current inherited closure would emit
   the parent's plan, parent-tagged. Do not reuse it.
3. **Brief children.** With `cfg.Step == ""` there is nothing to
   scope to. Either they show an empty/own-only plan (never the
   parent's), or they show no plan block at all. That is a product
   choice; the code today accidentally implies "no plan" by refusing
   all edits.
4. **`/plan` view inconsistency.** `PlanCmd` reading the child's own
   sidecar while `$DUN_PLAN` is the root's is a live bug independent
   of the new feature: a child answering `/plan` reports an empty
   plan. Fix the read to the root/scoped view in the same change.

## 2. Live echo of a queued tell

### The paths

All tells converge on `subAgent.tellInput` (`subagent.go:1371-1449`),
whether from `dunctl agent tell` (`ctl.go:414` → `agentTarget`) or
from the child's own session (`childHost.command` "user" →
`AgentMessage` → `AgentTellImages`, `childid.go:145`,
`subagent.go:2079`). The gate is `TurnGate.Offer`
(`turngate.go:115-141`):

- **Idle** (`OfferIdle`): `tellInput` starts `work()` → `ask(first)`
  → `hostTurn(text)` → `ChildHost.TurnBegan(id, text)`
  (`subagent.go:1324-1336`), which emits `UserEcho{Content: text}`
  then `proto.Turn` on the child's emitter (`childhost.go:100-107`).
  Echoes — at turn start, with no `Queued` flag.
- **Queued text** (`OfferQueued`): `tellInput` calls
  `h.Gate().Offer(h, in, nil)` — `onQueue` is **nil**
  (`subagent.go:1383`). `Offer` does `h.SayAs(id, text)` only
  (`turngate.go:132-138`). No `UserEcho`, no `proto.Queued`. The
  return string "Queued for agent #N" is shown to the *teller*, and
  `childHost.command` suppresses even the fallback `Notification`
  for it (`childhost.go:126-134`). The child session sees nothing.
- **Held images** (`OfferHeld`): appended to the gate's held list;
  `work()` takes it via `TakeHeld` → `ask(m)` → `hostTurn`, so it
  echoes at the next turn start. Asymmetric with queued text.

### What happens to a queued text tell afterwards — still no echo

- **Lifted** into a tool result: `liftQueued` (`queue.go:265-305`)
  skips `queuedUser` in the result text and stashes it;
  `deliverLifted` → `deliverMidTurn` publishes a `KindUser` entry
  (`Tag: "mid-turn"`) into the child's store (`delivery.go:56-71`,
  `midreply.go:52-62`). `delivered()` → `cfg.OnDelivered`, which
  `childConfig` sets to **nil** (`subagent.go:708`). Store only;
  no wire event, ever.
- **Flushed** when the turn ends: `flushQueued` (`queue.go:343-362`)
  publishes the entry, `delivered()` no-ops as above. `work()` then
  runs `cont()` → `hostTurn("", Continue)`; `TurnBegan` with empty
  text emits only `proto.Turn` (`childhost.go:100-107`). The tell's
  text never reaches the child's wire as a `UserEcho` — only as a
  history entry a resumed client can reconstruct.

### The main session does it differently — that is the template

`engine.go:990-1009` (`setMidTurn`) pre-creates the message id and
passes `onQueue` that emits `UserEcho{ID: mid, Content: …,
Queued: true}` **before** `SayAs` (comment: Say can release an exec
wait), then emits `proto.Queued` after `OfferQueued`. `Offer`'s
contract already supports this (`turngate.go:115-117`); the child
path simply never uses it.

### What the tell-echo dev must decide / build

1. **Where the echo is emitted.** `tellInput` is harness code with
   no emitter. The `ChildHost` interface (`childid.go:55-64`) has
   only `Wire`, `TurnBegan`, `TurnEnded`. Add a host method (e.g.
   `QueuedEcho(id, text)` or an `onQueue`-style callback through
   `Wire`), or have `hostTurn`-style code own the echo. Reusing
   `TurnBegan` is wrong: it also emits `proto.Turn` and fires at
   turn start, not queue time.
2. **Stable id.** The engine pre-creates `mid` and passes
   `UserInput{ID: mid}`; `tellInput` passes no id, so `Offer`
   invents one inside `SayAs` (`turngate.go:134-137`) that the echo
   cannot name. Plumb an id through `UserInput` from `tellInput`
   (and through `AgentMessage`/`AgentTellImages` if the teller's
   client needs to match rows) before calling `Offer`.
3. **Flag and duplicate suppression.** Echo with `Queued: true` as
   the main session does. Then the turn-start path must not echo
   the same text again: `cont()` already passes `""`, so a flushed
   tell stays single-echoed; a lifted tell never re-enters
   `hostTurn`. Verify with a test on the child session's event
   stream (cf. `cmd/dun/childhost_test.go`, which currently asserts
   `UserEcho` only via `TurnBegan`).
4. **Held messages** already echo at turn start; decide whether
   they also need a queue-time echo (the main session emits a
   `Notification` for held, `engine.go:997-999`, not a `UserEcho`).

## Verification

Code reading only; every claim above names its file and line at
`main@5e7451945`. Negative claims (`childPlanTool`/`planAssign`,
child-scoped `proto.Plan` emission, `UserEcho` in the queue/flush
paths) were checked with `dir.grep` over `internal/harness`,
`cmd/dun`, `internal/dund` and `internal/plansvc` and returned no
matches in the relevant code (only `docs/taskplan.md` for the
former). No tests were run: this subtask is research, and its
sibling devs should add the event-stream tests described in §2.3.
