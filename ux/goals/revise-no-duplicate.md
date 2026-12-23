# After a revision, one item waits on you
fixture: perf

## Task

The assistant working in the folder "work" proposed a post for the team.
In the proposal's discussion (not the main chat), ask: change "3x
faster" to "three times faster" in the proposal. Then go back to work's
list and count what needs you: the post should be there once.

## Checks

- the revision landed: `ux check pending "three times faster" -within 60s`
- the post waits on you once: `ux check pending "post for #team" -count 1`
- the list says one item needs you: `screen "1 needs you"`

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
click "work"
look
