# Test plan: st_1mba0vm37drqdxr848d77y

TestNetworkChangeLosesNoRequest runs 100 times with a's inbound conns wrapped in the hole via Manager.wrapConn, so whichever side dials the tunnel path the big request frame is dropped and hole.big fires. Proves the test no longer depends on who won the initial path.

```sh produces=network-change-100.log inputs=internal/dundpeer/stage2_test.go,internal/dundpeer/manager.go
go test -count=100 -run '^TestNetworkChangeLosesNoRequest$' ./internal/dundpeer/ 2>&1 | tee "$OUT/network-change-100.log"
test ${PIPESTATUS[0]} -eq 0 || exit 1
```
