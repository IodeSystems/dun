# Predecessor check: (a) diff vs (b) need-gated reschedule

Verdict: fully covered in (a)'s unlanded diff. (b) is not
already-done yet, because (a) has not landed, and it is not
open as a residual. Do not dispatch a dev session at (b) and
do not restate it. Close (b) as already-done only once (a)
lands, citing this check. Keep (b)'s requires edge on (a)
and the approval hold on (b) until then. No code changed
by this check.

Source checked: (a) branch
`aw4/st_1mb84h7m7epcaa768mbgaa@a4f5699c8c117e8ec06b14e2f573176ee3c4db2a`,
not base main. Base main has the ticker `watchBridges` and
the same `watchLook` re-probe predicate, but no
`bridgewatch.go`, no `bridgeRetryNeeded`, no reschedule
decision. (a)'s delta is the fsnotify loop plus that
decision.

Spec: `sp_1mb847vhwakn6jtz0fgfph` (BW). Claimants: (a)
`st_1mb84h7m7epcaa768mbgaa` (blocked), (b)
`st_1mb84hj741krqshzwy5c0a` (feasible).

## Clause by clause

1. Transient rows — covered.
   `internal/acpgw/bridgewatch.go` `bridgeRetryNeeded`:
   `s.rowsTo(func(r Detected) bool { return r.transient ||
   (r.script && (dun || !r.OK())) })`. `decide()` in
   `watchBridges` sets the next tick from
   `bridgeRetryDelay()` when it is true. `watchLook`
   (`internal/acpgw/bridges.go`) re-probes via
   `RefreshAgents(ctx, LookBackground)`. Tests:
   `TestAgentsDoNotWaitOnATransientReprobe`,
   `TestBridgesWatcherAfterABusyProbe`.

2. Dun-script rows — covered.
   Same predicate, `r.script && (dun || !r.OK())` where
   `dun` is `runsDun()`. Scheduling lives only in the
   watcher loop: `decide()` arms the tick from
   `bridgeRetryNeeded()`. The manual-`watchLook` wrapper
   tests keep their shape: `TestBridgesWrapperMovesOnce`
   and `TestBridgesWrapperRunsANewerBuildThanDetected`
   use `watchEvery(time.Hour)` with the comment
   `testlint:timer no tick: the test runs the watcher's
   look itself`, then call `watchLook()` by hand. No
   isolated script-row reschedule test is specified, and
   none is a gap.

3. Sessions still Older>0 — covered.
   `bridgeRetryNeeded` second loop: for each agent,
   `installOf(a.Name)` then `a.bridges(in)`; true when
   `st != nil && st.Older > 0`.

4. Bounded reschedule — covered.
   Bounded means need-gated and self-terminating, not an
   attempt cap. Parent plan `p_1mb82v0xp8a7w0xr1av7nd`
   defines (b) as exactly one more `watchLook`,
   single-flight cap-1, self-terminating, and explicitly
   "no attempt cap (a cap would strand a transient row
   forever)". (a) implements exactly that: `decide()`
   re-arms one `bridgeRetryDelay()` tick (Detector
   `WatchEvery`, else `noWatchLook`) only while
   `bridgeRetryNeeded()` is true and `clearTick()`s when
   it is false; the wake channel is `make(chan struct{},
   1)`; `drainRelevant()` yields at most one more look
   for a change landed during a look. The header states
   it directly: "No attempt cap: a transient row strands
   only if the loop stops." There is no attempt counter
   or give-up in the file, and adding a cap would
   contradict the spec. No residual here.

5. `TestBridgesWatcherAfterABusyProbe` waits on an event
   with a testwait deadline — covered.
   `internal/acpgw/bridges_test.go`: `watchEvery(20 *
   time.Millisecond)`, `busy.set(2 * (busyTries + 1))`,
   then `d.until("the move", isMethod(noteSessionRestored))`.
   `d.until` (`internal/acpgw/gw_test.go`) reads via
   `d.next()`, which does
   `d.ws.SetReadDeadline(testwait.Deadline(d.t))`. No
   `time.Sleep`. It proves rescheduling through
   `WatchEvery` after repeated busy probes.

## Holds

- (a) is blocked, not landed. Its room message at
  seq 9393031 states, verbatim in part: "the close gate
  invalidates that evidence when main advances (1 commit
  behind main@e0e8c70a0). The blocker is already filed
  as aw4 issue i_1mb8nc26ze38mdv9k8fwqg (root
  i_1mb5zn5n1c301k670ptrnd, untriaged)." The
  "untriaged" claim in that message is superseded by
  re-reading both issues by id. `channel.read` on
  `i_1mb8nc26ze38mdv9k8fwqg` shows state `bug` and a
  trail entry at seq 9392872: "bug open->bug". A search
  for its title likewise lists it as `bug`. The same
  read on root `i_1mb5zn5n1c301k670ptrnd` shows state
  `bug` and a trail entry at seq 9136811: "bug open->bug".
  Both blockers are triaged bugs, not untriaged.
- (b) is feasible and approval-held. Its room message at
  seq 9341357 states, verbatim: "F314-reminder:
  approval-pending: Watcher loop need-gates a bounded
  reschedule for transient and dun-script rows and for
  sessions still Older>0 is held until its plan is
  approved. A dev session cannot advance it — approve
  the plan to release the work."

## Disposition

Fully covered in (a)'s unlanded diff: transient rows,
dun-script rows, sessions still Older>0, the
single-flight self-terminating need-gated reschedule,
and `TestBridgesWatcherAfterABusyProbe` via
`d.until` -> `next` -> `testwait.Deadline`. Close (b)
as already-done only once (a) lands. Do not dispatch
(b), do not restate it to an attempt cap, and keep its
requires edge on (a) and the approval hold until (a)
lands. The open question of what happens at a cap is
moot: no cap exists by design.
