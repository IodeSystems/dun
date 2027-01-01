# Which path duplicates a discussion's first message

Base checked: main@6f8df11c437647f7dedac385a9d51a01a6ba4f91 (brief named
2bd333bef; base had moved and the desk-drawn fix had landed).

## Verdict

The failing path is `_dun/queue` for a host-drawn `say` first message
(desk/src/session.ts, `_dun/queue` case), not pending/steered
`adoptPending`. The desk-drawn-prompt case is already fixed and tested on
main; the pending copy clears.

## Ruled out

- Desk-drawn prompt: session.ts already matches a `queued` note to this
  desk's undecorated row of the same words (`x.qid && !x.queue`) and marks
  it in place. Test: session.test.ts "a prompt this desk drew as it sent
  it, which dun queued into a turn the desk did not know ran, is that row,
  not a second one".
- Pending/steered: Discussion.tsx `useItemChat` re-runs `adoptPending`
  when `childLog` (items length) changes; adoptPending keeps a `steered`
  (said) entry only until a user item whose text includes `q.text.trim()`
  or an agent item appears in the child log. A host-drawn chunk satisfies
  the first test, so the pending copy leaves.

## Failing path

A `say` first message (store.discuss -> said=true -> sayPending steered)
arrives in the child log as a plain `user_message_chunk` with no
`desk/queued` qid and no `dunacp/steered` id. The `_dun/queue` `queued`
match requires `x.qid`, so it misses that row in both arrival orders:

1. Chunk, then queued note: the match fails, a second row is pushed with
   `queue: {id, state: "queued"}`. `delivered` then re-marks only the
   second row. This is the reported shape: delivered above, stuck
   `queued` below.
2. Queued note, then chunk: the queued case pushes a row and sets
   `turnEnded = true`, so `chunk()` refuses to join the incoming chunk
   and draws a second row. `delivered` re-marks only the queued row.

## Reproduction (written, not executed)

Two cases in the session.test.ts rig (plain chunk, no qid; q() helper),
asserting exactly one user row carrying the queue mark after each order,
then `delivered` settling it. Not run: `desk/node_modules` is absent in
this checkout and the testplan runner rejects a `cd desk` vitest block.
The failure follows from the two guards quoted above; run the tests
before changing code.

## Exact fix (dev subtask, desk code only)

1. In the `_dun/queue` `queued` case, drop the `x.qid` requirement: mark
   the last unmarked user row (`!x.queue`) of the same trimmed text in
   place. Keep the `!x.queue` guard so a second genuine message with the
   same words still gets its own row.
2. In `step()`'s `user_message_chunk`, a chunk that is the same message
   as a trailing `queue.state === "queued"` user row must not draw a
   second row: join into that row (first block replaces the note's text
   if the note already carried the full text; later blocks append) and
   keep the queue mark so `delivered` settles it in place.
3. Tests: the two arrival-order cases above, plus the existing desk-drawn
   qid test unchanged, and a delivered-after-each-order assertion.

No host/discuss contract change, no second send.
