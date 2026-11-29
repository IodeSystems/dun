# Test plan: st_1m8eyhwvn3m3ghhynxk02z

Reproduce the TestUnknownSession -race flake: 20 runs under -race.

```sh produces=out.log inputs=internal/acp/fake_test.go,internal/acp/errors_test.go,internal/acp/server.go
go test -race -count=20 -run TestUnknownSession ./internal/acp/ 2>&1
```
