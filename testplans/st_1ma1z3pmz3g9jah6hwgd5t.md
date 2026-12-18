# Test plan: st_1ma1z3pmz3g9jah6hwgd5t

What the repo's own pre-commit stage checks, run here: this tree's `dun` fixture (the CLI tests run it and fail on a stale one), gofmt, build, vet, and every test of the changed package.

```sh inputs=internal/harness/planfile.go,internal/harness/planspawn.go,internal/harness/planspawn_test.go
set -euo pipefail
GOWORK=off go run ./tools/testfixtures >/dev/null
test -z "$(gofmt -l internal/harness/planfile.go internal/harness/planspawn.go internal/harness/planspawn_test.go)"
echo "== build and vet"
GOWORK=off go build ./...
GOWORK=off go vet ./internal/harness/
echo "== the whole changed package"
GOWORK=off go test ./internal/harness/ -count=1
```

The proof test at −count=5 (project rule: changed tests run 5× for flakes): a refused delegated step's agent: line, on the engine's route and to the plan writer.

```sh inputs=internal/harness/planspawn.go,internal/harness/planfile.go,internal/harness/planspawn_test.go
set -euo pipefail
GOWORK=off go test ./internal/harness/ -run 'Test_DelegatedAgentRefusedFromDund' -count=5
```