# Test plan: st_1ma1kkd02dd1eycrkz13fq

Verify the waitingOnSomeone tests pass in the desk test suite (typecheck + vitest).

```sh produces=out.log inputs=desk/src/overview/overview.ts,desk/src/overview/overview.test.tsx
set -o pipefail
cd desk && pnpm install --frozen-lockfile && pnpm run typecheck && pnpm run test -- --reporter=verbose 2>&1 | tee $OUT/out.log | tail -60
```
