# Test plan: st_1ma5jt0nw7f7thegms96gx

Engine rig: a first turn sets a context figure and a lifetime spend; /clear's reset answer carries the cleared conversation's context and the session's lifetime spend; a successor turn's usage carries the new conversation's context against the same lifetime cost.

```sh inputs=cmd/dun/clearconfirm_test.go,cmd/dun/clear.go,cmd/dun/emit.go,proto/events.go
go test -count=1 -run 'TestClearResetsTheContextAndKeepsTheSpend|TestEngineClear|TestParseClear|TestClearedConversations' ./cmd/dun/ && go vet ./proto/ ./cmd/dun/
```

Desk: a `_dun/reset` zeroes the context figure (`used`) and keeps the session's lifetime spend (cost and window size).

```sh
cd desk && { [ -d node_modules ] || pnpm install --frozen-lockfile; } && npx vitest run src/session.test.ts && npx tsc -b
```
