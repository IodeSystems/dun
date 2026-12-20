---
question: Where a durable ask lives, how it reaches a desk, how an answer gets back, and whether a watch runs in the session or in dund.
source: research recorded in the subtask room (session s_1ma1y3jmjfm7n1sqxx33xz, 2026-12-17, with a line-ref correction); re-verified file by file against main@e41460e2, this note written 2026-12-17; the two dund/schedule.go refs re-read against main@7d39b6a9; branch replayed onto main@8bb9b6c9, refs re-verified there (schedule.go:29, :36 unchanged)
---

The headline for the dev pieces: **the machinery all four questions
describe is already on base** — landed by the "One ask" simplification
pass (docs/decisions.md:9466, Carl 2026-12-17) and the watches/artifacts
work (docs/sessions.md "Watches and artifacts", docs/plan-format.md). The
answers name where each piece lives so the pieces take it as found, not
re-derived. Every reference below was read at main@e41460e2.

## 1. What the ask record is, and where it survives a stop

**The record** is `proto.StepAsk` — "the one ask object (docs/decisions.md
'One ask'): a question for the person, of one of the four kinds, that
belongs to the session that asked (Session) and shows as a card in its
chat, in the Asks and on the phone; an answer on any of them clears it on
all" (proto/planasks.go:66). Four kinds: `choose`, `approve`, `clarify`,
`outbox` (planasks.go:24-29); the old kind words still read — `answer` is
a choose, `text` a plain clarify (`proto.AskKind`, planasks.go:30-42).

**The store** is `plansvc.Asks` — "The durable ask store (docs/sessions.md
'Asks on plan steps'): each open ask, keyed by session and step, kept in
State (AsksState). It outlives the agent (an idle one is stopped; the host
restarts), so the person answers when they can" (internal/plansvc/asks.go:22-27).
The file is `plan-asks.json` (asks.go:44): dund's at `<dund dir>/plan-asks.json`
(internal/dund/planasks.go:19-21), the gateway's at `<home>/tasks/plan-asks.json`
(internal/acpgw/tasks.go:10). The same code on both hosts — "This is the
one ask store … on dund for its sessions and on the gateway for its own"
(asks.go:35-39). One ask per session+step: `Put` replaces the open one on
the same step, ids prefixed `pa` (dund) / `pag1` (gateway) (asks.go:63-66, 117).

**How it survives a stop**: it is host state, not engine state — a stopped
or idle engine, a dund restart, none of it takes the ask; `OpenAsks` reads
it back (asks.go:78-101; an index that does not read is kept aside `.bad`
and the store starts empty). It lives while its step waits: `StillOpen` —
session unknown → gone; a budget ask while its plan is paused; otherwise
the step is `taskgraph.Blocked` (asks.go:233-250). dund drops stale asks
as it lists (dund/planasks.go:104-112); a forgotten session's asks go with
it (`DropSession`, asks.go:192).

**How an ask is raised**: in the plan file — a step `[!] blocked by: you`
with `ask:` (and `options:`/`picks:`/`doc:`/`why:`), or an `outbox:` item
(docs/sessions.md:1660-1672; internal/harness/planask.go:17-30). The
engine's save checks the ask's material first — bad material refuses the
whole save (harness/planfile.go:452-467) — then `planFileAsk` hands it to
dund via the `PlanAskLink` peer op `plan_ask` (planfile.go:490-509;
dund/planasks.go:41-48). A session without dund keeps no step ask: "this
session runs without dund, so nothing keeps it. Ask with dunctl ask, or
block the step on someone else" (planfile.go:500). `dunctl ask` is the
live in-turn ask and still holds the turn (docs/decisions.md:9525), and
live asks are not stored — "The agent waits on the request in its turn; it
dies with the process" (docs/decisions.md:9514-9515). Separate from the durable store, on
record: `<session>.asks.json`, the session-side ask record kept with the
turn counter (internal/harness/ledger.go:582).

## 2. How an ask reaches a desk (the desk speaks ACP only)

The desk never talks to dund. The gateway serves dund's plans per host,
"with its own beside them … and the desk merges them across hosts as it
does sessions" (docs/dun-acp.md:1587-1591).

- **Reading**: `GET /plans` returns open plans and asks, kept and live,
  "`dund: false` when dund is not running"; `POST /plans/answer` is the
  one answer route (docs/dun-acp.md:1612-1618).
- **Merging**: the gateway's `waitingItems` — "what waits on the person on
  this host: the open asks" (internal/acpgw/push.go:288-291) — merges its
  own kept and live asks with dund's; dund's come through the `PlanList`
  peer op, which asks for "every session whose plan has a step not closed,
  with its steps, who spawned it, and the open asks"
  (proto/planasks.go:119-124). The desk side merges across hosts.
- **Surfaces**: one card component, `desk/src/plans/AskCard.tsx`
  (docs/dun-acp.md:1593-1599); the originator strip shows above the
  composer — "shows the originator its plans' asks, and no other session"
  (desk/src/plans/plans.test.tsx:430-440).
- **Desk not running**: the gateway's Web Push — "when a new item waits on
  the person (an ask, an outbox item, a budget pause, a session's
  permission) sends every subscription one RFC 8291 push, coalesced over a
  few seconds" (push.go:3-9); kinds `ask`/`outbox`/`budget`/`permission`
  (push.go:40-49); dund's asks are picked up by the 10 s poll (push.go:51-54).
- **Images and documents**: fetched only from the ask's roots — the
  session's workspace and its plan dir; `plansvc.Engine` refuses a file
  outside them (asks.go:251-297), and dund checks again against what it
  knows of the session (docs/sessions.md:1682-1684).

