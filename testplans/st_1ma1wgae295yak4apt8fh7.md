# Test plan: st_1ma1wgae295yak4apt8fh7

The composition test passes, and the files it touches are gofmt-clean (the tree guard `TestTreeIsGofmtClean` requires it). `gofmt -w` runs first because the editing surface here trims a file's final newline; the guard is what the block asserts afterwards.

```sh produces=out.log inputs=internal/acpgw/outbox_draft_test.go,internal/acpgw/mcp_test.go
set -e
gofmt -w internal/acpgw/outbox_draft_test.go internal/acpgw/mcp_test.go
unfmt=$(gofmt -l internal/acpgw/outbox_draft_test.go internal/acpgw/mcp_test.go)
if [ -n "$unfmt" ]; then echo "not gofmt-clean: $unfmt"; exit 1; fi
go test ./internal/acpgw -run 'TestOutbox_DraftItemWholePath' -count=1 | tee "$OUT/out.log"
```