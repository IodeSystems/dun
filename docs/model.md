# The host's model

Why the records the desk draws are shaped as they are (proto/model.go),
where they are made (internal/hostmodel, internal/dund/model.go) and how
they reach the desk (internal/acpgw/model.go, desk/src/model). The product
reasons are docs/product.md ("Primitives", "Model", "What waits on the
person", "Phase 0, step by step", "Known future"); this page is the
machinery's.

## Records, not lists

Before this, the desk read five lists (`/sessions`, `/plans`,
`/asks/yours`, the projects, its own loaded chats) on their own clocks and
derived every ask's state from them in the browser (desk/src/asks/model.ts).
Two lists read a second apart disagree: a turn that ended and the plan it
wrote reach the desk at different times, and the ask reads "done", then
"needs you" (docs/notes/asks-latency.md). The fix is one read: the host
derives the state once, from everything it holds at one moment, and the
desk applies what it is sent.

So the model is a set of **records**, each a primitive (docs/product.md
"Primitives"): a **chat** (a session), a **task** (a plan step), an
**artifact** (a plan, a question, a file, a document, a brief). The List
primitive is not a record: a list is a filter and an order over records,
which is data (an AskView's state; a question's size) the desk and the host
read the same way. The status light is not a record: it is a chat's
`light`.

## The envelope

Every record has the same envelope, whatever its body:

- `id`: unique on its host and never reused. Ids are the host's own names
  where they exist (a chat is its session's id; a task is
  `<chat>#<step>`; a plan `plan:<chat>`; a question `q:<ask id>`), so a
  reference from today's data (an ask's session, a step's owner) is
  already a record id.
- `host`: "" in dund (which does not name itself); the gateway stamps its
  name when it serves, and a reader of many hosts keys by `host/id`
  (`proto.GlobalID`). Many hosts merge by id only; a host out of reach is
  marked stale, its records kept.
- `type` and `kind`: chat, task, artifact; an artifact's kind (file,
  document, plan, brief, question, open to more).
- `version`, `by`, `at`: a record's version counts its changes from 1. A
  published version is never changed; a change is the next version, with
  who made it and when. History is the delta log for now; versions being
  immutable is what lets a later host keep them (provenance).
- `owner` and `by` are **principals** (`{kind: person|agent, id}`), never
  bare strings: another person, or an agent that is not dun, is an owner
  with no new shape. An agent's id is its chat's record id.
- `source`: the adapter it came from (`dund`, `gateway`; later `aw4`).
- `access`: who may see and change it. Empty: the host's person only. The
  slot exists so sharing is no schema change.
- `body`: the type's own fields, raw JSON.
- `state` and `pending`: how far it holds ("Pending and loading" below);
  absent on a confirmed record.

## Pending and loading

docs/product.md phase 0 step 8: a change is in the model where it is made,
and a record says how far it holds.

