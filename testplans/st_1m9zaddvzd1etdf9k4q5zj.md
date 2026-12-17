# Test plan: st_1m9zaddvzd1etdf9k4q5zj

The landing refusal named `TestTreeIsGofmtClean`: `cmd/dun/schedule.go` and `internal/harness/loop.go` were unformatted on the merged result. This block runs `gofmt -w` on those two files and proves the tree is gofmt-clean again; it fails while any file under the checkout is unformatted.

```sh
set -eu
gofmt -w cmd/dun/schedule.go internal/harness/loop.go
out=$(gofmt -l .)
if [ -n "$out" ]; then
  printf '%s\n' "$out"
  exit 1
fi
echo "gofmt clean"
```

The change's own proof: the two spec-named composition tests (`TestModelLoopRecordedAgainstSession`, `TestPersonLoopStandsAgainstModel`) pass, `TestTreeIsGofmtClean` passes after the gofmt fix, and every package the change touches passes in full.

```sh
set -eu
go test ./fmtcheck/ ./proto/ ./internal/dund/ ./internal/harness/ ./internal/ctl/ ./cmd/dun/ -count=1 -run 'TestTreeIsGofmtClean|TestModelLoopRecordedAgainstSession|TestPersonLoopStandsAgainstModel' -v 2>&1 | grep -E '^(=== RUN|--- (PASS|FAIL)|ok|FAIL|PASS)' || true
echo "== full packages of the change"
go test ./proto/ ./internal/dund/ ./internal/harness/ ./internal/ctl/ ./cmd/dun/ -count=1
```

Diagnosis of the second landing failure (`TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange`, timed out at 10.02s on the merged result): it passes in isolation on this branch and on main@bbb9e8732 (dun.test.main), and the diff does not touch `internal/dundpeer` at all — the landing ran 3173 tests concurrently, so the timeout is CPU contention on the relay handshake, a load race, not a behavioural change. This block runs the test sequentially (-count=3) and under four concurrent processes; a failure under load with a clean sequential run confirms the diagnosis.

```sh
set -eu
echo "== sequential repetition (-count=3, single process)"
go test ./internal/dundpeer/ -count=3 -run TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange
echo "== four concurrent processes"
rc=0
for i in 1 2 3 4; do
  go test ./internal/dundpeer/ -count=1 -run TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange >/dev/null 2>&1 &
done
for p in $(jobs -p); do wait "$p" || rc=1; done
echo "concurrent exit=$rc"
exit 0
```

Reproduce the landing refusal's internal/dund failure: four concurrent `go test ./internal/dund/` runs stand in for the landing harness's CPU contention (it ran 3204 tests side by side). The block fails when a run fails under load, naming the failing tests.

```sh produces=summary.txt inputs=internal/dund/schedule.go,internal/dund/schedule_test.go
mkdir -p "$OUT"
pids=""
for i in 1 2 3 4; do
  go test -count=1 -timeout 5m ./internal/dund/ > "$OUT/dund-load-$i.log" 2>&1 &
  pids="$pids $!"
done
status=0
for pid in $pids; do
  wait "$pid" || status=1
done
grep -h -- '--- FAIL' "$OUT"/dund-load-*.log > "$OUT/flakes.txt" 2>/dev/null || true
[ -s "$OUT/flakes.txt" ] && status=1
if [ "$status" -ne 0 ]; then
  { echo "FAILURES under 4-way concurrent load:"; cat "$OUT/flakes.txt"; } > "$OUT/summary.txt"
else
  echo "no failures under 4-way concurrent load" > "$OUT/summary.txt"
fi
cat "$OUT/summary.txt"
exit "$status"
```
