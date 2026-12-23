---
question: How long from the click to the screen, for New ask, opening a chat and adding a context, before and after device-made session ids (phase 0 step 5)?
source: Carl 2026-12-23 ("opening a chat or creating a context should be instant - currently dun waits for the session to be ready before it opens things"); docs/product.md tenet 9, flow F16
---

Measured in the bin/ux-desk sandbox (`render-build DIR` once,
`UX_PREBUILT=DIR`, `bin/ux-desk trial ux/goals/instant-open.md empty
--view asks`), the desk at 1440x900 in the container's headless Chromium.
Each number is the page's own clock (performance.now) from the click
(an in-page `click()` on the button, over the trial browser's CDP port) to
the first frame its screen shows, polled every few ms. Before: dev at
de2bf1a4. After: p0-instant at 45a2b638. The sandbox is one machine, its
gateway, dund and stub model on loopback: the round trips are as short as
they get, so "before" is the floor of Carl's wait, not his wait; on a
relayed desk the same awaits held the screen for seconds
(docs/notes/session-start-window.md).

| click | screen shows (before) | screen shows (after) | session ready (after) |
|---|---|---|---|
| + New ask → its chat with the composer | 117, 127, 151, 161, 173, 247 ms | 4, 5, 6, 7, 7, 7, 10, 16, 28 ms | 170-330 ms, behind the open screen |
| Mark as project → the context shown, the picker gone | 1523 ms (the first, a git repository), then 11-27 ms | 23 ms (the first), then 5-7 ms | the host's answer, behind it |
| an ask's row → its chat with its history (after a reload) | 23-57 ms | 27-43 ms | (already attached at once) |

The composer: before, there was no composer until session/new answered
(screen = ready). After, it takes input on its first frame: typed 9 ms
after New ask, the message showed above the field as "waits for the
agent", went once the session was ready, and its reply was on screen at
502 ms. A reload 0 ms after sending it, the session still starting, kept
it (localStorage `dun-acp.queue.<key>`): after the reload the start was
answered as taken (-32053), the chat loaded, and the message was sent
once (one user entry in the transcript).

## What waited, and what does not now

- **New ask** (asks/data.ts startAsk, the folder picker's start, the
  switcher, projects): `store.startSession` awaited the connection and
  session/new before making the window. Now the id is made on the device
  (desk/src/sessionid.ts; proto/sessionid.go), the window and record are
  made at once, and session/new runs behind them under that id.
- **Adding a context** (FolderPicker mark): awaited `projects/mark` before
  closing the picker. Now the folder is listed at once and the picker
  closes; a refusal takes it out with a Retry toast. The first mark of a
  git repository took 1.5 s in the sandbox: that wait is now behind the
  screen.
- **Opening an existing chat** never awaited the session: `load` makes its
  record at once (store.ts "Shown at once"). What it lacked was a word
  while it loaded; the empty log now says "Opening the chat…" in place of
  "A new session in …".
