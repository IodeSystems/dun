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

    - [!] <the decision, in a line> — ask: <what the person must decide>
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
