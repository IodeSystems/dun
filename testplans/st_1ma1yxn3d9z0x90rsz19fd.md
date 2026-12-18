# Test plan: st_1ma1yxn3d9z0x90rsz19fd

The four desk proofs for the living view, run with vitest (the project's Go suite does not cover desk/): the artifact redraws when the host's rerun moves its version; a poke shows Running… then the new output when the run ends; the definition steps through the kept versions and Back to now returns; Discuss opens the owner's session as ongoing work and opens no fork.

```sh produces=living.log inputs=desk/src/plans/living.test.tsx
cd desk
pnpm install --frozen-lockfile
NO_COLOR=1 npx vitest run src/plans/living.test.tsx --reporter=verbose >"$OUT/living.log" 2>&1
st=$?
for t in "redraws the artifact when the host reruns it and its version moves" "pokes it: shows it running, then the new output when the run ends" "steps through the kept versions from the definition's history" "discusses it: opens the owner's session as ongoing work, and opens no fork"; do
  grep -q "$t" "$OUT/living.log" || st=1
done
grep -qE "Tests +[0-9]+ passed" "$OUT/living.log" || st=1
grep -qE "Tests +.*failed" "$OUT/living.log" && st=1
# A vitest run whose vite root is the repo writes its caches into ./node_modules
# at the root, which the repo does not ignore. Clear any left by earlier runs.
cd .. && rm -rf node_modules/.vite node_modules/.vitest-cache && rmdir node_modules 2>/dev/null || true
exit $st
```

The desk half of bin/pre-commit.sh: `tsc -b` typechecks the edited test file, and the whole desk vitest suite (not just living.test.tsx) must stay green — the edit touches shared fixture state (a mutable `statusFile`/`statusRunning` and the fetch stub), so other desk tests must not regress.

```sh produces=tsc.log,desk-suite.log inputs=desk/src/plans/living.test.tsx
cd desk
npx tsc -b >"$OUT/tsc.log" 2>&1
st=$?
[ -s "$OUT/tsc.log" ] || echo "tsc: clean" >"$OUT/tsc.log"
TZ=UTC npx vitest run >"$OUT/desk-suite.log" 2>&1 || st=$?
exit $st
```
