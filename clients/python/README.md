# dun_mcp

Call the MCP servers of a dun session from Python. Stdlib only, Python 3.9+, sync.
Wire protocol: `docs/mcpx-protocol.md`.

```python
from dun_mcp.servers import github          # typed bindings, generated on first import
r = github.search_repos(query="dun")        # dict if the tool has an outputSchema, else Result

import dun_mcp
dun_mcp.servers()                           # [{"id": "github", "state": "running", ...}]
dun_mcp.tools("github")                     # [{"name": ..., "input_schema": ..., "hash": ...}]
res = dun_mcp.call("github", "search_repos", query="dun")   # untyped; always a Result
res.text, res.structured, res.content, res.files, res.stale, res.hash
dun_mcp.call("playwright", "screenshot", timeout=300)  # files: the session's mcp-out (out_dir: a host path in the workspace)
```

`from dun_mcp.servers import x` takes the module name: a server id with `-`, `.` or
another byte Python names cannot hold has `_` there (`my-server` is `my_server`), a
reserved name gets `_` after it. Over dund (no module on the path) the import asks
`mcp.bindings` for the id `x`, else for the one listed server whose module is `x`.

Connection: `DUN_CTL` (+ `DUN_SESSION_TOKEN`, `DUN_SESSION`) when set, never falling
back; else dund's mcp socket (`DUN_MCP_SOCK`, or `$DUN_HOME/mcp.sock`) with
`DUN_MCP_TOKEN`; else `NoSocket`.

Errors: `McpError` (`.code`, `.data`) with subclasses `NeedsLogin`, `UnknownServer`,
`UnknownTool`, `ToolOff`, `InvalidArgs`, `Stale`, `Timeout`, `NotAllowed`,
`Unavailable`, `Upstream`, `TooLarge`, `Internal`, `BadRequest`, `NoSocket`, and
`ToolError` (the tool ran and set `isError`; `.result` holds the Result).
A stale binding that still ran warns once per tool.

Tests: `python3 -I -m unittest discover -s tests -t .` from this directory.
