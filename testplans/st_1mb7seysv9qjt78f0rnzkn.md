# Test plan: st_1mb7seysv9qjt78f0rnzkn

TestInflightCap with pairLinked (both sides Ready before the cap fires) passes 100 consecutive runs.

```sh inputs=internal/dundpeer/security_test.go,internal/dundpeer/dundpeer_test.go
set -o pipefail
go test -count=100 -run '^TestInflightCap$' ./internal/dundpeer/ -v 2>&1 | tail -20
```

go vet passes for the changed package.

```sh inputs=internal/dundpeer/security_test.go
set -e
go vet ./internal/dundpeer/
echo VET-OK
```
