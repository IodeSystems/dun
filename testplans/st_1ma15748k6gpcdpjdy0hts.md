# Test plan: st_1ma15748k6gpcdpjdy0hts

The browser tile test: fed the same frame twice, the img's src is set once; a changed frame is shown and its metadata kept; identical binary JPEGs paint once.

```sh produces=out.log
set -e
cd desk
pnpm install --frozen-lockfile
npx vitest run src/browser/BrowserTile.test.tsx > "$OUT/out.log" 2>&1
tail -60 "$OUT/out.log"
```

The desk typechecks with the new test and the tile change.

```sh produces=typecheck.log
set -e
cd desk
pnpm install --frozen-lockfile
pnpm run typecheck > "$OUT/typecheck.log" 2>&1
tail -20 "$OUT/typecheck.log"
```

The whole desk suite passes with the tile change (no other tile regressed). Run in a timezone where an hour ago is still today: base's `hostwindow.test.tsx` fixture places rows an hour before `Date.now()` and `todayStart` is local midnight, so that test fails for anyone running the suite between 00:00 and 01:00 local — a base flake, proven in the next block, not this diff's.

```sh produces=suite.log
set -e
cd desk
pnpm install --frozen-lockfile
TZ=America/New_York pnpm run test > "$OUT/suite.log" 2>&1
tail -12 "$OUT/suite.log"
```

The one suite failure (hostwindow "today's spend") is a time-of-day flake in base: its fixture places rows an hour before now and todayStart is local midnight, so the test fails whenever it runs between 00:00 and 01:00 local. Run in a timezone where an hour ago is still today, it passes — proving the failure is not this diff's.

```sh produces=hostwindow.log
set -e
cd desk
pnpm install --frozen-lockfile
TZ=America/New_York npx vitest run src/tiles/hostwindow.test.tsx > "$OUT/hostwindow.log" 2>&1
tail -8 "$OUT/hostwindow.log"
```
