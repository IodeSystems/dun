# Test plan: st_1ma1kkaevaa4gammv82n2y

Type check the desk code to verify the overview implementation compiles.

```sh inputs=desk/src/overview/overview.ts,desk/src/overview/OverviewWin.tsx,desk/src/overview/overview.test.tsx,desk/src/store.ts,desk/src/hosts.ts,desk/src/nav/SideNav.tsx,desk/src/plans/plans.ts
set -o pipefail
cd desk && pnpm run typecheck 2>&1 | head -100
```

Install dependencies and type check the desk code to verify the overview implementation compiles.

```sh inputs=desk/src/overview/overview.ts,desk/src/overview/OverviewWin.tsx,desk/src/overview/overview.test.tsx,desk/src/store.ts,desk/src/hosts.ts,desk/src/nav/SideNav.tsx,desk/src/plans/plans.ts
set -o pipefail
cd desk && pnpm install --frozen-lockfile && pnpm run typecheck 2>&1 | tail -50
```

Type check the desk code after fixing the overview window integration.

```sh inputs=desk/src/App.tsx,desk/src/hosts.ts
set -o pipefail
cd desk && pnpm run typecheck 2>&1 | tail -80
```

Type check after fixing Phone.tsx and unused variables.

```sh inputs=desk/src/phone/Phone.tsx,desk/src/overview/OverviewWin.tsx,desk/src/overview/overview.test.tsx
set -o pipefail
cd desk && pnpm run typecheck 2>&1 | tail -50
```

Run all desk tests and filter for overview results.

```sh inputs=desk/src/overview/overview.test.tsx
set -o pipefail
cd desk && pnpm exec vitest run --reporter=verbose 2>&1 | grep -A 200 "overview"
```

Run the full desk test suite to verify no regressions.

```sh inputs=desk/src
set -o pipefail
cd desk && pnpm run test 2>&1 | tail -30
```
