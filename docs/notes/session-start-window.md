---
question: Where do the seconds between the click and the session window go on a desk over a relay, and what can report the start before session/new answers?
source: Carl 2026-12-18 ("Starting a new session takes a while -- desk window should show up immediately and report progress/status/steps"); the research piece of the plan that plan holds
---

The ask is two things: the window is painted when the person asks for it,
and while the session is still starting that window says what is happening.
This piece settles three things the dev pieces turn on: where the wait goes
and what measures it, what the desk can know before the answer and through
what channel the start's progress could reach it, and which refusals the
window carries. Every claim below is read off the code at this commit; the
measurement points are named so the dev pieces can rely on them.

## The path from the click to the window

What happens between the person's click and the first painted window, in
order, with what (if anything) times it:

1. **The click.** The folder picker (or the switcher, a project) calls
   `store.startSession(host, agent, cwd, how, dun)` (FolderPicker.tsx:199-201,
   Switcher.tsx:266, projects/ProjectsView.tsx:263). FolderPicker sets
   `busy`, remembers the cwd and **closes the picker before awaiting
   startSession** (FolderPicker.tsx:198-201): from that instant until
   startSession resolves there is no window and no toast — the wait is
   painted into nothing. This is the fact the whole ask turns on.
2. **Synchronous local work** in startSession (store.ts:994): resolve the
   agent (defaultAgentOf, agentOn), the ZDR checks (startAsks, sessionYes,
   store.ts:1000-1006). Microseconds. If the agent asks about ZDR or the
   sandbox and the person has not confirmed, `confirmStart` hands it to the
   folder picker's dialog (store.ts:1002-1005; FolderPicker.tsx:185-196) —
   human time, before the request, not part of the machine's wait.
3. **The connection.** `conn(host, agent)` and `await whenOpen(c)`
   (store.ts:1007-1008). Warm — the side bar normally holds the host's
   agent connection open — this resolves at once. Cold, it is a WebSocket
   dial to the gateway's `/h/<host>/a/<agent>/acp` (acp.ts:57-59), which
   may be relayed one hop (acpgw/hosts.go:127-151, "gateways relay one
   hop"), then the `initialize` round trip (acp.ts:141-152). A dial that
   neither opens nor fails is dropped after DIAL_TIMEOUT_MS (8 s) and
   retried with backoff 250 ms → 4 s (acp.ts:67-69, 158-168); inside a
   host's tunnel there is no such bound since 2026-12-28 (`dialBound`,
   docs/relay.md "What counts as lost").
   **Two things about this segment are not true of any other:** it is not
   measured anywhere on the desk (`timings.newStart()` runs after it,
   store.ts:1010, so `newMs` excludes it), and `whenOpen` has no failure
   path at all — the promise resolves only on open (store.ts:535-547),
   while AcpConn retries forever while it wants open (acp.ts:103-108,
   158-168). A start against a host that never answers hangs with the
   picker closed: no window, no toast, no error, forever. It is the only
   unbounded segment on the click-to-window path.
4. **The session/new round trip — `newMs`** (store.ts:1010-1012;
   timings.ts:20-25, `s.newMs = rec.now() - t0`). Inside the bridge,
   `open()` (internal/acp/server.go:315-455) times its own part with a
   PhaseClock: "dund (connect, or start it)" (server.go:326-330), "dund
   hello" (server.go:331-345), "create (the engine names its session)"
   (server.go:346-356), "subscribe" (server.go:361-380), "first snapshot"
   — bounded by readyWait, one minute (server.go:226-227, 406-453). Two
   later phases do not run on the desk's path: "instructions" only when
   the request carries an ACP systemPrompt, which the desk never sends
   (server.go:437-441; store.ts:1012 sends `{cwd, mcpServers: [], _meta}`),
   and "config", whose product bound is zero (config.go:32-42,
   `configWaitDefault = 0`), so `awaitConfig` returns at once
   (server.go:442-444). After the snapshot the commands, the offer, the
   reporter, the watch and the model list are started as goroutines and
   not awaited (server.go:408-436); the response is built with
   `liveConfig` (server.go:200; config.go:316-325), which flips `cfgLive` —
   phases from then on are sent live.
5. **The answer, desk-side** (store.ts:1022-1032): `timings.newDone`
   records newMs, the window is made (`kind: "session"`, keyed by the new
   sessionId) and `set` puts it in `wins` and `layout` — React renders it.
   The session tile draws the start's phases from here on
   (SessionTile.tsx:637-641; session.ts phasesStatus, 240-245).

## Which of those is Carl's wait, and how long

