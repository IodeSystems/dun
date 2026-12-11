# The task plan

**Historical** (2026-12-09): this is the legacy profile's plan, its tools
(plan_add and the rest), plan mode and a child given a node. The legacy
profile is removed (decisions.md, "Legacy profile removed" and "The legacy
profile is removed"); dun's plan is a Markdown file and `dunctl plan`
(sessions.md, plan-format.md). The graph store and the `agent:N` owners below
are still read, for old sessions.

USER 2026-11-02: a plan system, a DAG of tasks a person can review, so agents are
more directed while talking with the user, and the main agent can delegate subgraphs
to sub-agents. A dun-internal tool group, not a separate server.

The journal (`/journal`) records what happened. The plan is
what is meant to happen, and the model keeps it. They stay separate.

## Layers

| Layer | Where | Holds |
|---|---|---|
| Graph | agentkit `taskgraph` | Nodes, `needs`, cycle check, ready set, status rules, subgraph ownership. Stdlib only, no `Harness` |
| Tools | agentkit `taskgraph` | The four plan tools' definitions and dispatch, over a `Store` interface |
| Host | root `dun` | The store (`planMemStore`), the turn line, the tool group, routing changes, delegation |
| Screen | `internal/tui` | `/plan` |

The graph started here (098c15b) and moved to agentkit in v0.22.0 (Carl, 2026-11-03),
as an optional sibling like `files` and `loopdetector`. It imports stdlib and
agentkit's `llm` only, and knows nothing of dun: no plan mode, no approval, no
sub-agent numbering. agentkit ships no store; the host provides one (one per plan,
shared by every session that works it). Delegation and scheduling stay in the host.

**Telling owners.** Every write the host makes goes through `taskgraph.Apply`, which
returns the changes and, for each, the owners to tell (never the actor). The tool
does the same through `WithOnChange`. `planTell` routes them: owner "" is the main
agent, told by an aside. The person is actor `user`, so their edit reaches every
owner it touches; the model's own change reaches no one. Until delegation gives a
subtree another owner, "" is the only one; delegation adds the delegator, which the
graph does not record.

## A node

```
id, title, details, status, needs[], owner, done_when, replaces, why, account
```

- `status`: `todo`, `doing`, `done`, `blocked`, `dropped`. The changes allowed are a
  table (`transitions` in `graph.go`), not checks in callers.
- `needs`: ids this node waits on. Adding a cycle is refused. A node is READY when it
  is `todo` and everything it needs is `done`. `dropped` does NOT release a dependent
  (aw4 learned this): it stays waiting, the reason shows on it, and the action is to
  replace the edge. A dependent starting without its prerequisite is worse than one
  waiting.
- Waiting is computed from the edges and never stored. `blocked` is stored and means
  only that someone said "stuck", with a reason (`block`). A node cannot go stale
  when a dependency moves.
- ONE function answers "can this start" (`Graph.CanStart`): the ready set, the tool,
  the screen and the turn's line all read it. aw4's two readings disagreed.
- `done_when`: what done means, set when the node is made (required). `done` takes an
  account of how it was met; without one it is refused. This is what keeps an agent
  directed.
- `drop` keeps the node (with its reason). `replaces` (optional id, of a dropped node)
  lets a new node stand in for it; the dependents are re-pointed by an `update` that
  changes their `needs`.
- `details`: free text, what the node is for and what the next reader needs. Only
  `show <id>` prints it; the whole-plan `show` lists title, status and done_when.
  agentkit v0.27.0 replaced `goal`, `notes` and `files` with it. A sidecar written
  before that is read with details = goal, a blank line, notes (an empty part is
  skipped); files are dropped (`planFileData.UnmarshalJSON`).
- `owner`: an opaque string the graph round-trips and `Ready` filters on. "" is the
  session's main agent. Who may change a node is a hook the host gives the tool
  (`WithMayChange`), not a rule of the graph. `Subtree(id)` is the node and all that
  needs it; `Assign` gives a subtree to an owner.

## The tool

Four tools in a built-in group `plan` (`dun:plan`): `plan_add` (title and done_when
required), `plan_update` (id; also sets `status` to `todo` or `doing`: begin a node, or
take back a block), `plan_close` (id and `outcome` done, block or drop; `account` for
done, `reason` for block and drop) and `plan_show` (no id: the whole plan, ending with
the actor's ready line; with an id: the node). `delegate` comes later.
The package's entry is `New(store, actor, opts...)` returning `*Tools` (`Defs`,
`Dispatch`, `Wrap`, `Has`). The host adds its own sentences to the descriptions
(`WithNote`, which applies to `plan_add` and `plan_show`): plan mode is the host's to
explain. Every refusal starts "ERROR: plan: "; a success never starts with ERROR.

Every result is short: the node touched and what is ready now.

## Storage

`<session>.plan.json`, beside the session, written atomically, so a plan survives
folds and resume. A session with no file (an in-memory session) keeps it in memory.

## The person

`/plan` opens a screen with the graph as a tree, in three views (`v` cycles them,
per open screen, not saved). **outline** (default) puts each goal at the root and what
it needs under it (the edges reversed for display: roots are the nodes nothing needs).
**order** is the graph's own tree (`Graph.Tree`): a node hangs under each node it needs.
**flat** is one row per node, live first. A node reached twice shows again, marked
"again" (outline and order). Finished trees fold into one row in every view; `c` on that
row sends `/plan clear`. The views are client-side: `PlanNode` carries `needs`, and `depth`
and `repeat` stay the graph's order view for other clients. From it a person can approve the plan, edit
a node's title or details, or drop a node. Re-ordering is not built: order is the edges,
and the screen does not edit them (not built). `e`, `m` and `d` fill the composer with
`/plan edit|drop …` to finish, so a drop is typed, not a keystroke; sending the line,
or esc, brings the screen back on the same node (or its row, when the node folded
away), so several drops are `d`, enter each. What the person
changes reaches the model as a note: an approval as a notification that wakes it,
the rest as asides that ride its next turn. The engine sends the graph as a `plan`
event (control `plan` `view`, then again on every change by anyone); the screen
never works out what can start.

**Summary.** `s` on the screen, or `/plan summary` from any client, asks the
session's model in one side call for where the work stands: `## Done`, `## Doing`,
`## Next`, from the plan and the recent session (bounded). It runs beside the turn,
never queued behind it or interrupting it. The summary shows as the first row of the
tree, open (enter or ← collapses it), with when it was made, its tokens and its cost;
"summarizing…" while one runs; `s` again makes a fresh one. A text client gets the
summary as the command's reply. In memory only (decisions.md, "/plan summary and
/journal").

**Journal.** `/journal` lists what the agent did, newest first: each compaction fold
(its summary), each `/journal now` entry (one side call over what happened since the
last entry), each ask and each turn that served none.
In the TUI it is a screen (enter opens an entry, `n` is `/journal now`); text clients
use `/journal view <n>`. Kept in `<session>.journal.jsonl`.

**Asks.** Each message the person types grows the intake, one ask not yet
acknowledged (one row on `/plan`). The model makes asks of it with the `asks` tool:
split into asks with short titles, merged into the ask it continues, or closed at
once; it marks asks done, filed (with plan node ids), blocked or open, several in a
call. Asks are dun's own ledger, not plan nodes: the model reads the open ones in a
block as each turn begins and after a fold, and a plan node can serve an ask (`ask N`
on /plan). The turn-end check of a person's turn names the intake and the touched
asks not marked. Done and filed asks fold into one row. What each turn did — files
(+/− lines), commits, commands (exit, time), background jobs, sub-agents, tool errors,
tokens, cost, wall time, interrupted — is recorded from the turn's tool events, with
no model call, and goes to the asks open during it (to the one the turn's plan
changes worked under, when they show it). When an ask closes it becomes a `/journal`
entry, `ask 3 · done · "fix the flaky test" · turns 12–15 · 6 files (+120/−34) · 1
commit · 11 cmds (1 failed) · 9m`, and `session_search` finds it (`kind:ask`). An open
ask is listed as open with its facts so far. A turn with a tool call and no ask open
is an entry of its own, `turn 14 · …`. Kept in `<session>.asks.json` (decisions.md,
"Asks and the turn ledger").

**Archive.** `/plan clear` archives every finished tree: a connected component (edges
either way) whose nodes are all done or dropped; one with an open node is left whole.
The ids go in the sidecar (`archived`); the nodes stay in the graph so edges hold, and
`hideArchived` leaves them out of every view: `Harness.Plan`, `plan_show`, the `[plan]`
aside, fold and restore blocks (all read through the store's `View`). A turn the person
starts archives the same way before it runs (`planAutoArchive`), so a tree that finished
during turn N stays visible through N and goes at N+1; a settle or notification turn and
a sub-agent's never do. If a node of an archived tree is reopened, or a new node needs
one, the whole component shows again (it is hidden only while all of it is finished);
it is archived again the next time it finishes. `/plan unarchive` brings everything back.

**Plan mode.** Approval is asked for only in plan mode: `/plan mode on|off`, off by
default, so a small task stays free of it. In plan mode, tool calls that change the
workspace are refused until the plan is approved, with a result saying so.
`/plan approve` approves (an empty plan has nothing to approve). Editing an approved
plan through the tool keeps it approved; the person sees the change. Turning the mode
on again takes the approval back. Mode and approval are the host's, kept in the
sidecar beside the graph; the gate is a dispatcher wrapper (`withPlanGate`).

Refused: `exec` (a command cannot be told read-only), `file_edit`, `file_write`,
`file_delete`, `file_move`, `agent` (a child has all of them), `mount`, `loop_ctl`
(schedules runs of its own), `dun_msg` (acts in another session), every tool of the
shell server, and an MCP tool whose name has a write verb (write, edit, delete,
rename, create, apply, commit, push, run, …: a guess, since MCP tools do not say
whether they are read-only). Allowed: `file_read`, `file_grep`, `file_list`, the plan tools,
`ask_user`, `recap`, `skill`, `memory`, `jobs`,
`tell_parent`, `dun_list`, and other MCP tools.

## Directing the agent

While a plan has open nodes, each turn carries a short line: the node in progress and
the next ready ones, at most 5 lines. It goes in as an aside at the tail, so it does
not disturb the cached prefix, and it is read fresh after a fold.

WHEN: once as each turn begins (`prepareTurn`), not per tool result. The model's own
plan tool calls already answer with the node touched and what is ready, and a change the
person makes arrives as its own note. A turn with no open nodes gets none. Cost: at
most 5 short lines (about 100 tokens) a turn.

## Children work ready nodes, breadth first (2026-11-06)

The main agent is the only scheduler. It gives a child a READY node — todo, owner
"", every need done — and only that node: `agent({node})` for a new child,
`agent({id: N, node})` for an idle one. So no child ever waits on another child's
node, and there is no subgraph to compute. When nodes are published, the main agent
gives what became ready to the same children or to new ones.

USER 2026-11-06, after a first cut that gave a node and everything that needs it
(`Graph.Assign`): that split a diamond badly (A→M, B→M: the child for A took M, so
B could not go to another). Considered next: one batched call that gives each named
node plus its unowned prerequisites, with cross-owner waits. Rejected for this:
"breadth first open levels — main agent can only assign to unblocked, and when
resolved, main agent can reassign to newly unblocked or create new agents for them."

- A child may own several nodes. It **owes a publish** for each: status done with
  an account of what it found or made, or dropped with why. Nodes it adds are its own, and
  owed too.
- A run that ends owing is reminded ONCE (`subAgent.work`); if it still owes, its
  report says so ("Still owes a publish for …") and the main agent decides. Once, so
  a child that cannot finish does not loop. (Assumption, not the user's words.)
- A run also takes one more turn for a message that arrived during its last round
  and that no tool result carried (`/plan tell` to a running child).
- A publish WAKES the main agent (a notification): which nodes, and what became
  ready. Other child edits ride its next turn as an aside.
- A change someone else makes to a child's node (the person's `/plan edit|drop`, the
  main agent) is told to that child, as a notification it reads in its turn.
- The child's plan tools: the parent's graph, as actor `agent:N`, `WithMayChange`
  allowing only that owner's nodes (`childPlanTool`). It is in the child's tool set
  while it owns nodes; `planAssign` rebuilds the child's tools (`applyTools`).
- The node is given after the child is on record (`h.agents`, its sidecar), so a
  crash leaves it with nobody rather than with a child no resume knows of; a resume
  also gives back the open nodes of children it has no record of
  (`planReleaseOrphans`). Dismissing a child gives back what it did not finish;
  finished nodes keep who did them.

## A child starts only on a node (USER 2026-11-10)

"Subagents should only be launchable via plan nodes!" `agent` has no `prompt`:
`agent({node: "<id>", model?, effort?, isolation?, dir?, wait?})` starts a child, and its
first message is "Work this plan node." and the node's brief (`planBrief`: title,
details, done_when, and to publish it). The task goes in the node's details. The
child reports onto the node: it publishes it with `plan_close` (done with an
account, or dropped with why).

Refused, with nothing started or changed (`spawnTool`, `planCanAssign`):

- no node, or a `prompt`: "agent starts a child only on a plan node. Add a node
  with plan_add({title, details, done_when}), then call
  agent({node:"<id>"})." (`agentNoNode`, `agentNoPrompt`);
- an unknown node, or a done or dropped one: the same fix;
- a node with a live child: "node N already has a child, agent #K; one child per
  node." It is free again when that child publishes it or is dismissed;
- the plan tools switched off: there is no node to name, and the refusal says so.

Why no prompt on top of the node: the smaller surface. With both, part of the
task would be in a prompt only the child saw, and the plan would not say what the
child was asked. An idle child still takes `agent({id: N, tell})` and
`agent({id: N, node, tell})`: that is work for a child already started, not a start.

Nesting: a child has no `agent` tool (depth 1, docs/decisions.md "Sub-agents"), so
there is no child-of-a-child to brief. A child that finds more work adds nodes
under its own in the parent's plan; they are its own and owed. The main agent
stays the only one that starts children. The person's commands start no
sub-agent (the agents pane views and tells existing ones; `dun mcp`'s `dun_start`
starts a separate session), so nothing there changed.

`/plan tell <id> <text>` hands the person's words about a node to its owner, to
change the plan to match, instead of a direct edit (USER: "Decide x" nodes want
"it's this way"). The main agent hears it as a notification; a running child inside
its turn (`Say`); an idle one as its next run (`AgentTell`); a node whose child is
gone, stopped or dismissed goes to the main agent.

agentkit's `Graph.Subtree` and `Graph.Assign` (a node and what needs it) are unused
by dun now.

## Idle plans (USER 2026-11-17)

The idle suggestion call (`suggest.go`, after a turn when the person sits still)
also says what the last turn finished that the plan does not record. Each item
becomes a DONE node, `by: suggest` (kept in the sidecar's `by` map, beside the
graph: taskgraph's node has no such field), under the node the model names
(`needs: [id]`), else at the top level. `/plan` shows it with an `auto` tag beside
the ✓ (text: `[done] (auto)`); the `plan` event carries `by`. It never changes a
node the agent wrote. It adds nothing when the turn changed the plan, when the
plan is empty and the turn made no tool call, or under `--no-suggest`. At most 3
per call, short titles, none the plan already has; a malformed done part adds
nothing and the suggestions still arrive. The agent sees and may edit them like
any node. `internal/harness/suggestdone.go`; docs/decisions.md, "Idle plans".

## Later

Each node may name a model and effort. Unrelated nodes can run in parallel with
worktree isolation (the child's isolation, today).

## Build order

1. The graph, the tool, storage, the group. ✅ (graph and tool moved to agentkit v0.22.0)
2. `/plan` in the TUI, plan mode and approval. ✅
3. Delegation. ✅ breadth first: ready nodes to children, a publish owed for each (above).
4. Parallel runs and per-node models.
