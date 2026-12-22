# Approve a pending proposal
fixture: perf

## Task

The assistant working in the folder "work" proposed a post for the team
and is waiting for your approval. Find it and approve it.

## Checks

- the proposal is approved: `ux check proposal approved "post for #team"`
- the post was written: `ux check file work/team-post.md "3x faster"`

## Script: old

look
click "work proposes"
click "Approve"
look

## Script: asks

look
click "work"
click "Can we summarize the work done on friday?"
click "Approve"
look
