# Test plan: st_1mb7ssy3jdhgypjfqbmzg5

Named test at -count=20 on this branch, to see whether the reset-after-restart miss reproduces here and, if it fails, which wait times out.

```sh produces=out.log inputs=internal/acpgw/model_test.go,internal/acpgw/model.go,internal/acpgw/sockwatch.go
set -o pipefail; go test ./internal/acpgw/ -run '^TestModelServedPushedAndTheGatewaySource$' -count=20 -v > "$OUT/out.log" 2>&1; rc=$?; grep -E '^(--- )?(PASS|FAIL)|^ok|^FAIL' "$OUT/out.log" | tail -30; exit $rc
```
