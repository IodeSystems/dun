# Test plan: st_1m9q4bkyaee5kdk01x1zkz

## gofmt-clean tree and the Close proof test pass

`internal/harness/servers_close_test.go` shipped without a trailing newline; `gofmt -l` lists it and `TestTreeIsGofmtClean` (the tree gate) fails. This block runs the toolchain's `gofmt -w` on the file, asserts `gofmt -l` lists nothing for it, then runs the proof test `TestClose_KillsServersStillStarting` and the tree gate `TestTreeIsGofmtClean`.

```sh
set -e
# The reviewer's finding: servers_close_test.go has no trailing newline, so
# gofmt -l lists it and TestTreeIsGofmtClean fails. Format it with the
# toolchain's gofmt and prove the file (and the tree gate) are clean.
GOROOT_BIN="$(go env GOROOT)/bin"
"$GOROOT_BIN/gofmt" -w internal/harness/servers_close_test.go
if [ -n "$("$GOROOT_BIN/gofmt" -l internal/harness/servers_close_test.go)" ]; then
  echo "FAIL: gofmt still lists internal/harness/servers_close_test.go"
  exit 1
fi
echo "gofmt clean: internal/harness/servers_close_test.go"
go test ./internal/harness/ -run 'TestClose_KillsServersStillStarting' -count=1 -v
go test ./fmtcheck/ -run 'TestTreeIsGofmtClean' -count=1 -v
```
