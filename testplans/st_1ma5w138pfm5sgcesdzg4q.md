# Test plan: st_1ma5w138pfm5sgcesdzg4q

The attested proof: `TestGeneratedToolOutputIsWorktreeInvisible` asks git itself — `git check-ignore` over the checkout's own rules, not a read of `.gitignore` — that every generated path a dun-run build or test tool writes (`node_modules/.vitest-cache/`, `node_modules/.vite/`, `desk/node_modules/`, `desk/dist/`, `dist/`, `vendor/`) is invisible to git, and that source paths (`desk/src/session.test.ts`, `cmd/dun/main.go`) are not, so the test is not vacuous. The test reads the rules at run time, so a `.gitignore` change without a test change re-proves it on the next suite run. Mutation-checked by hand: removing the `/node_modules/` rule makes it fail on exactly the two root-`node_modules` paths.

```sh produces=gotest.log inputs=internal/harness/worktree_invisible_test.go
set -eu
go test ./internal/harness/ -run TestGeneratedToolOutputIsWorktreeInvisible -count=1 -v 2>&1 | tee "$OUT/gotest.log"
grep -q -- "--- PASS: TestGeneratedToolOutputIsWorktreeInvisible" "$OUT/gotest.log"
echo OK
```

The prescribed desk form end to end: the workspace's gate runs desk tests root-rooted (`desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts …`), the exact form that wrote `node_modules/.vite` and `.vitest-cache` at the repo root and ended three dev sessions. After the run, `git status --porcelain` must name no path under `node_modules/` — the cache pin in `desk/vite.config.ts` and the `/node_modules/` and `/desk/node_modules/` rules together. The block needs `pnpm install --frozen-lockfile`; where the registry is unreachable it fails with that reason stated in its output rather than working around it — the Go test block above is the attested proof and needs neither pnpm nor the network.

```sh produces=desk.log,status.log inputs=desk/vite.config.ts,.gitignore
set -euo pipefail
: > "$OUT/desk.log"
note() { echo "$1" | tee -a "$OUT/desk.log"; echo "not run: $1" > "$OUT/status.log"; }
command -v pnpm >/dev/null 2>&1 || { note "pnpm not on PATH: the desk residue check cannot run in this environment; the Go test block is the attested proof."; exit 1; }
(cd desk && pnpm install --frozen-lockfile) >>"$OUT/desk.log" 2>&1 || { note "pnpm install --frozen-lockfile failed (registry unreachable in this environment?): the vitest residue check cannot run; the Go test block is the attested proof. See desk.log."; exit 1; }
desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts desk/src/net.test.ts 2>&1 | sed 's/\x1b\[[0-9;]*m//g' >> "$OUT/desk.log"
git status --porcelain > "$OUT/status.log"
if grep -q 'node_modules' "$OUT/status.log"; then
  echo "RESIDUE: git status names a path under node_modules/:" | tee -a "$OUT/desk.log"
  grep 'node_modules' "$OUT/status.log" | tee -a "$OUT/desk.log"
  exit 1
fi
grep -qE "Tests +1 passed" "$OUT/desk.log" || { echo "the vitest run did not pass a test"; exit 1; }
echo "clean: the root-rooted vitest run left no path under node_modules/ in git status" | tee -a "$OUT/desk.log"
```
