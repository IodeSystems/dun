# Test plan: st_1m9k39vyh05p7erwewcq1g

gofmt -w restores the trailing newline gofmt requires on both test files; the check confirms the last byte is a newline.

```sh
set -e
gofmt -w internal/acp/systemprompt_test.go cmd/dun/rules_text_test.go
for f in internal/acp/systemprompt_test.go cmd/dun/rules_text_test.go; do
  last=$(tail -c 1 "$f" | od -An -c | tr -d ' ')
  [ "$last" = "\\n" ] || { echo "$f: MISSING trailing newline (last byte: $last)"; exit 1; }
  echo "$f: ok"
done
```
