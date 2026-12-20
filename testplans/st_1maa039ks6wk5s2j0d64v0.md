# Test plan: st_1maa039ks6wk5s2j0d64v0 — spike, both dund flakes attributed

Base tip for this run is recorded by block 1. A block exits 0 when the
go test run completes (a flake inside it is evidence, printed verbatim,
not a block failure); it exits 1 only when the run does not complete
(panic, timeout, missing final line). Instrumentation from the earlier
instrumented hunt is discarded; its findings are in the attribution
below.

## Attribution (from the instrumented hunt at b8908c02, then re-run here)

Sched (TestSchedDeliversToABusySession): NOT reproduced in 250
instrumented iterations (200 under 24 busy loops + 50 under -race, 0
failures, 0 races). The firing is the background goroutine, not the
test's fireDue(): of 400 takings, 200/200 loop (k=2) and 198/200
one-shot (k=1) takings came from trigger.Engine.Start.func1, only 2
from scheduler.fireDue. Ready correctly reported Busy 205 times for
k=2 (deferred) and Go 200 times; every k=2 taking had ready=0, and
because the test passed, every such taking was after the turn ended —
busy() was false (Ready=Go) at fire time in every observed taking, and
no Go-while-busy taking was ever observed. The code-visible window
that remains is trigger.Engine.Look checking Ready with the lock
released, then taking on the stale result under the lock (engine.go
Look); a bounded test wait alone would mask it, a re-check under the
lock would fix it. Mechanism (c) (test judging before the tick
settles) is not supported as the whole story: the deferred-read check
passes on a Busy deferral (At set, Iteration 0).

DeleteEmpty (TestDeleteEmpty_RemovesExactlyItsFiles): reproduced.
Verbatim failing assertion (deleteempty_test.go:70):
`removed [../../acp/dun-s1 s1.harness.json s1.jsonl s1.meta.json
s1.plan s1.timings.jsonl], want [s1.harness.json s1.jsonl
s1.meta.json s1.plan s1.timings.jsonl]`, with the log line
`deleted empty session s1 in <ws>/002 (removed ..., ../../acp/dun-s1)`.
Not a writer race: the extra entry is the global session directory
`$DUN_HOME/acp/dun-s1` (plansvc.SessionRoot, no DUN_ACP_DIR set by
newSvc), which harness.RemoveUnaskedSession unconditionally
Lstat+RemoveAlls by id only (emptysession.go, filepath.Dir(
planFileOf(file))). Ids restart at s1 in every newSvc, so a
dun-s1 dir left by an earlier Plan/Live test in the same -count pass
(or a previous process) is found and removed by this test's delete.
Single-test -count=20 never fails (no intervening test creates it);
DeleteEmpty|Plan|Live -count=3 fails on occurrence 3. Other
sessions' workspace files all survive; the test fails on the exact
removed-list check before those assertions. Not the spec row's
"writers still writing" paraphrase.

One whole-package -count=4 run also produced a third failure,
TestUpgradeRecordFailureAborts (upgradehold_test.go:177, resume
still waiting after a failed write): unattributed, outside this
spike's two tests, counted here so the run's failing set adds up.

Blocks 1-3 are the prescribed single-test runs; block 4 is the
whole-package -count=4 run (single-test runs stay green); block 5
is the minimal subset that reproduces DeleteEmpty.

Sched alone at -count=20: expect 20 RUN lines; FAIL count printed.

```sh produces=sched-count20.log
set +e
echo "base: $(git rev-parse HEAD) loadavg: $(cat /proc/loadavg) nproc=$(nproc) go: $(go version)"
go test ./internal/dund/ -run '^TestSchedDeliversToABusySession$' -count=20 -v > "$OUT/sched-count20.log" 2>&1
RC=$?
echo "go-test exit=$RC"
echo "RUN lines: $(grep -c '^=== RUN   TestSchedDeliversToABusySession$' "$OUT/sched-count20.log" || true) FAIL lines: $(grep -c '^--- FAIL' "$OUT/sched-count20.log" || true)"
grep -n -A4 -B1 '^--- FAIL' "$OUT/sched-count20.log" | head -40
tail -3 "$OUT/sched-count20.log"
[ "$(grep -c '^=== RUN   TestSchedDeliversToABusySession$' "$OUT/sched-count20.log" || true)" = "20" ] && grep -qE '^(ok|FAIL)[[:space:]]+github.com/iodesystems/dun/internal/dund' "$OUT/sched-count20.log"
```

Sched alone under -race at -count=20: expect 20 RUN lines, 0 races reported.

