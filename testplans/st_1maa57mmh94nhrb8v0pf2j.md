# Test plan: st_1maa57mmh94nhrb8v0pf2j

Desk: per-turn totals keyed by turn, preserved across a mid-turn usage_update, and the existing usage/toUsage behaviour unchanged.

```sh inputs=desk/src/session.ts,desk/src/session.test.ts,desk/src/forms/form.test.ts
cd desk && (test -d node_modules || pnpm install --frozen-lockfile) && pnpm vitest run "$OLDPWD/desk/src/session.test.ts" "$OLDPWD/desk/src/forms/form.test.ts"
```
