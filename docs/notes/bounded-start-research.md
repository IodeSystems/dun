# Bounded sub-agent starts: research

Question: in the current queue path, which step blocks a start, and
what stop/cancel already reaches an in-progress start?

Read at dispatch base. No code changed. The old spawnGated/spawnQ
queue is gone; this is the plansvc.Queue path that replaced it.

## The queue holds the slot before the start runs, and waits on it

- `plansvc.Queue.decide` marks an admitted owner `starting` and
  `held` (a slot) before any start runs. `Queue.Kick` then runs
  `Queue.start` in a `bgwork.Group` goroutine.
- `Queue.start` calls `Engines.StartOwner(id)` synchronously, with
  no deadline and no panic recovery. `bgwork.Group.Go` adds no
  recovery either. On return it deletes `starting`, and deletes
  `held` only when `StartOwner` returned an error. A hang returns
  never, so `starting` and `held` stay set forever: `decide` skips
  the id (it is `starting`), the agents.max / plans.running count
  stays charged, and only a dund restart clears it. A panic in
  `StartOwner` likewise skips the cleanup.
- `Queue.Starting(id)` is `starting && held`. `session.summary`
  maps that (or queued) to `StateQueued` with no engine. So a
  starting owner does read as queued, but `proto.SessionSummary`
  carries no start phase and no since for the start: `LastActive`
  is the session's last activity, not when the start began.
  `Queue.HeldSince` holds the slot's since, but nothing surfaces
  it in a summary.

## `planHost.StartOwner` calls `session.start` synchronously

`planHost.StartOwner` (internal/dund/planslots.go) calls
`ses.start(ses.mayGate)` and only then, on success,
`flushQueued` / `answerNext`. There is no context or deadline
passed in, and `session.start` takes none. Its steps, in order:

1. `lockSettled()` (first): waits on `s.starting`'s channel if a
   previous start is under way. Unbounded.
2. `engineSlot`: a semaphore of `maxEngineStarts` (4). A start
   that finds all four taken waits on `s.starts` or `s.done`
   (dund closing) only. No timeout. Four slow or hung starts
   therefore block every later start, queue starts included,
   however healthy the later start would be.
3. `cfgWatch().seen(workspace)`: reads and parses the global and
   workspace config files. No timeout; a hung mount blocks here.
4. `spawnerGrant`: walks the spawner chain (`grantAt` /
   `spawnerGrantAt`, depth capped at 32), taking each session's
   `mu` and `actMu` in turn. Bounded by chain depth, but a
   contended lock is waited on without a deadline.
5. `os.Stat(workspace)`: no timeout; a hung mount blocks here.
6. `lockSettled()` (second), then `startArgs`: gate (`mayGate`),
   `blocked()`, spawn args. No `starting` mark is set until
   after this point.
7. `spawnEngine`, the only step that sets `s.starting` (a
   channel closed when the spawn returns or the engine attaches).
   - Stdio (`spawnStdio`): returns at `cmd.Start`. Bounded by
     the process start itself.
   - Link (`spawnLinked`): `connectNew` dials the engine socket
     until `linkDialWait`, then kills the process and errors.
     Bounded.
   - So `spawnEngine` itself is the least likely unbounded step.
     The unbounded waits are steps 1, 2, 3, 4, 5, and 6: a start
     can hang before `s.starting` is ever set, and a stop cannot
     see it there (below).

`session.start` also has no cancellation flag: nothing in it
checks whether a stop was asked for while it runs. `attach`
resets `stopping` and `personStopped` to false.

## What stop/cancel already reaches

All three stop paths funnel into `lockSettled` then
`stopEngine`:

- `Service.StopEngine` (agent stop): `lockSettled`, sets
  `personStopped`, then `Stop` -> `ses.stop()` -> `stopEngine`.
- `planHost.StopOwner` (queue yield): `ses.stopEngine(paused)`.
- Stop all: `markStopped` (sets paused `PausedStopped`, via
  `lockSettled`) then `stopMarked` -> `c.stop()`.

What that reaches depends on which step the start is in:

- **Before `s.starting` is set** (steps 1-6: `engineSlot`,
  config read, grant walk, stat): `lockSettled` returns at once
  (nothing to wait for), `stopEngine` sees `eng == nil` and
  returns. The stop does not cancel the start. The start goes
  on and spawns. `StopEngine` sets only `personStopped`, which
  `attach` clears and `startArgs` never checks, so a plain
  agent stop in this window is lost. Stop all is the exception:
  `PausedStopped` makes `mayGate` return `errNoStart`, so a
  queue start (which uses `mayGate`) refuses at `startArgs`.
  A direct `ensureRunning` / `start(nil)` has no gate and does
  not refuse.
- **During `spawnEngine`** (step 7): `lockSettled` waits on
  `s.starting`, then `stopEngine` stops the engine the start
  just attached. This is proven by
  `TestStart_TheStopDuringTheSpawnStopsItsEngine` and
  `TestStart_StopAllDuringTheSpawnStopsItsEngine`. But the wait
  is unbounded: if `spawnEngine` itself hangs, the stop hangs
  in `lockSettled` with it. Nothing kills the half-spawned
  process from the stop side.
- **After attach**: the normal stop, bounded by `stopGrace`
  kill and output-close waits in `stopEngine`.

Also: a second `start` during a spawn waits in `lockSettled`
and then sees `running` (proven by
`TestStart_ASecondStartWaitsForTheFirst`). That dedup is what
any deadline design must preserve for a start that finishes
after its deadline: it must not re-take a released slot.

## Answer for the dev design

- Do not put the deadline only around `spawnEngine`: the hang
  can be in `engineSlot` (the 4-wide semaphore, only exit is
  dund closing) or in the pre-spawn reads, before `s.starting`
  exists. The deadline belongs around the whole
  `Queue.start` -> `StartOwner` -> `session.start` call, and
  the release of `starting` + `held` must be exactly once,
  with a late-finishing start unable to re-take the slot.
- Cancellation needs a flag or context set before step 2, not
  only `lockSettled` after step 7: a stop in steps 1-6 today
  returns successfully and the engine spawns anyway. `mayGate`
  already gives queue starts a refusal point at `startArgs`;
  a plain stop needs the same effect there (or a check after
  each unbounded wait), or it must wait and then stop the
  engine, as it does during the spawn.
- Visibility: `StateQueued` already covers a starting owner,
  but there is no phase or since. Surfacing `starting` and the
  slot's since in the summary is new work, not a verification
  of existing behaviour.
- Panic: `Queue.start` and `bgwork.Group.Go` have no recovery.
  A panic in `StartOwner` skips the `starting`/`held` cleanup
  the same way a hang does.

## Tests already in place (patterns for the fix)

- `internal/plansvc/owners_test.go`: `blockingStartHost` holds
  `StartOwner` until released; `TestQueue_StartingHeldUntilStartReturns`
  proves held+starting until return.
- `internal/dund/startlock_test.go`: `holdSpawner` holds the
  spawn; proves a stop during the spawn stops its engine, and
  that a slow spawn holds no session lock.
- `internal/dund/briefchild_test.go`: `startingStub` holds
  `StartOwner` for a row read while starting.
