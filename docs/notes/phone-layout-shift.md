# What moves on a 411px phone view (research)

The report behind this: Carl's installed desk on Android, Chrome 159, 411×816
@2.625x, route `/`, standalone, with `rendering.layoutShift: 0.415` against the
desk's amber threshold of 0.25 (`desk/src/debug/recorder.ts`). The report carries
the total and no culprit — the shift observer keeps only each entry's value and
time and drops `entry.sources` (`desk/src/debug/instrument.ts:145-147`,
`rec.layoutShift(e.value, e.startTime)`), and the recorder stores `{t, value}`.
So this document is the enumeration the report cannot give: what can move, what
triggers it, its share, the fix shape, and the unit test that would prove the
render decision.

Two numbers from the same report frame the work:
`timings.firstSessionRenderMs: 11414.5` (the page renders one line for 11.4s,
then swaps the whole view in), and the tunnel opening at t≈11.1s with hosts,
agents, sessions and plans arriving after it.

## The render path at 411×816, in phases

1. **Connecting.** `App.tsx:81` — while `authed === null` the desk renders
   `<div className="center muted">Connecting to the gateway…</div>`. `.center`
   is `height:100%` centred (`styles.css:204`): one line in an empty viewport.
2. **The swap.** When `store.boot()` / `afterSystem()` sets `authed: true`
   (`store.ts:254`, `store.ts:337`, `store.ts:354`), `App.tsx` falls through to
   `phone ? <Phone /> : <Desk />` (`App.tsx:83`). At 411px `phone` is true
   (`PHONE_QUERY` matches, `phone/model.ts:12`), so the whole `<Phone/>`
   mounts: a fixed full-viewport flex column with a header at the top and a body
   (`Phone.tsx:251-252`). The centered line is gone; the chrome is somewhere
   else. This is a full-screen replacement.
3. **Data lands.** The tunnel opens (~11.1s) and hosts, agents, sessions, plans
   arrive; `/plans` is polled while the page shows. Each of those that mounts or
   resizes something outside a scroll box is a further shift.

## The shift sources, ranked

| # | What moves | file:line | async source | share | fix shape |
|---|------------|-----------|--------------|-------|-----------|
| 1 | Whole viewport: "Connecting…" → `<Phone/>` | `App.tsx:81` → `App.tsx:83` | `store.boot()`/`afterSystem()` set `authed:true` (`store.ts:254,337,354`) | dominant — replaces every painted pixel | paint the phone shell (header + reserved body) at `authed===null` when `phone`, so the header stands and the body fills |
| 2 | Header title: `dun-acp` → dot+ident+session title | `Phone.tsx:274` (no-window) vs `Phone.tsx:255-273` (window) | first window focus / `loadDesk` setting `wins` (`Phone.tsx:102-103`) | small — header `min-height` is fixed | reserve the title box; the inline icons mount inside it |
| 3 | Origin-ask cards above the composer | `SessionTile.tsx:696` (`OriginAsks`), `PlansWin.tsx:220-234` | `usePlans` poll, `POLL_MS = 30_000` (`plans.ts:611,652`); `originAsks` (`SessionTile.tsx:204-205`) | moderate, only when the session has plan origin asks | it sits outside the log's scroll box and pushes the composer; give the strip a reserved height or fold it into the scroll |
| 4 | Empty-desk sections (agents, "still running") | `EmptyDesk.tsx` | `roots()` (`useEffect`), `st.hosts`/`st.sessions` | low — and only with no window open | already a scroll box (`.ed { overflow:auto }`, `styles.css:747`); content grows inside it |

Things that look like shifts but are not (they are overlays or scroll boxes, so
they do not move the page): the waiting badge `pBadge` (`Phone.tsx:285`,
`position:absolute`), the `Toast` (`Toast.tsx`, `.toast { position:absolute }`,
`styles.css:596`), the transcript log (`.log { overflow:auto; column-reverse }`,
`styles.css:327` — items fill inside it), and the overview/switcher/drawer
(absolute/fixed overlays).

## Is the phone layout structurally broken at 411px?

No. The phone CSS is width-fluid and was written for narrow: `.phone` is
`position:fixed; left:0; right:0` (`phone.css`), the header is `display:flex`
with no wrap and titles that ellipsis (`.pTitle strong/span { white-space:nowrap;
overflow:hidden; text-overflow:ellipsis }`), the overview cards are `70vw`, and
`.edCol { max-width:100% }` caps the empty desk. Touch targets are ≥44px and
inputs 16px by design. The top bar's fixed children (menu, search, +, count ≈
176px + gaps + dot/ident ≈ 234px) leave ~177px for the title at 411px, which
truncates rather than wraps. No fixed width that overflows was found. So
"layout hell" here is cumulative layout shift from mounts and the full-screen
swap, not a broken layout at that width.

## What a unit test can and cannot prove

The desk's environment is happy-dom, which does no layout, so no test measures
CLS. The tests prove the render decisions: that the shell is painted before the
data, that a region holds its box while its content is empty, that nothing
mounts into a layout that is already painted. Concretely, for source #1: render
`App` with `authed === null` and `phone === true` and assert the phone header
(`.pHead`) is already in the DOM before `authed` becomes true — the shell stands
in place of a full-screen swap. For #3: assert the origin-ask strip's box does
not change height when `asks` goes from empty to non-empty (or that it is inside
the scroll). These are the two specs the plan added
(`sp_1ma3egpjq6mk0cx9xvap6d`, `sp_1ma3egpjq8b9hx2q19bkts`).

## A correction to the plan's framing

The plan says `/plans` is "polled every 3s". It is every 30s: `POLL_MS = 30_000`
(`plans.ts:611`), and the report's `/plans` requests are ~30s apart (t=11420,
41422, 75982, 105982…). The polling is a lower-frequency refresh, not a 3s one;
it does not change the ranking above, but the number should not be repeated.