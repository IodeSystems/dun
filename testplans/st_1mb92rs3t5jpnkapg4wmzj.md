# Test plan: st_1mb92rs3t5jpnkapg4wmzj

Half 2 re-trace, at the render owner: the clickable list is SideNav.tsx:120 / RecentWin.tsx:31 -> useBar(use.inUse) -> groupedNav -> Tiers.place, keyed by NavSession.key. The nudge flips only activity (Session.working via _dunacp/prompt_started, session.ts:869), which feeds neither Tiers.place's needs/cleared/time nor HeldOrder's needs set; it only drops the row from bar.ts's waitWord/waits set. SplitHold (grouped.ts:76) holds that Working/Waiting side while inUse, and Tiers.place holds tier/rank while inUse. These two existing tests prove the holds: a waits flip under the pointer keeps the row's side (moves at rest), and a working row moves to the top at rest but never under the pointer. They fail if either hold is removed. Half 1 (gateway nudge mark) therefore subsumes the nudge case for the list; no second code change at groupedNav/tiers is needed for the nudge. What must still move: a new need (needs set -> place lets needs move even inUse, HeldOrder puts a fresh need on top), a real turn at rest, and a touch.

```sh
cd desk && pnpm install --frozen-lockfile && TZ=UTC pnpm vitest run src/nav/grouped.test.tsx -t "while the bar is in use a row keeps its side" && TZ=UTC pnpm vitest run src/nav/tiers.test.tsx -t "by last activity: a row that works moves to the top, never under the pointer"
```
