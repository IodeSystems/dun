# Test plan: st_1ma9x1twe2mg45w3hdzdky

The fmtcheck package passes: the new scoped test, the existing planted-file test, and the whole-tree guard (run with FMTCHECK_FILES unset).

```sh produces=fmtcheck.log inputs=tools/fmtcheck/fmtcheck_test.go
set -euo pipefail
go test ./tools/fmtcheck/ -count=1 -v -run 'TestScopedCheckFindsOnlyListedFiles|TestUnformattedFindsAPlantedFile|TestTreeIsGofmtClean' > "$OUT/fmtcheck.log" 2>&1
cat "$OUT/fmtcheck.log"
grep -q -- '--- PASS: TestScopedCheckFindsOnlyListedFiles' "$OUT/fmtcheck.log"
grep -q -- '--- PASS: TestUnformattedFindsAPlantedFile' "$OUT/fmtcheck.log"
grep -q -- '--- PASS: TestTreeIsGofmtClean' "$OUT/fmtcheck.log"
```

With a planted unformatted .go file in the changed set (BASE=HEAD), `LIST=1` still only lists packages, while `make test-changed` (via tools/test-changed.sh) fails and names the planted file — the scoped fmtcheck gate catching a changed file.

```sh produces=list.log,planted.log inputs=tools/test-changed.sh,tools/fmtcheck/fmtcheck_test.go
set -euo pipefail
planted=tools/fmtcheck/zzplanted.go
trap 'rm -f "$planted"' EXIT
printf 'package fmtcheck\n\nfunc  ZZPlanted( ) int { return 1 }\n' > "$planted"
# LIST=1 prints the package list and runs nothing, so the bad file does not fail it.
LIST=1 BASE=HEAD tools/test-changed.sh > "$OUT/list.log" 2>&1
cat "$OUT/list.log"
grep -q '^  tools/fmtcheck$' "$OUT/list.log"
# The real run scopes fmtcheck to the changed files and fails naming the planted one.
if BASE=HEAD REPEAT=0 tools/test-changed.sh > "$OUT/planted.log" 2>&1; then
  echo "expected test-changed to fail on the planted unformatted file" >&2
  cat "$OUT/planted.log"
  exit 1
fi
cat "$OUT/planted.log"
grep -q 'not gofmt-clean' "$OUT/planted.log"
grep -q 'zzplanted.go' "$OUT/planted.log"
```

With no planted file, the same changed set (BASE=HEAD, REPEAT=0) passes: the scoped fmtcheck run over the clean changed .go files is green.

```sh produces=clean.log inputs=tools/test-changed.sh,tools/fmtcheck/fmtcheck_test.go
set -euo pipefail
test ! -e tools/fmtcheck/zzplanted.go
BASE=HEAD REPEAT=0 tools/test-changed.sh > "$OUT/clean.log" 2>&1
cat "$OUT/clean.log"
grep -q '^  tools/fmtcheck$' "$OUT/clean.log"
grep -q '^ok.*tools/fmtcheck' "$OUT/clean.log"
```

A stale `FMTCHECK_FILES` from the caller naming only a clean file does not mask a planted unformatted changed file: tools/test-changed.sh unsets it and recomputes the scoped set from the changed files.

```sh produces=stale.log inputs=tools/test-changed.sh,tools/fmtcheck/fmtcheck_test.go
set -euo pipefail
planted=tools/fmtcheck/zzplanted.go
trap 'rm -f "$planted"' EXIT
printf 'package fmtcheck\n\nfunc  ZZPlanted( ) int { return 1 }\n' > "$planted"
# A stale FMTCHECK_FILES naming only a clean file must not scope the run:
# the script unsets it and recomputes from the changed set.
if FMTCHECK_FILES=tools/fmtcheck/fmtcheck_test.go BASE=HEAD REPEAT=0 tools/test-changed.sh > "$OUT/stale.log" 2>&1; then
  echo "expected test-changed to fail despite the stale FMTCHECK_FILES" >&2
  cat "$OUT/stale.log"
  exit 1
fi
cat "$OUT/stale.log"
grep -q 'zzplanted.go' "$OUT/stale.log"
```

`bin/pre-commit.sh` exits 0 on this tree: gofmt of the changed Go files, build, vet, and `make test-changed` against origin/dev.

```sh produces=precommit.log
set -eu
bin/pre-commit.sh > "$OUT/precommit.log" 2>&1
tail -n 25 "$OUT/precommit.log"
grep -q '^pre-commit: ok$' "$OUT/precommit.log"
```
