# Test plan: st_1m85mwfekdvr28xerhmz58

The D4 two-worktree concurrent-suite guard: a second worktree runs a bounded
subset (`./internal/dund/...`) while the outer `cmd/dun` suite runs. The inner
run must exit 0. This proves two independent checkouts of the project do not
interfere, without reproducing the full-suite load condition that flakes the
base `TestSubAgent_*` harness tests.

```sh inputs=cmd/dun/twotrees_test.go,cmd/dun/main_test.go
go test -p 4 -count=1 -run TestTwoWorktrees ./cmd/dun/...
```
