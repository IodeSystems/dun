# Test plan: st_1mb85e5paewk8sv5vmq5aa

Attribution, replayed onto main@1c6ebcf8a. Under 8 hogs the diag
test failed once in 200 (block 2), and the failure was post-gate
only: in that iteration the poll, HeldSince and pre-gate checks
all passed, and the failure was `owner engines at once: 4`
(planslots_diag_test.go:183) with owner -28 started twice. So
pre-gate admission (a) and a held drop before the poll (b) did
not fire in 200 loaded iterations; the live defect is the
post-gate turnover admitting a fourth engine while three are
still live. What is proven in plansvc isolation, where the
defect is deterministic, is the order loss on a held drop:

- (a) Decide order among Wait-stamped waiters is spawn order:
  spawnOwner calls Wait under s.mu, and decide marks held before it
  launches a start goroutine, so the first HeldSince set is the
  admission set. But decide's batch stamp for unstamped waiters
  shared one `now` and fell back to the id, which sorts out of
  spawn order past "-9" ("-10" < "-2"). Fixed with distinct
  seq stamps (TestQueue_DecideStampsUnstampedWaitersDistinctly).
- (b) A held slot that goes back loses its place: admission deletes
  the wait stamp, and both drop paths re-stamped the owner behind
  every waiter stamped since. q.start on a start error, and
  Held(id, false) when its engine goes (a yield's stop, a plain
  exit). Both now restore the held stamp. Proven by
  TestQueue_FailedStartKeepsItsPlace and
  TestQueue_HeldFalseKeepsItsPlace (the latter verified this
  session: fails without the Held restore, passes with it).
  A pre-gate yield is disproven: before flushQueued the queued
  kickoff keeps Queued > 0, and the first User write sets
  UserPending before the write, so Idle is false while gated.
- (c) The poll cannot create the reported set: spawnArgs order is
  start-goroutine order, but the poll checks a set of at least
  three, and decide admits only while len(held) < cap. More than
  three spawnArgs at poll return reports a held drop already
  admitted, not a poll artifact.

Open: the post-gate fourth engine. The diag trace shows a
restart of an already-started owner (-28 twice) beside the
most=4 check, but does not by itself name the path that admitted
it while three engines were live (Person past the cap, a
Held(true) from a non-queue start, or a yield whose stop had not
landed). Step 2 must isolate that path, not the pre-gate order.

Timestamped diagnostic (kept test `TestPlanSlots_SixteenOwnersTimestampedDiag`,
internal/dund/planslots_diag_test.go): mirrors the flaky test, sampling the
queue's HeldSince set and spawnArgs on a 200us ticker, and recording every
spawn return, the poll return, and the gate close on one monotonic clock.
A held loss of a first-three id before the poll return (gate still closed)
is a yield or start-failure drop before observation; a first HeldSince
appearance out of spawn order is decide order. On mismatch it fails with
the whole timestamped trace. Baseline: 20 iterations, no load.

```sh inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=20 -v > /tmp/diag-baseline.log 2>&1; rc=$?; grep -c '^--- PASS' /tmp/diag-baseline.log || true; grep -n 'pollReturn=' /tmp/diag-baseline.log | head -5; exit $rc
```

Under load (8 busy-loop hogs): 50 iterations. Any failure prints the
timestamped trace; a pass here bounds the flake rate on this box and the
trace format is proven by the kept test.

```sh inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-hogs.pid; done
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=200 -v > /tmp/diag-load.log 2>&1; rc=$?
kill $(cat /tmp/diag-hogs.pid) 2>/dev/null || true
echo "rc=$rc"; grep -c '^--- PASS' /tmp/diag-load.log || true; grep -n 'pollReturn=\|--- FAIL' /tmp/diag-load.log | head -10; cp /tmp/diag-load.log diag-capture.log; awk '{buf[NR%161]=$0; if (/--- FAIL/) {for (i=NR-160;i<NR;i++) print buf[i%161]; exit}}' /tmp/diag-load.log > diag-fail.txt; exit $rc
```

With GOMAXPROCS=1 under the same hogs: goroutine scheduling is serialized, so a
start goroutine can lag its decide while the spawn loop and the poll run.
30 iterations; any failure prints the timestamped trace.

```sh inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-hogs3.pid; done
GOMAXPROCS=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=200 -v > /tmp/diag-g1.log 2>&1; rc=$?
kill $(cat /tmp/diag-hogs3.pid) 2>/dev/null || true
echo "rc=$rc"; grep -c '^--- PASS' /tmp/diag-g1.log || true; grep -n 'pollReturn=\|pre-gate turnover\|--- FAIL' /tmp/diag-g1.log | head -10; awk '{buf[NR%161]=$0; if (/--- FAIL/) {for (i=NR-160;i<NR;i++) print buf[i%161]; exit}}' /tmp/diag-g1.log > diag-fail-g1.txt; exit $rc
```

Original flaky test, -count=20 on the replayed branch: counts passes and lists every failure line (line 134 set mismatch vs line 145 most>3).

```sh produces=sixteen-20.log inputs=internal/dund/planslots_test.go
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersRunThreeAtOnce$' -count=20 -v > /tmp/sixteen-20.log 2>&1; rc=$?; grep -c '^--- PASS' /tmp/sixteen-20.log || true; grep -n 'planslots_test.go:' /tmp/sixteen-20.log | head -20; cp /tmp/sixteen-20.log "$OUT/sixteen-20.log"; exit $rc
```
