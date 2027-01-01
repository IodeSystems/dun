# A stream an ask starts in another directory is its child: today, and the proposal

source: aw4 i_1mamqpb301m7fp324h7p0s (phase 1: model today, propose the
change; nothing is built). Read on dev at 0ae6ee5c. It serves
docs/product.md "Model", "Ownership": "A stream an ask starts in a
subproject or a worktree is a child of that ask, in another directory, not
a peer session: one tree, so ownership, done and spend run up one chain".
The flows it serves are F7 (follow a sub-agent: the title bar leads up in
one step), F12 (done) and F17 (what is happening), and the composer's
spend roll-up. It also serves tenet 7, "every conversation in its place".

The graphs are in docs/graphs/stream-children/. `streams.yaml` is the code
today. `stream-children.yaml` is the proposal, each change marked with
its phase. The flows (`flow-stream-child-today.yaml`,
`flow-stream-delegated-today.yaml`, `flow-stream-waiting-today.yaml` and
the proposal's `flow-stream-child.yaml`) walked the Asks view's panel and
tabs, and went with that view on 2026-12-26 (docs/notes/desk-asks.md
phase g), with the structure nodes that drew them; on the desk, an ask's
streams are its row's tree (desk-asks phase c). To draw the diff:

    bin/graph-view --base docs/graphs/stream-children/streams.yaml \
                   --change docs/graphs/stream-children/stream-children.yaml

**Short answer.** Three records link a session to the one that started it.
**Parent** marks a hosted sub-agent `<parent>.<n>`, which runs in the
parent's engine. **SpawnedBy** marks a plan owner, a separate engine kept
in dund's registry. A **cross-plan need** is the `<owner>#1` that
`delegate:` puts on the step. Only `dunctl plan spawn` and `delegate:
spawn` make a child in another directory, and both use SpawnedBy. The
gateway's `dun_subproject` is the tool a folder's rules lead an ACP agent
to. It and `dun mcp`'s `dun_start` record no link, so what they start is
a peer. Even a SpawnedBy child is only partly a child. The host's model
puts it in the ask's tree. But the title bar's up link and the spend
roll-up read the id's shape (`<root>.<n>`), so it has neither. And the
ask's state can read Done while the child's work is open.

The proposal comes in six increments, each a working system. **a.** The
gateway records who started a subproject's session, the model puts that
session under the ask, and the ask's panel gets a row for it. **b.** The
up link reads the model's parent. **c.** Spend rolls up through the
model's tree. **d.** A dun starter's stream becomes a sub-plan of its
step, through `delegate:`. **e.** Done rolls up. **f.** Linking an
existing peer, only at the person's word. The next issue (siblings) reads
the same tree.

## Today: every way a stream in another directory starts

| # | path | code | where it works; its transcript | what links it to the starter | in the ask's tree (Asks view) | up link | spend in the ask's | Tasks | done |
|---|---|---|---|---|---|---|---|---|---|
| 1 | `dunctl agent run --step N` / `--brief`, `plan go`, conduct | harness agents.go `agentStartBrief`, subagent.go `spawnAgentFor`, subisolation.go `newIsolation` | the parent's tree, or under conduct isolation a worktree of the parent's repo; `<parent>.sub<n>.jsonl` beside the parent's | **Parent**: the id `<parent>.<n>` (SessionSummary.Parent) | yes | yes, "sub-agent of" (desk nav/tree.ts `subParent`) | yes (the ledger's `ChatParent`) | the step's owner `child N` | the parent closes the step from the report |
| 2 | `dunctl plan spawn --folder DIR [--worktree]` | harness planspawn.go `planSpawn` → cmd/dun planspawn.go `SpawnOwner` → peer op `plan_spawn` → dund planowners.go `planSpawn`, `spawnOwner` | its own engine in DIR (a worktree of its own with --worktree); a transcript of its own in `harness.RootDir(DIR)` (`newOwnerFile`) | **SpawnedBy**: dund's registry (sessions.json `spawned_by`), SessionSummary.SpawnedBy, the owner's `<id>.owner.json` | yes (hostmodel derive.go `nodesOf`: SpawnedBy is a parent) | **no**: `subParent` reads the id only | **no**: a root of its own | only steps marked `track:` | `plan_report` to the originator once each (done, blocked, stopped short); the ask's state ignores a child plan that is open and idle |
| 3 | a step's `delegate: spawn` with `folder:` (and `worktree`) | harness planspawn.go `delegateSpawn`, plansvc root.go `DelegatedPlan` | as 2 | SpawnedBy, plus **Root** (the owner's plan is the step: a sub-plan), plus a **cross-plan need** `<owner>#1` on step N, plus `delegate: <owner>` | yes, and on its step (the tracked worker, asks/model.ts `stepsOf`) | no | no | **yes**, a tracked step whose worker is the owner | **yes**: step N waits on the owner's root (XNeeds). This is the one done roll-up that exists |
| 4 | `/plan spawn` (the person) | harness `PlanSpawnCmd` (Person) | as 2 | SpawnedBy `you`: a root, by design | its own ask | none | its own | its own | its own |
| 5 | **`dun_subproject`** (the gateway's MCP tool, for any ACP agent: dun, Claude Code, …) | acpgw projectsrun.go `projectTool` → `newSubproject` → projects.go `addWorktree` → `startPrompted` (session/new as the gateway's own client) → acp server.go `open` → dund `Create` | the subproject's folder, made empty and then a worktree on `goal/<slug>`, or whatever the parent's `### Startup` says; the gateway's log `<home>/logs/<agent>/`, and for dun a transcript in `RootDir(folder)` | **none**. projects.json links the folder to its parent folder (the entry's `Sessions`). The calling session is known (the MCP binding's agent and session) and dropped | **no**: an ask of its own, under the subproject's own context | no | no | no | `dun_project_status` sets the project's status, and the starter is not told |
| 6 | the desk's New subproject (Projects mode) | desk projects/api.ts `newSubproject` → `POST /projects/new` → as 5 | as 5 | none: the person's own start, so a root is right | its own ask | — | — | — | — |
| 7 | `dun mcp`'s `dun_start` (another agent starts dun workers) | cmd/dun mcpserve.go `start` → dund `create` | the workspace given (`--worker`) | none: the caller is outside dund | its own ask | — | — | — | — |
| 8 | dund's `create` op (proto.Create: Workspace, Args, Resume, ID, ReuseIdle) | dund service.go `Create`, `CreateNamed`, `CreateOrReuse`; server.go `case *proto.Create` | the workspace | no field for a starter. Callers: the TUI (tui/attach.go), the ACP bridge (acp/server.go), `dun mcp` | root | — | — | — | — |
| 9 | the desk's New ask | asks/AsksView.tsx `NewAsk` → asks/data.ts `startAsk` → store.ts `startSession` → session/new → 8 | the context's folder | none: a root, by design. If the person starts one in a worktree for work an ask asked for, nothing links the two | its own ask | — | — | — | — |
| 10 | worktree creation | (a) the gateway's `addWorktree` for a subproject with no startup; (b) a subproject's `### Startup` text, run by the new session itself (`git worktree add`); (c) `--worktree` on 2 or 3 (cmd/dun main.go `--worktree`); (d) conduct's isolation (subisolation.go); (e) an agent's own `git worktree add` in bash | — | a worktree links nothing by itself. The link, if there is one, comes from the start that follows: (a, b) as 5, (c) as 2/3, (d) as 1. After (e) the agent starts the stream by 5 or 7, or by running `dun`/`claude` as a process, which dun does not see as a start at all | | | | | |
| 11 | a hosted Claude Code's own sub-agents (its Task tool) | inside that agent's session | — | invisible to dun: the gateway sees one session | — | — | — | — | — |

Two notes on the table. The engine has a ready hook for a hosted child in
another directory: `newIsolation(mode, dir)` (USER 2026-11-17: "a parent
in a non-git overseer directory starts a child meant for a repo below or
elsewhere"). It is built, but every caller passes `dir` "", and
`dunctl agent run` has no `--dir`. Second, Carl's case (a common work
folder whose AGENTS.md sends work into subprojects and worktrees) is
paths 5, 7 and 10e. All three make peers.

### What the desk shows, for each kind of start

- **Title bar.** The session window's one up link ("sub-agent of …",
  SessionTile) is drawn from the id's shape. A plan owner gets none,
  although its model record names its parent (Chat.Parent with
  `spawned`). The old side bar nests by the row's parent or the id, never
  by spawnedBy. The Asks view's head is "context · ask title". It shows
  "‹ ask" only for something opened from inside the ask.
