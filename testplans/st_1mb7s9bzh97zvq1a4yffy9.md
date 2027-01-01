# Test plan: st_1mb7s9bzh97zvq1a4yffy9

Diagnostic only (not a fix): TestDiagInflightSettle pairs, waits readyLink on BOTH sides, snapshots sid/peerSID, curPath id and pathCount on both sides, then fires inflightMax calls on a's captured Link and re-snapshots at all/timeout, polling m.Link on both sides during firing. Run 30 times under four busy loops. Question: does either side's *Link object, sid/peerSID pair, or curPath id change between capture and firing, or is b already Up on the same path?

```sh produces=out.log inputs=internal/dundpeer/diag_settle_test.go,internal/dundpeer/dundpeer_test.go,internal/dundpeer/manager.go,internal/dundpeer/link.go
set -eo pipefail
pids=""
for i in 1 2 3 4; do (while :; do :; done) & pids="$pids $!"; done
trap 'kill $pids 2>/dev/null || true' EXIT
go test ./internal/dundpeer/ -run '^TestDiagInflightSettle$' -count=30 -v > "$OUT/out.log" 2>&1
grep -E 'CAPTURE|AT-|REPLACED|TIMEOUT|EARLY-ERR|ALL RAN' "$OUT/out.log" | head -40
echo "REPLACED count: $(grep -c 'REPLACED during fire' "$OUT/out.log" || true)"
echo "TIMEOUT/EARLY count: $(grep -cE 'TIMEOUT|EARLY-ERR' "$OUT/out.log" || true)"
grep -E '^(ok|FAIL)' "$OUT/out.log"
```
