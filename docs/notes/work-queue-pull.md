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
- **A turn waiting on the person's answer keeps its slot.** No Next goes
  while it waits. Rounds 4 to 6 gave the slot back during the wait (a
  `wait` Next): each round found a new bug, so it went (decisions.md).
- **Who waits is derived** (`OwnerNow.Owed`, read at each kick): no
  engine and work queued (or a /until run owed its next turn), or its
  engine pulls and its Next waits with work; not paused, its last start
  not failed. The queue's wait times are order only (oldest first):
  losing them costs nothing, and a restart's planLoad stamps them again.
  The one mark is `startFailed` (a failed start is not tried again until
  new work is queued): lost at a restart, it costs one retry. So a pause,
  a failed start, an exit or a restart needs no resync: the next kick
  reads the owners again.
- **No turn waits on a session's answer.** An ask addressed to a
  session (a child's dunctl ask, its spawner first) returns at once
  (askNode): the asker's turn ends, its Next gives the slot back, and the
  answer comes as a work item. Only an ask step's owner blocks in its
  turn, and it asks the person. So the asked session waits for a slot as
  any owner, and plans.running 1 with a child asking its parent does not
  deadlock. The rule rests on those two paths, not on a runtime check:
  a new path that blocks a turn on a session's answer brings the
  deadlock back (TestPull_AChildsAskReturnsAndItsSlotGoesBack).
- **The overshoot ends at the owner that made it.** At a Next, with the
  slots over the cap (the person's Take), the latest come of them (by
  since: when it began to wait) give theirs back instead of being handed
  the next item (answerNext, givesBack), not an owner inside the cap
  before. One giving back keeps its since, so it is not sent to the back.
  Two giving back at once leave the box one under the cap until the next
  kick fills it.
- Rounds 7 to 9 hit one cause: a stored set (`Queue.wait`, then marks:
  admitAsked's Take, pausedOwed, extra) tracked facts that are derived
  (owed, Asked), so each edge (a pause, a failed start, an exit, a
  restart) needed a hand-written resync. The Asked lift itself was dead:
  no production turn blocks on a session's answer; the deadlock of
  rounds 4 to 6 was the test fake's only (decisions.md).
- **The answer**: one item (`work_item`) with a slot; the grant (control
  `grant`) for `own_wake`; or later, when the queue admits the owner. A
  session outside the queue (a root, a discussion) is answered at once.
- **Mid-turn**: an item queued while the turn runs gets `next-due`; the
  answer rides the turn. A hint, not a poll: exec's wait is still freed.
  An engine that reads NextOn with a turn running sends a Mid Next itself:
  that turn began with pull off (a question asked again at start), and an
  item queued before it (the answer, sent during the last engine's stop)
  got no `next-due`.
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

## Sent means kept

Sent means kept for this session; delivered is the engine's own event:
its Next naming the item's id, or its ledger.

The architecture review of b79ceb87 (2026-12-30) traced one cause. A
lost send kept coming back: the writer (0a327511), then the held sends.
dund already has a durable, acked owner: ses.queued, each item with a
WorkItem id, saved in the registry, dropped only when a Next names it.
Most traffic skips it and goes onto engWriter, which lives as long as
one engine. A stop, an exit, a forget, a `dun -p` run's end and Close
each drop what is on it, after its sender was told sent. Each patch
added a hold for one of those edges: heldAnswers, the stop refusal
(b24669bd), heldCmds (b79ceb87, dropped). A third store would be one
more. Graph: docs/graphs/work-queue.yaml.

- **Every session pulls** (built: increment 1). Roots too: wantsPull is
  every engine dund runs, and the engine's caps decide. A client's engine
  (Create's Exe) stays on push: dund cannot start it again for an item.
  A root outside the queue is answered at once at its Next, as a
  discussion is; one with no engine is started for the send, unless
  paused. A failed start is no failed send (One start owner, increment
  1): the item stays queued, and the log says why.
- **Every must-deliver kind is an item.** A user message, an answer, a
  loop firing, a notice, a peer report: queued in ses.queued
  with a work id and saved before the send returns. A tell is no kind of
  its own: `/plan tell` goes as a peer message. AgentCmd tell is gone
  (built: increment 2): no engine runs an in-process child since 6e, and
  every engine since answers it only "no agent #n". dund refuses it
  ("tell is gone: a child is a session of its own; use /plan tell"). Only
  a dun-acp or TUI from before 6f sends it (v0.26.0-rc.2 and older: the
  desk's child tile, `_dun/agent/tell`). Controls (an
  interrupt, a stop, a hold, a link ack) stay on engWriter: they are for
  the engine that is running, and are lost with it.
- **A notice is an item when it is posted** (built: increment 2). Tell
  sends a pull session's notice at once, through send, so it becomes an
  item in the registry. A quiet one (ServiceNotice.Quiet, a PeerMsg with
  Wake false) starts no engine and makes no owner owed a slot: ownerNow
  and pullOffer count only waking items (pull.go `wakes`). It
  rides the next work; an engine in its Next is handed it at once and
  commits it with no turn. plansvc.Inbox stays for a push session.
- **The person's message is an item that takes its slot at once**
  (built: increment 1). Its work id has the prefix `p`, so it is known
  in the registry too. It goes in ahead of every item but the person's
  earlier ones, and answerNext hands it past the cap (Take, then
  givesBack at the next Next) and past a pause. nextIn drops the item a
  Next names wherever it is in the queue: one handed may now sit behind
  the person's. Past a pause on every path: planHeld, flushQueued,
  pullOffer and answerNext ask one predicate, owedNow (the person's item
  at the head, or work with no pause). Found in review: a send during
  Stop all's stop line was saved, and nothing started the next engine.
- **A full queue refuses.** An item past the session's cap is an error
  to its sender ("this session has N items waiting: not sent; send
  again"), never queued and dropped later. No silent cap.
- **forget and DeleteEmpty refuse while items wait, or tell each
  sender** (built: increment 2). dropIfEmpty and DeleteEmpty drop a
  session only when ses.queued is empty (DeleteEmpty: "a message waits
  to be asked in it"). A forget the person asks for goes on, and so does
  a `dun -p` run's end. Each peer message's sender is told, by a waking
  notice, that it was not read (`undelivered`), unless the sender goes
  with it (forgotten or stopped in the same tree). Every other item is
  the session's own (the person's message, a notice, a loop firing): it
  is dropped with the session and logged. A forget drops the session's
  schedule entries anyway (sched.dropSession). A forget marks the
  session gone (deleting, DeleteEmpty's mark) before its stop: a send in
  the stop is refused (refuseGone: nothing queued, no engine started),
  and a peer's message's sender gets the same not-read notice.
- **Close keeps them.** ses.queued is in the registry; the next dund's
  engine pulls them.
- **An older engine (no CapPull) is pushed from ses.queued, through a
  push cursor** (built: increment 4). It has no ledger, so flushQueued
  marks the head item pushing (ses.pushing, its work id) and puts its
  line to the writer under mu (pushItem). The item stays queued until
  the writer has written the line (engLine.wrote); then it leaves the
  queue and the registry is saved. A write that fails, at once or late
  (the writer's failure, the engine gone with it unwritten), clears its
  mark: it waits at the head, in order, never out of the queue, so a
  forget tells its sender. A mark names the writer it was put to
  (ses.pushing[id]); a failure clears only its own writer's mark, so an
  old engine's late failure leaves the next engine's mark and the item
  goes once. A late failure offers the session again (offer: a start, a
  pull offer or a flush). The cursor is the engine's epoch's, dropped at
  exited (planHeld off). Written is the pipe's word, not a ledger's: a
  line written to the pipe but not read before the engine exits is lost
  (push engines only, as before); one written whose removal is not yet
  saved goes again after a dund crash (at-least-once, docs/sessions.md
  "The queue"). The saves are coalesced (saveRegistrySoon: one in
  flight, one owed). What waits is the items after the cursor (unpushed):
  owedNow, personHead, upgradeHeld and the idle counts read it, and the
  person's item goes in behind the cursor. It writes nothing to an engine whose stop line is out, and
  starts no engine with nothing owed: the next engine's Ready flushes. A line
  the engine read and lost (a crash) is lost, as before: Remove after
  v0.27.x.
- **The ledger records answers** (built: increment 3). The person's
  answer is an item (a `p` work id, as their message) for an engine that
  says CapAnswerItems; one with CapPull alone (v0.26) is pushed it as
  before: an answer item at the head for it is pushed raw on its next
  Next (rawAnswers marks it pushing, answerNext puts it through pushItem),
  and leaves the queue only once written; a write that fails, at once or
  late, clears its mark: it waits at the head in order.
  v0.26 sends a Next while its replay waits on a question (an OwnWake
  Next for its slot first; a Mid one on next-due), so the push path
  needs no raw answers. The engine (inputStream.answerItem) takes one
  for the question it names among those open now (openAsks, by ask id;
  no id: the only one open), or for the one its next turn asks again (a
  replay, the same ask id): the result of that call carries the id, and
  its record line commits it (a form, no call: committed when read). One
  for a question this engine's stop suspended is left uncommitted, for
  the next engine. Any other commits by a mark line, and the log says
  why: "Your answer was not used: the question was already answered."
  for one this engine closed (answered, timed out, ended; the last 64),
  else "...the question was no longer open." dund hands nothing to an
  engine whose stop line is out (stopping), and sends it no next-due:
  the item waits for the next engine. When that engine ends, what waits
  starts the next (exited kicks the plans loop: a root at once, an
  owner within the cap, nothing past a pause but the person's). An owner given up after its restarts is owed nothing
  (ownerNow): its log says once how many items wait, and the person's
  send or restart is the retry. A stop that gives up on an engine that
  did not exit after its kill marks it stuck: the session's log says
  once, at the stop or at the first send after, "The engine did not
  stop; your message waits until it ends." A raw answer is written
  first and the Next closed after (answerNext, pullPerson): a refused
  one leaves the Next open for a later answer, with nothing to undo. A
  NextOn frees no slot: the slot ends with its engine. A tell is no item: AgentCmd tell is gone
  (above).
- **heldAnswers goes, and so do the stop refusal and the writer's
  undo for a must-deliver kind** (built: increment 4). A message, an
  answer, a loop firing, a peer's message or a notice sent while the
  stop line is out is saved (enqueue: an item in the registry before
  the send returns, the person's ahead). The engine's exit starts the
  next engine for it (exited kicks the plans loop; push or pull), which pulls it or
  is pushed it at its Ready. The writer's undo is the idle rule's marks
  and the push cursor's mark; nothing is put back: the item never left. A control is not saved.

### Rollback check: verified

At v0.25.0 (the last release; v0.26.0-rc.2 is the same in these
functions), checked against the code at the tag:

- the registry load reads every session's Queued and Held into
  ses.queued (service.go `queuedIn(r.Queued, r.Held)`), owners and
  roots alike;
- resumeFlagged runs at the start, over every session, and sends each
  session's queued commands once (`deliverQueued`, through send). An
  owner's go through planGate (queued for its slot, flushed at
  StartOwner); a non-owner's go straight to sendNow, which starts the
  engine. One that fails is put back (`keepQueued`);
- planLoad marks owners only and flushes nothing; planHeld returns for
  a non-owner. Neither is needed: resumeFlagged is the flush;
- queuedOut writes Held whenever the queue has anything but automatic
  user messages, and an older dund reads Held whatever the session;
- an unknown payload type decodes as a map (proto decodePayload, Strict
  off outside tests), and an unknown `work_item` key is ignored. So an
  item of a kind v0.25.0 does not queue (an answer, a tell) is pushed
  once, never a failed registry load.

So a rollback delivers every kept item once. It can deliver twice: an
item the newer engine committed whose Next the newer dund never read
(Windows, below).

### Decided: an answer as a work item (2026-12-30)

An answer is for one question of one engine. The next engine asks the
question again with the same ask id (harness replay.go), so an answer
item waits in ses.queued until then.

- An answer to no open question commits by a mark line; the engine's log
  line says the question was no longer open, and dund shows it to the
  person in the session.
- The person's answer takes its slot past the cap (Take, then givesBack),
  as their message does.
- An older engine is pushed the answer, as today (heldAnswers' behaviour
  while it stops, until increment 4).

## One start owner, write first (2026-12-30)

The architecture review of 25b30e55. Three review rounds found the same
two classes: an engine started where it must not (a gave-up root, a
forgotten session), and a failure that left state half undone (a Next
closed, a slot held, a sender not told). Two causes:

- **A. Ten call sites decide a start**, each from its own slice of the
  state: the gates (pullGate, pullPersonGate), startOwed, startToRead,
  flushQueued, sendNow, the restart timer, exited, ownerNow and Take,
  Poll and Stream.
- **B. A write changes state before its outcome is known.** pullPerson
  voids the Next and takes a slot, answerNext closes the Next and marks
  the item handed, flushQueued and rawAnswers take the item off the
  queue, pullOn takes a slot: each failure then needs an undo, and each
  undo missed a case.

Product rule (docs/product.md "A send is saved"): a send is saved; a
failed start does not fail the send; the item stays queued, and the
person sees the start error in the session's log. Only a session that is
gone refuses, and its sender is told.

The owners after it, one each:

- **enqueue(ses, c, front)** is the one way into ses.queued (increment
  1, built). It refuses a gone session once (deleting: refuseGone, called only
  here), gives the item its work id (`p` for the person's, ahead of all
  but the person's own when front), saves the registry, kicks, and
  returns once saved. It replaces pullGate, pullPersonGate and
  keepForNext; planGate (pull and push) and sendNow (a gone session, a
  stop line out, an engine just gone) call it, and offer is its kick (a
  start by startOwed, which logs a failed start, a pull offer, or a
  flush off the sender). The kick still starts by startOwed until
  increment 2. A control to a session with no engine still starts it in
  planGate, its failure the sender's error: a control is no send to
  save. A gone session refuses it first (refuseGone); a paused one is
  not started, the control queued. The upgrade hold is enqueue too
  (queueIfUpgrading): owedNow does not hand an automatic head item while
  an upgrade is pending (upgradeHeld), push or pull.
- **The plans loop is the one start owner, roots too** (increment 2,
  built: decide starts roots (OwnerNow.Root, no slot), the person's
  head item past the cap (OwnerNow.Person), and a crashed owner in the
  slot it kept; engineOwed is a start owed with no waking item, from a
  crash's timer or a re-ask; wakeToRead owes a root one for dund's note
  and an owner none; a failed start is start_failed, its own event).
  One mayStart reads deleting, ended, paused, gaveUp, startFailed and
  the person's item at the head, and nothing else decides. A root has no
  cap; the person's item at the head goes past the cap and a pause.
  startOwed, startToRead, plans.Take and the gates' starts go. exited
  and the restart timer only kick (the timer, too, starts nothing for a
  paused or gone session). Only person verbs that name a start start
  directly: Restart, a config switch, the person's send clearing gaveUp;
  and moveEngine (an engine moved between sessions, adopt.go).
  Poll and Stream go through mayStart: a viewer starts no paused or
  given-up session.
- **A per-engine epoch** (built: increment 3). The epoch is the engine
  attached (s.eng), no new type: the Next, the item handed and the slot
  are its, dropped in one place, planHeld(off) at exited (the push
  cursor joins in increment 4). A write goes first and state changes
  after, so a refusal has nothing to undo; a late failure is that
  engine gone, and exited drops its epoch. pullPerson voids only the
  Next open before its put, once the put went; answerNext closes its
  Next and marks the item handed once the answer is put. A slot goes
  back at the epoch's end or at an idle owner's Next (a yield), never
  at a write's failure. Gone: pullPerson's void undo and Take,
  answerNext's undo, pullOn's release.
- **A push cursor for an older engine** (built: increment 4): engWriter
  calls back when it has written a line (engLine.wrote); the item leaves
  ses.queued then. On a failure it stays at the head, in order.
  headBack, rawAnswers' take and flushQueued's put-back are gone;
  pushRaw is gone: answerNext puts each raw answer through pushItem.

Each increment gates alone, leaves a working system, and rolls back to
v0.25.0 unchanged: the registry format does not change (ses.queued with
work ids, as today).

The findings, each made impossible by construction:

| finding (review of 25b30e55) | gone in | why | test |
| --- | --- | --- | --- |
| a late put-back's offer restarts a root that gave up | 2 | the offer only kicks; mayStart reads gaveUp | a given-up root with work: a kick starts nothing |
| the restart timer restarts a gave-up, paused or gone session | 2 | the timer only kicks | a crash then a pause: no restart |
| a refused write in answerNext closes the Next | 3 | the Next is closed only after its answer is written | a refused answer: the Next is still open |
| pullPerson's undo leaves plans.Take held | 2 (Take) and 3 (the void) | no Take; the slot is the epoch's | a refused person's write holds no slot |
| a late put-back on a forgotten session tells no one | 4 | nothing leaves the queue before it is written; forget tells every sender of what is queued | a forget with a write failing late: the sender is told |

## Compatibility
| engine \ dund | dund with pull | older dund |
| --- | --- | --- |
| pull cap | pull (control `next on`) | push; runs its own wakes |
| no pull cap | pushed from ses.queued through the push cursor: an item leaves once its line is written to the engine's pipe | dev's push path |

Per attach: the hello (link) or Ready (stdio) lists `pull`; dund says
`next on` (a link attach turns pull off until it does), and the engine
resends its pending Next. The link turns pull off in the order of the
commands (a `link_attach` line into the engine's input, after the last
connection's lines), so a `next on` of a gone dund read late does not
leave it on. A `next on` that does not go gives back nothing: the engine
that did not read it exits, and its exit gives the slot back. Never a flag: an older engine refuses an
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

Client engines, and a root's engine of an older build, stay on push:
flushQueued serves them and stays. queueIfUpgrading and failUpgrade have
no push branch since 2026-12-30: an automatic message during an upgrade
is an item (enqueue) that owedNow holds until the restart, push or pull.
