# Test plan: st_1ma5pn2k68na2e99s6f9bz

The side bar offers Usage & Cost in one click: the new sections.test.tsx case clicks the item in the rail and in the drawer and checks the usage window opens (once, no duplicate) and the drawer closes; usage.test.tsx guards the window it opens.

```sh
cd desk && { [ -d node_modules ] || pnpm install --frozen-lockfile; } && TZ=UTC npx vitest run src/nav/sections.test.tsx src/usage/usage.test.tsx
```

Type-check the desk after the SideNav change.

```sh
cd desk && npx tsc -b
```
