# See what an ask did once its last open step is withdrawn
fixture: perf

## Task

The assistant working in the folder "work" proposed a post for the team,
the last open step of its plan, and the team no longer wants it. Open the
proposal's discussion (not the main chat) and say: drop this, the team
does not need the post. Then open the ask again and check what it did:
each step of its plan, how each ended, and the files it wrote.

## Checks

- the proposal no longer waits on you: `ux check pending "post for #team" -count 0 -within 60s`
- it was withdrawn, on the record: `ux check proposal withdrawn "post for #team"`
- the finished ask keeps its plan: `screen "Gather what was done on Friday"`
- the withdrawn step says so: `screen "Withdrawn by its discussion: drop this"`
- what it wrote is said on its step: `screen "wrote friday-summary.md"`
- its steps are listed once: the sub-agent that gathered is under its step, not again after the steps: `screen -not "Gather what was done on Friday · sub-agent"`
- no variable listed as a file: `screen -not "$DUN_PLAN"`
- the done ask's tree is still shown under its row: `screen "Hide work Can we summarize's tracked work"`
- nothing in work needs you: `screen -not "work · dun.managed @ laptop · closed, waiting on you"`

## Script: old

The desk's side bar grouped by what was asked draws the ask's tree under
its row (docs/notes/desk-asks.md phase c): its steps, each with how it
ended and what it wrote, shown until the person folds it, and still shown
once the ask is done.

look
click "work proposes"
click "Ask about this item"
type "drop this, the team does not need the post"
key Enter
look
click "Switch to…"
type "Keyboard"
click "Keyboard shortcuts"
click "Group by what was asked"
key Escape
look
