# Test plan: st_1m9grswjmb9cze9e5m830a

## Whole package green: checker self-tests + module-wide gate

Runs `go test ./internal/composition/ -v`. Includes `TestCompositionCoverage`
(the module-wide gate) and the synthetic self-tests that pin each leg of the
rule on parsed-from-string sources: an asserted+tested pair passes; an
unasserted pair fails; an assertion whose interface is never touched by a
real-type test fails; signature mismatches and same-package pairs are not
cross-package; promoted methods and embedded interfaces satisfy.

```sh produces=pkg.log inputs=internal/composition/checker.go,internal/composition/doc.go,internal/composition/composition_test.go,internal/composition/testdata/baseline.txt
set -e
cd "$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
go test ./internal/composition/ -count=1 -v 2>&1 | tee "$OUT/pkg.log" | tail -30
grep -c -- "--- PASS" "$OUT/pkg.log" >/dev/null
```

## The gate can fail: empty baseline ⇒ TestCompositionCoverage fails

Empties `internal/composition/testdata/baseline.txt` (restored by a trap, so
the checkout is unchanged afterwards) and reruns the gate. With no
baseline entries the existing pairs — including the unasserted incident
shape — must be reported as violations and the test must exit non-zero. A
gate that cannot fail proves nothing.

```sh produces=empty.log,counts.txt inputs=internal/composition/checker.go,internal/composition/composition_test.go,internal/composition/testdata/baseline.txt
set -e
B=internal/composition/testdata/baseline.txt
cp "$B" "$OUT/baseline.bak"
restore() { cp "$OUT/baseline.bak" "$B"; }
trap restore EXIT
: > "$B"
if go test ./internal/composition/ -run TestCompositionCoverage -count=1 > "$OUT/empty.log" 2>&1; then
  echo "GATE DID NOT FAIL with an empty baseline" | tee -a "$OUT/empty.log"
  exit 1
fi
grep -o 'unasserted\|untested' "$OUT/empty.log" | sort | uniq -c | tee "$OUT/counts.txt"
echo "--- gate FAILED as required (expected); baseline restored by trap"
```