## 3. How an answer gets back and wakes the owner session

**One answer path**: `POST /plans/answer {id, choice | pick | approve |
reject | ask | result, note}` — "404 when the ask is gone"
(docs/dun-acp.md:1615-1618); "the first to arrive takes the ask (Take);
the others find it gone (ErrNoAsk)" (asks.go:517-544, ErrNoAsk at
asks.go:40-41, Take at 152-163). dund's half is `Service.PlanAnswer`:
PlanList first (so a stale ask is dropped), `asks.Get`, a budget ask goes
to `budgetAnswer`, the rest to `asks.Answer` with the `planHost` writer
(dund/planasks.go:175-201).

**What the answer sends** (`AnswerCommands`, asks.go:459-497): two
commands — (1) the control `plan-answer` (`proto.PlanAnswerCtl{Step,
Line}`, plus BlockedBy/ReadyWhen on a clarify route), which records the
answer in the step's body and unblocks the step; (2) the message
`[plan ask] step N ("…"): you chose "B". Step N is unblocked ([ ] todo):
carry on with it.` — variant words per kind, per reject with/without
reason, per outbox publish, per clarify route.

**The wake**: `planHost.WriteCommands` — "delivers cmds to session id, in
order, through send (an owner waiting for a slot has them queued; an
engine asleep is started)" (dund/planslots.go:268-279). The queue rule:
"A delivery to an owner with no running engine (its first commands, an
answered ask, a scheduled or a peer's message) is kept in the session's
queued commands, in the registry, and the owner waits; when a slot frees …
each one's queued commands go in order" (docs/sessions.md:1612-1616).

**The engine side**: `harness.PlanAnswered` — the answer goes into the
step's body as dun's paragraph (append-only) and "a step still blocked is
unblocked ([ ] todo)" (harness/planask.go:44-65); the message then tells
the model.

**Safety**: the version answered is copied into the owner's plan dir
`answers/<ask>-r0-<name>`, and an approved document's shown text rides in
the message (at most 16 KiB) (`AnswerCopy`, asks.go:423-457). If
delivery fails the ask is `Restore`d — "puts back an ask taken for an
answer that did not reach its session, unless a newer one took its step
meanwhile" (asks.go:166-177), with the error "kept, answer again"
(asks.go:536-543). docs/sessions.md:1707-1708 says the same: "When either
cannot be sent the ask is kept to answer again."

## 4. The watch runs in the host (dund and the gateway), not in the session

docs/sessions.md "Watches and artifacts": "Each is an entry of the one
trigger engine (`internal/trigger`, docs/scheduling.md 'One engine'),
dund's and the gateway's loops' own: a watch is a loop whose gate is its
command and whose action tells its worker" (docs/sessions.md:1751-1755).
`internal/dund/live.go` and `internal/acpgw/living.go` both host
`plansvc.Live` "with no copy" (sessions.md:1746-1749) — "One piece for
both hosts … A run starts no model turn, but a watch's change does (a
notice that wakes)" (internal/plansvc/live.go:25-37). dund's scheduler
says the same of its clock: "The clock is internal/trigger's engine, the
one the gateway's dun_loop … runs on" (dund/schedule.go:36-37); dund
outlives engines and clients by design — "dund outlives both, and is what
starts an engine again on a command" (dund/schedule.go:29-30).

Behavior (docs/sessions.md:1757-1790): plan-file fields `watch:
<command>`, `every:`, `on change:`; the host runs it every interval (10m
unless given; 10s at the least) and compares its output (stdout of a run
that exits 0) with the last; when it differs, the step's worker is told
and woken — `[dun] <plan> step N: watch changed by dun`, then the on-change
text, the command and the output's tail; the first run is the baseline and
tells no one. Runs are `bash -c` in the plan's folder, 60 s, 256 KiB cap,
kept under `.runs/<key>/` with `state.json` (plansvc/live.go:45-53); two
failures back the automatic triggers off (1m…6h); "Pause stops the
triggers; Poke runs it anyway" — the person's "Check now" is
`POST /plans/living/poke {session, key}` (acpgw/living.go:13, 226), which
is the trigger's `Event.Force`, "run it even paused (a person's poke)"
(internal/trigger/engine.go:77-85). The tracked-step model already names
the watch as a move: `MoveChecking = "checking" // a watch: on it, which
dun runs and wakes the owner on` (proto/planasks.go:174).

So a watch is host-side state on the trigger engine; the session is woken
by message, never by a loop inside itself. A dev piece that put a watch
in the session would re-derive what is built, against the grain of the
one-engine design.

## What the dependent dev pieces take from this

The four drafts (durable ask + `dunctl ask --step N`; answering an ask on
a step; a watch on an externally blocked step; the desk Asks inbox) name
files and titles that predate the passes above and do not match base:
there is no `internal/harness/asks.go` or `askctl.go` (the store is
`internal/plansvc/asks.go`, the engine half `internal/harness/planask.go`
+ `cmd/dun/planask.go`, dund's `internal/dund/planasks.go`);
`dunctl ask` has no `--step` and by design there is no `dunctl plan ask`
(docs/sessions.md:1660-1663 — a step ask is raised in the plan file); the
watch machinery is plansvc/live.go + dund/live.go + acpgw/living.go +
internal/trigger; the desk's Asks view is `desk/src/plans/` (plans.ts,
AskCard.tsx, PlansWin.tsx, askcopy.ts), not `desk/src/asks.ts` or
`tiles/AsksTile.tsx`. Re-ground each against base before dispatch, and
check each PSA clause against what is listed above as delivered — each
clause deserves its own test run, not a new tile or store.