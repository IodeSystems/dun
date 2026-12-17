# Test plan: st_1ma14fmpmay07ehjhq6c75

The composition test itself: `desk/src/tiles/logscroll.test.tsx` — "a windowed load pages older entries at the top, keeping the view" — passes, and the run's log shows its name.

```sh produces=logscroll.log inputs=desk/src/tiles/logscroll.test.tsx
cd desk && pnpm install --frozen-lockfile && cd ..
desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts --reporter=verbose desk/src/tiles/logscroll.test.tsx >"$OUT/logscroll.log" 2>&1
st=$?
grep -q "a windowed load pages older entries at the top, keeping the view" "$OUT/logscroll.log" || st=1
exit $st
```




