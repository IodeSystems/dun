# Asks: a prepared briefing, a conversation, a queue (Carl 2026-12-17)

What the person gets when an agent needs them, and how it is made.
docs/decisions.md "Asks are briefings, made by a sub-agent" is the
decision; this is the design.

## What was wrong

"Waiting on you" overloaded the person with disparate decisions in a row,
each with narrow options and no context: ten PRs listed as a
multiple-choice, a question that only makes sense inside the session that
asked it. And the ask stopped the session that asked until the person dealt
with it.

## The shape

**An ask is a plan step owned by a sub-agent, not a call that blocks the
main agent.** When an agent needs the person (a decision, input, an
approval), it does not ask in its own turn. It adds a step to its plan:

    ## <id> [!] <the decision, in a line>
    reason: the person decides; its owner briefs them
    ask: <what the person must decide>
    delegate: spawn
    done when: the person decided (the decision and why are in the step)

and goes on with the work that needs no answer. Steps that need the
answer are `blocked by:` it. The same holds for a proposal (`propose`):
the artifacts and their use are a step a sub-agent prepares and holds.
An artifact is a link at its version or a text with a name and a MIME
type (`--mime text/markdown`; none given: its name's extension's), the
type the desk draws it by (docs/plan-format.md "Proposals").

**The sub-agent researches first, then briefs.** The step's owner is a
spawned agent (a hosted session, `delegate: spawn`). It reads the plan,
the files and links the question touches, and compiles a briefing before
anything reaches the person:

- tl;dr: the decision in two lines;
- the options, each with pros, cons and risks;
- its recommendation and why;
- the links and files that matter (paths, PRs, issues, runs).

The ask tool refuses a briefing without these (checkAsk's wording rules,
extended), and refuses a bare list of choices over many items: ten PRs are
one item, "triage these ten: here is what I would do with each", approved
or discussed as one.

**The person talks with that agent.** Opening an ask is a chat with its
owner, the briefing on top, the files and links beside it. The person can
discuss, refine, redirect, ask for more context; the owner answers from
its research and updates the briefing. When the owner judges it resolved,
it closes the step with the decision and why (`done when` met); the
parent's blocked steps unblock and the parent hears the decision as a
message. A proposal's approval stays the person's own act (the protected
step, docs/decisions.md "propose: the approval is the protected step"):
the owner can close a discussed proposal only as approved by that act, or
as withdrawn.

## Waiting on you: a list and a queue

- The menu bar shows Waiting on you: the count and the list.
- Clicking it opens the queue at the next item: its chat, prepared. When it
  closes, the next one opens, prepared the same way. "Later" moves on
  without closing it.
- Order: what blocks the most work first, then the oldest; a plan's asks
  together, so related decisions come in a row.

## An ask is a blocker node (Carl 2026-12-18)

Carl: "in the DAG world, a proposal or question tends to be a blocker for
the current item. We implement that with a shortcut by making a subagent
chat wait for the resolution, but if we were to draw it out, it would
pause the subagent chat, and then wait for the resolution of the item",
and "Which works well with the existing plan system where plan items are
owned by subagents."

A question or a proposal is a node in the plan, `[!]` with `blocked by:
you`, and the item that needs its answer `needs:` it:

    step 3 (owned by c) ── needs ──> [!] Approve release-note v3 for #dun
         |                                     (blocked by: you)
    c's chat pauses                    you resolve it in its window
         ^                                     |
         +─────── c is told (one hop) <────────+
                  c decides: done, or change (revise, ask again)

- **The blocking call is sugar for this.** `ask_user`, `dunctl ask` and
  `propose` add the node under the caller's current item, pause the
  caller's chat, and resume it with the node's resolution as the call's
  result (the "virtual tool call"). It is the same as the caller writing
  the node itself and ending its turn.
- **The wait is an edge, not a running call.** A paused chat can be
  stopped, updated or moved, and the edge still holds. A restart has
  nothing to cut and nothing to reimport.
- **Main agents and sub-agents alike.** The node goes under the item that
  needs it. Only that item waits; the agent's other ready items go on. The
  owner is simply the agent whose item is blocked. Plan items are owned by
  sub-agents already, so for a delegated step that is its sub-agent.
- **Discussion is with the paused agent.** Typing in the item's window
  gives that agent a turn (to answer, research or revise), and the node
  stays open. Only the person's answer, or their approval click, resolves
  it. A proposal's approval stays the person's own act.
- **A briefing that needs research is a node of its own,** a step that
  feeds the ask node, delegated when that pays. This is a planning choice,
  not a rule.
- **Resolution follows the ownership chain** (next section). The node
  resolves, its parent is told, and the parent decides.

**The main chat never blocks itself** (Carl 2026-12-18: "why a main chat
cannot make a proposal or ask a question that blocks itself. It
effectively creates a plan node for those instead", "And is notified when
they are resolved", "the ask/propose shouldn't require a cycle, it should
JUST make the plan item for the main agent session", "the agent doesn't
start until the user interacts with it", "One of the predefined choices or
a custom answer, skip subagent inference. discussion, start the agent"):

- The main agent's `ask_user`, `dunctl ask` or `propose` **makes the node**
  in its session's plan from the call's own fields, and starts a plan when
  there is none. It returns at once with the node's id. There is no refusal
  and no round trip ("add a step instead" is gone), and the main agent goes
  on.
- **No agent runs for the node until the person interacts with it.** The
  node holds its question or artifacts, use, briefing and recommendation.
- **Answering resolves the node directly:** a predefined choice, or a custom
  answer typed as the answer (for a proposal: Approve, Reject, Reject with a
  reason). Nothing infers the person's meaning: a custom answer is the
  answer, word for word.
- **Discuss starts the node's agent:** a sub-agent under the main session,
  started from the node's contents, resumed when the item is reopened. It
  answers, researches and revises; it never resolves the node. The person
  resolves it, as above.
- **The main agent is notified on resolution**, one hop, as the node's
  parent: it wakes with the answer and the person's words, and decides
  whether it is done or something changes.
- A sub-agent's call is unchanged: it adds the node under its step and
  pauses that sub-agent until the node resolves.

This replaces "an ask is a plan step owned by a sub-agent that blocks"
(The shape, above) as the model. The shape's steps remain how a planned
main agent writes one by hand.

**As built (2026-12-18).**

- The refusals are gone (`RootAskRefused`, `RootProposeRefused`, the
  harness's and the gateway's `rootPlanned`). A main agent's `dunctl ask`
  (the call clients show as ask_user) and `dunctl propose`, and the
  gateway's `propose` tool, are checked as before (checkAsk, CheckBrief,
  CheckProposalBrief), then write the node.
