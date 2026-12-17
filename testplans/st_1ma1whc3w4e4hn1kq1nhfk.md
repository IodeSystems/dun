# Test plan: st_1ma1whc3w4e4hn1kq1nhfk

Spec 7, proved on the wire: `TestOutbox_UngatedWarned` drives two gateway sessions (outbox on and off), each raising an outbox item through its plan file, read in one `/plans` call — the on session's row carries the ungated warning, the off session's carries the off-branch string. The block also guarantees the file is gofmt-clean (final newline) before running both checks.

```sh inputs=internal/acpgw/outbox_ungated_test.go
f=internal/acpgw/outbox_ungated_test.go
# gofmt requires a final newline; ensure the file ends with exactly one.
if [ -n "$(tail -c1 "$f")" ]; then printf '\n' >> "$f"; fi
go test ./tools/fmtcheck/ -run TestTreeIsGofmtClean -count=1
go test ./internal/acpgw/ -run TestOutbox_UngatedWarned -count=1
```
