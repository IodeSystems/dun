# Test plan: st_1m9zd11n6dk7bpdwdp7g8g

The desk's tests, with happy-dom added as a devDependency: typecheck and vitest, including the new tile.test.tsx (EditorTile rendered over happy-dom with ./buffers and ../store mocked — the switch is the only new control on a markdown file; a non-markdown file keeps today's bar).

```sh
set -e
cd desk
pnpm add -D happy-dom
pnpm run typecheck
pnpm run test
```