- An ask's node is a step `[!]`, `blocked by: you`, with `ask:`,
  `options:`, `recommend:`, `why:`, `tldr:` and `see:` from the call's
  flags (plansvc `AskNodeStep`). Each option's detail, pros, cons and
  risks go in the step's body. Its done when is `the person answers the
  question` (`AskNodeDoneWhen`). A proposal's node is the proposal step it
  always was. A planless session's first node starts a plan, with the goal
  `Questions` or `Proposals`.
- dund keeps the node as the person's ask, with the call's briefing whole
  and `node: true` on the record. The call returns at once with "Added as
  step N …". For a proposal it is the `{id, status, step}` JSON first,
  then that line. In history the call stays a bash call: it asked no one
  in the chat.
- The answer is dund's one answer path (`/plans/answer`). A choice, the
  person's own words (word for word), Approve, or Reject with or without a
  reason. It closes the node: done, or dropped when rejected
  (`AnswerCommands`, the `Node` case). The main agent is woken once by the
  resolution's notice, `[dun] step N ("…") answered by you` (One wake for
  every resolution, below), with the answer and the person's words.
  Answering starts no agent.
- Discuss is the discussion sub-agent (One discussion per item, below):
  one per node. It never answers, approves or closes the node on its own
  judgment. It records the person's answer in their words, which closes
  the node (A question's discussion, below).
- Two cases still ask in the turn. One is a session with no dund to keep
  a node (no `PlanAskLink`): there is no one else to keep it. The other is
  an ask step's owner, which asks the person itself and waits. A plan
  owner a session spawned asks that session (Owner first, below). A
  `--multi` ask at the root is refused, because a node takes one answer;
  ask one choice instead. An option with a comma in it is also refused,
  because `options:` is a comma list.
- **Where the node shows** (Carl 2026-12-18, on a desk with an older
  dun-acp, v0.26.0-rc.2.dev.548, built before the node: "Main triggered an
  ask, I responded to it, and the response went to the mainthread, and the
  ask remained -- I thought we wanted for mainline requests to get
  subagents handling them - and the question would render well there (it
  seems like it's jammed at the top, floating over progress, that's
  annoying too)"). That build still asked in main's turn. With the node,
  main's chat holds no request: the node is one quiet line in its log
  where it was asked ("Asked you: … · open"), and its node in the plan
  card, the ask's card under it (dun acp's plan entry names its step,
  `_meta.dun.step`, entryMeta; "The plan is one card in the chat"). The
  composer's plan button pins no question: an in-turn one is a line of
  the log, and the icon's dot. An ask node's entry reads
  "Waiting on you: <question>", without the node's fixed reason
  (`planfile.AskNodeWhy`). Typing in main's composer stays a message to
  main. Tests: desk `plans/rootask.test.tsx`, Go
  `TestAskNode_AnswerResolvesWithNoAgent` and `TestPlanBlockedMeta`.
- The prompts say that the call makes the node: `flowAsk`
  (harness/profiles.go) and the plan strategies (plansvc/strategies.go).
  Delegating an ask step (`delegate: spawn`) stays available for an ask
  whose briefing needs research of its own.

## The ownership chain: each hop decides for itself (Carl 2026-12-18)

Carl: "We need some sort of ownership chain to notify the parent of the
resolution", then "a->b->c (c done, b gets notified and b determines if it
is also done or needs to change)".

Every item (a proposal or an ask) carries its chain: the item, its owner,
the step the owner was spawned for, that step's plan and its owner, then
that owner's own step in the plan above, up to the root.

    a  main agent: plan P, step 3 delegated
    └ b  step 3's owner (it holds the item; you discuss it with b)
        └ c  a discussion sub-agent, or a sub-step's owner

The rules:

- **Notice goes one hop, to the direct parent.** When c is done, b is told,
  and only b: never a, and never a skipped level.
- **The parent decides for itself.** b reads c's outcome and decides whether
  its own step is now done too (then a is told, by the same rule), or needs
  to change (b revises, re-asks or re-delegates, and a hears nothing yet).
  dund never closes a parent's step for it.
- **Resolution is a recorded fact.** The person's answer (approved v3,
  rejected, picked A, withdrawn, with their words) is kept on the item by
  dund. It is not left to an agent's later message. The owner is told it;
  that the owner was told is what the chain guarantees.
- **A missing link is skipped only in delivery.** If the one to tell is
  gone (ended, cannot resume), its parent is told instead, with the item,
  the briefing and the transcript of the one that is gone, and decides
  for both levels. A resolved item is delivered this way by itself.
  An unresolved item whose owner ended waits for the person, as under
  "Stale asks".
- **The desk shows the chain** on the item, one quiet line, each link
  opening its chat: "held by sub-agent 4 · for step 3 of api · Write the parser".

## Owner first (Carl 2026-12-28)

Carl: "one agent that launches another is in charge of it, and limits its
tools and is in charge of its approvals, asks and proposals"; "the parent
should effectively have full control, so if the child needs something, it
asks the parent". docs/notes/coordinators-and-asks.md, increment 4.

- **A spawned owner's ask is a record, addressed to its spawner.** A
  session spawned with `delegate: spawn` or `dunctl plan spawn` asks as
  any session: `dunctl ask`, `dunctl propose`, a plan file's `ask:` each
  make one `plansvc.Asks` record (peer op `plan_ask`), the one store with
  the one answer path. dund sets its `To` (`proto.StepAsk.To`) to the
  spawner, from the registry's `SpawnedBy` (dund askup.go). `To` empty is
  the person.
- **The spawner's notice names the ask's id** (`ask:pa7`;
  `plansvc.AskNotice`): `<child> asks: step N: <question>` with its
  options, or `<child> proposes: <use>` with the artifacts, then how to
  answer it: `dunctl answer pa7 --choice/--note/--approve/--reject`, or
  `--forward "<why>"`. A message whose text names `ask:pa7` answers it in
  the message's words. Any other message is a message: it answers
  nothing.
- **Only `To` answers.** dund refuses an answer from any other session,
  and from the person while `To` is a session. The first answer takes the ask
  (`Asks.Take`); a later one is refused, naming the ask. The answer is
  typed as the person's is (`proto.PlanAnswer`: approve, reject, choice,
  note): an approval answered done is `--approve`, what is missing
  `--reject --note`. Its words name the spawner, not "you"; the paragraph
  dun writes on the step says `Answer from <name> …` (display only).
- **Forward changes `To`, nothing is copied.** `--forward` sends the ask
  up the forwarder's own chain: its spawner, else the person. The record
  stays the child's, so the person's approval binds it and moves the
  child's step, and the child reads `dunctl propose --status` on its own
  id.
- **Only the person approves an irreversible act.** dund refuses a
  session's approval of a proposal: it forwards it, or rejects it with
  what to change.
- **Only the person answers an ask that waits on them** (decided
  2026-12-30, Carl may veto). dund refuses an answer from a client inside
  a session to any ask with no `To`, a plain question too
  (`PlanAnswerFrom`, insession.go): the answer would be recorded as the
  person's. An agent that decides for the person closes the step with an
  account (decided for the person, F13). A session answers or forwards
  an ask that waits on it over `ask_answer` (owner first), as before. A chat's reading of the person's words (`interpret`) is
  refused while the ask waits on a session.
- **A hop is passed over on events only:** forgotten (`Forget`), paused at
  its budget (`budgetTrip`), its engine did not start (`ensureRunning`).
  The ask goes to the next hop up, the person at the top, its `ToWhy`
  naming who was passed over and why (`<name> is gone (<why>)`). A hop
  that is slow keeps the ask, shown as waiting on it (below), so it is
  never unseen. The notice is the scheduler's waking notice
  (`planHost.Tell`).
- **The step's `blocked by` names who has the ask.** Sent to the
  spawner, the engine re-blocks the step on it by name (`plansvc.BlockOn`):
  `blocked by: dun:main`, the row reads `waiting on dun:main`. Each move
  (forward, pass-over) sends the engine the control `plan-block`; it reads
  who has the ask from the record (`ask_record`) and re-blocks on them,
  `you` for the person. dund lists no ask kind on a step whose ask waits
  on a session (`plansvc.Listing`).
- **It is not the person's until it reaches them.** An ask with `To` a
  session is not in Needs you, Waiting on you, the badge or a push
  (host model `Derive`, desk `plansNow().elsewhere`, gateway
  `waitingItems`). It shows in Your asks, `(waiting on <name>)`, and on
  its plan's card under Waiting on others: `Waiting on <name>`, with
  `ToWhy`, and no answer bar. Forwarded to the person, it joins their
  queue.
- **A step whose ask waits on a session stays open.** The engine reads the
  record to close a step (`plansvc.CloseRule`, peer op `ask_record`), not
  its plan file: such a step cannot close, and unblocking it does not take
  the ask back (`StillOpen`). A root closes on its approval in the record,
  the spawner's or the person's (`RootRule`). A step asked of the person
  may still close unanswered: its asker decides it (`AskDecided`).
- **A sub-agent is unchanged in kind:** its `dunctl ask` and `dunctl
  propose` go to its parent session as a notice (`plansvc.ParentAsk`,
  `ParentPropose`; harness parentfirst.go), answered with `dunctl agent
  tell`, forwarded with the parent's own ask or propose.
- **The child's side.** The call prints at once, saying where it went.
  The child blocks the steps that need the answer and goes on with the
  rest (`plansvc.ParentProposed`, the owner's prompt). The answer arrives
  as the person's does: the control that unblocks the step, then the
  message. A failure to deliver it reaches both: the answerer in its
  reply, the asker by a notice.
- **Still to the person.** A plan owner the person spawned (`SpawnedBy`
  `you`), a session no one spawned, and an ask step's owner: its spawner
  forwarded the question when it delegated the step (Carl 2026-12-28,
  "agreed.").
- **The spawner's record is dund's registry only.** `.owner.json` keeps
  the root, the ask flag and the words sent; `by` and `by_name` are read
  in an old file and never written. The owner's prompt names no spawner.
  The gateway names an ask owner's parent from `SpawnedBy` (`joinAsks`).

## Your questions and requests: the other direction (Carl 2026-12-18)

Carl: "just like we have waiting on user we will track user asks.
Frequently, asks are rapid fire and their resolutions get muddled and
lost, but tracking asks and a condensed answer that can be subagent
chatted and the answer can be clarified and more asks can be interpreted
would be great"; "It's like questions or requests"; "I frequently have 4
sessions open with plan nodes each and I lose track of my base asks, and
in process questions and requests come up a lot."

Waiting on you is what agents ask the person. This is the mirror: what the
person asks agents, tracked the same way.

| the person sends | mirrors | resolved when | its condensed resolution |
|---|---|---|---|
| a question ("why is CI red?") | an agent's question | the agent answers it | the answer in a line or two, with its sources |
| a request ("fix the plan sheet") | an agent's proposal | the work is done and the person accepts it | what was done, with links to commits, steps, sub-agents |

- **Only what needs tracking is an item** (Carl 2026-12-28: "I can
  understand large asks, and questions that need significant answers or
  take research to keep track of them, but not every statement needs a
  confirm that it is resolved, sometimes, it's just refinement."). The
  main agent decides, at its one recording call, by what the message asks
  of it: a request for work (it has a done when), or a question whose
  answer is significant or takes research, is an item, with Accept at the
  end. A greeting ("hello, how are you"), thanks, a small statement, a
  question the reply answers: a reply, no item, nothing to confirm. A
  refinement (a follow-up that adjusts an open item: "make the header
  smaller") folds into that item (`--refines`), no new item. Before, the
  rule was "record what each message asks": "hello, how are you" became a
  question, answered, then an amber "check" row in Needs you waiting on
  Accept.
- **Each is an item that quotes the person's words.** One message may hold
  several ("why is CI red, and fix it" is a question and a request, linked
  so the fix cites the answer); a message that only refines an earlier item
  updates that item, it is not a new one.
- **One state:** heard, working (linked to the plan steps or sub-agents on
  it), answered or done, then accepted, or dropped. Each item has exactly
  one current resolution, which is what keeps rapid-fire asks from getting
  muddled.
- **A request goes through the plan.** Its work is plan steps owned by
  sub-agents (unitary steps, scope through the DAG); the request is their
  root. A question is usually closed by its answer alone.
- **Discuss on an item** opens a sub-agent scoped to it, as for an agent's
  ask. It clarifies or sharpens the resolution. A new question or request
  that comes up there, or anywhere in the work ("in process questions and
  requests come up a lot"), is a new item linked to where it came from,
  never folded into the old one.
- **The person has the last word on interpretation.** Splitting messages
  into items is the agent's judgment, so each item shows the exact words it
  came from, and the person can merge, split, re-word or drop items.
  Accepting a resolution (or reopening the item) is the person's act, as
  approving a proposal is.
- **Across sessions.** "Your asks" lists every session's items, filterable to
  one chat and its sub-agents, beside Waiting on you. Its count is on each
  session, as the waiting count is. The list is what to come back to with
  four sessions open: what you asked, where each stands, and its answer.
- **The root ask list** (Carl 2026-12-28; docs/notes/coordinators-and-asks.md).
  Your asks is the flat list of asks every plan grows from. Each ask is
  tied to its root session, the coordinator: the last of its chain (the
  sessions above the one it was heard in, nearest first), else the session
  it was heard in. The desk groups by it, so an ask heard in a spawned
  session or a hosted sub-agent sits under its coordinator; "Archive
  answered" on a group archives the answered items of that coordinator and
  every session under it. An ask's steps (`steps`) are its edges into the
  plan: step ids of the plan of the session it was heard in. No other
  store.
- **Recorded live.** The main agent records each item as it reads the
  message (one tool call for a message that has items; none for one that
  has none), so the list is current. An interpreter
  pass afterwards was the alternative: cheaper, but it lags and adds a
  second reader of the person's words.

**Done when** (Carl 2026-12-18: "I suppose those asks have a done when,
right? Like, done when merged and deployed on prod"):

- Every item has a done when: the condition that makes it done. A request's
  is concrete and checkable ("merged to dev and deployed on prod"); a
  question's is "answered" unless said otherwise. The main agent writes it
  when it records the item, from the person's words, else from the
  project's default (a setting); the person can edit it.
- Done means the done when is met, with its evidence linked (the commit,
  the CI run, the deploy check), not the agent's say-so. Until then the item
  says how far it is: "working · merged, not yet deployed". It is the plan
  steps' done when, one level up: a request is met when its steps' are and
  its own check passes.
- Accept stays the person's act after done.

**Archive, and the journal** (Carl 2026-12-18: "do we have a way to
archive them?", "I would like to be able to quickly review and search
archived asks as well. It would be a good daily journal"):

- Accept archives an item; Drop archives it marked dropped. "Archive
  answered" clears a session's (or the whole list's) answered items at
  once. Nothing archives itself.
- Archiving a session does not archive its open asks: they stay in Your
  asks until accepted or dropped.
- **Archived is a journal.** The archived view is grouped by day, newest
  first: each item is the person's words, its kind and its condensed
  resolution, one line each, with its session. Reading a day is reading
  what was asked and what came of it.
- **Search** covers the words, the resolutions and the session names,
  archived and open alike. Reopen brings an item back with its history.

Mockup reviewed (the list, one question): the shape holds.

**As built (2026-12-18).**

- **The store.** dund keeps every session's items in
  `<dund dir>/your-asks.json` (internal/yourasks; state, not config),
  through restarts. An item (`proto.YourAsk`): id (`ya<N>`), the session
  it was heard in and its chain (a hosted sub-agent's parent, a plan
  owner's spawner), kind, the person's words, the message they came from
  (id, time, its whole text) and the later messages that refined it, its
  done when, progress and evidence, one state, the resolution, sources,
  the steps and sub-agents on it, came from, merged, every change in its
  history (when, the state then, `agent` or `you`, what), and when it was
  archived. Forgetting or archiving a session touches none of it.
- **Two ways in, one each side.** The engine records over the peer link
  (op `your_asks`: adds and sets, or the session's open items); the
  person acts from a client (`proto.YourAsks`: list, accept, drop,
  reopen, archive_answered, reword, split, merge, done_when), which the
  gateway serves as `GET`/`POST /asks/yours`, each item with how the desk
  opens its session. Accept, drop and reopen are unforgeable as a
  proposal's approval is: no state the agent sets reaches accepted or
  dropped (refused whatever its words), an archived item refuses the
  agent's changes, and a client inside a session is refused the person's
  operations (`inSession`).
- **Recording** is `dunctl asks add` (one call per message that has items, `--ask` once
  per item with its `--kind`, `--refines <id>`, `--from <id|#N>`,
  `--done-when`), `dunctl asks set <id>` (`--state`, `--resolution`,
  `--source`, `--step`, `--agent`, `--progress`, `--evidence`) and
  `dunctl asks ls`. The words are checked against the person's last six
  messages (case and spacing aside) and the item keeps the message they
  are in: an `--ask` that is not their words is refused. A sub-agent's
  call is refused; the main agent's prompt has one rule for it
  (`plansvc.YourAsksLine`), only where dund keeps the items.
- **Done when.** A question's is "answered". A request's is required:
  the call's `--done-when`, else the project's `asks.done_when` (dun.json,
  the user's then the project's layers), else the call is refused. Done
  is that done when met: every step on it of the session's plan done
  (their own done whens), and a `command` in it run by the engine and
  passing; its evidence is that run, the steps, or `--evidence` given;
  dund refuses done with none. Until then it stays working with
  `--progress`. The person's edit of a done when stands against the
  agent's, and moves a done item back to working.
- **The person's acts tell the agent** what changes its work: a reopen
  wakes the session ("reopened by you … work it again"); a drop of an item
  not yet answered or done rides its next turn quietly. (2026-12-19:
  Accept and the corrections are told too, below.) Archive answered
  tells nobody. Archive answered
  archives answered questions only: a done request is for the person to
  check.
