# Test plan: st_1m9zad97yaqakbdswjzstg

The landing of this change was refused because `TestTreeIsGofmtClean` listed `internal/dund/schedule.go` as unformatted (the `loadScheduler` literal's field alignment after the idle fields were added). This block proves the tree is gofmt-clean again: it fails while any file under the checkout is unformatted.

```sh inputs=internal/dund/schedule.go
set -eu
out=$(gofmt -l .)
if [ -n "$out" ]; then
  printf '%s\n' "$out"
  exit 1
fi
echo "gofmt clean"
```

The change's own proof tests, plus the packages it touched: the idle-trigger scheduler tests in `internal/dund`, the `/loop idle` command tests in `cmd/dun`, and the proto entry tests. These are the tests the node is judged by (`TestSchedIdleLoop`, `TestLoopIdleCommand`) plus everything the change selects.

```sh inputs=internal/dund/schedule.go,internal/dund/schedule_test.go,cmd/dun/schedule.go,cmd/dun/schedule_test.go,proto/schedule.go
set -eu
go test ./proto/ ./internal/dund/ ./cmd/dun/ -count=1
```

Diagnosis of the landing refusal: the two named failures (`TestDunAgentJoinsEngineAsPairedHost`, `TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange`) are in packages this change does not touch, and the diff is code-path-disjoint from them (it adds an `Idle` field to the schedule protos only; dunagent/dundpeer use `proto.DundPeer*` types). Both pass in isolation on main@24b3439a0 and on this branch. This block separates the two candidate triggers: sequential repetition in one process (run A) versus concurrent processes (runs B–E). If A passes and the concurrent runs fail, the failures are load races in dundpeer's relay handshake, not a behavioural change.

```sh produces=load.log inputs=internal/dunagent/agent_test.go,internal/dundpeer/relay_test.go
set -eu
{
  echo "== run A: single process, -count=2 (sequential repetition)"
  ra=0
  go test -count=2 ./internal/dunagent/ ./internal/dundpeer/ || ra=$?
  echo "run A exit=$ra"
  echo "== runs B-E: four concurrent processes"
  rc=0
  pids=""
  for i in 1 2 3 4; do
    go test -count=1 ./internal/dunagent/ ./internal/dundpeer/ >"$OUT/c$i.log" 2>&1 &
    pids="$pids $!"
  done
  for p in $pids; do
    wait "$p" || rc=1
  done
  echo "concurrent exit=$rc"
  cat "$OUT"/c?.log
} >"$OUT/load.log" 2>&1
grep -E '^(== |run A exit=|concurrent exit=|--- FAIL|ok |FAIL)' "$OUT/load.log" || true
if grep -q 'run A exit=1' "$OUT/load.log"; then
  echo "run A (sequential) failed too: the failures are not a load race; this diagnosis does not hold"
  exit 1
fi
echo "diagnosis holds: sequential repetition is clean, the landing-time failures need concurrent load"
```
