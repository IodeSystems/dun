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