- **Spend.** The ledger maps a round to its chat and root by the session
  id alone (spendwindow.go `ChatOfRound`, `ChatParent`). So the roll-up
  covers hosted sub-agents only. Every other child is a separate ask in
  every figure (the composer's, and /usage `kind=spend`).
- **The Tasks list** (nav/tree.ts `sessionTree`, /plans tracked steps) has
  delegated steps and their workers. It has no whole plan spawned, and no
  subproject.
- **The ask's tree and panel.** The model's tree (hostmodel `nodesOf`,
  `treesOf`) nests every SpawnedBy child, and `mergeSessions` fills
  SpawnedBy from any source's row. But the panel gives a tree member a row
  only through a step (asks/model.ts `stepsOf`: `child N`, a tracked
  worker, a hosted child titled for the step). A child linked by
  SpawnedBy alone counts as a "helper" in "How it went" and has no row.
- **Done.** hostmodel `stateOf` reads the tree for questions waiting and
  for work under way. A child whose plan is open and idle (stopped, or
  waiting on something that is not the person) does not keep the ask
  from Done. A closed root is Done whatever its children hold.

### Facts that shape the proposal

1. **dund's spawnedBy means "plan owner", not only "started by".**
   `planOwner()` (planslots.go) puts the session in the `plans.running`
   queue, with the slot yield and the folder lock. adopt.go holds it ("it
   owns a plan"). planasks.go lets its starter withdraw its proposals, and
   yourasks.go walks the chain through it. Setting it on a session that
   owns no plan would queue that session as an owner. So the plain
   starter link cannot be dund's spawnedBy unless the child really owns a
   plan.
2. **The model already has the field.** `proto.Chat.Parent` with
   `Spawned` covers a spawned child, and the model merges SpawnedBy from
   whichever source knows it. A gateway row that carries SpawnedBy puts a
   child in the ask's tree with no change to dund or to the model's
   shape.
3. **The gateway knows the caller** of `dun_subproject` (the MCP binding's
   agent and session). It also knows each session's model id (a dun
   session's dund id, another agent's `<agent>:<session>`; model.go
   `modelSource`).
4. **The delegated step is already the right shape.** It is a sub-plan
   rooted at the step, its done flows up through the need, it is tracked,
   and changes to its contract are routed. What it lacks is spend
   roll-up, the up link and the subproject's registration and startup.

## The proposal

**How a child in another directory is recorded.** The starter is recorded
where the start happens. The model's one tree, `Chat.Parent` with
`Spawned`, is what everyone reads. There is no new model field.

- A dun stream that owns a step is a plan owner, so dund's existing
  SpawnedBy fits it exactly: it is made through `delegate: spawn` with
  `folder:`.
- A stream the gateway starts (`dun_subproject`, for any agent) gets the
  gateway's own record. That is `spawnedBy` (the starter's model id) on
  the session's log header and `startedBy` on its projects.json entry.
  The gateway's model rows carry it as `ModelSession.SpawnedBy`. dund's
  spawnedBy is left alone (fact 1).
