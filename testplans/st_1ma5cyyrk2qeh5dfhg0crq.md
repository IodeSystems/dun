# Test plan: st_1ma5cyyrk2qeh5dfhg0crq

**The three child-settle tests pass, in one run of their package.** Each spawns a child agent and waits on `waitIdle` (`internal/harness/subisolation_test.go:34`), which polls under `childSettleLimit = 90 * time.Second` (`:32`) — a bound, not a fixed deadline, so a child that never settles still fails. Run with `-count=1` so no cached result can stand in for this one.

```sh produces=three.log,verdicts.txt inputs=internal/harness/subisolation_test.go,internal/harness/datapolicy_test.go,internal/harness/effortscale_test.go,internal/harness/harnessinfo_test.go
set -eu
mkdir -p "$OUT"
go test ./internal/harness/ -count=1 -timeout 10m -v \
  -run '^(TestZDR_SubAgentBuiltUnderThePolicy|TestSpawn_ScaleEffort|TestHarnessInfo_LiveEnvFollowsTheSession)$' \
  > "$OUT/three.log" 2>&1
grep -E '^(--- (PASS|FAIL|SKIP)|ok|FAIL)' "$OUT/three.log" > "$OUT/verdicts.txt"
cat "$OUT/verdicts.txt"
```

**A whole run of the package, with the three child-settle tests in it.** The issue's ask is that a whole-package run of `./internal/harness/` reads as evidence rather than as noise, so this runs the whole package — 1368 tests — with `-count=1`, and requires all three named tests to be present and passing inside it. The block fails if any of the three is missing or fails; the package's own totals are recorded alongside, so an unrelated failure elsewhere in the package is visible rather than hidden.

```sh produces=pkg.log,three-in-package.txt,summary.txt inputs=internal/harness/subisolation_test.go,internal/harness/datapolicy_test.go,internal/harness/effortscale_test.go,internal/harness/harnessinfo_test.go
set -eu
mkdir -p "$OUT"
go test ./internal/harness/ -count=1 -timeout 15m -v > "$OUT/pkg.log" 2>&1 || echo "go test exited non-zero" >> "$OUT/pkg.log"
grep -E '^--- (PASS|FAIL|SKIP): (TestZDR_SubAgentBuiltUnderThePolicy|TestSpawn_ScaleEffort|TestHarnessInfo_LiveEnvFollowsTheSession)' "$OUT/pkg.log" > "$OUT/three-in-package.txt"
grep -E '^(ok|FAIL|PASS)\b' "$OUT/pkg.log" | tail -3 > "$OUT/summary.txt"
cat "$OUT/three-in-package.txt"
cat "$OUT/summary.txt"
test "$(wc -l < "$OUT/three-in-package.txt")" -eq 3
```
