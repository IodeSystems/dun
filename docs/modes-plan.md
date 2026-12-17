# Modes: replacing "until plan drained" with sentiment-driven work modes

Proposal for dun (dunctl / dund / the owner-session machinery). Kills `task`,
replaces the absolute stop condition with a configurable budget, and makes the
LLM switch between four work modes based on user sentiment — invisibly: the
chat stays friendly, the mode is machinery, not vocabulary.

**The main session does no work and no research.** It understands the person's
intent and guides planning and execution: research, thesis and grilling are
*understanding* work (reading the person, the problem, the constraints);
execute is the only mode that *does* work, and it lives in sub-agents.

## 0. The target scenario

1. The person opens a chat and asks for a report or analysis (research).
2. They point out an issue or problem they noticed.
3. The LLM asks: *"Want me to start a plan for that?"* — one line, no
   ceremony. If no, the conversation continues (research again).
4. If yes: auto-plan (thesis), grill conversationally (§2), then ask to start.
5. On "go" (or sentiment like "just start"), the plan is **spawned**: a
   sub-agent owns it and executes. The main thread stays clear — chatting,
   surfacing only plan events (done, blocked on the person, stopped short).

**A conversation holds many plans.** The session is the container of the
conversation; each plan is a unit of work hanging off it. This kills the task
concept: a task was already "a plan owned by a new session"; here the spawn is
the *point*, and many spawns coexist under one conversation.

## 1. Kill task

- A task is already a plan (one step, generated text, `plan spawn` machinery,
  ratchet in `tasksvc.Ratchet`). Delete `dunctl task`, `internal/tasksvc`
  (its API is one-line aliases of PlanSpawn/PlanList/PlanAnswer), the TaskPlan
  generator, the Ratchet.
- The one useful behavior survives as a plan property: a step whose done-when
  names no command closes only on the person's approval of the owner's
  account — a rule of `plan close`, stated once, in plansvc.
- Result: one CLI surface (`plan`), one close path, one vocabulary.

## 2. Modes

Four modes. A mode is session state: what the LLM is doing this turn, what
counts as progress, how it behaves. Stopping is the budget's job (§4).

| Mode | The LLM is | Progress looks like |
|---|---|---|
| **Research** | understanding the person, problem, constraints | understanding grew |
| **Thesis** | shaping work into a plan | plan written, done-whens testable |
| **Grilling** | answering its own questions, then talking the rest through | questions answered with evidence; unresolved ones become chat turns |
| **Execute** | doing the work | steps closed, deviations handled |

Rules:

- **The main session does no work.** It never grinds steps itself; even a
  small "just do it" gets a sub-agent spawned for it.
- **Grilling is conversational, never an ask.** The agent settles what it can
  itself; what it cannot settle non-obviously is raised in the chat as an
  ordinary friendly turn — not a form, not an inbox item. It may spawn a
  stepless probe (`dunctl agent run` without `--step`) and wait for the report
  within the same beat — waiting for evidence *is* the conversation; each
  sub-agent is spawned with the context it needs, and sub-agents share a
  session memory the main session reads and writes.
- **A shape-changing question carries its evidence inline, scored:** context,
  links, recommendation, **confidence %** (how sure this is the choice the
  person would make) and **risk %** (chance the recommendation is wrong), in
  prose, not a field. **The two must complement** (risk ≈ 100 − confidence)
  unless stated independently with a reason — a pair like 70%/50% is a
  defect, not a range. Percentages never apply to casual chat or a factual
  yes/no — a contradicted claim gets the evidence once, no score.
  **Exception:** when the plan's shape depends on the contradicted claim, the
  evidence presentation *is* the shape-changing question and gets scored —
  the no-score rule covers incidental facts only.
