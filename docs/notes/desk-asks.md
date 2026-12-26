# The ask layer on the desk (desk-asks, 2026-12-25)

docs/product.md principle 12 (5d414993, efbdbf2f, e5970b6f): the desk is
the base, an overview of what is happening; the ask system adds
organization to it on the desk's own surfaces, grouping and labelling what
the desk already shows, with no surface of its own. **Two layers** (Carl:
"a bullet proof desk that can't fuck up, and the ask system that enhances
organization and complexity management"): the base works whole on its
own, and a missing, late or wrong ask layer, or one that throws, leaves it
as it is.

This note maps the Asks view (desk/src/asks/, its switch asks/toggle.ts,
App.tsx's branch) onto the desk. It is design only, with no code.

- **Today:** docs/graphs/desk-asks/desk-asks-today.yaml. These are the 30
  nodes the Asks view and the desk surfaces it overlaps are made of. All
  are current, and every edge is an import the code has.
- **The change:** docs/graphs/desk-asks/desk-asks.yaml, in phases a to h.
  To draw the diff:

      bin/graph-view --base docs/graphs/desk-asks/desk-asks-today.yaml --change docs/graphs/desk-asks/desk-asks.yaml

- **Mockups:** on the changed nodes, at 1440x900 and 390x844, in
  /mnt/ssd/games/.cache/dun-ux/graphs/mockups/desk-asks/. They are not
  hand-drawn. Each is the desk's real DOM and stylesheet, captured from
  the sandbox's render of the perf and streams fixtures, with the side
  bar's sections regrouped from the components' own classes and the title
  bar's link relabelled (mk.py beside them). The capture was a scratch
  change to tools/uxdesk/browse.mjs, which was not committed. Today's
  renders of the same screens are on today's nodes.

The test of every increment below is that the overview stays usable. The
organization groups and labels what the desk already shows: sessions
nested under their ask, an ask's state, its signal and its act on its
row, needs-you first. It adds no window or panel.

## Why the first attempt was unusable

From the history, quoted. One correction to the premise first. The only
"unusable" on record is the Asks view's own: "Carl, after the Asks view
shipped unusable" (docs/graphs/README.md, 2026-12-22). Nothing records
an earlier in-desk organization that failed. The Asks view was built
beside the desk by the incremental rule ("each one ships a working desk;
old beside new", docs/asks.md "Phases"; "a setting beside the old desk
(which stays as it is)", decisions.md 2026-12-21). The reason "unusable,
hence the split" first appears on 2026-12-25 (efbdbf2f). The causes
below are the Asks view's, and those of the in-desk ask surfaces of
12-16 to 12-19 that it was built to replace.

| # | cause | evidence | removed by the model, or avoided by design |
|---|---|---|---|
| 1 | Overlapping surfaces for the person's tasks | product.md gaps, "the person's tasks": "shown in three overlapping desk surfaces (the Plans window, Your asks, the Asks view) … features land in one or the other … and trials run in both"; decisions.md 2026-12-21: "approvals, documents and discussions each worked several ways" | **Design.** The model changes where data comes from, not how many places draw it. Here every feature lands on one desk surface, and the duplicates are removed (phase h) |
| 2 | The chat went missing: no composer, unreachable from Discuss, no way to start | 07e2384f 12-22, Carl: "there is NO chat view that I can tell", "let's go back to what WORKS. chat with a context"; f655c4fe: "No way to start a new context or chat with one?"; graph-before-change: "'you can't reach a composer from Discuss' went unseen" | **Design.** The ask's chat is the desk's session window, untouched; organization only labels its row and title bar |
| 3 | Too much content: every file and link a chat named | 7ad6dd74 12-22: "the scraped files and links stay out (Carl 2026-12-22: 'TOO MUCH')" | **Design.** Rows carry the host's one signal line; resources stay in the desk's In this chat row |
| 4 | Visual clutter: boxes, chips, cards | decisions.md "What opens…" 12-20: "no borders, chips or cards"; f60ad1eb, f7a4d076 (unboxing) | **Design.** The mockups use the side bar's own row, dot and line |
| 5 | Asks clouded the chat; pinned items floated over progress | 8257d281 12-18: "asks and proposals CLOUD the originating session"; 8ca393ce: "jammed at the top, floating over progress" | **Design.** The ask line is one line in the title bar's existing link slot, not in the transcript |
| 6 | A phone layout and text box of its own | 13ef9537 12-19: "Your asks UI on mobile is very bad"; 024ddb81 12-21: "should not have generic text box … use the standard chat interface" | **Design.** No second phone layout: the phone's drawer is the side bar (phase f) |
| 7 | States derived in the desk from polled lists flapped and lagged | docs/notes/asks-latency.md: "flaps in 6 of 10 on the lists path, 0 of 10 on the model"; budgets.md: Done for 94-267 ms before Working; c0da6fa2, 01dcf412 | **Both.** The model removed it for the asks: d2b9b393 deleted the 4 s reads. The rows must read the AskView, never re-derive. Rows that move under the pointer stay a design rule (103d340c) |

Process, not UI, as an inference: the Asks view was "redesigned … from
memory" (graph-before-change), and every trial passed from seeded
fixtures (trials-blind-from-fresh). This map and blind trials from fresh
answer both.

## The layer boundary

The base desk is sessions, chats, tabs, tools, what is running, the side
bar's session rows, the phone, reconnect and start. The ask layer is
asks, plans, proposals, questions, what needs you, Your asks, Overview
and the Asks view. Ask code is desk/src/asks, plans, yourasks, overview
and model/asks.ts. Ask data is /plans, /asks/yours and the AskView on
the host model's chat records.

**Where the base leans on the ask layer today** (an audit of the imports
and renders; file:symbol):

- **Imports into base files.**
  - App.tsx: WaitingLink, YourAsksLink, AsksView, useAsksView, usePlansNow, PlansWin, OverviewWin.
  - tiles/SessionTile.tsx: useAsksView, AskCard, liveAskOf, refreshPlans, and ChatAsks' AskLine, answerNotice, callOutcomes, callToPerson, useChatAsks, openWaiting, WaitingLink, YourAsksLink.
  - tiles/Composer.tsx: openWaiting, plansNow, askKey.
  - nav/SideNav.tsx: setAsksView, needsText, usePlans and plan text helpers, ownedItems, useYours, bySession, queueOf.
  - nav/tree.ts: plan types and shortTarget.
  - phone/Phone.tsx: OverviewWin, PlansWin, usePlansNow, queueOf.
  - background/Background.tsx: usePlansNow.
  - tools/ToolWin.tsx: AskCard, liveAskOf, usePlans.
  - artifact/ResourceWin.tsx, InThisChat.tsx, res.ts: AskAnswerBar, ProposalDoc, ItemDiscussion, usePlans, plansLoaded, asks/data textOf, asks/model abs.
  - EmptyDesk.tsx: needsText, setAsksView, usePlans.
  - store.ts, notify.ts, pwa.ts: plansNow, refreshPlans, onPlans, plansLoaded.
- **Base surfaces that show ask fields.**
  - The side bar's Asks entry and its count, Overview's count, and the Waiting on you, Your asks and Tasks sections (SideNav.tsx). The trees under session rows (nav/tree.ts sessionTree, from plans).
  - The tab header's resource dot (App.tsx, resDot with open asks) and its WaitingLink and YourAsksLink.
  - SessionTile's ask lines and the live permission card, which is rendered by the ask layer's AskCard. ToolWin has the same card.
  - InThisChat's asks and proposals (res.ts resourcesOf).
  - The phone's queue count and rail pips.
  - The notification badge (notify.ts, pwa.ts).
  - EmptyDesk's "1 needs you" and Switch to Asks.

**What fails, and how.** Missing and late ask data already fail safe:
- a host with no /plans answers 404 and the lists stay empty (plans.ts, yourasks.ts);
- no base surface waits on an ask fetch to draw;
- the record parsers (toPlan, toAsk, toYourAsk) drop bad fields and coerce unknown states.

So the real fault is **a throw while rendering**, and only the tiles'
bodies have a boundary. Three findings break principle 12 outright:

1. **A broken Asks view locks the person out.** The switch is in
   localStorage (asks/toggle.ts), and App.tsx draws AsksShell in place
   of the desk with no boundary of its own. A throw there is the
   desk-wide error screen (main.tsx), and its Try again draws the same
   view. The way back is clearing site data. A likely trigger is
   model/asks.ts asksFromModels reading `v.tree.map` and `t.plan.replace`
   unchecked.
2. **The side bar and the tab headers sit outside every boundary.**
   SideNav, the tab dots calling resDot, and WaitingLink and YourAsksLink
   (App.tsx) render outside the tile-body boundary. A throw in ask code
   they call takes down the whole desk.
3. **The phone has no boundary at all.** Phone.tsx draws PlansWin,
   OverviewWin, SessionTile, the rail and the queue count unguarded.

Smaller ones:
- A base control is drawn by ask code. Approving a tool's permission
  goes through plans/AskCard (SessionTile, ToolWin), so an AskCard bug
  blocks a tool.
- An ask resource on a host whose plans never load waits on "Reading
  it…" for good (ResourceWin, ArtifactWin): stuck, not blank.
- The three ask sections always show, even with no ask data (SideNav,
  "always show"), so the base side bar is not unchanged without the
  layer.
- store.ts set() calls its subscribers with no guard. A throw in
  notify.ts's or pwa.ts's ask-reading subscriber would stop every later
  store update. This is an inference: the parsers make it unlikely.

**The cut, for each.** Ask records are optional extras on a record. The
enhancement renders inside its own boundary, and its absence leaves the
base surface unchanged.

| dependency | cut |
|---|---|
| App's Asks view branch | its own boundary, whose fallback turns the switch off and draws the desk; guard asksFromModels' tree and plan reads |
| SideNav's ask sections, the Asks entry, the trees | each inside one `AskBoundary` (fallback: nothing); Waiting on you's waiting sessions are base and stay a base list; the ask headings hide when no host has ask data; a throw in the tree leaves the session row |
| tab header: resDot, WaitingLink, YourAsksLink | boundary; fallback the base dot and no link |
| SessionTile's ask lines, InThisChat | a boundary each; the chat draws without them |
| the permission card through AskCard | a base Allow and Deny as the fallback (or a base renderer for it) |
| ResourceWin and ArtifactWin on an ask that never loads | "not available on this host" after a 404 or a time box, not "Reading it…" |
| Phone | a boundary per window and around the count |
| notify.ts, pwa.ts subscribers; store.ts set() | try/catch inside the subscriber; set() isolates each subscriber |
| every ask hook (usePlans, useYours, the AskView fields) | one seam that answers empty when the layer is off, late or throwing; a base surface never branches on whether asks have loaded, only hides ask parts |

In the proposal graph this is askBoundary, phase a.

## The proof: tests to write

The base desk's core flows run three ways, and each passes as with the
layer on:
- **absent:** no /plans, no /asks/yours, no AskView on any record;
- **late:** ask data arrives after the flow's first screens;
- **throwing:** every ask hook and ask component throws.

The flows:
- the desk loads;
- a folder is added and a chat started;
- a message is sent and answered;
- a tab is opened, moved and closed;
- a tool's permission is allowed;
- a reconnect resumes;
- the phone's drawer opens a session.

Two ways to run them:
- **Vitest:** an `asks: off | late | throw` seam on the ask hooks, and an
  App render per flow, the existing happy-dom tests' pattern.
- **Sandbox:** a fixture variant with no ask records (the empty and site
  fixtures nearly are), plus a desk build flag that makes ask code throw
  (VITE_UX_ASKS=throw, beside VITE_UX_STATE), walked blind at both
  widths.

In the proposal graph this is baseProof, phase a. An ask change merges
only with it green.

**Already covering the base alone:**
- **Vitest with every fetch 404 (no plans):** nav/sections.test.tsx,
  tiles/logscroll.test.tsx, tiles/stopask.test.tsx, emptydesk.test.tsx.
- **Vitest with no plans set:** instant.test.tsx,
  phone/railwire.test.tsx, background/background.test.tsx,
  tiles/queuedrow, composerhistory and composerbar, nav/subdot,
  nav/groups, agents/subof, usage/spend.
- **Goals walked on the desk:** ux/goals/fresh-start.md and
  instant-open.md (empty fixture), and new-ask.md's old script (site).
  chat-with-ask.md is mostly chat.
- **Gaps:** no test throws from ask code, and none exercises the
  desk's Boundary. The stream, proposal, budget and finished goals all
  need the layer.

## The fragility found on the way

What can make the base desk blank, stuck or wrong, regardless of asks. It
is ranked by how often it bit (aw4 dun, open and resolved, and git log
since 12-01; the counts are what was found).

| # | cause | bit | evidence | state; does phase 0's model remove it |
|---|---|---|---|---|
| 1 | dund missing, killed or on a pruned build behind a live gateway: every prompt fails | ~9 fixes | e3268c35 12-23 (dund on pruned build 585), 52de24d9 12-18 (dund died with the gateway's cgroup), 0ed6fe9c, 9da9c518, cdc5b101; i_1m9w8t6s8e4tw18es80bgn | mostly fixed; steps 7 and 9 (i_1mahvfmzefrmzq4k3wdh7t, i_1majcsxgg43be9rwmn6f6j, open though merged) |
| 2 | State derived from polled lists flaps and lags | many | asks-latency.md; c0da6fa2, 719cf0f3; timers left: background.ts 10 s, plans/living.ts 5 s and 1 s, OverviewWin 5 s, JobView 2 s; i_1majgaye86j4c5s1s5etwx, i_1majkabce6rrt9trqg1cdt | removed only for what is in the model; Background, Overview and living items still poll |
| 3 | A session's load replays its whole log: slow opens, reconnect loops | ~5 | i_1m9w3ad39dwhnyb7txcp5j (replay overflowed the 8192 queue, endless reconnect), i_1m9vx96xyapmj8vfzf78p7, 9103c986, b46bcae2; **open:** i_1m9xt98gj4zr3jygaxkr2f (the cold path) | partly open; no, the transcript is not a model record |
| 4 | The transcript's scroll and paging fight the person | ~8 | 497e0017, ff9ef1e9, db667631, 30a18457 (12-15), 39c0996e; i_1m9vvfn855mbs6tf0rhw64 | fixed; no |
| 5 | The composer and queue: doubled, stuck "queued", input lost | ~6 | 3b218fb1, f9c46c48, e55eaf77; i_1manwx2yw8dndazbxktayj, i_1ma0bq0788hb7pfv8ka46z, i_1m9xn92qn9ze7k2vay5ehh (typed input lost, cause unknown) | partly open; step 5 covers loss, not the doubled rows |
| 6 | Reconnect, relay and the phone's resume | ~6 | c9e389da, 604fc97c, a58eb15a, bedf3170; **open:** i_1m9q69nxy75j9jefkgsxg7 (a replayed Noise msg1 detaches a live relay session), i_1m9m276nb987chvfcgwecj | open in part; step 3 resumes the model, not the transport |
| 7 | Opening a chat shows nothing, or the first attach misses events | ~6 | i_1ma5c4cbda187487vhta4b, i_1ma5vt6pv81wdzv35bjqaz, 168c47fd, 3fd2ed1e, 0ae6ee5c | mostly fixed (2c2c58cb, instant open) |
| 8 | Start-up blank and the phone's layout shift | ~5 | phone-layout-shift.md (one line for 11.4 s, then the whole view swapped; shift 0.415 against 0.25); i_1ma1de0x3epsmyzamme84f, i_1m9j4mxkn4psjtxfwkvjbw, i_1ma4vchm50pvh3ggd477kc; d9a24477 | mostly open; phase 1's shell |
| 9 | Error noise and stray async work | 2 | i_1m9vn1k2dfw8xtat3w85fk (ResizeObserver as a crash, 23 sightings; fixed by fb2818d5, still triaged), 2ee0fc96 | fixed |
| 10 | The three render boundaries' gaps (above) | not yet seen | this audit | open; phase a |

A stale build after an update was looked for and not found. version.ts
offers Reload, and the service worker has no fetch handler.

The largest live risks to the base desk are the cold-path load
(i_1m9xt98gj4zr3jygaxkr2f), the relay replay (i_1m9q69nxy75j9jefkgsxg7)
and the unbounded renders (#10). Only #10 is this map's to fix. The rest
are the base's own and need issues of their own.

## The inventory: each Asks-view feature on a desk surface

"Done" means the desk already does it and the Asks view's copy just
goes. Flows are ux/goals/; "old" is the goal's desk script, walked blind
at both widths before the Asks-view piece is removed.

| feature (Asks view) | desk surface it enhances | what that surface shows today | the change | done? | flows and trials |
|---|---|---|---|---|---|
| the rail's contexts with "N need you" (AsksDesk, railOf) | the side bar's Projects mode (ProjectsView), each folder's row | the folders and their subprojects, no counts | a folder's row says "2 need you", from its sessions' AskView states (phase e) | no | new-ask old, fresh-start old |
| the list by Needs you / Working / Done, each row's signal and act (AskGroups, AskRow, signalWords) | the side bar's session rows (SideNav, SessRow) | Waiting on you (queue rows, waiting sessions), then Pinned, Today, Earlier by time; a row's line is its last message or tool | an ask's row moves to Needs you or Working by its AskView state, each session once; its line is the host's signal; its act (Review, Open) at the line's right; Today and Earlier keep everything else (phase b). The 12-12 decision had these groups by state, from the desk's own guesses: now from the model | partly (12-12 groups, since replaced) | finished-ask, approve-proposal, chat-with-ask, withdraw-proposal, stream-waiting; trials flow-finished-ask-old, flow-approve-proposal-old |
| an open ask's plan steps beside its focus item (AskPanel's steps) | the row's tree (TreeRows, nav/tree.ts) | tracked steps and sub-agents under a count, folded, from /plans | the ask's tree from the model, steps and their owners at any depth, each with its own signal (phase c) | partly | finished-plan, stream-child, stream-delegated |
| How it went (AskPane "how") | the ask's own session window | the chat itself, folded tool calls | nothing: the chat is how it went | **done** | finished-ask old |
| Started here: the streams it started (askPanelChildren) | the row's tree | a stream already shows under the ask's count (the streams capture: "api Fix the login 1") | from the model's tree, named by folder, with its signal (phase c) | mostly | stream-child old, stream-delegated old |
| the waiting line, "Waiting on fix-signup › add-tests" (AskPanel, waitOf) | the row's line, and the title bar's "N waiting on you" slot (ChatAsks WaitingLink) | the row: last tool line; the slot: "N waiting on you", hidden at 0 | the row's line is the host's signal; the slot reads "Waiting on fix-login · idle" with Open on the deepest node (phases b, d) | no | stream-waiting old |
| the up-link chain (chatUpLink) | the title bar (UpLink) | the chain from the model, each a link (the Asks view hides it) | nothing | **done** | stream-child old |
| New ask from a context (NewAsk, lastFolder) | Today's + and a Projects folder's start | a new session, in the folder picked | nothing; the folder is the context | **done** | new-ask old, fresh-start old, instant-open old |
| the phone's one list (AsksPhone) | the phone's drawer (Phone, the side bar as a drawer) | the side bar's rows | the same rows as b to e, nothing of its own (phase f) | after b to e | every flow at 390x844 |
| stream tabs beside the ask's chat (ChatTabs) | the tiles' tabs (TabStrip) | any chat opens as a tab beside the others, split and resized | nothing | **done** | stream-child old |
| the fixed pane: one item at a time (FocusPane, DiscussMain) | resource tabs (ResourceWin, InThisChat) | each resource with its own chat, several at once | nothing | **done, better** (product.md gaps) | discuss-artifact old, finished-ask old |
| the ask's needs bar: Approve, Send back, Withdraw (NeedsBar) | a proposal's resource tab (ResourceWin with AskAnswerBar), the queue (QueueView) | the answer bar on the proposal's tab; the queue one at a time | nothing; the row's Review opens the tab | **done** | approve-proposal old, revise-proposal old, withdraw-proposal old |
| the artifacts list (artifactsOf) | the In this chat row | the chat's files, proposals, questions, jobs | nothing | **done** | discuss-artifact old |

Eight of thirteen are done on the desk today. The real work is the
rows (b), the tree from the model (c), the title bar's line (d) and a
folder's count (e). All four relabel or regroup something the desk
already draws.

## What the Asks view's arrival duplicated: the reverse list

These are desk surfaces that the organized rows make redundant, each
with what it does that nothing else does. That unique part needs a home
before the surface goes.

| surface | duplicated by | what only it does | so |
|---|---|---|---|
| the Asks view (and its switch, the side bar's Asks entry, EmptyDesk's Switch to Asks) | b to f | nothing once the inventory's rows pass | removed in g |
| AsksPhone, the separate phone layout | the phone's drawer (f) | nothing | removed in g |
| the side bar's Waiting on you section | Needs you rows | a pinned queue item; a live permission request of a session that is not an ask | the permission request is its session's row (waiting) in Needs you; pins become the row's pin; removed in h |
| the side bar's Your asks section | an ask's row | none in the section | removed in h |
| the Your asks window (YourAsksView, AskItemView) | partly, the Done rows | the person's own requests with Accept, Drop and Reopen; the journal; search over words and resolutions | **kept**, opened from a chat's title bar and the switcher |
| the Plans window's list of asks (Waiting on you as a list) | Needs you rows | the filter to one kind | removed in h |
| the queue (QueueView) | nothing | one at a time with its briefing, Later and Next | **kept** until phase 4's question artifact |
| the side bar's Tasks section and TasksView | the rows' trees | "N tasks running · M waiting" across every plan, and plans whose session is not in Today | the summary moves to the Needs you and Working headings' counts; removed in h |
| Overview (OverviewWin) | Needs you rows, for owned items | watches and unmet cross-plan needs ("checked on their behalf") | removed in h only once a node's waits show on its tree; until then kept |

## The increments, in order

Each one keeps the desk working:
- the enhancement lands on the desk while the Asks view still stands
  behind its switch;
- its flows pass blind on the desk at both widths;
- only then is the Asks-view piece removed.

Nothing here writes data or changes the gateway. Upgrade and hand-off
are a page load, and rollback is a revert of the desk build. The
setting is in localStorage.

| phase | what lands | keeps working because | check | rollback |
|---|---|---|---|---|
| **a. The boundary and its proof** | askBoundary: the cuts above, including the Asks view's own boundary that falls back to the desk; baseProof: the tests and the build flag | no visible change; only failure paths change | baseProof green (absent, late, throwing); make test-changed; every existing trial | revert; the boundaries are additive |
| **b. Ask state on the rows** | navModel reads each record's AskView (optional); the groups Needs you, Working, Today, Earlier; the row's line and act | behind the side bar setting "Group by what was asked", default off; off is today's rows; the Asks view is untouched | with it on: finished-ask, approve-proposal, chat-with-ask, withdraw-proposal, stream-waiting old scripts, blind, at both widths; baseProof with the layer throwing shows today's rows | the setting off; or revert |
| **c. The ask's tree under its row** | TreeRows from the model's tree | the same setting; off is today's tree from /plans | stream-child, stream-delegated, finished-plan old, blind | the setting; revert |
| **d. The title bar's ask line** | ChatAsks' slot relabelled; Open to the deepest node | the same setting; off is "N waiting on you" | stream-waiting, approve-proposal old, blind | the setting; revert |
| **e. A folder's count in Projects** | ProjectsView's "N need you" | the same setting | new-ask, fresh-start old, blind | the setting; revert |
| *flip* | the setting defaults on | b to e passed blind | the old scripts again with the default | default off again |
| **f. The phone** | nothing new: the drawer carries b to e; a boundary per window from a | | every flow above at 390x844, blind | the setting |
| **g. The Asks view goes** | AsksView, AskPane, toggle.ts, App's branch, the Asks entry, EmptyDesk's Switch to Asks; the asks scripts retire to the old (desk) ones | everything it did is on the desk (the inventory) | the full blind set on the desk; graphview with the asks flows' graphs retired | revert; a browser with dun-acp.asksView=on just gets the desk (the key is ignored) |
| **h. The duplicates go** | Waiting on you and Your asks sections, the Plans window's list, Tasks; Overview only once a node's waits show on its tree | their unique parts are homed (the reverse list) | the queue and Your asks window still reachable; F3 and F17's flows | revert |

The goal files' "## Script: asks" sections and their flow graphs retire
in g. Their "old" scripts become the desk's, renamed by the coordinator's
call (below).

## Choices

**Decided, listed for veto.**
- Stream tabs are the desk's tabs. The fixed pane is the resource tabs.
  The up-link is UpLink. How it went is the ask's chat. Started here is
  the row's tree. New ask is + in a folder. The needs bar is the
  proposal's resource tab. The desk already does each of these, so no
  Asks-view component moves whole.
- The rows read the host's AskView and derive nothing. An old host, or a
  session that is not an ask, draws today's row.
- The boundary and its proof come first (phase a), before any
  enhancement.
- No new window or panel. The ask's line takes the title bar's existing
  "N waiting on you" slot.
- The act sits at the right of the row's line (primary on the right):
  Review for a proposal, Open for the deepest open node.
- The queue and the Your asks window are kept. Only their side bar
  sections and the Plans window's list go.
- Mockups are the desk's captured markup regrouped, not hand-drawn
  boxes. The scratch capture was not committed.

**Contested.**

1. **Can the organization be folded or turned down on the desk?**
   Recommend yes: one side bar setting, "Group by what was asked", like
   the line-under-the-name setting (decisions.md 12-12). It is off until
   b to e pass blind, then on by default; off draws today's rows exactly.
   - *Pros:* the boundary is visible and testable from the screen; an
     escape hatch if a grouping misleads; increments ship dark.
   - *Cons:* two states to keep usable; it can read as the old switch
     again, though here it is one setting on one desk, not a second desk.
   - *Risks:* features creep into "on only"; baseProof must run the off
     state too.
   - *Confidence:* 70%. "No switch" was the coordinator's, not Carl's
     (efbdbf2f), so this is his call.
2. **The groups: asks by state first, then time, or every session by
   state?** Recommend Needs you, Working (asks, by AskView), then Today
   and Earlier (everything else, as now).
   - *Pros:* the overview stays a list of sessions; asks only lift
     what needs the person.
   - *Cons:* a plain session that waits on the person sits in Today, not
     Needs you, unless it is counted there too (as Waiting on you counts
     it today).
   - *Risks:* rows jump between groups. They hold still under the
     pointer (103d340c), and the AskView doesn't flap.
   - *Confidence:* 60%. The alternative is the 12-12 decision's state
     groups for all sessions.
3. **Folders: group the rows by context, or count in Projects only?**
   Recommend counts in Projects, with the folder kept in each row's name
   as now.
   - *Pros:* the 12-12 decision ("groups follow the states, not the
     windows") holds; needs-you ranks across folders (tenet 3).
   - *Cons:* the Asks view's folder-first reading is lost from the main
     list.
   - *Risks:* Carl may want folder-first. It was the Asks view's spine.
   - *Confidence:* 55%.
4. **Review: the proposal's resource tab, or the queue?** Recommend the
   resource tab of the ask's chat (where its own chat is, principle 8),
   with the queue kept for working through several.
   - *Pros:* one place per proposal; the desk has it.
   - *Cons:* two ways to answer remain until phase 4.
   - *Confidence:* 60%.
5. **Remove the Asks view at once (g), or piece by piece?** Recommend at
   once, after b to f pass. A half Asks view is a third surface. The
   switch keeps it reachable until then.
   - *Cons:* g is a large delete.
   - *Risks:* a flow only the Asks view passed. The inventory says none.
   - *Confidence:* 75%.
6. **Overview: remove in h, or keep until a node's waits are drawn?**
   Recommend keeping it until then. Its watches and unmet needs have no
   other home.
   - *Confidence:* 70%.
7. **Rename the goals' "old" scripts to "desk" in g?** Recommend yes,
   with graphview's `view: old | asks` becoming `desk`.
   - *Cons:* it churns every flow graph.
   - *Confidence:* 50%. It can wait.
