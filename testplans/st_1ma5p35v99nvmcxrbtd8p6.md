# Test plan: st_1ma5p35v99nvmcxrbtd8p6

Rail component (RAIL): rendering the Rail with pips and tapping the bottom grip pip collapses the stack to the grip alone (the other pips are gone from the DOM) and a second tap renders the full stack again; with no pips the rail renders the grip alone and stays open. Also covers the stack order, grip drag moving the rail to the other edge, and a short move staying a tap.

```sh inputs=desk/src/phone/Rail.tsx,desk/src/phone/railui.test.tsx,desk/src/phone/rail.ts
set -e
test -f desk/src/phone/Rail.tsx
test -f desk/src/phone/railui.test.tsx
test -d desk/node_modules || (cd desk && npm ci --no-audit --no-fund)
npx --prefix desk vitest run --root . --config desk/vite.config.ts desk/src/phone/railui.test.tsx
```

Desk typecheck over the new Rail component and its test.

```sh inputs=desk/src/phone/Rail.tsx,desk/src/phone/railui.test.tsx
cd desk && npx tsc -b --pretty false
```
