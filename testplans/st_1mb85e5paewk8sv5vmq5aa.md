# Test plan: st_1mb85e5paewk8sv5vmq5aa

Baseline reproduction: run the named test 20 times on clean base. Expect most pass; capture any `started first:` failure verbatim.

```sh
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersRunThreeAtOnce$' -count=20 -v > /tmp/sixteen-count20.log 2>&1; rc=$?; grep -c '^--- PASS' /tmp/sixteen-count20.log || true; grep -n 'started first:' /tmp/sixteen-count20.log || true; cat /tmp/sixteen-count20.log; exit $rc
```

Diagnostic under GOMAXPROCS=1: mirror test, snapshot HeldSince at poll success and after spawns, 10 iterations. Look for held != first three while started set differs.

```sh
GOWORK=off go test ./internal/dund/ -run '^TestDiagSixteenHeldVsSpawned$' -count=1 -v > /tmp/diag-g1.log 2>&1; rc=$?; grep -n 'iter [0-9]* ok=' /tmp/diag-g1.log | head -20; grep -n 'mismatch' /tmp/diag-g1.log | head -5; exit $rc
```

With DIAG instrumentation, run named test -count=20 under 6 busy-loop hogs. Count yield/batch-stamp/barred-drop events and any failure.

```sh
for i in 1 2 3 4 5 6; do (while true; do :; done) & echo $! >> /tmp/hogs.pid; done
DUN_DIAG=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_SixteenOwnersRunThreeAtOnce$' -count=20 -v > /tmp/diag-load.log 2>&1; rc=$?
kill $(cat /tmp/hogs.pid) 2>/dev/null || true
echo "rc=$rc"; grep -c '^--- PASS' /tmp/diag-load.log; grep -n 'started first:' /tmp/diag-load.log | head -5; grep -c 'DIAG decide yield' /tmp/diag-load.log; grep -c 'DIAG decide batch-stamp' /tmp/diag-load.log; grep -c 'DIAG decide barred-drop' /tmp/diag-load.log; grep -n 'DIAG decide yield\|DIAG decide barred-drop' /tmp/diag-load.log | head -20; exit $rc
```

DIAG + per-spawn HeldSince sampling under 6 hogs, 10 diag iterations. Any after-spawn deviation shows held turnover before the poll.

```sh
for i in 1 2 3 4 5 6; do (while true; do :; done) & echo $! >> /tmp/hogs2.pid; done
DUN_DIAG=1 GOWORK=off go test ./internal/dund/ -run '^TestDiagSixteenHeldVsSpawned$' -count=1 -v > /tmp/diag2.log 2>&1; rc=$?
kill $(cat /tmp/hogs2.pid) 2>/dev/null || true
echo "rc=$rc"; grep -n 'after spawn' /tmp/diag2.log | head -20; grep -n 'mismatch' /tmp/diag2.log | head -5; grep -c 'DIAG decide batch-stamp' /tmp/diag2.log; grep -c 'DIAG decide barred-drop' /tmp/diag2.log; exit $rc
```
