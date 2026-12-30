---
question: What is an agent, a coordinator, an ask and a plan, who may change what, and what reaches the person?
source: Carl 2026-12-28, in conversation with the coordinator; today's facts read at dev@f711ca47. Approved 2026-12-28 ("yes. go") as revised by an architecture complexity review. Graph: docs/graphs/coordinators-and-asks.yaml.
---

# Coordinators and asks (approved, 2026-12-28)

Status: approved. docs/product.md "Model" (#model) states the model;
this note keeps the reasons, the increments and the ledger.

Flows: F2 (make an ask), F3 (come back), F7 (follow a sub-agent),
F10 (many at once), F12 (done). Principles: tenet 1 (oversee, don't
do), tenet 7 (every conversation in its place), "Approvals are the
person's", "One way per concept" (AGENTS.md).

## Carl's words (2026-12-28)

- "I often have a central folder where I have rules for launching
  multi-repo projects… I start EVERY session in ~/work, so plans cannot
  be based on directory or root session, but on ask."
- "a subagent should behave JUST LIKE a session but with clear ownership
  and rules -- one agent that launches another is in charge of it, and
  limits its tools and is in charge of its approvals, asks and
  proposals."
- "The root of all plans is a flat list of asks. Plans may grow from
  them, and disjoint asks may find themselves in a shared dag."
- "This is the basis of a coordinator session… I don't see the big issue
  with having two. I WOULD say that an ask is tied to a root session
  though."
- "Even though one root session can see the asks of other root
  sessions."
- "They cannot be modified by them. We follow the one dot parent rule -
  you cannot modify your neighbors, but your parent can modify their
  children -- sibling modification goes through owner."
- "But we CAN read, and we CAN block ourselves on things, and we can
  send messages anywhere in the tree."
- Earlier: "the parent should effectively have full control, so if the
  child needs something, it asks the parent."
- On storage: "Perhaps we have a fragmented index structure with a query
  lang? plan.md#root?depth=2&filter=..." then "Yep, and: &depsDepth=2".
- On the revised approach: "yes. go".

## The governing rule: one dot

Four rights. Three are open; one is one level deep.

- **Read: open.** Any agent reads any ask, plan, node and thread,
  anywhere, in any coordinator's tree.
- **Block yourself: open.** An agent may make its own node wait on any
  node or ask anywhere, another coordinator's included. That changes
  only the waiter's own node, so no one grants it.
- **Message: open.** Any agent may message any agent anywhere in the
  tree. A message is not a change: the receiver decides what to do, and
  can change only what the change rule lets it. A message asking a
  sibling to change something is allowed; the sibling, or its owner,
  acts.
- **Change: yourself and your direct children only.** An agent changes
  its own nodes and its direct children's (one level down). Never a
  sibling's, never a grandchild's directly, never another coordinator's
  ask or node.
- A change to anything else is a request to the common owner, who
  decides. Between coordinators the common owner is the person.
- Only a node's owner (or the owner's parent, by the rule) changes or
  cancels it. Waiting on a node gives no say over it.
- When a node others wait on changes or is cancelled, every waiter is
  told.

Example. Coordinator A wants a step of coordinator B's ask reworded.

1. A messages B, or the step's owner under B, directly: "step 3's title
   says X; my ask needs it to say Y, because …".
2. B (or the owner) decides: rewords it, or answers why not.
3. A can block its own step on B's step meanwhile, asking no one.
4. A cannot edit the step. If B refuses and A still needs it, A asks the
   person, B's owner: the person tells B, or edits it as B's owner.

## The model

**Agent.** One kind: a dund session.

- A session the person starts is an agent the person owns.
- An agent launched by an agent is a session owned by the launcher.
  dund's registry records the launcher (`SpawnedBy`): the one spawner
  record.
- The owner grants the child's limits, as dund's grant (6b): its sandbox
  no looser than its own, its MCP servers a subset of its own, the right
  to spawn. A tool-name list is no limit: bash reaches dunctl, mcpx and
  the file system.
- The child's asks and proposals go to its owner first. The owner
  answers, refuses, sends back to revise, or forwards them up.
- The owner can stop or steer the child, and change the child's nodes
  (one dot).
- The person outranks any owner: they can open and message any agent.
  Its owner is told.
- A spawned session costs one engine, 27.6 MB PSS (20.2 MB private),
  plus a `structure` server, 17.3 MB PSS (12.2 MB private), when it is on
  (docs/notes/inc6-ischild.md "MCP per child, measured"). Accepted for
  one kind.

**Coordinator.** A root session: one no agent launched. Several may run
at once.

**Ask.** What the person asked: an item of Your asks.

- The root of all plans is the flat list of asks: every coordinator's.
- Each ask is tied to its root session: the last of its chain, else the
  session it was heard in (`proto.YourAsk` Session and Chain).
- Every coordinator reads all asks. It changes only its own.

**Plan.** A DAG growing from asks.

- An ask's steps (`YourAsk.Steps`) are its edges into the plan.
- A plan is one file per session (`<id>.plan.json`); its Markdown
  (plan.md) is the edit surface.
- A node has one owner: the agent whose plan it is in.
- Disjoint asks may share a node. The node's owner changes it; another
  ask's coordinator messages the owner, or asks up the owner's parent
  chain to the common owner (the person, across coordinators).
- Any node may wait on any node anywhere (block yourself). No grant.
- A shared node's questions go to its owner. The owner cannot answer
  for another ask. The question names every ask it affects.

**Done.** Per ask: its steps are done and the person has checked it
(Accept).

