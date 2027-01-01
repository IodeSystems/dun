# Test plan: st_1mb91qvgfc7qf7gan3e3me

Concurrent-access pin: the new hammer test under -race with count=20.

```sh inputs=internal/tui/editstate_race_test.go,internal/tui/editcore.go,internal/tui/multiline_input.go
set -o pipefail
go test -race -run '^TestEditState_ConcurrentAccess$' -count=20 ./internal/tui/ 2>&1 | tail -20
```

Parallel noshrink streams and existing edit tests under -race, count=2 (the full combined count=20 run exceeds the plan harness limit on a cold race build; the new test alone is pinned at count=20).

```sh inputs=internal/tui/noshrink_test.go,internal/tui/editcore.go
set -o pipefail
go test -race -run 'TestNoShrink_RandomEventStreams|TestEdit_' -count=2 ./internal/tui/ 2>&1 | tail -20
```

Parallel noshrink streams and existing edit tests under -race, count=5.

```sh inputs=internal/tui/noshrink_test.go,internal/tui/editcore.go
set -o pipefail
go test -race -run 'TestNoShrink_RandomEventStreams|TestEdit_' -count=5 ./internal/tui/ 2>&1 | tail -20
```
