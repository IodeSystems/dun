# The work queue: a worker pulls (2026-12-29)

Carl: "The slots are the queue processor, not resource locks." Review of
worker-queue be43d274: dund pushed items and rebuilt the engine's turn from
acks and events; two processes kept the lifecycle, and every bug of rounds
1 to 3 sat between them. Pull keeps one. Graphs: docs/graphs/work-queue.yaml,
its base (push as built), docs/graphs/seq/work-queue-pull.mmd.

## The protocol

- **Next** (`proto.Next{own_wake, mid, last}`, engine to dund), from one
  call site: the loop's select point with nothing to run and no item in
  flight; dund's `next-due` hint mid-turn, and each commit inside a turn
  (`mid`). `last` is the last item id committed: dund pops the head when
  it is named. A Next not `mid` ends the slot.
- **A turn waiting on a question keeps its slot.** No Next goes while it
  waits. Rounds 4 to 6 gave the slot back during the wait (a `wait`
  Next, the slot asked for again after): each round found a new bug in
  the same place (the turn's ctx, the person's Take, a restart), so it
  went (decisions.md).
- **A session a blocked turn waits on is Asked** (`OwnerNow.Asked`: an
  open ask's `To` is it, and its asker's engine runs, in a turn waiting on
  ask_user; read at each kick). A stale ask (its step closed and not
  pruned yet, its asker given up, stopped or not adopted) lifts no cap. The queue starts it
  past plans.running and agents.max, through StartOwner as any owner.
  Why: the asker's turn is blocked on the answer and keeps its slot; an
  answer the blocked turn needs never waits for one. Asked lifts the caps
  only: a pause, the Hold (an upgrade pending) and the folder lock still
  hold it back. Each change to the asks kicks the queue (`Asks.Changed`):
  an ask put, readdressed, answered or withdrawn. An exit, a failed start
  or a pause is as for any owner: the next kick decides again. Bound: one
  over the cap per session with a question waiting on it, while it is
  Asked; the waiting asker uses no model while it waits.
  Over the cap and not Asked, an owner's Next gives its slot back instead
  of being handed its next item; it waits again (answerNext). So the
  overshoot ends at the asked session's first Next after the answer.
  Round 7 removed a one-shot Take at the ask (admitAsked): an exit, a
  failed start or a pause undid or leaked it.
- **A pause's turned-away work comes back; a failed start does not
  retry.** A pause that turns an owner's work away (the queue's start,
  a Next not answered, its engine's exit) marks it (`pausedOwed`); the
  pause lifted, it waits for a slot again. A start that failed is not
  retried until new work comes.
- **The answer**: one item (`work_item`) with a slot; the grant (control
  `grant`) for `own_wake`; or later, when the queue admits the owner. A
  session outside the queue (a root, a discussion) is answered at once.
- **Mid-turn**: an item queued while the turn runs gets `next-due`; the
  answer rides the turn. A hint, not a poll: exec's wait is still freed.
- **The person's message and answer** go straight in, answer a pending
  Next, and take a slot past the cap (Take). A session's answer (an ask
  readdressed up, askup.go) is an item; the asked session is admitted
  past the cap (above), so plans.running 1 with a child asking its
  parent does not deadlock.
- **The ledger is the conversation.** The id rides the record line of the
  entry the content became (`dunItems`), in the same write; a mark line
  when it became none (a step's report sent back, a critic's verdict). The
  engine drops an id its record has or that is in flight.
- **Exactly once**: dund keeps the item first until a Next or a resume
  names it. A crash before the commit hands it again; after, the next
  engine's first Next names it.
- **Slot state is Queue.held only.** decide, Take or an attach sets it
  (an engine adopted mid-turn holds its slot; planLoad does not queue it
  again); StartOwner answers a pending Next under the session's lock only
  while Holds; a Next ends it, and so does an answer of nothing to a held
  session (paused since the queue chose it).
