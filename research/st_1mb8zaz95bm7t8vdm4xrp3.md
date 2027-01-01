# Predecessor check: (a) diff vs (b) need-gated reschedule

Verdict: partially covered. (b) is not already-done and not open
as written. Restate (b) to the bounded-reschedule residual only,
keeping its requires edge on (a). Dispatch only after (a) lands
and the approval hold clears. No code changed by this check.

Source checked: (a) branch `aw4/st_1mb84h7m7epcaa768mbgaa@a4f5699c8c117e8ec06b14e2f573176ee3c4db2a`,
not base main. Base `main@696ee2e6a` has the ticker
`watchBridges` and the same `watchLook` re-probe predicate, but
no `bridgewatch.go`, no `bridgeRetryNeeded`, no reschedule
decision. (a)'s delta is the fsnotify loop plus that decision.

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
   Same predicate, `r.script && (dun || !r.OK())` where `dun`
   is `runsDun()`. Gap, not absence: wrapper tests
   (`TestBridgesWrapperMovesOnce`, `TestBridgesWrapperRunsANewerBuildThanDetected`)
   call `watchLook()` by hand with `watchEvery(time.Hour)`;
   no test isolates the reschedule loop firing for a script
   row. The loop predicate itself is present.

3. Sessions still Older>0 — covered.
   `bridgeRetryNeeded` second loop: for each agent,
   `installOf(a.Name)` then `a.bridges(in)`; true when
   `st != nil && st.Older > 0`.

4. Bounded reschedule — absent (opposite stated).
   `bridgewatch.go` header: "No attempt cap: a transient row
   strands only if the loop stops." `decide()` re-arms
   `bridgeRetryDelay()` (Detector.WatchEvery, else
   `noWatchLook`) with no counter, cap, or give-up anywhere
   in the file. (b) is titled "a bounded reschedule".
   This is the residual gap.

5. `TestBridgesWatcherAfterABusyProbe` waits on an event
   with a testwait deadline — covered.
   `internal/acpgw/bridges_test.go`: `watchEvery(20 *
   time.Millisecond)`, `busy.set(2 * (busyTries + 1))`,
   then `d.until("the move", isMethod(noteSessionRestored))`.
   `d.until` (`internal/acpgw/gw_test.go`) reads via
   `d.next()`, which does
   `d.ws.SetReadDeadline(testwait.Deadline(d.t))`. No
   `time.Sleep`. It proves rescheduling through
   WatchEvery; it does not prove a bound.

## Holds

- (a) is blocked, not landed. Its room records (seq 9393031):
  "the close gate invalidates that evidence when main
  advances (1 commit behind main@e0e8c70a0). The blocker is
  already filed as aw4 issue i_1mb8nc26ze38mdv9k8fwqg
  (root i_1mb5zn5n1c301k670ptrnd, untriaged)." Root issue
  title: "Close gate invalidates hand-off evidence on any
  behind-count advance, even unrelated base changes".
  Issue status was not re-read by id (issue search matches
  title/body text); the untriaged statement above is the
  latest room evidence seen.
- (b) is feasible and approval-held. Its room records
  (seq 9341357): "F314-reminder: approval-pending:
  Watcher loop need-gates a bounded reschedule for
  transient and dun-script rows and for sessions still
  Older>0 is held until its plan is approved. A dev
  session cannot advance it — approve the plan to release
  the work."

## Disposition

Partially covered. Restate (b) to the residual only: add a
bound to the reschedule in `bridgewatch.go` (attempt cap
and what happens at the cap), keeping the requires edge
on (a). Do not close (b) as already-done: the bound is
absent and (a) has not landed. Do not dispatch (b) until
(a) lands and the F314 approval hold clears.