**What is measured today.** `newMs` (the debug panel's Timings tab,
debug/Panel.tsx:410) is the whole session/new round trip, desk clock,
starting after the connection is open. `firstUpdateMs` (Panel.tsx:411) is
from session/new's start to the first session/update **after** the answer:
updates before the answer never set it (`started` is set only in
`newDone`, timings.ts:22-25, 34-39) and the desk drops them anyway
(store.ts:661, `if (!state.sessions[key]) return;`). The bridge's part is
`openTiming` (server.go:445-447), attached to the startup phases meta
(phases.go:78-84) — **held until the first prompt** (phases.go:96-112,
because the editor drops updates for a session id it does not know yet;
sent with the first prompt, server.go:483) — and readable without the desk
at all: the bridge logs "acp: session open … timing=" at info
(server.go:448), `dun acp --timings` prints every phase (phases.go:44-56),
the engine keeps every ledger beside the session (`<id>.timings.jsonl`)
and `dun doctor` shows the newest (docs/acp.md "Startup phases").

**What is not measured.** The WS dial, the `initialize` round trip and
any relay hop: they sit in `whenOpen` (segment 3) and in the frame times
of each request, and nothing on the desk records them. Inside `newMs`,
the bridge's timing covers bridge↔dund↔engine only — the desk↔gateway,
the gateway's own processing, the relay hop and the gateway↔bridge time
are inside `newMs` but attributed to nothing. `newMs` minus the bridge's
total is that path's share, and on a relayed desk it is the number to
read first.

**The recorded numbers, and their limit.** On the dev desktop, warm repo,
session/new went 0.6-1.2 s → 0.15-0.24 s → 0.08-0.09 s through the probe
work, of which ~0.05-0.07 s is the engine's process start and package
init (docs/decisions.md "Startup: instant, and every phase timed",
2026-12-11; docs/notes/startup-probes.md: the engine ready with 50 ms a
request went 0.87 s → 0.33 s). The same decision records why none of it
answers Carl: "the desk on Carl's Mac (a release build, through the relay)
is where the slow case is and nothing here can reach it: the phases say
there what took the time." The tree therefore does not carry his
breakdown, and no command in it can produce one: his numbers come from
his own debug panel (newMs, firstUpdateMs), the bridge log line, the
engine's timings.jsonl and `dun doctor`. What the tree does say is which
segments grow on his topology over the desktop numbers: the cold connect
and the relay dial (segment 3, unmeasured), and the per-round-trip relay
overhead inside segment 4 (unattributed within newMs). Which of the two
dominates is a question for his machine, not this one — and the first
thing the window fix should do is make segment 3 say "Connecting…"
instead of nothing, because that is where a dead relay shows as a hang
today.

One more placement: the engine's provider probes (docs/notes/startup-probes.md)
run **after** session/new's answer — the engine names its session before
the worktree, the servers, the probes and the tools (decisions.md, same
entry) — so they land in the post-window "Starting dun: …" phases, not in
the click-to-window wait.

## What the desk knows before the answer

At the click the desk holds everything a pending window needs: host,
agent, cwd, how (the request itself, FolderPicker.tsx:173-201), its busy
flag, the connection's state (the `conns` map, store.ts:493; `onConnState`,
store.ts:548-570) and the remembered cwd. It holds none of dun's steps:
the start's phases are held bridge-side until the first prompt
(phases.go:96-112), and the desk drops any session/update for a session
id it does not have (store.ts:661). The handoff point is store.ts:1026-1031:
the window is made from the answer's sessionId.

## The three mechanisms, weighed on the code

The window's existence is desk-side work in every option — (b) and (c)
only feed its content; no mechanism paints a window without the desk
making one before the answer. What the options differ in is what the
window can say during the wait.

**(a) Desk-side only.** A pending-start record keyed on (host, agent) —
one pending start per connection is the natural unit, startSession being
per-connection (store.ts:1007) — and a window painted from the request
plus the desk's own steps: connecting (the conn state), sending (the
request in flight), waiting. When the answer lands, the pending window is
replaced by the session window at store.ts:1026-1031 and the real phases
take over through the existing path (session.ts startupLive/phasesStatus,
229-245). The Win union (store.ts:33-52) has no variant for a session
that has not started: a starting window is a new variant or a session
window under a placeholder id the answer replaces — either way, tile and
layout code that keys on sessionId must tolerate the placeholder. No
protocol surface, no bridge change. Cost: one store flow, a window kind,
a tile. Risk: low. What it cannot show: dun's real steps — the person
sees "Connecting… / Starting…", never "create (the engine names its
session)" or the engine's phases, which is the part of "steps" in the ask
that dun owns.

