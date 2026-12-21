# Test plan: st_1maa26nsc6wkrfcjcjza5s

Stress TestMsgListen_ReconnectsAcrossARestart 30 times to surface the TempDir RemoveAll race.

```sh
cd /home/nthalk/.local/state/aw4/clones/dun.wt0 && set -o pipefail && go test ./cmd/dun/ -run '^TestMsgListen_ReconnectsAcrossARestart$' -count=30 -v 2>&1 | tail -40
```

Stress the fixed TestMsgListen_ReconnectsAcrossARestart 30 times.

```sh inputs=cmd/dun/msgcmd_test.go,cmd/dun/msgcmd.go
cd /home/nthalk/.local/state/aw4/clones/dun.wt0 && set -o pipefail && go test ./cmd/dun/ -run '^TestMsgListen_ReconnectsAcrossARestart$' -count=30 2>&1 | tail -5
```

Run bin/pre-commit.sh (gofmt, build, vet, test-changed) on the fixed tree.

```sh inputs=cmd/dun/msgcmd_test.go,cmd/dun/msgcmd.go
cd /home/nthalk/.local/state/aw4/clones/dun.wt0 && set -o pipefail && bin/pre-commit.sh 2>&1 | tail -60
```
