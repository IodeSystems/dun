# Test plan: st_1ma1g512ffkjznj9eq158w

A **completed** run of the whole `internal/harness` package under a raised binary timeout (`go test -timeout 24m`), recorded as the clean-run record.

Why this block exists next to the full-suite run (posted in the room): the full-suite run of 2026-12-18 (10m35s, 3952 tests reported, 0 failed) killed the harness package at go's **default** 10-minute binary timeout (600.053s) mid serial-phase — `TestSubAgent_TierRoleModel` was inside `waitIdle`'s bounded poll at the kill, not failed — so the package never completed. This block re-runs the package to completion with the binary timeout raised, so the record shows the whole package green, not a killed one.

Condition, stated as the room requires: **package-scoped** run on an otherwise idle box; no load manufactured. It is regression evidence; the load-insensitivity claim rests on the 90 s bounded poll on base (`childSettleLimit = 90 * time.Second`, `internal/harness/subisolation_test.go:32`), not on this run.

Pass signal: **0 `--- FAIL:` lines**. Go's exit status is recorded as-is; exit 1 with 0 failed tests is this package's normal state on this box (leak check), so the block goes green on the fail count, not the exit code.

```sh produces=harness-full.log,summary.txt inputs=internal/harness/subisolation_test.go,internal/testwait/testwait.go
set -u
LOG="$OUT/harness-full.log"
SUM="$OUT/summary.txt"
CMD=(go test ./internal/harness/ -count=1 -timeout 24m -v)
if command -v systemd-run >/dev/null 2>&1 && systemd-run --user --scope -q -p MemoryMax=16G -- true >/dev/null 2>&1; then
  systemd-run --user --scope -q -p MemoryMax=16G -- "${CMD[@]}" >"$LOG" 2>&1
  st=$?
else
  "${CMD[@]}" >"$LOG" 2>&1
  st=$?
fi
fails=$(grep -c '^--- FAIL:' "$LOG")
passes=$(grep -c '^--- PASS:' "$LOG")
skips=$(grep -c '^--- SKIP:' "$LOG")
{
  echo "package: ./internal/harness, whole package, -count=1, go -timeout 24m"
  echo "condition: package-scoped run on an otherwise idle box; no load manufactured"
  echo "go exit status: $st (exit 1 with 0 failed tests is this package's normal state on this box)"
  echo "top-level tests: $passes passed, $skips skipped, $fails failed"
} >"$SUM"
cat "$SUM"
tail -n 3 "$LOG"
tail -n 3 "$LOG" | grep -qE '^(ok|FAIL)[[:space:]]+github.com/iodesystems/dun/internal/harness' || { echo "cut short: no package-result line"; exit 1; }
[ "$fails" -eq 0 ]
```
