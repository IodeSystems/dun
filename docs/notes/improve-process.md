# Improve the process (F20)

source: Carl 2026-12-29 ("recursive process improvement for report/analyze/suggest fixes"),
docs/product.md F20. Builds on F19's `investigation` (docs/notes/intake.md). Graph:
docs/graphs/improve-process.yaml. Code: internal/findings, internal/yourasks,
internal/harness/findings.go.

Built: increments 1 to 4, then the subject-bound design (What is trusted).

Today (before F20): an investigation closes with `--report <file>`; dun checks the file exists
and is not empty, and the item shows it. Its findings are the report's prose and the chat's
text. Nothing picks one, nothing runs its measure again, nothing sees a lesson twice.

## What is trusted

Three review rounds found one class of bug (docs/decisions.md "An approval names its subject").
The shared cause: the engine, inside the model's reach, put together "approved for what" at each
act by joining three records it does not own. The approval named no subject. The item's steps
and folder were written by any agent through dund's ops (`asks set B --step <A's step>`, a fix
child's `--report`). Its own files (findings.json, intake.json, answers/) are the model's to
write. Each round closed one join, and the next found another.

The design now:

- **The approval names its subject.** The pick ask, the lesson proposal and the intake list ask
  carry a subject: the item (`ask:<id>`) and its folder. dund checks it when the ask is made (the
  item is the asking session's, the folder the item's; else the ask is refused) and copies it onto
  its decision when the person answers. The ask's text names both, so the hash the person
  approved covers them.
- **The engine reads the subject from dund's decision**, never from the item's steps, its
  folder as set later, or its own files (`dundApproved`, internal/harness/trusted.go). The
  version run is dund's copy, its hash dund's.
- **The subject is frozen once decided.** dund refuses a change to a decided item's steps, an
  agent's change to its done when or that of an ask from it, and the person's merge of it. A
  report is set once, by the item's own session or the agent on it; its findings and folder
  come with it, so they never change after the pick.
- **The engine runs no command of its own.** A pick or a lesson becomes a fix ask whose done when
  is the check: the existing done check runs it in the child's folder, and the ask is not done
  until it passes.
- **Who started what is the item's own session's.** dund accepts a change to an item's `agents`
  only from its own session, which spawns them; a fix of a finding (`fixes`) only from an
  investigation whose pick the person decided. A child's claim never reads as started.

findings.json and intake.json say only where this engine got to. Before each spawn, dund's record
of asks made from the item is read (`dundFrom`), so a reset record never starts a second child.
A start dun refuses is told to the person and put on the item (`refused`, shown in the desk). A
decision with its step and hash and no subject (recorded by a dund before subjects, or one rolled
back to it) is asked again, once: "dund was rolled back; approve again". A second such decision,
or one with no step or hash, is named ("dund is too old to check this approval; update dund");
nothing starts until it is updated.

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
- **The approval is dund's control**, with dund's copy of the version shown and the hash of
  the text shown; a file changed since is asked again and nothing starts (intake's check,
  `answeredCopy`, `sameAsShown`). The picks are parsed from that copy, checked against dund's
  decision (the ask, the step, the hash, the subject) at the start and at each resume
  (`pickTrusted`). The investigation and folder are the decision's subject, and the copy must name
  them; else the pick is `refused`.
- A pick line is cut at ` | fix:` and at the last ` | measure:`; the measure is the first
  span in backticks, so a command with a pipe (`grep x f | wc -l`) is kept whole.
- **Each picked finding becomes an ask**: a Your asks request `from` the investigation,
  `fixes` its finding, a child spawned in the folder, its brief the finding (claim, evidence,
  fix, measure) through the F22 check (no hold, as intake's). Each pick's state is written to
  `<plan dir>/findings.json` before and after its act, and the fix's ask before its child is
  spawned. A pick not done is checked in dund's record before its act (`pickExisting`): the
  investigation's ask for that finding with a child on it is done; no ask, it starts; an ask
  with no child is `unknown` (the spawn may have gone).

## Did the fix work (increment 3)

- **The fix's done when is the measure**: `<fix>; \`<measure>\` passes` (backticks in the fix
  become `'`, so the measure is the first span in backticks, `planfile.CheckCommand`). The
  existing done check runs it in the child's folder when the child sets the ask done: done is
  refused until it passes, and the passing check is the ask's evidence. No agent changes the done
  when of an ask from a decided item (its child included); only the person does.
- dun runs no measure itself: no before, no after, no second runner.
- The desk's item shows each finding: its claim, its fix and measure, and its fix's ask, `the
  fix: done` with the check's result (`\`grep -c refund crontab.txt\` passed`), or `the fix: not
  done` with its progress; a click opens the fix's ask (ux/walks/desk-findings.json).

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
- **Nothing is changed before approval.** The proposal's answer is dund's control (its words,
  `"): you approved "`, as `answeredCopy` reads them); its wake runs no turn, so no model acts
  on the approval message.
- **Approved, the rule is a fix ask** (`lessonFix`): a request from the investigation, its brief
  the approved line and file, its done when `grep -qxF '<line>' '<file>'`. The line and file are
  read from dund's decision (the artifact as approved, a revision included); the decision's
  subject is the investigation, and the file must be under its folder. A line with a backtick is
  refused (it would end the check's command). The child writes the file through its own tools;
  the grep is the check. dun writes no file. An approval found after a restart starts at the
  session's next turn (`findingsResume`); dund's record of an ask from the investigation with the
  same words stops a second one, and one with no child on it is `unknown`, for the person to
  check, never reported started.
- **The outcome goes on the investigation's item** (`lessons`: key, finding, fix, proposal,
  proposed, started or rejected, the file, the line, the fix's ask), set by the investigation's
  own session only.
- The desk's finding shows `lesson <key>, found before: <claim> (ask:ya3 f2); a rule change is
  proposed` (then `its rule's fix: ask:ya9`, or `you rejected its rule`); the proposal is the
  existing proposal card.

Gaps: no before/after number (needs dund to run the measure); a lesson's rule is checked by grep,
not written by dun, so the lesson's child writes the file through its own tools and its sandbox
is the limit on where; the rule's draft is fixed words; a prompt file is not a rule file here; a lesson is
matched by its exact key, never by meaning.
