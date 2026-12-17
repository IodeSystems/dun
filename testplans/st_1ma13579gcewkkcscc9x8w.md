# Test plan: st_1ma13579gcewkkcscc9x8w

The meta-note chip: fixture rebuild, the spec's composition test, and the TUI package.

`make test-fixtures` rebuilds the `dun` fixture the harness CLI tests run (the
store.go/turn.go edits made it stale). Then:
- Test_RecapCLI_FoldAtBashResult (the stale-fixture failure, now rebuilt),
- TestMetaNoteShowsAsAnExpandableChip — the spec's proof: a session with an
  injected model-only note shows a minor chip (not a transcript row) that
  opens to the note's text; a session without one shows no chip,
- the whole internal/tui package, for regressions.

```sh
set -e
make test-fixtures >/dev/null 2>&1 || make test-fixtures
go test ./internal/harness/ -run 'Test_RecapCLI_FoldAtBashResult' -count=1
go test ./internal/tui/ -run 'TestMetaNoteShowsAsAnExpandableChip' -count=1
go test ./internal/tui/ -count=1
```
