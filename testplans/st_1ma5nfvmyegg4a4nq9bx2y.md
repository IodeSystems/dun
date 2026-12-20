# Test plan: st_1ma5nfvmyegg4a4nq9bx2y

The floating report button sits above a scrim, opens the report on a click, drags to a new place and starts there on a second mount; the side bar's last line has exactly Theme and Debug plus today's spend; the phone drawer no longer carries Report a bug.

```sh inputs=desk/src/nav/ReportFab.tsx,desk/src/nav/NavEnds.tsx,desk/src/nav/SideNav.tsx,desk/src/App.tsx,desk/src/nav/reportfab.test.tsx,desk/src/nav/sections.test.tsx,desk/src/nav/drawer.test.tsx,desk/src/nav/reportfab.css
set -o pipefail
FILES="desk/src/nav/reportfab.test.tsx desk/src/nav/sections.test.tsx desk/src/nav/drawer.test.tsx"
cd desk && pnpm exec vitest run $(printf '%s' "$FILES" | tr ' ' '\n' | sed 's|^desk/||' | tr '\n' ' ') 2>&1 | tail -80
```

Install the desk's dependencies (node_modules is not in the checkout) so the vitest blocks below can run.

```sh
set -o pipefail
cd desk && pnpm install --frozen-lockfile 2>&1 | tail -20
```

Typecheck the desk (tsc -b plus the must-fail script) after the FAB, foot and mount changes.

```sh
set -o pipefail
cd desk && pnpm run typecheck 2>&1 | tail -30
```
