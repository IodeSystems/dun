# Test plan: st_1macsrr8ndmz6j9428z41s

Reproduce the hand-off invocation exactly (`go test ./internal/harness/ -run '^TestArtifactChatSpawnsSubagentOwnedByParent$' -count=1 -v`) and capture the full log, including git state, to see whether `[setup failed]` reproduces or was transient.

```sh produces=hand-off-repro.log
go version > "$OUT/hand-off-repro.log" 2>&1; echo "TMPDIR=$TMPDIR HOME=$HOME PWD=$(pwd)" >> "$OUT/hand-off-repro.log"; git log --oneline -5 >> "$OUT/hand-off-repro.log" 2>&1; git status --short >> "$OUT/hand-off-repro.log" 2>&1
set -o pipefail
go test ./internal/harness/ -run '^TestArtifactChatSpawnsSubagentOwnedByParent$' -count=1 -v 2>&1 | tee -a "$OUT/hand-off-repro.log"
status=${PIPESTATUS[0]}
echo "GO_TEST_EXIT=$status" >> "$OUT/hand-off-repro.log"
test "$status" -eq 0
```

Run the hand-off filter unanchored five times plus `go vet ./internal/harness/` to check whether `[setup failed]` is repeatable or a transient setup fault.

```sh produces=repeat-summary.log
set -o pipefail
pass=0; fail=0
for i in 1 2 3 4 5; do
  if go test ./internal/harness/ -run TestArtifactChatSpawnsSubagentOwnedByParent -count=1 > "$OUT/repeat-$i.log" 2>&1; then pass=$((pass+1)); echo "run $i PASS"; else fail=$((fail+1)); echo "run $i FAIL"; cat "$OUT/repeat-$i.log"; fi
done
echo "pass=$pass fail=$fail" | tee "$OUT/repeat-summary.log"
go vet ./internal/harness/ >> "$OUT/repeat-summary.log" 2>&1; echo "vet_exit=$?" >> "$OUT/repeat-summary.log"
test "$fail" -eq 0
```

Run the hand-off test with a fresh GOCACHE to rule out a cold-cache/setup fault on a fresh tree.

```sh produces=cold-cache.log
export GOCACHE="$OUT/gocache"; export GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
set -o pipefail
go test ./internal/harness/ -run '^TestArtifactChatSpawnsSubagentOwnedByParent$' -count=1 -v > "$OUT/cold-cache.log" 2>&1
status=$?
cat "$OUT/cold-cache.log"
echo "cold_cache_exit=$status" >> "$OUT/cold-cache.log"
test "$status" -eq 0
```
