# Test plan: st_1ma61mkr75smg1qswhmyjz

What the change is, and that it is the shape the spec names. The proof's wait
is keyed on the file's path with a named bound (`changeWait`); the content /
By / version assertions stay at the call site; the notifications a wait passes
over are kept for the next reader rather than dropped; and the gateway side
(`fshub.go`, `files.go`) is untouched — the empty-content change is
i_1ma5qdh4k23px6gjg1v9sh, reported elsewhere, not papered over here.

```sh produces=shape.log inputs=internal/acpgw/files_test.go,internal/acpgw/fshub.go,internal/acpgw/files.go
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
rc=0
{
echo "== gofmt on the changed file (empty means clean)"
gofmt -l internal/acpgw/files_test.go
echo "== go vet"
if ! go vet ./internal/acpgw > /tmp/zzvet.log 2>&1; then rc=1; fi
head -20 /tmp/zzvet.log
echo "== the proof's shape: the wait is keyed on the path, with a named bound"
grep -n 'changedFor\|changeWait\|f\.skipped\|f\.extra(' internal/acpgw/files_test.go
echo "== the old head-of-channel judgement is gone from the proof"
if grep -n 'f\.changed("the outside change")' internal/acpgw/files_test.go; then rc=1; fi
echo "== the content assertion is still at the call site"
grep -n 'from outside' internal/acpgw/files_test.go
echo "== the gateway side is untouched: the empty-content change is not fixed here"
if [ -n "$(git diff --name-only -- internal/acpgw/fshub.go internal/acpgw/files.go)" ]; then rc=1; fi
git diff --stat -- internal/acpgw/
echo "rc=$rc"
} > "$OUT/shape.log" 2>&1
cat "$OUT/shape.log"
exit $rc
```

The spec's When clause: the suite runs at once under load. Thirty reps of
`TestFsProxy` (6 processes × `-count=5`) beside sixteen CPU spinners, through
the gate's own `tools/parallel.sh`. This block is red exactly when a rep
failed, so a reproduction shows here and its text below; green means the
proof held under the load the gate runs.

```sh produces=load.log inputs=internal/acpgw/files_test.go
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
s=$(date +%s)
steps=()
for i in 1 2 3 4 5 6; do
  steps+=("go test ./internal/acpgw -run '^TestFsProxy\$' -count=5 -timeout 300s -v")
done
# CPU load beside them: the declared gate runs ~15 concurrent steps, most of
# them CPU-heavy.
for i in 1 2 3 4 5 6 7 8; do
  steps+=("for j in 1 2; do ( while [ \$SECONDS -lt 120 ]; do :; done ) & done; wait")
done
tools/parallel.sh "${steps[@]}" > "$OUT/load.log" 2>&1
rc=$?
echo "parallel.sh rc=$rc elapsed=$(( $(date +%s) - s ))s" | tee -a "$OUT/load.log"
echo "reps run:    $(grep -cE '^=== RUN   TestFsProxy$' "$OUT/load.log")" | tee -a "$OUT/load.log"
echo "reps passed: $(grep -cE '^--- PASS: TestFsProxy' "$OUT/load.log")" | tee -a "$OUT/load.log"
echo "reps failed: $(grep -cE '^--- FAIL: TestFsProxy' "$OUT/load.log")" | tee -a "$OUT/load.log"
echo "== every failing line the log holds" | tee -a "$OUT/load.log"
grep -nE 'files_test\.go:[0-9]+:' "$OUT/load.log" | head -40 | tee -a "$OUT/load.log"
echo "== any failure shape at all" | tee -a "$OUT/load.log"
grep -nE 'no the |extra message|panic|DATA RACE' "$OUT/load.log" | head -20 | tee -a "$OUT/load.log"
exit $rc
```

The spec's And clause, exercised rather than asserted: a notification that is
not this file's change sits at the head of the shared channel and is waited
past — kept for the next reader, not dropped — and a change for the path that
carries no content is returned as it is, so it is the call site's content
assertion that fails.

```sh produces=and.log inputs=internal/acpgw/files_test.go
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
{
echo "== the two clauses the spec's And needs, named in the test"
sed -n '/func TestFsDeskChangedFor/,/^}/p' internal/acpgw/files_test.go | grep -n 'Fatalf\|changedFor\|skipped'
} > "$OUT/and.log" 2>&1
cat "$OUT/and.log"
go test ./internal/acpgw -run '^TestFsDeskChangedFor$' -count=3 -v 2>&1 | tee -a "$OUT/and.log"
exit ${PIPESTATUS[0]}
```