**(b) The bridge sends the pre-response phases with the session id as
they run; the desk buffers.** The bridge already assembles every phase as
it runs (phases.go:78-112) and each update carries every phase so far, so
the id-less phases (dund connect, hello) lose nothing when they ride
along with the first id-bearing send, right after create answers
(server.go:346-356). The bridge change: send them live before the answer
instead of holding them (phases.go:100-105), and rework the held path so
nothing is sent twice — the held-vs-live ordering rules (phasesMu,
heldPhases, server.go:483) exist because of the 2026-12-11 bug where a
stale held update froze the desk on "Starting dun: setup… 0.3s"
(phases.go:100-111); a live pre-response send must not resurrect it. The
desk change: store.ts:661's drop becomes a buffer attributed to the one
pending start on that connection. The ambiguity is real — two concurrent
starts on one connection, or a stale id from an abandoned start, would be
attributed to the wrong pending start — so the rule is one pending start
per (host, agent), and a buffered update for an id no pending start
claims is dropped as today. No new protocol surface: session/update and
`_meta["dun/phases"]` already exist and an editor that does not know the
key ignores it (docs/acp.md "Startup phases"). Risk: medium; both sides
change, and the held-phase logic is reworked.

**(c) A connection-level notification for a start that has no session id
yet.** Precedent exists — the desk handles connection-level methods
today ("_dunacp/sessions", store.ts:646; "$/cancel_request", store.ts:645)
— and it is the only mechanism that can carry the id-less phases (dund,
hello) live, without bundling. But it is not blind pass-through: the
gateway names and handles `_dunacp/*` methods across internal/acpgw
(archive.go, sidebar.go, forms.go, stopall.go and others), so a new
method must be added to the gateway's surface, sent by the bridge,
handled by the desk, and ignored gracefully by every other editor. The
most protocol work of the three, on three code bases.

Weighed on the code: (a) is the only option with no backend change and
no protocol surface, and it delivers the ask's first half — the window
painted at the click — which every option needs anyway. (b) is the
cheaper of the two that show dun's real steps: the phases meta already
exists, already carries every phase so far, and the desk already renders
it (session.ts toPhases/phasesStatus); its cost is one buffer on the desk
and a rework of the held path on the bridge. (c) buys liveness for the
two id-less phases and costs a protocol surface on three sides. If the
dev pieces want "steps" in dun's vocabulary during the wait, (b) is the
option the code is already most of the way to; (a) alone leaves the wait
saying the desk's own steps and nothing of dun's.

## Which refusals the window carries, and which the asks queue carries

docs/decisions.md "Asks and proposals render off the chat" (Carl
2026-12-18) settled the boundary: an ask, a proposal, a sub-agent's item
and the person's open question render in Waiting on you, with one quiet
line in the chat and one dot-and-count link in the window's bar; what
stays in the chat is a tool's permission, a form the turn needs typed
into, and dun's file-access question.

A start has no session, so it has no asks: **the asks queue carries
nothing of a start.** The confirmations a start needs (the ZDR yes, the
sandbox confirm) are answered in the folder picker's dialog before the
request (FolderPicker.tsx:185-196; store.ts:1002-1005), and the
gateway's refusals of the same two (CODE_SANDBOX_CONFIRM -32051,
CODE_AGENT_ZDR -32052, store.ts:990-991) route back to that dialog
(store.ts:1015-1018) — they are not window content and not queue items.
The turn-time questions (a tool's permission, a form, dun's
file-access) belong to a prompt, not to the start.

What is left is the start's own failures, and today they are a toast
(store.ts:1019) or nothing at all (segment 3's hang): a session/new
error that is not one of the two confirm codes — dund refusing the hello
(server.go:335-344), a create that fails (server.go:350-354), the
readyWait timeout "dund sent no snapshot" (server.go:452) — and the
connection that never opens. The window's job on refusals is these: the
start failed, here is why, in the window the person is already looking
at. A model approval an agent demands of a start surfaces the same way,
as a session/new error.

## What this settles for the dev pieces

1. **The window is desk-side in every option**: a pending-start window
   keyed on (host, agent), painted from the request and the desk's own
   steps, replaced by the session window when the answer lands
   (store.ts:1026-1031 is the handoff; the Win union needs a variant for
   it).
2. **The unmeasured, unbounded segment is whenOpen** — the window gives
   "Connecting…" a place to be said, and a failure path for it is
   desk-side work the same change can carry.
3. **dun's real steps during the wait need (b)**: the bridge sends the
   held phases live with the id as they run (id-less ones bundled with
   the first id-bearing send), the desk buffers updates for an id it does
   not hold yet, attributed to the one pending start. (c) only if the
   id-less phases must be live too, at the cost of a protocol surface on
   bridge, gateway and desk.
4. **Refusals**: the window carries the start's own failures; the asks
   queue carries none of a start; the confirmations stay where
   2026-12-18 put them, in the folder picker's dialog.