**Approvals of irreversible acts are the person's.** An owner may
refuse, revise or forward one; never approve it (AGENTS.md "Approvals
are the person's").

**Folder.** Where an agent runs: its cwd; that folder's rules files
apply to it. Not the plan's key.

**What reaches the person.**

- what owners forward;
- the questions of their own root asks (a coordinator's);
- every approval of an irreversible act.

## Storage: deferred until measured (Carl 2026-12-28, approved)

Carl asked for "a fragmented index structure with a query lang?
plan.md#root?depth=2&filter=..." and "&depsDepth=2". The review found
the proposed storage (an asks/ and a nodes/ store, a derived index,
hidden anchors in Markdown) added three stores and three id schemes and
removed none. Decided:

- **No asks/ or nodes/ store, no derived index, no hidden-anchor
  projection.** A plan stays one file per session; plan.md stays the
  edit surface; Your asks stays the ask list.
- **Per-node files only if a measurement needs them**, and then they
  replace plan.json in the same increment, never beside it.
- **The address stays.** One grammar in `proto` (ParseAddress) names a
  session, a step and an ask, `@host` kept, `#` with one meaning
  (increment 2).
- **depth and depsDepth stay.** `dunctl q '<address>?depth=N&depsDepth=N'`
  answers by a scan of the person's plans (`PlansOf`). No `dir`, no
  `filter`, no expression language until a caller needs one.

## The address

Increment 2, landed 2026-12-28. One grammar names a session, a step and an ask (`proto.ParseAddress`;
`desk/src/address.ts` mirrors it; both are tested on
`proto/testdata/address.json`):

```
[<kind>:]<id>[#<step>][@<host>][?depth=N&depsDepth=N]
```

- `kind`: the namespace `id` is in. None (or `dun`) is a dun session;
  `ask` an ask; another agent's name its session (`claude:abc`). An id
  shaped as an ask's (`ya3`, `pa67`, `pag2`) is an ask with no kind
  written. Written out, an ask carries its kind: `ask:ya3`.
- `id`: the session's id (`<session>.<n>` a sub-agent's), or the ask's.
- `#<step>`: a step of the session's plan. `#` has this one meaning. An
  ask has no `#`: its steps are its session's. The plan's id is the
  address before `#` (`Address.PlanID`): dund's a session id, the
  gateway's `<agent>:<sid>`, so a need on a gateway plan's step is
  `claude:abc#2`.
- `@<host>`: the dund it is on; none is this one.
- `?depth=N&depsDepth=N`: a query's, 0 to 16. No other param.

Carl's `kind:id[#path]?depth=&depsDepth=`: `ask:ya3?depth=2&depsDepth=2`,
`ask:pa67`, `20261217-150405#3` (step 3 of that session's plan).

Old forms:

- `<agent>#<session>` (the agent prefix): `dun#` is read and dropped;
  another agent is `<agent>:` now. Nothing stored one: dund refused
  every agent but dun.
- `<owner>#<n>`, the desk's sub-agent alias, reads as step n of
  `<owner>`'s plan. Nothing writes it since sub-agents are `<owner>.<n>`.
  dund's lookup refuses a step's address, so a message to `S#2` is
  refused, never delivered to S.
- A stored need, `<plan>#<step>`, was always written `<session id>#<step>`
  (the handle was made the id when the need was added), which is the new
  form byte for byte. Read as is; no migration. An unresolved handle (a
  title slug, a name, an id tail in plan.md text) is refused when the need
  is resolved, naming the plans' ids. Cost: a need written by a title
  slug and never resolved is taken out with a word (resolveLater).
- Your ask's `Steps` and a plan ask's `Step` are bare step ids of the
  record's `Session`: the address is `<Session>#<step>`. Discussion keys
  (`<step>`, `yours:<ya>`, `review:<hex>`, `item:<ref>`) name nothing in
  another plan. Neither changes.

`dunctl q '<address>'` (peer op `query`, `plansvc.Query`): dund scans the
person's plans (`PlansOf`) and asks.

- The chain first (6a): a session's (a step's: its plan's) parents by
  SpawnedBy, then the person: `up: <parent> › … › <root> › you`.
- depth: containment, `N` or `all` (the bound, 16). An ask contains its
  steps; a session its plan's steps and its children (by SpawnedBy); a
  delegated step its owner's plan's steps.
- depsDepth: needs, from every node depth reached: a step's own needs and
  its needs on other plans' steps. A need whose plan is gone is a node,
  `gone`.
- Text: the chain, a line per node, `address · state · title`, then a
  line per edge, `<from> contains|needs <to>`. `--json`: `{address,
  chain, nodes, edges}`.

The desk links `ya3`, `ask:pa67` and `<session id>#<step>` in a chat's
prose and inline code (`proseAddress`; a bare session id and `word#3`
stay text) and opens them in the Plans window.

## Today (dev@f711ca47)

- **A sub-agent runs in its parent's engine**, a second `Harness`
  (`spawnAgentFor`, internal/harness/subagent.go). Under dund it is
  hosted as session `S.n` (`childConfig` wires it; `ChildSessionID`):
  its own id, log and list row, no engine of its own. It cannot launch
  sub-agents (docs/sessions.md "Sub-agents are sessions").
- **A plan owner** (`delegate: spawn`) is a dund session of its own,
  started by dund (`spawnOwner`, internal/dund/planowners.go), its
  spawner recorded twice: the registry's `SpawnedBy` and the owner's
  `.owner.json` `By`.
- **A plan belongs to a session**: `<id>.plan.json` beside its
  transcript (plansvc `DirStore`). dund reads every session's plan
  (`dundPlans.PlansOf`).
- **The gateway hosts plans of its own**: internal/acpgw tasks.go and
  plans.go, `pag` ids, its tasks/ store (~2.1k LOC).
- **Needs across plans exist**: a step may need `<plan>#<step>`
  (`planfile.ParseRef`; the plan by id or title slug); dund resolves it
  (`planRefs`) and tells the engine when that step moves. It reaches any
  plan of the same person's sessions (`PlansOf`), so a step already waits
  on another coordinator's step. A need on an ask does not exist.
- **Your asks are in dund** (internal/yourasks `Store`): each item
  records its session and chain (`Who`). The desk lists every session's,
  grouped by the session id's shape (`S.n` under `S`), so a plan owner's
  items group apart from its coordinator's.
- **The ask is the session** (product.md Model before 2026-12-28: "A
  chat's root is a session: one ask"; "Main agent: one per ask").
- **A sub-agent's `dunctl ask` goes to its parent** ("root: the user; a
  child: its parent", docs/sessions.md). Its `propose` is refused
  (`errChildPropose`): the parent proposes from the child's report. Its
  tool approvals are asked in its own session, to the person.
- **A plan owner's proposals and asks reach the person directly**: it
  is a root to dund (`propose` → `AskPerson`).
- **A parent edits a child's started node directly** (product.md "What
  exists": "the child is only told"). product.md "Ownership"
  (2026-12-24) said the parent proposes the change to the owner instead;
  the one-dot rule sides with the code.
- **Messages**: two routes. dund delivers to any of the person's
  sessions by id or name (`dun_msg`, `PeerSend`; schedule `--to` names
  one by `resolveSession`). dunctl `agent tell` reaches the agent's own
  in-process children by a route of its own.
- **MCP servers with the same resolved spec are shared** through dund's
  gateway (`mcpShare`, internal/dund/mcpgw.go; docs/mcp-and-tools.md
  "One connection per server"). A sub-agent as a session costs no extra
  MCP connections.
- **One engine is 27.6 MB PSS, 20.2 MB private** (a spawned child's after
  one turn, smaps_rollup, 2026-12-28; docs/notes/inc6-ischild.md "MCP per
  child, measured"). The "~30 MB RSS" written here before was ps's RSS of
  an idle engine (29,956 KiB); RSS counts the shared binary pages in full.

## Increments

Each ends with a working system; upgrade, handoff and rollback proven at
each (AGENTS.md "Working system at every step"). Each names what it
deletes; one that only adds does not land.

1. **Your asks is the root ask list** (landed 2026-12-28). Each ask is
   tied to its root session (the last of `Chain`, else `Session`);
   `Steps` is the ask→node edge. The desk groups by the root session,
   not the id's shape; a group's "Archive answered" names the root (it
   named the group's first item's session). Adds no store. Deletes: the
   desk's id-shape root rule (`session.split(".")`,
   `startsWith(id + ".")`) and its unused `groupSkey`.
2. **One address grammar in proto** (landed 2026-12-28; "The address"
   above). ParseAddress names a session, a step and an ask; `@host` kept;
   `#` is a step. A stored `<plan>#<step>` is the new form already: read
   as is, no migration. `dunctl q` answers depth and depsDepth by scan;
   the desk links asks and steps through the same grammar. Deletes:
   `planfile.ParseRef` and `planfile.Ref`, the plan-handle resolution
   (`plansvc.Find`, `Slug`: id, id tail, name, title slug), the
   `<owner>#<n>` sub-agent alias, and the desk's own `store.parseAddress`.
3. **The one-dot change check** (landed 2026-12-28; plan-format.md "Who
   may change a plan"). `plansvc.MayChange(actor, plan, parent)`: the
   person, the plan's owner (its id), or the owner's parent; else
   refused, naming the step's address and its owner to message.
   `Service.Update` is the gateway's one plan write, ApplyText included:
   a refused save applies nothing and names each step it changed. The
   actor is the existing `by` ("" the plan's own host, `you` the
   person, else a session); no identity store. dund's parent withdrawal
   checks through MayChange; `parentOf` is dund's one parent lookup. An
   engine changes only its own plan (its file, its socket, dund's
   controls), so it has no check. Deletes: product.md's "propose to the
   owner" rule (taken out with the Model on 2026-12-28); the edit paths
   that skipped a check: the gateway's living preamble edit
   (`h.store.Update`), and plansvc's direct `Store.Update` in Import,
   ApplyText (twice), the reopen record and the verbs' edit; dund's own
   `spawnedBy == from` test in parentWithdraw and Your asks' own parent
   walk.
4. **Owner first** (landed 2026-12-28; docs/asks.md "Owner first"). A
   plan owner a session spawned asks as any session: its `dunctl ask`,
   `dunctl propose` and plan file `ask:` are records in the one ask store
   (`plansvc.Asks`), with `To` its spawner from the registry. The
   spawner's notice names the id; only `To` answers it (`dunctl answer`,
   or a message naming `ask:<id>`), the first answer wins, or forwards it,
   which changes `To`. Only the person approves an irreversible act. A
   hop is passed over when forgotten, paused or its engine failed to
   start; a slow one keeps the ask, listed as waiting on it. The engine
   reads the record to close a step (`plansvc.CloseRule`). A sub-agent's
   ask and propose go to its parent as a notice. Still to the person: a
   person-spawned owner's, an ask step's owner's (the delegation was the
   forward; Carl agreed). Deletes: `By` and `ByName` from `.owner.json`
   (read in an old file, never written), the prompt's "Spawned by",
   `errChildPropose` (a sub-agent's propose now goes to its parent),
   `PlanOwnerOf`, the engine's `AskOwner.Parent` (the gateway fills it
   from `SpawnedBy`). Rebuilt once: the first build was a notice and prose
   paragraphs, its state in five places (decisions.md "Owner first: an
   ask to a session is a record").
5. **One message verb** (landed 2026-12-28; docs/sessions.md "Messages").
   `dunctl msg <address> "<words>"` from any agent, a sub-agent's too, goes
   to dund's `PeerSend`: the address is resolved as `resolveSession`
   resolves a scheduled message's target (an id, a name, increment 2's
   grammar, a sub-agent's `<session>.<n>`), and delivered the scheduler's
   way (`session.send`: an engine not running is started, a plan owner
   waiting for a slot gets it with its slot; a sub-agent's goes on its
   parent's engine). The receiver reads `<who> says: …` and `Reply: dunctl
   msg <sender's address>`; a word to the sender's own parent always may
   wake it. Folded into it: `agent tell` (to a child, and `--parent`), a
   plan owner's `plan_report`, and `dun msg` from a shell (`MsgSend`'s own
   lookup). Stays apart: asks (records, increment 4), dun's own notices (a
   plan's change, an owner's budget), the person's words to a sub-agent's
   chat (`_dun/agent/tell`, `AgentTell`). Without dund no message goes:
   there is no one to resolve an address (a standalone engine's sub-agents
   until increment 6). Deletes: the `agent.tell` verb and handler,
   `tellParent`, the engine's `peerNotice`, `plansvc.Report`, PeerSend's
   and MsgSend's own live-session lookups and their "not loaded" refusal.
6. **One agent kind.** Every sub-agent is a spawned session with grants
   (tools a subset, sandbox no looser). An up-front architecture review
   (2026-12-28) split it into steps 6.0 to 6g ("Increment 6, in steps",
   below). Deletes, by 6g: the in-process sub-agent path.
7. **The gateway's plan host under dund's plansvc.** Deletes: acpgw
   tasks.go and plans.go, `pag` ids, the gateway's tasks/ store (~2.1k
   LOC).

## Increment 6, in steps

The review: the coupled surface is about 5.7k non-test lines. Expected
+1.5-3k, then -4-5k. Each step is a working system; upgrade, handoff and
rollback proven at each. Estimates are non-test lines.

- **6.0 the plan** (this note, 2026-12-28). The graph's 6a-6g nodes, the
  parent-check inventory (docs/notes/inc6-ischild.md: 142 sites, 21 grant,
  34 has-a-spawner, 87 delete), the per-child MCP measurement. Docs only.
- **6a one parent field** (landed 2026-12-28). SpawnedBy is the one parent
  link, on every row: a plan owner's from dund's registry, a hosted
  sub-agent's set by dund from the session whose engine hosts it
  (`session.spawner`). parentOf reads it only. The id's shape is read in
  one function, `proto.ParseChildSession` (the desk: `address.ts subOf`):
  the hosted path's routing and transcript file, and a row from an older
  build with no SpawnedBy for a sub-agent (`proto.LoadChildRow`, on
  SessionSummary's decode and the gateway's read of `dun sessions
  --json`; hostmodel's `parentOf`; the desk's `model/chain.ts
  chatParent`). `agent` (the number) is the only mark of an in-process
  child: its engine is its parent's (Background, `dun sessions`' count,
  the title), until 6g. The hierarchy owner: `dunctl q <session>`
  prints the chain up to the root and the person as its header, and
  `?depth=N|all` reaches its descendants (dund's `sessionTree`); the
  desk's title bar shows the chain as links and a children count
  (UpLink). Deleted: SessionSummary.Parent, ModelSession.Parent,
  sesslist Row.Parent, the gateway's loggedSession.Parent and
  `childOf`, harness `ParseChildID` and `ChildSessionID` (proto's are
  the one pair), hostmodel's `childParent`, parentOf's shape branch, the
  desk's `subParent`, `Logged.parent`, the agent/stream split (one tree
  kind, `agent`), and the depth-2 id walks (subwork, waitqueue).
  Rollback: the wire's `parent` (SessionSummary, sesslist Row) and
  `spawned` (Chat) stay written through v0.27.x, read by nothing in this
  build: an older dun-acp, `dun sessions`, TUI and desk read them. An
  older dund's rows load through LoadChildRow. Left for increment 7: the
  gateway's `logHeader.SpawnedBy`/`StartedBy` (a stream's starter, the
  desk's `upOf` fallback). Left for their steps: `agents.max` 4 (done in
  6c), `dun -p` starting dund (6g).