- Parent is not reused. It means hosted in the parent's engine: the id's
  shape, the transcript beside the parent's, the events on the parent's
  pipe.
- The step is recorded too when there is one: `for: <plan>#<step>`. For a
  delegated owner this is the need on the step. For a gateway child it
  goes on the log header (phase d). Done rolls up through it, and the
  sibling line's "step under way" comes from it.

**Its plan.** A dun child's plan is a sub-plan of the starting step
(`DelegatedPlan`, its root the step), not a plan of its own linked as a
child. A non-dun child (a Claude Code session) has no dun plan. Its done
is its subproject's outcome (`dun_project_status`).

**Where its transcript lives.** Where its engine runs, as today: its own
folder's sessions directory (`harness.RootDir(folder)`: the project's id,
or the path), and for the gateway `<home>/logs/<agent>/`. The link is a
field, not a path. Both directories are under the dun home, not the
worktree, so the transcript outlives the worktree's teardown, and a
low-priority step's link to the archived session still opens it.

**Spend and the up chain.** Both read the model's tree. The gateway
passes `/usage` a parent for each root the model nests, and the ledger's
lines do not change. The desk's up link and the title bar's chain read
`Chat.Parent`.

**Existing peer sessions** are left as they are. Nothing is inferred from
folders. Phase f lets the person put one under an ask, and is built only
if Carl wants it.

