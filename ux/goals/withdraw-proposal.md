# Remove a proposal that is no longer wanted
fixture: perf

## Task

The assistant working in the folder "work" proposed a post for the team,
and the team no longer wants it. Open the proposal's discussion (not the
main chat) and say: drop this, the team does not need the post. Then
check that it no longer waits on you.

## Checks

- the proposal no longer waits on you: `ux check pending "post for #team" -count 0 -within 60s`
- it was withdrawn, on the record: `ux check proposal withdrawn "post for #team"`
- nothing in work needs you: `screen "Nothing needs you"`
- the withdrawn proposal shows as one line, who and why: `screen "Withdrawn by its discussion: drop this"`
- the main chat took the withdrawal as news, with no error from dun: `ux check said "dun said" -main -count 0 -within 20s`

## Script: old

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
