# Test plan: st_1ma9v6fj52b93nj4n3zk4a

Run the mermaid unit tests: the two new tests prove a rendered diagram's `href` and `xlink:href` anchors are stripped (node kept, stripped SVG returned from `drawn()`) and a diagram with no anchor is returned byte-for-byte unchanged, alongside the pre-existing strict-config, parse-error, and serialisation tests.

```sh produces=out.log
set -euo pipefail
[ -d desk/node_modules ] || (cd desk && pnpm install --frozen-lockfile)
pnpm --dir desk exec vitest run --reporter=verbose src/markdown/mermaid.test.ts > "$OUT/out.log" 2>&1
cat "$OUT/out.log"
grep -q 'strips href and xlink:href from a rendered diagram' "$OUT/out.log"
grep -q 'leaves a diagram with no anchor byte-for-byte unchanged' "$OUT/out.log"
grep -q '5 passed' "$OUT/out.log"
```

Typecheck the desk, so the `stripAnchorHrefs` change in `mermaid.ts` and the comment-only edits typecheck as well as test.

```sh produces=tsc.log
set -euo pipefail
[ -d desk/node_modules ] || (cd desk && pnpm install --frozen-lockfile)
cd desk && npx tsc -b > "$OUT/tsc.log" 2>&1
echo "tsc ok" >> "$OUT/tsc.log"
cat "$OUT/tsc.log"
```
