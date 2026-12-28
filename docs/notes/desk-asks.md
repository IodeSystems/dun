# The ask layer on the desk (desk-asks, 2026-12-25)

docs/product.md principle 12 (5d414993, efbdbf2f, e5970b6f, 2499e892): the
desk is the base, an overview of what is happening; the ask system adds
organization to it on the desk's own surfaces, grouping and labelling what
the desk already shows, with no surface of its own. Its sub-bullets, all
Carl's of 2026-12-25:
- **Two layers** ("a bullet proof desk that can't fuck up, and the ask
  system that enhances organization and complexity management"): the base
  works whole on its own, and a missing, late or wrong ask layer, or one
  that throws, leaves it as it is.
- **Nothing disappears.** A row stays in its section when its state
  changes; its mark changes. Only the person folds: an ask's tree stays
  shown when done. Since 2026-12-26 this is **Pinned, active, recent**
  (Carl: "all pinned, 10 active (configurable) + all that need you, and
  then the rest is recent"): every row is in one of the three; a row
  leaves Active for Recent only by being cleared or by Active's count,
  never off the bar; Recent is a list shown whole, newest first, not a
  tail or a fold. Built in both layer states (phase e, as built, below).
- **Grouping labels, it does not move.** Since 2026-12-26 this is
  **grouped by responsibility, the folder as context** (Carl: "We want
  to group by responsibility then by context, right? So I don't have
  super headers per context folder."): one layout, no setting. Needs
  you, Pinned, Working, Waiting on others, Recent, each a quiet tinted
  container; the folder is at the right of each row's second line, not
  a header. A row changes section only when its state does. See
  "Grouped by responsibility, as built" below; the folder groups of
  phase b are gone.

This note maps the Asks view (desk/src/asks/, its switch asks/toggle.ts,
App.tsx's branch) onto the desk. Phase a (the boundary and its proof),
phase b (the rows grouped by folder, behind a setting), phase c (the
ask's tree under its row, behind the same setting), phase e (Pinned,
active, recent), phase g (the Asks view removed, moved ahead of c and
d at Carl's word on 2026-12-26) and phase h (the duplicates removed,
Carl's "Yes" of 2026-12-26) are built (below); the rest is design.

- **Today:** docs/graphs/desk-asks/desk-asks-today.yaml. These were the
  30 nodes the Asks view and the desk surfaces it overlaps were made of;
  since phase g the Asks view's nine are gone and 21 are left. All are
  current, and every edge is an import the code has.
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
organization groups and labels what the desk already shows: the session
rows under their folder's header, an ask's state as its row's mark, its
signal and its act on its row, its tree under it, and Needs you above
the folders repeating what needs the person. A state change changes a
mark, never a row's place. It adds no window or panel.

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
  - The phone's queue count (the rail's pips went 2026-12-26, docs/decisions.md "The phone's gutter rail goes").
  - The notification badge (notify.ts, pwa.ts).
  - EmptyDesk's "1 needs you" and Switch to Asks.

**What fails, and how.** Missing and late ask data already fail safe:
- a host with no /plans answers 404 and the lists stay empty (plans.ts, yourasks.ts);
- no base surface waits on an ask fetch to draw;
- the record parsers (toPlan, toAsk, toYourAsk) drop bad fields and coerce unknown states.

So the real fault is **a throw while rendering**, and only the tiles'
bodies had a boundary. Three findings broke principle 12 outright; phase
a fixes each (below, "Phase a, as built"):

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
   OverviewWin, SessionTile, the rail (since removed) and the queue count unguarded.

Smaller ones:
- A base control is drawn by ask code. Approving a tool's permission
  goes through plans/AskCard (SessionTile, ToolWin), so an AskCard bug
  blocked a tool. Fixed in phase a: the plain PermissionCard answers it.
- An ask resource on a host whose plans never load waits on "Reading
  it…" for good (ResourceWin, ArtifactWin): stuck, not blank. Fixed in
  phase a once the read ends; a read that never answers still waits.
- The three ask sections always show, even with no ask data (SideNav,
  "always show"), so the base side bar is not unchanged without the
  layer.
- store.ts set() calls its subscribers with no guard. A throw in
  notify.ts's or pwa.ts's ask-reading subscriber would stop every later
  store update. This is an inference: the parsers make it unlikely. Not
  yet cut.

**The cut, for each.** Ask records are optional extras on a record. The
enhancement renders inside its own boundary, and its absence leaves the
base surface unchanged. The last column is what phase a built.

| dependency | cut | phase a |
|---|---|---|
| App's Asks view branch | its own boundary, whose fallback turns the switch off and draws the desk; guard asksFromModels' tree and plan reads | **built**; the desk-wide error screen's Try again turns the switch off too |
| SideNav's ask sections, the Asks entry, the trees | each inside one `AskBoundary` (fallback: nothing); Waiting on you's waiting sessions are base and stay a base list; the ask headings hide when no host has ask data; a throw in the tree leaves the session row | **built**, but the headings still show with no ask data; with phase b's setting on, Needs you takes Waiting on you's place and its ask parts are each held; the side bar has a boundary of its own too |
| tab header: resDot, WaitingLink, YourAsksLink | boundary; fallback the base dot and no link | **built** |
| SessionTile's ask lines, InThisChat | a boundary each; the chat draws without them | **built**, with useChatAsks' reading and the call-line helpers |
| the permission card through AskCard | a base Allow and Deny as the fallback (or a base renderer for it) | **built**: the plain PermissionCard, in the chat and the tool window |
| ResourceWin and ArtifactWin on an ask that never loads | "not available on this host" after a 404 or a time box, not "Reading it…" | **built** for a read that ends (404, error) or an unreachable host; a read that never answers still waits |
| Phone | a boundary per window and around the count | **built**: the window, the drawer's side bar, the rail (removed 2026-12-26) and the count |
| notify.ts, pwa.ts subscribers; store.ts set() | try/catch inside the subscriber; set() isolates each subscriber | not yet |
| every ask hook (usePlans, useYours, the AskView fields) | one seam that answers empty when the layer is off, late or throwing; a base surface never branches on whether asks have loaded, only hides ask parts | not yet: the data hooks are plain stores that cannot throw; what reads them is guarded |

In the proposal graph this is askBoundary, phase a.

**Phase a, as built.** desk/src/asklayer.tsx has the two tools:
- `AskLayer`, a boundary whose fallback is nothing or a base control;
- `askSafe`, for what a base surface computes from ask data.

Each records its failure once, in the debug panel's Errors and the
tracker. Every cut marked built above goes through one of them. A part
whose JSX the parent computes is given to AskLayer as a function, so the
computing happens inside the boundary.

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
  App render per flow, the existing happy-dom tests' pattern. **Built in
  phase a for absent and throwing.** desk/src/testdesk.tsx draws the
  whole App, on a laptop and a phone, with one session that has a chat,
  a tool call and a live permission. Its check is the session's row (the
  drawer's on a phone), its tab or head, its chat, a message sent and the
  permission answered, with no error screen anywhere.
  - baseproof.test.tsx runs it with every request 404, and checks that
    an ask on a host with no asks stops "Reading…".
  - baseproof.throw.test.tsx runs it with every ask part throwing (mocked
    modules) and checks that each throw was held where expected, and that
    the error screen's Try again draws the desk again. Until phase g it
    also checked that a broken Asks view gave the desk back; since g both
    files check that a browser that kept the switch on
    (`dun-acp.asksView=on`) gets the desk.
  - Not yet: late data, and the other flows (a folder added, a tab moved,
    a reconnect).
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
  phone/norail.test.tsx, background/background.test.tsx,
  tiles/queuedrow, composerhistory and composerbar, nav/subdot,
  nav/groups, agents/subof, usage/spend.
- **Goals walked on the desk:** ux/goals/fresh-start.md and
  instant-open.md (empty fixture), and new-ask.md's old script (site).
  chat-with-ask.md is mostly chat.
- **Gaps:** until phase a, no test threw from ask code and none
  exercised the desk's Boundary; baseproof.throw.test.tsx does both now.
  The stream, proposal, budget and finished goals all need the layer.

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
| 10 | The three render boundaries' gaps (above) | not yet seen | this audit | fixed in phase a |

A stale build after an update was looked for and not found. version.ts
offers Reload, and the service worker has no fetch handler.

The largest live risks to the base desk are the cold-path load
(i_1m9xt98gj4zr3jygaxkr2f), the relay replay (i_1m9q69nxy75j9jefkgsxg7)
and the unbounded renders (#10). Only #10 is this map's to fix, and phase
a fixed it. The rest are the base's own and need issues of their own.

## The inventory: each Asks-view feature on a desk surface

"Done" means the desk already does it and the Asks view's copy just
goes. Flows are ux/goals/; "old" is the goal's desk script, walked blind
at both widths before the Asks-view piece is removed.

| feature (Asks view) | desk surface it enhances | what that surface shows today | the change | done? | flows and trials |
|---|---|---|---|---|---|
| the rail's contexts with "N need you" (AsksDesk, railOf) | the side bar's session rows, grouped by folder (SideNav) | Pinned, Active, Recent (was Today, Earlier by time); the folder is in each row's name | with the layer on, the rows are grouped by folder under indentless headers, pinned folders first, then a fixed order; what needs the person is in Needs you above them and in its folder with its mark, so a folder needs no count (phase b). Projects is unchanged | **built** behind the setting (b), not yet walked | new-ask old, fresh-start old |
| the list by Needs you / Working / Done, each row's signal and act (AskGroups, AskRow, signalWords) | the side bar's session rows (SideNav, SessRow) | Waiting on you (queue rows, waiting sessions), then Pinned, Active, Recent (was Today, Earlier by time); a row's line is its last message or tool | an ask's row stays in its folder; its mark is its AskView state (needs you, working, done) and changes in place; its line is the host's signal; its act (Review, Open) at the line's right. Needs you, above the folders, repeats each ask that needs the person. A state change never moves a row (phase b); what is cleared goes to Recent, dimmed, once the bar is at rest (phase e). The 12-12 decision had groups by state, from the desk's own guesses: now marks, from the model | **built** behind the setting (b), not yet walked; Recent built (e) | finished-ask, approve-proposal, chat-with-ask, withdraw-proposal, stream-waiting; trials flow-finished-ask-old, flow-approve-proposal-old |
| an open ask's plan steps beside its focus item (AskPanel's steps) | the row's tree (TreeRows, nav/tree.ts) | tracked steps and sub-agents under a count, folded, from /plans | the ask's tree from the model, steps and their owners at any depth, each with its own signal; it is the side bar's only indent, folded and unfolded only by the person, and stays shown when the ask is done (phase c) | **built** behind the setting (c); finished-plan's script walked | finished-plan, stream-child, stream-delegated |
| How it went (AskPane "how") | the ask's own session window | the chat itself, folded tool calls | nothing: the chat is how it went | **done** | finished-ask old |
| Started here: the streams it started (askPanelChildren) | the row's tree | a stream already shows under the ask's count (the streams capture: "api Fix the login 1") | from the model's tree, named by folder, with its signal (phase c) | **built** behind the setting (c) | stream-child old, stream-delegated old |
| the waiting line, "Waiting on fix-signup › add-tests" (AskPanel, waitOf) | the row's line, and the title bar's "N waiting on you" slot (ChatAsks WaitingLink) | the row: last tool line; the slot: "N waiting on you", hidden at 0 | the row's line is the host's signal; the slot reads "Waiting on fix-login · idle" with Open on the deepest node, or "Waiting on you · …" with Review or Answer (phases b, d) | **built** behind the setting (b, d) | stream-waiting old |
| the up-link chain (chatUpLink) | the title bar (UpLink) | the chain from the model, each a link (the Asks view hides it) | nothing | **done** | stream-child old |
| New ask from a context (NewAsk, lastFolder) | Today's + and a Projects folder's start | a new session, in the folder picked | nothing; the folder is the context | **done** | new-ask old, fresh-start old, instant-open old |
| the phone's one list (AsksPhone) | the phone's drawer (Phone, the side bar as a drawer) | the side bar's rows; the separate list went in g | the same rows as b to e, nothing of its own (phase f) | after b to e | every flow at 390x844 |
| stream tabs beside the ask's chat (ChatTabs) | the tiles' tabs (TabStrip) | any chat opens as a tab beside the others, split and resized | nothing | **done** | stream-child old |
| the fixed pane: one item at a time (FocusPane, DiscussMain) | resource tabs (ResourceWin, InThisChat) | each resource with its own chat, several at once | nothing | **done, better** (product.md gaps) | discuss-artifact old, finished-ask old |
| the ask's needs bar: Approve, Send back, Withdraw (NeedsBar) | a proposal's resource tab (ResourceWin with AskAnswerBar), the queue (QueueView) | the answer bar on the proposal's tab; the queue one at a time | nothing; the row's Review opens the tab | **done** | approve-proposal old, revise-proposal old, withdraw-proposal old |
| the artifacts list (artifactsOf) | the In this chat row | the chat's files, proposals, questions, jobs | nothing | **done** | discuss-artifact old |

| a pending change on its row: "Approve · sending…", refused "Not done: approve · why" with Retry (AskRow, asks/data.ts overlayChanges) | the row's line (SessRow, nav/askrows.ts) | the row's line: "Approve · sending…", refused "Not done: approve · why" with Retry as its act | the row's line from overlayChanges (askrows.ts pending, asksByChat over the desk's changes) | **built** (h) | approve-proposal old |
| a running step's time against its box, "12m of 20m", "over 20m" (box.tsx BoxTime) | the row's word in the cost's place (askrows.ts) | how long the ask has worked ("12m") | on the running step's row in the ask's tree, at its right, from the step's started and boxAt (nav/box.ts; no gateway change); the row's own word is still how long it has worked | **built** on the tree (c) | budgets |
| "+ artifacts" on a file or link a chat names, kept per ask on the gateway's pins (refs/adder.ts, asks/data.ts useAdded) | the chat's details drawer (artifact/ChatDetails.tsx: what you opened from it, what it started, its plan) | what the person opened from the chat, what it started; no pin of one's own | a pin from the details drawer, if it is still wanted: **Carl's call**, not built (h) | no | discuss-artifact old |

Eight of sixteen were done on the desk before b; b, c and e built three
more (and the box's time, on the tree), and d the title bar's line; the
last three rows were found when the Asks view went (g), being only its
own. h built the pending change on its row. What is left is the "+
artifacts" pin, which waits on Carl's word that it is still wanted.

## What the Asks view's arrival duplicated: the reverse list

These are desk surfaces that the organized rows make redundant, each
with what it does that nothing else does. That unique part needs a home
before the surface goes.

| surface | duplicated by | what only it does | so |
|---|---|---|---|
| the Asks view (and its switch, the side bar's Asks entry, EmptyDesk's Switch to Asks) | b to f | what c and d bring, and the rows the inventory still lists as not done | **removed** (g, 2026-12-26, ahead of c and d) |
| AsksPhone, the separate phone layout | the phone's drawer (f) | nothing | **removed** (g, 2026-12-26) |
| the side bar's Waiting on you section | Needs you rows | a pinned queue item; a live permission request of a session that is not an ask | **removed** (Needs you took its place, 2026-12-26). The permission request is its session's row (waiting) in Needs you; a queue item no row holds is a row of its own there, with its pin, the pinned first; an item whose session has a row is that row, whose pin is the row's (Pinned). An answered item still leaves Needs you at once (it is an ask, not a row): no dimmed tail, as before |
| the side bar's Your asks section | an ask's row | none in the section | **removed** (h) |
| the Your asks window (YourAsksView, AskItemView) | partly, the Done rows | the person's own requests with Accept, Drop and Reopen; the journal; search over words and resolutions | **kept**, opened from a chat's title bar ("Your asks N", the chat's and its sub-agents') and the switcher ("Your asks", with its count, and "Your asks: the journal") |
| the Plans window's list of asks (Waiting on you as a list) | Needs you rows | the filter to one kind | **removed** (h); the filter has no home (Needs you's acts say the kind: Review, Answer). A window kept on it opens the queue |
| the queue (QueueView) | nothing | one at a time with its briefing, Later and Next | **kept** until phase 4's question artifact; opened from a Needs you row's act or queue row, the title bar's line, the empty desk and the switcher ("Waiting on you, one at a time") |
| the side bar's Tasks section and TasksView | the rows' trees | "N tasks running · M waiting" across every plan, and plans whose session is not in Today | **removed** (h). The counts are the Needs you and Working headings'; a plan opens from its session's tree, the chat's details (Plan) and the switcher ("Plan: site Launch the beta", every open plan, also one whose session no row holds). A tracked step whose move is the person's with no ask is on its session's tree in the wait colour, and in Needs you (2026-12-27, "Phase h, as built") |
| Overview (OverviewWin) | Needs you rows, for owned items | watches and unmet cross-plan needs ("checked on their behalf") | **kept** (h): a node's waits do not show on its tree yet (below, "Phase h, as built") |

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
| **a. The boundary and its proof** (built) | askBoundary: the cuts above, including the Asks view's own boundary that falls back to the desk; baseProof: the tests (the build flag not yet) | no visible change; only failure paths change | baseProof green (absent and throwing; late not yet); make test-changed; every existing trial | revert; the boundaries are additive |
| **b. Ask state on the rows, grouped by folder** (built; not yet walked blind) | navModel reads each record's AskView (optional) and each row's folder; the groups: Needs you (each ask that needs the person, repeated from its folder), then each folder under an indentless header, pinned folders first, then a fixed order; the row's mark, line and act | behind the side bar setting for the ask layer (on or off), default off; off is today's sections; a state change changes the mark and never moves the row; the Asks view is untouched | with it on: finished-ask, approve-proposal, chat-with-ask, withdraw-proposal, stream-waiting old scripts, blind, at both widths; a row's place checked across its state changes; baseProof with the layer throwing shows today's rows | the setting off; or revert |
| **c. The ask's tree under its row** (built; finished-plan's script walked, the blind walks not yet) | TreeRows from the model's tree, the only indent; folded only by the person, shown when done | the same setting; off is today's tree from /plans | stream-child, stream-delegated, finished-plan old, blind; a done ask's tree still shown | the setting; revert |
| **d. The title bar's ask line** (built; stream-waiting's script walked, the blind walks not yet) | ChatAsks' slot relabelled; Open to the deepest node | the same setting; off is "N waiting on you" | stream-waiting, approve-proposal old, blind | the setting; revert |
| **e. Pinned, active, recent** (built; was Recently cleared) | Today and Earlier become Active (all that need the person plus the latest 10, a setting) and Recent (the rest, whole, dimmed, newest first); with the layer on each folder's active rows then its recent ones; a cleared row moves only at rest | in both layer states: nothing disappears is the desk's rule, not the layer's; the rows are the ones already drawn, dimmed; closed sessions, in no section before, are in Recent | a done ask and a closed session each in Recent, dimmed, after the bar rests; a row opened from Recent back in Active; blind at both widths | revert |
| *flip* | the setting defaults on | b to e passed blind | the old scripts again with the default | default off again |
| **f. The phone** | nothing new: the drawer carries b to e; a boundary per window from a (built) | | every flow above at 390x844, blind | the setting |
| **g. The Asks view goes** (built 2026-12-26, ahead of c and d) | AsksView, AskPane, toggle.ts, App's branch, the Asks entry, EmptyDesk's Switch to Asks; the asks scripts retire to the old (desk) ones | the desk never depended on it; what it did that the desk does not yet (c, d, and the rows below) is listed to fold in | baseproof with the key on; graphview with the asks flows' graphs retired; the blind set on the desk still to walk | revert; a browser with dun-acp.asksView=on just gets the desk (the key is ignored) |
| **h. The duplicates go** (built 2026-12-26) | Waiting on you and Your asks sections, the Plans window's list, Tasks; Overview only once a node's waits show on its tree (kept: they do not yet) | their unique parts are homed (the reverse list) | the queue and Your asks window still reachable; F3 and F17's flows | revert |

**Phase g, ahead of c and d (Carl 2026-12-26, about 11:30 PST).** The
order was c and d first, then g once every inventory row passed. Carl, on
the side bar's Asks entry: "Clicking on asks gets me to a bad state - is
this the asks mode or is it a window to active asks? It looks like a mode
switch that makes back confusing." And: "I don't want the mode. I want the
benefits of the mode to be tastefully folded into the desk." So g went
first:
- **Gone:** asks/AsksView.tsx (and AsksPhone in it), asks/AskPane.tsx,
  asks/toggle.ts, asks/box.tsx, asks/focus.ts, asks/asks.css,
  Splitter.tsx, model/trace.ts, App's branch and its boundary, main.tsx's
  onReset to the switch, the side bar's Asks entry (Overview is first
  now), EmptyDesk's Switch to Asks (with something waiting it offers
  "Answer them one at a time", the queue), the chat's hidden up-link and
  resource tabs in that view, the "+ artifacts" adder, and the
  view-only parts of asks/data.ts and asks/model.ts (the route, new asks,
  the rail, the groups and counts). uxstate.ts takes the desk's selection
  only; tools/uxdesk/browse.mjs and bin/ux-desk take `--view old` only,
  and the sims run on the desk. The goals' `## Script: asks` sections,
  the walks desk-asks-view, asks-chat-first and asks-before, the scenario
  desk-asks-view, and the graphs flow-*-asks and the stream flows (their
  screens were the Asks view's panel) are retired; graphview accepts the
  view `old` only.
- **Kept:** everything the desk reads: the ask layer (asklayer.tsx,
  AskLayer, askSafe), the grouping setting, Needs you, nav/askrows.ts,
  model/asks.ts and the asks' shapes, Your asks, the queue, the Plans
  window, resource tabs.
- **A browser that kept the switch on** (`dun-acp.asksView=on`) gets the
  desk; the key is ignored, not cleared. baseproof.test.tsx and
  baseproof.throw.test.tsx check it at both widths.
- **Still to fold into the desk:** c (the ask's tree under its row, built
  since: below) and d (the title bar's waiting line, whose words were
  model.ts waitWords: in git at 200264e2; built since: below) go on as planned, on the desk
  alone; and the inventory's rows not done (above). No blind walk of the desk at both
  widths was run for g.

**Grouped by responsibility, as built** (Carl 2026-12-26; docs/product.md
principle 12, "Grouped by responsibility, the folder as context";
docs/decisions.md "The side bar groups by responsibility"). It replaces
phase b's folder groups and the setting below, which are gone.
- nav/grouped.ts `groupedNav` over navModel and the tiers: Needs you
  (each session waiting on the person, and each the ask layer says needs
  them, held in the order first seen; then the queue's items whose
  session has no row there), Pinned (every favorite, in its order),
  Working and Waiting on others (Active's rows that do not need the
  person, split by whether each waits on another; one count for both),
  then Recent's pane. Since 2026-12-27 Recent is per section: `recentOf`,
  a "Recent (N)" line under Needs you, Working and Waiting on others,
  each opening that section's Recent window (docs/decisions.md "Recent
  per section: a line and a window").
- Waits on another: the ask layer's wait (plans/askwait.ts `askWait`,
  `on: "node"`) for an ask whose own run is not working, else dund's
  plan `waitingOn`. Its words: "waiting on fix-login". While the bar is
  in use a row keeps its side of that split (`SplitHold`), as the tiers
  hold Active.