- **The desk** (desk/src/yourasks): the Plans window's Your asks (Open,
  Archived, All), filtered to a chat and its sub-agents from its window's
  "Your asks N"; one item's window; the journal and its search in the
  page (every item is read, so the search needs no round trip). A
  sub-agent's items are grouped under its parent's session. (2026-12-28:
  the side bar's section went in phase h; its foot's one line, "Your asks
  N" or "Your asks: none open", opens the window. An item has "‹ Your
  asks" back to the list it came from; Accept, Drop and Reopen return
  there, the row in its place with its new state until the person leaves
  the list; docs/product.md "One surface for each thing".)
- **Discuss on an item**: built 2026-12-19, below.

**As built (2026-12-19): discuss an ask, and the phone.** Carl: "Your
asks UI on mobile is very bad. Also, when reviewing an ask, it should
also have the chat interface (lazy subagent off of the parent session
again) - to allow the user to discuss, refine, or correct it. Owner convo
gets notified of the correction or confirmation (if any)".

- **One machinery, a second key.** The plan items' discussion (One
  discussion per item, below) is keyed by its step; its key now covers
  one of your asks too: `yours:<id>` in the sub-agent's record
  (`agent.json` `discuss`), `_dun/discuss {sessionId, yours, start}` on the
  bridge, the control `discuss {"yours"}` on the engine (harness
  `discussyours.go` `DiscussYours`). A plan step's id never starts so.
  One sub-agent per ask, of the session it was heard in (its owner),
  found again when the ask is opened again, after a reload of the desk or
  a restart of the engine. The desk's pane is the plan items' own
  (`plans/Discussion.tsx` `ItemDiscussion`), the ask the first item of
  its chat (`head`, below).
- **The ask's page is a chat** (Carl 2026-12-26: "The ask itself should
  be an item in the chat history"): the bar, the discussion's log (the
  page's one scroll), the composer at the bottom. The ask, with its
  actions, is the log's first item, drawn in the log
  (`ItemDiscussion`/`SessionTile` `head`) before the discussion exists
  too: the first send starts it in place. Read up past it, the bar names
  the ask in one line, and a tap scrolls back to it (the TUI's head bar,
  `internal/tui/tui_view.go` `scrollOverlay`: shown only once what it
  names is out of view). A re-word is not an event with a place in the
  discussion, so the item is the current words; an archived ask has no
  chat and the page scrolls.
- **Lazy.** Opening the ask looks its discussion up (start false) and
  starts nothing; the person's first message (or Discuss) starts it, the
  message its first. An archived ask has none: reopen it first. The
  owner's chat is loaded to ask (as the queue's is), not shown.
- **The first message shows at once** (Carl 2026-12-28; docs/decisions.md
  "A discussion's first message shows at once"). At send, in the same
  render: the composer clears, the log shows the brief's line still to
  come ("Brief · starting the discussion…") and the message, marked
  "queued: starting the discussion…". The message is queued under the
  chat's pending key (`store.queuePending`), the same queued item a
  session's queue has, kept on this device the same way (keptqueue.ts):
  a reload shows it and starts the discussion with it. Once the
  sub-agent's session is in the desk, the message moves into its queue
  as the same item (`store.adoptPending`) and is delivered as any queued
  message; the pending chat stays on screen until then. A start that
  fails keeps the message, says why, and offers Retry on the right.
- **The first message is the discussion's first** (2026-12-28, for
  veto; docs/decisions.md). The desk passes it in `_dun/discuss` as
  `say`; the engine starts the sub-agent with it as its first user
  message, no kickoff turn, and answers `said: true`. The desk sends it
  nowhere else: the queued item leaves the pending chat once the
  sub-agent's log shows it. An engine that does not answer `said` gets
  it as before, through the child's queue.
- **Its brief is the item**: the words, the message they came from and
  its refinements, the state and progress, the done when, the condensed
  answer, the evidence, the sources, the steps on it; what to do: answer
  about this ask alone, research first, suggest a change, never accept,
  drop, reopen or close it.
- **It suggests; the person applies.** `dunctl asks suggest [<id>]
  --words --resolution --done-when --why`, from that discussion alone and
  for its ask alone, is kept on the item (`proto.YourAsk.Suggestion`, one
  at a time) and changes nothing of it. The item shows "suggested in its
  discussion: <why>" with what would change, Dismiss on the left and
  Apply on the right (`apply`, `dismiss`: the person's operations, refused
  from inside a session as the others are). Applied, the words, condensed
  answer and done when are the person's (a done when by you; a done item
  goes back to working). Its other `dunctl asks` calls and its `dunctl
  propose` are refused with the suggest form: it cannot accept, drop, set
  or close the ask; accept, drop and reopen stay the person's alone.
- **The owner is told once, one hop** (dund `yoursNotice`): their
  confirmation (Accept: "your ask ya3 … confirmed", quiet, it asks
  nothing more) and their correction (re-word, done when, a suggestion
  applied: "your ask ya3 corrected", with what changed from and to, and
  waking the session; split and merge now wake too). Each carries the
  person's own words: what they typed in the ask's discussion (the desk
  sends them with the act, `said`), each told once (`said_told`). Nothing
  for a suggestion dismissed, a re-word to the same words, or a
  discussion with no act. The discussion reports to nobody: dund's notice
  is the one hop. Archived (accepted, dropped, merged), its discussion is
  dismissed (control `yours-closed`) without a report. A session that is
  gone is recorded on the item (`untold`, shown on it), and the act
  stands. Archive answered still tells nobody: it is a bulk clear, not a
  review.
