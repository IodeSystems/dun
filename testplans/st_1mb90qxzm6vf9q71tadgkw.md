# Test plan: st_1mb90qxzm6vf9q71tadgkw

Timing probe: three runs of the original test, to size high-count runs.

```sh inputs=internal/dund/planslots_test.go
set -o pipefail
time GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnce$' -count=3 -v 2>&1 | tail -20
```

Baseline: the diag test passes on clean runs and reports the answer-to-1.8 window.

```sh inputs=internal/dund/planslots_budgetonce_diag_test.go,internal/dund/planslots.go,internal/dund/briefchild.go,internal/dund/pull.go
set -o pipefail
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnceDiag$' -count=3 -v 2>&1 | grep -E 'diag-window|PASS|FAIL|ok ' 
```

Timing without the second half: does the flake window alone run fast?

```sh inputs=internal/dund/planslots_budgetonce_diag_test.go
set -o pipefail
time GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnceDiag$' -count=3 -v 2>&1 | grep -E 'diag-window|--- PASS|--- FAIL|ok '
```

Under eight busy-loop hogs, batches of twenty, stop at the first second-ask capture and keep its timestamped trace; at most two hundred loaded iterations. A capture fails the block, as in the sixteen-owner diag.

```sh produces=diag-capture.log,diag-fail.txt inputs=internal/dund/planslots_budgetonce_diag_test.go,internal/dund/planslots.go,internal/dund/briefchild.go,internal/dund/pull.go,internal/dund/planslots_test.go,internal/dund/fake_test.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-budget-hogs.pid; done
rm -f internal/dund/diag-budget-trace.log
rc=0; failed=""
for b in $(seq 1 10); do
  GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnceDiag$' -count=20 > /tmp/diag-budget-load-$b.log 2>&1 || { rc=1; failed=$b; cp /tmp/diag-budget-load-$b.log "$OUT/diag-capture.log"; if [ -f internal/dund/diag-budget-trace.log ]; then cp internal/dund/diag-budget-trace.log "$OUT/diag-fail.txt"; else printf 'no diag-budget-trace.log; see diag-capture.log\n' > "$OUT/diag-fail.txt"; fi; break; }
done
if [ -z "$failed" ]; then cp /tmp/diag-budget-load-10.log "$OUT/diag-capture.log"; printf 'not captured in 200 loaded iterations\n' > "$OUT/diag-fail.txt"; echo "not captured in 200 loaded iterations"; fi
kill $(cat /tmp/diag-budget-hogs.pid) 2>/dev/null || true
echo "rc=$rc failed_batch=$failed"; exit $rc
```

With GOMAXPROCS=1 under the same hogs: goroutine scheduling is serialized, so a pullAnswerAll pass can lag its enqueue while the answer runs. At most two hundred iterations. A capture fails the block.

```sh produces=diag-capture-g1.log,diag-fail-g1.txt inputs=internal/dund/planslots_budgetonce_diag_test.go,internal/dund/planslots.go,internal/dund/briefchild.go,internal/dund/pull.go,internal/dund/planslots_test.go,internal/dund/fake_test.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-budget-hogs-g1.pid; done
rm -f internal/dund/diag-budget-trace.log
rc=0; failed=""
for b in $(seq 1 10); do
  GOMAXPROCS=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnceDiag$' -count=20 > /tmp/diag-budget-g1-$b.log 2>&1 || { rc=1; failed=$b; cp /tmp/diag-budget-g1-$b.log "$OUT/diag-capture-g1.log"; if [ -f internal/dund/diag-budget-trace.log ]; then cp internal/dund/diag-budget-trace.log "$OUT/diag-fail-g1.txt"; else printf 'no diag-budget-trace.log; see diag-capture-g1.log\n' > "$OUT/diag-fail-g1.txt"; fi; break; }
done
if [ -z "$failed" ]; then cp /tmp/diag-budget-g1-10.log "$OUT/diag-capture-g1.log"; printf 'not captured in 200 GOMAXPROCS=1 loaded iterations\n' > "$OUT/diag-fail-g1.txt"; echo "not captured in 200 GOMAXPROCS=1 loaded iterations"; fi
kill $(cat /tmp/diag-budget-hogs-g1.pid) 2>/dev/null || true
echo "rc=$rc failed_batch=$failed"; exit $rc
```

GOMAXPROCS=1 under eight hogs, five batches of twenty (100 iterations): goroutine scheduling is serialized, so a pullAnswerAll pass can lag its enqueue while the answer runs. A capture fails the block and keeps its timestamped trace.

```sh produces=diag-capture-g1a.log,diag-fail-g1a.txt inputs=internal/dund/planslots_budgetonce_diag_test.go,internal/dund/planslots.go,internal/dund/briefchild.go,internal/dund/pull.go,internal/dund/planslots_test.go,internal/dund/fake_test.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-budget-hogs-g1a.pid; done
rm -f internal/dund/diag-budget-trace.log
rc=0; failed=""
for b in $(seq 1 5); do
  GOMAXPROCS=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnceDiag$' -count=20 > /tmp/diag-budget-g1a-$b.log 2>&1 || { rc=1; failed=$b; cp /tmp/diag-budget-g1a-$b.log "$OUT/diag-capture-g1a.log"; if [ -f internal/dund/diag-budget-trace.log ]; then cp internal/dund/diag-budget-trace.log "$OUT/diag-fail-g1a.txt"; else printf 'no diag-budget-trace.log; see diag-capture-g1a.log\n' > "$OUT/diag-fail-g1a.txt"; fi; break; }
done
if [ -z "$failed" ]; then cp /tmp/diag-budget-g1a-5.log "$OUT/diag-capture-g1a.log"; printf 'not captured in 100 GOMAXPROCS=1 loaded iterations\n' > "$OUT/diag-fail-g1a.txt"; echo "not captured in 100 GOMAXPROCS=1 loaded iterations"; fi
kill $(cat /tmp/diag-budget-hogs-g1a.pid) 2>/dev/null || true
echo "rc=$rc failed_batch=$failed"; exit $rc
```

