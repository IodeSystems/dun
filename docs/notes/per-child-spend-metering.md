# Per-child spend/usage metering for a hosted sub-agent (research)

Base: main@76c3d2500. Question: can a per-child `spendmeter.Meter` be wired
at the client, or is only an honest child-tagged split from the child's own
tally possible — without double-counting or dropping the parent's
shared-meter total?

## Answer

Only the child-tagged split from the child's own tally is possible with the
current client wiring. A per-child Meter at the client would require
un-sharing the per-model client cache, which exists precisely so children
on one model contend through one client. The child's own tally already
exists (`subAgent.track`); it is fed only from the child's turn tee, so a
split built on it must be labelled as turn-round spend, not total spend,
unless the remaining paths are wired too. The parent's shared Meter must
remain the single source of truth for session totals and the ledger.

## What is on base

- One Meter per engine process. `cmd/dun/main.go` builds one
  `spendmeter.NewMeter()`, sets its ledger and `SetSession(sessionID)`,
  and points every client's `OnUsage` at `usageFor(...)`, which calls
  `spend.NoteAs(Source{Provider, Key, Model, Role})` (RoleMain for the
  session client, RoleModel for every cached client). `NoteAs`
  (`internal/spendmeter/ledger.go`) folds into that one Meter and appends
  one ledger `Entry` per costed response.
- `Source` has Provider, Key, Model and Role only. There is no child,
  agent or session-of-the-child field, and `llm.Usage` carries no caller
  identity. `Entry` likewise has Time/Provider/Key/Model/Cost/Currency/
  Session/Turn — Session is the parent engine's `sessionID`, Turn is the
  parent's ended-turn count. A ledger line from a child is
  indistinguishable from a parent line on the same model.
- A hosted sub-agent has no engine, process or client of its own.
  `internal/dund/hosted.go`: "a session of its own to every client … whose
  engine is its parent's". `internal/harness/subagent.go:childConfig`
  derives the child's `Config` from the parent's, so `cfg.Spend` is the
  parent's Meter, and its `Client` is whatever `clientFor` resolved.
- Children on a model share one client. `cmd/dun/config.go:
  clientCachePolicy` caches by address+model+data-policy and sets
  `c.OnUsage = usageFor(...)` once, at construction. The comment states
  the reason: two clients on one model would each think they had the
  endpoint to themselves and back off independently against one shared
  rate limit; children on the same model must contend through ONE client.
  Two siblings on the same model therefore arrive through the identical
  `OnUsage` closure. Nothing in that closure can tell them apart.
- The child's own tally exists independently of the client.
  `subAgent.track` (`internal/harness/conduct.go`) holds `usage`,
  `rounds`, and `cost` by currency with `costRounds`, fed by
  `track.noteCost(llm.Usage)`. It is called only from the `usage`
  callback installed by `teeTurn` (`internal/harness/reasoning.go`),
  i.e. only for rounds going through the turn's reasoning tee. It is
  keyed by the `subAgent` itself (`h.self.track`), so attribution is
  exact for what it sees. `AgentInfo` (`subagent.go:Agents`) already
  surfaces a child's `Tokens` via `sa.spent()` but no cost field.
- The parent's turn/budget machinery reads the shared Meter only:
  `gateUsage` in `cmd/dun/spend.go` checks `ModelBudgets()` /
  `SessionBudget()` after each note. A second Meter per child would not
  be consulted by those stops unless they were rewired, and seeding
  (`internal/spendmeter/seed.go`) keys on the parent session id and
  ledger Session field.

## Why a per-child client Meter is not a wiring change

1. The attribution point does not exist. `OnUsage` is per-client, set
   once; the call that produced the usage carries no child id. Tagging
   would have to happen before the call (a per-child client) or after
   (a harness-level hook that knows which child is running — the tee
   already has that identity, the client does not).
2. A per-child client breaks the cache's contention invariant and
   multiplies retry/rate-limit state per child. That is a behaviour
   change to rate limiting, not a metering change.
3. Even with per-child clients, the shared Meter would still need every
   child note forwarded into it, or session totals and the ledger would
   drop child spend. The child Meter would then be a second fold of the
   same `llm.Usage`, and the two folds could drift (e.g. the
   non-own-key Limits/KeyBudget stripping in `NoteAs`, turn handling in
   `EndTurn`).

## The honest split

Build per-child figures from `subAgent.track`, and say exactly what they
cover:

- Cost by currency and costed-round count for the child's turn rounds
  (the tee path). Unreported cost stays unreported — `noteCost` already
  skips non-reported responses, matching the Meter's rule.
- Do not present track totals as the child's total spend until the
  non-tee paths are wired: side calls made through `untee` / other
  runners, and any round that does not pass through `teeTurn`, are
  invisible to `track` today. Wiring those into the same per-child
  hook (identity is available in the child Harness) is the fix, and it
  keeps the shared Meter as the only ledger writer.
- Reconciliation invariant: sum over children of track cost, plus the
  parent's own rounds, must not be claimed to equal `Meter.Session`
  unless every costed response passes through both folds. A composition
  test should drive a child through the tee and assert the shared
  Meter's total moved by exactly the child's track delta and that no
  ledger line is duplicated.

## Recommendation for the follow-on work

1. Surface `track` cost (and rounds) on `AgentInfo` / the plan row,
   labelled as turn-round spend, with the coverage caveat above.
2. Wire the remaining child call paths into the same per-child
   `usage` hook, then drop the caveat and add the reconciliation test.
3. Do not add a per-child `spendmeter.Meter` or a child field to
   `Source`/`Entry` until a design exists for un-sharing the client
   cache; a ledger child tag written from the shared client would be
   guesswork, not attribution.

## What was not verified

- Whether every child round passes through `teeTurn` (compaction,
  rescue and side-call paths were not audited round by round). The
  coverage caveat in §"The honest split" stands until that audit is
  done.
- No code was changed and no tests were run; this is a reading of
  base main@76c3d2500.
