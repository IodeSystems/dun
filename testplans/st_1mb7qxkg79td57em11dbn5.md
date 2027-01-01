# Test plan: st_1mb7qxkg79td57em11dbn5

Repetition proof for the idle fix: the named tests, plus the duplicate-event and same-size/same-mtime rewrite guards, run 20 times each under `-race` with `GOMAXPROCS=2`, the load conditions named in the plan. A single pass is not the proof; 20/20 under race is.

```sh produces=idle-repetition.log inputs=internal/dund/model.go,internal/dund/model_idle_dup_test.go,internal/dund/modelmut_test.go
GOMAXPROCS=2 go test -race -count=20 -run '^(TestModelIdleDoesNoWork|TestModelFilesDuplicateEventForUnchangedPlanDerivesNothing|TestModelFilesSameSizeSameMtimeRewriteDerives|TestModelPokeAfterItsMarkWasReadDerivesNothing)$' ./internal/dund/ 2>&1 | tee "$OUT/idle-repetition.log"
grep -q '^ok' "$OUT/idle-repetition.log"
```
