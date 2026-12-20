# Test plan: st_1maa1hgy6eash8b4ty29r3

Reproduction before any change: ten runs of TestBothDialOneLinkRemains on a quiet box.

```sh produces=out.log inputs=internal/dundpeer/stage2_test.go,internal/dundpeer/link.go,internal/dundpeer/manager.go,internal/dundpeer/dial.go
set -o pipefail
go test ./internal/dundpeer/ -run '^TestBothDialOneLinkRemains$' -count=10 -v 2>&1 | tee "$OUT/out.log" | tail -30
```

Reproduction under added CPU load: four busy loops alongside ten runs of TestBothDialOneLinkRemains.

```sh produces=out.log inputs=internal/dundpeer/stage2_test.go,internal/dundpeer/link.go,internal/dundpeer/manager.go,internal/dundpeer/dial.go
set -o pipefail
pids=""
for i in 1 2 3 4; do (while :; do :; done) & pids="$pids $!"; done
trap 'kill $pids 2>/dev/null || true' EXIT
go test ./internal/dundpeer/ -run '^TestBothDialOneLinkRemains$' -count=10 -v 2>&1 | tee "$OUT/out.log" | tail -30
```

Pre-commit gate before handing back: gofmt, build, vet, make test-changed against origin/dev.

```sh produces=precommit.log inputs=internal/dundpeer/stage2_test.go,testplans/st_1maa1hgy6eash8b4ty29r3.md
set -o pipefail
bin/pre-commit.sh 2>&1 | tee "$OUT/precommit.log" | tail -40
```
