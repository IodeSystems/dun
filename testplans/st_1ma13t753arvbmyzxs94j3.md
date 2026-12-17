# Test plan: st_1ma13t753arvbmyzxs94j3

The landing refusal's five failing cmd/dun tests are fixture-absence failures, not this change's: with the project's fixture step run first (`make test-fixtures`), the five named tests pass, and the node's proof test `TestQueuedPrompt_AnouncedToTheClientOnce` passes. The same test also fails on current main (2b82e9716) without fixtures, via `dun.test.main`.

```sh produces=out.log
set -eu
# The landing gate refused this branch because fixture-dependent cmd/dun tests
# failed with "no test fixture dun ... run make test-build (or make test-fixtures)".
# The gate ran plain go test without the project's fixture step. Prove it: build
# the fixtures, then run the exact named tests plus this node's proof test.
make test-fixtures
go test -count=1 -run 'TestCrossBuildHandshake|TestEngine_NamesItsSessionBeforeTheSlowPhases|TestFlags_RealBinary|TestHelp_WidthGroupsAndDefaults|TestOldDundSpawn' ./cmd/dun/
go test -count=1 -v -run 'TestQueuedPrompt_AnouncedToTheClientOnce' ./internal/acp/
{
  echo "fixtures built under tmp/testfixtures"
  ls tmp/testfixtures
} > "$OUT/out.log"
```


