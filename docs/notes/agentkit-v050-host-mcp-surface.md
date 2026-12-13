---
question: Does agentkit v0.50 carry the host-routed MCP surface dun's routing tasks need — HTTP MCPServer in a host's config, MCPAuth (Headers, Reauth), mcp.auth-needed event, ErrHostUnavailable, mcp.use op?
source: research session s_1m9qek8wmch4t5dwf33qd7 (2026-12-13) over the agentkit checkout .git refs and agentkit main@3b9c484d; note written 2026-12-13
---

No. v0.50 is not tagged, none of the five exists on any released tag or on
main, and one of them — `mcp.use` — exists nowhere at all.

## What was checked

Tags, from the agentkit checkout's `.git`: loose refs hold v0.47.0, v0.47.1,
v0.48.0, v0.48.1, v0.49.0; packed-refs end at v0.46.0. No v0.50 in either.
Highest tag present is **v0.49.0** — the version dun pins (dun go.mod:
`github.com/iodesystems/agentkit v0.49.0`, no replace directive).

On agentkit main@3b9c484d (base.grep/base.read):

| asked-for symbol | status on main |
|---|---|
| HTTP MCPServer in a host's config | absent — only `mcpmgr/manager.go:119` `type MCPServer struct { Config MCPConfig; client mcpClient; Tools []MCPTool; Capabilities map[string]any; Info ServerInfo; ... }`, a manager wrapper; no host-config field, no HTTP/MCPAuth wiring |
| MCPAuth (Headers, Reauth) | absent (`type MCPAuth` matches nothing) |
| mcp.auth-needed event | absent ("auth-needed" not found) |
| ErrHostUnavailable | absent |
| mcp.use op | absent |

Since every released tag is an ancestor of main and main lacks all five,
v0.49.0 lacks them too (researcher's inference from the tag ancestry, not a
read of the v0.49.0 tree itself; dun's module cache for v0.49.0 was not read).

## Where the surface does exist (unlanded)

On the agentkit checkout branch matching `plan/isolation-v0.50-design.md`:

- `isolation/host.go:91-93` — `MCPAuth MCPAuth` field on the local host config
  struct; `host.go:144` shows `unbuiltConfig` returning ErrNotImplemented
  ("§13") — the field is declared, not wired.
- `isolation/mcp.go:73-78` — `MCPAuth` with
  `Headers func(ctx context.Context) (http.Header, error)` (per-request) and a
  Reauth method after a challenge; `mcp.go:92` — `MCPAuthNotice` subject for
  mcp.auth-needed / mcp.auth-done.
- `isolation/mcp.go:103-121` — `var ErrHostUnavailable =
  errors.New("isolation: host unavailable")` plus `HostUnavailableError` with
  `Is(ErrHostUnavailable)`.
- `isolation/client.go:515-535`, `isolation/serve.go:457-513` — ops
  `mcp.servers`, `mcp.set`, `mcp.open`, `mcp.dial` (mcp.set is owner-only);
  `access.go:102` — `OpProjectMCP = "mcp.start-project"`.
- `isolation/access.go:246-247` — `MCPAuth *MCPAuthNotice`
  `json:"mcp_auth,omitempty"`.
- `mcp.use` op: zero matches in every tree checked — the design doc and the
  worktrees use mcp.set/mcp.open/mcp.dial instead. Issue
  i_1m9qeddww02d739g8v7nep's title cites "mcp.use op"; that name needs
  correcting before any dev codes against it.

## What it means for dun

- The gating gap: v0.50 is untagged and the isolation/ package is unlanded on
  agentkit main. Dun's host-routed MCP tasks (mcp.json routing, dun-agent
  MCPAuth, Desk rendering of mcp.auth-needed, offline host-unavailable error)
  have nothing to compile against that dun can fetch; they wait on agentkit
  releasing the isolation work as v0.50.
- Dun base carries no reference to MCPServer/MCPAuth/ErrHostUnavailable/
  auth-needed (base.grep at main@a3eaa98c8), so no existing dun code depends
  on these names yet.