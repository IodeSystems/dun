# Test plan: st_1maa5mpk5dzmemqc0ff7kj

Locate the agent loop's handling of a stream error chunk in agentkit v0.53.0, to see whether it drains the tee's channel or returns early.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"; test -d "$AK"
grep -n 'StreamChunk' "$AK/agent/session.go" | head -n 120
```

Find where agentkit's turn loop ranges over the runner channel and acts on an error chunk.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"; test -d "$AK"
grep -rn --include='*.go' -E 'for range [a-z]+ \{|ch\.Error|\.Error != ""' "$AK/agent/" | head -n 160
```

Read the turn loop around the error-chunk handling to confirm whether it drains the channel before returning.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"
sed -n '1420,1560p' "$AK/agent/session.go"
```

Locate the llm client's stream reader to see what follows an error event on its channel.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"
grep -rn --include='*.go' -n 'func.*readStream\|func.*ChatStream' "$AK/llm/" | head -n 40
```

Read readStream's error-event path to see if its channel closes immediately after the error chunk.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"
sed -n '2590,2760p' "$AK/llm/client.go"
```

Find the error-event send in streamAttempt.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"
grep -n 'StreamError\|error.*event\|ch <- StreamChunk' "$AK/llm/client.go" | sed -n '1,80p'
```

Read streamAttempt around parseStreamError to confirm the channel closes after the error chunk.

```sh
set -euo pipefail
MC=$(go env GOMODCACHE); AK="$MC/github.com/iodesystems/agentkit@v0.53.0"
sed -n '2870,2960p' "$AK/llm/client.go"
```

The fixed test under -race, 20 repetitions: the bounded hub wait in the test body must keep every run green.

```sh inputs=internal/harness/trace_test.go,internal/harness/trace.go
set -euo pipefail
go test -race -count=20 -run '^TestTrace_TurnErrorKeepsID$' ./internal/harness/ -v 2>&1 | tail -n 30
```
