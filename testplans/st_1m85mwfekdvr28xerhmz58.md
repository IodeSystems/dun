# Test plan: st_1m85mwfekdvr28xerhmz58

The D4 two-worktree concurrent-suite guard: two worktrees of a fixture copy
of this checkout each run a bounded subset (`./internal/dund/...`) at once.
Both runs must exit 0 and overlap. This proves two independent checkouts of
the project do not interfere, without reproducing the full-suite load
condition that flakes the base `TestSubAgent_*` harness tests. It is a
script, not a Go test, since 2026-12-11: it runs `go test`, and a test does
not build (docs/notes/two-worktree-suite-guard.md).

```sh inputs=tools/two-worktrees.sh
tools/two-worktrees.sh
```
