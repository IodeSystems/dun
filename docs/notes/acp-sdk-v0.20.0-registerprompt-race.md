---
question: Why does `go test -race ./internal/acp/` sometimes fail in TestUnknownSession with a data race inside acp-go-sdk?
source: acp-plan-persist 2026-11-25; acp-go-sdk v0.20.0 agent.go:38, agent.go:93, connection.go:169-175
---
Settled: it is an SDK bug, not the test. `NewAgentSideConnection` stores
`asc.conn` (agent.go:38) only after `NewConnection` has already spawned its
goroutines (connection.go:169-175, `go c.receive()` at connection.go:174), so a
request dispatched while the constructor is still executing — in dun's rig the
client fires `Initialize` right after wiring, and the test fires `Prompt`
immediately after — reaches `registerPrompt`'s load of `a.conn` (agent.go:93)
with no happens-before edge against that store. The load is before
`a.mu.Lock()`, so the mutex does not help. The rig's timing only makes the
window likely; it does not cause it. Any ACP client that sends a request
immediately after connecting can hit it, so a real editor is not immune.
The flake passed on rerun because the window is a race, not a deterministic
path.

Reproduced on the first of 20 `-race` runs of
`go test -race -count=20 -run TestUnknownSession ./internal/acp/` (go1.27.4,
linux/amd64, SDK v0.20.0):

```
WARNING: DATA RACE
Read at 0x00c0002cc000 by goroutine 268:
  github.com/coder/acp-go-sdk.(*AgentSideConnection).registerPrompt()
      .../acp-go-sdk@v0.20.0/agent.go:93 +0xe4
  github.com/coder/acp-go-sdk.(*AgentSideConnection).handle()
      .../agent_gen.go:279 +0x3de4
  github.com/coder/acp-go-sdk.(*AgentSideConnection).handleWithExtensions()
      .../extensions.go:50 +0x118
  github.com/coder/acp-go-sdk.(*Connection).handleInbound()
      .../connection.go:669 +0x1d3
  github.com/coder/acp-go-sdk.(*Connection).receive.func1()
      .../connection.go:504 +0x344

Previous write at 0x00c0002cc000 by goroutine 258:
  github.com/coder/acp-go-sdk.NewAgentSideConnection()
      .../acp-go-sdk@v0.20.0/agent.go:38 +0x253

Goroutine 268 created at:
  github.com/coder/acp-go-sdk.(*Connection).receive()
      .../connection.go:481 +0x11cb
  github.com/coder/acp-go-sdk.NewConnection.gowrap2()
      .../connection.go:174 +0x2e
```

**Upstream report** (aw4 issue i_1m8advcqs11f5jz1tf71pa; a dev session has no
network, so this is the GitHub-ready body to paste into coder/acp-go-sdk).
Title: `NewAgentSideConnection` publishes `asc.conn` after `NewConnection` has
already spawned its receive goroutines: data race in `registerPrompt` (v0.20.0).
Suggested fix: publish `asc.conn` (and `asc.agent`) before `NewConnection`
starts any goroutine that reads them — store the fields into the struct before
the spawns, or pass the struct in at spawn time.

**Worked around in dun (2026-12-07).** No newer SDK was at hand (the module
cache holds v0.20.0 only; a dev session has no network). `Serve` hands the SDK
a `gatedReader` whose reads wait for `NewAgentSideConnection` to return: no
request is read, so no handler runs, before `asc.conn` is stored. Before:
`-race -count=40 -run TestUnknownSession` failed on the first try; after,
500 runs and the package at `-count=3` pass. The gate can go once the SDK
publishes conn before its goroutines start; the upstream report still stands.
