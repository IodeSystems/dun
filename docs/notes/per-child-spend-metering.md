# Per-child spend/usage metering for a hosted sub-agent (research)

Base: main@5e7451945. Pinned agentkit: v0.53.0. Question: can a per-child
`spendmeter.Meter` be wired at the client, or is only an honest
child-tagged split from the child's own tally possible — without
double-counting or dropping the parent's shared-meter total?

## Answer

A per-child Meter at the client is still not needed, but the reason
changed when the `TraceID` question was settled against pinned
agentkit v0.53.0: the shared `OnUsage` hook *can* attribute a stamped
round to `child#N` (or `child#N.<kind>`) via `harness.ParseTraceID`,
without un-sharing the per-model client cache. `llm.Usage` does carry
caller identity — the trace id of the request that produced it.

What remains true: the parent's shared Meter must stay the single
source of truth for session totals and the ledger, and the child's own
tally (`subAgent.track`) is still the only per-child cost figure that
exists today. Attribution at the hook is not yet persisted: `Source`
and ledger `Entry` have no child field, so a child-tagged ledger line
is a tagging change to be designed, not something the shared client
already produces. And attribution covers only stamped calls: a call
that reaches the client with neither `ChatOpts.TraceID` nor
`WithTraceID(ctx)` gets an empty `TraceID` and cannot be attributed.

## The TraceID question, settled

`llm.Usage.TraceID` is populated at `OnUsage` in agentkit v0.53.0,
not assumed from dun's tests. The field is documented in
`llm/client.go` (Usage): "the X-Trace-Id this request carried:
`ChatOpts.TraceID`, else the id from `WithTraceID(ctx)`. Stamped by
the client, not read from the response". The sole production
assignment in the `llm` package is `llm/cost.go:387`
(`responseMeta.stamp`: `u.TraceID = m.traceID`), reached from
`metaFromCall` (`llm/cost.go:346-349`, `m.traceID =
identFor(ctx, opts).traceID`; `identFor` takes `opts.TraceID` else
the ctx id) through `stampFor`. Both `OnUsage` paths stamp before
firing: non-streaming (`llm/client.go:2539` `stampFor`, then
`:2549` `c.OnUsage(u)`) and streaming (the stream defer at
`:2660-2679` calls `OnUsage` on the already-stamped `lastUsage`, or
stamps a fresh `Usage` at `:2672` before `OnUsage` at `:2679`;
`stampUsage` stamps chunk usage before emission). Retry-consumed and
decode-error responses return before any `OnUsage`, so no unstamped
`OnUsage` path was found. Empty `TraceID` is legitimate only when the
request carried no id at all.

dun stamps the id. A child's harness gets
`cfg.Parent.trace.child(cfg.AgentID)` (`internal/harness/harness.go:1087`),
so its turn rounds are stamped with `mainRole()` = `child#N`
(`internal/harness/reasoning.go:97`, `trace.go:85-88`) and its side
calls with `child#N.<kind>` (`trace.go:91-96`). The shared closure
therefore sees `child#N` in `u.TraceID` for stamped child rounds
even though every sibling on one model arrives through the identical
client and `OnUsage` closure (`cmd/dun/config.go:185`,
`cmd/dun/main.go:861-888`).

Two dun consumers already read `u.TraceID`, from different sources —
do not conflate them:

- `internal/harness/roundstats.go:312` (`noteRound`) reads the
  `OnUsage` Usage: `NoteAs` invokes the round hook with the original
  `u` (`internal/spendmeter/ledger.go:369-387`), and `noteRound`
  already uses it — `sideKindOfTrace(u.TraceID)` for side-call roles
  and `RoundStat.Trace = u.TraceID`, with the comment at
  `roundstats.go:365-366` that "the client stamps the request's
  trace id on its usage (agentkit v0.46.0)". The parking/claim
  machinery in `trace.go` is the fallback only for rounds whose
  `Trace` is still empty.
- `internal/harness/fold.go:852` (`foldUsage.add`) reads stream-chunk
  usage from `collectReply`, not `OnUsage`; agentkit's `stampUsage`
  stamps chunk usage before emission, so the same id is present
  there when the fold call was traced.

Live evidence, not just reading: `TestTrace_MainRoundHeaderAndStats`
and `TestTrace_SideCallRole` in `internal/harness/trace_test.go` run
a real `llm.Client` against an httptest server with
`c.OnUsage = m.NoteAs(...)` and assert the ledger round's `Trace`
equals the `X-Trace-Id` sent, including `child#2.fold`. The new
`TestNoteAsRoundHookKeepsTraceID` in `internal/spendmeter/meter_test.go`
asserts `NoteAs` hands the round hook `child#N`, `child#N.<kind>`,
`main` and empty `TraceID` values verbatim — it fails if `NoteAs`
strips or rewrites the field, which is the attribution point.

