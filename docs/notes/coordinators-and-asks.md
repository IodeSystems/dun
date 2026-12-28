---
question: What is an agent, a coordinator, an ask and a plan, who may change what, and what reaches the person?
source: Carl 2026-12-28, in conversation with the coordinator; today's facts read at dev@f711ca47. A proposal for Carl to mark up. Graph: docs/graphs/coordinators-and-asks.yaml.
---

# Coordinators and asks (proposal, 2026-12-28)

Status: proposal. On Carl's approval this replaces docs/product.md
"Model" (#model). product.md is not edited until then.

Flows: F2 (make an ask), F3 (come back), F7 (follow a sub-agent),
F10 (many at once), F12 (done). Principles: tenet 1 (oversee, don't
do), tenet 7 (every conversation in its place), "Approvals are the
person's" (AGENTS.md).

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

## The model (proposed)

**Agent.** One kind.

- A session is an agent the person owns.
- An agent launched by an agent is owned by the launcher.
- The owner grants the child's tools: a subset of its own.
- The owner grants the child's sandbox: no looser than its own.
- The child's asks and proposals go to its owner first. The owner
  answers, refuses, sends back to revise, or forwards them up.
- The owner can stop or steer the child, and change the child's nodes
  (one dot).
- The person outranks any owner: they can open and message any agent.
  Its owner is told.

**Coordinator.** A root session. Several may run at once.

**Ask.** What the person asked.

- The root of all plans is a flat list of asks: every coordinator's.
- Each ask belongs to the root session it was made in.
- Every coordinator reads all asks. It changes only its own.

**Plan.** A DAG growing from asks.

- Nodes are steps and sub-asks.
- A node has one owner: the agent that made it.
- Disjoint asks may share a node. The node's owner changes it; another
  ask's coordinator messages the owner, or asks up the owner's parent
  chain to the common owner (the person, across coordinators).
- Any node may wait on a shared node, or on any node anywhere (block
  yourself). No grant.
- A shared node's questions go to its owner. The owner cannot answer
  for another ask. The question names every ask it affects.

**Done.** Per ask: its nodes are done and the person has checked it.
The check is a node too.

**Approvals of irreversible acts are the person's.** An owner may
refuse, revise or forward one; never approve it (AGENTS.md "Approvals
are the person's").

**Folder.** Where an agent runs: its cwd; that folder's rules files
apply to it. Not the plan's key.

**What reaches the person.**

- what owners forward;
- the questions of their own root asks (a coordinator's);
- every approval of an irreversible act.

## Storage and query (Carl 2026-12-28, approved)

Carl: "Perhaps we have a fragmented index structure with a query lang?
plan.md#root?depth=2&filter=..." then "Yep, and: &depsDepth=2".

**Address.** `kind:id[#path][?query]`.

- One form in chat, the desk, dunctl and agent replies.
- `.md` is a rendering, not the address.
- Kinds: `ask`, `node`, `asks` (the list).
- Ids are stable (`n41`). A `#2.1` path is an alias: accepted in
  queries, never stored.

**Query params.**

- `depth=N|all`: containment (children).
- `depsDepth=N|all`: dependency edges (what the selection waits on),
  followed from every node in the selection.
- `dir=out|in`: the direction for deps. Default `out`; `in` is what
  waits on it.
- `filter=`: named fields: `state` (open, done, waiting, needs-me),
  `owner`, `coord`. `,` means AND.
- No expression language until a case needs one.

Examples:

- `ask:ya3?depth=2&depsDepth=2`
- `node:n41?depsDepth=all&dir=in`
- `asks?coord=S1&filter=needs-me`

**Storage.**

- One file per ask and per node: `asks/<id>.json`, `nodes/<id>.json`.
  A node's file has its text, owner, state, needs and children ids.
- A write changes one file, under its owner.
- A derived index (reverse edges, per coordinator, per state) is
  rebuilt from the files, never edited.
- A query loads only the files it touches.

**Projectional editing.**

- The desk and Markdown renderings are views of a query result.
- Ids ride in the rendering: hidden anchors in Markdown, attributes in
  the desk. An edit maps back to its node after a reorder.
- Each edit becomes an op on its node, checked by the one-dot rule.
- An agent's edit to a node it does not own becomes a message to that
  node's owner.

**Surface.** `dunctl q '<address>'`, public for agents from increment 1.

**Replaces** today's `<plan>#<step>` needs, and settles the earlier
link-notation question (`ask:pa67` and the like).

## Today (dev@f711ca47)

- **A sub-agent runs in its parent's engine**, a second `Harness`
  (`spawnAgentFor`, internal/harness/subagent.go). Under dund it is
  hosted as session `S.n` (`childConfig` wires it; `ChildSessionID`):
  its own id, log and list row, no engine of its own. It cannot launch
  sub-agents (docs/sessions.md "Sub-agents are sessions").
- **A plan owner** (`delegate: spawn`) is a dund session of its own,
  started by dund (`spawnOwner`, internal/dund/planowners.go), its
  spawner recorded (`SpawnedBy`).
- **A plan belongs to a session**: `<id>.plan.json` beside its
  transcript (plansvc `DirStore`). dund reads every session's plan
  (`dundPlans.PlansOf`).
- **Needs across plans exist**: a step may need `<plan>#<step>`; dund
  resolves it (`planRefs`) and tells the engine when that step moves.
  It reaches any plan of the same person's sessions (`PlansOf`), so a
  step already waits on another coordinator's step. A need on an ask
  does not exist.
- **Your asks are in dund** (internal/yourasks `Store`): each item
  records its session and chain (`Who`). The desk lists every session's.
- **The ask is the session** (product.md Model: "A chat's root is a
  session: one ask"; "Main agent: one per ask"). The context is the
  folder the ask started in.
- **A sub-agent's `dunctl ask` goes to its parent** ("root: the user; a
  child: its parent", docs/sessions.md). Its `propose` is refused
  (`errChildPropose`): the parent proposes from the child's report. Its
  tool approvals are asked in its own session, to the person.
- **A plan owner's proposals and asks reach the person directly**: it
  is a root to dund (`propose` → `AskPerson`).
- **A parent edits a child's started node directly** (product.md "What
  exists": "the child is only told"). product.md "Ownership"
  (2026-12-24) says the parent proposes the change to the owner instead;
  the one-dot rule sides with the code: the parent may change it.
- **Messages**: dunctl's one message verb is `agent tell`, to the
  agent's own children; a child reaches its parent by `dunctl ask`. No
  verb sends to any other agent.
- **MCP servers with the same resolved spec are shared** through dund's
  gateway (`mcpShare`, internal/dund/mcpgw.go; docs/mcp-and-tools.md
  "One connection per server"). A sub-agent as a session costs no extra
  MCP connections.
- **One engine is about 30-34 MB RSS** (ps on this box, 2026-12-28: an
  idle engine 29,956 KiB). A sub-agent with an engine of its own costs
  that each.

## The gap

| concept | today | proposed | what must change |
|---|---|---|---|
| agent | two kinds: an in-process sub-agent (no engine, no sub-agents) and a session (root or plan owner) | one kind; owner grants tools and sandbox | owner: the launcher, recorded on the agent. store: dund's session record gets owner, granted tools, sandbox. route: launch through one path for both |
| ask | a root session is one ask | a root session has many asks; each ask belongs to one root session | store: an ask list in dund (Your asks grows into it), each ask with its root session. route: a new request in a coordinator makes an ask |
| plan | one per session, keyed by session id | a DAG from asks; a node names the asks it serves | store: one file per ask and node, a derived index (Storage and query). Session-keyed plan files stay beside them until nothing reads them |
| shared node | none; cross-plan needs only | one node in several asks' DAGs, one owner | store: the node's asks list. route: its questions to its owner, naming every ask |
| read | dund lists every session's plans and asks | open, every coordinator | none (exists) |
| block yourself | `<plan>#<step>` needs on any of the person's plans; waiters told when the step moves | a need on any node or ask, any coordinator | route: a need by address (`ask:`, `node:`), replacing `<plan>#<step>`; a cancelled node tells its waiters as a move does |
| message | parent↔child only | any agent to any agent | route: a dund op to deliver a message by address (`proto.ParseAddress`); the receiver's owner told when the person sends |
| change | parent edits child nodes; others refused by plan edit rules | self and direct children only | owner check in dund on every plan edit: the editor is the node's owner or its owner's parent, else refused with "message the owner" |
| child asks, proposals | in-process: ask to parent, propose refused. Plan owner: straight to the person | every child's to its owner first | route: a plan owner's `propose` and `ask` go to its spawner; the owner answers, refuses, revises or forwards |
| irreversible approval | the person's | the person's; an owner never approves | route: a forwarded proposal keeps its kind; dund refuses an owner's approve |
| done | per session's plan, then the person's check | per ask: its nodes and the person's check node | store: the check as a node of the ask |
| folder | the ask's context and key | where an agent runs; not a key | desk: group by ask, the folder on the row |

## Increments (new beside old)

Each ends with a working system; upgrade, handoff and rollback proven at
each (AGENTS.md "Working system at every step").

0. This note and its graph. On approval, product.md Model replaced.
1. Asks as a list beside session-keyed plans: Your asks items gain
   their root session as owner; asks and nodes are written one file
   each (`asks/<id>.json`, `nodes/<id>.json`) beside the plan files,
   with the derived index; `dunctl q '<address>'` reads them. Nothing
   else reads the new files yet.
2. The change rule: dund checks the owner on every op. Needs by
   address (`ask:`, `node:`) beside `<plan>#<step>`; a cancelled node
   tells its waiters.
3. Messages by address, anywhere in the tree.
4. Owner first: a plan owner's asks and proposals go to its spawner.
5. One agent kind: grants of tools and sandbox recorded and applied
   for both launch paths.
6. Handover and cancel with shared nodes, after the open questions.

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
   person-approved; the ask, its nodes and their agents move together.
   Con: a shared node stays with its owner, so the handed ask waits on
   the old coordinator's node. Confidence: medium.
4. **Cancel an ask that has shared nodes?** Recommend: the shared nodes
   stay while another ask needs them; the cancelled ask leaves their
   asks list; their waiters are told. Confidence: high.
5. **product.md "Ownership" (2026-12-24) said a parent proposes a change
   to a started node to its owner.** The one-dot rule lets the parent
   change it; the child is told. Recommend: take the one-dot rule, edit
   product.md with the Model. Decided unless vetoed.
