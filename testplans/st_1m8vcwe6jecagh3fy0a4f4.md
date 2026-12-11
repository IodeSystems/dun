# Test plan: st_1m8vcwe6jecagh3fy0a4f4

The two named composition tests prove the scripted default.

`TestMCPModeDefaultScripted` — a session with a configured MCP
server whose mode is unset resolves to scripted mode (Scripted,
from the default scope), the server is reachable via mcpx (`mcp.tools`
lists its five tools), the system prompt carries the metadata line
`- fake (5 tools): Fake tools for mcpx tests` with no direct mark, and
no `fake__*` tool appears in the model's tool list.

`TestMCPModeEditorACPDefaultScripted` — an editor offer applied to a
session maps and connects the server, and its first configuration
resolves to scripted: `ServerState.Mode == Scripted`, and its
tool ("search") is absent from the model's tool list.

Both must pass; a FAIL line fails the block.

```sh inputs=internal/harness/modedefault_test.go
cd "$CHECKOUT"
go test ./internal/harness/... -run 'TestMCPModeDefaultScripted|TestMCPModeEditorACPDefaultScripted' -v -count=1 > "$OUT/out.log" 2>&1
rc=$?
grep -E '^(=== RUN|--- (PASS|FAIL)|ok|FAIL)' "$OUT/out.log"
cat "$OUT/out.log"
exit $rc
```