## What is on base

- One Meter per engine process. `cmd/dun/main.go` builds one
  `spendmeter.NewMeter()`, sets its ledger and `SetSession(sessionID)`,
  and points every client's `OnUsage` at `usageFor(...)`, which calls
  `spend.NoteAs(Source{Provider, Key, Model, Role})` (RoleMain for the
  session client, RoleModel for every cached client). `NoteAs`
  (`internal/spendmeter/ledger.go`) folds into that one Meter and
  appends one ledger `Entry` per costed response.
- `Source` has Provider, Key, Model and Role only. There is no child,
  agent or session-of-the-child field, and `Entry` likewise has
  Time/Provider/Key/Model/Cost/Currency/Session/Turn — Session is the
  parent engine's `sessionID`, Turn is the parent's ended-turn count.
  A ledger line from a child is indistinguishable from a parent line
  on the same model *as written today*. The identity needed to tell
  them apart exists only in `u.TraceID`, which neither `Source` nor
  `Entry` captures.
- A hosted sub-agent has no engine, process or client of its own.
  `internal/dund/hosted.go`: "a session of its own to every client …
  whose engine is its parent's". `internal/harness/subagent.go:childConfig`
  derives the child's `Config` from the parent's, so `cfg.Spend` is the
  parent's Meter, and its `Client` is whatever `clientFor` resolved.
- Children on a model share one client. `cmd/dun/config.go:
  clientCachePolicy` caches by address+model+data-policy and sets
  `c.OnUsage = usageFor(...)` once, at construction. The comment states
  the reason: two clients on one model would each think they had the
  endpoint to themselves and back off independently against one shared
  rate limit; children on the same model must contend through ONE client.
  Two siblings on the same model therefore arrive through the identical
  `OnUsage` closure — but, since v0.53.0, distinguishable by the
  stamped `TraceID` in the Usage that closure receives.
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

1. It is not needed for attribution. The attribution point that was
   thought missing — caller identity in `OnUsage` — exists as
   `u.TraceID`, stamped by agentkit from dun's own `child#N` roles.
   A per-child client would only duplicate that identity at greater
   cost.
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

Build per-child figures from two complementary sources, and say
exactly what each covers:

- From the shared hook (`OnUsage` / round hook), attribute every
  *stamped* round by `ParseTraceID(u.TraceID)`: role `child#N` is the
  child's turn round, `child#N.<kind>` its side call, `main` the
  parent's. This covers non-tee rounds too, whenever they went through
  a traced runner — the coverage question is tracer coverage, not tee
  coverage. Unstamped rounds (`TraceID == ""`) must be reported as
  unattributed, never guessed. `RoundStat.Trace` already records the
  id; persisting a child tag on `Source`/`Entry` is the follow-on
  design, and it must decide what an unstamped costed response means.
- From `subAgent.track`, cost by currency and costed-round count for
  the child's turn rounds (the tee path). Unreported cost stays
  unreported — `noteCost` already skips non-reported responses,
  matching the Meter's rule. Do not present track totals as the
  child's total spend until the non-tee paths are wired: side calls
  made through `untee` / other runners, and any round that does not
  pass through `teeTurn`, are invisible to `track` today. Wiring those
  into the same per-child hook (identity is available in the child
  Harness) is the fix, and it keeps the shared Meter as the only
  ledger writer.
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
3. Do not add a per-child `spendmeter.Meter` or un-share the client
   cache. Attribution belongs at the shared `OnUsage` / round hook
   via `ParseTraceID(u.TraceID)`; a child field on `Source`/`Entry`
   written from that is now a tagging design (unstamped rounds,
   nested `child#1.2` scopes, side-call kinds), not guesswork from a
   shared client. Until that design lands, dependents must not assume
   ledger lines can be split by child.

## What was not verified

- Whether every child round passes through `teeTurn` (compaction,
  rescue and side-call paths were not audited round by round). The
  coverage caveat in §"The honest split" stands until that audit is
  done. The `TraceID` attribution above is unaffected: it depends on
  tracer coverage of the runner, not on the tee.
- Whether any live child call path reaches a client without a traced
  runner (direct `ChatStream` on the raw client). Such a round would
  carry an empty `TraceID` and be unattributed; the audit in the
  previous bullet should name them.