- A row's second line: its state (nav/rowstate.ts), then the ask's
  signal or what it last did, then its folder at the right, muted, cut
  first; "~" for the host's home; the host after the folder where two
  hosts have a folder of that name.
- Gone: nav/grouping.ts and its key `dun-acp.navGroupByAsk` (a browser
  that kept it on gets the one layout; the key is ignored), the folder
  headers, their folds (`folder:…` in `dun-acp.navFold`, ignored on
  read) and folder pins: the gateway's `nav-folders` section of
  pinned.json is no longer read or written by the desk, and is left as
  it is. The search finds a folder instead.
- The title bar's ask line (phase d) and the ask's tree (phase c) were
  behind the same setting; they are on for every chat that is an ask,
  each still through askSafe and AskLayer with today's slot and tree as
  the fallback.

**Phase b, as built (superseded 2026-12-26, above).** The setting is the side bar's "Group by what was
asked" (nav/grouping.ts, localStorage `dun-acp.navGroupByAsk`, off by
default), in the keyboard and side bar settings beside "under each
session's name". Off draws today's sections, and reads no model.
- **The base's grouping** is nav/grouped.ts `groupedNav`, over navModel:
  - Needs you, then Pinned (every favorite, whatever its state), then a
    group per folder (host and path), then New session… and All
    sessions · N. Your asks and Tasks follow until phase h. Hosts and the rest
    of the bottom are unchanged.
  - Needs you holds each session waiting on the person (base) or whose
    ask needs the person (the layer), each as "web · Summarize the work"
    with its line and its act. It also holds the queue's items whose
    session has no row there, as Waiting on you's rows.
  - The folders: pinned folders first in their pin order (shown even with
    no session today), then by name, then host; two hosts' folders of
    one name read "web · box", "web · hz". A folder's header is flush at
    its rows' edge, in weight with space above, with no chevron and no
    count; a click folds it (fold.ts, `folder:<host>\n<path>`, kept).
    Pin and + show on hover; a pinned folder's pin stays shown.
  - A row's place is held (`HeldOrder`): a row first seen takes the top,
    newest first within what is seen together, and keeps that rank. A
    state change or a turn's activity never moves it; being cleared or
    Active's count (to its folder's Recent, phase e) and the person's
    pin, use or remove do. A reload starts newest first.
