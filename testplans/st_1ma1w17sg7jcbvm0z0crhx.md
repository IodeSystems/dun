# Test plan: st_1ma1w17sg7jcbvm0z0crhx

The desk's plans suite, type-checked, proves the spec: every ask kind rejects with an optional reason. The unit loop in plans.test.tsx posts each kind's reject body with and without a note; the component loops click Reject on every kind's card and on the full-screen view (how the overview's rows open an item), assert the reason field appears only on Reject and says optional, and check the POSTed body with a reason and without one.

```sh produces=typecheck.log,vitest.log inputs=desk/src/plans/plans.test.tsx,desk/src/plans/plans.ts,desk/src/plans/AskAnswerBar.tsx
cd desk && pnpm install --frozen-lockfile && pnpm run typecheck > "$OUT/typecheck.log" 2>&1 && cd ..
desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts --reporter=verbose desk/src/plans/plans.test.tsx desk/src/plans/plans.ts desk/src/plans/AskAnswerBar.tsx > "$OUT/vitest.log" 2>&1
st=$?
grep -q "every kind rejects with an optional reason" "$OUT/vitest.log" || st=1
grep -q "an item opened full screen" "$OUT/vitest.log" || st=1
exit $st
```

Housekeeping, not a proof: the vitest run's vite root is the repo, so its caches land in ./node_modules at the repo root, which is not gitignored. Remove them so the branch carries only the change; the block fails if any remain.

```sh
rm -rf node_modules/.vite node_modules/.vitest-cache
rmdir node_modules 2>/dev/null || true
[ ! -d node_modules ]
```
