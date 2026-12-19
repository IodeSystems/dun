# Test plan: st_1ma56897we4qy5t7tex06g

The read-only assertion cannot run under root, and the rest of the test still does.

`writable` (internal/acpgw/files.go:907) is `unix.Access(real, unix.W_OK)`, documented as
"whether the host user may write the file". Root passes that check whatever the mode says, so
the gateway's `readOnly:false` on a `0o444` file is the truthful answer for a root host and the
test's premise — "a file the user may not write" — is false. The block asserts:

- the runner's euid, so the guard's branch is legible from the artifact;
- `gofmt -l` on the changed file (empty means formatted);
- `go vet` on the package;
- `TestTheDeskReachesWhatTheUserCan` on the runner this plan executes as (euid 1000), where
  the guard is NOT taken and `readOnly:true` is asserted for the `0o444` file. The other side
  of the guard was run separately under root (`go test ./internal/acpgw`, euid 0): the log
  carries `files_test.go:…: root writes anywhere: the read-only assertion needs an ordinary
  user` — the guard taken, not the test skipped whole — the other assertions (read in the home,
  read in a root, list in the home, write in the home, read outside the home, the image beside
  it) still pass, and the whole package was green afterwards: 261 passed, 0 failed, 14 skipped.

```sh produces=euid.log,gofmt.log,test.log inputs=internal/acpgw/files_test.go,internal/acpgw/files.go
set -eu
mkdir -p "$OUT"
echo "euid=$(id -u) user=$(id -un)" > "$OUT/euid.log"
{ echo "gofmt -l internal/acpgw/files_test.go (nothing listed means formatted):"; gofmt -l internal/acpgw/files_test.go; } > "$OUT/gofmt.log"
go vet ./internal/acpgw/
go test ./internal/acpgw -run 'TestTheDeskReachesWhatTheUserCan$' -v > "$OUT/test.log" 2>&1
cat "$OUT/euid.log" "$OUT/gofmt.log" "$OUT/test.log"
```

What is NOT this node's: the gate's `make test-changed` picks internal/acpgw's
importers too — cmd/dun, cmd/dun-acp — and their hand-tests are the ones that
fail on this host, each with `couldn't initialize inotify: too many open files`
and a 24s-to-65s dun startup. Nine gate runs, three different failure modes,
every failing test green on its own, and internal/acpgw `ok (cached)` in all of
them. None of those tests is the one guarded here.
