# Session meter vs transcript model-call count: 54 vs 56

Research for the S11 owner-sim finding (ux/sims/s11-artifact-edits.md,
run-1 `sim-s11-artifact-edits-20261224-081915/run-1`): the session's
stats.json `meter` shows 54 calls; the chats' transcripts show 56
(41 parent, 15 artifact chat `sub1`). Question: which two transcript
calls miss the meter, and at which layer each is dropped?

## Answer

The two rounds cannot be named from the checkout: the run-1 artifacts
are not in it (no `sim-s11-artifact-edits-20261224-081915` under
`ux/sims/` or anywhere in the tree; the cited `/tmp/.../run-1` path is
outside the checkout). What the code shows is that the comparison
itself mixes two different partitions, so "two missing calls" is not
a drop at one layer. The meter and the transcript counts are built
by different mechanisms, in different processes, over different sets
of rounds:

- The parent meter counts every `llm.Client.OnUsage` in the parent
  process, including side calls that write no transcript entry.
  54 = 41 chat rounds + 13 rounds with no transcript entry.
- The artifact chat runs in its own engine process (since 6e, no
  child runs in its parent's engine), with its own meter and its own
  stats file. None of its 15 rounds can reach the parent's meter.
  56 = 41 + 15 is a sum over two processes' transcripts, compared
  against one process's meter.

The net difference of 2 is the coincidence of +13 side calls in the
meter and -15 sub-chat rounds outside it. There is no single layer
that dropped two completed chat rounds; both partitions disagree
with the meter in opposite directions.

## Enumeration: meter increments

The meter is incremented in exactly one place:
`spendmeter.Meter.Note` (`internal/spendmeter/meter.go`), called
only from `NoteAs` (`internal/spendmeter/ledger.go`), which is the
`llm.Client.OnUsage` hook. `Note` does `m.calls++` unconditionally
per response, then folds tokens/cost. Call sites that wire a client
to it, all through `usageFor` in `cmd/dun/main.go`:

1. The session client (`main.go`: `client.OnUsage = usageFor(...)`,
   role `main`).
2. Every per-model cache client (`clientCachePolicy`,
   `cmd/dun/config.go`: `c.OnUsage = usageFor(u, k, model)`, role
   `model`) — sub-agents, tier side calls, and any other client the
   cache builds.
3. The vision fallback client (`cmd/dun/images.go`).

Persistence: `cfg.OnRound` (`main.go`) calls `tally.save`, which
rewrites the session's `<id>.stats.json` with `spend.Counts()`
(`cmd/dun/tally.go`). OnRound fires from `Harness.noteUsage`, the
`agent.Session.OnUsage` callback (`internal/harness/harness.go`,
`compaction.go`), i.e. per chat round of that process's own
session. A restart re-seeds the meter from its own stats file plus
the spend ledger (`seedTally`, `spendmeter.Seed`).

Not counted by construction: responses that never reach `OnUsage`
in agentkit (decode-error returns before the `OnUsage` call in
`llm/client.go`; retry-consumed responses), and any client built
without `OnUsage` (none in `cmd/dun` for model calls; `ragd`
embedding/probe clients are not session model calls).

## Enumeration: transcript rounds

The sim's per-chat counts come from `chatSpend`
(`tools/ux/simstate.go`): one count per line in a
`<id>.jsonl` / `<id>.sub<n>.jsonl` transcript that has a `Usage`
field. Entries are written by agentkit's session store after a
chat round completes; `h.noteUsage` (the `agent.Session.OnUsage`
callback) is the harness-side tally for the same round. Side calls
(fold, suggest, commit, rescue, vision, memory fork) go through
`traced`/`sideRunner` runners on the same metered clients, so they
increment the meter, but they are not chat rounds and write no
chat-transcript entry with `Usage` in the parent file (fold usage
is only summed for its ledger line, `internal/harness/fold.go`).

Child sessions: `internal/harness/subagent.go` states "No child
runs in its parent's engine (6e)". An artifact chat is spawned by
dund as a new session `<parent>.1` (`internal/harness/artifactchat.go`,
`StartArtifactChat` -> `SpawnOwner` -> dund `plan_spawn`), whose
transcript is `<parent>.sub1.jsonl` (`sessionFileName`,
`internal/harness/childid.go`) and whose stats file is
`<parent>.sub1.stats.json` (`statsPath` on that file). It builds
its own `spendmeter.NewMeter()` in its own `cmd/dun` process.
`tools/ux/simstate.go`'s Spend section still describes the parent
meter as "its sub-agents' and artifact chats' turns included,
since they run in its engine" — stale since 6e. The parent's
`stats.json` meter therefore excludes sub1 by construction, and
`renderRecords` prints the parent meter beside both chats'
transcript counts as if they were one partition.

## What is not established

- Which 13 of the parent's 54 metered rounds are side calls, and
  their kinds (fold vs suggest vs commit vs vision vs other).
  Needs the run-1 `records/raw/*.stats.json` and rounds ledger.
- Whether sub1's own stats file counted 15 or 15 + its side calls.
- Whether any completed chat round in either chat was dropped at
  `OnUsage` (decode-error / retry-consumed) or at `tally.save`
  (a round after the last `OnRound` save). Code paths for both
  exist; run-1 evidence is needed to say either fired.
- Whether a fold summary entry ever carries `Usage` in a
  transcript (agentkit Shaper), which would move a round between
  the two sets above.

## Fix direction (for the dev subtask, after the F8 spec row)

Do not patch the meter to "find two rounds". The sum-to-meter
promise needs a defined partition first: either (a) the sim's
records aggregate each chat's own stats file and compare per-chat
meter to per-chat transcript, with side calls counted in a stated
way, or (b) dund aggregates child meters into the parent's
reported total. The parent meter over-counting vs its own
transcript (+side calls) and under-counting vs the combined
transcripts (-sub chat) are two separate rules, and the spec row
should state both.
