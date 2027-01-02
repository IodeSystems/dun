# F4: how questions are made, answered and unblocked today

Research for plan p_1mba5byeydpnf7jcym6req. Read from base main@8c585fa08.
No code changed. Each claim names its file; grep results that found
nothing are stated as such, with the tree searched.

## The type exists; the derivation drops most of it

`proto.Question` (proto/model.go:418) has Size, State, Asking
(MessageRef{Chat, Message}), Task, Context, Recommend, Options,
Fields, Calls, Answers, Need, and the whole `StepAsk` in `Ask` for
the panes that answer it today. `QOption` (model.go:471) has
Label, Detail, Pros, Cons, Risks, Confidence, Impact. `QField`
(model.go:484) has Name, Label, Value, Why, Answered, Secret.
`QCall` (model.go:494) has Text, Recommend, Answer.

`internal/hostmodel/derive.go:864 questionOf` builds a Question from
a `StepAsk` and copies only:

- Title = StepAsk.Question, Size = sizeOf, State = open (or
  decided/withdrawn from Status), Asking = {Chat: StepAsk.Session}
  with Message always "", Task from Session+Step, Context =
  StepAsk.Why, Recommend, Need.
- Options: Label and Detail only.
- Answers: only an AskDecided account, and withdrawn edits.
- Fields: never. Calls: never. QOption Pros/Cons/Risks/Confidence/
  Impact: never. A normal answer is not added to Answers at all.

`sizeOf` (derive.go:514) yields only three sizes for a StepAsk:
Budget -> Input, AskApprove -> Review, AskChoose or any Options ->
Direction, else Input. It never yields Details or Quick. The one
Details derivation is for live requests, not StepAsks: Derive's live
loop (derive.go:818) maps `elicitation/create` to SizeDetails.

## Authoring: two surfaces, both structured; Brief carries pros/cons/risks

1. `dunctl ask` (internal/harness/askctl.go). `askParams` takes
   --question, --option, --detail (aligned by index), --recommend,
   --multi/--closed, and briefing flags --tldr, --pros, --cons,
   --risks, --why, --link, --file (aligned with options). `brief()`
   (askctl.go:62) builds a `proto.Brief` whose `BriefOption` has
   Pros/Cons/Risks as single strings. `CheckBrief`
   (internal/plansvc/brief.go:73) refuses an ask without TLDR, a
   per-option pros, cons and risks, a Why, and a link or file, and
   caps options at 5. A main agent's ask becomes a plan node:
   `askNode` (askctl.go:222) writes it with `plansvc.AskNodeStep`,
   re-parses it with `plansvc.StepAsk`, then sets `ask.Brief` from
   the call and fills option Details from --detail. `AskNodeStep`
   (internal/plansvc/asksteps.go:74) stores pros/cons/risks in the
   step *body* as `- <option>: <detail>; pros: …; cons: …; risks: …`
   lines (askNodeBody), not in any field the parser reads back.
2. Plan-file text. An agent writes a `[!]` step blocked by you with
   meta fields, parsed by `plansvc.StepAsk` (internal/plansvc/ask.go:495)
   from `planfile.Meta*`: ask, options, recommend, doc, picks, why,
   plus kind/readings/decides/in reply to (planfile/planfile.go:133,
   planfile/askmore.go:32). `BuildAsk` (ask.go:108) infers the kind
   (picks/options -> choose, doc -> approve, else clarify) and builds
   `StepAskOption{Label, Detail}` only. `stepBrief` (ask.go:525) says
   in its comment: "A step's options have no pros, cons and risks of
   their own" — it takes only tldr, see, why, recommend.

So per-option pros/cons/risks *do* have a source — but only on the
`dunctl ask` path, and only inside `StepAsk.Brief` (strings, not the
`[]string` QOption wants). The plan-file path has no such source.
`StepAsk.Brief` is set on both paths (askctl.go:244, ask.go:512).

No source exists for the rest:

- Confidence / Impact: grep for `confidence|impact` over proto/
  returns only the two QOption field declarations. No flag, meta
  field, Brief field, or parser reads them.
- Fields: no `fields` meta, no askParams, no BuildAsk branch.
- Calls: no `calls` meta, no askParams, no BuildAsk branch.
- Size itself: no field anywhere. docs/model.md:153 says "The agent
  will set the size itself in phase 4"; today size is inferred.

