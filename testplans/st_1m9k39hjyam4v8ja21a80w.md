# Test plan: st_1m9k39hjyam4v8ja21a80w

U1: does acp-go-sdk v0.20.0 declare a SystemPrompt field on NewSessionRequest / LoadSessionRequest / SessionCapabilities? Answered by `go doc` on each type plus a case-insensitive grep for `systemPrompt` across the module's Go sources (module cache at $GOMODCACHE).

```sh
set -e
SDK=$(go env GOMODCACHE)/github.com/coder/acp-go-sdk@v0.20.0
{
echo "== go doc types =="
for t in NewSessionRequest NewSessionResponse LoadSessionRequest LoadSessionResponse SessionCapabilities AgentCapabilities PromptCapabilities; do
  echo "--- acp.$t"
  go doc github.com/coder/acp-go-sdk.$t
done
echo "== grep systemPrompt in module =="
grep -rn -i 'systemprompt' "$SDK" --include='*.go' || echo "(no match)"
} > "$OUT/systemprompt-surface.txt" 2>&1
cat "$OUT/systemprompt-surface.txt"
```
