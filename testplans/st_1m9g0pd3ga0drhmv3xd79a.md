# Test plan: st_1m9g0pd3ga0drhmv3xd79a

## The proof tests, run

`TestTestListCoversNonGoCorpus` (the spec's named proof): the entry point exits 0 on the real checkout, every stdout line is one of the three listing shapes, names are unique, and `examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag` — the Python test the delta names — appears under its own name. When `mobile/node_modules/.bin/jest` is absent the TypeScript half logs a clear message and the test still passes (repo convention for optional toolchains). `TestTestListDegradesWhenToolchainsMissing`: with python3 off PATH the listing still exits 0, says so on stderr, and stdout holds only Go identifiers.

```sh produces=test.log inputs=tools/testlist/main.go,tools/testlist/main_test.go
set -e
go test -count=1 -v ./tools/testlist/ 2>&1 | tee "$OUT/test.log"
grep -q '^--- PASS: TestTestListCoversNonGoCorpus' "$OUT/test.log"
grep -q '^--- PASS: TestTestListDegradesWhenToolchainsMissing' "$OUT/test.log"
```

## The listing over the real checkout, shape and content

`go run ./tools/testlist` on the actual tree: exit 0; every stdout line is a test name in one of the three shapes (no `ok`/`FAIL`/`?` status lines, no non-test paths); all names unique; and the Python test the delta names — `examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag` — is listed under its own name. Stderr (toolchain notes) is shown but never pollutes stdout.

```sh produces=listing.txt,listing.err inputs=tools/testlist/main.go
set -e
go run ./tools/testlist > "$OUT/listing.txt" 2> "$OUT/listing.err"
# exit 0 above (set -e). Now shape assertions on the real checkout:
total=$(wc -l < "$OUT/listing.txt")
# every line is one of the three shapes: bare Go ident, python node-id, mobile jest path
shaped=$(grep -cE '^([A-Za-z_][A-Za-z0-9_]*|examples/.+\.py::[A-Za-z_][A-Za-z0-9_]*::[A-Za-z_][A-Za-z0-9_]*|mobile/test/.+\.test\.tsx?)$' "$OUT/listing.txt")
if [ "$shaped" != "$total" ]; then echo "FAIL: $((total-shaped)) line(s) are not test names"; grep -nvE '^([A-Za-z_][A-Za-z0-9_]*|examples/.+\.py::[A-Za-z_][A-Za-z0-9_]*::[A-Za-z_][A-Za-z0-9_]*|mobile/test/.+\.test\.tsx?)$' "$OUT/listing.txt" | head; exit 1; fi
# names unique
dupes=$(sort "$OUT/listing.txt" | uniq -d)
if [ -n "$dupes" ]; then echo "FAIL: duplicate names:"; echo "$dupes"; exit 1; fi
# the named Python test appears under its own name
grep -qxF 'examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag' "$OUT/listing.txt"
# at least one Python test listed
pyn=$(grep -c '^examples/.*\.py::' "$OUT/listing.txt")
echo "listing: $total names, $pyn python, $(grep -c '^mobile/test/' "$OUT/listing.txt" || true) mobile"
cat "$OUT/listing.err"
```

## `make test-list` runs the same listing

The convenience target the task names runs the entry point (`go run ./tools/testlist`), exits 0, and its stdout is the same listing: names unique, the named Python test present.

```sh produces=make-list.txt inputs=Makefile
set -e
make test-list > "$OUT/make-list.txt"
total=$(wc -l < "$OUT/make-list.txt")
pyn=$(grep -c '^examples/.*\.py::' "$OUT/make-list.txt" || true)
echo "make test-list: $total names, $pyn python"
grep -qxF 'examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag' "$OUT/make-list.txt"
```

## Line-count drift check

Block 2 saw 3508 names via `go run`, block 3 saw 3509 via `make test-list`. This block reruns both back-to-back and diffs the sorted listings, and checks the Go section against a plain `go test ./... -list .` — a listing that drifts run to run is a bug, not noise.

```sh produces=a.txt,b.txt
set -e
go run ./tools/testlist > "$OUT/a.txt" 2>/dev/null
make test-list > "$OUT/b.txt" 2>/dev/null
echo "go run: $(wc -l < $OUT/a.txt)  make: $(wc -l < $OUT/b.txt)"
sort "$OUT/a.txt" > "$OUT/a.sorted"; sort "$OUT/b.txt" > "$OUT/b.sorted"
diff "$OUT/a.sorted" "$OUT/b.sorted" || true
# and against a plain go listing of the same moment, for ground truth
go test ./... -list . 2>/dev/null | grep -E '^[A-Za-z_][A-Za-z0-9_]*$' | sort -u > "$OUT/gosorted"
sort -u "$OUT/a.txt" > "$OUT/a.uniq"
comm -23 "$OUT/gosorted" "$OUT/a.uniq" | head -5 || true
```