The first dev subtask therefore needs the smallest authoring source
on the existing paths for Fields, Calls, Confidence and Impact —
and a hostmodel change to copy Brief.Options into QOption
(splitting the single strings into lists, or keeping them whole) —
rather than a second surface. Direction analysis is mostly a
derivation fix; Details and Quick calls are not derivable today.

## Answer path: one POST, one control, one unblock

Desk: `AskAnswerBar.tsx` calls `answerBody` (desk/src/plans/plans.ts:825)
and POSTs to `/plans/answer`. `AnswerBody` (plans.ts:458) and
`AnswerInput` (plans.ts:481) carry only id, version, choice, pick,
approve, note, reject, ask, shown, result, items, report. There is
no per-field answer, no group-of-calls answer, and no provisional
state. `answerBody` validates by kind only: model, choose (pick or
choice), approve, clarify (reading or note or ask-someone).

Host: `Service.PlanAnswer` (internal/dund/planasks.go:309) looks the
ask up, refuses when `To` waits on a session, and routes Budget,
Deadline and AskModel elsewhere, else calls
`plansvc.Asks.Answer` (internal/plansvc/asks.go:833). `AnswerWords`
(asks.go:532) validates the answer against the kind and words it
("you chose …"). `AnswerCommands` (asks.go:685) builds a
`PlanAnswerCtl` (proto/planasks.go:760: Step, Line, BlockedBy,
ReadyWhen, Closes, By) plus a Resolution message. The engine's
`PlanAnswered` (internal/harness/planask.go:74) writes the line
into the step body with `plansvc.AnswerStepCtl` and unblocks the
step (`[!]` -> `[ ]`) unless BlockedBy or Closes is set. The ask is
taken (first answer wins) and recorded as answered on the closed
ask, but that record is not turned into Question.Answers.

Sessions answering an ask that waits on them use the `ask_answer`
peer op (cmd/dun/planask.go:57 `AnswerAsk`); the person's path is
the one above.

Consequence for the plan: a field-by-field answer needs new fields
on `PlanAnswer`/`AnswerBody`, a new branch in `AnswerWords`, and an
`AnswerCommands` shape that unblocks while marking the answer
provisional (there is no provisional marker on PlanAnswerCtl, and
`QProvisional` is currently unreachable from the answer path). A
group-of-calls answer needs the same, plus a way for one call to
stay open while the rest close the question — today `Take` removes
the whole ask on the first answer.

## Needs you opening and Discuss

The queue is `QueueView` (desk/src/plans/QueueView.tsx): one item at
a time from `queueOf(asks, askSteps, …)`. The item is its owner's
chat: briefing on top, `AskCard`/`AskAnswerBar`, and the owner's
conversation with a composer to discuss it (`ItemDiscussion` in
Discussion.tsx). So today a row *does* open the asking chat — but
the review shown is the queue's briefing card, not a review drawn
from Question, and `Asking.Message` is always empty, so nothing can
anchor to the asking message. A chat's own "Needs you" rows
(desk/src/artifact/ChatDetails.tsx:132) open the card expanded in
that chat, "never the queue".

Discussing an ask is talking to the session that asked, in its
chat; there is no fork (internal/plansvc/asks.go:14). That is the
existing route a per-call discuss action for Quick calls should
reuse: open the call owner's chat, not a new surface.

## Blind trial

`ux/goals/do-my-task.md` does not exist on base (grep: no matches).
The pattern to copy is `ux/goals/new-ask.md`: a `fixture:` line, a
Task in plain words, Checks as `ux check …` / `screen …` lines, and
a `## Script: old` block of browser commands. `bin/ux-desk trial
GOAL.md FIXTURE [--view old] [--script]` runs it blind; `--size
390x844` (repeatable) replaces the walk's sizes, and the default
neither-size is 1440x900 (bin/ux-desk:12-15). So phone and desktop
widths are two `--size` runs of one goal, not two harnesses.

What the goal needs that does not exist yet: a fixture with three
open questions of the three sizes, in their asking chats, with
per-option analysis, proposed fields, and a group of calls. No
existing fixture is known to carry those (fixtures are recorded
sessions under ux/fixtures/; none was opened for this pass, and no
authoring source produces Details/Quick bodies today — see above).
The goal subtask must create the fixture through the new authoring
source, or seed it directly, and state which.
