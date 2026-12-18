# Test plan: st_1ma5bthz5e6ae4bxr5srjh

The desk relay test itself, run under the desk suite: the mangled invite — a character of `[a-z2-7]` picked to differ from `invite[60]`, and asserted `!== invite` before the relay call — is refused with `/not an invite for this relay/`, while the unmangled invite checks and redeems. The block fails if the run passes nothing or skips anything, so a box with no Go toolchain, where `describe.skipIf(!goBin)` would "pass" by skipping, proves nothing.

```sh produces=admit.log,summary.log inputs=desk/src/relay/admit.test.ts
set -eu
u=desk/src/relay/admit.test.ts
grep -n 'invite\[60\]' "$u"
grep -q 'expect(mangled).not.toBe(invite)' "$u"
desk/node_modules/.bin/vitest run --root desk --config vite.config.ts "src/relay/admit.test.ts" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | tee "$OUT/admit.log"
grep -E "Tests +[0-9]+ (passed|skipped)" "$OUT/admit.log" | tee "$OUT/summary.log"
grep -qE "Tests +[0-9]+ passed" "$OUT/admit.log" || { echo "no test passed"; exit 1; }
grep -qE "skipped" "$OUT/admit.log" && { echo "a test was skipped (no Go toolchain?)"; exit 1; }
echo OK
```

The desk still typechecks with the change: `npx tsc -b` (what `bin/pre-commit.sh` runs when `desk/` changes) is clean, and nothing in its output is about the file this work touches.

```sh produces=tsc.log inputs=desk/src/relay/admit.test.ts
set -eu
cd desk
npx tsc -b 2>&1 | tee "$OUT/tsc.log"
grep -q "admit.test.ts" "$OUT/tsc.log" && { echo "tsc complains about the changed file"; exit 1; }
echo "typecheck clean" | tee "$OUT/tsc.log"
```

The whole desk suite, as `bin/pre-commit.sh` runs it when `desk/` changes (`TZ=UTC npx vitest run`): no failure, and `src/relay/admit.test.ts` is among the files that ran, so the relay test is not skipped inside the suite.

```sh produces=desk-suite.log,desk-summary.log inputs=desk/src/relay/admit.test.ts
set -eu
cd desk
TZ=UTC npx vitest run 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | tee "$OUT/desk-suite.log"
grep -E "Test Files +[0-9]+|Tests +[0-9]+" "$OUT/desk-suite.log" | tee "$OUT/desk-summary.log"
grep -qE "Tests +[0-9]+ failed" "$OUT/desk-suite.log" && { echo "desk suite failed"; exit 1; }
grep -q "src/relay/admit.test.ts" "$OUT/desk-suite.log" || { echo "admit.test.ts did not run"; exit 1; }
echo OK
```
