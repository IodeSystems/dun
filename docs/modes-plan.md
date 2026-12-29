# Modes and tracked work

Revised 2026-12-17 with Carl. This cuts round 7, which was about 290 lines of
rules, to the principles, a few nudges and the few things the harness
enforces. Round 7 is in git (b3768cff). Its persona simulations and the
response are in docs/notes/modes-*.md.

## The shape

- **One conversation, one plan.** The main session is the conversation. It
  understands what you want, shapes the plan, and talks it through.
- **Sub-agents do the churn.** A sub-agent is a full session that cannot
  launch sub-agents: it can write a sub-plan, and its whole job is to close
  out its part. You can open its chat and talk to it like any session.
- **Tracked work.** A step marked `track: <title>`, or delegated, shows in
  the side bar as a collapsible tree under its session. Clicking an item
  opens the chat of the sub-agent working it.
- **No "task" kind.** Tasks become tracked steps, and tasksvc folds into
  plansvc.

## A profile, selected (Carl 2026-12-17)

All of this is a **work-style profile** a session is started under, not dun's
fixed behaviour.
- **`vanilla`**: no additions. The plain agent, every feature still there.
- **`task-driver`**: what this doc describes:
  - the modes and principles in the system prompt;
  - the nudges;
  - tracked steps, and sub-agents doing the churn.
- **More profiles can come later.** A profile never disables a feature: the
  tools, the plan file, asks and sub-agents stay in every profile. It only
  changes the prompt sections, the nudges and the defaults.
- **The outbox is its own toggle**, combinable with any profile: one person
  runs task-driver without it, another vanilla with it.
- **The enforcement points apply in every profile**, because they are
  structure, not style: budgets, no sub-agents from sub-agents, a brief
  rather than the parent's memory, and the approval of a proposal (only
  the person gives it).
- **The profile is fixed when a session starts,** as dun's profiles are now
  (docs/sessions.md "Profiles": the system prompt never changes in a
  session, so the prompt cache holds).
  - A new session can pick any profile. The desk offers the choice, and the
    person's default is a setting.
  - The modes inside task-driver are ACP session modes and switch freely.
- **In dun-acp, the gateway applies the profile to any agent**, through its
  system-prompt route and the built-in MCP server's instructions.

## Modes

Research, thesis, grilling, execute: what the agent is doing, not what it is
allowed to do. A mode is an ACP session mode:
- dun lists the four modes when a session opens;
- it reports its own switches (`current_mode_update`);
- it accepts yours (`session/set_mode`).

The desk shows the current mode and offers a picker for any ACP agent. A
mode is a hint. It changes emphasis, never what is shown: an ask, a blocker
or running work is always visible.

## Principles (prompt text, each with one example in the prompt)

1. **Keep the conversation clear.** Answer quick lookups yourself, in one or
   two calls. Anything bigger goes to a probe sub-agent, which brings back
   only the conclusion.
2. **Offer a plan, don't impose one.** When the person points at a problem,
   ask once: "want me to plan that?" "Should we X?" gets a researched
   answer, not an offer.
3. **Size it before you plan it.** A wide-open ask ("build a phone") gets
   the smallest useful slice offered first. If they want the whole arc, plan
   it in phases.
4. **Grill yourself first, then talk.** Settle what the code, the docs or a
   probe can settle. Raise the rest in chat, with what you checked, links,
   your recommendation and how sure you are, in words. A question still
   unanswered when the person leaves becomes an ask that links back to that
   spot in the chat.
5. **Respect "just do it".** Skip the questions. If the work grows past a
   few steps or hits a real blocker, say so once and offer to track it.
   Don't sprawl silently.
6. **Irreversible is a judgment call.** If the person asked for it, plainly
   or by clear implication, do it. If not, confirm in one line. Prefer the
   reversible route when it is cheap: a branch over in-place edits, trash
   over delete.
7. **Execute doesn't silently re-think.** A deviation that changes what is
   being done goes back to the plan's owner, as a question in its chat. A
   wait on someone or something external is just a blocked step.
8. **Read the person, not keywords.** Impatience, "obviously" or "duh"
   means: stop asking the obvious, answer and move on. The latest clear
   steer wins. When it is still unclear, state your working assumption in
   one line rather than asking again.

## What the harness enforces