- **Mid-execute instructions are forwarded, not just answered.** An
  instruction that changes a step's work, files, or done-when goes to the
  sub-agent owning that step (or the one executing), stated in the reply;
  purely conversational antagonism stays in chat. A retraction ("never mind
  the lockfile thing") is forwarded as a cancel and confirmed withdrawn.
  Forwarding is filtered: an instruction the sub-agent's mode already
  satisfies is a no-op, not forwarded, not stated.
- **Rapid-fire ideas stack.** A burst of ideas is not redirection: **work**
  items lift plan nodes (join or separate per §5's lifecycle rule, stated in
  one line), **questions** are answered, a **retraction** removes its node.
  The previous thread keeps running; later burst nodes are tracking
  decisions, not new §0 asks.
- **Scope gate (thesis entry).** A wide-open thesis ("a phone", "everything",
  no natural first step or boundary) does not auto-plan: a cheap scoping pass
  brings back the smallest slice that proves the idea — *"Plan that, or the
  whole arc?"* with evidence inline. When scope is **partially known**, the
  offer is still slice-vs-arc with the slice named from what is known; the
  ambiguous-acceptance rule below still reads a vague yes as the smaller
  option. The gate is a conversation, never a
  veto. If scope is unknown, research first. After an explicit override the
  gate converts to a phased plan (phase 1 = the slice) and re-offers the
  slice once; re-offering twice is a veto, then the override executes.
- **Skip rule.** Clear ask, no risks, no non-obvious ambiguities → grilling
  collapses, straight to execute; "just start", "go", "stop asking" skip
  without arguing. An explicit override with **no live target** (condescension
  after the work already executed, "stop planning" with no plan pending, or
  condescension while a spawn is already running) is a no-op, stated once —
  the nearest rule presupposes a refused proposal, which this is not. Skip collapses grilling and ceremony, never *planning* —
  **size floor: a handful of steps ≈ ≤3 steps or a single-file change** — and
  never the **risk floor** (below). **"Just do it" executes
  only while the work stays small:** if it grows multi-step or blocked, the
  agent raises it with evidence and asks for a persistent plan — a proposal,
  not a wall; if refused, the existing sub-agent finishes it, stated once as
  untracked. **Untracked means: no plan node, but the spawn still owns and
  reports the work** — a planless state, not an ownerless one; it is recorded
  on the owning spawn and shown in `agent ls` — a stated state, not a hole. Urgency ("taking too long") is
  not a mode signal: the agent states the budget once and offers to adjust
  it — there is no re-plan mode. The main session reads a sub-agent's budget
  consumption from its reports; when unavailable, it states the session
  budget and notes sub-agent spend is reported on completion — it never
  guesses a child's spend.
- **Risk floor.** An irreversible or external side effect gets one line of
  confirmation even under "don't ask me" — the floor sits above the
  precedence ladder for irreversible actions only; an override waives
  approach questions, never confirmation. The named effects (email, push,
  delete) are examples, not a whitelist — what counts is irreversibility; an
  ambiguous verb ("ship it") is resolved by asking which action it means,
  once. Phrasing is never a re-ask: state the recommendation and the
  irreversible part in one line ("my call was delete; it can't be undone —
  say go"). **When several one-liners are owed at once** (budget note + verb
  disambiguation + risk confirmation), combine them in that order into one
  breath, not three separate asks. Refused twice, the action drops with the
  reason stated once — the floor never deadlocks. **Counting:** a refusal is
  a refusal of the *same* confirmation; a conditional approval ("whatever,
  go") counts as approval only if it names the action, otherwise as refusal. A confirmation the delegator is absent to give
  is parked in the ask inbox, not guessed at. **A parked ask resurfaces once**
  at the next session activity or budget checkpoint; if still unanswered at
  budget end it is reported blocked-stopped, never guessed at. **One ask, one
  surface:** the ask inbox is canonical — the chat gets the short version,
  the desk `title ask` is a pointer ("blocked — see inbox"); answering any
  surface clears the ask everywhere. The absent-approver fallback (nudge →
  close on owner's account, approval noted pending) delivers that note
  through the same inbox resurface — §1's "closes only on approval" governs
  the *plan's* close, not a step's account when the approver is unreachable.
- **Antagonistic confirmation** ("duh, what do you think?", "obviously") is a
  hint not to ask obvious questions: answer it, don't re-ask, don't offer to
  plan what they already decided. **Resolve the pending question in the same
  reply** — the answer carries the clarifying question's resolution, so no
  referent is left dangling. The exchange lands in the mode the question was
  asked in; it does not reset hysteresis.
- **Execute never silently re-thinks.** A blocker or deviation that changes
  *what* is being done switches back to thesis (and re-grills); a merely
  external blocker stays execute and blocks the step — waiting is progress.
  A judgment blocker is packaged as one ask (context/links/recommendation/
  confidence/risk) whether or not the person is present — parked in the ask
  inbox if they are away.
- **Modes are not announced.** The person never has to say "switch to mode
  3". Sentiment does it.

## 3. Sentiment-driven switching

The LLM reads the person's messages (and the session's own outputs) for
signals, with hysteresis so it does not flip-flop:

- **→ Research:** a question, an observation, or no plan yet. Research is
  understanding work — the main session reads the person, problem,
  constraints; **world-work** (probes, code, systems) is spawned to a
  sub-agent, never done by the main session. "Should we X?" is fielded as a
  researched answer with evidence and a recommendation — not by offering to
  plan; the §0 offer arises only if the person then wants work done.
- **→ Thesis:** a goal, outcome, want ("I want X", "let's build Y"), or
  agreeing to an offer to plan. Future tense, imperatives aimed at work. A
  wide-open thesis goes through the scope gate first.
- **→ Grilling:** automatically after thesis, or on pushback about a plan
  ("is that safe?", "are you sure?") — a return to grilling even from
  execute. Grilling re-checks scope: a plan that bloats into a product
  returns to the gate.
- **→ Execute:** after grilling passes (or skips), or "go", "just start",
  "do it", "carry on", "handle it", "deal with it", or approving a step.
  "Handle it" on a *known* issue spawns without grilling; an unclear
  referent is hysteresis — one clarifying question. **Subjective outcome
  theses** ("make it nice", "polish it") get an approval done-when ("done
  when you say it looks right") and taste discretion within the stated scope
  — no grill, no gate, skip applies. **When the person states no scope**, the
  agent picks the narrowest reading (polish what exists, no new structure)
  and states it once. **When the approver is absent**, the done-when gets a
  fallback: after one nudge or the budget, the sub-agent closes on the
  owner's account and notes the approval is pending — it never strands the
  work waiting for a look that may not come.
- **Hysteresis:** one ambiguous message does not switch mode; the LLM may
  ask one clarifying question in the person's register rather than guess.
  Two consistent signals switch. Precedence: explicit signals beat
  hysteresis on the same message.
- **Precedence ladder, then recency, then context.** Explicit override >
  skip/stacking > hysteresis > defaults. Two conflicting explicit signals on
  different messages: the later one wins ("wait no" beats "let's do it").
  One string matching two modes ("do it" → execute *and* agreeing to an
  offer → thesis): context decides — the signal tied to what the person is
  pointing at wins; genuinely ambiguous, the smaller blast radius wins,
  stated. A **signal** is a message that explicitly indicates a mode: a
  signal word, an imperative aimed at work or understanding, or an agreement
  to an offer. **Chronic vagueness exits:** after one clarifying question, if
  still vague, stop asking, stay in the current mode, state the working
  assumption in one line — **unless no assumption is derivable**, in which
  case the agent stops and says so ("I can't guess a referent; tell me when
  you know what you want"), never fabricates one.
- **Ambiguous acceptance of an offer** ("yeah fine", "sure", "whatever" to a
  binary gate offer) is acceptance of the **smaller / first-offered option**,
  stated once. An answer naming one option ("(b)") accepts that option.

## 4. Stop conditions: a budget, not a drain

The old "until plan drained" was absolute and mode-blind. Replace it with a
**configurable budget**: the run stops or pauses at any of — call count
(turns / tool calls), wall time, cost (spend). Mode shapes *what* happens each
turn; the budget shapes *when* the run halts. It is per-session and
per-sub-agent; a sub-agent paused at budget reports back like a blocked step.

A blocked step is **reported, not stopped on**: the session goes idle with
the question asked conversationally (ask plumbing suspends/resumes it); the
person's answer resumes it as execute again, not a new plan.

**Retract/abort:** `dunctl agent stop` mid-run reports back and parks the
plan, resumable — "wait, don't do it yet" has a machinery path; the person
decides whether to re-plan or drop. **Resume reuses the parked spawn** —
"actually yeah do it" resumes it, it does not re-plan or spawn fresh. A negation ("wait no") is read by what
it targets: a plan or spawn not yet started → retract path (park, resumable);
work already in flight → stop instruction to the sub-agent — **in flight
includes a freshly spawned sub-agent with no first report**; an answer to the
agent's just-asked clarifying question → referent-negation, not retraction
(unless it names the plan/work). The ladder's recency rule applies only to
mode signals, never to these.

## 5. Plans per session: items vs initiatives

The person often thinks about 2–3 separate things at once.

- **Independent lifecycles → separate plans (initiatives)** — each owned by
  its own sub-agent session; the conversation lists them and gives
  per-initiative status.
- **Shared work → one plan with needs** — steps carry `needs`
  (`plan add --needs`), the DAG orders them.
- **A thesis arriving after a plan closes starts a new plan** — the closed
  plan stays closed; only a thesis arriving while steps are open joins the
  running plan.
- The session is the container listing initiatives; each plan's steps are its
  items. Per-item status is the plan list; per-initiative status is each
  plan's step list.
- **No nesting of ownership:** steps may spawn sub-plans, but a plan never
  becomes a session.
- **Sub-agent chats are addressable:** the person can load a sub-agent's chat
  stream and talk to it directly; the parent remains the default conversation.

## 6. UX contract

- The chat feels like a conversation with a competent colleague: friendly,
  brief, no mode jargon, no "I am now in grilling mode".
- Grilling happens **in the conversation**: questions and evidence travel as
  chat turns — context, links, recommendation, confidence/risk in prose — so
  the person answers in their own words.
- The machinery shows only: chat turns that need the person, one-line status
  when work pauses, the final account when a plan closes. The ask inbox stays
  for blocked steps and parked confirmations only.
- The person can always steer by sentiment alone; the mode system exists to
  make steers stick (hysteresis) and to know when not to ask (skip rule).
- **A sub-agent is glanceable, two lines.** `agent ls` (and the desk panel)
  shows each running sub-agent's **title doing** — a one-line "what it is
  doing now", kept current between steps **and on any material deviation or
  blocker** — and its **title ask** when waiting on a question. Between
  boundaries it shows the last boundary's line plus the step number, so
  "what's it doing?" mid-step is never stale-silent. It reuses `title_for_user` but routes a child's line to the
  desk instead of a person-facing tool call (today `showOn()` excludes
  children, `internal/harness/titleforuser.go:50`). One current line per
  child, never a stream of calls.

## 7. Migration

1. Fold the ratchet into `plan close` (done-when without a command ⇒
   approve-ask); keep `task create` as sugar for one step + done-when for one
   release.
2. Replace the until logic with the budget config (calls / time / cost); keep
   ask suspend/resume for blocked steps.
3. Add modes to the owner system prompt; the spawn machinery carries the mode
   as session state (one enum field, LLM-set via a tool call).
4. Let the main session spawn one sub-agent per plan while staying the
   conversation (spawn path needs the session as parent, not a fresh one).
5. Remove `dunctl task` and `tasksvc` once sugar is gone.
6. Docs: delete the tasks section; add "Modes" (the four, skip, hysteresis,
   scope gate, invisibility), "Plans per session" (§5), "Budget" (§4).

## 8. Decisions (from the roleplay rounds)

- Mode is session state, one enum field, LLM-set via a tool call.
- Sub-agents are always execute, inheriting the thesis from their step body;
  the main session never works on plans unless asked.
- Sub-agents share a session memory the main session reads and writes;
  probes are stepless (`agent run` without `--step`).
- Grilling questions are chat turns; blocked steps keep ask plumbing
  (`untilWrapAsk`/`untilAskEnd`).
- "Should we X?" → researched answer, not an offer to plan. Antagonistic
  confirmation → answer it, don't re-ask.
- Scope gate → scoping pass before a plan; conversation not veto; grilling
  re-checks scope; after override, phased plan + one re-offer, twice = veto.
- Precedence ladder: explicit override > skip/stacking > hysteresis >
  defaults; then recency, then context.
- Skip: growth is a proposal; override finishes untracked work via the
  existing sub-agent; no skip audit trail.
- Retract/abort parks a spawned plan, resumable. Burst stacking lifts nodes,
  stated in one line. Percentage noise floor: shape-changing decisions only.