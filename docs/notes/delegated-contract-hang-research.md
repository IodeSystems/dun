# Why TestNotices_DelegatedContract hangs: research

Question: which stage stalls — owner queue start (SID never set),
planChanged/route/Tell delivery, or the notice waiting on
turning/turnEnded flush — and can any of them wait indefinitely
under full-suite load?

Read at dispatch base. No production code changed. A temporary
probe test (since removed) and a 50× stress run are the runtime
evidence; no log survives from the one 3-minute run, so that run
itself cannot be re-attributed.

## Verdict

The first wait, "the owner's session" (`notices_test.go:142`),
stalls on a `startFailed` latch, not on a slow start. A start
that loses its ~65s bound returns an error, `StartOwner` latches
`startFailed`, and `OwnersNow` then reports the owner not owed
forever. `Kick`/`Poke` never re-start it. Only a new `deliver`
to the owner clears the latch, and in this test no deliver to
the owner happens until after the first wait passes. The
second wait (contract notice delivery) has no minutes-long
stall in this test's shape: delivery is Put-first and
race-guarded, and the fake agent answers every non-slow prompt
with `end_turn`, which fires `turnEnded` and the flush.

## The start is bounded; a lost start latches

- `delegateSpawn` (`tasks.go:1223`) queues the kickoff through
  `deliver` (`tasks.go:1000`: not running, so queued,
  `startFailed` cleared, `q.Wait`, `q.Poke`), then calls
  `h.q.Kick()` (`tasks.go:1293`).
- `Queue.Kick` → `decide` grants a slot only for an `Owed`
  owner, then runs `Queue.start` async (`queue.go:557, 588`).
  `OwnersNow` (`tasks.go:784`) sets
  `Owed = !running && Paused == "" && !startFailed && (Queued > 0 || UntilOn)`.
- `StartOwner` (`tasks.go:797`) sets `running, turning,
  startFailed = true, true, false`, then for a new owner calls
  `startPrompted` with a `initTimeout+time.Minute` context
  (`tasks.go:813`). `startPrompted` (`projectsrun.go:401`) runs
  `initialize` and the `session/new` loop on an inner
  `initTimeout+5s` context (65s: `agent.go:42`). `before(sid)`
  — the only place `o.SID` is set — runs only after a
  `session/new` response, before the prompt is sent
  (`projectsrun.go:434-441`). So a start cannot be merely
  slow for 3 minutes: it either sets SID within ~65s or
  returns an error.
- On error `StartOwner` sets `running, turning = false, false`,
  restores `Queued`, and sets `startFailed = true`
  (`tasks.go:822-824`). `Queue.start` then deletes `held` and
  Poke()s (`queue.go:588-601`) — but `decide` sees `Owed`
  false, so nothing re-starts it. The only `startFailed`
  resets are a new `StartOwner` (never called again) and
  `deliver`'s not-running branch (`tasks.go:1010`).
- The rescue cannot come from the test: the `SetMeta` edit
  after `delegateSpawn` emits no notice. `Route`
  (`notice.go:220-226`) requires a contract change and
  `By != ""`; the edit's `By` is `""` and `contract` ignores
  meta, so no `ToOwner` notice, no `Tell`, no `deliver`. The
  contract edit that would deliver is gated behind the first
  wait itself.

Probe (temporary test, removed after the run): an owner put in
exactly the error-branch state (`running, turning, SID =
false, false, ""`, `Queued = ["probe"]`, `startFailed = true`)
reported `Owed` false, stayed un-started through `Kick` and
`Poke`, and started only after a `deliver`. The latch is
reachable and `Kick`/`Poke` do not clear it.

## The second wait does not stall for minutes here

- `Plan.Edit` → `Sink` → `bg.Go(planChanged)` (`service.go:179`,
  `tasks.go:564`). `planChanged` (`tasks.go:598`) runs
  `writeTasks("")`, `xneeds.Sync("")`, then `route` → `Tell`.
  In this test there are two plans and no `needs` refs, so
  `Sync` loads plans and delivers nothing; `writeTasks` is
  file reads/writes and a listing. Neither holds a lock across
  a wait and neither can block for minutes on this shape;
  `bg.Go` only delays scheduling under load.
- `Tell` (`tasks.go:658`) Puts the notice first, then flushes
  only when `Wake && !turning(to)`. `turnEnded`
  (`tasks.go:1107`) clears `turning` in `update`, then calls
  `flushTurn`, which takes what `Tell` put while turning.
  Put-before-check plus flush-after-clear closes the race.
  `turnEnded` runs as `go a.turnEnd` on every
  `session/prompt` response (`agent.go:1551-1554`).
- The owner is started with a non-slow kickoff prompt and the
  notice is a non-slow prompt; the fake agent answers both
  with `stopReason: end_turn` (`gw_test.go` default branch).
  So the turn ends and the flush fires. A second-wait hang
  would need a lost prompt response or a dead process, not a
  slow delivery. After SID is set, even a dead process
  re-arms: `stopped` → `released` clears `running`/`turning`,
  and a later `deliver` queues and Poke()s the owner.

## Stress evidence

- `TestNotices_DelegatedContract` alone: pass (0.3s test time).
- 50× with `GOMAXPROCS=2` while `go test ./internal/plansvc/ -count=2`
  ran concurrently: 50/50 pass. One iteration took 19.32s —
  starts do get slow under load, consistent with a 65s bound
  being approached, but none latched in 50 runs. The original
  run needs a full `make test-changed` load to lose the
  initialize/`session/new` bound; this environment did not
  reproduce it.

## What the fix must do

In production code, in the start path (`internal/acpgw/tasks.go`
/ `internal/plansvc/queue.go`): a failed or lost owner start
must become owed again on a later `Kick`/`Poke`, not latch
forever on `startFailed`. Do not raise `noticeBound`
(`notices_test.go:114`) and do not add a test wait. Any
re-arm must keep the existing dedup: `Queue.starting` /
`held` are held until `StartOwner` returns, so a retry must
not start a second copy while one is under way.

## Residual uncertainty

The one 3-minute run left no log, so "startFailed latch" is
the only stage shown to wait indefinitely and to fit the
SID-never-set wait; it is not directly observed from that
run. A prompt response lost after SID was set (process
death mid-turn with a notice already Put) can also leave an
Inbox notice unflushed, because `released` clears `turning`
without calling `flushTurn` — a narrower, second-wait gap
the dev subtask should check, not the explanation of the
observed hang.