- **pending**: asked for, not yet confirmed by its owner. `pending` says
  what (`kind`: answer, withdraw, yours, rename; `what` in a word or two),
  by whom, when, and the command as asked (`op`), so any reader can ask
  again. dund marks a question pending the moment an answer or a
  withdrawal comes in, and a request pending on a change to one of the
  person's asks; when the change holds, the record's confirmed version and
  the mark's end are one change (hostmodel `Store.Update`), so no reader
  draws the record as it was between the two. A record drawn pending keeps
  the body it was drawn with until its mark changes: a derivation run while
  the change is half made (the hub's, poked by the session it woke) puts
  nothing, so a reader never sees it pending twice.
- **failed**: asked for and refused: the mark stays in place with
  `pending.error`, until it is asked again (pending again) or the record is
  gone.
- **loading**: known to exist, its content not in yet: a chat whose
  engine is starting (dund's `Starting`), or an ask's chat that has worked
  (a plan, a turn) while no source has said its words or title and the
  source that reads logs (the gateway) does not list it yet. Drawn in its
  shape (its title by the usual rule, its place in the list), never as
  empty or done.

The states are new beside old (no schema bump, "Versions of the schema"):
an older reader does not read `state` and draws the record as before; a
reader that meets a state word it does not know draws the record as
confirmed (`Record.Settled`). Marks are the store's (`hostmodel.Mark`),
laid over what is derived: a derivation never clears one; only its
settlement, a new ask, or the record's going does.

The desk keeps its own changes the same way (desk/src/model/changes.ts):
one list, from the click until the host answers. A new ask under the id the
device made (p0-instant) is one of them, kept until the host lists it; an
answer, a withdrawal, a rename until the host's answer (acknowledged: gone;
refused: failed in place with its reason and a Retry that asks again; gone
elsewhere already: dropped). The Asks view lays them over the hosts'
records (asks/data.ts `overlayChanges`): the row's signal gives way to a
quiet "Approve · sending…", or "Not done: approve · why" with Retry on the
right.

## Unknown kinds

A type or kind this build does not know decodes, is kept whole and is sent
on as it came (`Record.Body` is raw; `Record.Known` says whether this build
draws it). The desk draws one as a plain artifact (its title, if the body
has one), never an error. Proof: proto `TestModelUnknownKindRoundTrips`.

## Versions of the schema

`proto.ModelSchema` is the shapes' version, apart from the protocol's
(`proto.Version`): adding a field, a type or a kind is no bump (readers pass
through what they do not know); renaming, removing or retyping one is. A
reader that sees another schema in a reply or a delta reads a snapshot
again rather than apply a delta it may misread. New beside old: a new shape
is a new kind first, the old one dropped once nothing reads it.

## The bodies

- **Chat**: title, first words, last words, folder, how the gateway opens
  it (agent, its session id there), its parent (a hosted sub-agent's
  parent, or the chat that spawned a plan owner), its plan, its light, and
  on an ask's chat (a chat with no parent) the **AskView**: state (needs,
  working, planning, done), the signal line, what it needs in a few words,
  the records that wait on the person, and the tree of chats under it.
  The side bar's facts, the gateway source's (docs/dun-acp.md "The side
  bar's data"): `attached` when the gateway has the session attached (its
  agent's process runs it through the gateway), and then its cost, line,
  activity and next firing, one absent being none; a chat not attached
  has none of the four. `loops`: its loops and scheduled messages
  (proto.ChatLoop), on any chat a loop names; every chat's together are
  the host's.
- **Light**: `run` (working, asking, idle, stopped: the ring), `subs`
  (working, idle, none: the centre dot), `outcome` (done, failed, blocked on
  you, blocked on another: the colour).
- **Task**: its plan, its step, title, status, the mark (done, doing, you,
  other, todo, dropped), done-when, needs, cross-plan needs, who works it.
- **Plan** (an artifact): its chat, goal, tasks in order, closed and total,
  finished, queued, paused.
- **Question** (an artifact): size (Direction, Review, Input, Details,
  Quick calls, Decided), state (open, answered, decided, provisional; and
  withdrawn, taken back with no answer), the asking message (its chat, and
  the message when known), the task it blocks, its context, the
  recommendation, and one body: options (each with pros, cons, risks,
  confidence, impact), fields (proposed value, why, answered, secret), or a
  group of calls; then every answer in order, each with its principal and
  time. A reversal is the next answer; none is changed.

Phase 0 carries today's step ask (`StepAsk`) and plan step whole inside
the question and the task (`ask`, `source`), so the panes that answer and
draw them today keep working on the store; phase 4 draws questions from
their own fields and these go.

Today's asks map onto sizes plainly (hostmodel `sizeOf`): a proposal or
an approval is a Review; a choice with options is a Direction; a clarify
with readings is a Direction, without them an Input; a budget ask is an
Input; a live permission request is a Review, a live form Details. The
agent will set the size itself in phase 4.

## One model per host, in dund

dund owns the sessions and plans and outlives the gateway, so it keeps the
model (Carl 2026-12-23; docs/product.md open question 5). It is derived,
not stored: every record is computed from what dund already holds, so the
cost is bookkeeping, and a dund restart is a new epoch and a snapshot.

- **Sources** are adapters (`proto.ModelInput`): sessions, a plan listing
  (`PlanListing`), the person's asks. dund's own data is the source `dund`
  (its sessions, `PlanList`, its your-asks). The gateway registers its own
  (`model_put`, source `gateway`): the tasks of agents that are not dun
  (internal/acpgw/tasks.go), the live requests of the sessions it has
  attached, what it alone knows of a session (its title and words from the
  log, its close, how the desk opens it), the side bar's facts of the
  sessions it has attached (`ModelSession.Attached`, `Cost`, `Line`,
  `Activity`, `Next`: they come whole from the attached row, over any
  other source's) and the host's loops (`ModelInput.Loops`, each by its
  session's id). A session the gateway has attached, or a loop names,
  that no listing of its has (a review, a log past the 200 newest) comes
  as a `FactsOnly` row: a chat record and no ask, unless another
  source's row of it makes one. Two sources' rows of one session merge
  field by field; the run state is the one of the source that runs it
  (`Runs`), so a lagging source never moves an ask's state.
- **Derivation** (internal/hostmodel `Derive`) is the desk's former asksOf
  and stateOf moved to the host, with their tests (hostmodel/derive_test.go,
  ported from desk/src/asks/asks.test.ts); the desk's copy is deleted.
- **Sequence** (internal/hostmodel `Store`) is `proto.Log`'s: an epoch made
  at start, a seq for each change (one record put or gone), the last
  changes kept; a reader asks after its seq and gets the deltas, or a
  snapshot on a gap or another epoch (docs/sessions-and-dund.md "seq,
  snapshot, restart").
- **When** it is derived again: when something it is made of is said to
  change, and nothing else (Carl 2026-12-23: "Why not use an event system
  for that? Polling is a waste of resources."). No timer runs: a model with
  readers and no change does no work (proof: dund
  `TestModelIdleDoesNoWork`).
  - a session's events of the kinds that change it (a turn's state, the
    plan, the agents, the engine): that session's row and plan are read
    again;
  - a file in a session directory dund watches (fsnotify, one directory
    per workspace): a plan sidecar edited on disk (that session's plan), a
    transcript made, or written by a session dund does not run (that
    workspace's listing). A burst on one file is one look, 50 ms after it;
  - the registry saved (a session made, forgotten or changed): every row;
  - a mutation dund serves: an answer, a withdrawal, a change to one of
    the person's asks (pending at once, then confirmed or failed, derived
    before the reply goes), an ask kept, the person's first words to a
    session (its ask's words and title at once, not when the gateway next
    reads its log);
  - a source's put (the gateway's: derived at once). The gateway puts its
    source at once on a change made through it (the person's rename,
    dun_rename, a close), else a second after what marks it: its own
    sessions' changes, and a session log made or written in its logs
    directory (a file event; no timed put).

  Events within 25 ms are one derivation, so a turn's end and the plan it
  wrote are seen together. A derivation reads from disk, and from a
  session's locks, only what was marked since the last (dund
  `modelReads`); the rest it holds from before, then derives the records
  in memory and puts only those that changed. A full read is a new model's
  only (its first reader, a dund restart's new epoch).

## Serving it

The gateway serves `/h/<host>/model` (`?since=&epoch=`: deltas, else a
snapshot) by asking dund, and follows dund's model (`model_subscribe`)
while any desk is connected, pushing each delta to every desk that asked
for the side bar's pushes (`_dun/model`, on the connection that carries
`_dunacp/sessions`, so through the relay too). A dund restart is a new
epoch: the gateway pushes a reset and the desks read a snapshot. The desk
reads `/model` once on first use, on a reset or gap, and when the
connection that carries the pushes opens again (the changes after its
seq, a snapshot on a gap); nothing on a timer.

The gateway's gat API answers the same read as the query
`dun { v1 { model(since, epoch) } }` at `/h/<host>/api/graphql`
(docs/dun-acp.md "The typed API (as built)"): one read of dund
(acpgw modelRead) for both, so no second copy of the model's state.

The subscription `modelDeltas(since, epoch)` (2026-12-27; docs/dun-acp.md
"The subscriptions (as built)") sends that read first, then each push
the ACP desks get. A desk with it and `trustEvents` live, on a host whose
answer says `sidebar`, stops asking ACP for the pushes; when a stream
ends it asks again and reads the model from its seq.

The answer (and each delta push) has `sidebar: true` from a gateway that
puts the side bar's facts in the chats, made from a dund reply that says
`reads_facts_only` (2026-12-27): the desk reads them
there on that host, and from `_dunacp/sessions` on one whose answer has
no `sidebar` (docs/dun-acp.md "The side bar's data").

## The desk's store

desk/src/model/store.ts keeps records by id, per host, with the host's
epoch and seq: a snapshot replaces, a delta applies only if it is the next
seq, a stale one is ignored, a gap, another epoch, a reset or another
schema reads a snapshot. It reads the gat query model where the path to
the host serves `/api/`, else GET `/model` (a 404 to `/api/graphql` is
remembered until the host's version changes: desk/src/gql/client.ts).
One push is one change on the host and is applied
whole before the view is told, so nothing is drawn half-changed (a chat
whose needs name a question not yet arrived still reads "needs you": the
state is the chat record's). A host out of reach keeps its records.

The Asks view reads its asks from it and from nothing else (the old path,
five lists polled and derived in the browser, is gone: 2026-12-23, after
the budgets and F1/F16 trials held on the store).
desk/src/model/asks.ts maps records to the shapes the view draws today
(Ask, Node, Plan, PlanAsk): which chats are asks, their state, signal,
need, needs and tree are the host's; a step's items are laid out by
asks/model.ts stepsOf, pure layout of the records (the step's runner, the
files and report it declares, its asks), until phase 1 draws tasks and
artifacts from their records. A new ask not yet in the model (its first
message sent, the host not yet listing it) shows from the device's own
row, with the time it was started (model/asks.ts freshAskOf).

The side bar's facts of a host whose answer says `sidebar` are its
chats' (recent.ts `withModel`): an attached chat's cost, line, activity
and next over its `/sessions` row, and the chats' loops as the host's.

The lists the other views still read (`/plans`, `/sessions`,
`/asks/yours`, `/projects`: the Sessions view's side bar, Waiting on you,
Your asks, the notifications) are read again when the host's model
changes (store.ts `onModelChange`: a push applied, an event), not on a
timer; a host whose model no one has read is followed once one of them
is read (`followModel`). Proof: desk model/events.test.ts. `/plans`,
`/asks/yours`, `/sessions` and `/projects` are each read at most once
per second on a busy model (stale.ts `staleReads`, `STALE_GAP_MS`, one
rule for the four): a push marks the host's list stale, one read runs at a time,
one more is owed after it, and the owed one starts a second after the
last started. A push every 100 ms read each 600 times a minute; now 60
(desk stale.test.ts). A person's read (an ask opened, an answer, a list
opened) does not wait.
