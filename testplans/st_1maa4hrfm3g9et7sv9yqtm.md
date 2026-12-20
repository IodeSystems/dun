# Test plan: st_1maa4hrfm3g9et7sv9yqtm

# Research: correct desk vitest invocation for a dun.test.run surface

Probe 1: toolchain, install state, config, and test-file inventory on this checkout. Fails if node/pnpm are missing — that absence is itself the install precondition finding.

```sh produces=probe1.log
set -euo pipefail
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

Probe 3: full desk suite timing from `desk/` (timeout basis) and `vitest list` line/unique counts (listing usability).

```sh produces=probe3.log
set -euo pipefail
exec > >(tee "$OUT/probe3.log") 2>&1
cd desk
echo "== full suite, desk dir: pnpm exec vitest run =="
time pnpm exec vitest run 2>&1 | tail -12
echo "== vitest list counts =="
./node_modules/.bin/vitest list > /tmp/desk-list.txt 2>/tmp/desk-list.err; echo "list-exit:$? lines:$(wc -l < /tmp/desk-list.txt) stderr-bytes:$(wc -c < /tmp/desk-list.err)"
echo "unique-lines:$(sort -u /tmp/desk-list.txt | wc -l) duplicate-lines:$(($(wc -l < /tmp/desk-list.txt) - $(sort -u /tmp/desk-list.txt | wc -l)))"
head -3 /tmp/desk-list.txt
echo "== residue =="
cd .. && git status --porcelain
echo PROBE3-OK
```

## Synthesis (research findings, measured on this checkout, base main@53406fcb9)

### Recommended declaration

- **Surface name:** `desk` (distinct from the Go surface; `dun.test.run --surface desk`).
- **Dir:** `desk/` — run with working directory `desk`, not the repo root.
- **Run argv (whole suite):** `pnpm exec vitest run`
  - Equivalent, less indirection: `pnpm run test` (package.json `"test": "vitest run"`).
  - Single file / name filter (for testplan blocks): `pnpm exec vitest run src/<path>.test.ts` and `pnpm exec vitest run -t "<name pattern>"`. File filters are paths **relative to `desk/`** (`src/net.test.ts`, never `desk/src/net.test.ts`).
- **Do NOT use the root-rooted form** `desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts desk/src/...` as the declared surface. It passes a single file (Probe 2: 2.14s vs 2.44s desk-dir, both 1 passed) and, since `desk/vite.config.ts` pins `cacheDir`/`fsModuleCachePath` via `import.meta.url` (its comment cites i_1ma2px1875e8ynah0hg8t5), it left no git residue in Probe 2 — but it is a workaround for testplan blocks running from the repo root, it reports paths as `desk/src/...`, and it bypasses `pnpm`'s resolution. The desk-dir form is what `Makefile:155-156` (`test-desk`) and every `pnpm --dir desk` precedent use.
- **Timeout:** 600s for the surface. Measured warm full suite: vitest `Duration 62.62s`, block wall 67.1s (Probe 3). 600s gives ~9x warm headroom for cold transform/import and slower CI; do not use a per-test-style bound — this is a process timeout. (Vitest's own per-test `testTimeout` default is separate and was not changed.)
- **Install precondition:** `pnpm install --frozen-lockfile` in `desk/`, run **before** the surface, exactly as `make test-desk` (Makefile:156) and `make desk` do. The surface argv itself must NOT run install: `pnpm exec vitest` fails if `desk/node_modules/.bin/vitest` is absent, and install needs the registry / pnpm store. If install was skipped, the refusal/error must say `cd desk && pnpm install --frozen-lockfile` (pnpm 10.34.9 / node v22.22.1 measured present in Probe 1; `desk/node_modules` was present here, so no install was needed to measure).
- **Typecheck is not part of the surface.** `make test-desk` runs `pnpm run typecheck` (`tsc -b && node scripts/must-fail.mjs`) before `pnpm run test`; a test surface should run vitest only, leaving typecheck to its existing gate.

### Vitest list output (`vitest list`, from `desk/`)

- Command: `./node_modules/.bin/vitest list` (or `pnpm exec vitest list`), exit 0, one test per stdout line, form:
  `src/attach.test.ts > classify > takes images only from agents that take them`
  i.e. `<path relative to desk/> > <describe suite(s)> > <test name>`.
- **Not listing-ready as-is:** names are not unique — Probe 2 shows `src/attachlazy.test.ts > box` repeated many times (same file+suite, distinct `it` bodies with the same display name), and the last segment is free text, not a Go-style identifier. A `dun.test.list` consumer that takes every line verbatim (cf. `tools/testlist`'s contract in `tools/testlist/attestation_test.go`) would get duplicate, non-identifier names. Listing therefore needs a transform (e.g. de-duplicate / qualify by file+occurrence, or list files only) decided by the implementing node — this research pins the raw form only.
- `vitest list` accepts filters (`vitest list [...filters]`, `-t/--testNamePattern`); `--list` is not a `vitest run` flag.

### State of the suite on this base (not caused by this research)

Probe 3 full run from `desk/`: `Test Files 2 failed | 141 passed (143)`, `Tests 2 failed | 1421 passed (1423)`. The two failing files were not identified — the block's `tail -12` discarded the failure headers — and no change was made on this branch, so they are pre-existing on main@53406fcb9. The implementing node must re-run with full output before claiming a green desk surface.

### Refusal text (for the implementing node)

When a vitest block is given in repo-root form, refuse naming the correct form:
`run vitest from desk/: cd desk && pnpm exec vitest run <src/...path> [-t "<pattern>"] (after pnpm install --frozen-lockfile); do not use --root . --config desk/vite.config.ts or desk/src/... paths from the repo root`.
