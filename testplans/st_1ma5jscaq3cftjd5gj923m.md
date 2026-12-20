# Test plan: st_1ma5jscaq3cftjd5gj923m

Desk: a `_dun/reset` carrying a conversation id records it on the session as the conversation being shown (desk/src/session.ts), alongside `clearedAt`; type-checks.

```sh
cd desk && { [ -d node_modules ] || pnpm install --frozen-lockfile; } && npx vitest run src/session.test.ts && npx tsc -b
```