- **6b the grant** (landed 2026-12-28; docs/security.md "Who enforces a
  grant", decisions.md "dund owns grants"). A typed Grant on dund's
  registry record (`internal/grant`): sandbox ref, docker, MCP server ids,
  data policy, outbox, may-spawn. Set as Clamp(the spawner's grant,
  asked): a looser field gets the spawner's, named in the answer. Clamped
  again at every start (`grant.Within`). dund enforces it for spawns,
  mcp_share and SwitchSandbox (and a restart's `--sandbox`): a widening
  from inside a session is refused, the person's goes. The child engine
  reads its limits from dund's flags only (`--mcp-servers`, `--no-spawn`
  new). The record's args keep the confinement in the old flags for one
  release (rollback). One spawn request: PlanSpawnReq gained the asked
  grant, the model, and 6c's fields (unread). Person is dund's word: a
  client outside any session sent `/plan spawn`. 15 of the 21 grant sites
  read it; the 6 in-process ones wait (inc6-ischild.md "6b: which grant
  sites moved"). The 34 has-a-spawner sites are unchanged: a spawned
  owner already runs them with `isChild()` false. Deletes the engine's
  spawnBox and plansvc's InheritedFlags, OwnerArgs, CopyFlag, FlagOf.
  Estimated ~+400-800, -300; landed +797, -157 (below).
- **6c a brief's child spawned** (landed 2026-12-28; docs/sessions.md
  "Sub-agents", "The queue", "Budgets", "The cascade"; decisions.md "A
  brief's child is a spawned session"). `agent run --brief` sends the one
  spawn request (brief, model, provider, effort, skills, rules); dund
  starts a session with an opaque id and SpawnedBy, keeps the start
  settings on its record (`child`) and passes them as flags at each start
  (an older dund resumes it without them). Its turn's end is a settle
  report by PeerSend: `<child> finished: <its last reply>`. One dund
  queue: `plans.running` over all, `agents.max` (now 4) per spawner; a
  brief's child is exempt from the folder lock; starts on events only; a
  waiting row says queued. The budget sums the SpawnedBy subtree at each
  check. The cascade: interrupt does not; prune, archive (CLI and the
  desk's Close…) and dund's forget do, children first, the confirmation
  listing them; a kept child keeps its parent. MCP: shared, tree, agent;
  `session` reads as tree; poly-lsp's workspace instance was keyed by spec
  and tree (poly-lsp-mcp removed since); structure stays per session. Deleted: the brief's in-process
  start (agentRunBrief's; an artifact chat keeps it as artifactRunBrief
  until 6e), spawnStartTimeout and the start timer, queuePoll, the
  queue's poller, Waits.QueuePoll. Not done here, by design: the engine's
  spawn queue and cutAgents stay for the in-process children left (6d,
  6g); "a parent dropping the step stops its child" is a step's (6d).
  Estimated ~+400-800, -150; landed +871, -254 (below).
- **6d a step's child spawned** (landed 2026-12-28; docs/sessions.md
  "Sub-agents", "Plan hand-off and conductor", "One level, and limits";
  decisions.md "A step's child is a spawned session"). `agent run
  --step`, plan go, a loop's firing and the conductor send the one spawn
  request with `step: S#N`; dund checks the step is the spawner's, starts
  the child in its queue with `--step-of S#N`; the owner line is `child
  <id>`. The brief is still the step's section; `S#N` is the reference
  dund and the child's engine read. The child's engine counts its run
  (stepTrack) and puts it on its turn's end (`Done.Step`); dund's settle
  report carries it (`PeerMsg.Step`, `proto.StepReport`). The parent
  checks done when first (a failure sends the child back by message, at
  most twice), records the stats from the report, crosses its writes with
  the other running steps' `files:` (the other child gets `re-read <file>:
  step <N> wrote it` by the one message verb; a deviation for both), and
  joins under conduct. dund stops a step's child when its step leaves it,
  read from the spawner's plan event (`stepChildSync`). The conductor
  reads the plan and the reports; it watches no tool call (moved, not
  frozen). Lost: the live mid-run figures (a running child's reread
  count, cost and rounds), the idle-open monitor (`agents.idle_open`),
  the step child's quiet reminder at its parent, `--step` without dund
  (6g). Deleted: agentStart, childDone, the step's in-process start, the
  engine's waiting queue (spawnDrain, startQueued, spawnQueuedFor,
  unqueueStep, queuedSpawns, startingFor, cancelSpawnStart), the idle-open
  monitor, the child's own pre-report check, PlanResult's live measures,
  subAgent's step, budget and sentBack, Config.Step and SpawnEffort,
  Waits.IdleOpen, ArtifactChat.Queued. Left in-process: artifact chats and
  discussions (6e); spawnQ now counts only their starts, and refuses one
  past agents.max. Estimated ~+200-500, -400; landed (below).
- **6e discussions and artifact chats spawned** (landed 2026-12-29;
  docs/sessions.md "Discussions and artifact chats"; decisions.md
  "Discussions and artifact chats are spawned sessions"). dund's subject
  map (dund subject.go): one open child per (spawner, key), found or
  spawned under one lock; `find` looks up only; `--subject
  <spawner>#<key>` at each start. The one spawn request carries `subject`,
  `say` and `find`. A discussion's brief is its system prompt
  (`--brief-file`), the person's say its first message. Turn order: the
  discussion's session owns its transcript, and its turns are the
  person's and its own; the spawner's engine owns the item and makes
  each change to it (peer op `subject_edit`, control `subject-edit`).
  Its end: `subject_end` with the end message; the reply is its one
  report, then dund stops its engine. Caps: a discussion is in no queue
  and counts against `agents.discussions` (4), not agents.max; a fifth is
  refused. An artifact chat is a brief's child with a subject, in the
  queue, refused at agents.max (6d's choice). Deleted: artifactRunBrief,
  artifactStartBrief, spawnAgentFor and childConfig, restoreAgents,
  resumeAgent, restoredAgentsNote, the engine's spawn queue (spawnQ,
  spawnGated, the start's slot, phases and log line, held children),
  stepSpawn, the in-process isolation builder (newIsolation,
  dirWorktree), subAgent's discussion fields, YoursClosed and the
  `yours-closed` control's handling, dund's cutAgents (record, upgrade
  continue, wake), and the 6 waiting grant sites (inc6-ischild.md "6e").
  No child runs in its parent's engine: nothing makes a subAgent. Its
  type and readers (agent ls, the views, childhost.go, hosted.go) stay,
  dead with h.agents empty, for 6f and 6g. Estimated ~+200-400, -250;
  landed (below).
- **6f views** (landed 2026-12-29; docs/sessions.md "Sub-agents are
  sessions"; decisions.md "6f: a child is a row plus attach"). A child is
  a dund session row (SpawnedBy) plus attach in the TUI, desk and ACP.
  `agent ls`, `session show`, `session parent` and /who read dund's rows
  (proto.PeerSession.SpawnedBy); `dunctl sessions` lists roots only. The
  root's whole-system summary is `dunctl q <root>?depth=all`: per session
  its run (queued, busy, asking, idle, done, stopped), its work (step,
  subject, brief), its open asks, its spend and its last report's first
  line (proto.SessionFacts, dund sessionFacts). Deleted: subAgent and its
  state machine, the agents event's child list and the engine's
  OnAgents/OnAgentEntry/OnAgentJobs, `_dun/agent`, internal/acp
  childview.go, the desk's ChildTile and child.ts, AgentWatch, the TUI's
  agent scope and agent rows, cmd/dun childhost.go, ChildHost and
  ChildSpend, dund's hosting (hosted.go: the in-process child's
  registry rows, its sends, its events), `agent stop --child`'s stop,
  Stop all's agents. dund keeps two legacy reads (legacychild.go): an
  `S.n` transcript opens read-only, and an older engine's Agents event's
  busy list still holds an upgrade or move until its children end. The
  wire fields (Agents, AgentEntry, AgentJobs, AgentInfo,
  Ready.HostsAgents, JobInfo.Step) stay for a rollback, unread and
  unwritten. StopAllResult (now proto's) has a new use for Agents: the
  sessions dund's StopTree stopped (decisions.md "Stop all reaches the
  spawned tree"). Estimated ~+150-300, -900; landed
  (below).
- **6g delete the in-process path** (landed 2026-12-29; decisions.md "6g:
  the in-process path deleted; the rollback window kept"). Deleted:
  isChild(), Config.Parent, Config.AgentID and their sites
  (inc6-ischild.md "6g"); `agents.notice_chars` (`/limits notice`) with
  foldChildNotices and the held reports of a cleared conversation;
  `agents.heartbeat`; Config.Persist; `dun ps`'s sub-agent trees
  (ProcSession.agents, ProcAgent); the child prompt (systemChild,
  `child-prompt.md`, `DUN_CHILD_PROMPT`); Nudge's `agent`. A config.json naming a deleted knob
  loads; `dun nudges` lists it as unknown. Wire fields deleted where the
  deletion changes no bytes (written by nothing since 6f, read by nothing
  here): SessionSummary `parent`, Ready `hosts_agents`, the
  `agent_history` and `agent_entry` events, Nudge `agent`. The rest stay (below,
  "6g-deferred"). Not built: `dun -p` starting dund (below, "dun -p and
  dund: proposed"). Estimated ~+50, -1.2k; landed (below).

**6g-deferred: the rollback window.** v0.26.x is cut (v0.26.0-rc.2); the
next release is v0.27.0. Each field below is marked in the code with the
release after which it goes: v0.27.x.

| field | written by | read by (the older one) |
|---|---|---|
| sesslist Row `parent` (`dun sessions --json`) | this build, on an `S.n` row only | dun-acp v0.26.x (dundsessions.go dunSessionRow) |
| proto.Chat `spawned` | hostmodel, every child chat | desk v0.26.x (model/asks.ts rowOf) |
| SessionSummary `agent`, `title`, `agent_state`; LoadChildRow | dund v0.26.x (a hosted child's row) | this build's sesslist and hostmodel beside a v0.26.x dund |
| proto.Agents, AgentInfo, AgentWaitingJob, AgentBusy | engine v0.26.x | this dund: the busy list holds an upgrade or a move (session.go track, legacychild.go) |
| proto.AgentJobs, JobInfo `agent`, `step` | engine v0.26.x | this build's ACP bridge (internal/acp jobs.go) |
| proto.AgentCmd, AgentTold | a v0.26.x client or dund (AgentCmd); this engine (AgentTold, the refusal) | this engine; a v0.26.x TUI |
| the registry's args copy of the confinement (grant.LegacyFlags) | this dund | dund v0.26.x after a downgrade (reads no Grant) |
| dund's `--persist` to the engine | this dund | engine v0.26.x (restarts its in-process children by it) |

The read-only open of an `S.n` transcript (legacychild.go getHosted) has
no end: the transcript is history on disk, not a rollback.

**`dun -p` and dund: proposed, not built** (Carl's decision 2 below).
Today `dun -p` runs its engine in its own process (cmd/dun
headless.go, the engine's loop since A' increment 1) with no PeerLink, so `agent run --brief`, `--step`, conduct and
discuss refuse ("needs dund"). Starting dund is not enough: a spawned
child's spawner must be a dund session. dund keeps its SpawnedBy, its
grant chain and its queue slot, and delivers its settle report to the
spawner's engine by PeerSend over the engine's link. A process outside
dund has no link. Two shapes:

- **A. `dun -p` is a dund client**, as the TUI and `dun mcp`'s dun_start
  are. Start dund with the one starter (dundcli.Dial: the TUI's, and
  `dund wake --start`'s, which dun-acp runs); create the session with the
  engine flags; send the task; follow its events; print the reply on
  stdout and the work on stderr; end when the session is idle and no
  descendant runs (dunctl q's facts); stop its engine. dund cannot start:
  today's standalone run, and each spawn refusal names dund's start
  error. Moves: the headless printer, the exit codes (headless_exit.go),
  `--media`, the `--worktree` diff report and `--docker`'s re-run onto
  events. Every test that runs `dun -p` starts a dund (each needs its
  stop by PID). ~+400-700.
- **B. The headless engine links to dund**: a new client command has
  dund adopt a running engine it did not start (its link socket and
  token); the printer stays in-process. A second way an engine joins dund
  (One way per concept: against), and dund's idle stop and persist must
  learn an engine it may not stop. ~+300-500.

Recommend A: "as the TUI does" is Carl's word, and it keeps one way an
engine runs under dund. Risk: `dun -p`'s output and exit codes are a
scripting contract; A changes how they are made. Confidence: medium.
Needs the up-front architecture review (AGENTS.md: a new seam) and
Carl's veto on the output changes before code.

**A': approved (Carl 2026-12-29), in 4 increments.** The review's
finding: `-p` printed by harness callbacks (main.go's `cfg.On*` block
for `-p`, human.go runHuman), and its exit code came from in-process
atomics (headless_exit.go, engine.go). A as written adds a printer that
reads proto events beside it: two printers, two exit derivations. A'
makes the event printer the only one first, then moves its feed.

1. **One event printer, standalone; no behaviour change** (landed
   2026-12-29). `dun -p` runs the engine's loop (runProgrammatic) in its
   own process. The emitter hands each event to the printer
   (headless.go) in place of writing JSON. The printer writes the
   answer on stdout, the work on stderr, reads an ask's answer from
   stdin and sends it back as an answer, and gives the exit code. The
   class travels on the events: `error.end` (`failed`, `endpoint`,
   `cut`) on the error that ended a turn, `exit.end` the run's last
   turn's. A `-p` run halts on a failed turn, as `--non-interactive`
   does. The golden check (TestHeadlessGolden, testdata/headless) was
   recorded on the callback printer and passes unchanged on this one.
   Deleted: the callback printer and runHuman; Config.OnToolCall (a
   tool_result's `ran` carries the call as it ran); lastTurnFailed,
   lastTurnEndpoint, lastTurnCut and engineExit. Differences, none on
   stdout or in an exit code: after `--continue`, `--- done (N tokens)
   ---` counts the session's tokens (the usage event's total), not this
   process's; a closed question given other text is asked again (was:
   the call failed); a second question reads the next stdin line (was:
   the first read could take all of stdin); the `⚙` line's result is the
   tool_result's (with what a wrapper appends, a plan notice); the drain
   runs a continue for news left pending, as `--engine` does; `-p` reads
   file calls' edits and keeps the edits sidecar, as `--engine` does.
2. **dund's side** (landed 2026-12-29; additive, no client uses it
   yet; docs/sessions-and-dund.md "Client-run sessions"). Create carries
   the client's env and dun, from a local peer of dund's uid only; a
   client-owned session ends with its connection (StopTree, its engine,
   out of the list); one tree-settled check and its `tree_settled` event,
   no timer; a Create from inside a session is its spawn; hello's
   `caps: [client_run]`. The one starter is in dundcli (dundcli.Dial),
   waiting on readiness, not a poll. Fixed 2026-12-29: an unread report holds the tree,
   never a slot (the queue's idle rule as before; "The queue as workers").
3. **The feed moves to dund, opt-in** (built 2026-12-29, `DUN_P_DUND=1`;
   docs/sessions-and-dund.md "Client-run sessions"). `dun -p` starts dund
   with the one starter, creates a client-owned session, follows its
   events through mcpserve's follower (`sessionFollow`, shared, not a
   third), and feeds the same printer; it ends at `tree_settled`. The
   golden cases keep their stdout and exit code. The engine asks in the
   turn (`DUN_P_CLIENT`, harness `AsksInTurn`): a main chat's question
   under dund is a plan node, and `-p`'s person answers on stdin. The cut:
   any flag the feed does not carry, and a dund that does not start or
   lacks `client_run`, run standalone.
4. **The default** (done 2026-12-29: `dun -p` goes through a running
   dund, and never starts one; standalone inside a session;
   `DUN_P_DUND=0` runs it standalone, remove after v0.28.x): what A lists moves (`--media`, the `--worktree` diff
   report, `--docker`'s re-run, `--continue`/`--resume`), and the knob
   goes. Carried on dunp-default (2026-12-29): the quiet end (the engine's
   `jobs` says `quiet`; dund's tree check counts quiet jobs as nothing
   left), `--timeout` (the engine's run clock, `runClock`), `--media`,
   `--worktree` and its report, `--docker`, the engine's own flags
   (sessions-and-dund.md "Client-run sessions", the flags table).
   `--continue`/`--resume` stay standalone. The knob stays one release as
   the way back.

**Ids.** New children get opaque ids, as plan owners do; SpawnedBy is the
only parent link. A legacy `S.n` is read by one loader. No registry record
is written for one, so a rollback to an older dund still works.

**MCP.** Instance values: shared, tree, agent. A stored `session` reads as
`tree`. No built-in is workspace-keyed: poly-lsp-mcp, whose fixed
`workspace` instance it was, is removed (2026-12-28). The `structure`
built-in stays per session: it checks that session's plan file.

**Memory.** No FreeOSMemory, no GOGC change. Measured per spawned child
(inc6-ischild.md "MCP per child, measured"): the engine 20.2 MB private,
27.6 MB PSS; `structure` 12.2 MB private, 17.3 MB PSS (the review's ~12 MB
per `session` server). An in-process child costs 2.6 MB PSS. Keying by
tree saves a workspace-keyed server's process, not structure's. After 6c a
brief's child is ~30 MB private, ~44 MB PSS (engine and structure;
inc6-ischild.md "After 6c"). The poly-lsp proxy (15.9 MB private, 26.5 MB
PSS a session) went with poly-lsp-mcp (2026-12-28).

### The queue as workers (proposed, Carl 2026-12-29)

Carl: "The slots are the queue processor, not resource locks." Replaces
the owner slots (plansvc.Queue's held owners, the yield rule, YieldIdle)
and increment 2's "a waking message holds the slot".

1. **Items, not sessions.** dund's queue holds work items: a wake for a
   session (peer message, settle report, step report, plan notice, a
   schedule's firing, the engine's own wake). A worker is a turn: taken
   when dund hands an item to an engine, given back at that turn's end.
2. **Caps per turn:** plans.running over all, agents.max per spawner, one
   turn per folder (worktree and brief children exempt, as today).
3. **Engines outlive workers.** An idle engine stays up with none; dund
   never stops an engine for a worker. The idle reaper stays. A queued
   item starts the engine when none runs.
4. **Exactly once.** The item stays at the queue's head until the engine's
   `turn` event for it (the ack); an engine gone before the ack gets it
   again on the next engine. In the registry, as queued commands are now.
5. **The engine's own turns ask first.** A queued session's engine runs
   under a worker hold (today's upgrade hold, `mayWake`): a job's end, an
   `/until` run, an escalated aside go into the conversation and the
   engine sends `wake_held`; dund queues a wake item and grants it with a
   pass when a worker frees. Exempt: the person's message and answer
   (past the queue, as today), and a turn already running.
6. **tree_settled** is its own check: no turn and no item queued in the
   tree, no report in flight. The queue never reads it.
7. **Stop all / StopTree** drops the tree's items and marks it stopped;
   nothing re-queues it.

**Call sites.** plansvc/queue.go (Queue, decide, Held, Wait, Kick,
Activity.Idle, YieldIdle, NoYieldWait; owners_test.go); dund planslots.go
(planGate, flushQueued, ownerNow, StartOwner, StopOwner, planHeld,
planLoad, Tell, sendNotices, initPlans); session.go (send, write, track's
planPoke, exited, the registry's queued); peer.go deliver; briefchild.go
settleReport; schedule.go deliverScheduled; stoptree.go markStopped;
upgrade.go (the hold, WakeHeld's wake after a restart); clientrun.go
settleIdle; cmd/dun engine.go (mayWake, setWakeHold, holdWakes),
until.go, peers.go (the pass); proto UpgradeHold (a worker hold beside
the upgrade's); docs/sessions.md "The queue", sessions-and-dund.md.

**Size:** over 400 lines (queue rewrite and its tests, the engine's
hold, dund's delivery path). Waits for Carl's go before building.

### Open items from the review

- **dund trusts the engine's PlanSpawnReq.Person.** Fixed in 6b: dund
  counts the person's `/plan spawn` controls from clients outside any
  session; the engine's Person takes one, else the spawner is the asking
  session. Bound in 6c: a concurrent session spawn could take the count.
  dund puts a one-time ticket on the person's command; only the spawn
  carrying it is the person's (docs/security.md).
- **The spawn's sandbox is a snapshot.** Fixed in 6b: the grant is
  clamped again against the spawner's at every start.
- **docs/sessions.md "One level, and limits" contradicts product.md.**
  Fixed in 6b: sessions.md says may-spawn is a grant; "one level" is the
  in-process sub-agent's only.
- **The `workspace` instance is undocumented.** docs/mcp-and-tools.md lists
  shared, session and agent; the code has `workspace` (poly-lsp's). Fixed
  in 6c with the tree value; gone with poly-lsp-mcp (2026-12-28).
- **proto.ChildSession duplicated harness.ChildSessionID.** Fixed in 6a:
  proto's ChildSession builds `<parent>.<n>`, ParseChildSession reads it;
  the harness's pair and the gateway's `childOf` are gone.

### Carl's decisions

Decided 2026-12-28.

1. **The conductor moves to spawned children**, not frozen (6d). Its
   dispatch goes through dund's queue; its join and stats come from the
   child's end report; its overlap warning is a `dunctl msg` from dund to
   the other child. Lost: only the live mid-run reread count.
2. **The standalone engine:** "dun -p starts it if not started". `dun -p`
   starts dund as the TUI does; spawning is refused only when dund cannot
   start (6g). Not built in 6g: it is a new seam; the shapes and a
   recommendation are under "`dun -p` and dund: proposed, not built".
3. **`agents.max` defaults to 4** (6c). Discussions do not count against
   it.
4. **Opaque ids for new children:** "Sure opaque IDs are ok, but we do
   need a way to lookup hierarchy." The lookup is SpawnedBy's (6a):
   `dunctl q <session>` prints the chain up to the root and the person,
   `?depth=N|all` the descendants; the desk's title bar shows the chain
   and a children count. A legacy `S.n` child answers the same, through
   the one loader.

## Ledger

Today counts what this model touches. The proposal as first written
(the review): +3-5k LOC, +6 concepts, +3 stores, +3 id schemes,
nothing deleted. LOC are non-test lines; after today, estimates.

| after | agent kinds | stores | id schemes | LOC |
|---|---|---|---|---|
| today | 2 (in-process sub-agent; session) | 4 (session plan files; your-asks.json; gateway tasks/; `.owner.json` spawner) | 5 (session address; `<plan>#<step>`; step id; `ya`; `pag`) | — |
| 1 (landed) | 2 | 4 | 5 | -5 (desk; +2 comment lines in proto) |
| 2 (landed) | 2 | 4 | 4 (one address: session, step, ask) | +880, -207 (Go +654 -172, desk +226 -35; the estimate, ~+150 -100, left out `dunctl q`, ~+370 with its peer op, and the desk's parser mirror and links, ~+225) |
| 3 (landed) | 2 | 4 | 4 | +180, -28 (Go; with comments: onedot.go +86, the ApplyText refusal +30, the gateway parent +6; the estimate, ~+100, left out naming each refused step and the comments) |
| 4 (landed) | 2 | 3 (`.owner.json` keeps no spawner; asks to a session are `plansvc.Asks` records, no new store) | 4 (`ask:pa7` names them) | +1093, -160 Go and +48, -11 desk, against origin/dev (dund askup.go +219: address, notice, answer, forward, pass-over; harness parentfirst.go +147: the sub-agent's path, `dunctl answer`, the close's record read; plansvc parentfirst.go +126: the notice words). The estimate, ~+150 -50, left out a session's answer path, the pass-over events, the close's record read, the sub-agent's propose and the comments |
| 5 (landed) | 2 | 3 | 4 | +448, -289 Go, against origin/dev (harness msg.go +182: the verb, the words both ways, a sub-agent's delivery; dund peer.go +64 -79, mailbox.go +7 -37: one deliver; ctl.go -30, discuss.go -33: agent tell and tellParent). The estimate, ~+50 -100, left out the sub-agent's hop on its parent's engine (childhost, inputstream), the refusals naming what an address names, the TUI reading the new words, and the comments |
| 6.0 (docs) | 2 | 3 | 4 | 0 |
| 6a (landed) | 2 | 3 | 4 | +467, -254 non-test against the merge base (Go +356 -184, desk +111 -70). The estimate, ~+50 -200, left out the hierarchy lookup Carl added (plansvc query.go +66: chain and children, depth=all; dund sessionTree +37; desk chain.ts and UpLink +40), the rollback fields and the row loader (proto ~+45), and the comments; the deletes were smaller where a reader of Parent needed the in-process mark (`agent`) instead |
| 6b (landed) | 2 | 3 (the grant is a field of the registry record) | 4 | +797, -157 Go, against origin/dev (internal/grant +290: the type, Clamp, Within, the flags both ways; dund grants.go +218: grantOf up the spawner chain, the Person count, the share and widen refusals; planowners.go +63 -15; harness grant.go +51 and 14 sites; plansvc -54, planspawn.go -40). The estimate, ~+400-800 -300, counted the in-process grant sites as deleted here; they wait for 6c to 6g |
| 6c (landed) | 2 | 3 | 4 (a brief's child an opaque id; in-process children still `S.n` until 6d, 6e) | +871, -254 non-test against 6b's ticket commit (Go +831 -250, desk +40 -4; dund briefchild.go +237: the start settings, the settle report, the tree walks, the subtree budget; plansvc queue.go +96 -23: the per-spawner cap and its words; harness agentlimits.go +31 -114: the timers and the poller out; agents.go +93 -31: the spawn request; cmd/dun sessionsact.go +60 and acpgw archive.go +47: the cascade). The estimate, ~+400-800 -150, left out the cascade in the CLI and the gateway, and the deletes were smaller: the engine's queue stays for `--step` until 6d |
| 6d (landed) | 2 | 3 | 4 (a step's child an opaque id; in-process children still `S.n` until 6e) | +1139, -1266 Go non-test against 6c's commit (harness stepchild.go +618: the start, the stop, the report's join, the cross-write; dund briefchild.go +109 -5: `--step-of`, the step report, the stop on a plan event; proto +49 -6; harness conduct.go -281, agents.go -224, agentlimits.go -218, subagent.go -149, childmon.go -120: the in-process step start, the engine's queue, the idle-open monitor). The estimate, ~+200-500 -400, left out the stats the report carries and the parent's check before the join, which moved from the child; the deletes were larger: the queue and the in-process step start went whole |
| 6e (landed) | 2 (nothing starts an in-process one) | 3 | 4 (no code path mints `S.n`; a legacy row is read by the one loader) | +1183, -2310 Go non-test against 21fe5bfd (dund subject.go +289: the subject map, the edit round trip, the end; harness subject.go +216: the spawner's side; harness subagent.go +8 -885, agentlimits.go +8 -365, subisolation.go +1 -247, discuss.go +94 -190: the in-process start, the engine's queue, the isolation builder); desk +28 -22 (the discussion's session id). The estimate, ~+200-400 -250, left out the item's edits, which moved from the discussion's engine to its spawner's through dund, and the deletes were larger: the in-process start went whole, with what only it used |
| 6f (landed) | 1 (a child is a session row; an older engine's in-process child is read, never run) | 3 | 4 | +637, -4787 non-test against 80780a0b (Go +605 -4495, desk +32 -292; harness subagent.go +13 -1137, childid.go -153, plan.go +14 -167, sessionctl.go +93 -78: the rows; tui activity.go +45 -503; cmd/dun childhost.go -336; dund hosted.go -275, legacychild.go +97: the two legacy reads; acp childview.go -204; plansvc query.go +26, dund planneeds.go +66: the summary). The estimate, ~+150-300 -900, left the subAgent type and its readers to 6g; the brief moved them here |
| 6g (landed) | 1 (no code reads an in-process child but the legacy reads) | 3 | 4 (`S.n` read only, never minted) | +473, -1266 Go non-test against 14372ed5 (harness harness.go +73 -175, planfile.go +53 -125: the multi-writer check, ctl.go +29 -51, queue.go +3 -69 and clearwork.go -63: the fold and held reports; procps.go +4 -63: dun ps's trees; about 105 of the + are `h.root()` become `h`). The estimate, ~+50 -1.2k, held. `dun -p` starting dund is not in it (proposed above) |
| increment 6, 6a-6g | 2 → 1 | 3 → 3 | 4 → 4 | +6247, -10445 non-test (Go and desk), the steps and their fixes summed (bf3fd386 to this, without 21fe5bfd poly-lsp-mcp and 9dc1badd CI); net -4198. Against ed9015d8 at once, less those two: +5811, -10009, the same net (code a step added and a later one deleted counts once). The estimate: +1.5-3k, -4.5k; the adds ran higher (the grant, the settle report, the subject map, the hierarchy lookup, the rollback reads), the net is near it |
| 7 | 1 | 2 | 3 (no `pag`) | ~+300, -2.1k |

Net, estimated: increment 6 about +1.5-3k, -4.5k; with 7, about -4k LOC
from here: one agent kind, two stores, one address grammar. Landed,
increment 6: net -4.2k non-test lines; agent kinds 2 → 1, stores 3,
id schemes 4 (concepts before increment 6: 2, 3, 4; after: 1, 3, 4).

## Open questions for Carl

1. **A new request in a running coordinator: a new ask or a sub-ask?**
   Recommend: a new ask, unless it replies to that coordinator's own
   question (then it is that ask's). Pro: the flat list stays the
   person's words. Con: related requests start apart; a later shared
   node joins them. Confidence: medium.
2. **Can an owner answer a child's non-irreversible asks?** Recommend:
   yes, recorded with who answered. Pro: the person sees less. Risk: an
   owner guesses wrong; the record makes it reviewable. Confidence:
   high.
3. **Handover of an ask between coordinators?** Recommend: yes,
   person-approved; the ask, its steps and their agents move together.
   Con: a shared node stays with its owner, so the handed ask waits on
   the old coordinator's node. Confidence: medium.
4. **Cancel an ask that has shared nodes?** Recommend: the shared nodes
   stay while another ask needs them; the cancelled ask leaves them;
   their waiters are told. Confidence: high.
5. Decided (2026-12-28): the one-dot rule replaces product.md
   "Ownership"'s "the parent proposes the change to the owner".
