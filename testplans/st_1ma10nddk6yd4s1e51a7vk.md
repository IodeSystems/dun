# Test plan: st_1ma10nddk6yd4s1e51a7vk

The desk gate for the setup form's model-search step: pnpm install, tsc typecheck, and the whole vitest suite (sharesui.test.tsx carries the new search-and-pick tests; freshuser.test.tsx and modeledit.test.tsx guard the flows beside it).

```sh produces=out.log
set -o pipefail
cd desk
pnpm install --frozen-lockfile
pnpm run typecheck
pnpm exec vitest run 2>&1 | tee "$OUT/out.log"
```

The failing test in isolation, with its assertion detail.

```sh produces=out.log
set -o pipefail
cd desk
pnpm exec vitest run src/tiles/sharesui.test.tsx 2>&1 | tee "$OUT/out.log"
```
