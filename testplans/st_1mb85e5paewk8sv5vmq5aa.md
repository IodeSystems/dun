# Test plan: st_1mb85e5paewk8sv5vmq5aa

Attribution (this run): no failure in 270 diagnostic iterations
(70 in a first pass, 100 in a second with the pre-gate scan, 100 in
the final pass, which also asserts HeldSince stamp order); no
pre-gate turnover in the 200 iterations the pre-gate scan covered.
Decide order (a) is disproven: Wait stamps are taken under s.mu in
spawn order, decide sorts by stamp then by id, and ids sort in spawn
order (harness.NewSessionID: same-second ids take "-2", "-3", ...),
and the kept test asserts HeldSince stamps are in spawn order at poll
return. A pre-gate yield (b) is disproven: a yield needs Idle, Idle
needs UserPending false and nothing queued or flushing, and
UserPending is set when the kickoff is written to the gated engine's
pipe and cleared only by a turn, which a gated engine cannot begin;
the kept test scans every pre-gate HeldSince / spawnArgs sample for
a fourth id and found none. The remaining layer that can produce the
reported symptom is the poll's observation (c): it runs only after
all 16 spawns, so any turnover during the spawn loop is seen as
"first three" wrong. With the gate in place that turnover has no
pre-gate source in the current code; step 2 should therefore make the
test assert on the queue's held set at poll return (not on spawnArgs
count) rather than change plansvc admission, and re-probe under load
70-110 if a failure is ever captured.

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
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=50 -v > /tmp/diag-load.log 2>&1; rc=$?
kill $(cat /tmp/diag-hogs.pid) 2>/dev/null || true
echo "rc=$rc"; grep -c '^--- PASS' /tmp/diag-load.log || true; grep -n 'pollReturn=\|--- FAIL' /tmp/diag-load.log | head -10; exit $rc
```

With GOMAXPROCS=1 under the same hogs: goroutine scheduling is serialized, so a
start goroutine can lag its decide while the spawn loop and the poll run.
30 iterations; any failure prints the timestamped trace.

```sh inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-hogs3.pid; done
GOMAXPROCS=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=30 -v > /tmp/diag-g1.log 2>&1; rc=$?
kill $(cat /tmp/diag-hogs3.pid) 2>/dev/null || true
echo "rc=$rc"; grep -c '^--- PASS' /tmp/diag-g1.log || true; grep -n 'pollReturn=\|pre-gate turnover\|--- FAIL' /tmp/diag-g1.log | head -10; exit $rc
```