- **Outbox (a toggleable rules append).** It covers only what is published
  as the person: Slack, email, PRs, Confluence, comments.
  - On, the prompt gets one rule: what publishes as the person is proposed
    first with `propose` (below), the use naming where and in reply to
    what, and only exactly what was approved goes out, once.
  - There is no hard publish gate (Carl 2026-12-17): nothing refuses a
    call. What is protected is the approval.
  - It is per person or profile, because some people don't care. A
    rejected proposal stays unpublished, and there is nothing to count.
- **`propose`: approval of artifacts for a use (Carl 2026-12-17).** A
  generic feature: propose artifacts for a use. It knows nothing of
  publishing; the outbox is only a prompt rule on when to use it. A
  proposal is an approve ask with artifacts, made with one tool call, not
  plan syntax: `propose(artifacts: [{link, version} | {text, name?, mime?}, …],
  use, why)` returns `{id, status: "pending"}` at once.
  - One or more artifacts, approved together under one id; the desk lists
    them (a link at its version, a text shut until opened), with one
    approve / reject / discuss for the whole. The texts together are at
    most 256 KiB.
  - Each artifact is a real draft (its link and version there: a PR's head
    sha, a page's version, a hash of a mail draft) or inline text. The use
    is what will be done with it, where, and in reply to what.
  - It does not block. The answer comes through the session's inbox like
    any ask: approved (the step done), rejected with or without a reason
    (the step dropped), or discuss, which opens the asking session's chat.
  - The proposal is a step of its own on the session's plan, [!] blocked by
    you, so it shows in "waiting on you", the side bar tree and the desk. A
    session with no plan (vanilla) proposes too: the plan is made with the
    goal "Proposals".
  - Ask kinds are choose, approve and clarify. The `outbox` kind and its
    plan meta lines are gone; there is no plan migration, and no reader
    for the old spelling.
  - **Only the person approves.** The host (dund, or dun-acp for its own
    sessions) keeps the person's answer, and `propose --status <id>` (the
    `proposal_status` tool) is told it, for the session that proposed
    only: pending, approved, rejected, or changed when an artifact given
    with it is not the one approved (a link at another version, a text
    that differs). A file edit cannot make, change, close or answer a
    proposal's step; a sub-agent's or a spawned owner's proposal goes to its
    parent first, which never approves it; dund refuses an answer to
    a proposal from a process run inside a session or descended from one;
    and the approved message can be imitated, so the rule says to check
    the status before using an approval.
  - Through dun-acp an ACP client may later see a proposal as
    `session/request_permission` (approve / reject); not built yet (aw4).
  - Later, maybe: `choose` and `clarify` as tools the same way, retiring
    the plan-file ask syntax.
- **Budget.** Turns, wall time and cost, per plan and per session. When it
  is reached, the run stops and reports back. This replaces
  `until plan turns N` and the separate per-model spend budget.
- **No sub-agents from sub-agents.** The spawn tool refuses when the caller
  has a parent.
- **A sub-agent gets its brief, never its parent's memory.** The brief is
  the step text, the plan goal and the named needs.
  - Memory is per session and size-capped; results flow up as accounts.
  - Why: a memory holding too much detail reached sub-agents and poisoned
    their tasks.
- **Root approval.** A done-when that names no command closes on the
  person's approval, at the plan's root only.
- dun's existing permission prompts and profiles. No new ones: not every
  write can be a prompt.

## Nudges (one line from the harness, never a refusal)

- The main session passes its per-turn tool budget (about 2 calls): "hand
  the rest to a probe".
- The person skipped questions, and the agent asks one anyway that isn't an
  outbox item: "they said just do it".
- A skipped plan passes about 3 steps: "offer to track it".

## Checking

A cheap model reads finished transcripts and flags turns that break a
principle. Flagged turns become test cases, in place of the persona
simulations.

Built: `dun transcripts check` and `dun transcripts replay`
(docs/transcripts.md).

## Order

1. tasksvc → plansvc, `track:` and the listing (building).
2. A sub-agent as a full chat window, with an opener by id (building).
3. The side bar tree and the count.
4. The outbox toggle for dun's own sessions.
5. Modes as ACP session modes, the principles, the nudges and one budget.
6. The transcript checker.
7. `propose`, and the outbox kind folded into approve (built; the ACP
   request_permission mapping to come).
