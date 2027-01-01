# Test plan: st_1mb8z9w3zb6xkysmwsybea

Stress: TestNotices_DelegatedContract 50 times with GOMAXPROCS=2 while the plansvc package runs concurrently as load. Shows whether the hang reproduces in this environment and whether either wait can stall at all when the start succeeds.

```sh produces=delegated-count50.log,load-plansvc.log
set -u
GOMAXPROCS=2 go test ./internal/acpgw/ -run '^TestNotices_DelegatedContract$' -count=50 -timeout 12m -v > "$OUT/delegated-count50.log" 2>&1 &
pid=$!
GOMAXPROCS=2 go test ./internal/plansvc/ -count=2 -timeout 12m > "$OUT/load-plansvc.log" 2>&1 &
loadpid=$!
wait $loadpid; load_rc=$?
wait $pid; rc=$?
echo "delegated rc=$rc load rc=$load_rc"
grep -c '^--- PASS: TestNotices_DelegatedContract' "$OUT/delegated-count50.log" || true
tail -5 "$OUT/delegated-count50.log"
exit $rc
```
