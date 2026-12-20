# Test plan: st_1maa4hrfm3g9et7sv9yqtm

# Research: correct desk vitest invocation for a dun.test.run surface

Probe 1: toolchain, install state, config, and test-file inventory on this checkout. Fails if node/pnpm are missing — that absence is itself the install precondition finding.

```sh produces=probe1.log
set -euo pipefail
exec > >(tee "$OUT/probe1.log") 2>&1
echo "pwd=$(pwd)"
node --version
pnpm --version
npx --version
ls -ld desk/node_modules desk/node_modules/.bin/vitest || echo "desk/node_modules ABSENT"
ls desk/vite.config.ts desk/package.json desk/pnpm-lock.yaml
echo "test files: $(find desk/src \( -name '*.test.ts' -o -name '*.test.tsx' \) | wc -l)"
find desk/src \( -name '*.test.ts' -o -name '*.test.tsx' \) | sort
grep -n 'node_modules' .gitignore || echo "no node_modules rule in .gitignore"
git status --porcelain | head -20 || true
echo PROBE1-OK
```

Probe 2: vitest list output and the two candidate run forms (desk-dir `pnpm exec vitest run` vs repo-root `--root . --config desk/vite.config.ts`), timed, with git-status residue check. All output teed to probe2.log.

```sh produces=probe2.log
set -euo pipefail
exec > >(tee "$OUT/probe2.log") 2>&1
echo "== vitest version / list help =="
cd desk
./node_modules/.bin/vitest --version
./node_modules/.bin/vitest list --help 2>&1 | head -30 || true
./node_modules/.bin/vitest --help 2>&1 | grep -i -A2 -B2 'list' | head -40 || true
echo "== vitest list (desk dir, from package) =="
./node_modules/.bin/vitest list 2>&1 | head -40 || true
echo "list-exit:$?"
echo "== single file, desk dir: pnpm exec vitest run =="
time pnpm exec vitest run src/net.test.ts 2>&1 | tail -15
echo "== single file, repo root: desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts =="
cd ..
time desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts desk/src/net.test.ts 2>&1 | tail -15
echo "== residue =="
git status --porcelain | head -20; echo "status-lines:$(git status --porcelain | wc -l)"
echo PROBE2-OK
```

Probe 3: full desk suite from `desk/` with UNTRUNCATED output (failure headers retained), timing for the timeout basis, and `vitest list` counts run independently of the suite result. The suite is expected red on this base, so its exit is captured, not allowed to abort the block.

```sh produces=probe3.log
set -uo pipefail
exec > >(tee "$OUT/probe3.log") 2>&1
cd desk
echo "== full suite, desk dir: pnpm exec vitest run =="
suite_exit=0
suite_start=$(date +%s)
pnpm exec vitest run > /tmp/desk-full.log 2>&1 || suite_exit=$?
echo "suite-wall-seconds:$(( $(date +%s) - suite_start )) suite-exit:$suite_exit"
cat /tmp/desk-full.log
echo "== failing files/tests extracted from full log =="
sed -e 's/\x1b\[[0-9;]*m//g' /tmp/desk-full.log > /tmp/desk-full.clean.log
grep -n -E '^\s*FAIL\s' /tmp/desk-full.clean.log || echo "no FAIL header lines"
grep -n -E '❯|×|✗|AssertionError|Error:' /tmp/desk-full.clean.log | head -60 || true
grep -n -E 'Test Files|Tests ' /tmp/desk-full.clean.log | tail -5 || true
echo "== vitest list counts (independent of suite result) =="
./node_modules/.bin/vitest list > /tmp/desk-list.txt 2>/tmp/desk-list.err; echo "list-exit:$? lines:$(wc -l < /tmp/desk-list.txt) stderr-bytes:$(wc -c < /tmp/desk-list.err)"
echo "unique-lines:$(sort -u /tmp/desk-list.txt | wc -l) duplicate-lines:$(($(wc -l < /tmp/desk-list.txt) - $(sort -u /tmp/desk-list.txt | wc -l)))"
head -3 /tmp/desk-list.txt
echo "== residue =="
cd .. && git status --porcelain
echo PROBE3-OK
```

