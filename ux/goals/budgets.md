# The core flow within the budgets: open at once, changes shown at once, no flaps
fixture: empty
target: phase 0

This goal is phase 0's target (docs/product.md "Phase 0, step by step",
step 6): the measurement phase 0's builders run to prove their fix. It
fails today, by design; the numbers it fails with are the baseline in
docs/notes/budgets.md. Nothing gates on it: CI runs no trial, and the
`target:` line above marks it as a target, not a gate, for anything that
ever runs all goals (`ux goal target` prints it). When phase 0 lands and it
passes, drop the `target:` line and it is an ordinary goal.

## Task

You keep drafts in the folder "drafts". Start a new ask there: "plan and
write a welcome note for drafts". The assistant plans it and asks you to
approve the note; approve it. Wait until it says it is finished. Then
start another new ask, but go back to the first one instead and open its
chat. Last, add the folder "recipes" to the desk.

## Checks

- the note was approved: `ux check proposal approved "welcome note"`
- the note was written: `ux check file drafts/welcome.md "Welcome"`
- each open shows its screen and takes input within 100 ms: `ux check open-to-screen -budget 100ms -click "New ask" -click "plan and write" -click "Mark as project"`
- each change dun made is on screen within 500 ms: `ux check change-to-screen -budget 500ms`
- no state flaps: `ux check flaps -window 3s`
- the finished ask keeps its plan under its row: `screen "Write the welcome note · done · wrote welcome.md"`
- recipes was added: `screen "recipes"`

## Script: old

The budgets were the Asks view's list's, and that view is gone
(docs/notes/desk-asks.md phase g). This script makes the same ask as a
session on the desk, for the harness's test; once it is finished, the side
bar grouped by what was asked shows its plan under its row (phase c).

look
click "New session"
click "drafts"
click "Start session here"
click "Message"
type "plan and write a welcome note for drafts"
key Enter
wait "drafts proposes"
click "drafts proposes"
click "Approve"
wait "Finished: welcome.md is written"
look
click "Switch to…"
type "Keyboard"
click "Keyboard shortcuts"
click "Group by what was asked"
key Escape
look
