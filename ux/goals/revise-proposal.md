# Revise a proposal by discussing it
fixture: perf

## Task

The assistant working in the folder "work" proposed a post for the team.
Before you approve it, have it say "three times faster" where it says
"3x faster": open the proposal's discussion (not the main chat) and ask:
change "3x faster" to "three times faster" in the proposal. Then look at
the proposal again.

## Checks

- the revision is what waits on you: `ux check pending "three times faster" -within 60s`
- the first version no longer waits on you: `ux check pending "3x faster" -count 0 -within 20s`
- the card shows the revision as its new version: `screen "revised in discussion"`

## Script: old

look
click "work proposes"
click "Ask about this item"
type "change '3x faster' to 'three times faster' in the proposal"
key Enter
look

## Script: asks

look
click "work"
click "Can we summarize the work done on friday?"
click "Discuss"
click "Ask about this item"
type "change '3x faster' to 'three times faster' in the proposal"
key Enter
look
