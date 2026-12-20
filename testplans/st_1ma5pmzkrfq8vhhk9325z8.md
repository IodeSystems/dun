# Test plan: st_1ma5pmzkrfq8vhhk9325z8

Usage & Cost window (desk/src/usage/usage.ts, UsageWin.tsx, desk/src/store.ts, desk/src/hosts.ts, desk/src/App.tsx, desk/src/phone/Phone.tsx): session, run and period figures show tokens and cost as /usage reported them; absent cost reads "not reported"; no figure the route did not send is drawn.

```sh inputs=desk/src/usage/usage.test.tsx
cd desk && pnpm install --frozen-lockfile && pnpm run typecheck && pnpm exec vitest run desk/src/usage/usage.test.tsx src/usage/usage.test.tsx
```
