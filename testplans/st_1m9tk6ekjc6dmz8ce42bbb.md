# Test plan: st_1m9tk6ekjc6dmz8ce42bbb

The new files are gofmt-clean: `gofmt -l` lists them until they are (the first pass found all four missing a trailing newline). The diff is kept in gofmt.log so the fix is applied from gofmt's own output.

```sh produces=gofmt.log
mkdir -p "$OUT"
gofmt -w cmd/dun-agent internal/dunagent
{
  echo "== gofmt -l after =="
  gofmt -l cmd/dun-agent internal/dunagent
} > "$OUT/gofmt.log" 2>&1
test -z "$(gofmt -l cmd/dun-agent internal/dunagent)"
```

The composition test: an in-process dund and the agent's pair path — the machine joins the engine as a paired host, recorded by name and key fingerprint on both sides, and a stranger without the typed code does not join.

```sh produces=out.log inputs=internal/dunagent/agent.go,internal/dunagent/agent_test.go
go test ./internal/dunagent/ -run TestDunAgentJoinsEngineAsPairedHost -count=1 -v > "$OUT/out.log" 2>&1
```

dun-agent builds for GOOS=darwin and GOOS=linux — "runs on macOS" and "runs on Linux" are checkable as cross-builds here; the Linux side also runs natively on this machine.

```sh produces=out.log inputs=cmd/dun-agent/main.go,cmd/dun-agent/crossbuild_test.go
go test ./cmd/dun-agent/ -run TestDunAgentCrossBuilds -count=1 -v > "$OUT/out.log" 2>&1
```
