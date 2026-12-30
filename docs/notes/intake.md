# Intake (F19)

source: Carl 2026-12-29 ("go to a meeting and throw 7 new obligations across existing and new
projects"), docs/product.md F19. Graph: docs/graphs/intake.yaml. Code: internal/harness/intake.go.

- **The person says so.** A message to a root session whose first word is `intake` (`Intake:
  weekly sync with ACME`, then the notes) is intake. No model call decides it: a guess that
  splits one ask into seven is the costlier miss. The F22 check does not run on it.
- **One side call, kind `intake`** (`rewriteOnce`, the side runner, tier medium). It gets the
  notes, the person's open asks across every session (`dunctl asks ls --all`, Your asks not
  archived: reading is open) and the folders of the person's sessions. Its reply is one line
  per obligation, `<kind> <target> | <title> | done when: <check>`, or `NONE`.
- **Kinds:** `extend <ask>`, `refine <ask>`, `new <folder>`, `investigate <folder>`. An
  investigation's done when is fixed: "the report is in front of the person".
- **The owner is dun's:** an ask's owner is its root session (its chain's last, else its
  session); a new or investigate line's is this coordinator, which spawns it. A line that
  cannot start (no such open ask, a relative folder, no done when) says `fix: <why>`.
- **The list is one item:** `<session dir>/intake-<n>.md`, numbered lines, then the notes. A
  step of the coordinator's plan, `[!]` blocked by you, an approve ask with `doc:` the file
  (docs/sessions.md "Asks on plan steps"), and the step's raw artifact (`artifact:`), which the
  desk edits in place.
- **One pass:** the person edits the file: a line's words, its target (a move) or deletes it (a
  drop). dund's Live tells the owner of the edit; dun reads the file again, sets each owner,
  writes it back and asks again on the same step, so the card shows it. A notice of an edit
  after the answer asks nothing.
- **The approval is dund's control, never a message.** An approve ask's answer from a process
  inside a session is refused, as a proposal's is (dund `PlanAnswerFrom`). The control's line
  names dund's copy of the version shown (`answers/<ask>-r0-<file>`) and the hash of the text
  shown (`sha256:<hex>`). dun runs that copy only when dund's record of the approval (kept
  before the control goes, read through the proposal status) is of that ask, on that step,
  with the copy's hash and a subject (`approvedText`). The subject is the meeting and its
  folder: the list's ask names it, dund checks it at the ask (the asking session's item) and
  copies it onto its decision, and the file names it (`Item: ask:<id>`, `Folder: <folder>`), so
  the hash covers it (`dundApproved`). Once decided, the meeting's steps stay and it is never
  merged. The plan dir and intake.json are writable by the session's model, so neither starts
  work on its own (docs/notes/improve-process.md "What is trusted"): the meeting, its words and
  notes, and whether the list or a line already started are read from dund's record at the
  start. A list set approved there and not in dund's record is `refused`, on the
  meeting's item too. A digest's intake notices are taken out and the rest runs as a turn
  (`takeNotices`, shared with F20). A file that differs from the copy (an edit not yet asked again)
  starts nothing: the list is asked again. The approval's wake and the edit's notice run no
  model turn.
- **Each child's brief is in the list**, indented under its new or investigate line (the desk
  folds it under the line): the title, done when, folder and notes through the F22 check before
  the ask (MISSING runs the rewrite, BLOCKING takes the recommendation as an assumption; nothing
  holds). The hash the person approves covers it.
- **On approval, dund makes the acts** (docs/notes/improve-process.md "What is trusted";
  internal/dund/acts.go), from the text shown, one per line, keyed by the approval and the
  line's number:
  - `new`, `investigate`: a Your asks record (request or investigation, `from` the meeting, its
    done when the line's, the person's); its child spawns in the line's folder under the
    meeting's session, its first message the line and its brief as approved.
  - `extend`, `refine`: a refinement of the target ask (`more`), and a waking notice to its root
    session with the delta (one dot: no edit of its plan).
  - A line that cannot start is refused with its `fix:`.
  The engine shows the acts dund made.
- **The meeting** is one Your asks record, kind `meeting`, made with the list: its words the
  `intake` line, its step the list's, its `items` the address of each line's ask, set by dund
  with the acts.
  Its new asks are `from` it, so the desk shows them under it.
- **Restart:** dund's (improve-process.md "What is trusted"): an act recorded and not started
  is found by its child's key, or started once.
- **Investigate closes on a report:** `dunctl asks set <id> --state done --report <file>`. dun
  checks the file exists and is not empty; the store puts it on the item (`report`, and its
  evidence), which Your asks shows and opens. An investigation set done with no report is
  refused.

Gaps: the card follows an edit only by dund's notice of it (a lost notice: the approval asks
again); a spoken note is the client's dictation; the meeting's own done is the person's accept;
a list resumes only when the session runs a turn.
