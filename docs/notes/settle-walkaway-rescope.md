---
question: Why is the settle walk-away not a hand test?
source: b5277059 (aw4, 2026-12-14), the delayed-settle issue i_1m6wcq3zqank88eyxjjnbp, gap 3
---
The delayed-settle gap-3 hand test (walk away from an interactive dun on a
real model, watch the settle report arrive after `--settle-delay`, type to
restart the delay) was rescoped: no agent session can simulate a physical
walk-away from an interactive TUI on a real model.

What automation covers:

- `internal/harness/settle_test.go`: arming after a tool turn, a message
  or presence cancelling or restarting the timer, firing once with no
  rearm, the default delay, owed across resume, and the report's
  stalled-plan and unread-open lines. The timer is never waited out: a
  test arms it with a delay no test outlasts (`noSettleFire`) and runs its
  callback itself (`fireSettle`), because a real 60ms timer checked late
  failed in the full suite (i_1m7wrk2258xqmd21et9g32). So the delay's
  length is not under test, only what happens when it runs out.
- `internal/tui/presence_test.go` covers the TUI key/paste/scroll wiring that
  feeds `SettlePresence`.

What remains a human check, and no agent can perform it: whether the report's
"waiting on" line reads well on a real model — phrasing and usefulness under
real conversation, not timing. The engine's `presence` control branch
(`cmd/dun/engine.go`, `id == "presence"` → `h.SettlePresence()`) likewise has
no direct test: it is two lines inside the engine's control closure, and the
behaviour underneath it is covered by the harness tests above.
