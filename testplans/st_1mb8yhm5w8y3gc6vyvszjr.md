# Test plan: st_1mb8yhm5w8y3gc6vyvszjr

Stress TestLinkCloseFlushesAndCleansUp at GOMAXPROCS=1, -count=100, to reproduce the load-only lines=[] failure and see whether it reproduces at all under forced single-CPU scheduling.

```sh produces=out.log inputs=cmd/dun/enginelink.go,cmd/dun/enginelink_test.go
GOMAXPROCS=1 go test ./cmd/dun/ -run '^TestLinkCloseFlushesAndCleansUp$' -count=100 -v > "$OUT/out.log" 2>&1; rc=$?; tail -n 40 "$OUT/out.log"; echo "exit=$rc"; test $rc -eq 0
```

Race-detector run of all TestLink* tests at -count=20, to look for the flake in context with sibling link tests and for a data race that explains an early Close exit.

```sh produces=out.log inputs=cmd/dun/enginelink.go,cmd/dun/enginelink_test.go
go test ./cmd/dun/ -run 'TestLink' -count=20 -race > "$OUT/out.log" 2>&1; rc=$?; grep -E '^(--- FAIL|FAIL|ok |PASS)' "$OUT/out.log" | sort | uniq -c; grep -A5 'FAIL: TestLinkCloseFlushesAndCleansUp' "$OUT/out.log" | head -n 30; echo "exit=$rc"; test $rc -eq 0
```

Run TestLinkCloseFlushesAndCleansUp at -count=200 while eight busy loops saturate the box, approximating the load-48 pre-commit failure.

```sh produces=out.log inputs=cmd/dun/enginelink.go,cmd/dun/enginelink_test.go
for i in $(seq 1 8); do sh -c 'while :; do :; done' & done; pids=$(jobs -p); go test ./cmd/dun/ -run '^TestLinkCloseFlushesAndCleansUp$' -count=200 > "$OUT/out.log" 2>&1; rc=$?; kill $pids 2>/dev/null; wait $pids 2>/dev/null; grep -E '^(--- FAIL|FAIL|ok )' "$OUT/out.log" | head -n 20; grep -A3 'FAIL: TestLinkCloseFlushesAndCleansUp' "$OUT/out.log" | head -n 20; echo "exit=$rc"; test $rc -eq 0
```

Close-flush tests at -count=10 (the discriminating TestLinkCloseRetriesWriteLiveAfterWriteError forces a writeLive write error and requires the lines to still arrive), plus all TestLink tests under -race to catch a cond/missed-wakeup race in the retry and the Close sent-wait.

```sh produces=out.log,race.log inputs=cmd/dun/enginelink.go,cmd/dun/enginelink_test.go
go test ./cmd/dun/ -run '^(TestLinkCloseFlushesAndCleansUp|TestLinkCloseRetriesWriteLiveAfterWriteError)$' -count=10 -v > "$OUT/out.log" 2>&1; rc=$?; grep -E '^(--- FAIL|--- PASS|FAIL|ok )' "$OUT/out.log" | sort | uniq -c; echo "exit=$rc"; test $rc -eq 0
go test ./cmd/dun/ -run '^TestLink' -count=1 -race > "$OUT/race.log" 2>&1; rc=$?; grep -E '^(--- FAIL|FAIL|ok )' "$OUT/race.log" | head -n 20; echo "race_exit=$rc"; test $rc -eq 0
```
