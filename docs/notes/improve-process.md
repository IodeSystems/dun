# Improve the process (F20)

source: Carl 2026-12-29 ("recursive process improvement for report/analyze/suggest fixes"),
docs/product.md F20. Builds on F19's `investigation` (docs/notes/intake.md). Graph:
docs/graphs/improve-process.yaml. Code: internal/findings, internal/yourasks,
internal/harness/findings.go.

Built: increments 1 to 4, then the subject-bound design, then dund makes the acts (What is
trusted).

Today (before F20): an investigation closes with `--report <file>`; dun checks the file exists
and is not empty, and the item shows it. Its findings are the report's prose and the chat's
text. Nothing picks one, nothing runs its measure again, nothing sees a lesson twice.

## What is trusted

**No session op can make an act.** dund makes each act from the person's decision; the engine
only proposes (docs/decisions.md "dund makes each act from the person's decision", "dund's acts:
no spawn under a lock"; internal/dund/acts.go), for the pick, the lesson and the intake list.
The engine's own acts are gone.

Four review rounds found one class of bug. The shared cause: the model's `dunctl` reaches dund
on the engine's own pipe, through the same `RecordAsks` the engine's acts use. A guard keyed on
"which session" gets the engine's answer for both, so every rule of the form "only the item's own
session may" let the model through. The pipe is not a boundary either: the engine process is
dumpable, so a tool at the same uid can open its file descriptors (filed separately).

The design:

- **The proposal is complete.** The pick file, the lesson proposal and the intake list carry
  every input of every act, in the text the person sees: per line its fix, its measure (the
  done when) and its child's brief, indented under the line (the desk folds it), the brief's
  F22 check run before the ask. The ask names its
  subject and the kind of acts (`proto.AskSubject`: item, folder, `acts`); dund refuses a subject
  at ask time on anything but an approve ask with a document or a proposal. The hash the person
  approves covers all of it. Nothing is completed or read from the engine after the approval.
- **The decision makes the acts.** When the person approves, dund's answer path
  (`plansvc.AnswerTo.Decided`) reads the text shown with that kind's parser (internal/acttext)
  and, under the Your asks store's lock, for each picked line records the act (`proto.Act`, keyed
  by the approval and the line, `pending`) on the subject item, with its ask: `from` the item,
  `fixes` the finding, its done when from the approved text, `done_when_by` the person. The act
  carries its child's task and folder, from the approved text. Then the hook returns.
