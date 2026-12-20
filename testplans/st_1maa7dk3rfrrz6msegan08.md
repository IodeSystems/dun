# Test plan: st_1maa7dk3rfrrz6msegan08

DECLARATION RECORD ONLY — NOT VERIFICATION. This file records the exact
operator declaration below and the raw argv it declares. It does not
exercise dun.test.run surface dispatch (surface=desk/go/nope) and must not
be attested as proof of it; that verification is gated on the operator
granting the property, then running dun.test.run from a fresh desk tree.
The repo-side work for this node is tools/testlist's desk listing, proved
by TestDeskSectionListsTestFilesOnly and TestTestListCoversNonGoCorpus
(plus TestTestListDegradesWhenToolchainsMissing, which the desk
file-walk section updated).

Declaration (operator act, NOT a repo commit and NOT applied by this plan):
`aw4 project property dun --class test_suite --config '<JSON below>'`, with

```json
{"argv":["go test ./..."],"list":["go test ./... -list .*"],"timeout_seconds":600,"surfaces":{"go":{"argv":["go test ./..."],"list":["go test ./... -list .*"],"timeout_seconds":600},"desk":{"argv":["sh","-c","TZ=UTC exec pnpm run test"],"dir":"desk","timeout_seconds":600}}}
```

Block 1 proves only the raw desk argv on a fresh tree (install-if-missing
precondition, then `TZ=UTC pnpm run test` from `desk/`), and restores a
fresh tree afterwards. It does NOT exercise `dun.test.run` surface dispatch:
that is verified by dev tool calls (`dun.test.run surface=desk|go|nope`)
only after the operator applies the declaration above. Block 2 parses the
JSON code block above — the single copy of the declaration in this file —
and checks it (fields, `dir=desk`, `TZ=UTC` in argv, desk has no
`list`/`report`) against `desk/package.json`; it likewise does not apply
the property, and it checks no second embedded copy that could drift
from the JSON above.

```sh produces=desk-test.log inputs=desk/package.json,desk/pnpm-lock.yaml
set -euo pipefail
# Fresh desk tree: start with no node_modules.
rm -rf desk/node_modules
test ! -d desk/node_modules || { echo "desk/node_modules still present after rm"; exit 1; }
# Install-if-missing precondition (not part of the surface argv):
if [ ! -d desk/node_modules ]; then
  echo "node_modules absent: installing (frozen lockfile)"
  (cd desk && pnpm install --frozen-lockfile)
fi
test -d desk/node_modules || { echo "install-if-missing left no node_modules"; exit 1; }
# The exact desk surface argv, run from dir=desk:
(cd desk && TZ=UTC exec pnpm run test) 2>&1 | tee "$OUT/desk-test.log"
grep -Eq 'Test Files.*passed' "$OUT/desk-test.log" || { echo "no vitest summary found"; exit 1; }
# Restore a fresh tree so the post-declaration dun.test.run verification
# starts from the same absent-node_modules state, not this run's install.
rm -rf desk/node_modules
test ! -d desk/node_modules || { echo "fresh-tree restore failed"; exit 1; }
echo "desk vitest green on fresh tree; fresh tree restored"
```

```sh produces=declaration-check.log inputs=desk/package.json,desk/vite.config.ts,testplans/st_1maa7dk3rfrrz6msegan08.md
set -euo pipefail
python3 - <<'PY' 2>&1 | tee "$OUT/declaration-check.log"
import json, pathlib, re, sys
plan = pathlib.Path("testplans/st_1maa7dk3rfrrz6msegan08.md").read_text()
m = re.search(r"```json\n(.*?)```", plan, re.S)
if not m:
    print("DECLARATION MISSING: no json block in this plan"); sys.exit(1)
try:
    decl = json.loads(m.group(1))
except json.JSONDecodeError as e:
    print(f"DECLARATION INVALID JSON: {e}"); sys.exit(1)
def fail(msg):
    print(f"DECLARATION MISMATCH: {msg}"); sys.exit(1)
if decl.get("argv") != ["go test ./..."]: fail(f"top argv {decl.get('argv')!r}")
if decl.get("list") != ["go test ./... -list .*"]: fail(f"top list {decl.get('list')!r}")
if decl.get("timeout_seconds") != 600: fail(f"top timeout {decl.get('timeout_seconds')!r}")
surfaces = decl.get("surfaces", {})
if set(surfaces) != {"go", "desk"}: fail(f"surfaces {sorted(surfaces)} != ['desk', 'go']")
go = surfaces["go"]
if go.get("argv") != ["go test ./..."] or go.get("list") != ["go test ./... -list .*"] or go.get("timeout_seconds") != 600: fail(f"go surface {go!r}")
if "dir" in go: fail("go surface must not set dir")
desk = surfaces["desk"]
if desk.get("argv") != ["sh", "-c", "TZ=UTC exec pnpm run test"]: fail(f"desk argv {desk.get('argv')!r} (TZ=UTC must ride in argv; CommandConfig has no Env field)")
if desk.get("dir") != "desk": fail(f"desk dir {desk.get('dir')!r} != 'desk'")
if desk.get("timeout_seconds") != 600: fail(f"desk timeout {desk.get('timeout_seconds')!r}")
if "list" in desk: fail("desk must have no list (vitest list: 1481 lines / 1358 unique)")
if "report" in desk: fail("desk must have no report")
pkg = json.loads(pathlib.Path("desk/package.json").read_text())
if pkg.get("scripts", {}).get("test") != "vitest run": fail(f"desk package.json test script {pkg.get('scripts', {}).get('test')!r} != 'vitest run'")
if not pathlib.Path("desk/vite.config.ts").is_file(): fail("desk/vite.config.ts missing")
print("declaration record matches feasibility ruling; desk package.json test=vitest run")
PY
```

Repo-side format/vet check for the tools/testlist desk-listing change (not surface-dispatch verification).

```sh inputs=tools/testlist/main.go,tools/testlist/main_test.go
set -euo pipefail
test -z "$(gofmt -l tools/testlist/)" || { echo "gofmt unformatted:"; gofmt -l tools/testlist/; exit 1; }
go vet ./tools/testlist/
echo "gofmt clean; go vet ./tools/testlist/ ok"
```