Second GOMAXPROCS=1 run under eight hogs, five batches of twenty (100 more iterations, 200 total with block 6). A capture fails the block and keeps its timestamped trace.

```sh produces=diag-capture-g1b.log,diag-fail-g1b.txt inputs=internal/dund/planslots_budgetonce_diag_test.go,internal/dund/planslots.go,internal/dund/briefchild.go,internal/dund/pull.go,internal/dund/planslots_test.go,internal/dund/fake_test.go
for i in 1 2 3 4 5 6 7 8; do (while true; do :; done) & echo $! >> /tmp/diag-budget-hogs-g1b.pid; done
rm -f internal/dund/diag-budget-trace.log
rc=0; failed=""
for b in $(seq 1 5); do
  GOMAXPROCS=1 GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetOnceDiag$' -count=20 > /tmp/diag-budget-g1b-$b.log 2>&1 || { rc=1; failed=$b; cp /tmp/diag-budget-g1b-$b.log "$OUT/diag-capture-g1b.log"; if [ -f internal/dund/diag-budget-trace.log ]; then cp internal/dund/diag-budget-trace.log "$OUT/diag-fail-g1b.txt"; else printf 'no diag-budget-trace.log; see diag-capture-g1b.log\n' > "$OUT/diag-fail-g1b.txt"; fi; break; }
done
if [ -z "$failed" ]; then cp /tmp/diag-budget-g1b-5.log "$OUT/diag-capture-g1b.log"; printf 'not captured in 100 GOMAXPROCS=1 loaded iterations\n' > "$OUT/diag-fail-g1b.txt"; echo "not captured in 100 GOMAXPROCS=1 loaded iterations"; fi
kill $(cat /tmp/diag-budget-hogs-g1b.pid) 2>/dev/null || true
echo "rc=$rc failed_batch=$failed"; exit $rc
```

Deterministic staging: budgetTrip called in the post-answer state still puts a budget ask (the unchecked site).

```sh inputs=internal/dund/planslots_budgetonce_diag_test.go,internal/dund/planslots.go
set -o pipefail
GOWORK=off go test ./internal/dund/ -run '^TestPlanSlots_BudgetTripAsksAfterAnAnswer$' -count=3 -v 2>&1 | grep -E '^--- |^ok |FAIL'
```

## Result (attribution)

No second ask was captured by rerun: 200 loaded iterations and 400
GOMAXPROCS=1 loaded iterations (blocks 4-7) were clean, every one
reporting `released_between_answer_and_1.8_noteSpend=0
released_after_answer=0`. The attribution is therefore by exclusion
plus a deterministic staging of the one unchecked site, not by a
captured second ask.

- Duplicate trip source (candidate 3): excluded. One Spend event is
  one `track` -> one `noteSpend` -> either a trip (return) or a
  `budgetCheckUp`, never both. `Budget.Over` sets `Paused` atomically
  with returning true, so a second `Note` for the same spend returns
  false; `budgetCheckUp` guards on `!tripping` and `Over` (Paused and
  Once). `Asks.Put` replaces an open ask on the same session and step.
- Slot given back (candidate 2): excluded for this test. The fake
  engines do not pull (`fakeSpawner.pull` false; `pullReady` drops
  `pull` when the Ready lacks CapPull), so `answerNext` never runs;
  `planHeld(false)` fires only from `exited` on stopping, closing or
  gave-up (session.go), none of which occurs between the answer and
  the spend 1.8 (the engine is alive: `waitRecord` sees the spend).
  The hooks recorded zero `Released()` calls in 600 iterations.
- Stale trip (candidate 1): the only unchecked site. `budgetTrip`
  snapshots `ses.spend` under `actMu`, clears `tripping`, reads the
  goal from disk, then puts the ask with no re-check of `Paused` or
  `Once`. Block 8 stages the post-answer state (`Paused=""`,
  `Once=true`, as `budgetAnswer` leaves it) and calls `budgetTrip`
  directly: it still puts a budget ask (raw store `svc.asks.All()`;
  `PlanList` would prune it, `plansvc.StillOpen` requiring
  `Paused == PausedBudget`). A trip enqueued before the answer and
  scheduled after it therefore re-asks.

Fix (dev subtask, production code only): in `budgetTrip`, re-take
`actMu` and return without asking when `Paused != PausedBudget` or
`Once` is set; the enqueue guards stay as they are. Invert block 8's
staging test into the regression test: in the post-answer state
`budgetTrip` puts no ask. Keep the original test's second half
(`ses.stop()`, next spend asks again) unchanged.

Spec row wording for F-RECDIAG (no row exists yet; the dev subtask
satisfies the D1 full-suite spec until filed): "A budget trip
enqueued before a 'Keep going this once' answer and run after it
asks no second time; the next spend after the slot is given back
asks again."

Instrumentation note: `budgetTrace` (planslots.go) and the
`budgetTrace` calls in `noteSpend`, `budgetTrip`, `budgetAnswer`,
`budgetCheckUp`, `planHeld` and `answerNext` are recording-only
(nil in production, append-only under no lock beyond their own).
The dev fix may keep them for the inverted regression test or
remove them with it; no behaviour depends on them.