- **The ask layer's parts** are nav/askrows.ts `rowAsk`, each read
  through askSafe; the acts are inside AskLayer.
  - From the session's chat record's AskView (model/asks.ts
    asksFromModels): its mark (needs you, working, planning, done) and
    its line (the host's signal).
  - Its word in the cost's place: "needs you", or how long it has worked
    ("12m").
  - Its act at the line's right: Review for a proposal, Answer for a
    question, from its first need or its first queue item. Review opens
    the proposal's tab beside the chat, or the queue on it for a session
    the desk does not hold.
- **In its folder** a row is its name alone. One that needs the person
  has no line there (its line and act are in Needs you) and reads "needs
  you" on the right.
- **Proof:** nav/grouped.test.tsx covers off, on, a state change that
  keeps the place, a fold kept, the held order and the hosts' names.
  baseproof.test.tsx and baseproof.throw.test.tsx draw the grouped bar
  with the layer absent and throwing; every session is still a plain row
  in Needs you and in its folder.
- **Decided while building, listed for veto:**
  - A pinned folder is kept in pinned.ts's `nav-folders` section on the
    gateway (pinned.json), not among the favorites. A favorite is a
    session, and its readers would each need to skip a folder.
  - Your asks and Tasks sit after the folders while they last, so the top
    reads Needs you, Pinned, the folders.
  - New session… is a quiet line under the folders, in place of Today's
    +. Each folder has its own +.
  - A question's act is Answer. Open on the deepest open node is phase d.
- **Not yet:** the blind walks of phase b's check column (old scripts at
  both widths, the setting on), and the mockups drawn again with the
  folder groups.