- **A turn's own item is done with the turn**: committed at its end if
  nothing carries it (an image refused, a vision path or an error that
  writes no entry).
- **tree_settled**: each session in the tree in Next, not own_wake, with
  nothing queued for it.

## Compatibility
| engine \ dund | dund with pull | older dund |
| --- | --- | --- |
| pull cap | pull (control `next on`) | push; runs its own wakes |
| no pull cap | dev's push path, unchanged | dev's push path |

Per attach: the hello (link) or Ready (stdio) lists `pull`; dund says
`next on` (a link attach turns pull off until it does), and the engine
resends its pending Next. The link turns pull off in the order of the
commands (a `link_attach` line into the engine's input, after the last
connection's lines), so a `next on` of a gone dund read late does not
leave it on. A `next on` that does not go gives back the slot planHeld
took. Never a flag: an older engine refuses an
unknown flag and exits, and dund can start a dun of another build: its
engine binary is a flag's, the dun beside it or the one on PATH, probed
for its version (dundcli engineSpawner, ProbeVersion); a client's engine
is Create's Exe; an adopted engine may be of another build. No third
mode.

## Round 3's hangs, gone
Idle before ItemRead: neither exists. Re-ask racing a grant: no worker
items, own_wake rides the Next. A commit of an item never in the session:
the id is on the entry's own line. ses.slot vs held: one state.

## Deleted from worker-queue (not ported)

items.jsonl; ItemRead, Idle; the engine's open, held, staged, gen,
committed, sinceIdle; workerAsked, workerTurn, WakeHeld{Worker}, worker
items, askMu; ses.slot, unread, readSince, acks; the four release paths;
Ready.Items, LinkHello.Items, LinkResume.WorkerHold, --worker-hold.

## Kept, and found

- Admission: a job or agent running in the folder holds the folder lock
  (Occupied; not a turn waiting on another). A discussion is outside the
  queue as on dev (no Free) and spawns none. agents.max counts live
  children. Item ids on commands, kept in the registry. The scenarios.
- planowners' Kick goes through the Loop (Sync waits for its pass, for the
  spawn's note); Kick's lock stays (tests call Kick). WaitNote counts
  held as decide does. A failed save drops its own command by id; the
  registry writer is injected in tests.
- Dev's push path has no long hold for a report that starts no turn: its
  unread state is ses.report, which the yield rule never reads.
- A quiet item (a message that wakes nothing) commits when the engine
  queues it: it runs no turn, so an uncommitted one blocked the next Next
  and held the slot (trials s2d, s3c).
- A parent's send-back to its child wakes it, as worker-queue found
  (trial s2d): the reply rule had made it quiet.
- pullAnswerAll runs one pass per burst (pullAnswerSoon): an unanswered
  Next that poked the queue started another pass, without bound.

## Windows

- **1, record and transcript:** the transcript's line first, then the
  record's: a crash between them hands the item again (a duplicate the
  next Next drops once committed), never a loss.
- **2, a step's report committed after the join; 3, a control's item
  committed at its handler's end:** accepted.
- **Rollback to an older dund:** an item committed whose Next the newer
  dund never read is pushed again, at most one a session (decisions.md).

## Push only: Remove after v0.27.x

Each is marked in the code. Pull's mixed-version paths, for an engine
with no CapPull or a dund that never says `next on`:

- dund planHeld: a non-owner's flush at an older engine's start; an
  owner's flush when started another way.
- dund planGate's push path (from its work id on); StartOwner's flush.
- dund session.write's strip of WorkItem for a push engine.
- dund discussionStart's flush; pullReady's flush for no CapPull.
- plansvc decide's yield rule (push owners only) and OwnerNow.Pull.
- dun inputstream's strip of WorkItem with pull off; pull.go mayRun with
  pull off.

Roots and client engines stay on push (not wantsPull): flushQueued,
queueIfUpgrading and failUpgrade's push branches serve them and stay.
