# Test plan: st_1ma61wh3n5e0xnbjxzyt5e

The phone's on-off control is a switch pill at 44px: rendering `HostWindow` with the store on the phone paints both switches (one on, one off), and `phone.css` gives `[role="switch"]` a 44px target, a 40x26 pill track (`--chip` off, `--primary` on) and a 20px knob that moves from the track's left inset to its right inset, white when on — while `hostwin.css` keeps the desktop 26x14 pill and no checkbox/`aria-pressed` rule is swept in.

```sh inputs=desk/src/tiles/hostwindow.test.tsx,desk/src/yourasks/yourasks.test.tsx
cd desk && pnpm install --frozen-lockfile && npx tsc -b && TZ=UTC npx vitest run src/tiles/hostwindow.test.tsx src/yourasks/yourasks.test.tsx
```