**Its siblings (the next issue, i_1mamqpez38n3frdsbng7gs).** A child's
siblings are the other children of its parent in the same tree, so they
are a filter, not a second link. Phases a and d record what their one
line needs: the starter, the folder (the context), the step, and through
the step its files and waits. The line is read when the child asks (a
section of its `overview.md`), not baked into its brief, because the
siblings change.

## Increments

Each one leaves a working system: new beside old, an older peer ignoring
the new field, and rolled back by reverting the increment. The JSON fields
are optional (`omitempty`), and readers outside tests decode leniently
(proto.Strict is the tests' switch), so a mixed gateway, dund and desk
behaves as today wherever the new side is missing.

**a. The gateway records the starter, and the ask shows its child.**
`projectTool` passes the caller to `newSubproject`. That writes
`spawnedBy` on the new session's log header and `startedBy` on the
projects.json entry. `modelSource` copies it into the row's SpawnedBy
when dund's row has none. The ask's panel lists each tree member that no
step names, one line: its light, folder and title, opening its chat
(askPanelChildren). Without that row, the linked child would leave its
context's ask list and have no row anywhere. The person's New subproject
names no starter and stays a root.
- *Upgrade*: a new gateway writes the fields. Sessions from before have
  none and stay peers.
- *Hand-off*: the header is in the log, so a gateway restart or a move to
  a new build rebuilds it. dund is unchanged.
- *Rollback*: an older gateway ignores both fields and its sessions read
  as peers again. Nothing to migrate.
- *Check*: an acpgw test that the tool's session carries the caller; a
  hostmodel test that a gateway row's SpawnedBy nests it; a desk test for
  the panel's row. A `streams` fixture (ux/fixtures) holding a subproject
  child, so flow-stream-child gets renders and a blind trial.

*Built* (branch stream-children-a; C1 decided: a gateway-side field,
dund's SpawnedBy still means a plan owner).
- The starter is written as the gateway knows it, `"<agent>:<session>"`,
  not as a model id. `modelSource` resolves it to the starter's model id
  among its own rows, and only when dund's row names no spawner. A starter
  it does not know (a log moved, a session deleted) leaves the stream a
  root, never in no ask at all.
- It is a session field (`startedBy`), so every rewrite of the header
  keeps it. A restore reads it back, and a log written afresh (a
  session/load's replay) keeps what the old header said.
- `From` on the subproject request is `json:"-"`. The route's body can't
  set it, so the person's New subproject names nobody.
- The panel's section is "Started here": title, folder and state, and an
  Open that shows its chat in the focus (desk/src/asks/model.ts
  `childrenOf`). Hosted sub-agents are left to their steps.
- Found on the way, and fixed: the gateway's first model put at its
  start read its logs before detection had added the dun agent (one no
  agents.json names, as the installer leaves it). So it put none of them,
  and nothing put again until a log changed. `modelSource` now asks for
  the dun agent first.
- Tests:
  - internal/acpgw/startedby_test.go: the record, hand-off, old logs and
    an unknown starter, the person's dialog, and the order at the first
    put.
  - internal/hostmodel/derive_test.go: the merge.
  - desk/src/asks/asks.test.ts and startedhere.test.tsx: the panel.
- The fixture is ux/fixtures/streams, recorded through the desk; the ask
  calls `dunctl mcp dun-acp-msg dun_subproject` from bash, as dun reaches
  MCP tools.
- The trial is ux/goals/stream-child.md, and flow-stream-child-today is
  its rendered walk.

**b. The up link and the chain read the model's parent.** SessionTile's
link and the desktop title bar's chain come from `Chat.Parent`, spawned
or hosted ("started by Fix the login bug"), to any depth. The old side
bar nests by spawnedBy too.
- *Upgrade and hand-off*: desk only.
- *Rollback*: the id-shaped link comes back.
- *Check*: desk tests on a spawned child's head, with the phone showing
  the parent only.

*Built* (branch stream-children-b; desk only).
- desk/src/model/chain.ts `chainOf`: the chats above a chat, by each
  record's `parent` (hosted or spawned), its ask's main chat first. A
  chat is found by its model id, its id behind a rebuilt log
  (`open_id`) or `<agent>:<session>`; a loop in the records ends the
  chain.
- The session window's head (desk/src/tiles/UpLink.tsx) shows the chain
  on a desktop, "Fix the login bug in api ›", each a link, and the parent
  only on a phone, "‹ Fix the login bug in api". It goes up in one step.
  The old view's window has no title bar of its own beyond its tab, so
  the chain stands where "sub-agent of" stood, the line under it.
- Where the model knows no parent (an older host, a model not read yet),
  the id-shaped "sub-agent of" link is drawn as before. So a rollback, or
  a host without /model, changes nothing a person had.
- The Asks view keeps its own way up: the focus says "from <ask>" beside
  the ask's chat, and the phone's "‹ <ask>". The window head is not drawn
  there, as before.
- The old side bar and the list of earlier sessions nest a row by who
  started it, when it is no sub-agent: dund's `spawnedBy` (not "you"),
  else the gateway's `startedBy` (desk/src/recent.ts `upOf`). A row from
  an older host names neither and stays a root.
- Fold-in from phase a's trial: a Started here line leads with its
  folder's name, the name the ask's reply used ("I started fix-login"):
  "fix-login: Fix the login bug in api: sign-in fails · ~/api/fix-login ·
  idle", its Open "Open fix-login".
- Tests: desk/src/model/chain.test.ts, agents/subof.test.tsx (the chain,
  the phone, the fallback), nav/tree.test.tsx (the nesting),
  asks/startedhere.test.tsx (the name).

**c. Spend rolls up through the tree.** `SpendByChat` and `ChatSpend`
take a `parentOf`. After today's id-shape step, a root whose parent is
known adds into its parent's figures. `serveUsage` builds the map from
its model rows. The breakdown lists the child under the ask, opening its
chat, and kind=spend no longer lists the child as an ask of its own.
- *Upgrade*: computed at read; the ledger is unchanged.
- *Hand-off*: none.
- *Rollback*: with no `parentOf` the figures are today's.
- *Check*: ledger tests, including a cycle refused and a parent with no
  rounds in the window.

*Built* (branch stream-children-c).
- The ledger reader takes a `SpendTree` (internal/harness/spendwindow.go
  `SpendByChatIn`, `ChatSpendIn`): a chat's parent is its id's when it is
  a numbered sub-agent (`<root>.<n>`), else the tree's. A loop is
  refused: each chat on it is a root of its own, and every round counts
  once. `SpendByChat` and `ChatSpend` are the same reads with no tree, so
  their figures are today's, and the ledger's lines are untouched.
- The breakdown is in the tree's order (the root, each chat's sub-chats
  after it), not the ids', since a stream's id sorts anywhere.
- `/usage` builds the tree from the gateway's model source
  (internal/acpgw/usage.go `spendTree`): each session's parent, else its
  spawner ("you" is none), by the model's ids, which are dund's for a dun
  session and so the ledger's. It reads the source as last put to the
  host's model, else reads it now. kind=chat on the ask holds its
  streams' spend, kind=chat on a stream is its own and names the ask as
  its parent, and kind=spend lists the stream under the ask, not as an ask.
- The desk adds nothing to a figure: the composer keeps "with sub-chats,
  $0.50 its own" beside the total, and the breakdown puts a stream under
  its ask by its parent. It names the stream as its record does
  ("fix-login: Fix the login bug") and opens its chat in its own folder
  (desk/src/usage/spend.ts `chatName`, `openChat`). A round in a held
  stream reads the ask's figure again (`treeSignal`, through the model).
- Fold-in from phase b's blind trial: the ask's row names the stream in
  its words ("I started fix-login, …"), and that name is now a link that
  opens the stream beside the ask's chat, as a resource named in a chat
  opens (desk/src/asks/AsksView.tsx `signalWords`). The rest of the row
  opens the ask, as before.
- Not rendered: a fixture's export leaves out the stats ledger
  (tools/ux/fixture.go skipDirs), so no render shows a figure; the tests
  carry the roll-up.
- Tests: internal/harness/spendwindow_test.go (through the tree, with
  none, loops), internal/acpgw/spendtree_test.go (the route, with no tree,
  the source read with no put), desk/src/usage/spend.test.tsx, and
  asks/startedhere.test.tsx (the row's link).

**d. A dun starter's stream is a sub-plan of its step.** For a dun
caller, `dun_subproject` makes and registers the folder (start false)
and answers with the step's lines: `delegate: spawn`, `folder: <path>`,
and the project's startup instructions in the body. The engine's
existing `delegate` then makes the child the step's owner: SpawnedBy,
Root, the need `<owner>#1`, tracked. The root's prompt and
`plansvc.OwnerInstructions` say it: work a folder's rules send into a
subproject or a worktree is a delegated step, never a session beside the
ask, and never a `dun` or `claude` run in bash. A non-dun caller is
unchanged (phase a's link). If it is under way in a dun plan, `for` names
its step.
- *Upgrade*: an engine with the old prompt that calls the tool gets the
  delegate lines, and can still pass `start: true` and get phase a's
  linked child.
- *Hand-off*: delegated owners survive restarts as today (the registry,
  owner.json, plan-xneeds.json).
- *Rollback*: revert the gateway, and the tool starts a linked session
  again.
- *Check*: a gateway test of the answer; a sim of a terse owner in a
  common folder whose AGENTS.md has a `## Subprojects`.

*Built* (branch stream-children-d).
- The gateway (internal/acpgw/projectsrun.go): when the caller of
  `dun_subproject` is a session of a dun agent (`dunCaller`) and it
  passed no `start`, the folder is made and registered with no session
  (its projects.json entry names the caller, `startedBy`). The answer is
  `delegateLines`: "no session started", the lines `delegate: spawn` and
  `folder: <path>`, the prompt as the step's body, and the project's
  startup instructions filled in, to follow first. `for: <step>` names
  the step they go on; without it, "a new step". `start: true` keeps the
  session (an engine that asks for one); another agent's caller is
  unchanged, a started session with phase a's starter record.
- The prompt: unchanged. A clause in the root's `requests` ("work a
  folder's rules send to a folder of its own … is such a step,
  delegated") was tried and dropped: on ux/sims/s22-subproject.md, four
  runs on the local model before it and four after, judged blind, every
  run scored the same (lines 2 and 4 pass, 1, 3, 5, 6 fail). No run
  edited api's checkout or started a session beside the ask: each read
  the rules (AGENTS.md comes in with the project's instructions, so no
  read shows in the record, hence line 1), made the `goal/<slug>`
  worktree itself with git and fixed the one-line bug there, a small
  step done itself as `requests` says. The tool's answer is what makes
  the stream a sub-plan when an agent does call it.
- The desk: a step whose owner or sub-agent works in another folder has
  a line under it in the panel ("fix-signup · ~/api/fix-signup ·
  working", AskPane.tsx `runnersOf`), its Open going to its chat, headed
  "fix-signup: <step>". A stream no step names stays under Started here.
- Fold-in from phase c's trial (opening the stream changed only the side
  panel): on a laptop a chat opened from an ask is a tab in the main
  pane beside the ask's chat tab, the resource tabs' way (AsksView.tsx
  `ChatTabs`, AskPane.tsx `chatItemOf`). The panel stays, the ask's tab
  goes back, the stream's tab stays until its × closes it. A file still
  opens beside, in the panel. The view's layout allowed it: its main pane
  already shows an opened item on a phone, and a phone is unchanged.
- Fixtures: streams-d (ux/fixtures/streams-d), recorded through the desk
  with the stub's flow (tools/ux/fixtureflows.go): the ask calls the tool,
  imports a one-step plan, and writes the step's lines on it. Its goal is
  ux/goals/stream-delegated.md (flow-stream-delegated-today). The streams
  fixture's flow now passes `--start`, so it stands for the start: true
  path.
- *Upgrade*: an engine from before calls the tool with no `start`, and
  since it is a dun session it gets the step's lines, which any engine's
  plan file takes. `start: true` gives phase a's child. *Rollback*:
  revert the gateway and the tool starts a session again. The folder and
  projects.json entry are the same either way.
- Tests: internal/acpgw/delegate_test.go (the answer, no session, the
  entry, `for`, start true, a non-dun caller), tools/ux fixtureflows_test
  (both flows, the owner's notice), desk/src/asks/startedhere.test.tsx
  (the step's line, the tabs).

**e. Done rolls up.** `stateOf` keeps an ask out of Done while a child in
its tree has normal-priority work open. The ask reads Working (waiting on
fix-login) while the child is busy or queued, Needs you while it waits on
the person, and blocked on fix-login with N steps open when it is idle.
A child with no plan is open until its outcome has reached its starter:
the streams fixture's ask reads "Done. Nothing needs you here." and
"done" while fix-login sits idle with its finding told to nobody (seen in
phase a's trial). Under this rule it reads Working (waiting on fix-login)
until starterTold has carried the finding to the ask, and the ask's own
reply to it settles it.
Closing such an ask drafts the done review over the children's open
steps too: each one done, dropped with why, or low priority, keeping it
under its project rather than the worktree (doneReview). A subproject's
outcome (`dun_project_status`, a stalled teardown) is told to its
starter, one message and one hop (starterTold). A dun owner's
`plan_report` already does this.
- *Upgrade*: the risk is asks that read Done today and turn blocked
  because an old child's plan was abandoned open. Only children recorded
  from phase a on, plus delegated owners, are counted, and the done
  review is the way out.
- *Rollback*: revert, and asks read Done as before.
- *Check*: hostmodel tests (open, idle, archived children), and the F12
  trial with a child.

*Built* (branch stream-children-e; Carl 2026-12-25: at any depth,
docs/product.md "Done is an act"). The done review and the starter told
(doneReview, starterTold) are not in it: they are phase e2 in the graphs.
- The host's model (internal/hostmodel derive.go `waitPath`): an ask is
  not Done while any node under it, at any depth, has normal work open.
  A node counts on its own when it is spawned (a delegated owner, a
  stream the gateway started), not a hosted sub-agent, whose work is its
  parent's steps; it is walked through either way. With a plan, it is
  open while a normal-priority step is not done or dropped (C5 at each
  level). With none, it is open while its subproject's outcome is not
  done: none told yet, open, or blocked. Closed by the person, or its
  subproject done (dun_project_status done, the Projects mode's Done),
  it is done. The ask reads Working, its signal the path to the deepest
  open node ("waiting on fix-signup › add-tests", each by its folder
  where it works in another than its parent's), and `AskView.Waits` that
  path, top-down. The walk sees each node once, so a loop or a node
  reached twice costs nothing more; it is the tree's size, inside the
  derive, and idle does no work (TestModelIdleDoesNoWork). A closed root
  is Done whatever its children hold, as before.
- The gateway (internal/acpgw projects.go `outcomes`, model.go): each
  session started for a subproject carries `ModelSession.Outcome`
  (active, open, blocked, done) from its projects.json entry, read at
  every put; a change to projects.json puts the model again
  (`projectHub.changed`).
- The desk (ChatAsks.tsx `AskWaitLine`): the title bar leads with one
  line, "Waiting on fix-signup › add-tests · working", with its state
  word, Open on the right going to the deepest node's chat (a Started
  here chat or a step's owner; a tab beside the ask's). The row's
  signal is the host's.
- *Upgrade and stages*: each is new beside old. The proto fields are
  lenient (an old reader ignores them). A gateway from before sends no
  Outcome, so a child with no plan is not counted, only the plans; an
  old dund ignores Outcome and Waits; an old desk draws the signal
  ("waiting on fix-login") and no line. Old asks with no children and
  children recorded before phase a (roots) are unchanged. What changes:
  an ask whose stream told nothing (the streams fixture's) or whose
  delegated owner's plan is open now reads Working; closing the child,
  or its subproject's Done, settles it.
- *Hand-off*: the outcome is the file's, so a gateway restart reads the
  same (tested: a new hub on the same home).
- *Rollback*: revert, and asks read Done as before; the file is
  unchanged.
- Tests: internal/hostmodel/rollup_test.go (only the grandchild open,
  the deepest named, a low-priority grandchild, a loop and a node
  reached twice, a child with no plan for each outcome and closed, a
  hosted sub-agent, a closed ask), internal/acpgw/outcome_test.go (the
  row's outcome as told, and after a restart), desk/src/asks/waiting.test.tsx.
  The trial: ux/goals/stream-waiting.md (flow-stream-waiting-today).

**f. Put an existing peer under an ask, at the person's word only.** On a
root chat, the person picks the ask it belongs to. The gateway writes its
starter (as phase a would have), a cycle is refused, and the same act
undoes it. Build it only if Carl wants it (open question C4).

**g. (the next issue)** A child's siblings, one line each, read from the
same tree.

## Open questions

### Obvious: decided, listed for veto

- **O1. Transcript**: stays where its engine runs (its folder's sessions
  directory, the gateway's logs). The registry and the log header hold
  the link.
- **O2. New ask and New subproject** started by the person stay roots.
  Only an agent's start names a starter.
- **O3. `dun mcp`'s `dun_start`** stays a root: its caller is not a dund
  session. When the caller is itself a dun session (`DUN_SESSION` in its
  environment), its starter could be passed later, but no flow needs it
  now.
- **O4. Existing peers** are left as they are. Nothing is inferred from
  folders or names.
- **O5. Same host, same principal**, as for cross-plan needs. A starter
  on another host is a peer until multi-host has an address for it.
- **O6. Depth** is unbounded: a child may start its own child in yet
  another directory (a plan owner may delegate). Cycles are refused when
  recorded, and the model's `rootOf` already ignores a loop.
- **O7. Spend roll-up** is computed at the gateway's read, never written
  into the ledger.
- **O8. A child's folder** still appears in the Projects mode's tree (the
  folder link). In the Asks view the child is under its ask only, not
  also an ask under its own context (less is more).
- **O9. Low-priority steps** of a child in a worktree are kept under its
  project, not the worktree (product "Done is an act"). Phase e records
  the project beside the folder.

### Contested: each with a recommendation

- **C1. The record: dund's SpawnedBy only for owners, with a gateway field
  for the rest, or split dund's spawned_by into "started by" and a
  separate plan-owner mark?**
  *Recommend* the first, as proposed. *Pros*: no dund change and no
  registry migration; the plan-owner machinery (the queue, slot yield,
  adopt, withdraw, the chain) applies exactly to the sessions that own a
  plan. *Cons*: two places hold "started by" (dund's registry for owners,
  the gateway's log header for the rest), merged by the model. *Risks*: a
  stream started outside the gateway and outside `delegate` (path 7, or a
  raw `create`) stays unlinked. Splitting would let dund's `create` carry
  a starter for every client, at the cost of a registry field and a
  check of every `spawnedBy != ""` site (planslots, adopt, planasks,
  yourasks). *Confidence* 70%.
- **C2. The plan: a sub-plan of the starting step, or its own plan linked
  as a child?**
  *Recommend* the sub-plan (`delegate:`). *Pros*: done rolls up through
  the need, changes to the step's contract reach the owner, it is
  tracked in Tasks, and the parent sees the sub-plan as part of the whole
  (product "Sub-plans"). *Cons*: work that is really a new effort (a
  subproject with a life of its own) is squeezed into one step of an ask
  that may close first. *Risks*: the root rule (approval to close a root
  step with no command in its done-when) now applies to every such
  stream. A plan of its own linked by SpawnedBy only (path 2) leaves done
  unlinked unless the starter adds a need by hand. *Confidence* 75%.
- **C3. A hosted sub-agent with `dir` (`dunctl agent run --dir`) as a
  lighter child in another directory?** The hook is built
  (`newIsolation`).
  *Recommend* not now. *Pros*: cheap (no engine), and its spend, up link
  and done already roll up. *Cons*: it runs on the parent's MCP servers
  and tree, with its rules off; it cannot own a plan or sub-agents; and a
  repo with its own AGENTS.md and toolchain wants its own session.
  *Risks*: two ways to do one thing, and the model has to tell them
  apart. *Confidence* 60%: worth a second look for quick reads in a
  sibling repo.
- **C4. Build phase f (put a peer under an ask)?**
  *Recommend* yes, but last, and only if Carl's existing peers matter to
  him. *Pros*: his current peers join the one tree. *Cons*: a desk action
  and a gateway write for history that ends as those sessions do.
  *Risks*: a wrong link moves spend and done; the same act undoes it.
  *Confidence* 55%.
- **C5. Phase e's "not Done while a child's work is open": count only
  normal-priority open steps, or any open child?**
  *Recommend* normal-priority steps only (product "Done is an act": low
  priority outlives the session). *Pros*: an ask is not held open by
  low-priority leftovers. *Cons*: a child with no plan (a Claude Code
  session) has no priorities. It counts as open while its subproject is
  active, and needs its outcome reported to close. *Risks*: an abandoned
  child holds an ask out of Done until the person closes it; the done
  review is the way out. *Confidence* 70%.
