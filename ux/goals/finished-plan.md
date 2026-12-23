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
- what it wrote is there to open: `screen "friday-summary.md · wrote"`
- its steps are listed once, in the plan, not again in focus: `screen -not "Gather what was done on Friday · done"`
- no variable listed as a file: `screen -not "$DUN_PLAN"`
- nothing in work needs you: `screen "Nothing needs you"`

## Script: old

The old view shows no finished plan: this goal is the Asks view's.

look
click "work proposes"
click "Ask about this item"
type "drop this, the team does not need the post"
key Enter
look

## Script: asks

look
click "work"
click "Can we summarize the work done on friday?"
click "Discuss"
click "Ask about this item"
type "drop this, the team does not need the post"
key Enter
click "work"
click "Can we summarize the work done on friday?"
look
