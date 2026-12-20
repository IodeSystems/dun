# Test plan: st_1maa3ksjm3j4xr6b21bapa

TestWindowRule_AgreesWithAgentkit under race detector, 50 repetitions: both probes run under fresh per-candidate-bounded contexts, comparison strict.

```sh produces=window-rule-race-count50.log inputs=internal/harness/probes_test.go,internal/harness/probes.go,internal/harness/shaping.go
go test -race -count=50 -run 'TestWindowRule_AgreesWithAgentkit' ./internal/harness/ 2>&1 | tee "$OUT/window-rule-race-count50.log"
test ${PIPESTATUS[0]} -eq 0
grep -q '^ok' "$OUT/window-rule-race-count50.log"
```

Neighbouring probe tests (parallel walk, first-in-order, single-walk caching, fault handling, slow-template take) still pass under race.

```sh produces=probe-neighbours.log inputs=internal/harness/probes_test.go,internal/harness/probes.go
go test -race -count=5 -run 'TestWalkProps|TestEndpointProps|TestTake_' ./internal/harness/ 2>&1 | tee "$OUT/probe-neighbours.log"
test ${PIPESTATUS[0]} -eq 0
grep -q '^ok' "$OUT/probe-neighbours.log"
```

Project pre-commit gate (gofmt, build, vet, test-changed) exits 0.

```sh produces=pre-commit.log inputs=internal/harness/probes_test.go
bin/pre-commit.sh 2>&1 | tee "$OUT/pre-commit.log"
test ${PIPESTATUS[0]} -eq 0
```
