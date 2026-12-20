# Test plan: st_1ma5p38x37spca3xcd3enx

Rail wiring: Phone with live pips mounts Rail as flex sibling, no rail when empty, keyboard hides it.

```sh inputs=desk/src/phone/railwire.test.tsx
cd desk && pnpm exec vitest run src/phone/railwire.test.tsx
```

Neighbouring rail tests and desk typecheck stay green with the wiring.

```sh inputs=desk/src/phone/rail.test.ts,desk/src/phone/railui.test.tsx,desk/src/phone/railwire.test.tsx
cd desk && pnpm exec vitest run src/phone/rail.test.ts src/phone/railui.test.tsx src/phone/railwire.test.tsx && pnpm exec tsc -b
```

Project pre-commit gate.

```sh inputs=desk/src/phone/railwire.test.tsx
bin/pre-commit.sh
```
