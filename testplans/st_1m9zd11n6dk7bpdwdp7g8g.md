# Test plan: st_1m9zd11n6dk7bpdwdp7g8g

The desk's tests, with happy-dom added as a devDependency: typecheck and vitest, including the new tile.test.tsx (EditorTile rendered over happy-dom with ./buffers and ../store mocked — the switch is the only new control on a markdown file; a non-markdown file keeps today's bar).

```sh
set -e
cd desk
pnpm add -D happy-dom
pnpm run typecheck
pnpm run test
```

feat(desk): raw/rendered switch on the editor's status bar, markdown files only — the switch is the only new control on a markdown file (tile.test.tsx: 3 controls, the switch flips the buffer's mode); a non-markdown file keeps today's bar (2 controls, no switch). happy-dom added as a devDependency for the test's environment pragma.

```sh
set -e
cd desk
pnpm run typecheck
pnpm run test
```