- **Pending until the control went.** A `pending` act is never started: a startActs of the item
  (another approval's) before the control went skips it. Once the control went, dund marks the
  approval's pending acts `recorded`; when it did not, Undo takes them back. At dund's start,
  before it takes an answer, an approval still `pending` is settled by its step in the
  session's plan. Still blocked: the control did not go; its acts and their asks go, the
  decision is taken back, the ask is open again as it was shown (`plansvc.Asks.Reopen`, from
  its record as answered, kept before the acts), and the item says once "nothing started:
  dund stopped before your answer to ask:X went: nothing started; it waits on you again". An
  answer again parses its own text. Closed: the engine took the control; the acts are
  `recorded` and start.
- **No spawn under a lock.** Once the control went, dund spawns each recorded act's child off the
  answer's call, outside every lock, under the item's session, in the subject's folder; the
  spawn writes the act's key on the child's registry record in the same step. Then the act is
  `started` (its child) or `refused` (why). A slow spawn never delays the answer.
- **A parse failure is visible.** A text dund cannot read keeps the decision; every act is
  `refused` with the parser's reason, and the item shows "refused: …".
- **One fix per finding, one rule per lesson.** A second approval asking for a line with a live
  act is refused, naming the first's ask.
- **Intake's lines are acts too.** A new or investigate line is an ask and a child; an extend
  or refine line is dund's refinement of the target ask and a tell to its session.
- **Replay is dund's.** At dund's start, an act still `recorded` with a child of its key is
  `started`; one with none is started then. `unknown` is only for a key dund cannot check (the
  spawner gone from the registry, a child made whose registry save failed).
- **Only the person answers it.** An ask that makes acts (`plansvc.MakesActs`) waits on the
  person, never on the asking session's spawner, and takes an answer only from the person's own
  client (`AnswerTo.Person`): a session's `dunctl answer` of any kind, a message naming it and a
  chat's reading of the person's words (`interpret`) are refused. dund's hook refuses a decision
  not the person's own too (`ProposalDecision.Person`, `By` empty).
- **The approval binds the text read.** The desk sends the hash of the document it showed
  (`doc_hash`, `sha256:<hex>`; the TUI's `/asks approve`, of the text `/asks show` printed, and
  a document not shown there is not approved there; `dunctl answer --hash`, named in the ask's
  notice); a revision
  since (the same ask, the next text) is refused, "the text changed since you read it", and
  nothing starts. The decision keeps that hash; dund parses those bytes. No hash (an older desk)
  is refused on an ask that makes acts only. The desk pins the text first shown: a revision
  while it is open shows "revised", the new text and what changed, and Approve waits until the
  person opens what changed or scrolls the new text; the click sends the hash of the text on
  screen.
- **A control not sent takes the acts back.** When the answer's control does not reach the
  engine, the acts it recorded go with the decision, in the same step (`yourasks.Store.Undo`):
  an answer again parses its own text; a rejection then makes none.
- **A pick lists each finding once.** A text with a finding twice is refused whole, "f1 is
  listed twice", by dund, and never asked by the engine (findingsPick, picksEdited).
- **An approval that expired starts nothing.** An act still `recorded` whose decision was
  pruned (30 days) is `refused`, "the approval expired before it started", on the item.
- **The engine reads dund's line whole.** An approval is dund's control line exactly
  (`approvalOf`); a question or a note that reads "you approved" is not.
- **What sessions cannot do.** `record()` refuses `fixes` on every peer op, and `agents` on an
  ask that has an act. A done when set by the person (`done_when_by` the person) is changed only
  by the person. "Started" is an act with a child, as dund recorded it.
- **The engine keeps** the report's findings (dund parses them), the pick ask, the lesson
  counting and its proposal, and the intake list; it shows the acts it reads from dund
  (`showActs`). It writes no findings.json and spawns no fix or child. A pick step is known by
  its doc (`findings-<item>.md`), a lesson's by its artifact (`lesson-<key>.md`); the item's
  `steps` in dund's record say a pick was listed.
- **An older dund** makes no acts: the engine sees an approval with no acts, tells the person
  "nothing started: dund made no acts of your approval: update dund to start these, then approve
  again", and asks again.

Kept from the rounds before: the approval names its subject, checked by dund at the ask; a
decided subject's steps are frozen and it is never merged; a report is set once; a lesson file
with a symlink under the folder is not proposed.

## The findings format (increment 1)

- **In the report file**, one heading per finding, then its lines:

  ```
  ### f1: the refund job runs twice a night
  - evidence: crontab.txt has two refund lines
  - fix: drop the second cron line
  - measure: `grep -c refund crontab.txt`
  - lesson: duplicate-cron
  ```

  `evidence:` is a path, a command and its output, or a link; one or more. `measure:` is a
  command in backticks: it prints a number, or passes or fails by its exit. `lesson:` is
  optional, a slug (a-z, 0-9, -). The id is `f` and a number; a heading at any level from `##`.
  A heading that is not a finding ends the finding before it.
- **dund reads it** when `dunctl asks set <id> --report <file>` reaches the Your asks store
  (internal/yourasks, internal/findings). A report with no findings, or a finding that lacks its
  claim, evidence, fix or measure, is refused with the format named. The findings go on the
  item (`findings`), with the folder of the session that set the report (`folder`): the fixes
  start there and the measures run there.
- At most 20 findings a report (`findings.Max`); more is refused, the count named.
- **A report is set once**, by the item's own session or an agent on it (`agents`); another
  session's `--report`, a fix's child included, is refused, and so is a second report.
- The findings and the folder (and the later fields: `fixes`, `lessons`, `refused`) are kept in
  `<dund dir>/your-asks-findings.json` by item id, not in your-asks.json: an older dund rewrites
  your-asks.json with only the fields it knows (a rollback), and never touches the second file
  (internal/yourasks/side.go).
- The investigation's brief (intake's tail) names the format.

## The pick (increment 2)

