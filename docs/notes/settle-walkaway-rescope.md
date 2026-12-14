# Settle walk-away: rescoped from hand test to automation

The delayed-settle gap-3 hand test (walk away from an interactive dun on a
real model, watch the settle report arrive after `--settle-delay`, type to
restart the delay) was rescoped: no agent session can simulate a physical
walk-away from an interactive TUI on a real model.

What automation covers now:

- `internal/harness/settle_test.go` `TestSettle_DelayPrecision` — the
  walk-away simulated end to end at the harness level: a person tool-using
  turn leaves open work, no presence follows, and the settle prompt is
  queued when `SettleDelay` runs out and not a moment before (a quarter-
  window "not queued" check, a longer-than-delay wake wait). It follows the
  existing 60ms `testSettle`/`noSettleFire`/`fireSettle` conventions.
- The same file covers fired-once-and-no-rearm, presence restarting the
  timer, the 2m default, and the report's stalled-plan and unread-open lines.
- `internal/tui/presence_test.go` covers the TUI key/paste/scroll wiring that
  feeds `SettlePresence`.

What remains a human check, and no agent can perform it: whether the report's
"waiting on" line reads well on a real model — phrasing and usefulness under
real conversation, not timing. The engine's `presence` control branch
(`cmd/dun/engine.go`, `id == "presence"` → `h.SettlePresence()`) likewise has
no direct test: it is two lines inside the engine's control closure, and the
behaviour underneath it is covered by the harness tests above.