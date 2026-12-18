# Test plan: st_1ma13t7ra5ddegn2va4bx0

The queued-message fold: `desk/src/session.test.ts` runs the composition test for the promise — two `_dun/queue` notes in order draw two rows in the conversation above the composer; `delivered` settles the row in place with no second row; `withdrawn` leaves no leftover; a note with no id or an unknown state draws nothing. The verbose log names the tests, so the run proves they ran.

```sh produces=out.log inputs=desk/src/session.ts,desk/src/session.test.ts,desk/src/store.ts,desk/src/tiles/SessionTile.tsx
cd desk && pnpm install --frozen-lockfile && node_modules/.bin/vitest run --reporter=verbose src/session.test.ts > "$OUT/out.log" 2>&1; rc=$?; grep -E "draws the queued messages|settles a delivered|takes a withdrawn|draws nothing for a note" "$OUT/out.log"; exit $rc
```

The whole desk surface: `tsc -b` typechecks the changed files (session.ts, store.ts, SessionTile.tsx) and the full `desk/src` suite runs, so a change to the shared Row rendering or the store cannot break another tile's test unnoticed.

```sh produces=suite.log inputs=desk/src/session.ts,desk/src/session.test.ts,desk/src/store.ts,desk/src/tiles/SessionTile.tsx
cd desk && pnpm install --frozen-lockfile && cd .. && desk/node_modules/.bin/tsc -b desk && cd desk && node_modules/.bin/vitest run src > "$OUT/suite.log" 2>&1; rc=$?; tail -5 "$OUT/suite.log"; exit $rc
```

Both blocks run vitest with desk/ as its root, so its cache lands in `desk/node_modules/` (already ignored by `/desk/node_modules/`) and nothing is written at the repo root.

The tree itself passes the project pre-commit (gofmt, build, vet, test-changed, desk checks) when run directly: the done-gate refusal on this host is the stage wrapper (systemd-run --user has no user session bus) plus the leaked-testdb guard that fails on main too, not this change. This block runs bin/pre-commit.sh with its own exit status over the desk files under test, so it fails if the tree is not green.

```sh produces=pc.log inputs=desk/src/session.ts,desk/src/session.test.ts,desk/src/store.ts,desk/src/tiles/SessionTile.tsx
set -u
bin/pre-commit.sh > "$OUT/pc.log" 2>&1; rc=$?
tail -20 "$OUT/pc.log"
exit $rc
```


