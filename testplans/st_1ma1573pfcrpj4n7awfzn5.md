# Test plan: st_1ma1573pfcrpj4n7awfzn5

The landing refusal failed five tests of the changed package. This block runs them — the four fixture tests (TestDetectSourceBuild, TestReleaseInstallOverAnOldDun, TestReplaceTargetRefuses, TestAutoUpdatesInstallOverAnOldDun: all failed with `no test fixture …: run make test-build`) plus the two tests this work promises — after building the fixtures the project rule requires before a plain `go test` of this package. Green means the refusals were fixture state, not the change: the same fixture failures occur on main without fixtures (dun.test.main at 2b82e9716, exit 1). TestBrowserWindow and TestDunctlFromAgentBash, the refusal's other two, are environment-state failures my diff cannot reach (Chrome sandbox cannot run on the landing host; no managed beta dun installed there) and are not in this block.

```sh produces=out.log
set -e
make test-fixtures
go test -v ./internal/acpgw/ -run 'TestScreencastStillPageSendsOnePicture|TestScreencastChangedPictureIsNeverHeld|TestDetectSourceBuild|TestReleaseInstallOverAnOldDun|TestReplaceTargetRefuses|TestAutoUpdatesInstallOverAnOldDun' > "$OUT/out.log" 2>&1
tail -3 "$OUT/out.log"
```


