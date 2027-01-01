# Test plan: st_1mb85e5paewk8sv5vmq5aa

Capture-only, on base code (queue.go and owners_test.go restored to
main; the only test file is internal/dund/planslots_diag_test.go).
The diag test discriminates on spawn rank, never string order
("-10" < "-2"), and on strict stamp order (equal stamps fall back
to the id in decide):

- (a) first full held set is not the first three spawned, or its
  stamps are not strictly increasing in spawn rank;
- (b) after that first full set, a pre-gate sample changes the held
  set (a first-three id lost, a fourth admitted) or spawns an id
  twice, while the gate is closed;
- (c) held set and stamps are right at poll return, but the poll's
  spawnArgs list is not exactly the first three.

A fourth engine first seen after the gate closes is reported as
post-gate, not as (a), (b) or (c). If no failure captures within
200 loaded iterations the result is 'not captured': no attribution
by elimination.

## Result (this capture)

Under 8 hogs the diag test failed in batch 17 (iterations 161-170).
Every pre-gate check passed in that iteration: first full held set
was the first three spawned, stamps strictly increasing in spawn
rank, no held-set change or duplicate spawn before the gate closed,
and the poll's held set and start list were the first three. The
failure was post-gate only:

    planslots_diag_test.go:245: post-gate: owner engines at once: 4, want at most 3 (held was the first three at poll, no pre-gate deviation); spawned=["20270101-061128-13" "20270101-061128-14" "20270101-061128-15" "20270101-061128-17" "20270101-061128-16" "20270101-061128-18" "20270101-061128-16" "20270101-061128-19" "20270101-061128-20" "20270101-061128-21" "20270101-061128-22" "20270101-061128-23" "20270101-061128-25" "20270101-061128-24" "20270101-061128-26" "20270101-061128-28" "20270101-061128-27"]

Verdict: not (a) decide order, not (b) pre-gate held drop/yield,
not (c) poll observation. The captured defect is a post-gate
duplicate start: "-16" appears twice in spawned, so four engines
were live at once although admission held exactly three. The
GOMAXPROCS=1 loaded run did not capture in 200 iterations. Step 2
must isolate the post-gate double-start path, not the pre-gate
order.

```sh inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=20 -v > /tmp/diag-baseline.log 2>&1; rc=$?; grep -c '^--- PASS' /tmp/diag-baseline.log || true; exit $rc
```

Eight busy-loop hogs, batches of 10, stop at the first failing
batch and keep its timestamped trace (diag-fail.txt) and log
(diag-capture.log). At most 200 iterations.

```sh produces=diag-capture.log inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-hogs.pid; done
rc=0; failed=""
for b in $(seq 1 20); do
  GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=10 > /tmp/diag-load-$b.log 2>&1 || { rc=1; failed=$b; cp /tmp/diag-load-$b.log "$OUT/diag-capture.log"; if [ -f internal/dund/diag-trace.log ]; then cp internal/dund/diag-trace.log "$OUT/diag-fail.txt"; fi; break; }
done
if [ -z "$failed" ]; then cp /tmp/diag-load-20.log "$OUT/diag-capture.log"; echo "not captured in 200 loaded iterations"; fi
kill $(cat /tmp/diag-hogs.pid) 2>/dev/null || true
echo "rc=$rc failed_batch=$failed"; exit $rc
```

With GOMAXPROCS=1 under the same hogs: goroutine scheduling is
serialized, so a start goroutine can lag its decide while the spawn
loop and the poll run. At most 200 iterations.

```sh produces=diag-capture-g1.log inputs=internal/dund/planslots_diag_test.go,internal/dund/planslots_test.go,internal/dund/fake_test.go,internal/plansvc/queue.go,internal/dund/planslots.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-hogs-g1.pid; done
rc=0; failed=""
for b in $(seq 1 20); do
  GOMAXPROCS=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersTimestampedDiag$' -count=10 > /tmp/diag-g1-$b.log 2>&1 || { rc=1; failed=$b; cp /tmp/diag-g1-$b.log "$OUT/diag-capture-g1.log"; if [ -f internal/dund/diag-trace.log ]; then cp internal/dund/diag-trace.log "$OUT/diag-fail-g1.txt"; fi; break; }
done
if [ -z "$failed" ]; then cp /tmp/diag-g1-20.log "$OUT/diag-capture-g1.log"; echo "not captured in 200 GOMAXPROCS=1 loaded iterations"; fi
kill $(cat /tmp/diag-hogs-g1.pid) 2>/dev/null || true
echo "rc=$rc failed_batch=$failed"; exit $rc
```
