# Improve the process (F20)

source: Carl 2026-12-29 ("recursive process improvement for report/analyze/suggest fixes"),
docs/product.md F20. Builds on F19's `investigation` (docs/notes/intake.md). Graph:
docs/graphs/improve-process.yaml. Code: internal/findings, internal/yourasks,
internal/harness/findings.go.

Built: increments 1 to 4.

Today (before F20): an investigation closes with `--report <file>`; dun checks the file exists
and is not empty, and the item shows it. Its findings are the report's prose and the chat's
text. Nothing picks one, nothing runs its measure again, nothing sees a lesson twice.

## What is trusted

**findings.json, intake.json and the plan dir's answers/ copies hold nothing trusted.** They are
the session's files, and its model can write them: a cache for the engine's own reading of
where it got to. Every field that drives an act (which investigation or meeting, which step,
the folder, the picks and their states, approved or not, whether a fix or a line's ask exists)
is read from dund's record at the moment of the act (internal/harness/trusted.go):

- the item: this session's, of its kind, archived included (`dundItem`);
- the step: one of the item's steps in dund's record (`dundApproval`); the approval dund's
  decision on it, the copy's hash dund's (`approvedText`); the version approved is what runs;
- the folder: the item's, read each time (spawns and measures);
- whether an act happened: the asks made from the item in dund's record (`dundFrom`), checked
  before every spawn, so a reset record never starts a second child;
- the "after": the fix's ask done in dund's record, and the item's `moved` not yet read;
- a lesson: the proposal approved on one of the item's steps, its key one of the item's
  findings', its outcome on the item.

A start dun refuses is told to the person and put on the item (`refused`, shown in the desk).
A dund too old to have a step and hash on its approvals is named ("dund is too old to check
this approval; update dund"); nothing starts until it is updated.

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
- The findings and the folder (and the later fields: `fixes`, `moved`, `lessons`) are kept in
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
  `[!]` blocked by you, its doc `<session dir>/findings-<item>.md`, the step's raw artifact.
  One line per finding, `- [x] f1: <claim> | fix: <fix> | measure: \`<command>\``, every box
  ticked. The person unticks what they leave out (multi-select by edit), or edits a fix or a
  measure, and approves. An edit is asked again, as intake's.
- **The approval is dund's control**, with dund's copy of the version shown and the hash of
  the text shown; a file changed since is asked again and nothing starts (intake's check,
  `answeredCopy`, `sameAsShown`). The picks are parsed from that copy, checked against dund's
  record of the approval (`approvedText`: the ask, the step, the hash), at the start and at
  each resume, never from the file now or findings.json (the model can write both). A pick set
  approved in findings.json and not in dund's record is `refused` (What is trusted).
- A pick line is cut at ` | fix:` and at the last ` | measure:`; the measure is the first
  span in backticks, so a command with a pipe (`grep x f | wc -l`) is kept whole.
- **Each picked finding becomes an ask**: a Your asks request `from` the investigation,
  `fixes` its finding, its done when `<fix>; \`<measure>\` passes`, a child spawned in the
  folder, its brief the finding (claim, evidence, fix, measure) through the F22 check (no
  hold, as intake's). The record is `<plan dir>/findings.json`, each pick's state written before
  and after its act, and the fix's ask written there before its child is spawned. A pick
  not done is checked in dund's record before its act (`pickExisting`): the investigation's ask
  for that finding with a child on it is done; no ask, it starts; an ask with no child is
  `unknown` (the spawn may have gone).
- A fix's done when names its measure in backticks, so the existing done check runs it in the
  child's folder: done is refused until it passes.

## What moved (increment 3)

- At the approval dun runs each picked measure once (the before), in the folder.
- dund tells the investigation's session when a fix's ask is set done; dun runs that finding's
  measure again (the after).
- **Only the approved command runs**: the measure is parsed from dund's copy of the version the
  person approved, checked against dund's record of the approval each time it runs
  (`pickTrusted`); nothing in a report, findings.json or a later edit adds a command.
- **The after runs only on dund's word**: dund's frame (a peer's message with the same lines
  is words), and dund's record has the fix's ask done, `fixes` that finding, `from` that
  investigation (`findingsRerun` reads the fix's ask, then the investigation, from dund), and the
  item's `moved` has no after yet. Else the person is told it did not run, and why.
- **Only the investigation's own session sets `moved`** (the Your asks store refuses another,
  a fix's child included): that session runs the measures.
- It runs on the session's check runner: its backend (the sandbox), never its shell. A host
  backend runs it in the folder; a sandboxed one only when the folder is the session's own
  (else the line says it did not run).
- The investigation's item gets one line per finding (`moved`): `f1: 2 → 1, pass`. The reading
  is the last number of the output's last line, else pass or fail by the exit. The person sees
  the line too. Each line keeps the command run (`measure`, as approved). The desk's item shows
  each finding: its claim, its fix and the measure approved (the report's until a measure ran),
  what moved, and a link to the fix's ask, `the fix: done` (ux/walks/desk-findings.json).

## Lessons (increment 4)

- dund, as it reads a report, looks for each finding's lesson in the person's other
  investigations (any session's, archived ones too). Found, the finding's `seen` names the
  first one: its item, its id, its claim and its fix.
- The pick then also proposes the rule change: one proposal per repeated lesson (`dunctl
  propose`'s path: an approve ask with one text artifact, `lesson-<key>.md`), its text naming
  both findings, the rule file and the rule. The rule file is the folder's AGENTS.md, else its
  docs/nudges.md, else AGENTS.md; the rule is `- <key>: <the newer fix>. Found twice (…)`. No
  model call drafts it: the person reads it, and revises it on the proposal card, before
  anything changes.
- **Once per key for the person** (`lessonProposed`, from the outcomes on the person's
  investigations in dund's record, any session's, archived ones too; never another person's): a key proposed or applied is not proposed
  again; a key rejected is proposed again only with another fix. The pick's line says why one
  was not.
- **Nothing is applied before approval.** The proposal's answer is dund's control (its words,
  `"): you approved "`, as `answeredCopy` reads them); its wake runs no turn, so no model acts
  on the approval message. Approved, **dun writes the rule line itself, no child**
  (`lessonStart`): the line and the rule file are read from dund's record of the decision (the
  artifact as approved, a revision included, never findings.json or the first text). The file
  must be AGENTS.md or docs/nudges.md under the investigation's folder (dund's record), with no
  symlink in its path from the folder down (`noLinkUnder`, each part Lstat-checked); else
  nothing is written, and the reason names the link. A line the file has already is not written again. Rejected, nothing
  changes. An approval found after a restart is written at the session's next turn
  (`findingsResume`).
- **The outcome goes on the investigation's item** (`lessons`: key, finding, fix, proposal,
  proposed, applied or rejected, the file and the line written), set by the investigation's own
  session only.
- The desk's finding shows `lesson <key>, found before: <claim> (ask:ya3 f2); a rule change is
  proposed` (then `its rule is in AGENTS.md`, or `you rejected its rule`); the proposal is the
  existing proposal card.

Gaps: a fix's after runs once, at its done (a later regression is a watch's, F23); a measure
in a sandboxed coordinator outside its own folder does not run; the rule's draft is fixed words,
appended as the last line of the file, not placed in a section; a prompt file is not a rule file
here; a lesson is matched by its exact key, never by meaning.
