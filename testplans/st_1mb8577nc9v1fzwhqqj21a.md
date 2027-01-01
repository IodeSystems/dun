# Test plan: st_1mb8577nc9v1fzwhqqj21a

Re-measure the three unfiled over-budget tests at current base (load recorded), each -count=1, and run tools/nightly.sh perf on a fresh OUT with no PREV (omitted and empty-string forms). Perf prints nothing itself; its verdict is OUT/status/perf and OUT/perf.md.

```sh produces=measure-TestAreas_EveryEdgeHasCodeBehindIt.log,measure-TestDeleteEmpty_RacingPromptNeverDeletesAUsedSession.log,measure-TestHeadlessThroughDundTimeoutKeepsJobs.log
set -uo pipefail
fail=0
echo "load-start: $(cut -d' ' -f1-3 /proc/loadavg)"
for spec in "./tools/graphview/ TestAreas_EveryEdgeHasCodeBehindIt" "./internal/dund/ TestDeleteEmpty_RacingPromptNeverDeletesAUsedSession" "./cmd/dun/ TestHeadlessThroughDundTimeoutKeepsJobs"; do
  set -- $spec; pkg=$1; name=$2
  echo "=== $pkg $name ==="
  if go test -count=1 -run "^${name}\$" -v "$pkg" >"$OUT/measure-$name.log" 2>&1; then echo "PASS $name"; else echo "FAIL $name"; fail=1; fi
  grep -E -- '--- (PASS|FAIL|SKIP)|^(ok|FAIL)\s' "$OUT/measure-$name.log" || true
done
echo "load-end: $(cut -d' ' -f1-3 /proc/loadavg)"
echo "=== perf no PREV ==="
rm -rf /tmp/perf-noprev; mkdir -p /tmp/perf-noprev
tools/nightly.sh perf /tmp/perf-noprev; echo "perf-no-arg rc=$?"
echo "status: $(cat /tmp/perf-noprev/status/perf 2>/dev/null)"
echo "--- perf.md ---"; cat /tmp/perf-noprev/perf.md 2>/dev/null || fail=1
echo "--- regressions (bytes: $(wc -c < /tmp/perf-noprev/regressions.txt 2>/dev/null)) ---"; cat /tmp/perf-noprev/regressions.txt 2>/dev/null || true
rm -rf /tmp/perf-empty-prev; mkdir -p /tmp/perf-empty-prev
tools/nightly.sh perf /tmp/perf-empty-prev ""; echo "perf-empty-prev rc=$?"
echo "status: $(cat /tmp/perf-empty-prev/status/perf 2>/dev/null)"
exit $fail
```
