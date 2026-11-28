# mcpx call fixtures

Each `NN-<name>.json` is one call of the mcpx wire protocol v1
(`docs/mcpx-protocol.md`): the request a client sends, the reply a server
gives, and the exit code a command line returns for it. A client in any
language (Go, Python, TypeScript) replays them; `internal/mcpx/protocol`'s
`TestFixtures` checks each one against the JSON Schemas in
`internal/mcpx/protocol/schema/` and the Go types.

## Format

```json
{
  "name": "call-text",
  "about": "one sentence: what the case is",
  "socket": "session | dund | none",
  "env": {"DUN_CTL": "...", "DUN_SESSION": "...", "DUN_SESSION_TOKEN": "..."},
  "request": {"id": 1, "method": "mcp.call", "token": "...", "session": "...", "params": {}, "timeout_ms": 0},
  "reply": {"v": 1, "id": 1, "result": {}},
  "exit": 0,
  "files": [{"path": "/work/out/x.png", "data": "<base64>"}]
}
```

- `name` is the file name without `NN-` and `.json`.
- `socket`: `session` is a lean dun session's ctl socket (`DUN_CTL`, token
  `DUN_SESSION_TOKEN`, `session` = `DUN_SESSION`); `dund` is dund's mcp
  socket (token `DUN_MCP_TOKEN`, no `session`); `none` is the case with no
  socket at all: `request` and `reply` are null and `exit` is 4.
- `env` is the environment the client runs with. Socket paths in it are
  placeholders: a replayer puts its own socket there.
- `request` is the one JSON line the client sends; `reply` is the one JSON
  line the server sends back. Keys in either may come in any order.
- `exit` is what the command line (`dunctl mcp`, `dun mcp`) returns, and
  what a library maps to its error type: 0 ok, 1 `is_error` or a failed
  call, 2 usage or args, 3 needs login, 4 no socket.
- `files` (mcp.call with `out_dir` only) are the files the server wrote
  before it replied: the replayer writes each `data` (base64) to `path`
  (under a temp dir it maps `out_dir` onto) before it sends the reply.

## Replaying

Client side (does a client send the right request and handle the reply):

1. Listen on a unix socket; set `env`, with `DUN_CTL` (or the dund mcp
   socket) pointing at it.
2. Run the client so that it makes the call in `request`.
3. Read one line. Compare it with `request` as JSON values, ignoring `id`
   and `timeout_ms` (the client picks them). `params` absent and `{}` are
   the same.
4. Write `files`, then `reply` with `id` set to the id received, and a
   newline; close.
5. Check the client's exit code (or its error type) against `exit`.

Server side (does a server answer as the protocol says): a replayer needs
an MCP server that returns what the reply shows; these cases do not carry
the upstream MCP traffic. Use them for the shape of replies and errors.

## Tool hashes

In `05-tools.json` every `hash` is the tool hash of that tool and
`tools_hash` is the list's (`docs/mcpx-protocol.md` "Tools hash"); a hash
implementation in another language checks itself against them. The other
cases reuse those hashes. `19-call-stale-ran.json`'s request hash is the
hash of an older `search_repos` (no `limit`).

Edit a case by hand; `go test ./internal/mcpx/protocol/` says which hash is
wrong and what it should be.