```sh produces=sched-race-count20.log
set +e
go test -race ./internal/dund/ -run '^TestSchedDeliversToABusySession$' -count=20 -v > "$OUT/sched-race-count20.log" 2>&1
RC=$?
echo "go-test exit=$RC"
echo "RUN lines: $(grep -c '^=== RUN   TestSchedDeliversToABusySession$' "$OUT/sched-race-count20.log" || true) FAIL lines: $(grep -c '^--- FAIL' "$OUT/sched-race-count20.log" || true) races: $(grep -c 'WARNING: DATA RACE' "$OUT/sched-race-count20.log" || true)"
grep -n -A4 -B1 '^--- FAIL' "$OUT/sched-race-count20.log" | head -40
tail -3 "$OUT/sched-race-count20.log"
[ "$(grep -c '^=== RUN   TestSchedDeliversToABusySession$' "$OUT/sched-race-count20.log" || true)" = "20" ] && grep -qE '^(ok|FAIL)[[:space:]]+github.com/iodesystems/dun/internal/dund' "$OUT/sched-race-count20.log"
```

DeleteEmpty alone at -count=20: expect 20 RUN lines; FAIL count printed.

```sh produces=deleteempty-count20.log
set +e
go test ./internal/dund/ -run '^TestDeleteEmpty_RemovesExactlyItsFiles$' -count=20 -v > "$OUT/deleteempty-count20.log" 2>&1
RC=$?
echo "go-test exit=$RC"
echo "RUN lines: $(grep -c '^=== RUN   TestDeleteEmpty_RemovesExactlyItsFiles$' "$OUT/deleteempty-count20.log" || true) FAIL lines: $(grep -c '^--- FAIL' "$OUT/deleteempty-count20.log" || true)"
grep -n -A4 -B1 '^--- FAIL' "$OUT/deleteempty-count20.log" | head -40
tail -3 "$OUT/deleteempty-count20.log"
[ "$(grep -c '^=== RUN   TestDeleteEmpty_RemovesExactlyItsFiles$' "$OUT/deleteempty-count20.log" || true)" = "20" ] && grep -qE '^(ok|FAIL)[[:space:]]+github.com/iodesystems/dun/internal/dund' "$OUT/deleteempty-count20.log"
```

Whole package at -count=4: every --- FAIL printed verbatim with 6 lines of context; DeleteEmpty/Sched FAIL counts and DeleteEmpty failure occurrence printed. Block passes iff the run completes.

```sh produces=dund-count4.log
set +e
go test ./internal/dund/ -count=4 -timeout 20m -v > "$OUT/dund-count4.log" 2>&1
RC=$?
echo "go-test exit=$RC"
grep -n -A6 -B2 '^--- FAIL' "$OUT/dund-count4.log" | head -120
echo "FAIL count: $(grep -c '^--- FAIL' "$OUT/dund-count4.log" || true)"
echo "Sched FAIL: $(grep -c '^--- FAIL: TestSchedDeliversToABusySession' "$OUT/dund-count4.log" || true) DeleteEmpty FAIL: $(grep -c '^--- FAIL: TestDeleteEmpty_RemovesExactlyItsFiles' "$OUT/dund-count4.log" || true)"
awk '/^=== RUN   TestDeleteEmpty_RemovesExactlyItsFiles/{n++} /^--- FAIL: TestDeleteEmpty_RemovesExactlyItsFiles/{print "DeleteEmpty failed on RUN occurrence " n}' "$OUT/dund-count4.log"
awk '/^=== RUN   TestSchedDeliversToABusySession/{n++} /^--- FAIL: TestSchedDeliversToABusySession/{print "Sched failed on RUN occurrence " n}' "$OUT/dund-count4.log"
tail -3 "$OUT/dund-count4.log"
grep -qE '^(ok|FAIL)[[:space:]]+github.com/iodesystems/dun/internal/dund' "$OUT/dund-count4.log"
```

Minimal subset (DeleteEmpty plus Plan/Live tests) at -count=3: reproduces DeleteEmpty on a later occurrence when a predecessor test has left a global acp/dun-s1. Block passes iff the run completes.

```sh produces=deleteempty-plansubset.log
set +e
go test ./internal/dund/ -run 'TestDeleteEmpty_RemovesExactlyItsFiles|TestPlan|TestLive' -count=3 -v > "$OUT/deleteempty-plansubset.log" 2>&1
RC=$?
echo "go-test exit=$RC"
grep -n -A3 -B1 '^--- FAIL' "$OUT/deleteempty-plansubset.log" | head -40
echo "FAIL count: $(grep -c '^--- FAIL' "$OUT/deleteempty-plansubset.log" || true)"
awk '/^=== RUN   TestDeleteEmpty_RemovesExactlyItsFiles/{n++} /^--- FAIL: TestDeleteEmpty_RemovesExactlyItsFiles/{print "failed on RUN occurrence " n}' "$OUT/deleteempty-plansubset.log"
tail -3 "$OUT/deleteempty-plansubset.log"
grep -qE '^(ok|FAIL)[[:space:]]+github.com/iodesystems/dun/internal/dund' "$OUT/deleteempty-plansubset.log"
```