## Synthesis (research findings, measured on this checkout, base main@aa0587039 — branch 0 commits behind base; the two failing test bodies below are identical at main@53406fcb9: queue.test.tsx:381-387 and yourasks.test.tsx:192)

### Recommended declaration

- **Surface name:** `desk` (distinct from the Go surface; `dun.test.run --surface desk`).
- **Dir:** `desk/` — run with working directory `desk`, not the repo root.
- **Run argv (whole suite):** `pnpm exec vitest run`
  - Equivalent, less indirection: `pnpm run test` (package.json `"test": "vitest run"`).
  - Single file / name filter (for testplan blocks): `pnpm exec vitest run src/<path>.test.ts` and `pnpm exec vitest run -t "<name pattern>"`. File filters are paths **relative to `desk/`** (`src/net.test.ts`, never `desk/src/net.test.ts`).
- **Do NOT use the root-rooted form** `desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts desk/src/...` as the declared surface. It passes a single file (Probe 2: root-rooted `real 0m1.152s` vs desk-dir `real 0m2.018s`, both 1 passed — timing does not discriminate between the forms), and, since `desk/vite.config.ts` pins `cacheDir`/`fsModuleCachePath` via `import.meta.url` (its comment cites i_1ma2px1875e8ynah0hg8t5), it left no git residue beyond the testplan file in Probe 2 — but it is a workaround for testplan blocks running from the repo root, it reports paths as `desk/src/...`, and it bypasses `pnpm`'s resolution. The desk-dir form is what `Makefile:154-155` (`test-desk`) uses.
- **Timeout:** 600s for the surface. Measured full suite (Probe 3, three runs in this session): vitest `Duration 36.55s` / suite wall 38s, `Duration 34.11s` / wall 37s, and `Duration 39.35s` / wall 43s (last run is the one in the final rendered document). 600s gives >15x headroom for cold transform/import and slower CI; do not use a per-test-style bound — this is a process timeout. (Vitest's own per-test `testTimeout` default is separate and was not changed.)
- **Install precondition:** `pnpm install --frozen-lockfile` in `desk/`, run **before** the surface, exactly as `make test-desk` (Makefile:154-155) and `make desk` (Makefile:218-219) do. The surface argv itself must NOT run install: `pnpm exec vitest` fails if `desk/node_modules/.bin/vitest` is absent, and install needs the registry / pnpm store. If install was skipped, the refusal/error must say `cd desk && pnpm install --frozen-lockfile` (pnpm 10.34.9 / node v22.22.1 measured present in Probe 1; `desk/node_modules` was present here, so no install was needed to measure).
- **Typecheck is not part of the surface.** `make test-desk` (Makefile:155) runs `pnpm run typecheck` (`tsc -b && node scripts/must-fail.mjs`) before `pnpm run test`; a test surface should run vitest only, leaving typecheck to its existing gate.

### Vitest list output (`vitest list`, from `desk/`)

- Command: `./node_modules/.bin/vitest list` (or `pnpm exec vitest list`), exit 0, one test per stdout line, form:
  `src/attach.test.ts > classify > takes images only from agents that take them`
  i.e. `<path relative to desk/> > <describe suite(s)> > <test name>`.
- **Not listing-ready as-is:** names are not unique — Probe 3 measured `lines:1481 unique-lines:1358 duplicate-lines:123` (exit 0, 0 stderr bytes), and Probe 2 shows `src/attachlazy.test.ts > box` repeated many times (same file+suite, distinct `it` bodies with the same display name). The last segment is also free text, not a Go-style identifier. A `dun.test.list` consumer that takes every line verbatim (cf. `tools/testlist`'s contract in `tools/testlist/attestation_test.go`) would get duplicate, non-identifier names. Listing therefore needs a transform (e.g. de-duplicate / qualify by file+occurrence, or list files only) decided by the implementing node — this research pins the raw form only.
- `vitest list` accepts filters (`vitest list [...filters]`, `-t/--testNamePattern`); `--list` is not a `vitest run` flag.

### State of the suite on this base (not caused by this research)

Probe 3 (fixed: suite exit captured, full log catted, ANSI-stripped `FAIL` extraction, list counts independent of the suite result) ran the full suite from `desk/` three times with untruncated output. First run: `Test Files 2 failed | 141 passed (143)`, `Tests 2 failed | 1421 passed (1423)`, `Duration 36.55s` — this run identified both failures below. Second run: `Test Files 1 failed | 142 passed (143)`, `Tests 1 failed | 1422 passed (1423)`, `Duration 34.11s`. Third run (the one in the final rendered document): `Test Files 1 failed | 142 passed (143)`, `Tests 1 failed | 1422 passed (1423)`, `Duration 39.35s`, suite wall 43s. No change was made on this branch to desk code, so these are pre-existing. Probe 4 (below) reran each failing file individually:

1. **`src/yourasks/yourasks.test.tsx` > `one item` > "shows the words, the done when, the message, the resolution and what it led to; Accept goes to the host and archives it" — environment-gated on the system timezone, consistently failing here.** `AssertionError` at `yourasks.test.tsx:192:30`: expected `from your message at 15:02: ...` (fixture `at: "2026-12-18T15:02:00Z"`, line 26), received `07:02` locally. Cause: `clock()` in `desk/src/yourasks/yourasks.ts:302-305` formats with `Intl.DateTimeFormat` and no `timeZone`, so it uses the system zone; Probe 4 measured `TZ` unset, resolved zone `America/Los_Angeles` (PST, UTC-8). It failed in all three full runs and individually ambient (`exit:1`, 1 failed | 20 passed), and passed individually under `TZ=UTC` (`exit:0`, 21 passed). Gate: run with `TZ=UTC` (or pin the zone in the test/code) — not a product failure in UTC.
2. **`src/plans/queue.test.tsx` > "the phone's bar over Waiting on you" > "says how many wait, and nothing once none do (it said One at a time over All dun!)" — flaky, parallel-load timeout; not consistently failing.** First full run: `TestTimeoutError: Test timed out in 5000ms` at `queue.test.tsx:382:3` (the `await import("../phone/Phone")`), 5021ms. Second and third full runs: passed. Individually (Probe 4, final rerun): file run 1 `exit:0` (19 passed), run 2 `exit:0` (19 passed), single test with `-t` `exit:0` (classification line: `queue-run1=0 queue-run2=0 queue-single=0 yourasks-ambient=1 yourasks-TZUTC=0`). No environment gate was found; the failure is the 5000ms per-test timeout under 143-worker parallel load, not a deterministic defect.

Conclusion for the implementing node: a desk surface is not green on this base in an ambient (non-UTC) timezone — `yourasks` fails deterministically there and `queue` can time out under parallel load. Do not claim a green desk surface without either pinning `TZ=UTC` in the surface declaration or fixing those two tests; the 600s surface timeout does not address either (they are per-test / timezone issues).

### Refusal text (for the implementing node)

When a vitest block is given in repo-root form, refuse naming the correct form:
`run vitest from desk/: cd desk && pnpm exec vitest run <src/...path> [-t "<pattern>"] (after pnpm install --frozen-lockfile); do not use --root . --config desk/vite.config.ts or desk/src/... paths from the repo root`.

Probe 4: individual reruns of the two files Probe 3 identified. queue.test.tsx twice (and its single test with -t) to separate a consistently-failing file from a parallel-load timeout; yourasks.test.tsx ambient vs TZ=UTC, because its failure is 15:02Z rendered 07:02 locally (clock() in src/yourasks/yourasks.ts passes no timeZone, so it uses the system zone; the fixture at desk/src/yourasks/yourasks.test.tsx:26,192 expects 15:02). Final assertion: ambient yourasks fails and TZ=UTC passes — the block fails if that TZ discrimination does not hold.

```sh produces=probe4.log
set -euo pipefail
exec > >(tee "$OUT/probe4.log") 2>&1
cd desk
echo "== environment timezone =="
date; date -u; echo "TZ env: ${TZ:-<unset>}"
node -e 'console.log("resolvedTimeZone="+Intl.DateTimeFormat().resolvedOptions().timeZone)'
echo "== queue file, run 1 =="
q1_start=$(date +%s); q1_exit=0; pnpm exec vitest run src/plans/queue.test.tsx > /tmp/q1.log 2>&1 || q1_exit=$?; echo "queue-run1 exit:$q1_exit wall:$(( $(date +%s) - q1_start ))"; sed -e 's/\x1b\[[0-9;]*m//g' /tmp/q1.log > /tmp/q1.clean.log; grep -E 'FAIL |Failed Tests|Test Files|Tests |TestTimeoutError' /tmp/q1.clean.log | head -20 || true; cat /tmp/q1.clean.log
echo "== queue file, run 2 =="
q2_start=$(date +%s); q2_exit=0; pnpm exec vitest run src/plans/queue.test.tsx > /tmp/q2.log 2>&1 || q2_exit=$?; echo "queue-run2 exit:$q2_exit wall:$(( $(date +%s) - q2_start ))"; sed -e 's/\x1b\[[0-9;]*m//g' /tmp/q2.log > /tmp/q2.clean.log; grep -E 'FAIL |Failed Tests|Test Files|Tests |TestTimeoutError' /tmp/q2.clean.log | head -20 || true; cat /tmp/q2.clean.log
echo "== queue single test -t =="
q3_start=$(date +%s); q3_exit=0; pnpm exec vitest run src/plans/queue.test.tsx -t "says how many wait" > /tmp/q3.log 2>&1 || q3_exit=$?; echo "queue-single exit:$q3_exit wall:$(( $(date +%s) - q3_start ))"; sed -e 's/\x1b\[[0-9;]*m//g' /tmp/q3.log > /tmp/q3.clean.log; grep -E 'FAIL |Failed Tests|Test Files|Tests |TestTimeoutError' /tmp/q3.clean.log | head -20 || true; cat /tmp/q3.clean.log
echo "== yourasks file, ambient TZ =="
ya_start=$(date +%s); ya_exit=0; pnpm exec vitest run src/yourasks/yourasks.test.tsx > /tmp/ya.log 2>&1 || ya_exit=$?; echo "yourasks-ambient exit:$ya_exit wall:$(( $(date +%s) - ya_start ))"; sed -e 's/\x1b\[[0-9;]*m//g' /tmp/ya.log > /tmp/ya.clean.log; grep -E 'FAIL |Failed Tests|Test Files|Tests |AssertionError' /tmp/ya.clean.log | head -20 || true; cat /tmp/ya.clean.log
echo "== yourasks file, TZ=UTC =="
yu_start=$(date +%s); yu_exit=0; TZ=UTC pnpm exec vitest run src/yourasks/yourasks.test.tsx > /tmp/yu.log 2>&1 || yu_exit=$?; echo "yourasks-TZUTC exit:$yu_exit wall:$(( $(date +%s) - yu_start ))"; sed -e 's/\x1b\[[0-9;]*m//g' /tmp/yu.log > /tmp/yu.clean.log; grep -E 'FAIL |Failed Tests|Test Files|Tests |AssertionError' /tmp/yu.clean.log | head -20 || true; cat /tmp/yu.clean.log
echo "== classification inputs: queue-run1=$q1_exit queue-run2=$q2_exit queue-single=$q3_exit yourasks-ambient=$ya_exit yourasks-TZUTC=$yu_exit =="
cd .. && git status --porcelain
test "$ya_exit" -ne 0 && test "$yu_exit" -eq 0
echo PROBE4-OK
```