- **The phone** (`yourasks.css`, `.phone` rules, as the Plans window's).
  Before: the rows kept the desktop's fixed columns (260px and 380px for
  the resolution, 70px for the kind), so on a 390px screen the words
  wrapped one word a line, the resolution ran off the right edge, and the
  journal scrolled sideways; the bar's eight controls wrapped into two
  word stacks; the search box was 60% of the bar with no visible field;
  "Archive answered" per session showed only on hover (never, on a
  phone); the item had 48px margins, a 20px title, and links of 13px text
  to tap. Now: one column (the dot, then the words, the meta line and the
  resolution under them; the journal's kind joins its meta line), the
  bar wraps and drops the title the phone's header already shows, the
  search is the full width at 16px (no zoom on focus), 44px tap targets
  on the bar, the search, the actions; the item at the screen's margins,
  its edit rows wrapping the field above its buttons, the discussion
  below it at least 60% of the screen. Screenshots at 390x844 and 360x780,
  before and after, were taken with the desk's own components in the
  phone's shell.

### A meeting, and an investigation (Carl 2026-12-29, F19)

Intake (docs/notes/intake.md; docs/sessions.md "Intake") adds two kinds
of item, both written by dun, never by the agent's `asks add`:

- **meeting**: the parent record of an intake list. Its words are the
  `intake` line; its step is the list's; its done when is fixed, "each
  of its items is accepted or dropped". `items` is the address of each
  ask the list started or sent to its owner (`ask:ya7`). The asks it
  started are `from` it, so the list shows them under it ("from the
  meeting above"); the item shows each of its items.
- **investigation**: done when its report is in front of the person,
  fixed. `dunctl asks set <id> --state done --report <file>`: dun checks
  the file exists and is not empty, and the item keeps it (`report`, and
  its evidence, "the report: <path>"). Set done with no report is
  refused. The item shows the report, and opens it. A report is set
  once, by the item's own session or the agent on it. dund reads the
  report's findings (F20, docs/notes/improve-process.md): a report with
  none is refused with the format; the item keeps them (`findings`) and
  the folder of the session that set it (`folder`). Each picked finding's
  fix is a request `from` it (`fixes`: the finding), its done when the
  finding's measure; the item shows each fix done or not with its check's
  result. A finding whose `lesson` is in another investigation of the
  person's has `seen`, the first one: its rule change is proposed, and
  the item keeps its outcome (`lessons`: proposed, started with the fix
  ask that adds the line, or rejected), set by its own session only.
  Once the person answers an ask whose subject is the item (a pick, a
  lesson, a meeting's list), its steps stay and it is never merged.
- **Every session's open items:** `dunctl asks ls --all` (op your_asks,
  `all`), each with its session and folder. Reading is open; `asks set`
  still changes only this session's tree's items.

### Not done until a step is (Carl 2026-12-28)

Carl: "I was verifying the ask, and realized it needed to have more
detailed plan with a watch before I considered the ask closed, but the
agents seemed confused about how to continue"; then: "shouldn't it be
that the subagent communicates with the parent in plaintext to get that
result?", "It's more of a systemprompt solve?", "the parent should
effectively have full control, so if the child needs something, it asks
the parent."

**Before.** The item is done ("done · check it"). The person says in its
discussion that it is not done until more work is. The brief named only
suggest and a free note; the parent's notice named the ask "yours:ya3",
not its words, and said nothing to do. The item stayed done.

**Now: prompt words, no new command.** The discussion changes no ask
state. The parent has the commands it always had.

    person ─"not done until X, watched"─▶ discussion
    discussion ─dunctl msg <parent> "The person says ya3 isn't done until X, with a watch: C, every N…"─▶ parent
    parent: dunctl asks set ya3 --state working --progress "<what is left>"   row: working
    parent: plan step N (watch: …, every: …); dunctl asks set ya3 --step N
    step N done ─▶ parent: dunctl asks set ya3 --state done                    row: done · check it

- **The discussion's brief**, beside suggest and the note: when the
  person says it is not done until more work is, tell the parent in plain
  words ("The person says ya3 isn't done until <the work>, with a watch:
  <the condition>, every <how often> (their words). Set it working, plan
  it, and set it done when that is met."). The parent plans the step and
  its watch, not the discussion. It tells the person the ask comes back
  to them to check when the work is done.
- **The parent's notice** of any note from an ask's discussion names the
  ask by id and words (`agent #4, the discussion of your ask ya3 ("build
  the cache"), tells you: …`) and says what to do when the note asks for
  more work: set it working with `--progress`, add the step (with
  `watch:` and `every:` when the person named a watch), set it done when
  the step is.
- **The commands are the parent's**: `asks set --state working` moves a
  done item back (an agent state); `--step N` links the step, so `--state
  done` is refused while the step is open; done when it is.
- The discussion's own `asks set` stays refused (suggest only).

### A watch's status and a deadline on the row (Carl 2026-12-29, F23)

docs/notes/watch-and-deadline.md. An ask's watch and deadline are its
steps' (`--step N`): no field on the item, no other store.

- **The row's meta line** gains, while the item is open, its first linked
  step's watch status line (dun writes it at each run, no model turn) and
  the time left to its steps' earliest open deadline: `2h left`, `due in
  20m`, `deadline passed · escalated`. Listed, not kept (`watch`,
  `deadline`, `deadline_did`, as `waiting` is).
- **An escalation is an ask on the step**, dund's (`deadline` on the
  StepAsk): Waiting on you lists it, the ask card shows it, the row reads
  `waiting on you · step N asks: …`. Its choices: switch to the named
  fallback (recommended when there is one), give it 1h more, drop the
  step; after a switch, keep it (recommended) or go back. dund applies a
  switch or more time; a drop or a going back is told to the owner, which
  makes it. A step closed meanwhile closes the ask.
- **One ask per step.** A step with an open ask already keeps it; the
  owner is told the deadline passed instead.

## As built (2026-12-17)

Where the build differs from the design above, and why.

**The briefing.** `dunctl ask` (and ask_user's MCP schema) takes
`--tldr`, `--pros`/`--cons`/`--risks` (each after the `--option` it is
about, as `--detail` is), `--why`, `--link` and `--file` (repeat). A
`--detail "pros: …; cons: …; risks: …"` maps onto the three, so an older
call that already wrote its tradeoffs that way passes. What is missing is
named in the refusal ("ask_user needs a briefing before it reaches the
person; add … for option "B": `cons`, `risks`; `why` …"), and nothing
reaches the person until it passes (`plansvc.CheckBrief`). A proposal has no options:
`propose` needs `tldr` and `risks` (`CheckProposalBrief`). Many items:
more than 5 options, more than 3 picks with `--multi`, or 3 options or more
that differ only by a number (PR 1, PR 2, …) are refused with the one-item
form (`plansvc.ManyItems`).

**Who asks.** The main agent of a session with a plan (a plan with work:
`plansvc.HasWork`) has its ask and its propose refused with the ask step's
form (`plansvc.RootAskRefused`, `RootProposeRefused`); on dun-acp's
built-in server the same for an ACP agent's `propose`. An ask step's
owner is known by its root's done when ("the person decided",
`planfile.DecidedDoneWhen`), carried in the plan text, so it works the
same on dund and on a gateway (`OwnerControl.Ask`); its instructions get
`AskOwnerStrategies`. The owner asks with a live `dunctl ask`: its own
turn waits, nothing else does; the briefing is also written beside its
plan (`brief.json`, `plansvc.WriteBrief`), so the item keeps it when the
owner stops or ends. The answer is written into its root step as an
`Answer from you` paragraph, and its root cannot be closed before one
(`RootRule`): a decision the person never made cannot be reported as
theirs. A non-interactive session is unchanged (exit 1, decide yourself).

**A session with no plan keeps the direct ask, briefed.** The person is
in that conversation: the question stops a turn they are watching, not
work queued behind it. An ask step there would mean a plan made to hold
one question and a session spawned to ask it, a cost with nothing to
unblock. The briefing rules apply the same.

**Plan-file asks.** A step with `ask:` and no `delegate:` (a kept ask the
agent writes itself) is still allowed at the root: it does not stop the
turn. Its briefing is `tldr:` and `see:` (links and files), optional
there; per-option pros, cons and risks have no plan-file form yet (the
options' `why` is the one line). An ask step with `delegate:` is not a
kept ask (`AsksPerson` false): its owner asks.

**Closing.** The owner closes its root with the decision and why; the
parent's ask step, which needs that root, is done with that account
(`planfile.ApplyX`, "decided: …"), its blocked dependents unblock, and the
parent is told ("The person decided your step N …", `XWord` "decided").

**The record.** `proto.Ask` carries `brief` and `owner` (session, plan,
step, the parent session and its step); over ACP they ride in the
elicitation's `_meta.dun`; the gateway's `/plans` rows carry `brief`,
`owner`, `plan`, `blocks` and `stale`, and `askSteps` lists the ask steps
whose owner has no ask open and will not open one: stopped (its engine
does not run) or ended (internal/acpgw/askqueue.go).

**The desk.** The list is in the side bar (the desk's menu), one row per
item, pinnable (docs/desk-sections.md); a row opens the queue at it
(`plans/QueueView.tsx`). Later lasts the page's life, not stored: it is a
"not now", and the item is still waiting. The order is computed per plan:
plans ranked by their item that blocks the most, then the oldest, a
plan's items in a row (`plans/waitqueue.ts`).

**Stale paths.** Stopped: the item opens the owner's chat, and loading it
(session/load) is what starts its engine again: the same path any desk
uses to bring back a dund session, no separate restart call; its question
comes back with the same id. Ended: the item offers "Hand to <parent>",
which sends the step's parent the question, the last briefing and the
owner's session id, to re-delegate it (a new owner from the briefing) or
answer it. Stale (its plan or step no longer open): "Reopen with <main
session>" sends the session whose plan asked the same. dund does not hand
an ended owner's ask over by itself: whether a question still matters
after its owner is gone is the person's call, and an automatic hand-over
would bring back asks they had let go.


**A call left running with no question (2026-12-18).** Carl's desk showed
a main agent's ask_user ("Asking approval to merge proto#2283") running,
its window saying no question was open. What could leave it so, and what
each does now:

- A refusal (the root rule, a short briefing) ends the call at once with
  the refusal; it is told as the bash call it stays, never as an ask_user
  (`askClient`).
- A restart that did not ask the question again: the next turn's heal
  answers the call and now tells the clients it ended (`tellOrphanEnd`);
  until then the bridge ends it for the desk once the engine is idle with
  no question (internal/acp `orphans.go`, `_meta.dun.ended: "turn"`), and
  a bridge that is new (woken, after a gateway restart) does the same for
  a call its loaded history leaves without a result.
- The engine still waits but the desk lost the form (cancelled and parked
  as text, a gateway restart): the tool window's Ask again raises the
  same question again (`_dun/ask/again`).
- End call ends an orphan too (a call no engine runs), with the reason as
  its result for the model's next turn (`endOrphan`); Stop with no turn to
  end ends the calls left running.
- An agent that is not dun asks in its own interface: the window says so
  and offers Stop turn.

**Answering from the chat, and the queue's lag (2026-12-18).** Carl:
"When viewing Waiting on you, and you respond in the agent chat, the
Waiting on you takes a while to update." What held it, measured:

- A message in the owner's chat while its `dunctl ask` was open was
  queued as a mid-turn message (`Harness.Say`) for the turn's next tool
  result, and the open question is what held that result back: the
  message, the turn and the item waited until the ask's `--timeout`, or a
  week (`ctl.AskWait`). Measured with the engine's ask and a message
  sent while it waits (cmd/dun `TestEngineAsk_ChatReplyAnswers`): not
  answered in the test's 10 s before; at once now.
- An answer from the card: the gateway ends the request at once, but the
  desk read `/plans` again only after `SENT_SHOW_MS` (2.5 s) or the
  queue's `LIVE_MS` poll (3 s); the side bar and the overview, with no
  queue open, after `POLL_MS` (30 s, `FRESH_MS` 20 s dedupe).
- Reads could overlap (the queue's poll, the answer's read, the side
  bar's): one begun before the answer that landed after the newer read put
  the item back until the next poll.
- The owner's close was not part of it for a live ask: its row leaves
  `/plans` when its request ends; what the queue waited on was its read.

Now:

- **A message the person sends while the turn waits on their question
  answers it** (cmd/dun `replyAsk`): their words, as "the person replied
  in the chat: …" (`harness.AskReplied`), never split into picks; the
  engine echoes the message and closes the question (`answered`, by
  `chat`), so every client sees both, the form is withdrawn and the live
  ask leaves `/plans`. Both forms go through the engine's ask (the
  whole-command `dunctl ask` and the socket's), so both take it; a hosted
  sub-agent's session too. The first message is the answer; the next goes
  the usual way (the turn runs again). Only the person's question
  (ask_user's, dunctl ask's): not dun's own (the file-access question), not
  a form (a key is never typed into a chat), not a command or a message
  with images. A question asked as text was already answered so by the
  bridge (internal/acp `submitWith`).
- **A plan-file ask is not answered by a chat message.** It does not hold
  the turn, so a message reaches the model at once; the answer recorded on
  the step (`Answer from you`) is the person's act on the card, and words
  in the chat may be discussion. Its item leaves when the agent unblocks
  the step, seen at once by the reads below.
- **The queue goes on at once** (plans.ts `markAnswered`): an answer from
  the card, or a question that closes after the person wrote in the
  owner's chat while it was open, takes the item out of the queue and the
  side bar's list now; the next item opens. While the step that handed
  the owner its question is open, the queue says "Answered · <owner> is
  closing it" (in the bar, or as the item when nothing else waits, with
  the owner's chat); it is dropped when that step closes, or comes back
  as an ask step when the owner stopped or ended. A read made after the
  mark that still lists the ask unmarks it (the answer did not take).
- **Reads follow the owner's chat** (QueueView `useOwnerEvents`): a turn
  that starts or ends, a tool call that ends, its question raised or
  closed, a message the person sends: the host's `/plans` is read again.
- **One read at a time per host** (`refreshPlans`): a forced read while
  one runs runs right after it (never skipped, never two at once), so an
  older read never lands last. Every view reads the one snapshot.

**Where an ask renders: a card in the chat that asked (Carl 2026-12-30).**
"what I sorta want is an in-conversation card that shows the ask, and
potentially its update history. And clicking on waiting on you, navigates
to the card in the conversation so the user can understand the context
that spawned it. And they are allowed to discuss it, which opens a window
to the discussion of it." "That way, these asks/proposals are nestled
within the chat that spawned them, instead of off in different UI's." "The
'Waiting on You' is an index page that is sorta slow and often out of date
that spans all of the sessions." Then, the same day: "the full ask view is
basically the conversation of that -- and the full ask view has better
header and card collapse -- but the card should have an expanded and a
condensed variant. the full ask view is the expanded one, with a header on
scroll down… the 'Full Ask View' should basically be a lightly customized
chat session view."

This supersedes "off the chat" (Carl 2026-12-18: "asks and proposals CLOUD
the originating session"; docs/decisions.md "Asks and proposals render off
the chat"). What stays of it: the card in the chat is light, and a closed
ask is one quiet line. The graph and the increments:
docs/graphs/ask-card.yaml. Until an increment lands the desk does what the
2026-12-18 rule says; each bullet names its increment.

The case that shows the defect (Carl 2026-12-30). A chat's line read
"Asked you: The main agent wants a sub-agent on google/gemini-4-neon on
openrouter, which dun cannot show the move costs no more (~d… · no longer
asked (answered elsewhere, or the turn ended)". It still offered
"answer", and "answer" opened a second tab of the chat already open. The
line said neither who answered nor that the turn ended.

- **One card, two variants.** Condensed: the light card in the chat that
  asked. Expanded: the Full Ask View. The condensed card expands into the
  expanded one; there is no third view of an ask.
- **Condensed: the light card** (increment a; plans/ChatAsks.tsx
  `AskLine`, tiles/SessionTile.tsx). It sits where the line sits today:
  the log's length when this page first saw the item (a replayed log
  carries no times), the page's memory. One line: what it wants ("Asked
  you: <question>", "Proposed: <title>"), its state, and the primary
  action on the right: Review a proposal, Answer the rest. A click on its
  text expands it too. Built (ChatAsks.tsx `AskLine`, `openLineItem`):
  Approve and Reject are not on the condensed card. An approval sends the
  hash of the text it was shown (askcopy.ts), and a reject says why, so
  both are given expanded, where the text is. Until (b) expanding opens
  the ask in full (`openAskFull`); the chat's live question, the queue at
  it.
- **A closed ask's card is one quiet line** with how it ended and who
  answered ("· you picked A", "· answered by fix-login", "· withdrawn"),
  or "· the turn ended" when no one did; no action. A question the agent
  withdrew reads its closed ask of that question in the chat, by whom
  and what ("· you answered: yes, gemini", "· answered by <session>"), else "· the turn ended"
  (ChatAsks.tsx `withdrawnWords`); one asked again shows once, open. A click expands it
  to its record. Expanding never opens a second tab of a chat already
  open: that window is focused.
- **Expanded: the Full Ask View is the ask's conversation** (increment b).
  A chat session view (SessionTile, ChatPane) with two changes: a header
  that stays at the top on scroll down (the ask's head, its state, the
  answer's actions, Reject left, primary right), and the card as the
  conversation's first entry, collapsible. The conversation is the ask's
  own discussion (Discussion.tsx `ItemDiscussion`, keyed by its step in
  dund's subject map, "One discussion per item" below), or a sub-agent's
  chat for a sub-agent's ask. Discussing the ask is typing there. Its
  resources, links and evidence are tracked as any chat's are (the chat's
  details: Resources, docs/dun-acp.md). It opens in a window beside the
  chat (store `openResource`, artifact/ResourceWin.tsx); nothing is
  written into the asking session's chat. It replaces AskFullView's one
  column (plans/AskFullView.tsx) and the queue's item pane.
  Built (store `openAskFull`, ResourceWin `ResourceTab`): the head is the
  ask's name, its state ("waiting on you", "waiting on <session>", how
  it ended: ProposalEdits `closedLine`) and Fold/Show; the card folds to
  its version line, and the head's name unfolds it and scrolls back to
  it. The answer's actions stay in the card, Approve on the right: an
  approval sends the hash of the text it was shown. A closed ask's card
  shows its record (AskFullView `ClosedRecord`), no answer. Not yet: the
  one column stays for an ask whose chat the desk does not hold, or one
  the listing does not have yet, and for the queue (opened from the
  index, until e).
- **Its update history** (increment f): in the expanded card, each
  revision folded, "revised", with what changed (ProposalEdits), and how
  it ended once closed (ProposalEdits `closedLine`). Built: the Full Ask View draws the proposal
  through ProposalDoc, whose "Revised" rows are ProposalEdits, each
  folded under its head ("Revised by its agent, 09:50: v2 → v3: “…” →
  “…”"); the record of how it ended (AskFullView `ClosedRecord`) comes
  after them, and the head's state says it (`closedLine`). A question
  has no revisions.
- **The title bar's "Waiting on you" goes to the card** (increment c;
  ChatAsks.tsx `AskWaitLine`, `CountLink`): a click scrolls this chat to
  its latest open card and marks it; with several, each click steps to the
  next older one, and after the oldest back to the latest. The card's own
  click expands it. On the phone the same, from the chat icon's menu
  (About): a button in an info row closes the menu as a row does
  (CBar.tsx MoreMenu), and the chat under it is scrolled to the card and
  marked (phone/header.test.tsx).
  Built (ChatAsks.tsx `toCard`): the cursor is the marked card itself
  (askLineMark on the log's `.askLine.waiting`), so a card answered or
  added between clicks needs no index. When the log draws no open card
  (the chat not on screen, or the card older than the log's window), it
  opens what waits. The word and its target are one lookup
  (plans/stepask.ts `waitGo`), so they cannot disagree:
  - an item in the chat's scope, the person's or a sub-agent's: "Waiting
    on you · <it>", its ask (the first, with several);
  - the chat's own request: its ask, else the chat's last message, where
    its card is;
  - an ask the host's model counts that the queue does not list (a stale
    or closed listing): that ask;
  - a step that needs the person: its ask, else "Waiting on you ·
    Reading…" and the step in its plan;
  - a sub-agent waiting on the person (its light asking), its ask not in
    the chat's scope: that ask once listed, else "Waiting on you ·
    Reading…" and the sub-agent's chat;
  - the model says it needs the person, nothing is asked, the turn ended
    (a request of theirs answered or done): "Your turn", the side bar's
    word, no dot; a click scrolls the chat to its last message and puts
    the caret in its composer;
  - nothing waits: no word.
  Never unclickable, and never the queue (Carl's beta, 2026-12-30: "When
  I click waiting on you from the chat tab, I get the 'all done' thing?":
  the model said needs, the queue filtered to the chat had nothing, and
  the line opened it). The line's Review/Answer goes to that item's card
  (`toCard` by its key, the card's `data-ask`), marks it and opens it:
  the live question's form in place, any other's Full Ask View; with
  the card not drawn, the Full Ask View (`openLineItem`); the live
  question, its card in its chat. Nothing in a chat's title bar opens the queue (Carl 2026-12-30): the queue opens from the
  switcher and the index. A `dunctl ask` or `dunctl propose` line whose ask the
  listing does not have yet reads "· Reading…", no act; its act comes
  with the ask.
- **A sub-agent's ask** (increment d, superseded 2026-12-30 by
  docs/product.md "The person works with plan nodes, asks, proposals and
  watches"; docs/graphs/plan-card.yaml). Its conversation is the
  sub-agent's chat, and that is what its Full Ask View shows. The ask is
  never copied up. The sub-agent has no card, row or count line in the
  parent's chat: its ask's card is under its node in the plan card (below),
  and a sub-agent's ask on no node is a card at the place the parent's
  chat first saw it ("Sub-agent 2 asked you: …"). A done or dropped
  sub-agent leaves only its node's state. Built (plan-card increment 1):
  the card "Sub-agent 2: <title>  waiting on you  Open" (plans/subcards.ts,
  ChatAsks.tsx `SubLine`) and the count line "28 sub-agents: 1 waiting on
  you, 2 working, 25 done" (`SubsLine`) are gone; useChatAsks no longer
  leaves a sub-agent's items out (plans/subagentasks.test.tsx).
- **The plan is one card in the chat** (Carl 2026-12-30: "by god, the
  plan viewer on the composer sucks"; docs/graphs/plan-card.yaml). It
  sits at the place the plan was made: after the log's first call that
  made or changed the session's plan (askcall.ts `changesPlans`), else
  where the chat first saw a plan. Not at its last change: a card that
  moves on each change jumps under the reader, and the composer's button
  and the title bar go to it wherever it is. Condensed: "Plan: <done> of
  <total>", its open nodes' states in words ("1 waiting on you, 2
  working"), Show at the right. Expanded, in place: a row per open node,
  its title, its state word on the right (working, waiting on you,
  waiting on <session>, blocked, to do), and, while it waits on the
  person, its ask's card (AskLine) under it; the node's worker under its
  title, folded: "worked by <name> · show work", which opens that
  sub-agent's chat. Done and dropped nodes are one quiet line at the
  card's end, "3 done, 1 dropped", which opens them in place. An ask's
  card under a node is drawn there only, not again at its own anchor;
  the title bar's jump finds it there (`.askLine.waiting`) and expands
  the plan card to show it. The nodes: the host's model's plan for this
  chat (asks/model `Node.plan`, its steps' workers and their states,
  nav/asktree.ts `chatState`), else the session's plan entries (ACP
  `plan`, dun's `_meta.dun`), so the card works with the ask layer
  absent. The composer's plan button scrolls the chat to the card and
  expands it (tiles/Composer.tsx `PlanButton`); it opens no popover.
  Built (plan-card increment 2; plans/PlanCard.tsx `PlanCard`,
  `planAnchor`, plans/plancard.ts, plans/plancard.test.tsx): condensed,
  the head and the nodes that wait on the person, each with its ask's
  card, so the title bar's jump finds them; Show opens it in place, Fold as the Full Ask View's card does. A
  question the main agent asked by a `dunctl ask` in this log stays a
  card at its call: its node in the plan card says "waiting on you" and
  draws no second card. An ask is on a node when it is on its step, was
  handed from it, or its asker is the node's worker (`lineOnRow`). The
  fold's ask node (`[fold-ask]`) is no row. Built (increment 3;
  tiles/Composer.tsx `PlanButton`, plans/PlanCard.tsx `toPlan`): the
  button and its ⋮ row "Plan: 1 of 3" go to the card; the popover
  (`PlanPop`, `PlanSteps`) is gone (plans/rootask.test.tsx).
- **Waiting on you stays the cross-session index, and is fast**
  (increment e; nav/SideNav.tsx `QueueRow`, the chat's details' Needs you,
  the switcher). It reads the same live data as the cards (the hosts'
  models and the one `/plans` snapshot, plans.ts `usePlans`), with no full
  listing when it opens. Each row opens its card's chat at the card and
  expands it. The queue's one-at-a-time walk (QueueView: Next, Later) is
  opened from the switcher only. Built (ChatAsks.tsx `openCard`): the
  side bar's Needs you rows and a row's act, the chat's details' Needs
  you, a review's Discuss and the empty desk's "Answer the first" open
  the item's chat (the asking chat; a sub-agent's ask, its own), its Full
  Ask View beside it, and mark its card once the log draws it
  (`takeWantedCard`); the live question's card opens its form in place.
  On the phone the Full Ask View is the screen: the chat's next draw,
  after Back, marks the card.
  A step item opens its line there: its ask, else its place in its plan
  (stepask.ts `openStepAsk`). An item no listing has: the queue at it.
  The index passes the ask it read (the host's model's) so one /plans
  does not list yet opens all the same. Every other place that opens an
  ask by its id goes the same way (ChatAsks.tsx `openAsk`): the side
  bar's tracked-work rows, a "waiting on you" (stepask.ts `waitGo`), a
  plan's step, the Overview, Your asks, a notification. An open ask
  opens its card in its chat; a closed or unlisted one, its Full Ask
  View alone (`openAskFull`), since the chat marks only a card that
  waits. The card's own expand and the plan card's head open the Full
  Ask View directly.
- **What stays in the chat as it is**: a tool's permission, a form the
  turn needs typed into (a key, /login), dun's file-access question
  (forms/form.ts `isPersonAsk` tells them from the person's question).
  The person's live question (the gateway's `_dunacp/form`) is a card at
  its own log line; a question that holds the turn is answered by its
  request, from the card or the Full Ask View, and the gateway answers the
  turn. Built: its Answer opens its form (FormCard) under the card's
  line, in the log, marked and scrolled to; the form answers the request
  (SessionTile `liveForm`).
- **In the Full Ask View** the card is the conversation's first entry, so
  the chat lines under it do not repeat it.

**Increments** (desk/src paths; each leaves a working desk, its tests and
the walk desk-ask-card's step with it, docs/ux-desk.md):

- **a. The condensed card.** AskLine becomes the card: Reject left,
  Approve or Answer right, through AskAnswerBar; its text expands to
  AskFullView until b. Closed: one quiet line. plans/ChatAsks.tsx,
  tiles/SessionTile.tsx, plans/AskAnswerBar.tsx, plans/plans.css,
  plans/chatasks.test.tsx. Done when, for Carl's case above:
  - a closed ask's card has no answer action;
  - it says how it ended and who answered ("· you answered: …", "·
    answered by <session>"), or "· the turn ended" when no one did;
  - expanding opens the ask's conversation in place: a window already
    open on it is focused, the chat you are in included; opening never
    makes a second tab of a chat.
- **b. The Full Ask View on the chat view.** SessionTile with a sticky
  head slot and the card as a collapsible first entry; the ask's
  discussion or the sub-agent's chat; beside the chat by openResource.
  AskFullView and QueueView's item pane draw it. plans/AskFullView.tsx,
  tiles/SessionTile.tsx, artifact/ResourceWin.tsx, plans/Discussion.tsx,
  plans/QueueView.tsx, store.ts (`openAskFull`), plans/askfull.test.tsx.
- **c. The title bar goes to the card.** A cursor over the open cards'
  anchors, latest first; scroll and mark. plans/ChatAsks.tsx
  (`AskWaitLine`, `CountLink`), tiles/SessionTile.tsx, phone/Phone.tsx,
  plans/askwait.test.tsx.
- **d. A sub-agent's light card.** Superseded (2026-12-30): the plan card,
  docs/graphs/plan-card.yaml increments 1-4.
- **e. The index opens the card, fast.** Rows, the details' Needs you, a
  review's Discuss and the empty desk open the card's chat at the card,
  expanded; the queue is the switcher's only. The index reads
  `usePlans` and the hosts' models, no listing on open. nav/SideNav.tsx
  (`QueueRow`), artifact/ChatDetails.tsx, plans/AskCard.tsx,
  EmptyDesk.tsx, store.ts (`openQueue`), plans/queue.test.tsx.
- **f. The update history.** In the expanded card each revision folded,
  "revised", with what changed; how it ended last. plans/ProposalEdits.tsx,
  plans/ProposalDoc.tsx, plans/AskFullView.tsx, plans/proposaledit.test.tsx.

**Carl's four points on the ask surface (2026-12-17, aw4
i_1ma2d6vx02k9x9r6bpbja4).**

1. *Itemized.* One row per ask, proposal or ask step in the side bar and
   one item at a time in the queue (above). Each names where it sits: the
   queue's line under the head is the plan's goal, the step and the kind
   (`askHead`); Waiting on you's rows and the side bar's tip say the plan
   and the step too ("Launch the beta site · step 5").
2. *The answer box is the composer's.* In the queue the owner's chat is the
   session's own composer, and a message there answers a live question
   (above). The ask's own words (Other…, a clarify's answer, a reject's
   reason) and the phone's ask composer take the composer's keys
   (`tiles/composerkeys.ts`, `forms/MessageBox.tsx`): Enter sends (on the
   desktop), Shift or Alt+Enter a new line, Cmd/Ctrl+Enter sends, Up walks
   the sent messages; what is sent joins the composer's history. Not the
   slash menu or attachments: an answer is words.
3. *The ask over the session that asked.* The queue's item is the ask on
   top of its owner's chat; the ask in full has the chat beside it.
4. *The item in hand is marked in the side bar.* The queue's item (it
   follows Next, Later and an item resolved: `store.queueShows`), an ask in
   full, a plan open, as a session's row already was by its window
   (`nav/SideNav.tsx` `inHand`).

## One discussion per item (Carl 2026-12-18)

Carl: "the discussion of the proposal/ask should be a new subagent under
the originating session. I have a STACK of proposals from a main agent,
and want to have micro discussions with each proposal individually." An
ask step's item is its owner's chat, a sub-agent already. A proposal a
main agent made itself (`dunctl propose`, a session with no plan of work)
or a kept ask of its own plan had the main session as its owner: every
such item was discussed in the one main chat.

- **The first message starts one sub-agent for the item.** In the queue,
  such an item's pane is its discussion: with none yet, the chat's own
  composer ("Ask about this item…", Send on the right), as every chat's;
  the first send starts it, the words its first message, shown queued at
  once (below, "The first message shows at once"). The old bordered box
  with a Discuss link beside it is gone (Carl 2026-12-28: "Why am I
  seeing this shit instead of a composer box?"). The desk asks the session's engine
  (`_dun/discuss`, docs/acp.md; harness `discuss.go`): the engine asks
  dund to spawn a session for it (6e; docs/sessions.md "Discussions and
  artifact chats"), SpawnedBy the session, at its model and grant: its row
  in the side bar's tree, Background while it works, its own window (its
  own session id; an older engine's `<session>.<n>`).
- **One per item, found again.** It is keyed by the item's step in dund's
  subject map, so a second Discuss, the item opened again, a reload of
  the desk or a restart of the engine finds the same one. A stack of N
  proposals has up to N discussions, each only its item's; a session has
  at most `agents.discussions` (4) open.
- **Its brief is the item.** The step's section as the plan has it (the
  artifacts with their links and versions or texts, use, why, tl;dr,
  risks), the proposal's id, the plan's goal; and what to do: answer the
  person's questions about this item alone, research first, revise on
  request, read the person's answer in words and record it (below), never
  approve on its own judgment or say it is approved before the record
  does.
- **The brief is in its system prompt** (Carl 2026-12-27: "chatting has
  a large message that should be loaded as a part of its system prompt
  (and we should be able to see it, but collapsed)"). Every discussion
  (a step's, an item's, an ask's, a review's) gets its brief as the
  system prompt's "# Your brief" section, fixed from its spawn: the
  prefix stays the same on every request of the session, a resume
  included (`--brief-file`, beside its transcript). Its first message is the person's (`say`), or, started
  without words, dun's line "[dun] The person opened this chat.", which
  the desk draws as a quiet line. The desk gets
  the brief once, as the session's first update: a `user_message_chunk`
  marked `_meta["dunacp/instructions"]: {kind: "brief"}` (live from the
  engine's `brief` notification at the spawn; on a reload from the
  history's `brief` item, read from `agent.json`), and folds it to one
  line at the chat's top, "Brief · N lines". A discussion spawned before
  this keeps its brief as its first message, folded as before ("What
  <parent> asked it to do").
- **The item is the chat's first entry** (Carl 2026-12-28, on Waiting on
  you: "all that vertical space is consumed by the question as opposed
  to being an item in the chat, scrollable"). The queue's item (its head,
  briefing, options and answer row) is drawn as the head of its chat's
  log (QueueView `Item`, SessionTile `head`), as an ask's page draws its
  ask: the chat fills the window, the item scrolls away with the
  history, the composer stays at the bottom. Read up past it, one line
  over the chat, "Waiting on you: <item> · Answer", scrolls back to it
  (the ask page's pattern, Discussion.tsx `useAway`). The same for an
  item whose chat is the owner's, and before any chat is loaded.
  AskFullView is one column (2026-12-29, "Closed asks" below): its
  document, then its node's own discussion under it.
- **The pane shows its chat**, not the main chat. A discussion's turn
  ends without a report (dund `noteSettle`). Its parent hears only what
  the discussion sends it: a revision, a reading of the person's words
  (each made by the parent's engine, through dund's `subject_edit`), a
  note (`dunctl msg <parent>`), and its report at the end.
- **Revising** (Carl 2026-12-22; docs/decisions.md "Correcting a
  proposal: revise, withdraw, versions"). The discussion edits its own
  item: `dunctl revise <step or pa id>` rewrites it in place, same id,
  next version, and the edit shows as a row on the card (old → new). The
  parent is told the change. `dunctl withdraw <step or pa id> --reason`
  drops it; the proposal is kept as withdrawn with its discussion and
  shows as one line on its step. A discussion's `dunctl propose` on its
  own item is refused with a pointer to `revise`, and a proposal that
  repeats a pending one is refused naming it, so a revision never becomes
  a second card. An approval names the version shown; a stale one is
  refused with what changed.
- **It reads the person's answer in words** (Carl 2026-12-24; docs/product.md
  "A proposal's answer is read by its own chat"). Whatever the person
  says about a pending proposal ("go", a change, a new target, drop it)
  is the discussion's to read, never the main agent's. Said in the main
  chat, the main agent hands it over: `dunctl discuss <step|id> --say
  "<their words>"` starts the discussion if there is none and tells it the
  words and their message id; the main agent does not act on it. The
  discussion records what it took them to mean: `dunctl interpret --as
  approved|revised|retargeted|withdrawn --words "<their words>"` (revise
  or retarget it first; withdrawn withdraws it, `--note` the reason). The
  engine finds the person's message that holds the words (the
  discussion's chat, then the main chat) and dund keeps the reading
  (`proposal_interpret`) only when the words are among what the person
  sent that session from their own clients (its heard record: their
  messages and their tells to its sub-agents, never an agent's or a
  program's; in memory, the last 50 of a session, so a reading after a
  dund restart asks again). Approved is then their answer through the one
  answer path: the step is done, its note says "approved in words, read
  by its chat: "…" (the person's message <id>)", and the decision in
  plan-asks.json carries the reading (`interpreted`). The parent is told
  each reading (its bubble in the main chat). Words that could mean more
  than one thing are asked about once, in the discussion.
- **A question's discussion answers, revises and tells its parent**
  (Carl 2026-12-28: "subagent for the ask is not clear that they should
  be able to answer the question, modify the question, and notify their
  parent"; docs/decisions.md). Its brief's "What you do" starts with
  three lines, one command each:
  - Record the person's answer: `dunctl interpret --as answered --words
    "<their words>"`. The words are checked as a proposal's are (the
    heard record). dund answers the question through the one answer path
    (`Asks.Answer`). The step's answer line cites them: `you chose
    "SQLite" (in words, read by its chat: "sqlite", the person's message
    <id>)`. Words that name an option are that option. The answer is the
    person's words, never the sub-agent's judgment. Ambiguous words: it
    asks once. It may draft an answer ("Answer it as: …?"). It records the
    draft only after their yes in words: `--words "<their yes>" --note
    "<the draft>"`; the note is then the answer, the yes is cited. A
    document to approve is refused: the person approves it on its card.
  - Change it in place: `dunctl revise <step> --question "…"` (`--option`
    once per option, `--recommend`). The step's `ask:`, `options:`,
    `recommend:` and an ask node's title take the new text
    (`plansvc.ReviseQuestionStep`). dund keeps the same ask at its next
    version, the edit old → new (`PutAsk`; a question revises only a
    question, a proposal only a proposal). The parent is told the delta.
    It never asks it again as a new item.
  - Tell the parent at any time: `dunctl msg <parent> "<note>"`.
    The parent's notice names the discussion and the note, and wakes it.
    The note waits on no answer. The final report still goes.
  The main agent hands the person's words about a question over as for a
  proposal: `dunctl discuss <step> --say "<their words>"`.
- **The answer ends it.** Approve, Reject (and a kept ask's answer) stay
  on the card and work while the discussion runs. dund's `plan-answer`
  reaching the engine tells the discussion what the person decided; its
  reply is its report to the parent ("agent #N's discussion of your step
  S with the person ended … report: …"), and it is dismissed. That report
  and a revision are all the main chat gets. The end's notice waits for
  the sub-agent's tool call in flight: it frees no wait, so a `dunctl
  interpret` whose answer ends the item runs to its end, and the notice
  follows its result (2026-12-28: in the trial the notice cut the call
  short, backgrounded it, and the report was only "Recorded: you chose
  Redis.").
- **Not changed.** An ask step's owner is still its item's discussion; a
  live ask (its question holds its session's turn, and a message there
  answers it) and a stale item keep their paths; an agent that does not
  offer `dun/discuss` (not dun's) shows its own chat, as before.

## Closed asks: kept, shown, discussed (Carl 2026-12-29)

Carl, at step 18 of a plan: "'This ask is answered or cancelled.' is also
stupid, we should be able to see past asks and their answers"; "we should
still be able to discuss with it in case there was a problem or a
mitigation/change"; "each node gets its own agent".

- **One record.** An ask that closes stays in the ask store
  (plan-asks.json `closed`, beside the open ones; plansvc closed.go), as
  it was shown: its question, its document's text or its proposal's
  artifacts at the version answered, its briefing. Its `status` says how
  it closed:
  - `answered`: the person (or the session it waited on) answered it.
    `answer` is the record: `by` ("" the person, else the session's
    name), `at`, `words` (the line its owner was told: "step 18: you
    approved proposal pa80 (…)"), `choice`, `note`, `rejected`.
  - `withdrawn` (its edits say by whom and why), `dropped` (its step
    went with no withdrawal), `decided` (its asker closed the step;
    `account` is the decision).
- **What happened after.** dund's listing adds `outcome` to each closed
  ask from its step as the plan has it now: `status` (todo, doing, done,
  dropped, blocked) and `account`, the line its owner closed the step
  with. A proposal that ran and failed shows its dropped step's account.
- **Kept until its session is deleted.** Closed asks are not cut by age.
  dund drops a session's closed asks with the session (DropSession). The
  desk lists them while their root session is not archived; unarchiving
  lists them again. At most `closedMax` (2000) are kept per host, the
  oldest going first.
- **Listed apart.** GET /plans gives them as `closed`, never as waiting.
  An older host gives none with an answer: the desk shows no history for
  it and says nothing about that.
- **In the desk.** Your asks has a folded "Answered" section per root
  session: the asks put to the person in that session's tree that
  closed (a decided one with its decision record is under "Decided for
  you" instead, below), newest first, one line each (step, question, the answer's
  words, when). A row opens the ask's full view, which shows its record
  directly under the question, the page's first section: who answered,
  when, the words, and the outcome; Discuss, its one action, on the
  right. A closed ask has no bar. An ask with no record says "No record of this ask", only once a read of
  its host's list started after the view opened has ended without it:
  until then, "Reading <host>'s asks…" (a list read earlier may predate
  the ask). An intake
  list's ask (F19) shows its meeting's items under the document, each
  with its kind and state, an investigation's report beside it. A plan
  step whose ask closed opens that record.
- **Discuss, open or closed: the node's own discussion.** Discuss on any
  ask opens its step's discussion child (6e, "One discussion per item"
  above; Discussion.tsx), below the document in the same column. It
  grows from its content on the page's background; the page scrolls, and
  the head and question stay over it. Words selected in the document
  give a "Quote “…”" action: it opens the discussion and puts the words
  in its composer as a "> " quote. The root's chat is not shown or
  written to. One way for asks and reviews:
  the full view's old path, the asking session's chat, is gone. The
  asking session is loaded to make the request (`_dun/discuss` through
  it); an archived one is reopened by that load (opening an archived
  session unarchives it, docs/dun-acp.md). An ask step's owner is a child
  already: its chat is the discussion, as in the queue.
  - An open ask's discussion is keyed by its step, as before.
  - A closed ask's is keyed `closed:<step>`: one per node, found again
    by that key. Its brief is the step's section as the plan has it now
    (its answer paragraph in the body), the ask's id, how it closed, the
    step's status and account. Its first reply starts from the answer
    and the outcome.
  - It changes nothing: `dunctl revise`, `withdraw`, `interpret` and
    `propose` are refused, naming `dunctl msg <parent>`. A problem, a
    mitigation or a change it reaches goes to its parent by message; the
    parent edits the step or proposes again (one dot, docs/product.md).
  - It counts against `agents.discussions` (4), as every discussion,
    and is spawned by the one spawn request (dund subject.go).

## Decided for you (2026-12-29, F13)

The calls agents made that the person could have made. Graph:
docs/graphs/decisions.yaml. Note: docs/notes/decisions.md.

- **One record kind, beside closed asks.** decisions.json, beside
  plan-asks.json in the same state dir (plansvc decisions.go,
  proto.Decision): `id` (dund's `pad<n>`, the gateway's `pagd<n>`,
  numbered by the asks' count, which both files store: OpenAsks starts
  from the higher, so losing either file gives no id twice), `session`
  and `step` (who
  decided), `question` and `choice` (what), `why` (the agent's account),
  `evidence` (paths, links, ids), `at`, `source`, `ask` (the closed
  ask's id, for source `ask`), `reversed` (`by`, `at`, `words`). Its own
  file: a dund rolled back to before F13 rewrites plan-asks.json without
  a field it does not know, and never opens decisions.json. Dropped with
  its session (DropSession); at most `decisionsPerOwner` (500) per
  principal: past it the reversed ones go first, then the oldest. Not
  the person's answers to proposals (`decided`): those are theirs.
- **Its sources.**
  - `ask`: a question its asker closed done with no answer (DecidedFor).
    The closed ask stays, `decided`; the record names it. The step's
    account is the choice. One record per ask, however often it prunes:
    recorded again, it keeps its `at` and its reversal.
  - `brief`: work started on a completed brief (F22, harness
    completeask.go): what the rewrite filled in, why it started without
    a question, the rewrite's file as evidence. The chat line stays.
  - `deadline`: a step switched to its fallback at its deadline (F23,
    `on deadline: alternate`), the switch the engine made. A refused
    switch is not one: it asks the person.
  - `agent`: `dunctl decide --question … --choice … --why …
    [--evidence …] [--step N]`, the agent's own call. Without dund it
    is refused: nothing would list it.
  - An engine records only `brief` and `agent` (peer op `decide`, on its
    own session), at most 6 a minute per session (the peer budget's
    shape and rate, `peerRateMax`: a call a minute is a person's pace,
    more is a loop filling the person's list); `ask` and `deadline` are
    dund's.
- **Listed apart.** dund's PlanList gives the principal's as
  `decisions`, newest first, whatever plan their session has. GET /plans
  gives the gateway's and dund's as `decisions`, each with its session
  as the desk opens it and `spawnedBy`. dund's listing names each
  deciding session (proto.ListedDecision: `session_name`, `workspace`),
  so one with no plan is named too.
- **Reverse: one step, the person's.** The mutation `reverseDecision`
  `{id, words}` (proto.DecisionReverse; dund's DecisionReverseFrom, the
  gateway's taskHub.reverse). The words are required. The person's words
  reach the deciding session as a work item, woken as a person's
  message: PeerMsg `reverses` (the decision's id, step, question, choice
  and their words) with the same in `text` for an older engine
  (plansvc.ReversalText). The engine hands the agent that text
  (harness DecisionReversed): undo or redo what the call led to, and say
  what changed. The record is claimed before the words go
  (ClaimReversal, under the store's lock): a second reversal, while one
  is on its way or once the record is marked reversed, is refused
  before anything is sent, so the agent gets one item. Once sent, the
  record is marked `reversed` (`by`: the principal, `at`, `words`). When
  the message does not go, the claim is given back (a deferred release,
  so a panic gives it back too) and nothing is marked; a dropped
  session's decisions take their claims with them. The claim lives in
  memory: a crash between the send and the mark loses it, and a second
  reversal of that decision can then go. A reversal does
  not count against the peer rate (`peerRateMax`): it is the person's
  message, once per decision, not a peer's.
- **In the desk.** Your asks has a folded "Decided for you N" line per
  root session, above Answered: the decisions of that session's tree,
  newest first, one row each (the question; step and when; the choice on
  the right, or "reversed"). A row opens to its reasoning under it, on a
  quiet background, one open at a time: "Chose:", "Why:", "Went by:",
  and who decided with how it came to be ("parser: its own call"; "the
  agent" when the listing names no session). Then Open: "Open the
  question" for source `ask` (the ask in full), else "Open the chat"
  (the deciding session). Then a box, "What to do instead", and Reverse
  on the right, enabled once there are words. A reversed one says "You reversed it <when>: "<their
  words>"" instead. A decided question with its record is listed here,
  not in Answered; one from a host that keeps no records stays in
  Answered. Walk: ux/walks/desk-decided.json.
- **Refused**, nothing sent or marked: from a process inside a session
  (its environment, an ancestor's, or its engine's process tree: as an
  approval, insession.go); for a decision of another principal's tree
  ("no such decision"); a second time ("reversed already", or "on its
  way" while the first is); with no words. The in-session check is
  dund's, on the caller's process. The gateway's person ops
  (`reverseDecision` among them) rely on the desk token instead: a
  request that carries it is the person's, and a process in a session
  is never given it.

## A review is a proposal (Carl 2026-12-19)

Carl, on unifying the discussions: "Yes. Since a review is basically a
proposal". Plan ask nodes, proposals and your asks shared one discussion
(a lazy sub-agent per item off the owning session, `ItemDiscussion` in
the desk); a session review had its own: Discuss started a whole
session in the reviewed folder (`discussReview`), and the queue showed
it as that session's chat. The wake messages differed too: `[plan ask]
step N …` for a node, a `[dun]` notice for your asks, nothing for a
review.

**As built (2026-12-19).**

- **The same item.** A review's proposal was already an approve ask in
  `/plans` (its items the artifacts, approved by number or rejected with
  a reason on `/plans/answer`, the person's act only). What made it a
  parallel kind was its discussion: that path is gone (the gateway's
  session start, the queue's and the ask in full's chat for it, the
  card's "a session of its own"). What stays special is the review's:
  its engine runs no command, reads only the folder and the transcript,
  and every ask and permission of it is refused; the harness items'
  Report a bug; approval by number.
- **Its discussion is the items' one machinery**, keyed by the review's
  id (`review:<hex>`, harness `discussreview.go`): lazy (opening the
  review looks it up and starts nothing; the person's first message or
  Discuss starts it, the message its first), one per review, found
  again when reopened, rendered by `ItemDiscussion` (the queue, the ask
  in full; Discuss on the card elsewhere opens the queue at it). Its
  brief is the review as the gateway has it (what it reviews, its task
  kind and summary, each item with its cost line, what approving does,
  the transcript's path) and the rules: answer about this review alone,
  research by reading, say how it would word an item, never approve,
  reject or submit, change nothing, report nothing.
- **Its parent: the review's host.** The reviewed session is closed
  (archived: loading it would bring it back) and the review's engine is
  a process the gateway stops with its turn, which no desk can attach
  to. So the gateway starts, on the first message, a session in the
  reviewed folder held as the engine is: no exec, no outbox, the
  review's sandbox, its tree read only and the transcript opened by its
  own `/file` lines (a dun that does not say "is read only" is not
  used). It is never prompted: no model runs for it. Its sub-agent
  inherits all of it (the parent's no exec and sandbox; the session
  scope's read-only tree resolves up the chain), so the discussion
  reads, says, and changes nothing. It is the reviewed agent's, else the
  gateway's first agent that discusses. Its id is kept on the review, so
  a reload, an engine's restart or the gateway's finds the same
  discussion (the gateway loads the host first when it does not hold
  it). docs/dun-acp.md "The session review".
- **The answer ends it**: dismissed with no report (there is no owner),
  the outcome recorded on the review (below).
- **Old pending reviews keep working.** A proposals.json from before has
  no host, and its discussion, if any, was a session of its own: that
  session stays an ordinary one (`discuss` is read, never written). The
  review is listed, approved by number and rejected as before, and its
  Discuss starts the new discussion; a desk from before (which posts
  `{id}` alone and opens the session it gets) is given the sub-agent's
  session to open. Proved by `TestReviewOldPendingKeepsWorking`: a
  proposals.json of the old shape, listed in `/plans`, an old desk's
  Discuss, item 2 of 2 approved, the other review rejected.

## One wake for every resolution (Carl 2026-12-19)

Every item's resolution or correction is told in one shape
(`plansvc.Resolution`), one hop to the owner, a dun notice:

    [dun] <item> <event> by you
    <what was decided or changed>
    Their words: "…" · "…"
    <what follows for the owner>

- **A plan ask node or a proposal** (`AnswerCommands`): `[dun] step 5
  ("Which name?") answered by you` (or `approved`, `rejected`), then `you
  chose "Beta".` (the step's own record of it, with the person's words
  as they wrote them: "and wrote: …", a reason), then `Step 5 is
  unblocked ([ ] todo): carry on with it.` and, for an approval, the
  artifacts word for word. It replaced `[plan ask] step 5 ("…"): you
  chose … Step 5 is unblocked …`, the same words in another envelope.
  The prompts that named it (plansvc `AskedText`, the plan strategies,
  the outbox strategy, harness `flowAsk`) say the new one.
- **One of your asks** (dund `yoursNotice`): `[dun] your ask ya3 "…"
  confirmed by you` (reopened, dropped; `your ask ya3 corrected`; `your
  asks split (ya3)`), what changed from and to, `Their words:` (what
  they typed in its discussion, each told once, and a reason), what to
  do. Its words are as before; the drop's reason is now quoted on the
  `Their words` line.
- **A session review**: its owner is a closed session, so nobody is
  told; the same text is kept on the review (`resolution` in
  proposals.json and `GET /reviews`): `[dun] the project review of
  “name” approved by you`, `Items 1, 3 of 3, <what approving does>.`;
  or `rejected by you`, `Nothing of it is submitted.`, `Their words:
  "<reason>"`.
- Unchanged: the ownership chain's "decided" notices (a step's owner
  closing with the decision), and a plan step's discussion's own report
  to its parent when the person answers its item.

## Contexts and asks: the Asks view (Carl 2026-12-21)

Carl, 2026-12-21: asks get lost across many conversations, and approvals,
documents and discussions each work several ways. The desk gets a simpler
view beside the old one: **contexts** (starting folders), each with its
**asks**. The design and the mockups were scratch (asks-plan.md,
1-asks … 5-phone); this section keeps what was decided and built.
docs/decisions.md "The Asks view: contexts, asks and the agent chain" is
the decision.

### The model

- **Context**: a starting folder, all the person picks before asking.
- **Ask**: one root dund session started in a context. Its words are its
  first message; its title is the session's title, else its first words.
- **Plan**: the session's plan, a DAG (`needs:`), worked by sub-agents
  (`agent: sub`, `dunctl agent run --step`) and plan owners
  (`delegate: spawn`).
- **Deliverable**: what a step produces for the person: a document (a file
  written, a report, an artifact) or a staged action (a commit, a reply, a
  message), approved through a proposal.
- **Discussion**: one lazy sub-agent per item (ItemDiscussion), told to the
  ask's session in one shape (plansvc.Resolution) when it changes anything.

An ask moves through research and planning, then (when complex or risky)
plan approval, then the review and discussion of its deliverables. Its
state is derived from what exists; nothing new is stored:

| State | When |
|---|---|
| needs you | a step of its tree waits on the person: a proposal, an ask node, a live request, a step blocked on them, or one of their asks (Your asks) on a session of the tree |
| working | a plan of the tree is open (a step `[>]`, or steps to go), or a sub-agent runs |
| planning | no plan yet, and its engine is busy |
| done | every step is closed (the plan is listed apart, as finished), the session is archived, or it answered and is idle |

A finished plan (every step done or dropped) is listed apart from the open
ones (proto.PlanListing.Finished, `/plans`' `finished`, the newest
proto.MaxFinishedPlans), so nothing counts it open or as needing the
person, and the done ask keeps its checklist in the plan column. Its
focus, with nothing in focus, leads with what it did: its last words and
the files it made, each openable, the steps not listed twice; on the phone,
where no plan column is beside it, each step too, with how it ended (done,
withdrawn, dropped) and the files under it. "Nothing needs you here." is a
quiet line last (docs/decisions.md "What opens").

### Carl's decisions (2026-12-21)

1. **Contexts are the gateway's Projects** (internal/acpgw/projects.go,
   projects.json), shown as a flat list of folders: the top projects;
   subprojects and project prompts stay, not shown here. An ask whose
   folder is in no project is listed under "Other folders".
2. **Your asks merge into asks.** The migration is a later phase: for now
   an open your-ask (waiting on the person, or answered or done for them to
   check) is one more source of "needs you"; nothing is removed.
3. **An ask's context is the folder it started in.** Agents can be
   launched in any folder, so the view follows the **agent chain**: an
   ask's tree is the root session and every descendant, hosted sub-agents
   (`<id>.<n>`) and plan owners (`delegate: spawn`, the plan's
   spawnedBy), each by its row's SessionSummary.SpawnedBy (increment 6a),
   whatever folder each one runs in.
   A descendant in another folder shows that folder on its row. A
   descendant is never an ask of its own.
4. **"Complex or risky → approve the plan first"** is evaluated
   separately. The Asks view renders a plan-approval step, if one exists,
   as an ordinary step waiting on the person.

### The agent chain per plan node

Carl, 2026-12-21: "The agent chain is important for Plan nodes, since plan
nodes can spawn linked items (deliverables and linked items both need
discussion options)." Each step of the ask's plan carries who ran it
(root, `sub N`, an owner, with its folder when it is not the ask's) and the
items under it, each a row with its own status that opens in place and
keeps the step it came from ("from <ask> · step N"):

- spawned: its sub-agent (the step's `owner: child N`, or a hosted
  sub-agent named for the step), its plan owner (the step's tracked row's
  worker);
- linked: its needs on another plan's step (`<session>#<step>`); that plan's
  ask shows "linked from <ask> · step N";
- delivered: its `files:`, its report, its proposal or ask, and the files
  and links its runner's messages name.

A new ask started from a step is not recorded anywhere yet: it is not
listed under the step (a next phase: record it on the new session).

### Items and their discussions

Carl, 2026-12-21: "Right now, we pull linked files and url-s, I treat
these as agent artifacts that can also be discussed. So, imagine me
asking about a mockup, and for one of the mockups, I want to adjust it,
so I chat with it." And: "Or it references a design document, I should
be able to click on that and discuss with that as well."

An item is anything an agent message links to (refs/scan.ts, as RefStrip
pulls them), listed under the step whose runner's session said it, or
with no step under the ask itself, and marked quietly: **wrote** (the
ask's tools wrote it) or **refers to** (it is only named). Every item has
Discuss; where it goes:

| Item | Route | Covered |
|---|---|---|
| a proposal, an ask, a review | its own card; its discussion keyed by its step (`_dun/discuss {step, ask}`) or review | fully |
| a sub-agent, a plan owner | its own chat, in place | fully (it is a session) |
| a file or link (written or referred to), a report, a step's `files:` | its own discussion, keyed `item:<path or url>` on the session that owns it (harness discussitem.go), kept in the child's agent.json like the other keys | fully |
| a step with deliverables or linked items | the step's discussion (`discussable` now admits a step with files, an artifact, a report, a delegate, a sub-agent or cross-plan needs) | fully |
| a linked plan's step | the owning step's discussion, the item quoted as the first message | fallback |
| a plain step with no items | no discussion; its ask's chat (How it went) | fallback |

Where an edit goes (Carl 2026-12-27, superseding the 2026-12-21 split by
kind): asked in the item's own discussion, the discussion changes the
file itself, in place, with write, a new version, and says what changed,
whether the item is **produced** or **referenced**. The person's request
in that discussion is their approval for that file alone. Anything
beyond it (another file, an act that cannot be undone: publish, send,
delete) is staged as a proposal: its `dunctl propose` goes to the
parent, which proposes it to the person, never done directly; a
`dunctl propose` of the item's own file is refused, naming write. A link
is not changed; the discussion says what it would change. The guard on
a stale version: the engine keeps the file's content sum as the
discussion last read or wrote it, and refuses its write when the file on
disk differs (the parent or the person wrote it meanwhile) or when it
has not read it yet; the refusal says to read it again and change the
new text (harness discussitem.go `withItemGuard`). Only write is
guarded; the brief says never to change it with a shell command. An item
discussion ends with its session; the person's answer on a card does
not end it (it has no card): the next phase gives it an end.

### Owners hear of changes; children ask parents

Carl, 2026-12-21: "parents get notified when their assets are modified,
children can ask parents for more context."

1. **Owners hear about changes.** When a run of an item's discussion left
   the item's file changed, the owning session is told what changed, by
   whom and why, as one plansvc.Resolution ("<item> revised: Changed by
   agent #N, its discussion with the person, at their request. It says:
   …"). It wakes the owner when the item is under a step still open (its
   next step may depend on it); otherwise it goes in quietly, as an aside.
   Not yet covered: a change by the person's own editor, or by a sub-agent
   working a step (its report says it), and a URL's content.
2. **Children can ask parents.** What exists: a sub-agent's `dunctl ask
   "<question>"` goes to its parent as a notice ("Answer it: dunctl msg
   <child> …"), the parent answers in its next turn without being blocked,
   and the answer is the child's next message; a child reads the plan
   ($DUN_PLAN) and the files. What was missing, now built: a child on no
   step (a discussion) was addressed by its step, which it has not: it is
   now addressed by its number (since 2026-12-28 by its address:
   `dunctl msg <session>.N`, docs/sessions.md "Messages"), and every
   discussion's brief says to read the parent's plan first, then ask. Still
   missing: a child cannot read its parent's transcript (only what its
   brief and the plan carry); a next phase can give it read-only access to
   its parent's recent messages.

### The Asks view (as built, phase 1)

**Removed 2026-12-26** (Carl: "I don't want the mode. I want the benefits
of the mode to be tastefully folded into the desk."): the view, its
switch and its phone layout are gone, and what it did is folded into the
desk's own surfaces (docs/product.md principle 12; docs/notes/desk-asks.md
phase g). What follows is the record of what it was.

desk/src/asks/: model.ts (the derivation, pure), data.ts (what it reads,
the route, starting an ask), AsksView.tsx (the laptop's rail, list and
open ask; the phone's one list), AskPane.tsx (an ask open), toggle.ts (the
switch). The switch is a setting kept in this browser ("Asks view" at the
side bar's foot, on a laptop and in the phone's menu; "Desk view" in the
Asks view); off, the desk is unchanged.

- **The rail**: the contexts, each with "N need you" and how many asks
  work; "+ Add a folder" is the folder picker's project mark.
- **The list**: one line to ask (a new root session in the folder, with
  the words as its first message), then Needs you, Working, Done; each
  row its title, its latest signal ("Step 2 of 4 · …", else the last thing
  said) and on the right what it needs ("approve", "review 3 items",
  "answer", "check").
- **An ask open**: on the left its first words, its plan as itemized steps
  (mark, title, "after N", runner, folder) with their items nested, and
  "How it went · N tool calls · K sub-agents" folded (its chat). On the
  right the item in focus, open: an ask through ProposalDoc, DocumentPane
  and AskAnswerBar (Send back and Discuss on the left, Approve on the
  right) and its ItemDiscussion; a file in DocumentPane with its
  discussion; a session's own chat. A step waiting on the person focuses
  its ask; an ask opens on its first need.
- **The phone**: one list across the contexts, needs you first, each row
  "context · title"; an ask opens with its focus item first, its plan
  under it.
- **Backend**: SessionSummary.SpawnedBy reaches the desk (sesslist Row,
  the gateway's /sessions row `spawnedBy`, kept on a row the gateway
  holds, a sub-agent's too); a hosted sub-agent started in another folder
  lists that folder as its workspace.

### The standard chat, not a box (Carl 2026-12-21)

Carl, on phase 1: "the asks UI should not have generic text box, and we
should use the standard chat interface for starting the discussion."

- **A new ask is a session's chat.** "New ask", quiet, on the right of the
  context's head (on a phone, its head, then the folder) starts a root
  session in the folder and opens its chat, the session window's own
  (SessionTile, its Composer); the first message sent there is the ask. The
  list shows "New ask · writing…" until then, and the ask after.
- **A discussion is its sub-agent's chat.** Discuss (the answer bar's, or
  "Discuss this" under an item) starts or finds the item's lazy discussion
  and opens that session's chat (ChatPane): on a laptop beside the item in
  focus, "About <item> · discussion" over it (mockup 7-discuss); on a
  phone in its place, behind a Preview | Discuss switch (8-phone-discuss),
  "Discuss ·N" when it has messages, a one-line peek under the preview
  while it writes, "new version ready · see it ›" when it wrote the file,
  and ‹ k of n › through the step's items. A step's discussion of a linked
  item has the item quoted in its composer. The desk's own discussion box
  (Waiting on you, Your asks) is unchanged, its first message now sent once
  (it was sent twice, one shown "queued").
- **Round 1's words** (desk-asks-view, the personas on the local model):
  the Asks view is the side bar's first row and the empty desk leads to it
  ("1 needs you · Open the Asks view"); one name, "needs you"; a row's right
  is its act ("Approve ›") or how long it has worked; a step's runner is "a
  helper", a linked step "Waits for: …", How it went counts actions and
  helpers; the plans are read again when a turn ends, so a waiting approval
  is never filed under Done.

### Chat first, a prototype (Carl 2026-12-22)

Carl, on phase 1: no chat or composer; Discuss never reached one; wasted
space; a boxed list of scraped paths; columns that do not resize; "desk"
said of a view, beside desktop and mobile. The prototype (branch
asks-chat-first, built only from the existing components):

- **The ask is its chat.** Opening an ask opens its root session's chat
  (SessionTile) in the main pane, the composer focused. What waits on the
  person (its one proposal or question) sits over the chat with its answer
  bar, Approve on the right (the trial approve-proposal found the chat
  asking for an approval and no Approve on screen).
- **Three columns and a slim panel.** Contexts, the context's asks, the
  chat; each edge a Splitter (desk/src/Splitter.tsx: drag, fold under half
  its least width, a click shows it again, a double-click resets, arrows
  move it), the widths kept in this browser. The panel beside the chat
  (Plan & artifacts, folds) is one line an item: its name, wrapped, never
  cut off; Discuss and Open on the right, each named for its item. No
  boxes: the ask or context open is said by its title's colour.
- **Discuss opens that discussion's chat in the main pane**, "‹ <ask>"
  back to the ask's. The fix under it: the item's discussion was looked up
  before the owner's session was attached and connected (a parent's effect
  runs after its child's), and store.discuss read the capability before
  the session connected; both answered "no discussions", so the owner's
  chat stood in, or the screen stuck at "Opening its discussion…".
- **Artifacts are declared, not scraped.** The panel lists the plan's
  proposals, the steps' files and reports, and what the person added: "+
  artifacts" beside a file the chat names (a path, or in this view a bare
  name the host's /resolve finds in the folder), kept on the gateway in
  pinned.json (section `ask-artifacts:<host>/<root>`): state, not config.
- **dun's own messages to the model are process.** "[dun-acp] Not from the
  person: …" and the like (session.ts auto) join the run of tool calls
  they sit in (tools/groups.ts) and show only when the log is expanded.
- **Words**: the switch reads Asks and Sessions.
- **Phone**: one column at a time: the list, the chat ("‹ All asks"), the
  panel as a sheet ("Plan & artifacts ›").

### Chat first, on dev (branch chat-first-2, Carl 2026-12-22: "No way to start a new context or chat with one?")

asks-chat-first merged onto dev, dev's behaviour kept where both changed:
edit rows, Withdraw, version-bound approvals, closed proposals (one line
on their step and in the panel, never "needs you"), finished plans.

- **The ask's chat never leaves.** On a laptop an item opened (Review,
  Open) shows beside the chat, in the panel's place and wider; an item
  discussed shows beside its discussion, so its edits show as they land
  (revise-proposal's "revised in discussion"). "‹ Plan & artifacts" or
  Hide plan closes it. The phone keeps one column at a time.
- **New ask from anywhere in the view**: under the context shown in the
  contexts column ("+ New ask") and in the list's head. A new ask started
  from a context's line shows that context; once its first message is
  sent and it is listed, it opens as that ask (same session, its title,
  its plan). "+ Add a folder" shows the folder it marked.
- **Scraped files and links stay out** ("TOO MUCH"); dev's $DUN_PLAN fix
  (isVarPath) is kept for whoever scans again.
- Goals: fresh-start (empty fixture: add a folder, ask, follow up, a
  second ask, back to the first) and chat-with-ask (perf); `ux check
  reply -with TEXT` (the same chat) and `-with "!TEXT"` (another).

### Phases (each one ships a working desk; old beside new)

1. **The Asks view** (this one): contexts from Projects; asks from the
   sessions and /plans with the derived state; the ask view from the
   existing plan, proposal and document components; the chat folded; the
   per-step chain and its items, each discussable; the walk
   `desk-asks-view` with a persona round.
2. **Plan approval**: the step-0 prompt rule, the per-context "always ask
   me first" setting, the plan-approval screen.
3. **Deliverables per step**: plansvc derives them, /plans returns them,
   the desk shows them under their steps without loading the runner's
   chat.
4. **Discuss anything**: "Discuss this part" (a selection as the first
   message), "New ask from it" (recorded on the step it came from), an end
   for an item's discussion, a child's read of its parent's recent
   messages.
5. **Staged actions**: item kinds for commit, reply and resolve with their
   renderers; approving several at once; the PR flow.
6. **Default and retire**: the Asks view becomes the default; your asks
   merge in (migrated once); the Plans window's separate views and
   ChildTile go.
