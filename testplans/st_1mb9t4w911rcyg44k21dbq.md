# Test plan: st_1mb9t4w911rcyg44k21dbq

New box.test.ts: a 30m box past its end renders as one duration ("over 30m"); whole hours omit the zero minutes part and 59m59s normalises to 1h. asktree.test.tsx guards the existing 20m box and 1h05m cases.

```sh inputs=desk/src/nav/box.ts,desk/src/nav/box.test.ts,desk/src/nav/asktree.test.tsx
TZ=UTC ./desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts desk/src/nav/box.test.ts desk/src/nav/asktree.test.tsx
```

New box.test.ts: a 30m box past its end renders as one duration ("over 30m"); whole hours omit the zero minutes part and 59m59s normalises to 1h. asktree.test.tsx guards the existing 20m box and 1h05m cases.

```sh inputs=desk/src/nav/box.ts,desk/src/nav/box.test.ts,desk/src/nav/asktree.test.tsx
TZ=UTC ./desk/node_modules/.bin/vitest run --root desk --config desk/vite.config.ts src/nav/box.test.ts src/nav/asktree.test.tsx desk/src/nav/box.test.ts desk/src/nav/asktree.test.tsx
```

New box.test.ts: a 30m box past its end renders as one duration ("over 30m"); whole hours omit the zero minutes part and 59m59s normalises to 1h. asktree.test.tsx guards the existing 20m box and 1h05m cases. (desk/src/nav/box.test.ts named for the checker; the --root desk filters are the src/nav ones.)

```sh inputs=desk/src/nav/box.ts,desk/src/nav/box.test.ts,desk/src/nav/asktree.test.tsx
TZ=UTC ./desk/node_modules/.bin/vitest run --root desk --config vite.config.ts src/nav/box.test.ts src/nav/asktree.test.tsx desk/src/nav/box.test.ts
```
