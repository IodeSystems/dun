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

## Stale asks: whoever owns the step answers

The owner is the plan step, not a process. The process may be gone; the
step, the owner's session (transcript, briefing) and the ask remain.

- The owner's engine stopped (idle stop, an update, a restart): opening the
  item starts it again (dund's restart path); an open question replays
  with the same ask id.
- The owner ended or cannot resume: the step's parent takes the ask over,
  with the owner's transcript and briefing as its context, and answers for
  it (or spawns a new owner from the briefing).
- No owner left (the plan closed, the session archived): the item says it
  is stale and offers to reopen it with the main session's agent, from the
  briefing.

## What changes in dun

1. The main agent's `dunctl ask` / ask_user / propose, at the root of a
   session that has a plan: the prompt rule says to make a step instead;
   the tool answers a root call with how to (an ask step), not a blocking
   question. A sub-agent that owns an ask step asks the person directly
   (its own turn waits; nothing else does).
2. checkAsk: the briefing fields are required; a many-item choice is
   refused with the one-item form.
3. The ask record carries the owner (session, plan, step) and the
   briefing; the desk's item is that owner's chat.
4. The desk: Waiting on you in the menu bar, the queue view, Next/Later,
   the briefing panel; stale items as above.
5. dund: opening an item wakes its owner; an ended owner hands the ask to
   the step's parent.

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
