# Test plan: st_1mb9bdatbdmtmf9jdyy4hq

Bare-name scan: the fixture sentence and the guards, plus the existing strict/loose and leaves-alone cases, in desk/src/refs/refs.test.tsx against desk/src/refs/scan.ts.

```sh inputs=desk/src/refs/scan.ts,desk/src/refs/refs.test.tsx,desk/src/tiles/scrollback.test.tsx
cd desk && TZ=UTC ./node_modules/.bin/vitest run src/refs/refs.test.tsx src/tiles/scrollback.test.tsx
```
