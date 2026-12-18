# Test plan: st_1ma1kkxws820ma7bbf6qep

Verify the agentWorkItems tests pass in the desk test suite (typecheck + vitest). The tests cover: running, queued, budget-paused, spend-unknown, stopped/done exclusion, multiple plans, empty case, any-paused-state (not just budget), and zero-step plan exclusion.

```sh produces=out.log inputs=desk/src/overview/overview.ts,desk/src/overview/overview.test.tsx
set -o pipefail
cd desk && pnpm install --frozen-lockfile && pnpm run typecheck && pnpm run test -- --reporter=verbose 2>&1 | tee $OUT/out.log | tail -80
```
