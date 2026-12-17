# Test plan: st_1ma1wgrbwb73gzycajyd87

The tree guard (tools/fmtcheck TestTreeIsGofmtClean) requires every .go file to be gofmt-clean; internal/acpgw/outbox_rules_test.go arrived without a trailing newline. This block gofmt's the file, shows the final bytes end in a newline, and reruns the guard plus both tests this node delivers.

```sh produces=out.log
{
gofmt -w internal/acpgw/outbox_rules_test.go
tail -c 20 internal/acpgw/outbox_rules_test.go | od -c | tail -3
go test ./tools/fmtcheck/ -run 'TestTreeIsGofmtClean|TestUnformattedFindsAPlantedFile' -count=1
go test ./internal/acpgw/ -run TestOutbox_RulesNamedToolOnTheWire -count=1
go test ./internal/outbox/ -run TestGate_NoHomeKeepsNoApprovals -count=1
} > "$OUT/out.log" 2>&1
```

The local gate before a merge: `make test-changed` — the packages changed vs main (internal/acpgw, internal/outbox) and their importers, with the fixtures built alongside, and the new/changed tests rerun at -count=5 to meet a flake. The disk line first: an earlier session on this node hit linker "no space left on device" builds, so the run shows the free space it had.

```sh produces=out.log inputs=internal/acpgw/outbox_rules_test.go,internal/outbox/outbox_test.go
set -e
{
df -h .
make test-changed
} > "$OUT/out.log" 2>&1
```
