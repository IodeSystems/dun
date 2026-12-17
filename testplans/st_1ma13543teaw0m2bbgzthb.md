# Test plan: st_1ma13543teaw0m2bbgzthb

Every changed file is gofmt-clean (the tree guard `TestTreeIsGofmtClean` demands it): `gofmt -w` them and prove `gofmt -l` lists nothing.

```sh produces=fmt.log
set -e
GOFMT=$(command -v gofmt || echo "$(go env GOROOT)/bin/gofmt")
FILES="cmd/dun/clear_test.go cmd/dun/signal_test.go cmd/dun/turnstate.go internal/harness/autoturn.go internal/harness/harness.go internal/harness/signal.go internal/harness/signal_test.go internal/harness/tools.go internal/harness/byhand.go internal/harness/byhand_test.go internal/harness/direct_test.go internal/harness/files_test.go internal/harness/memoryctl_test.go internal/harness/modedefault_test.go internal/harness/mcpctl_test.go internal/harness/profiles_test.go internal/harness/legacy_wire_test.go proto/events.go proto/turnstate.go"
"$GOFMT" -w $FILES
"$GOFMT" -l $FILES > "$OUT/fmt.log"
test ! -s "$OUT/fmt.log"
echo "gofmt: all changed files clean after -w" >> "$OUT/fmt.log"
cat "$OUT/fmt.log"
```

The `dun` binary fixture is rebuilt (the `cmd/dun` tests refuse a fixture older than the sources they exercise, and this change touched them).

```sh produces=fixtures.log
set -e
make test-fixtures > "$OUT/fixtures.log" 2>&1 || { tail -30 "$OUT/fixtures.log"; exit 1; }
tail -3 "$OUT/fixtures.log"
```

The changed packages pass: the harness package (whose tool-list tests now carry `signal_state`) and `cmd/dun` (whose `TestSignaledStateKeysTheIdleDecision` is the spec's proof — the signaled state records on the turn, the idle decision keys on it, and `waiting_on_other` is not reported idle).

```sh produces=tests.log
set -e
make test-pkg P=./internal/harness/... > "$OUT/tests.log" 2>&1 || { grep -E '^( *--- FAIL|^FAIL|^ok)' "$OUT/tests.log" | head -60; exit 1; }
make test-pkg P=./cmd/dun/... >> "$OUT/tests.log" 2>&1 || { grep -E '^( *--- FAIL|^FAIL|^ok)' "$OUT/tests.log" | head -60; exit 1; }
grep -E '^ok' "$OUT/tests.log"
```