**Phase e, as built** (Pinned, active, recent; docs/dun-acp.md "The side
bar (as built)"; docs/decisions.md "The side bar's Pinned, Active,
Recent").
- nav/tiers.ts holds each row's tier and place for the page's life;
  model.ts `tiered` feeds it the rows that are neither pinned nor nested.
  Active is every row that needs the person plus the latest others not
  cleared, 10 by default (`dun-acp.navActive`, in the side bar
  settings); Recent is the rest, newest first, dimmed, whole.
- Cleared: done, closed (Close…), and with the layer on an ask done
  (rowAsk's mark, through askSafe). Closed sessions, in no section
  before, are in Recent.
- Off: Waiting on you, Pinned, Active, Recent (ending with All sessions ·
  N), then the docked part. On: Needs you, Pinned, each folder with its
  active rows and then its recent ones under a quiet "Recent"; no
  Earlier. The count is across the folder set. (Since: Recent is one
  pane, below.)
- A row the person uses (opens from anywhere, sends in, answers its
  permission) comes back to Active as the newest. While the bar is in use
  (the pointer on it, or within 10 s of leaving) nothing else moves but a
  row that comes to need the person: contested 1 below, settled so.
- Proof: nav/tiers.test.tsx (fake timers), nav/model.test.ts,
  nav/grouped.test.tsx, nav/groups.test.tsx; baseproof*.test.tsx check
  Active and Recent (a plain and a closed session) with the layer absent
  and throwing, and the grouped bar's folder Recent.
- Recent is a pane, not a fold (Carl 2026-12-26, "No fold, pane and
  search"): the rest of the session area, scrolling on its own, with a
  search over its rows (title, folder, line; Escape clears). On, it is
  one pane after the folders, each folder's recent rows under its name;
  the folders above hold their active rows. Active sorts by last seen
  (nav/seen.ts, this browser) or last activity, a quiet word in its
  heading (on: a quiet Active line above the folders); sorted again only
  at rest. An answer from the queue or a proposal's card brings its
  ask's session back to Active (plans.ts askUsed). docs/decisions.md
  "Recent is a pane with a search". Replaced 2026-12-27 by a Recent (N)
  line per section and a window per section (Carl: "recent isn't
  global"; docs/decisions.md "Recent per section: a line and a window").
- Proof, added: nav/tiers.test.tsx (the sorts, held under the pointer,
  the grouped pane at rest, an answer by ask id), nav/seen.test.ts,
  nav/model.test.ts, nav/grouped.test.tsx; baseproof*.test.tsx search
  the pane with the layer absent and throwing, both bars.
- Not yet: the blind walks at both widths. Queue items answered in
  Waiting on you still leave it (they are asks, not rows).

**Phase c, as built** (docs/dun-acp.md "An ask's tree under its row").
With "Group by what was asked" on, a row that is an ask has the ask's
tree in today's tree's place: nav/asktree.ts `askTree`, from the record's
AskView as model/asks.ts maps it (its nodes, their plans; asks/model.ts
stepsOf lays out each plan's steps and runners), derived from nothing
else. Off, nothing of it is read and the tree is today's.
- **What it holds.** Under a node: its plan's steps, each with its icon
  and move word, and a running one's time against its box at its right
  ("12m of 20m", "over 20m" in the waiting colour; nav/box.ts, the
  Asks view's box.tsx back, from the step's started and box_at: no gateway
  change). A step run in another folder has that folder's name before its
  title (not when its own stream's row under it names it: at the side
  bar's width the title had no room, "fix-signup Fi…"), its owner's own steps under it, and opens the owner's chat; one
  run by a sub-agent (its owner field, or named by its title) has the
  sub-agent's steps under it and opens its chat. Then the chats the node
  started that no step names: a stream named by its folder, "fix-login
  Trim the password", its signal its own ask's state, else its record's
  light (Node.light, added to the mapping); a sub-agent likewise. Each
  nests the same way, at any depth, a cycle reached once. A step's label
  says how a closed one ended (plans/ProposalEdits closedLine: "Withdrawn
  by its discussion: drop this") and what it wrote ("wrote
  friday-summary.md").
- **Folding.** It starts shown under its row, its deeper levels shut
  under their counts (nav/TreeRows.tsx: a key `ask:<row>` starts open,
  every other shut); after that only the person's click changes one. A
  state change, done among them, leaves it as it is, and a done ask keeps
  it, in Recent too. Kept for the page's life, as today's trees are.
- **Drawn once.** A row that needs the person is in Needs you and in its
  folder; its tree is under its folder's row only.
- **Fallback.** An ask with an empty tree (an old host, no plan, nothing
  started) has today's tree. Computing it is through askSafe; drawing it
  inside AskLayer, whose failure turns that row to today's tree, count
  and rows both, for the page's life (SideNav's brokenTrees).
- **Proof:** nav/asktree.test.tsx (the tree's shape, nested depth, the
  owners and streams by folder, signals, the clock; on the bar: shown,
  off unchanged, empty keeps today's, folded only by the person across
  states, a done ask's tree shown, drawn once) and asktree.throw.test.tsx
  (computing or drawing it throws: today's tree, the throw held).
- **Walked** with the harness's scripts (`bin/ux-desk trial … --view old
  --script`, 1440x900, 2026-12-26): finished-plan, stream-child,
  stream-delegated and budgets turn the setting on and check the tree
  (the goals' "Script: old"). The first three pass; budgets' tree check
  passes, and it fails as before on change-to-screen and on "recipes"
  (phase 0's target, its script adds no folder). Not yet: the blind walks
  at both widths.
- **Decided while building, listed for veto:**
  - The ask's deeper levels start shut, under their counts, as today's
    tree's do: the first level is the ask's organization, the rest is
    "investigable but folded" (principle 11).
  - Steps lead the tree, then the chats nobody's step names; a step's
    owner is not a row of its own (its folder is on the step's row).
  - The tree is not drawn under the row's repeat in Needs you.
  - An ask's empty tree falls back to today's tree, so an old host loses
    nothing.
  - The tree's items are not files: what a step wrote is in its label,
    the files in the chat's In this chat.

**Phase d, as built** (docs/dun-acp.md "The title bar's ask line").
With "Group by what was asked" on, the chat's title bar slot that read
"N waiting on you" says what this chat's ask waits on, from the model:
plans/askwait.ts `askWait` over the record's AskView (model/asks.ts:
its `waits`, the path down to the deepest open node, and its state) and
the queue's items in the chat's scope (the same ones today's count
counts), drawn by ChatAsks.tsx `AskWaitLine` in WaitingLink's place, on
the laptop's tab head and at the top of the phone's chat alike.
- **On the person** (an item of this chat's or its sub-agents' in the
  queue, or the ask's state needs you): the wait dot, "Waiting on you ·
  Approve PR #41 for merge", the first item's words; with more, "+2"
  after them. At the right, Review for a proposal, Answer for anything
  else (the row's words, askrows.ts), opening the queue at that item,
  filtered to the chat, as the slot did. The ask needing the person with
  no item in the queue (a permission card in the chat itself) is
  "Waiting on you" with no act: the chat is where it waits.
- **On a node** (the ask's `waits` path): "Waiting on fix-login · idle",
  the deepest node named by its folder when it works in another than its
  parent's, else by its title (waitWords' rule, for the last node), then
  its state word (asktree.ts nodeActivity: its own ask's state, else its
  record's light: working, needs you, idle, stopped, done). Open at the
  right opens that node's chat (store.openAgent). Its tip is the whole
  path, "Waiting on fix-signup › add-tests".
- **Hidden** when the ask waits on nothing. The person comes first: a
  chat with both shows the person's.
- **Fallback.** Off, the slot is today's, reading no model. On, a chat
  that is no ask (no AskView on its record, an old host, its model not
  read yet) has today's slot too, and so does a throw: computing it
  (askSafe) or drawing it (AskLayer with today's slot as its fallback).
- **Proof:** plans/askwait.test.tsx: the layer on, a node's line and its
  Open on the deepest node; on the person, Review to the item and "+1";
  nothing waits, hidden; off, today's "5 waiting on you"; no ask, today's
  slot; computing or drawing it throws, today's slot with the throw held.
- **Walked** with stream-waiting's script (`bin/ux-desk trial … --view
  old --script`, 1440x900, 2026-12-26), the setting on, the ask's chat
  open: the line, then its Open, the stream beside it; its checks
  ("Waiting on fix-login", "Open fix-login", the finding) pass. At
  390x844 (a scratch walk, the trial being 1440x900 only) the line is at
  the top of the ask's chat and Open opens the stream as a tab. In a
  half-width tile the line takes room from the tab's name (capped at half
  the bar; the name is cut before the state word). Not yet: the blind
  walks at both widths, approve-proposal's.
- **Decided while building, listed for veto:**
  - Waiting on the person, the act is the row's word (Review, Answer),
    not Open: one name for one act across the bar and the title bar; the
    graph's ChatAsks node had Review.
  - The person's line carries the first item's words ("Waiting on you ·
    Approve PR #41 for merge"), not "Waiting on you" alone: the
    graph's summary had the item, and it says which one Review opens.
  - Several: "+N" after the first item's words; a node wait is one path,
    so only the person's line counts.
  - The node is named by its folder or its title, not both: the tip has
    the path; the side bar's tree has both.
  - The wait dot only on the person's line: amber is "you"; a node's line
    is in the quiet colour, its state word quieter.
  - A chat that is no ask keeps today's count with the layer on, so a
    plain session's sub-agents' asks still show.

**Phase h, as built** (Carl 2026-12-26, "Yes"; docs/product.md principle
12, "One surface for each thing"; docs/decisions.md "The duplicates go").
At 1440x600 the docked Your asks, Tasks and Hosts took half the bar
below Needs you, Pinned, Working and Recent.
- **Gone:** the side bar's Your asks and Tasks sections (SideNav's
  yoursSec, tasksSec, PlanRow; their folds `yours` and `plans`, ignored
  when read back), the Plans window's list of what waits on the person
  and its kind filter (PlansWin's WaitingList; the views `"asks"`,
  `"proposals"`), the Tasks view (plans/TasksView.tsx, the view
  `"tasks"`), store.openAsks, openTasks and openProposals, and tree.ts's
  summary (taskCounts, summaryText, tasksOf, planTree). A Plans window
  kept on one of those views opens the queue (hosts.ts migrateWins).
  Waiting on you's section had gone already, Needs you in its place.
- **Where each unique part went** (the reverse list, above):
  - a live permission of a session that is no ask: its row in Needs you
    (base, before h too);
  - a queue item no row holds: its own row in Needs you, its pin there,
    the pinned first; one whose session has a row is that row;
  - Your asks: the window, from a chat's title bar ("Your asks N") and
    the switcher ("Your asks" with its open count, "Your asks: the
    journal");
  - the queue: a Needs you row's act or queue row, the title bar's line,
    the empty desk, and the switcher ("Waiting on you, one at a time",
    first among the windows while anything waits);
  - Tasks' summary: the Needs you and Working counts; each plan: its
    session's tree, the chat's details (Plan), and the switcher ("Plan:
    <folder> <goal>", every open plan, also one whose session no row on
    the bar holds).
- **Overview is kept.** Phase c's tree shows a step another plan blocks
  as the other's move ("someone") and nothing of its watches; Overview's
  "Being checked" (each plan's watches from /plans/living, each not-met
  need on another plan's step with its state) has no other home. It goes
  when a node's waits show on its tree.
- **A tracked step that waits on the person with no ask is in Needs
  you** (Carl 2026-12-27: anything waiting on the person belongs
  there; was a gap of h's: it showed only on its session's tree, in the
  wait colour). The source is dund's /plans (usePlans): each open
  plan's tracked steps whose move is "you" (plansvc.StepMove: blocked on
  the person, or blocked with no one named), less those with an ask
  open on them (the plan step's ask, an ask or stale ask step for that
  step, a delegated owner's ask on it), whose ask is in Needs you
  already. nav/waitsteps.ts stepsOnYou, through askSafe; no model is
  read, so it holds with no AskView on the host. Its plan's session's
  row is in Needs you, its line "step 3 waits on you · Pick the logo"
  ("2 steps wait on you" for more), Open at the right opening the plan
  at that step; a row that needs the person for its own ask or
  permission keeps that ask's line and act. A step whose session has no
  row is a row of its own after the queue's, "site: Pick the logo",
  "step 3 waits on you", held in the order first seen, a click opening
  the plan at it; it has no pin (the queue's pin is for asks).
- **An answered item leaves Needs you at once** (Carl 2026-12-27,
  decided: no dimmed tail): an answered ask, a withdrawn proposal, a
  step unblocked or closed; a session row goes back to its section.
- **Hosts starts shut, one line:** each host's name and its dot (green
  up, amber with an update, grey offline) after the heading's name, no
  count, "Hosts  laptop ●"; the heading opens it, and a fold the person set is kept.
  Open at 1440x600, its host and agent rows took the room Recent's
  heading and search needed.
- **A change not confirmed yet is on its row** (the Asks view's AskRow
  did this): askrows.ts asksByChat lays the desk's changes over the asks
  (asks/data.ts overlayChanges), and the row's line says "Approve ·
  sending…" in what it last did's place (whatever the snippet setting),
  with no act while it sends; refused, "Not done: approve · the step is
  closed" with Retry as its act, on any row; settled, the row is as
  before.
- **"+ artifacts"** is not rebuilt: the chat's details drawer lists what
  the person opened from the chat and what it started; a pin of one's
  own is Carl's call.
- **Proof:** nav/homes.test.tsx (no Your asks or Tasks in either bar; a
  live permission's row in Needs you; a queue item's row, its pin, the
  queue at it; the queue's switcher row; the pending line, Retry,
  settled), yourasks.test.tsx (the title bar's link and the switcher's
  two rows open the window), nav/tree.test.tsx (no Tasks; each plan a
  switcher row, one no row holds among them), hosts.test.ts (a kept list
  or Tasks view opens the queue), nav/sections.test.tsx (Hosts shut, its
  line, opened), plans.test.tsx (each kind of ask answered on its card,
  as the queue, a plan and a chat draw it; Back from an ask in full to
  the queue), nav/waitsteps.test.tsx (a step waiting on the person on
  its session's row and as its own row, each opening the plan at it;
  unblocked or done, out of Needs you at once; not twice with an ask on
  it; no model on the host throughout).
- **Walks:** sidebar-layout at 390x844, 1440x900 and 1440x600 (the
  bar); desk-asks and desk-proposals now take the row's act (Answer,
  Review) in Needs you, desk-artifacts the plan from the chat's details
  (Tasks went); those three need the model and were not run here.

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
  sections and the Plans window's list go (gone in h).
- Mockups are the desk's captured markup regrouped, not hand-drawn
  boxes. The scratch capture was not committed. The mockups on the
  graph's nodes predate 2499e892: they show a row moved into Needs you
  or Working, and are to be drawn again with the folder groups.
- The folders' fixed order after the pinned ones: by folder name, the
  host after it where two hosts have the same name. Not by activity: a
  group that moved by its rows' states would be a row moving by state.
- A folder's header has no "N need you": Needs you above the folders
  has the count, and each such row is in its folder with its mark.
- What a section clears: in Needs you, an item once answered or
  withdrawn, at once, with no dimmed tail (Carl 2026-12-27); in a folder, an ask once done; in today's Waiting on you
  and Tasks (the layer off), an answered item and a finished plan.
- Pinned, active, recent is in both layer states (was the Recently
  cleared tail). Nothing disappears is the desk's rule, not only the
  layer's.
- The side bar with the layer on, top to bottom: Needs you, Pinned (the
  person's pinned sessions, as today), the folders, each with its active
  rows then its recent ones. There is no Earlier (2026-12-26).
- A pinned folder is a new pin, on a folder's header. It is the same pin
  as a session's, kept with the favorites on the gateway, and pinned
  folders come first in the pin order. The desk has no folder pin today:
  favorites are sessions.

**Decided by Carl** (2026-12-25, principle 12's sub-bullets in
2499e892). These three were contested here; they are settled as follows.
1. *Can the organization be folded or turned down?* (was contested 1).
   **Yes: the ask layer is on or off.** "With the layer off the sections
   are today's." Phase b's setting is that switch; off draws today's
   sections exactly, and baseProof runs the off state as well.
2. *The groups* (was contested 2). **Folders, not states.** The rows are
   grouped by folder, in a fixed order with pinned folders first. A
   state change changes a row's mark (needs you, working, done) and
   never moves the row. An ask that needs the person is in Needs you and
   in its folder. Rows move only by the person's act (pin, remove) or by
   age, and each section ends with its dimmed Recently cleared tail.
3. *Folders: group by context, or count in Projects?* (was contested 3).
   **Group by folder in the side bar.** Projects is unchanged and gets no
   count. Group headers are context headers without indent: the rows sit
   at the header's edge, and only an ask's tree indents. Only the person
   folds, and an ask's tree stays shown when it is done.

**Contested.**

1. **When does a cleared row join its section's tail?** *Settled
   2026-12-26 (the build's brief): it moves to Recent once the bar is out
   of view or not hovered or touched for about 10 s; built so (phase e).*
   "A row stays in
   its section when its state changes", and "each section ends with what
   it cleared recently". Recommend: the row keeps its place with its new
   mark, dimmed, while the side bar is in use (under the pointer, or
   within a minute of the last act there). It joins the tail when the
   side bar is next drawn from rest: opened, shown again, or idle a
   minute.
   - *Pros:* nothing moves while the person looks (103d340c); the tail
     still collects what was cleared, newest first.
   - *Cons:* a done row sits among open ones for a while.
   - *Risks:* "from rest" is a rule to get right on the phone's drawer,
     which is drawn fresh each time it opens.
   - *Confidence:* 55%. The alternatives are never moving it (the tail is
     only for what age moves) or moving it at once.
2. **Review: the proposal's resource tab, or the queue?** Recommend the
   resource tab of the ask's chat (where its own chat is, principle 8),
   with the queue kept for working through several.
   - *Pros:* one place per proposal; the desk has it.
   - *Cons:* two ways to answer remain until phase 4.
   - *Confidence:* 60%.
3. **Remove the Asks view at once (g), or piece by piece?** Recommend at
   once, after b to f pass. A half Asks view is a third surface. The
   switch keeps it reachable until then.
   - *Cons:* g is a large delete.
   - *Risks:* a flow only the Asks view passed. The inventory says none.
   - *Confidence:* 75%.
4. **Overview: remove in h, or keep until a node's waits are drawn?**
   *Settled in h (2026-12-26): kept, its watches and unmet needs not yet
   on the tree.* Recommend keeping it until then. Its watches and unmet
   needs have no other home.
   - *Confidence:* 70%.
5. **Rename the goals' "old" scripts to "desk" in g?** Recommend yes,
   with graphview's `view: old | asks` becoming `desk`.
   - *Cons:* it churns every flow graph.
   - *Confidence:* 50%. It can wait.