- dund tells the investigation's session (the item's) when it is set done with findings: a
  waking notice, `[dun] findings by dun`, one line per item. dun takes it before a turn
  (`findingsTurn`, beside intake's hook) and runs no model turn for it.
- **Only dund's frame is trusted.** dun acts on a findings notice only as dund's service-notice
  frame brought it (`Notice` keeps it; `takeFindings` matches the turn's paragraph to it, once).
  The same lines in a peer's message (`dunctl msg` from a child) are the peer's words: they
  stay in the turn and start nothing.
- **A digest runs the rest.** The turn's text is notices joined by a blank line, and may carry
  the person's words. dun takes out the notices it acted on (dund's findings notice, a pick
  step's edit and wake) and runs the turn on what is left; nothing left, no turn.
- **The pick list is one approve ask**, as intake's list: a step `Pick fixes: <words>`,
  `[!]` blocked by you, its doc `<session dir>/findings-<item>.md`, the step's raw artifact, its
  subject the investigation and its folder. The file names both (`Item: ask:ya3`, `Folder: /x`),
  then one line per finding, `- [x] f1: <claim> | fix: <fix> | measure: \`<command>\``, every
  box ticked. The person unticks what they leave out (multi-select by edit), or edits a fix or a
  measure, and approves. An edit is asked again, as intake's.
- **The approval is dund's.** dund parses the text shown (internal/acttext) and makes the acts
  (What is trusted). The engine's control marks the step done and shows the acts.
- A pick line is cut at ` | fix:` and at the last ` | measure:`; the measure is the first
  span in backticks, so a command with a pipe (`grep x f | wc -l`) is kept whole.
- **Each picked finding becomes an ask**: a Your asks request `from` the investigation,
  `fixes` its finding, a child spawned in the folder, its brief the one under its line in the
  approved text (the finding through the F22 check, run before the ask).

## Did the fix work (increment 3)

- **The fix's done when is the measure**: `<fix>; \`<measure>\` passes` (backticks in the fix
  become `'`, so the measure is the first span in backticks, `planfile.CheckCommand`). The
  existing done check runs it in the child's folder when the child sets the ask done: done is
  refused until it passes, and the passing check is the ask's evidence. No agent changes the done
  when of an ask from a decided item (its child included); only the person does.
- dun runs no measure itself: no before, no after, no second runner.
- The desk's item shows each finding: its claim, its fix and measure, and its fix's ask, `the
  fix: done` with the check's result (`\`grep -c refund crontab.txt\` passed`), or `the fix: not
  done` with its progress; a click opens the fix's ask (ux/walks/desk-findings.json). The fix's
  ask is the one its act names. An act not started says so under its finding (`the fix:
  starting`, `unknown: <why>`, `refused: <why>`); a lesson's or an intake line's act not started
  is a line of its own (`rule <key>: refused: <why>`); a text dund could not read is the item's
  `refused: …`.
- **The approved text folds per line** (desk Markdown `fold`, in the document pane): each list
  line shows, and "brief" at its right opens the brief under it.

## Lessons (increment 4)

- dund, as it reads a report, looks for each finding's lesson in the person's other
  investigations (any session's, archived ones too). Found, the finding's `seen` names the
  first one: its item, its id, its claim and its fix.
- The pick then also proposes the rule change: one proposal per repeated lesson (`dunctl
  propose`'s path: an approve ask with one text artifact, `lesson-<key>.md`, its subject the
  investigation and its folder), its text naming the item, both findings, the rule file and the
  rule. The rule file is the folder's AGENTS.md, else its docs/nudges.md, else AGENTS.md; the
  rule is `- <key>: <the newer fix>. Found twice (…)`. A rule file with a symlink in its path
  under the folder is not proposed, so the person never approves a write through a link. No
  model call drafts it: the person reads
  it, and revises it on the proposal card, before anything changes.
- **Once per key for the person** (`lessonProposed`, from the outcomes on the person's
  investigations in dund's record, any session's, archived ones too; never another person's): a
  key proposed or started is not proposed again; a key rejected is proposed again only with
  another fix. The pick's line says why one was not.
- **Nothing is changed before approval.** The proposal's answer is dund's control; its wake
  runs no turn, so no model acts on the approval message.
- **Approved, the rule is dund's fix ask** (acttext.ParseLesson): a request from the
  investigation, its brief the approved line and file, its done when `grep -qxF '<line>'
  '<file>'`. The line and file are read from the artifact as approved, a revision included; the
  file must be under the subject's folder. A line with a backtick is refused (it would end the
  check's command). The child writes the file through its own tools; the grep is the check. dun
  writes no file.
- **The outcome goes on the investigation's item** (`lessons`: key, finding, fix, proposal,
  proposed, started or rejected, the file, the line, the fix's ask). The investigation's own
  session sets `proposed`; `started` and `rejected` are dund's, at the person's answer.
- The desk's finding shows `lesson <key>, found before: <claim> (ask:ya3 f2); a rule change is
  proposed` (then `its rule's fix: ask:ya9`, or `you rejected its rule`); the proposal is the
  existing proposal card.

Gaps: no before/after number (needs dund to run the measure); a fix child's done check runs in a
folder its model writes to, so it can edit the measure's test (out of scope here); a lesson's rule
is checked by grep, not written by dun, so the lesson's child writes the file through its own
tools and its sandbox is the limit on where; the rule's draft is fixed words; a prompt file is not
a rule file here; a lesson is matched by its exact key, never by meaning.
