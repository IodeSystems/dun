# dun-acp: a web desktop for ACP agents on many hosts

Status: approved (Carl 2026-12-10: "Okay, looks good, let's go"), being
built in the build order below. Mockup of the desk:
https://claude.ai/artifact/XA2j5FVX3bTQJVD8aNHRG1. It replaced dun-web
(`mobile/` exported for the web, served by dund): on 2026-12-12 dun-web,
dund's remote access and the native app were removed (decisions.md, "The
web client, dund's remote access and the native app are removed"). The
native app returns as dun-acp-mobile, on dun-acp, once dun-acp stabilizes.

Carl: "Dun web has the same problem that a regular harness cli has: it was
too centralized. I'd like to build this dun-acp product, that should replace
dun-web, where we can manage and organize multiple hosts and acp servers
with moveable and resizable windows." And: "If it's ACP only, then it can be
a separate webserver binary, for people who might want to use their own or
other harnesses with acp."

## What it is

A separate binary, `dun-acp`, in this repo (`cmd/dun-acp`). It serves a web
desktop in which every window is a session with an ACP agent on some host:
dun (`dun acp`), Claude Code's ACP adapter, Gemini CLI, Codex, Qwen Code, or
any other. It speaks only ACP. **It needs dund beside it** (Carl
2026-12-23; docs/product.md "Phase 0, step by step" step 9): dund holds the
host's model, which every screen reads, so a gateway with no dund it can
use runs in setup mode only ("Setup mode: a gateway needs dund" below). A
host that runs only other agents (Claude Code, Codex) still runs dund for
them. Every agent but dun has plans and delegated steps the gateway
hosts: the plan is the `plan.md` the gateway watches in the session's
directory, steps handed off are `delegate: spawn` in that file, and the
gateway's built-in `dun` MCP server carries the proposals' two tools with
instructions naming the file ("System tools: the built-in dun MCP server,
plan owners in the gateway"); they reach the host's model as the
gateway's source in dund's model, and dund adds dun's own sessions. (The
old promise, "a host with no dund serves every agent but dun", aw4 GST,
is retired: with no dund the gateway serves no agent.) Views particular
to dun (the plan, sub-agents, jobs) are shown only for an agent that
sends them, in ACP's `_meta` extensions.

## Setup mode: a gateway needs dund

Code: `internal/acpgw/setup.go`; tests `internal/acpgw/setup_test.go`,
`cmd/dun-acp/localdesk_test.go` (`TestLocalDeskWithNoDundIsSetupMode`),
`desk/src/agents/dundsetup.test.tsx`.

- **When.** `dun-acp serve` requires dund (`UseDund`). The gateway is in
  setup mode while no dund answers on dund's socket (dun missing, a start
  that failed, a socket that does not answer, not running), and while the
  dund that answers is too old to keep the model: its `model_subscribe`
  is refused before any reply (a dund from before the model takes it for
  a session's command: "model_subscribe needs a session"). A gateway that
  does not require dund (the package's tests) never is.
- **What it serves.** `/agents` lists no agent and carries `dund`:
  `{up, host, problem, say, detail, error?, action?, state?, install?,
  key}`, and `updates` (the badge's summary); `problem` is `missing`,
  `olddun`, `failed`, `old`, `unreachable` or `stopped`. `/updates`,
  `/updates/…` and `/term/` are served, gated as ever, with their ops
  (`updates`, `checkUpdates`, `runUpdate`, `setUpdateChannel`,
  `setUpdateAuto`, `updateSelf`): the person can always update the
  gateway or dun, or open a shell on the host (Carl 2026-12-28: "we
  shouldn't have a connection, upgrade, and then lose the connection").
  None needs dund: a shell is the host user's; an update's ask that dund
  move is best effort. `/term/ws` watches an agent's terminal, and only
  one a session's process started before setup mode is there. Every
  other host-scoped route answers 503 with the same words and
  `X-Dun-Setup: 1`, the ACP route included; no session's process is
  started (a loop's, an owner's or a review's included). The desk-level
  routes (`/hosts`, sign-in, the desk's files) are served.
  Connections a desk already holds are not cut, and a session's process
  already running is not stopped: they are refused new work at the
  routes.
- **The one action**, `POST /setup`: **Set up** (`action: "setup"`)
  installs the managed dun from its signed release when the host has no
  dun or its dun is too old for this gateway (as `/agents/install`),
  then runs `dun dund wake --start` with it (`dund wake` that starts dund
  whatever waits) and waits for dund to answer; with an old dund
  answering, it asks that dund to move onto the managed dun instead.
  **Restart dund** (`action: "restart"`, an old dund) asks it to move
  onto the host's dun at its next quiet moment (`dundask.Upgrade`, what
  `dun update` asks); a dund a service manager runs does not take it,
  and the error says to run `dun dund service restart` on the host. No
  dun and no release to install from: no action, and the words say what
  to do on the host.
- **The host's dun is too old** (`problem: "olddun"`, `dunOld`) when its
  `dund wake` has no `--start` (its `dun dund wake --help` does not name
  the flag; asked once per file), or when the old dund that answers is
  the host's dun's own version (Restart onto it would bring back the
  same dund). Every tagged release before setup mode is too old by the
  first (Carl's work Mac, 2026-12-28: the gateway's start failed with
  "unknown flag: --start", and Set up ran it again). Restart is not
  offered then; Set up installs the managed dun. Once it is installed,
  Set up and the gateway's own start use it while the host's dun stays
  too old. The words: "This host's dun (v0.25.0) is older than this
  gateway needs. Set up installs dun for this gateway from its signed
  release and starts it." The version installed is the newest on the
  gateway's channel, known once the signed manifest is read.
- **The gateway starts dund by itself** when dun is installed and dund is
  not running (`stopped`, or `unreachable`: a socket left that does not
  answer), with the start Set up runs (`dun dund wake --start`), without
  waiting for a click (Carl 2026-12-23), unless that dun is too old to
  start it (`olddun`: Set up installs the managed dun, at the person's
  word). That is safe on a stale socket:
  `dund wake` leaves alone a dund whose pidfile is alive (one stopping, or
  stuck: the start then fails after its wait), and a new `dund serve`
  claims the pidfile, then removes the stale socket before it listens.
  Once per time dund is down: a start that fails is setup mode `failed`
  with Try again, and the gateway does not try again by itself until dund
  has been up (started by the person's Try again, or by anything else).
  Up is any look that finds dund's socket answering, the start's own
  wait included: a dund that dies before the gateway subscribes to it is
  started again.
  Desks see "Starting dund…": the setup status pushed when dund goes says
  `state: "starting"`, and `GET /setup?wait=1` follows it. No dun (Set up
  installs it) and an old dund (Restart) wait for the person: the gateway
  does not install or restart by itself. Its start covers what the
  start-time `dun dund wake` did (`WakeDund` only wakes the follower in a
  gateway that requires dund).
- **Leaving it, with no reload; nothing polls.** The model follower
  (`model.go`) looks at dund again only on an event: dund's socket
  appearing, changing or going on disk (`sockwatch.go`: fsnotify on the
  socket's directory, only the socket's own name counted; a directory not
  there yet is watched from its nearest existing parent and the watch
  moves down as the directories appear), an action that ran
  (`setup.kick`), a desk's `GET /setup` while dund is old, or the
  gateway's stop. No timer runs while dund is away; the one bounded wait
  is after a socket event, when the socket is there and does not take a
  dial yet (bound, not listening): four looks, 25 ms and doubling. A dund
  that answers and dropped the follower (a subscriber behind) is followed
  again after a backoff, 25 ms doubling to 30 s, reset once it subscribes:
  dund is there, so no event is coming. An
  error is logged once per new error, not per look. A dund that dies with
  its socket left is seen by the follower's connection closing. When it
  subscribes, the gateway is out of setup mode. The
  desks still connected are pushed `_dun/model` with `setup` (down: the
  status to draw; up: read the agents and the model again), and a desk
  showing the setup row holds `GET /setup?wait=1&have=<key>` open, which
  answers when the status changes (the install's bar, once a second).
- **In the desk** (`desk/src/agents/Agents.tsx` `DundSetup`, through
  `NoAgents`, so the empty desk, the side bar and New session all draw
  it): one row, "dund isn't running on <host>" (or "dund is older than
  this gateway on <host>") and what is wrong on the left, the action on
  the right ("Set up", "Restart dund", "Try again" after a failure);
  while it runs, "Starting dund…" in its place. When dund is usable the
  host's agents (`/hosts?fresh=1`) and its model are read again.

**Use dun: the desk first.** The desk is the recommended way to use dun.
`dun-acp serve` runs the gateway on a plain local origin —
`http://127.0.0.1:7477/` by default (`--addr 127.0.0.1:7477`) — with no
relay, DNS, or special domain name needed for local use; open that address
in a browser on the same machine. The desk asks for the gateway's token
once (`dun-acp token` prints it). **The TUI is deprecated.** Running bare
`dun` still opens the terminal UI, and it still works, but it is
deprecated: no new features, and it will eventually be removed. Its
remaining unique ground is a terminal with no browser — an ssh-only host,
or a machine reached only over ssh — where the desk needs a browser that
can reach the gateway.

## ACP's transports

ACP is JSON-RPC 2.0, like MCP. The spec's transports page still defines only
stdio: the client starts the agent as a subprocess and they exchange one
message per line. Remote ACP is the Streamable HTTP & WebSocket transport
RFD (agentclientprotocol.com/rfds/streamable-http-websocket-transport, Active
since 2026-07-02, revised 2026-10-30; read 2026-12-10):

- One endpoint, `/acp`. The client starts a connection either with
  `POST /acp` carrying `initialize`, which answers with an
  `Acp-Connection-Id` header, or with a WebSocket upgrade, `GET /acp`,
  where every message is a text frame and `initialize` is still sent first.
- One connection can host many sessions.
- "Sessions survive disconnects": a client reconnects and resumes a session
  with `session/load`. In-flight messages are not replayed, and v1 has no
  stream resumption.
- Authentication is "orthogonal and layered on top via HTTP headers, query
  parameters, or WebSocket subprotocols". Checking the Origin is planned
  hardening.
- The RFD says nothing about one server hosting several agents, or about
  listing them.
- Clients "MUST support both Streamable HTTP and WebSocket"; servers may
  offer WebSocket only.

dun-acp uses ACP over stdio to agents and the RFD's WebSocket transport
everywhere else, following the RFD's latest revision (Carl 2026-12-10: "we
would use the latest draft for the websocket"; 2026-10-30 when this was
written). When the RFD changes, dun-acp follows it, and the revision it
implements is named in its code and in `/agents`. It adds nothing to ACP between its own processes. The
coder/acp-go-sdk that dun uses (v0.20.0) has no remote transport, but its
connections take an `io.Reader` and `io.Writer`, so a WebSocket adapted to a
message stream is enough.

## The pieces

### The gateway: `dun-acp serve`

One process per host. It is an ACP client to that host's agents and an ACP
agent to whatever connects to it:

- **Agents** are configured per host, in the shape editors already use, so a
  person can copy their `agent_servers` entries over:
  `~/.config/dun-acp/agents.json`, with
  `{"agent_servers": {"<name>": {"command", "args", "env"}}}`. Each agent is
  served at `/a/<name>/acp` (an endpoint as the RFD has it), and `/agents`
  lists them with their names, icons and capabilities. An agent's command
  may be `ssh <host> <agent>`: ACP over stdio carried by ssh, with nothing
  installed on the remote host, but the session ends with the connection.
- **Sessions outlive the browser.** An agent's process belongs to the
  gateway, not to a browser tab. The gateway records each session's updates,
  so when a window reattaches with `session/load` it answers with them,
  for an agent with no `loadSession` of its own too. The record is kept on
  disk, so a session also outlives a restart of the gateway: the agent
  reloads it, or the gateway rebuilds it on a new agent session from its
  log (Session logs as built, below).
- **What a client offers an agent:** file reads and writes and terminals
  (ACP's `fs/*` and `terminal/*`), through the desk's editor and terminal
  tiles, on the gateway's host, where the agent is (Editor, below).
- **Other hosts:** a gateway can reach agents on another gateway or on any
  ACP endpoint by URL, and relays them at `/h/<host>/a/<name>/acp`. The
  browser therefore needs to reach only one gateway.
- **Security:** it listens on 127.0.0.1 by default. A person reaches another
  machine's gateway the way they reach dund: `ssh -L`, a VPN, or TLS that
  they configure. Every request carries a token. Browsers cannot set headers
  on a WebSocket, so the token goes in the WebSocket subprotocol, or in a
  cookie for the gateway that serves the page. The Origin is checked, which
  guards a localhost gateway against DNS rebinding. A relayed host's token
  is held by the gateway that relays it and is never sent to the browser.

### The web desktop

React, Vite and TypeScript, built into the binary with `go:embed`. It
shared no code with the old `mobile/` (removed 2026-12-12), whose
react-native-web was tied to dund's GraphQL API and weak at dragging and
resizing windows.

- **Tiled windows** (Carl 2026-12-10: "we would want a tiled windowing
  system"). A desk is a tree of splits, as in i3 or tmux. Windows fill the
  desk and never overlap:
  - Dragging the gap between two tiles resizes them.
  - Dropping a window on a tile's edge splits that tile; dropping it on a
    tile's tab bar stacks it there as a tab.
  - Zoom fills the desk with one tile until it is unzoomed.
  - **A tile is at least 400 px wide and 240 px tall** (Carl 2026-12-12:
    "Super thin panes don't make sense"; decisions.md "A tile is at
    least 400 px wide"). The desk measures its main area (`wm.Fit`) and
    no open, split, drag, resize, edge move or tab drop makes a tile
    smaller. The desk holds floor(width / 400) columns: at 1440 px, two
    with the side bar open and three with the rail; at 1920, four.
  - **New windows go to the left** ("making the left most window where
    new ones go"). Every opener (a new, reopened, resumed or forked
    session, the hosts window, debug, a terminal, a browser, an
    agent's browser, a preview, an editor with no editor tile showing,
    a window from a pop-out) places it with `wm.place(…, "new")`: a new
    leftmost column when one fits (the other columns give it a share,
    scaled, else all equal), else the active tab of the leftmost tile.
    A window already open is focused instead. The focus goes to it.
  - **What the person asks for is kept within the minimum.** The
    switcher's and finder's `Ctrl+Enter` (split right) and `Shift+Enter`
    (split down), keyboard mode's `v` and `s`, and a tab dropped on a
    tile's edge or the desk's edge split as asked when the tiles keep
    their minimum; otherwise the window becomes a tab of that tile (the
    edge's tile, for the desk's edge) and a toast says "No room for a
    split there: it opened as a tab." A drag of a gap stops at the
    minimum; a resize key or an edge move that would pass it does
    nothing.
  - **A narrow desk draws its tiles folded; the saved layout keeps
    them.** The saved layout is what the person arranged; what is drawn
    is that layout folded to the desk's size (`wm.view`, pure). Folding
    takes the narrowest tile under the minimum (of equals, the
    rightmost: the oldest, since new ones go left) into the tile to its
    left as tabs (else the one to its right; a tile too short joins the
    one above, else below), until every tile fits. Widening the window
    or closing the side bar draws the saved tiles again (Carl
    2026-12-12, after a four-pane desk opened at 1440 lost its layout
    for good).
    - A folded tile keeps showing the tab last picked in it, when the
      focus leaves (the layout's `shown`, kept by `wm.remember`); the
      keys move and cycle by what is drawn.
    - Closing a window, picking or dropping a tab on a strip change the
      saved layout and keep its tiles. A new window goes to the
      leftmost tile drawn, as a tab of that saved tile.
    - A split, a gap's drag, a resize, a move or a drop on an edge,
      made while folded, arrange what the person sees: the drawn layout
      becomes the saved one (`wm.commit`), then the action applies.
  - **The tab strip** (`tiles/TabStrip.tsx`): a tab is the window's name
    (a session's `sessionName`, as in the side bar) and one status dot,
    amber while it waits on the person. Only the active tab adds the
    session's identicon and its folder, clipped from the left; the
    folder gives way first, so no tab is wider than the strip. Tabs keep
    a readable width (9ch to 24ch) and never shrink: when they do not
    fit, the strip shows a run of whole tabs, never a clipped one
    (`tabWindow`), holding the active tab; the wheel or a trackpad moves
    the run a tab at a time. A quiet **+N** at the strip's
    end, while N tabs are out of view, lists every tab, the waiting ones
    first, with a filter box past eight; ↑ ↓ Enter pick one, Esc closes.
    It carries an amber dot when a tab out of view waits. Closing a tab
    shows its neighbour (the next, else the one before). Keyboard mode's
    `[` and `]` cycle the tabs, as before.
  - **A tile's own buttons** (pop out, maximize, ×) show while the
    pointer or the focus is in the tile (always on a touch screen, and
    in a pop-out).
- **The keyboard first** (Carl 2026-12-10: "With a strong focus on
  keyboard navigation from best in class tileing window managers"). The
  bindings follow i3 and sway, in a mode of their own. The keymap is
  `desk/src/keys.ts` and `desk/src/keymap/` (decisions.md "The desk's
  keys: the palette key twice, not Shift Shift"; Carl 2026-12-11: "I
  find shift shift to be somewhat problematic", "ctrl+k and debug makes
  more sense", "I'd like to have emacs keys, alt w, ctrl u, ctrl k in
  text boxes").
  - **The palette** (the switcher, below):
    - `Alt+X` (Emacs's M-x) opens it everywhere, in a text box too. It
      matches the physical X key (`e.code`), so a Mac's Option+X opens it
      rather than typing ≈.
    - `Ctrl+K` opens it outside a text box. In one, `Ctrl+K` is the Emacs
      kill; with Emacs keys off it opens the palette there too.
    - `⌘K` on a Mac opens it everywhere.
    - A text box here is an input, a textarea, a contenteditable, the
      terminal or the file editor.
  - **Keyboard mode**: the palette key again, while the palette is open
    with an empty query (`Alt+X Alt+X`, `Ctrl+K Ctrl+K`, `⌘K ⌘K`), turns
    it on. With text in the query, the key closes the palette instead.
    - The mode is sticky: `h h l` moves focus three times. Every key is
      the mode's until `Esc`, the palette key, or a click (anywhere but the
      bottom bar's button) ends it. `o` and the keys that open the palette
      (`n v s`) end it too.
    - The bottom bar's **Keyboard mode** button turns it on and off with
      the mouse.
    - The palette lists the mode's keys in a strip at its top, under the
      query.
    - The palette's field always searches: no single letter acts while
      the palette is open.
    - Off on the phone, one window at a time (phone/).
  - **In keyboard mode:**
    - `h j k l`, or the arrow keys: move focus between tiles by geometry;
    - `H J K L`, or Shift with an arrow: move the focused tile that way
      (Carl 2026-12-10: "In mangement mode, using shift+direction should
      move the pane"). It swaps places with the tile it moves onto, and
      keeps the focus. At the desk's edge, as in i3, it leaves its split
      and becomes a new split along that edge;
    - `Tab`: the previous tile (i3's back-and-forth);
    - `v` / `s`: split right / down;
    - `f`: zoom;
    - `[` / `]`: the previous or next tab in a stack;
    - `n`: new session in the tile;
    - `q`: close the tile's window; a session's keeps running and is
      reopened from the switcher or the session list ("Sessions:
      closing, reopening, starting", below);
    - `1`-`9`: the side bar's mode at that place (Main, Projects);
    - `o`: pop the focused window out into its own browser window;
    - `b`: the side bar, expanded or its icon rail;
    - `d`: the debug panel (`debug.toggle`, "The debug panel", below).
  - **Resize mode** (`r`, as in i3): `h j k l` or the arrows grow or shrink the focused
    tile; `Esc` or `Enter` goes back to keyboard mode.
  - **A key bar** (like which-key) names the mode and lists its keys while
    it is on, so nothing has to be memorized.
  - **Find a file and the side bar:** `Ctrl+P` and `Ctrl+B` outside a text
    box; `⌘P` and `⌘B` on a Mac everywhere. In a text box `Ctrl+P` and
    `Ctrl+B` are Emacs's (the terminal's: the shell's); the palette's
    commands (`> Find a file`, `> Side bar`) reach both from there.
  - **Emacs keys in text boxes** (`desk/src/keymap/emacs.ts`, the
    commands; `emacsdom.ts`, applying them). They work in inputs,
    textareas and the prompt box. The terminal, the file editor (CodeMirror
    with its own keymap and optional Vim; on a Mac its default keymap
    already has the Ctrl Emacs motions), the browser tile's key field and
    password fields keep their own keys.
    - `Ctrl+A` / `Ctrl+E`: the line's start / end. A line is the text's
      own line, between newlines, not a textarea's wrapped line: the caret's
      place in the text decides, the same at every width.
    - `Ctrl+B` / `Ctrl+F`: a character back / forward. `Alt+B` / `Alt+F`:
      a word.
    - `Ctrl+P` / `Ctrl+N`: the line above / below, keeping the column
      across short lines. On the first or last line, and in a one-line
      field, they are the field's Up / Down: the palette's, the finder's
      and the slash menu's choice moves. The desk keeps no prompt history,
      so the prompt box has line motion only.
    - `Ctrl+D`: delete forward. `Alt+D`: kill a word forward.
      `Alt+Backspace`: kill a word back.
    - `Ctrl+K`: kill to the line's end; at the end, the newline. `Ctrl+U`:
      kill to the line's start; at the start, the newline before.
    - `Alt+W`: copy the selection (copy-region-as-kill). Not `Ctrl+W`:
      the browser closes the tab on it and a page never sees it;
      `Alt+Backspace` does its work.
    - `Ctrl+Y`: yank the newest kill. `Alt+Y` right after a yank: the next
      older one in its place, round the ring.
    - **The kill ring**: kills in a row join into one entry (forward kills
      append, backward ones prepend), as in Emacs. A key, a click, or the
      text changing without a key (a paste, an IME) ends the run. Kills
      and `Alt+W` also write the system clipboard
      (`navigator.clipboard.writeText`, silently nothing where the page
      may not). `Ctrl+Y` yanks the desk's ring; `Ctrl+V` / `⌘V` pastes the
      clipboard.
    - **Undo**: edits go through `document.execCommand("insertText")` and
      `("delete")`, so `Ctrl+Z` undoes a kill or a yank and React's
      controlled fields see the input event. Where execCommand is not
      there or refuses, `setRangeText` and an input event of our own.
    - **IME composition** is never touched (`isComposing`, key code 229).
    - Chrome keeps `Ctrl+N`, `Ctrl+T` and `Ctrl+W` (and their Shift forms)
      in a tab: the page never sees them, so there `Ctrl+N` is the arrow
      Down (on a Mac, where the browser's are ⌘N, ⌘T and ⌘W, `Ctrl+N`
      reaches the page). Every other Ctrl key here (`Ctrl+A E F B D K U Y P`) a
      page can take, and does while the focus is in a text box.
  - **Settings** (the System dialog's Keyboard part, and the Keyboard
    shortcuts table's), kept per device in this browser like the side
    bar's mode: **Emacs keys in text boxes**, on by default
    (`dun-acp.emacs`); on a Mac, **Option as Meta**, on while Emacs keys
    are (`dun-acp.optionMeta`). Off gives Option its characters back (⌥B
    is ∫, ⌥X is ≈), and the Alt bindings are then `Esc`, then the letter
    (`b f d w x y`, and Backspace), as Emacs's Esc prefix: the Esc
    stands for Meta for the next key only.
  - **Discoverability**: **Keyboard shortcuts** (a palette row, found by
    name or by `?` alone) shows the whole table (this platform's keys,
    the palette's, the Emacs keys and the settings); keyboard mode shows
    its keys in one line while it is on. No strip, footer or bottom bar
    of hints stands on the desk (Carl 2026-12-12: "Remove the overbearing
    help"); the bottom bar and its Keyboard mode button are gone
    (keyboard mode is the palette key twice, or `> Keyboard mode`).
  - **The keyboard intro** (Carl 2026-12-11: "probably needs intro
    tutorial"): four small steps in a card at the desk's foot, not a
    modal (it is not a dialog, so the desk keeps its keys): the palette
    (its first card says Shift Shift is gone), keyboard mode (`h` / `l`,
    `Esc`), a text box's Emacs keys, and where the table and settings
    are. Each step moves on when its key is pressed; Next skips one,
    Skip (left) or `Esc` ends it. It shows once per device
    (`dun-acp.keysIntro`), and again from `> Keyboard intro` or the
    table. The old keymap kept no flag of Shift Shift's use, so every
    device sees the Shift Shift note once.
  - **The focused tile** is always marked, and focus never moves without
    a key or a click. Every binding is in the switcher's commands too.
- **The switcher (the palette), `Alt+X`; `Ctrl+K` outside a text box;
  `⌘K` on a Mac.** One fuzzy list:
  - the sessions on every connected gateway, those on other desks or none
    included;
  - new sessions with any agent on any host;
  - desks and browsers.

  A session's row is its name (Session names: its own title, else what
  it was asked, else its folder's name; `hosts.ts sessionName`), its folder cut from the left so its end shows
  (`…/clients/acme/dun`, `ClipPath.tsx`), and under them one line: what
  it asks while it waits on the person, else its last message (the
  desk's, else its gateway's `/sessions` `last`, read from the log's last
  64 KB). Waiting first, then working, then the rest newest first; the
  desk's sessions before the earlier ones its hosts have logs of. The
  search matches a session's name, folder, agent and host fuzzily, and
  its last message by what it contains (Carl 2026-12-12: "The session
  search is not useful, should show last message snippet, should clip
  dir the other way").
  - `>` lists commands (every key binding is one).
  - `@host` filters to a host.
  - `Enter` opens the choice in the focused tile; `Ctrl+Enter` splits
    right, `Shift+Enter` splits down (a tab there, and a toast, when the
    split would leave a tile under the minimum).
  - When nothing matches, `Enter` starts a new session with the typed text
    as its first prompt.
  - No hints stand in it or on the desk (Carl 2026-12-12: "Remove the
    overbearing help"): no key strip at its top, no footer, no bottom
    bar of hints. **Keyboard shortcuts** (a row found by name, or by `?`
    alone) has every key and the settings; keyboard mode shows its keys
    in one line while it is on.
- **What a window holds:**
  - a session with an agent on a host;
  - the host and agent list;
  - an editor (Editor, below);
  - a terminal an agent opened;
  - a browser (Cobrowsing, below).
- **Desks:** each named split tree is stored on the gateway, so another
  browser opens the same desk.
- **A session window** shows the messages, thoughts, tool calls and their
  results, diffs, the plan (ACP's own `plan` update, and dun's `_meta` where
  present) and the prompt box. ACP's mode and model selectors, its config
  options and its slash commands are shown too. Permission requests and
  questions (elicitation) open in the window that raised them, with the
  primary action on the right, never in a modal that blocks the other
  windows.
- **The title bar** shows the session's name (Session names: its own
  title, else its folder's name), its working directory cut from the left, and its state:
  working, waiting on you, idle, or disconnected. The browser window's
  title is the name too.

### Editor

Carl 2026-12-10: "Let's get an editor in there." With an editor in the
desk, the desk is to an agent what Zed or IntelliJ is, and ACP's file and
terminal calls do what they are for.

- **The component** is CodeMirror 6 (Carl's choice): it is modular and
  light enough for many tiles, and has a merge view. Languages come from
  Lezer grammars; LSP features may come later from a language server on
  the gateway. **Vim keys** are a setting, off by default; in Vim's normal
  mode `Esc` stays with the editor, and `⌘K` / `Alt+X` still open the
  palette (twice: keyboard mode).
- **Editor tiles** open files on any host's gateway, within the roots of
  that host's sessions (their working directories). An open file is a tab
  in a tile, so it tiles, stacks and zooms like any window. `Ctrl+P`
  (`Cmd+P` on a Mac) finds a file on the focused tile's host; files are in
  the switcher too.
- **What the gateway offers agents** once the editor is built:
  - `fs/read_text_file` answers with the open buffer, unsaved changes
    included, when a desk has the file open, else with the disk;
  - `fs/write_text_file` writes the disk and every open buffer of the
    file, shown as a diff the person can undo; a buffer with unsaved
    changes that clash gets a merge view, never a silent overwrite;
  - `terminal/*` runs commands in terminal tiles the person can watch and
    type into.

  Writes and commands are still asked about by the agent (dun asks
  itself), as in IntelliJ, with the flow Carl approved there.
- **Following the agent:** tool calls name the files and lines they touch,
  and an editor tile can follow them.
- **The gateway's file API.** ACP has nothing for a person browsing files,
  so the gateway serves the desk a small API of its own: list, read, write
  and watch, anywhere the host user can (2026-12-15: it was the session
  roots; docs/decisions.md "The person's file routes reach what the host
  user can"), relayed to other hosts as agents
  are. It is the one thing of dun-acp's own besides desks; agents never
  use it.

### Cobrowsing

Carl 2026-12-10: "can we also implement something like cobrowsing with a
scriptable iframe here?" Both the person and the agent can use a browser
window: the agent drives it while the person watches, and the person can
take over.

- **The agent's tools:** ACP's `session/new` hands an agent the MCP
  servers its client offers. The gateway offers a browser server with tools
  to navigate, click, type, read the page, take a screenshot and run
  script, all acting on that session's browser window. So any ACP agent
  can cobrowse, without support of its own.
- **Asking first:** running script in a page, and submitting a form to a
  site the window has not been to before, ask the person in the window
  first.
- **One browser:** everyone with the desk open sees the same browser, and
  the window shows who is driving.

There are two ways to make a page scriptable, with the same tools in
front of both:

1. **A browser driven over CDP** (the Chrome DevTools Protocol). The
   window shows the page as a CDP screencast (`Page.startScreencast`) and
   sends the person's input back (`Input.dispatch*`). Carl 2026-12-10: "a
   headless chrome that runs CDP either on the agent node or on the host
   process". A browser is therefore something any gateway offers, and each
   browser window says which one it uses:
   - **On the agent's gateway:** its `localhost` is the agent host's, and
     it keeps running while no desk is open.
   - **On the gateway serving the desk:** its `localhost` is the person's
     machine.
   - **Any CDP URL:** the person's own Chrome started with
     `--remote-debugging-port`, which keeps their logins, or a hosted
     browser.

   Hermes's browser tools work the same way. They drive CDP at a
   configured endpoint: a local Chrome, or a hosted one such as
   Browserless, Steel, Notte or Browser Use. Hermes does not show the page
   itself, though: watching comes from the backend, as a VNC link or the
   vendor's live viewer. In dun-acp the page is shown in a tile of the
   desk.
2. **A proxied iframe.** The gateway serves a target, such as a dev
   server, at an origin of its own, and injects a bridge script that the
   tools reach over `postMessage`.
   - The person gets the real DOM and their own devtools.
   - The origin must be the desk's site but never its origin, since the
     desk holds the tokens.
   - The limits all follow from the page running at an address it does
     not expect, inside the person's tab:
     - absolute URLs and redirects leave the proxy;
     - CORS lists, SSO and OAuth `redirect_uri`s name the real address,
       and identity providers refuse to be framed;
     - the app's own CSP must be rewritten to let the bridge in;
     - with no desk open there is no browser, and two viewers get two
       pages;
     - frames from other sites inside the app are opaque;
     - a page cannot take a true screenshot of itself.

     It suits a person's own dev apps, not third-party sites.

The proposed order is CDP first and the proxied iframe later, for a
person's own apps; Carl's CDP message leans that way.

## The gateway as built (step 1)

Code: `internal/acpgw`, `cmd/dun-acp`. `dun-acp serve` listens on
127.0.0.1:7477; `dun-acp token` prints the token (`token` in the home,
mode 0600, made on first use); `dun-acp agents` lists the agents file.

- **One process per agent**, started by the first desk's `initialize` and
  shared by every desk. The gateway initializes it once with that desk's
  client capabilities, with files and terminals offered (the gateway answers
  them; Editor and Terminals as built, below), and answers every desk's
  `initialize` with the agent's answer, with `loadSession` on.
- **Ids are the gateway's.** Requests in both directions get a gateway id
  on the way through and their own back on the answer, so desks never
  collide. Fields the gateway does not know pass through unchanged.
- **A session's log** holds the agent's `session/update`s and, as
  `user_message_chunk`s, the prompts desks sent (capped at 50,000 entries
  or 64 MiB), in memory and on disk. `session/load` for a session the
  gateway holds attaches the desk, replays the log and answers with the
  session's modes, models and config options from `session/new`; for one
  it does not hold it is brought back from its log on disk (Session logs
  as built), or, with no log, goes to the agent.
- **An agent's question** (`session/request_permission`,
  `elicitation/create`) goes to every desk attached to its session, and
  to each one that attaches while it is open. The first answer wins: the
  gateway sends it to the agent and `$/cancel_request` to the other
  desks, which close the question. An error from one desk waits for
  another while one still has the question. With no desk attached it
  waits for one. (Forms and session settings, below.)
- **Extension notifications** to desks, as ACP allows names starting `_`:
  `_dunacp/prompt_started` and `_dunacp/prompt_done` (`stopReason`) tell
  a session's other desks, and one that reattached mid-turn, about a turn
  whose response goes to the desk that prompted; `_dunacp/agent_exited`
  says the agent died and its sessions went with it. The next `initialize`
  starts it again.
- **A desk that falls 256 MiB behind is dropped**, to reattach with
  `session/load`, rather than slowing the agent; one that stops reading is
  cut by the write deadline (90 s). The bound is bytes, not messages: a
  `session/load` replays the whole log at once, and with a bound of 8,192
  messages a long session's replay overflowed it every time, so a desk on
  the relay was dropped, reloaded and replayed again in a loop
  (2026-12-14).
- **The WebSocket transport only.** A request without the upgrade gets
  405; the RFD lets a server offer WebSocket alone.
- **Tests**: `internal/acpgw` with a fake agent (the test binary): the
  gate, prompts, a reattach mid-question, two desks on a session, an agent
  dying mid-turn and at start. `ACPGW_REAL_AGENT="dun acp"` runs
  `TestRealAgent` against a real agent; it passed against dun on
  2026-12-10.

## Agents on a host as built

Code: `internal/acpgw/dunmodel.go` (the status read, the setup route);
`internal/acpgw/dunmodel_test.go` (`TestDeskModelSetupComposition` walks
the whole path). The decision behind the shape: decisions.md, "dun-acp:
model setup from a desk is a gateway route, not ACP `authenticate`".

- **Model status in `/agents`.** Each agent's entry gains a `dun` field
  when the agent is dun itself (its command's base name is `dun`):
  `{"configured", "setup", "provider"?, "model"?, "keySet"?}`. The
  gateway reads dun's own config — `$DUN_HOME/config.json` on the
  gateway's host, the config the dun agents it spawns inherit — through
  the same `dunconfig` code `dun --setup` writes with. A missing or
  corrupt config reads as no model. `setup` is true exactly when the
  agent is dun's and has no model: that is the desk's cue to offer a
  runnable "Set up a model" action instead of a static note. **The
  status never carries the key** — only `keySet`, whether one is saved.
- **`POST /setup-model`** (gated like `/agents`, host-scoped at
  `/h/<host>/setup-model`, so a relay-only host works) carries
  `dun --setup`'s steps as a form: `{"url", "key", "model"}`. URL and
  model are required; the key is optional — an endpoint may need none,
  and a re-setup of a URL that already has a saved key keeps that key.
  The provider's name is the URL's host; the provider and model become
  the saved defaults, through `dunconfig.SaveConfig`: dun's own config
  on the host (`$DUN_HOME/config.json`, mode 0600). Nothing else is
  written — not the gateway's config, not a session log, not a log line
  carrying the key (the route logs the path, URL and model, and whether
  a key was saved). The reply echoes the provider, URL, model, `keySet`
  and `configured` — never the key.
- **Re-detection needs nothing.** `/agents` reads the config per
  request, so after a desk-driven setup the next listing shows the
  agent configured with its model and no longer offers setup; the
  detection's `setup` note ("run `dun --setup` on the host") is dropped
  once `dun.configured` reads true. The desk shows that note only for an
  agent it cannot set up: a dun with no model gets "Set up a model" in
  New session and in its host window, the same form (`ModelSetup`).
- **`POST /edit-model`** (host-scoped like `/setup-model`) edits a
  provider dun's config has already, named by `provider` or found by
  `url`: its model, and a new URL or key (absent: kept). A URL change
  needs the new URL's key in the same edit when a key is saved, so the
  saved key never goes to an address it was not given for. A provider
  another host shares takes a model only, by name or by its listener URL;
  `/setup-model` with a shared provider's URL is refused the same way
  (decisions.md "A shared provider's URL and key are never written from
  the desk"). **`POST /models`** lists a provider's models matching a
  query, by name (its saved URL and key, used on the host) or by a URL
  with the key typed for it (`modelsearch.go`).

## The desk as built (step 2, first cut)

Code: `desk/` (React 19, Vite, TypeScript); `make desk` builds it into
`internal/acpgw/deskdist`, which `make dun-acp` embeds (`-tags release`);
`serve --desk desk/dist` serves a build from disk; `make test-desk` runs its
type check and unit tests. In development, `pnpm dev` in `desk/` proxies to
a gateway on 127.0.0.1:7477 started with `--origin http://localhost:5173`.

- `wm.ts`: the split tree and its operations (focus by geometry, move with
  swap and edge-out, split, tabs, close, resize, drag, zoom), pure and
  unit-tested.
- `acp.ts`: an ACP connection per agent, reconnecting with backoff;
  `store.ts` reattaches every session on reconnect with `session/load`.
- `session.ts`: a session folded from `session/update` (messages, thoughts,
  tool calls with diffs described, plan, modes, commands) and the
  gateway's `_dunacp/` notifications.
- Tiles: hosts and agents (a working directory and New session per agent),
  sessions (log, permission questions in the tile with the narrowest allow
  as the primary action on the right, prompt, Stop, mode). Keyboard mode and
  the switcher as designed.
- The gateway serves the desk's files without the token, asks for it once
  (`POST /login` sets an HttpOnly, SameSite=Strict cookie) and stores desks
  (`/desks/<name>`, JSON the gateway does not read).
- Checked end to end in headless Chrome against a fake agent: log in, a new
  session, a prompt, a permission question answered, keyboard mode focus and
  move, the switcher, and a reload that brings the desk back and reattaches
  the session from the gateway's log.

Not yet: several desks, elicitation forms, rendered
Markdown and slash-command completion.

### Sign-in with OIDC (as built)

Carl 2026-12-10: "Login via oicd? Ask aw4 it just implemented this." aw4
(internal/server/oidc.go, copied from hz) and dund both signed people in
with Zitadel. dun-acp takes dund's shape, which suits a gateway with no safe
place for a secret, and the same code: `internal/oidclogin` is the relying
party both used (dund's sign-in, its other caller, was removed with the
web client on 2026-12-12).

- **The relying party** (`internal/oidclogin`): PKCE (S256) with no client
  secret (a public app; the client id in the token request's body), a state
  and a nonce per sign-in, the state good once and for ten minutes. The ID
  token is checked for its signature, issuer, audience (the client id),
  expiry, the nonce and a verified email. Discovery is cached and bounded
  by 10 seconds; a trailing slash on the issuer is tolerated. Who may sign
  in is the caller's `Admit`.
- **Flags** on `dun-acp serve`: `--oidc-issuer`, `--oidc-client-id`,
  `--oidc-allow EMAIL`, `--oidc-allow-group GROUP`,
  `--oidc-allow-domain DOMAIN` (each repeatable), `--oidc-groups-claim`
  (default `groups`; a list of strings, or an object whose keys are the
  groups, as Zitadel's role claims are) and `--oidc-redirect` (default:
  `/auth/callback` on the address the browser used). One of issuer and
  client id without the other, or both with no allow rule, stops the
  gateway at startup: never an open gateway.
- **Who may sign in**: a verified email on the list, or one of its groups
  on the list, or its domain on the list (exactly; a subdomain is not the
  domain).
- **The preflight**: at startup the gateway asks the provider's authorize
  endpoint for a sign-in with the client id, the callback and PKCE, not
  following the redirect. A 302 is good; a 4xx (Zitadel answers 400 when
  the app or the redirect URI is missing) or an unreachable provider stops
  the gateway with a message naming the client and the callback. The
  callback it checks is `--oidc-redirect`, else `http://<--addr>/auth/callback`
  (a wildcard address as `localhost`): give `--oidc-redirect` when browsers
  reach the gateway at another address.
- **`dun-acp serve --check`** (aw4 i_1m7s57qff59xrjd18j0p6r) proves the
  settings without starting anything, so a bad client id or an
  unregistered callback is found before anyone signs in: agents.json and
  hosts.json load; offline, the issuer is an absolute https URL (http only
  on loopback) with no query or fragment, the client id is there with no
  spaces, and the callback is an absolute http(s) URL ending in
  `/auth/callback` that agrees with `--addr` (a loopback callback on
  another port fails; one on another host is noted as needing a proxy in
  front; with no `--oidc-redirect` on a wildcard address, every address
  browsers use must be registered). Then, unless `--offline`, it fetches
  the discovery document (bounded by the same 10 seconds) and requires an
  authorization endpoint, a token endpoint, keys, the code flow and, when
  listed, PKCE S256, and runs the preflight above. What it cannot know:
  that the provider lists the callback. Zitadel's 400 at the authorize
  step says so; another provider may answer 302 and refuse only on its
  page. It says this every run, and how to be sure: the app's redirect
  URIs in the provider's console, or one sign-in at `/auth/login`.
- **The session**: `GET /auth/callback` sets `dun_acp_session`, 32 random
  bytes, HttpOnly, SameSite=Lax (the provider's redirect back is a
  cross-site navigation), Secure over TLS, for 7 days. The gateway keeps
  only its SHA-256, as `<home>/sessions/<sha256>.json` (the email and the
  expiry, mode 0600); expired ones are removed when met and swept at each
  new sign-in. A session opens exactly what the token opens: `/agents`,
  `/a/*/acp` and `/desks`.
- **Endpoints**: `GET /auth/info` (no token: whether sign-in is on, the
  issuer, and whether this browser has a session and for which email),
  `GET /auth/login?return=/path` (a path on this site only), `GET
  /auth/callback`, and `POST` (or `GET`) `/auth/logout`, which deletes the
  session and expires the cookie. A refused sign-in is a 403 page saying
  why.
- **The desk**: when `/auth/info` says sign-in is on, the login page leads
  with a primary "Sign in" button, the token form below it; signed in by a
  session, the side bar's foot shows the email and "Log out" (the header,
  until it went: "No header bar").
- **The token stays**, for scripts and for gateways behind the desk's: only
  the gateway serving the desk signs people in, and it holds the tokens of
  the gateways it relays, which never see the browser.
- **The Zitadel app**: client id `403426415938109442` at
  `https://id.iodesystems.com`, a public PKCE app (auth method none) in dev
  mode, with `http://127.0.0.1:7477/auth/callback` and
  `http://localhost:7477/auth/callback` registered:

      dun-acp serve --oidc-issuer https://id.iodesystems.com \
        --oidc-client-id 403426415938109442 --oidc-allow you@example.com

  A gateway at another address needs that address's callback registered on
  the app.
- **Tests**: `internal/oidclogin` and `internal/acpgw` (`signin_test.go`)
  against a fake provider (`internal/oidclogin/oidctest`: discovery, keys,
  an authorize endpoint that knows its callbacks, a token endpoint that
  refuses Basic auth and checks the PKCE verifier; ID tokens signed with a
  test RSA key). The preflight was also run against the real provider on
  2026-12-10: the registered callback passed and `127.0.0.1:7491`'s was
  refused with 400.

## The editor as built (step 3, first cut)

Code: `internal/acpgw/files.go` (roots, the file API), `fshub.go` (the
desks' `/fs/ws`), `fsagent.go` (ACP `fs/*`); `desk/src/editor/`. Terminals are
in Terminals as built, below.

- **Roots**: the working directories (`cwd`) of the sessions the gateway
  holds, from `session/new` and `session/load`. A path is resolved, every
  symlink followed (for a file that does not exist yet, its longest
  existing prefix), and must be inside a resolved root; a symlink inside a
  root that points out of it is refused, and so is a dangling one. With no
  sessions there are no roots and nothing to browse.
- **Reading the home**: the person's desk may also read (`GET /fs/file`,
  `/fs/list`, watch) anywhere under the host user's home, read-only: the
  answer says `"readOnly": true`, the editor shows it so and never saves,
  and a write there is 403. A link in a conversation to a file outside the
  session's folder opens ("I still want to read this file", 2026-12-15).
  Writes stay in the roots, and an agent's `fs/*` in its own session's.
- **The file API** (token-gated like `/desks`; dun-acp's own, agents never
  use it):
  - `GET /fs/roots`; `GET /fs/list?path=` (a directory's entries);
    with `&git=1` also a `git` section when the directory is in a
    repository: `{branch, root, dir, upstream?, ahead?, behind?, changed:
    [{path, status}], truncated?}`, the branch checked out ("" detached),
    the browsed directory from the repository's top ("" at the top), the
    upstream with the commits ahead of and behind it from the local refs
    (as last fetched: a read never fetches), and `git status
    --porcelain=v2 -z` against HEAD (statuses in v1's two letters),
    untracked files each listed, up to 2,000. Only asked for, as it runs git. The git reads run
    with fsmonitor off, submodules ignored, every filter driver the
    repository's config names switched off (clean and process emptied),
    no optional locks, no lazy fetch, the gateway's own `GIT_*` variables
    dropped (bar where the config lives), under 15s and 64 MiB of output,
    so a repository's own config runs no command — a repository can come
    as a tarball or a copied folder, its `.git/config` with it — and a
    read changes nothing;
  - `GET /fs/blame?path=` → `{path, lines: [{line, commit, author,
    summary, text}]}`, each line's last change (`git blame --line-porcelain`;
    a line not committed has the all-zero hash), and `GET /fs/diff?path=`
    → `{path, diff}`, the file's `git diff HEAD` with the working tree's
    copy as the changed side (an untracked file, or any file in a
    repository with no commits, against `/dev/null`; a file equal to HEAD
    the empty string). Outside a repository both are 400; blame of a file
    over 8 MiB is 413. They add `--no-textconv` and `--no-ext-diff` to the
    git reads' settings, so no diff driver runs;
  - `GET /fs/file?path=` → `{path, content, version}`: text only (no NUL,
    valid UTF-8), up to 8 MiB. The version is the content's SHA-256 (128
    bits), not the mtime, so a write the same second is still seen;
  - `PUT /fs/file?path=` with `{content, version}`: written only if the
    disk still has that version (`""`: the file must not exist), else 409
    with the disk's `{version, exists, content}`. Writes are a temporary
    file renamed over the old one, keeping its mode; missing directories
    are made;
  - `GET /fs/find?root=`: the files under a root for the desk's fuzzy
    finder, skipping `.git`, `node_modules`, `.venv`, `target` and other
    caches and build output, up to 50,000 files and 20,000 directories
    (`truncated` says when it stopped);
  - `GET /fs/ws`, a WebSocket of JSON-RPC messages: the desk says `open`
    (path, the version it loaded), `close` and `dirty` (it has unsaved
    changes, or not); the gateway sends `changed` (`{path, version,
    exists, content, by: agent|desk|disk, agent?, sessionId?}`) for an
    agent's write, a desk's save, or a change from outside seen with
    fsnotify on the open files' directories, and asks `buffer` (`{path}` →
    `{content, dirty}`). A disk change is told when two reads a settle
    (60 ms) apart agree and no newer event for the file arrived; a newer
    event's own read tells. A file read empty is told only when no event
    follows within 2 s: a truncate-then-write sends its second event when
    the content lands, and fsnotify gives no close-of-write.
- **`fs/read_text_file`**, within the session's `cwd`: when a desk has the
  file open with unsaved changes (the one that said so last), its
  CodeMirror text, else the disk; `line` (1-based) and `limit` are
  honored. A desk that does not answer in 3s gets the disk (dun waits 10s
  on its editor). Errors: outside the root is -32602, a missing file
  ACP's -32002.
- **`fs/write_text_file`**, within the session's `cwd`: the disk, then every
  desk with the file open. The gateway asks nothing: the agent asks first
  (dun does). dun, offered `fs/*` and mapped with `/mcp map fs`, writes the
  disk itself and then sends the editor the whole text, so the gateway's
  write is the same text again; its reads fall back to the disk on any
  error (docs/acp.md "read and write through the editor").
- **In the desk**, a buffer with no unsaved changes takes a change as one
  undoable transaction (Ctrl+Z takes it back), the changed text marked
  until the next keystroke and the status line saying who changed it. A
  buffer with unsaved changes takes it too when the two touch different
  lines (a line-level three-way merge against the text it was loaded or
  saved from, `editor/merge.ts`); when they touch the same or adjacent
  lines it shows `@codemirror/merge`'s unified merge view: the buffer's
  text, the other side's shown deleted, with Keep mine and Take theirs on
  each difference, Take all theirs and Done. Saving waits until the merge
  is done. A save that meets a stale version (409) goes the same way.
- **Editor windows** (`{kind: "editor", host, path}`) tile, stack and zoom
  like any window and are stored with the desk. A buffer outlives its
  tile while the window is open (another tab keeps its text and undo);
  closing a window with unsaved changes keeps the buffer, and says so,
  until it is opened again. Unsaved changes do not outlive a reload of the
  page.
- **Keys**: `Ctrl+P` (`Cmd+P`) finds a file on the focused tile's host
  (`path:12` opens at line 12; Enter, Ctrl+Enter, Shift+Enter as in the
  switcher); open files are in the palette; `Ctrl+S` (`Cmd+S`)
  saves. Vim keys (`@replit/codemirror-vim`) are a checkbox in the status
  line and a switcher command, off by default, kept in localStorage
  (`dun-acp.vim`). The palette's `Alt+X` (`⌘K` on a Mac) works in the
  editor, twice for keyboard mode; `Ctrl+K` there is the editor's.
  `Esc` outside keyboard mode is the editor's, so Vim's normal mode
  keeps it. The editor keeps its own keymap (no Emacs keys from the
  desk). The focused tile's editor takes the keys when keyboard mode or
  a dialog ends.
- **Following the agent**: a tool call's `locations` are links under its
  card; one opens the file at its line, in the tile already showing a
  file if there is one, else as a new window (a new leftmost column, or
  a tab of the leftmost tile).
- **Languages** come from `@codemirror/language-data`, each loaded when a
  file needs it; CodeMirror itself loads with the first editor window
  (the desk's first page does not carry it).
- **Tests**: `internal/acpgw/files_test.go`: confinement (a symlinked file
  and directory pointing out, a dangling link, `..`, a root's sibling, a
  linked root), the API (versions, a stale write, create-only), and the
  fake agent's `read`/`write` prompts against a fake desk holding a dirty
  buffer, an outside change and a removal, a desk that does not answer.
  `desk/src/editor/editor.test.ts`: the merge decision and the finder's
  ranking. Checked end to end in headless Chrome: a location link opening
  a.txt at line 3, the agent reading an unsaved buffer (whole and by
  line), Ctrl+S, an agent's write shown and undone, a clash as a merge
  view kept and saved, an outside change, Ctrl+P (node_modules skipped,
  Go highlighted), the switcher's files, Vim's Esc and the palette's key, and a
  reload bringing the editor back.

### The files window

Carl 2026-12-10: "can we see/edit files in the dir?" The editor was
reachable only by Ctrl/Cmd+P and tool-call links, neither of which a phone
has. The files window (`desk/src/tiles/FilesTile.tsx`, window kind
`files`: host, root, path) lists one session directory a folder at a
time, from `GET /fs/list`:

- Folders first, then files, by name as people sort them; sizes; dot
  files dimmed; `..` and the path above (each step a button) go back up.
- Tap a folder to go in, a file to open it in an editor (the desktop's
  usual place for it; a tab on the phone). **Search** (or `/`) filters
  the folder (below),
  **New file** opens an editor on a name not yet on disk (its first save
  creates it, folders included), ↻ reads the folder again (it also does
  when the page is shown again).
- Opened from the folder button at the left of the session's message bar,
  or the switcher's "Files: <dir>" row for each session directory. One
  window per directory; opening it again shows it where it was.
- The desk is now saved as the page goes (a reload, a closed tab, a phone
  switching apps), not only 0.4s after a change.
- Checked in headless Chrome on a phone: the session's folder button, a
  folder, a file edited and saved to disk, the switcher bringing the
  window back in the same folder, a new file created, and the desktop's
  tab after a reload.

**Search** (Carl 2026-12-10: "file browser should have a search "/"?"):

- `/`, when the window has the keys (focus is in it, or on nothing while
  it is the focused window) and not in a field, or the Search button
  (the phone's way), opens a search field above the listing. Typing
  filters the folder at once, fuzzily on names (the finder's scoring,
  `editor/fuzzy.ts`; folders first among equals).
- **Everywhere**: Tab, the field's Here / Everywhere switch, or the last
  row ("Search everywhere in <root> for ...") searches the whole tree
  under the window's root: `/fs/find`'s files (bounded by the gateway:
  50,000 files, 20,000 folders, `node_modules` and the like skipped) and
  every folder above them, read once and kept 30 seconds. A match shows
  its folder beside its name.
- The arrows move the selection, Enter opens it (a file in an editor, a
  folder entered, which ends the search), Esc ends the search. The
  Ctrl/Cmd+P finder is unchanged: it searches every session root of the
  host from anywhere; `/` is this window's own.

**Git** (Carl: "git details for a repo directory (branch, blame,
changed files, diff viewer)"): a folder inside a repository is listed
with `git=1`, and outside one nothing of git shows.

- The bar names the branch ("detached" for none), then `↑N` `↓M` for
  the commits ahead of and behind its upstream as last fetched (the
  title says so); "N changed" beside it opens the files changed against
  HEAD in the list's place (it never opens by itself; again, or a crumb,
  is the listing).
- A changed entry carries a letter coloured by kind: the change's own
  (M, A, D, R) amber when the working tree has it, green when it is all
  staged; `?` untracked, `!` a merge conflict; a folder a dot coloured as
  the most pressing change under it. The title says it in words.
- A file from the changed list opens on its diff against HEAD (the tool
  calls' diff rows); a file's context menu (right-click, a long press on
  the phone) opens its diff when it is changed, else its blame: each
  line with its last commit, author and summary, said once per run of
  lines from one commit. Diff / Blame switches between them, Open (right)
  opens the file in an editor, ← or Esc goes back.
- The folder and its git state are read again when the page is shown,
  on ↻, and on each change the open files hear of (a save, an agent's
  write, a change on disk: `editor/state.ts` `noteFileChange`).

Not yet: renaming, moving and deleting files, following the
agent automatically, and keeping unsaved changes across a reload. Other
hosts' files are reached through the relay (Many hosts as built, below).

## The chat's details

Carl 2026-12-26, on the "In this chat" row that listed a chat's files,
proposals and jobs above its conversation and wrapped to three lines on
his phone: "In this chat is unreasonable. It's going to get stupid fast.
... I figured we have a left drawer for nav, and a right drawer for chat
details that open other windows for those resources", then "resources
shouldn't be auto added, if we click them, they get added". The row went;
why: docs/decisions.md "The chat's details drawer". Code:
`desk/src/artifact/ChatDetails.tsx`, `opened.ts`, `DetailsDrawer.tsx`,
`detailsopen.ts`; the gateway's `internal/acpgw/opened.go`.

- **One button** at the right of the chat's title bar: an icon, a quiet
  count of what the details hold, and the wait colour's dot when
  something in them needs the person. The title bar's ask line ("N
  waiting on you", or what the ask waits on: plans/ChatAsks.tsx) stays
  as it was; the button does not repeat its words.
- **Phone**: the button is the top bar's far right and opens a drawer
  from the right over a scrim, a modal dialog. A tap on the scrim, ×,
  Esc or Back closes it, and so does anything opened from it. No swipe
  in from the right edge: Android's Back gesture is there.
- **Desktop**: the same button in the tile's head toggles a panel beside
  the chat, inside its tile, that stays open; which chat windows have it
  open is kept in this browser (`dun-acp.detailsOpen`).
- **What it holds**, top to bottom, each group with its count, folded
  below its first four ("N more"), with a search once it holds more than
  eight:
  - **Needs you**: the chat's questions and proposals waiting, and its
    sub-agents', the same items as Waiting on you's (not copies), Review
    or Answer at the right; it opens Waiting on you at the item (from
    increment e of docs/asks.md "Where an ask renders", the card in its
    chat).
  - **Plan**: its dund plan, the row opening it in the Plans window; an
    agent's own plan (ACP), its steps.
  - **Resources**: only what the person opened from this chat: a file a
    message names, once clicked; a proposal or question opened as a tab
    of it (from Needs you in the side bar, say); one opened from the
    details. Nothing is added from the chat's prose or its tools'
    writes. Newest first by when each was first opened; opening one
    again does not move it. Each opens as a tab (`store.openResource`).
    A quiet × (on hover; faint on a touch screen) takes it off the list,
    the resource left as it is; the row stays in place as "Removed ·
    Undo" while the details show, so nothing moves under the pointer.
  - **Sub-agents and jobs**: the sessions it started (the side bar's
    sub-agent rows whose parent is this chat) and its background jobs,
    each opening its window; a job is not added to Resources.
  - **Favorites**: the chats favorited to this one.
  - **Options**: Rename; Pin to the side bar (a global favorite); on a
    chat with a parent, Favorite in <parent> (a pin in the section
    `chatfav:<parent's session key>`, listed in the parent's Favorites);
    on a phone, Report a bug.
- **Where "opened" is kept**: per chat, per person, on the gateway that
  serves the desk (`GET` and `PUT /opened`, `<home>/opened.json`, as the
  pins are: one list, replaced whole; an entry is a chat's session key,
  the resource's key, its kind, name, host, whether the chat wrote it,
  and when it was first opened), so every device of the person's shows
  the same. The hostless app keeps it in this browser (`relay/app.ts`).
  The desk keeps a copy in `localStorage` (`dun-acp.opened`), shown at
  once on a reload and offline; a change the gateway did not take is put
  to it on the next read. At most 50 a chat and 1500 in all, the oldest
  going first.
- **Report a bug on a phone** is the menu's last line (Report) and the
  details' options: the floating button sat over the messages. The
  desktop keeps the floating button.
- **Tests**: `desk/src/artifact/details.test.tsx`;
  `internal/acpgw/opened_test.go`.

## A resource's tab

A chat's resource opens as a tab (docs/product.md "Every resource is a
node with its own chat"; `desk/src/artifact/ResourceWin.tsx`): a file, a
proposal or a question, and its own chat.

- **Desktop, a file**: a line with the main chat's name › the
  resource's name; the file; its version line ("v1 · changed by the main
  chat · 1 min ago"); its chat under it, with its composer. An HTML file's
  page fills the free height; its chat takes what it says, at most half
  the window, then its log scrolls.
- **A proposal or a question, desktop and phone** (Carl 2026-12-28: "all
  that vertical space is consumed by the question as opposed to being an
  item in the chat, scrollable"): the line with the main chat's name ›
  the name, then the chat, one scroll. The item is the chat's first
  entry: the question or the proposal's document, its answer row (the
  options, Send; Withdraw, Approve), its version line, "Chat about
  <name>", then the messages, top down; the composer at the bottom. With
  few messages the free space is under the last message, never between
  the item and the messages. Read up past the item, the line's name
  becomes "<name> · Answer" (while it waits) and a tap scrolls the chat
  back to it (plans/Discussion.tsx `useAway`, `toItem`, as the queue's
  item and an ask's page). No tabs on the phone: the item scrolls, so it
  has the whole height when read.
- **Phone, a file** (the phone shell, below): through the shell. The bar
  has the main chat's light (its name too on a wide screen; a tap goes
  up) before the file's name. Two views, Page (File for a text file) and Chat; Chat says "1
  new" when its chat said something unread. Page's content is the
  version line, then the file: an HTML file is its preview, which fills
  the content once the line has scrolled away. Chat's content is the
  chat's log, the version line its first line. The foot is the chat's
  composer, "Ask about <name>…", on both views, the same draft; before
  the chat exists its first send starts it. Info: the path, Reload, and
  through the relay "A snapshot through the relay: what it fetches later
  does not load." The panel at the far right is the main chat's
  details: its Resources switch between the chat's open resources, so a
  file has no strip of resource tabs (Q1). A version line's "1 min ago"
  advances.
- **"snapshot"** said the page came through the relay: the host inlined
  its CSS, scripts and images and it loaded once; what it fetches later
  does not load. On the phone's line that is "loaded once" after the
  version, and ↻'s title says the rest.
- **Zoom**: the desk's viewport allows pinch-zoom, and nothing in a frame
  stops it; a phone's browser zooms the page with the frame in it, not
  the frame alone. A page's own viewport meta is left as it is: in a
  frame the browser does not apply it.

## The phone shell

Carl 2026-12-27 accepted the phone shell proposal and its Q1-Q9; an
architect's review then set the seam (docs/decisions.md "The phone shell
(Carl 2026-12-27)"). Graph: docs/graphs/phone-shell.yaml. Code:
`desk/src/frame/` (the contract), `desk/src/phone/Shell.tsx`,
`desk/src/phone/shell.css`.

- **One view contract** (`frame/frame.tsx` `WinView`). A window fills
  one view: title, parent (its light, its name, up), panel (the chat
  whose details the bar's far right opens), mark (Info's dot), Info rows
  (cbar.ts `Row`), two or three views (`View`: id, label, a note such as
  "1 new", body) and the one first shown, content (when no views), foot.
  `onView` tells the window which view is shown (a chat is read only
  while its view is). It renders its frame in its own scope,
  `<Frame …>{content}</Frame>`; `useFrame()` gives the frame from context:
  the phone's Shell now, the desktop's Tile later. With no frame the
  window draws as before.
- **ViewTabs** (`frame/ViewTabs.tsx`): the tabs and the views apart, so a
  frame puts the tabs in its tabs region and the views in its content. ←
  → Home End move between the tabs, as the weight popover's do. Every
  view stays mounted in one cell, the hidden ones unseen: a page's frame
  and each view's scroll stay as they were.
- **The chat is its log and its composer** (`tiles/SessionTile.tsx`
  `ChatLog`, `tiles/ChatComposer.tsx`): SessionTile is the two, one over
  the other; a frame places them apart. The draft (text and attachments)
  is `drafts.ts`'s alone: every composer on one chat shows the same
  draft, and a send clears it in all. A chat not made yet has its draft
  under `pending:<host>:<item>`.
- **`framed`** (`frame/kinds.ts`): a `Record<Win["kind"], …>` saying
  which kinds draw through the frame. A kind added to `Win` without an
  entry fails tsc. Built: an artifact window on a file.
- **Phone keeps the fixed parts**: the menu, search, the panel, the swipe
  along the bar, the slide as windows switch, Back. It hands them to the
  Shell through context (`ShellPartsProvider`). A
  framed window's screen is the Shell's; an unframed one keeps the old bar
  and body (below, "The phone view as built"). A framed window that
  fails to draw shows its error inside a Shell with its title: the menu
  stays.
- **The root of a framed screen is marked `data-shell`.** The global
  `.phone button` 44px floor and its `min-height: 0` exemptions do not
  apply under it. The floor is deleted when every kind is framed.

**The regions**, top to bottom. Chrome above the content is at most 84px.

| Region | Size | Holds | Never |
| --- | --- | --- | --- |
| Bar | `--ph-bar` 44px + safe-area top | Left: the menu. Middle: the parent's light, then its name where 280px or more is left for the two (a tap on either goes up), then the title on one line, cut with an end ellipsis; the parent's name gives way first, and below 280px it is not drawn (a phone held upright shows the light alone). Right, in order: search, Info, the panel; an absent icon leaves no gap. | A second line. A fifth icon. Text buttons. A status word. |
| Tabs | `--ph-tabs` 40px, one row | Two or three views of the one thing on screen (Page · Chat). Plain words; the chosen one in text colour and 600; "1 new" after a label. | Window switching. The screen's own name. A fourth tab. Underlines, pills, boxes. |
| Content | the rest | Exactly one scroll owner: the log, the document, the page's frame, a list. Its first line may be quiet meta (the version line); it scrolls away. | A pinned row. A nested scroll. A header or toolbar of its own. |
| Foot | composer: field + `--ph-crow` 44px; action bar: `--ph-act` 56px | The composer on anything the person can chat with; an action bar when the screen asks for a verdict, the primary filled at the right. | A composer and an action bar on one view. More than two buttons and ⋯. |

**Touch and density.** `--hit` 44px: a button on its own (the bar's
icons, Send, an action bar's buttons). `--row-1` 28px: rows a person
scans (the drawer, the panel, tool-call lines, Info's lines). `--row-2`
40px: rows a person picks one of (a sheet's choices, tabs). A list row is
its own target, edge to edge, rows touching: no 44px floor per row. A
row's own act sits at its right in accent text, no box. A selected row:
`--select` background, accent text. Inputs 16px text, 44px tall. No
borders, dashes or chips on the phone.

**Where each extra goes.** A new kind of extra adds a row here, not on
screen.

| Extra | Goes to |
| --- | --- |
| What waits on the person in this chat | The panel's Needs you; the panel's icon carries the dot and the count (Q4). |
| Who and where: agent @ host · state, the folder, the path | Info, one 28px line each. |
| Settings and usage | Info, a row that opens its sheet (Q3). |
| The version line | The content's first line; it scrolls away. |
| Reload, open in the host's browser, forward a port, "snapshot" | Info rows; "snapshot" is the line "A snapshot through the relay: what it fetches later does not load." |
| The chat's other open resources | The panel's Resources, the menu's Windows, the swipe along the bar (Q1). |
| The parent link | The bar: the parent's light before the title, its name too when it fits (Q2). |
| "Chat about <name>" labels | Removed: the composer says "Ask about <name>…". |
| A proposal's verdict | The foot's action bar on the Proposal view: Reject left, Approve right; Withdraw in Info (Q8). |
| A mode of one view (Source or rendered) | A view, when there are at most three; else Info. |
| Hints ("/ for commands", tips) | Not on the phone. |

**The overlays.** One phone overlay for menus and popovers, the Sheet:
a 40px head (a title or the views' tabs, not both), one body that
scrolls, its search sticky at its top, over the composer (Q9), keeping
the most height it reached, closed by the dim, a drag down or Back; no
sheet on a sheet. Each overlay's fate:

| Overlay | Fate |
| --- | --- |
| The menu drawer (nav/Drawer.tsx) | Stays a drawer from the left; 28px rows, no indentation, no empty groups (phase e). |
| The panel (artifact/DetailsDrawer.tsx) | Stays a drawer from the right; on a resource window too (phase a, a file). |
| The overview (Windows · N) | Stays a full-screen layer. |
| Search (Switcher), the finder (editor/Finder.tsx) | Stay full-screen layers. |
| The folder picker | Stays a full-screen layer. |
| About's menu | Becomes Info, a Sheet (phase d). |
| SettingsSheet (forms/Settings.tsx) | A Sheet, opened from Info (phase d). |
| The composer's pops (Composer.tsx Pop, WeightPop: Model · Thinking · Sandbox) | Sheets, the views' tabs in the head (phase c). |
| StopAsk (Stop agent or Stop all) | A Sheet (phase c). |
| SessionSheet, ForkAsk, NewSubprojectDialog, ShareDialogs, MCPPanel, KeysHelp | Sheets (phase f); MCPPanel's tabs are the views' tabs. |
| The slash menu | Stays above the field: part of the composer. |
| Toast | Stays, above the foot. |
| The dialog close (×) over search and the finder | Goes with their own close (phase f). |

**The keyboard and the side.** The keyboard up (the visual viewport
120px or more shorter than at this width): the tabs hide; the bar, the
content and the foot stay. A phone on its side (at most 500px tall): the
bar and the foot only around the content; no tabs.

**Phases**, each a working desk, old beside new: a, the shell and a
file's window (built); b, a proposal and a question (Proposal · Source ·
Chat, the action bar; the strip of resource tabs goes); c, the weight
sheet through Sheet; d, the chat's bar (Info, waits to the panel only);
e, the drawers; f, the other kinds and overlays, ArtifactView and
AskFullView folded into ResourceWin (artCompose goes); g, the floor
deleted, the ratchet a fail; h, the desktop Tile as the second frame.

**The checks.**

- The CSS ratchet (`desk/src/phone/csslint.test.ts`, its counts in
  `desk/src/phone/ratchet.json`): counts dashed borders, raw colours in
  components, `position: sticky|fixed` outside shell.css, `.phone `
  selectors outside shell.css, and `store.phone` reads outside the
  frames. It fails when a count rises, and asks for the file to be
  lowered when one falls.
- The region test (`desk/src/phone/shell.test.tsx`): renders the Shell
  with a framed kind's view and checks the regions (bar, tabs?,
  content, foot?), the bar's right icons in order, one tablist of two or
  three, none named the title, no header and no second scroll owner in
  the content; a 120-character title stays one line and keeps the icons.
- The walk (`ux/walks/phone-shell.json`, docs/ux-desk.md): a file's
  window at 390x844 and 360x780 in a real browser, its regions measured,
  with the keyboard down and up.

**Not the shell's.** Text dun records for the person reaching the
screen (an ask id like pa1, a brief, "queued" that never clears) is its
own class, and needs its own owner.

## The phone view as built

Carl 2026-12-10: "The mobile view should be less of a tiling manager and
more of the android experience of phone sized windows that can be swapped
to." Code: `desk/src/phone/`.

- **When**: the viewport matches `(max-width: 700px), (pointer: coarse)
  and (max-height: 500px)`, so a phone either way up; a tablet, and a
  desktop window wider than 700px, keep the tiles. It follows resizing and
  turning (a `matchMedia` listener). Keyboard mode is off on the phone and
  the switcher lists no tiling commands.
- **One window at a time**, full screen: a session, the hosts list or an
  editor. The top bar is one 44px row under the safe-area inset (Carl
  2026-12-27: "The mobile header is dumb, why not use an icon next to the
  right sidebar icon instead of using two lines of crazy high padding
  items?"): the menu, the window's title on one line (an end ellipsis; a
  chat's opens its settings and usage), search (the switcher, full
  screen), + (a new session with the shown session's agent and
  directory, else the first agent's), the window's **About** icon, and,
  on a chat, at the far right, the chat's details (below, "The chat's
  details"). About opens a menu under the bar of what the bar's second
  line and the rows under it said: on a chat, the session's icon and, on
  one line, its agent's short name (its title: dun, Claude Code) @ host
  and state word ("dun @ laptop · idle"; the agent's full label, its
  version and where it is installed, is the line's title), its folder, its ask line or "N waiting on
  you" (Review, Answer or Open; desk/src/plans/ChatAsks.tsx), and "Your
  asks N"; on another window, its one line (a path, a host, what the
  window is). A tap on a row's button opens it and closes the menu. The
  icon carries a dot only for a state that needs the person: the wait
  colour for the chat's own question, but not while an item of its or its
  sub-agents' waits in Waiting on you (the details button beside it
  carries that dot; its Needs you lists the same items), the state's own dot
  for reconnecting or ended, an editor's unsaved or conflict mark; and
  the count of the chat's open asks, hidden at 0. Search and + stay on
  the bar at 360 wide: with the status dot and the session's icon off the
  row and no gap between the buttons, a chat's title has 146px at 360 and
  176px at 390 (95px and 128px with the two lines). The count of open windows that opened the overview is
  the menu's **Windows · N** row, under its top row, with how many wait
  on you (Carl 2026-12-26). There is no bottom bar (Carl
  2026-12-10: "Get rid of the mobile nav bar, the upper tabs is great, it
  should have the search and + in there").
- **The windows are the desk's own.** The phone shows the focused tile's
  active window; showing another focuses it, so the desktop finds the
  same window in front. New sessions, files and the hosts window open as
  tabs of the focused tile (the store's `phone` flag turns a split into a
  tab), so the phone adds no splits to the tree, and a desk set up on the
  desktop keeps its tiles.
- **Recents order**: the windows, most recently used first (`mru`, kept
  in the saved desk). Showing a window on either view puts it first.
- **The overview** (the menu's Windows · N): the windows
  as phone-shaped cards, oldest on the left and the current one centered,
  scrolled sideways. A card shows the session's last messages and tool
  calls; one waiting on a permission question says "Waiting on you". Tap
  a card to show it; swipe it up, or its ×, to close it (its session keeps
  running on its host).
- **Back** is the phone's own (Android's gesture or button): it closes the
  overview or the switcher. A back stack of windows (`actions.ts`) is kept
  but has no button since the bottom bar went. Back goes to the window last
  left; a **peek** — a window the conversation created (a preview, editor or
  files window opened from a link) — is closed by Back, not shown, so a peek
  never lingers after you navigate away from it (Carl 2026-12-14: "if me
  navigating to something creates it, going back should close it"); a window
  that was already open is only shown. A focused **browser pane** intercepts
  Back while its page can go back (`BrowserTile.tsx` registers a layer): Back
  navigates the page; at zero the layer is gone and Back falls through to the
  window-level rule — close the peek, else the previous window.
- **Swiping along the top bar** flicks windows as Android's gesture bar
  did: to the right, the next older window; to the left, back toward the
  newer. A run of swipes walks one held order; a pause of a second ends it
  and the window shown becomes the most recent.
- **Touch**: targets are 44px or more, inputs 16px (no zoom on focus),
  but for list rows: the drawer's rows and the log's tool-call lines are
  as tall as their text plus 2-3px a side (Carl 2026-12-27: "much too
  big ... way too spaced"); each row's button spans the row's width, so
  the whole line is the tap area, not its padding;
  on/off controls (`role="switch"`) are switch pills — a pill track with a
  knob on the side the state is on — drawn inside the 44px target;
  nothing depends on hover; `viewport-fit=cover` with the safe-area
  insets, `interactive-widget=resizes-content`, and the view fitted to the
  visual viewport so Safari's keyboard does not cover the prompt; with the
  Enter in the prompt is a new line; Send sends.
  Animations are 0.16s and off under `prefers-reduced-motion`.
- **Tests**: `desk/src/phone/model.test.ts` (the order, Back, closing, the
  quick switch). Checked in headless Chrome at 390x844 with touch events:
  a session, the switcher's new session, a permission question and the
  badge, Back, three cards, a card swiped up, a card tapped, swipes along
  the bar both ways, the question answered, the keyboard (a shortened
  viewport), landscape, the saved desk (one tile of tabs, the order), a
  reload, and the tiles again at 1440x900.

Not yet: card previews of editors' text, a card for each desk, and
dragging the window with the finger during a swipe along the top bar (it
moves a quarter as far, then switches).

### The message bar

Carl 2026-12-10: "16pt font, no armor or lame gutters and embed the send
button. Long press on the send is file upload, also DND should work."

- One field with no frame around it and a thin margin, its text 16px; it
  grows with what is typed up to about a third of the screen. The row of
  icons under it (The composer's bar, below) ends in Send (an arrow in a
  circle) at its bottom right; while the agent works and nothing is typed
  Stop stands in Send's place (Messages while the agent works, below).
- **Attaching**: a long press on Send (450ms; a ring fills while held)
  opens the file picker; files dropped anywhere on the session, or pasted
  into the field, attach too. Attached files show as chips (an image's
  thumbnail) with a × each, and can be sent without text.
- **What a file becomes** (`desk/src/attach.ts`): a browser file has no
  path the agent can read, so it travels in the prompt. An image goes as
  an `image` block when the agent's `promptCapabilities.image` says it
  takes them; a text file (by type, by name, or with no extension; UTF-8,
  up to 1 MiB) as an embedded `resource` (`attachment:///<name>`) when the
  agent takes embedded context, else as text in an `<attachment name="…">`
  tag. Anything else, or anything over 10 MiB, is refused with a toast
  saying why. dun takes both images and embedded context.
- The log names attached files ("📎 name") instead of showing them whole,
  on the desk and on a reload from the gateway's log.
- Tests: `attach.test.ts`, `session.test.ts`; checked in headless Chrome
  on a phone (16px, the long press opening the picker and sending
  nothing, a picked file, a dropped file, a binary refused, the send) and
  at 1440x900.

### A click in a session puts the caret in the prompt

On desktop, a click in a session tile that lands on nothing focusable (a
message's text, the gaps between messages, the tile's empty space) focuses
the prompt, as a chat window does (Carl, 2026-12-11). Not when the click
landed on something that takes focus itself (a button, link, field,
summary, anything with a tabindex, a terminal, the browser view), and not
when the click ended a text selection: that is kept for copying. The phone
layout is left alone (focusing the prompt there opens the keyboard). The
rule is `caretOnClick` in desk/src/tiles/clickfocus.ts.

### The composer's bar

Carl 2026-12-11: "on thin session views, the bottom bar gets absolutely
overlapped with things in it, trippledot more collapse?" and "the three
dots are vertical too". Carl 2026-12-15: "we put too much crap in it":
the row goes by icon (the mockups: `docs/mockups/composer.html`, the
desktop, and `docs/mockups/composer-mobile.html`, the phone).

**The row**, left to right (`desk/src/tiles/Composer.tsx`, the pure part
in `desk/src/tiles/composer.ts`):

- **The computer** (a monitor): one menu with Files and Terminal in the
  session's folder and the session's Browser when it holds one. On the
  desktop the **tool calls** menu and the **MCP** plug follow as their own
  icons; on the phone they are rows of the computer's menu.
- **Background jobs** take the middle: one quiet line per running job
  (`◐ make e2e · 4m`), a count (`◐ 2`) when narrow and on the phone,
  nothing when none runs. A click lists them all (command, time, owner,
  step, a failure's exit), the ones ended lately too. They come from
  dun's `session_info_update` `_meta.dun.jobs` (the whole list each time;
  the key absent: no change; `[]`: none), parsed in `session.ts` `toJobs`.
- **Done when** (a check): Run until's choices with what each means, and
  the turn cap a step in ("Turn cap: 20 ›"); an agent's own modes when it
  has no mode option. The cap's turns are a small count inside the
  button; an amber dot while a goal waits for the next message.
- **The weight** (a kettlebell): two tabs, Model and Settings (Carl
  2026-12-27: "two tabs instead of multiple scrolling boxes"). It opens on
  Model; the tab is not kept between opens. Model: the model as a
  type-ahead (a field that filters by any part of a choice's name or
  group; ↑ ↓ move, Enter picks, Esc closes), the field pinned at the top
  and the list under it the only thing that scrolls. Settings: thinking as
  a short choice list, any other option of the agent's, the sandbox, then
  the Data, "answered by" and context lines; it scrolls if it must. One
  scroll per tab, never one inside another. The panel is as tall as the
  taller tab, up to its room, so a switch does not move it. The tabs are a
  tablist (← → between them); the active one is marked by its text, no
  box. An agent with no model option gets the settings alone, no tabs.
  A model that cannot honour zero data retention is marked "no ZDR";
  picking one asks first (Cancel left, "Use it without ZDR" right). A
  quiet Data line says "zero retention", or "not zero retention, on
  <model> (your choice)" with an amber dot on the icon while the session
  runs on such a pick ("The data policy" below).
- **The plan**: `done/total` inside the button, an amber dot while the
  agent asks the person something. Not drawn for an empty plan. A click
  scrolls the chat to its plan card and expands it (docs/asks.md "The
  plan is one card in the chat"), as the title bar's Waiting on you goes
  to a card; it opens no popover (Carl 2026-12-30: "the plan viewer on
  the composer sucks"; tiles/Composer.tsx `PlanButton`, plans/PlanCard.tsx
  `toPlan`).
- **Context and cost**, just before Send: the whole percent (14px), then
  the tokens used to three digits (47.2k, 263k, 1.05M) over the chat's
  spend in the person's window with its sub-chats rolled up, named for
  the window ("today $1.20"), 11px. It is the host's `/usage?kind=chat`
  (docs/product.md "Spend is partitioned by chat"; `usage/spend.ts`),
  read when drawn and again on each `usage_update` in the chat's tree,
  never on a timer; not the session's lifetime `usage_update.cost`.
  Tapped, it opens the window choice (today, 7 days, 30 days, all time, a
  range of days; one for every figure, kept on the device) and the spend
  by chat, each line opening that chat. A discussion's composer has it
  too. On the phone a thin ring round Send says how full the context is
  too.
- **Send** at the right; while a turn runs and nothing is typed, **Stop**
  stands in its place (typing brings Send back, which queues; ⌘↵ / Ctrl+↵
  is still Send now).

An icon with nothing behind it is not drawn (an agent with no Run until,
no plan, no settings). Each icon's tooltip and label say its value
("Done when: Run until goal · 20 turns", "Model and thinking: … · medium",
"Plan: 4 of 7 done"); nothing opens by itself. On the desktop a menu or
panel opens above its icon; on the phone as a sheet just above the
composer over the dimmed log, which a tap closes. The list menus (the
computer, done when) are the ⋮ menu's (`MoreMenu`) behind their own icon,
with its keys. The composer's padding is about 10px 12px 2px on the
desktop; on the phone it is one field and one 44px row flush to the
bottom (the home bar's inset under it).

The bar under the field (`desk/src/tiles/CBar.tsx`, the decision in
`desk/src/tiles/cbar.ts`) never overlaps, shrinks or wraps: each item keeps
its own width, and what does not fit moves into a **⋮ menu** (three
stacked dots, `aria-label="More"`, `aria-haspopup="menu"`) just left of
Send, which always stays.

- **Measuring**: one ResizeObserver watches the bar's width, each item,
  the ⋮ button and the end (Send or Stop); a width is kept per item, so an
  item in the menu is counted at the width it last had on the bar. Before
  the first paint and when the items change, the bar decides from what is
  measured then, so it is never drawn overflowing. A container query was
  not enough: what fits depends on the items (a job's command, whether a
  plan is held), not on fixed breakpoints. Below a 200px tile a container
  query on the session takes the composer's padding and makes Send 28px.
- **The order the bar gives things up in** (`stepsFor`): the jobs' lines
  go to a count, the context and cost to the percent; the MCP plug and
  the tool calls' menu move into the computer's menu (a step's `into`:
  their rows join that menu while the computer is on the bar); then into
  ⋮ go the plan, done when, the context and cost, the jobs, the weight,
  and last the computer (with what it took in). The bar takes the fewest
  steps that fit; the order is strict, so the bar reads the same at every
  width.
- **Hysteresis**: a step is taken back (an item comes out of the menu or
  out of its compact form) only with 24px to spare (`slack`), so a tile
  dragged across a boundary does not flicker an item in and out.
- **The menu**: a labelled row per item given up, in the bar's order:
  "Files", "Terminal", "Browser", "Tool calls: grouped ›", "MCP servers &
  rules", "Background jobs: 2 running ›", "Run until: … ›", "Turn cap: …
  ›", "Model: … ›", "Thinking: … ›", "Plan: 4 of 7" (a row that goes to the plan card and closes the menu), and "Usage: 82k / 200k
  (41%) · ≈ $0.25" as text. A row with › opens its choices in the menu's
  place (a "‹ Model" row heads them), the current one focused; choosing
  one does what the bar's control does and closes the menu. Keys: ↑ ↓
  Home End move (round, past text and disabled rows), Enter, Space or →
  open or choose, ← or Esc go back out of a sub-list, Esc closes and puts
  the focus back on its button, Tab or a click away closes. ↓ or ↑ on ⋮
  opens it at the first or last row. It reuses the tool calls' menu's
  look (`.tmenu`).
- Tests: `desk/src/tiles/cbar.test.ts` (the order, folding into the
  computer, the widths a shape needs, what fits, the hysteresis band, a
  sweep down and up), `desk/src/tiles/more.test.tsx` (the menu's keys),
  `desk/src/tiles/composer.test.ts` (the three-digit numbers, the cost,
  the jobs' lines and their parse, which icons a session draws and what
  they say, the type-ahead's filter, Stop for Send) and
  `desk/src/tiles/composerbar.test.tsx` (the row drawn in a session tile:
  its icons and labels, the phone's computer menu, done when, Stop and
  Send, a model picked by typing).

### A new desk build

An open tab keeps the desk it loaded; after a deploy it ran the old one
until reloaded (Carl closed his last window and the old desk showed no
welcome screen). `desk/src/version.ts` compares the tab's hashed entry
script with the one the gateway's (uncached) index.html names now, when the
tab is shown or focused, when the network comes back, and every 3 minutes,
and offers "A new version of the desk is ready · Later · Reload" at the top.
It never reloads on its own: a half-typed message would be lost.

### The chime

(Carl 2026-12-10: "Desktop doesn't have chime?!") A short synthesized
sound (`desk/src/chime.ts`, Web Audio, no asset) when an agent's turn ends
(two falling notes) or it starts waiting on the person (rising notes; the
phone also vibrates), unless the person is watching that session: its
window focused and the page visible and focused. A reattach's replay makes
no sound, and neither does an agent that exited. Browsers allow sound only
after the person has pressed a key or the pointer on the page, so the
first chime of a fresh tab can be silent. Off: `localStorage
"dunacp.chime" = "off"` (`toggleChime`; a switch in the desk is to come).

### Slash commands

(Carl 2026-12-10: "We also need to handle slash commands in dun-acp".) An
agent publishes its commands with `available_commands_update`; ACP has no
command call, so a command is a prompt whose text starts with `/name`, sent
as typed. The desk keeps each command's name (a leading `/` dropped), its
description and its input hint (`input.hint`; `session.ts` `toCommand`).

- Typing `/` at the start of an empty message opens a menu above the field
  (`slash.ts`): name prefixes first, then a word of the name (`rag-setup`
  for `set`), then, from two letters on, the name or description containing
  what is typed. Eight rows at most.
- ↑/↓ pick, Tab or Enter complete (`/name ` with the caret after it), Esc
  closes it for that text. Enter on a name typed in full sends it; on the
  phone, Enter in the menu completes, as a tap on a row does.
- The menu closes once the name is followed by a space; the command's hint
  is the field's tooltip. With commands published the placeholder says
  "/ for commands".
- Nothing is run by the desk: `/plan the release` goes to the agent as that
  text, which is what ACP's spec says a client does.

Turns: two prompts with no answer between them used to join into one
bubble (user chunks were merged with the message before). The end of a turn
(`_dunacp/prompt_done`, now also kept in the session's log so a replay has
it) ends the message; the next chunk starts a new one.

### Messages while the agent works

Carl 2026-12-10: "no message queueing? I like our OOB delivery system --
can we get this back?"; then: "I'd like them to be registered as queued
and floating until they drain - and it should drain quicker than
intellij". Send used to be disabled while a turn ran. Now the field stays
usable and Send queues; Stop sits beside it.

- **Keys**: Enter sends (queues while the agent works); Shift+Enter and
  Alt+Enter (⌥↵) insert a new line; **⌘↵ on a Mac, Ctrl+↵ elsewhere, is
  Send now**: while a turn runs it stops the turn and sends this message,
  with everything queued, as the next prompt; while idle it is Send. The
  placeholder says so while the agent works ("Queue a message · ⌘↵ send
  now"). On the phone Enter stays a new line; Send queues, and each queued
  message has a **now** action (the long press on Send still attaches
  files).
- **The bar while working**: Stop (a square, secondary) then Send (the
  arrow, primary, rightmost).
- **A queued message is in the conversation** (Carl 2026-12-17, aw4
  i_1ma0bq0788hb7pfv8ka46z: they used to float in a strip pinned to the
  composer, and jumped into the log when sent): the person's own bubble,
  after the log's last item and above the composer, in the order sent;
  the agent's reply streaming meanwhile goes above them, so what waits
  stays last. Below its text a quiet word says what it waits for, and
  hovering or focusing it (always, on a touch screen) shows **now** and
  ×:
  - `queued`: the agent has it and has not given it to the model; once
    the model has it the mark becomes "sent during the turn";
  - `next turn`: the desk holds it and sends it when the turn ends;
  - `sending…`: on its way.
- **Delivering it moves no row**: the row is keyed by the message's id,
  and the item it becomes carries that id (`qid`: the gateway's steered
  echo has it in `_meta["dunacp/steered"].id`; a held message sent as the
  next prompt is drawn from chunks the desk marks `_meta["desk/queued"]`,
  one item per message, though the prompt is one). So React keeps the
  same node; only the mark goes. A held message with an image stays
  held while a later text one is steered past it, and that one lands
  above it: the log is in the order the model read them. dun's
  `_dun/queue` notes (docs/acp.md) are for prompts sent during a turn,
  which the desk never does (it steers or holds), so it does not read
  them. On reload, the gateway's log has the held messages as the one
  prompt they went as. Code: `SessionTile.tsx` (`qrows`),
  `session.ts` (`queuedItem`, `chunk`'s qid), `store.ts` (`prompt`);
  test `desk/src/tiles/queuedrow.test.tsx`.
- **How it is sent** (`desk/src/queue.ts`, `store.ts` `send`): during a
  turn, as `_session/steering` (`{sessionId, prompt, _meta:
  {"dun/steeringId": id}}`) when the agent takes it. **Detection: try it.**
  dun advertises it (`agentCapabilities._meta["dun/steering"]`), but an
  agent may take the method without advertising, and one that does not
  know it answers -32601, which a desk can only learn by asking. So the
  desk sends it, and on -32601 holds the message (and every later one to
  that agent, until its connection opens again) for the turn's end, with a
  toast saying so. The capability says only what follows: with
  `notifications` (dun) the message waits as `queued` until dun's
  `_dun/steering` says `delivered` (docs/acp.md, "Steering"); without, it
  goes into the log on the answer.
- **Held messages go as one prompt** when the turn ends: their texts
  joined by a blank line, then their attachments. They were written as one
  train of thought while the agent worked; one prompt each would spend a
  turn answering each, the next arriving mid-answer (dun likewise hands
  the model everything queued at once). A message sent while idle takes
  any held ones with it.
- **Images** cannot be steered (dun takes no images in steering): a
  message with an image is held for the turn's end, with a toast. Text
  attachments go as they do in a prompt.
- **Removing**: × on a `next turn` message drops it. On a `queued` one it
  sends `_session/unsteer` (dun takes back all of the session's queued
  messages; it has no way to take back one); the desk then sends the
  others into the turn again. Not offered when the agent does not say
  `unsteer`.
- **Send now and Stop**: the turn is stopped (`session/cancel`); dun takes
  back what it held (`withdrawn`), which the desk holds again, and
  everything held goes as the next prompt when the turn's end comes.
  While stopping, Send holds too.
- **The gateway** (`internal/acpgw/steer.go`) forwards `_session/steering`
  and `_session/unsteer` like any request of a session, and logs the
  message as `user_message_chunk`s marked `_meta["dunacp/steered"] =
  {part, id}` when the model has it: on dun's `delivered`, or, for an agent
  that says nothing more, on its answer. So every desk on the session and
  every replay shows it where it landed. dun's `_dun/steering` is not
  logged; `withdrawn` goes to the desks. One delivered as the next turn's
  input starts a turn no prompt did: the gateway follows it as a prompt's
  (`_dunacp/prompt_started`, then `_dunacp/prompt_done` on dun's `done`),
  so the desk shows the agent working and Stop works.
- **A delivered message never stays marked** (Carl 2026-12-17, dun-acp
  v0.26.0-rc.1: two messages the agent had answered still read "queued",
  the older last). The causes, each with a test:
  - a reload (`session/load` on a reconnect) rebuilt the log from the
    gateway's replay, delivered messages and all, but kept the queue as
    it was: each was then drawn twice under one React key, the queued row
    winning, in no set order. Now the queue keeps only what no item
    carries the id of (`queue.ts` `undelivered`, in `store.ts` `load` and
    in `SessionTile.tsx`, so a queued row is never drawn beside the item
    it became); `_dun/steering` (not logged) is heard while a load runs
    instead of kept for its replay (`queuedrow.test.tsx`);
  - dun said `delivered` before it answered the request: the gateway, not
    yet holding the message, dropped it. It now takes it from the request
    still waiting (`steer.go` `steerPending`);
  - one whose `delivered` never came is logged at its `done` (dun says
    done only of a message a turn took);
  - dun said nothing of one its engine took while idle (the turn had just
    ended: a turn of its own, not queued) or that answered the question
    the turn waits on: the bridge says `delivered` of both (docs/acp.md,
    "Steering").
- Other desks do not see a desk's held messages, and they last as long
  as the tab.
- **When it reaches the model**: with dun's next tool round, or at the
  turn's end as the next turn's input; no settle delay (docs/acp.md,
  "Steering", has the engine's code). JetBrains Air sends steering too and
  is answered the same way.
- Tests: `queue.test.ts` (routing, merging, a delivered message leaving
  the queue and landing marked); `internal/acpgw/steer_test.go`
  (delivered into the turn, for every desk and the replay and the file;
  starting a turn; unsteer; an agent that says nothing more; -32601);
  `internal/acp/steernotes_test.go`. Checked in headless Chrome against
  the fake agent's `slow N` (three personas: dun's notifications, quiet,
  no steering) at 1440x900 and on a phone, and against dun.

### A failed start

A send is saved (docs/product.md "A send is saved"): when the session's
engine does not start, the message waits in dund's queue, and the prompt
does not fail.

- dund says `engine{start_failed, reason}` (docs/sessions-and-dund.md "A
  start that fails"). The bridge fails no prompt for it (a `gave_up`
  still fails them: "keeps crashing") and sends `_dun/start_failed`
  `{sessionId, reason, person}`; once an engine starts it sends the same
  with `reason` "". A snapshot carries the last engine state, so a
  reload or a reconnect says it again, and a start in the gap clears it.
- The desk keeps it in the session's state (`startFailed`), not on an
  item. It draws one plain line, "The engine did not start: <reason>.
  Your message waits.": under the person's last message when `person`
  (their item waits first), else as one muted line at the end of the
  chat. The `reason` "" removes it. The turn stays open; when a later
  start delivers the message, the reply lands as any.
- The TUI says the same words in the conversation, not as a fatal error.

### Long sessions

Carl 2026-12-10: "when loading a session, it renders all of it instead
of tail up - it can take a while". A reattach replays the whole log
(thousands of notifications: a streamed message is many chunks), and the
desk applied and rendered each one: a state change, a copy of the items,
and a render of every item, per notification.

- **The replay is folded at once** (`store.ts` `load`, `session.ts`
  `applyNotes`): the notifications of a `session/load` are collected until
  its answer and applied in one state change, on a draft that copies the
  items and tool calls once. What was shown stays until then, so a
  reconnect does not empty the log meanwhile.
- **The tail renders first** (`logwin.ts`, `SessionTile.tsx`): the last
  60 items (about two screens), scrolled to the bottom. Above them an
  "N earlier" line, observed with an IntersectionObserver 400px ahead,
  renders 60 more as the person scrolls up, keeping what is on screen in
  place (the distance from the bottom is restored after the render).
  While the person is at the bottom of a live session and more than two
  pages are rendered, the top is let go — only when new items came, and
  never below what the tail needed to fill the log. Carl 2026-12-11:
  "MASSIVE flashing, hyper flash" on loading a session. A long run of
  tool calls folds to one line, so 60 items did not fill the log; the top
  in view rendered 60 more, the next render let go of them (more than two
  pages, at the bottom), the top was in view again: a render and a
  repaint every frame (60 commits a second, idle), the "N earlier" line
  cycling 194 → 134 → 74. Now a step up while at the bottom records the
  window as the tail the log needs (`logwin.ts` `grown`, `Win.tail`), and
  `nextFrom` lets go only on growth, down to that tail.
- **Scrollback loads and lets go both ways** (Carl 2026-12-28: "Why can't
  I scroll back -- dun seems to cap my back scrolling (it should
  dynamically load (and unload))"; `logwin.ts`, `SessionTile.tsx`,
  `store.ts` `letGoOlder`). The cap was the host's, not the desk's (see
  the reload bullet of Session logs as built): the desk paged back to the
  first entry the gateway had. Now:
  - Scrolled up past `MOST` rows (240), the rows at the bottom go
    (`trimmed`; `Win.to`, the window's end). A row is what the log draws:
    a run of tool calls folded to its line is one row, however many calls
    (Carl 2026-12-30: counted in items, a tool-heavy chat's window was a
    dozen rows, cut every few wheel ticks; the bar jumped and never
    reached an end). A "N later" line takes their
    place, observed 400px ahead, and renders 60 more as the person scrolls
    down; past `MOST` again the top goes. While the newest are let go the
    log is not at the bottom: new items wait below, the ↓ button counts
    them, and ↓ or sending renders the tail again first.
  - An older page that lands renders whole, then past `MOST` the bottom
    goes the same way.
  - A line pages in only from the way the person last scrolled (or, at the
    newest, the top while the tail fills the log): rows let go at one end
    cannot bring the other end's line into view and start a loop (the
    flashing of 2026-12-11). The desk's own `scrollTop` writes are not
    the person's.
  - Back at the newest, as items come, the older pages held more than a
    page above what is rendered are let go from the desk's items, whole
    pages, never past the last /clear's index (`letGoOlder`, by
    `Session.pages`: each page's item count and the seq below it).
    "earlier" asks the gateway for them again.
  - A page's tool calls come with its items (`loadOlder` merges its
    `tools`); before, an older page's calls drew without their call.
- **Rows are memoized** on their item: an item is a new object only when
  it changes, so a streamed chunk renders the last row, not the log.
  Markdown and code colouring run only for rendered rows (a code block is
  coloured in an effect, once it rests).
- **The gateway sends a window, not the whole log** (Carl 2026-12-15:
  "it takes so long for the acp replay to apply to final state… how would
  you speed this up?"; `internal/acpgw/window.go`). Every log entry
  carries a sequence number (persisted in the log's header, stable across
  rewrites). A `session/load` whose `_meta` asks for a window
  (`{"_dun/window": n}` — the desk asks for 400) answers with the newest
  window's entries, coalesced (consecutive text chunks of one kind become
  one), plus a `_dunacp/window` note with the seq range, then a snapshot:
  the state the whole log folds to (the last plan, the gateway's title,
  the loop's note, a review's mark, a prompt in progress), so the desk
  reaches the final state from the window and not the history. The desk
  pages older entries with `_dun/session_window {before, count}` when the
  client-side window reaches its top ("earlier"); the page's items are
  folded and put above what is shown, the view restored by the distance
  from the bottom taken at the click. A gateway without windows answers
  the whole replay as before (the `_meta` is ignored, no note comes), and
  the desk's "earlier" works as it did. The window covers the cold path
  too: a `session/load` for a session the gateway does not hold answers
  with the same window once the session is restored — rebuilt from the log,
  or reloaded by the agent, whose replay the windowed desk waits out — and
  a desk that queued while a restore was under way is answered with its
  own window request. An unwindowed cold load still streams the whole
  replay (the `_meta` ignored, no note), as before.
- Measured with the fake agent's `flood N` (N items: a streamed Markdown
  message in ten chunks, a command with output, a thought, an edit), 2000
  items (7,000 log entries, 1.4 MB), reload to the last item rendered with
  the field usable, headless Chrome at 1440x900, three reloads each:
  - 250 items: before 13.0, 12.9, 18.3 s; after 88, 80, 62 ms.
  - 2000 items: before, not done after 13 minutes (stopped); after 331,
    344, 321 ms, 61 rows rendered. Scrolling to the top renders 60 more
    a step, the view staying where it was, down to all 2000.
- Tests: `logwin.test.ts`, `queue.test.ts` (a folded replay equals one
  update at a time; an unchanged item keeps its identity),
  `tiles/scrollback.test.tsx` (a 600-entry session in the desk's tile,
  the phone and a phone shell's view: up to the first item, the bottom let
  go and back, the pages let go at the newest), `internal/acpgw`
  `earlier_test.go` (after a reload the log still has the turns dun's compaction folded).

### Agent messages as Markdown

Carl 2026-12-10: "we want markdown rendering for agent messages in the
chat (headings, lists, bold/italic, links, code)."

- `desk/src/markdown/`: `react-markdown` with `remark-gfm` (tables,
  strikethrough, task lists, autolinks) renders each agent message as it
  streams in. Your own messages stay plain text; a thought's text is
  Markdown in its box (Thinking, below). A reply that leaks a thinking
  step heading (`# Thinking: …`, `# Summary: …`) shows it as a plain
  italic line, not a heading, as the TUI does (`tools/think.ts`
  `demoteStepHeads`).
- **Nothing is injected**: react-markdown builds React elements, so raw
  HTML in a message shows as the text it is.
- **Links** (`links.ts`): http, https and mailto open in a new tab
  (`noopener noreferrer`); a link with no scheme, or `file://`, opens the
  file in an editor, relative to the session's directory, at a line given
  as `path:12`, `path:12:3` or `path#L12`; any other scheme
  (`javascript:`, `data:`, `//host`) is shown as plain text, not a link.
- **Images**: shown as below (Images); one from the web waits for the
  person's leave.
- **Code**: fenced blocks have their language, a Copy button and syntax
  colours from the editor's own parsers (`highlight.ts`:
  `@codemirror/language-data` finds the language by its fence name and
  loads it on first use; `@lezer/highlight`'s class names, coloured as the
  editor's theme). An unknown language stays plain; a block is coloured
  once it rests while a reply streams.
- **Forms**: ```` ```ask ````/```` ```quiz ```` fences and Generative
  Markdown's widgets are drawn as forms (below, Forms in Markdown).
- Tests: `markdown.test.tsx` (the elements, raw HTML, unsafe links, file
  links and lines). Checked in headless Chrome at 1440x900 and 390x844
  with a streamed reply (the fake agent's `echo`), and a file link opening
  the editor.

### Tool calls

Tool calls were a title, a status and their content flattened to text (an
edit read "a.go: 2 → 3 lines"). `desk/src/tools/` now keeps the content
whole (`session.ts` `ToolPart`: text, diff, terminal) and the agent's
`rawInput`:

- **The card**: the call's kind (read, edit, run, search, …), title and
  status; for a command, `$ command` from `rawInput.command`; the files it
  touched, each opening in an editor at its line.
- **Edits** as diffs (`diff.ts`: a line LCS with the common ends trimmed,
  replaced by "all removed, all added" past 4M cells): line numbers both
  sides, colours, three lines of context and "N unchanged lines" between
  hunks, `+added −removed`; a new file shown whole. The path opens the
  file at the first change.
- **Output** folds past 12 lines ("Show all N lines"), a diff past 40 rows.
  Shown all, either is a box of at most 40vh that scrolls (No bounce,
  below). On the phone neither scrolls inside the page.
- **Permission questions** show what is asked the same way: the edit's
  diff or the command, so an edit is approved having seen it.
- An agent's terminal (`terminal/*`) shows its output live in the card
  (Terminals as built, below).
- **The tool window** (Carl 2026-12-17: "we should be able to open a
  toolcall in a window"; `tools/ToolWin.tsx`, `store.openTool`): ↗ on a
  call's line or card, quiet until pointed at, opens the call in a window
  of its own (on the phone, full screen). It shows the tool's name and
  title, status, start and time; its whole input and output, any diff
  unfolded; and the ACP updates that made it, folded under "ACP updates
  (N)" (the last 30, `ToolCall.raw`): a row each, its number, "started"
  (tool_call) or "update", and what it set (status, title, kind, content
  by type with its size, locations, input and output sizes;
  `tools/acprows.ts`); a row opens its JSON (Carl 2026-12-28: "need better
  row renderers").
  - **Input** (Carl 2026-12-17: "see all of the arguments formatted";
    `tools/argfmt.ts`): a command is split as the shell splits it, each
    word as written (its quotes kept): the program and the bare words that
    name what it does on the first line (`dunctl ask`), then each argument
    on its own line, a flag with its value (`--option "samapi, tileapi
    and chromeapi"`), joined with ` \` so it reads as the same command;
    then its `cwd` and `timeout` when the input has them. A command that
    is more than one program (a pipe, a list, a redirect, a substitution,
    a second line) is shown as written. Any other tool's arguments are
    pretty JSON, long strings wrapped, never cut.
  - **Output**: whole, monospace, wrapped, no fold and no inner scroll.
    stdout and stderr apart when the agent's `rawOutput` keeps them apart
    (`stdout`, `stderr`); dun's bash output is one stream, its last line
    `[exit: …]` read off and shown under the output as `exit N`, as is a
    `rawOutput` exit code.
  - Copy beside Input and beside Output (the command as written, the
    output's text).
  - **End call** (Carl 2026-12-17: "I want to be able to kill it"): a
    running call, when the agent offers `_dun/tool/end` (initialize's
    `agentCapabilities._meta["dun/toolEnd"]`; docs/acp.md), has a
    reason field (optional) and End call on its right. It ends that call
    alone: the model gets an error result, "The user ended this call:
    <reason>", and the turn goes on; the agent sends the call's
    `tool_call_update` as failed with that text, which is how the window
    shows it. Not offered: no End call (Stop turn ends the turn). A call
    that has already ended has none; a refusal is a toast.
  - A call with a live ask has the ask's card, answerable there (this
    desk's copy, else the gateway's from Waiting on you). A running
    `ask_user`, or a bash call that is a lone `dunctl ask` (a reload's log
    names it bash), with none says which state it is in, with its move
    (Carl 2026-12-18, the ask_user "Asking approval to merge proto#2283"
    shown running with no question):
    - dun may still wait on it: "This question is not open on the desk."
      and **Ask again** on its right (`_dun/ask/again`, docs/acp.md: the
      engine's open question raised again, same ask id); End call below.
      Refused, the line says why ("dun is not asking this call's question
      now: End call ends it");
    - the agent's process stopped: "The agent's process stopped: opening
      its session starts it again, and the question comes back.";
    - an agent that is not dun (no `dun/toolEnd`, no `dun/askAgain`):
      "This agent asks in its own interface: the desk cannot answer it."
      and Stop turn;
    - an older dun with End call and no Ask again: "dun is not asking
      this question now." (End call ends it).
  - A call the bridge ended because its turn ended without it
    (`_meta.dun.ended: "turn"`, docs/acp.md "Calls left running") reads
    "✕ turn ended", its text saying the agent reads it as failed at its
    next turn.
  - The header ends with a quiet link back to whoever made the call: the
    session's name (its window opened or brought up), or "sub-agent N"
    for a sub-agent's job (`MakerLink`, `store.openMaker`); a job's
    window has it too.
- Tests: `diff.test.ts`, `toolcard.test.ts`, `toolwin.test.tsx`; the fake agent's `tools`
  prompt (a command with 30 lines of output, an edit) checked in headless
  Chrome at both sizes, including the cards' height (a flex log had
  squashed them to a line).

### Tool call groups

Carl 2026-12-11: "dun cli has strategies for packaging lots of items, so
does IDEA's ACP — with tool calls being single line, expandable, with a
growing list: '32 tool calls, current: bash …'." A session where the
agent made forty calls was forty cards, and the answer scrolled out of
view. `desk/src/tools/`: `groups.ts` (what a run is, its summary),
`ToolRun.tsx` (drawing one), `fold.ts` (what is open), `ToolsMenu.tsx`.

- **A run** is consecutive tool calls with nothing but the agent's
  thoughts between them: from a call, every call and thought after it
  up to an agent message, the person's message, a note, a form, or the
  last /clear (a run never crosses it). Thoughts between and after calls
  are rows of the run (a thought's line, Thinking below); a thought
  before the run's first call stays a thought of its own.
- **Its line** (Carl 2026-12-11: "it also doesn't need to be two lines,
  and the count can be smaller, doesn't need a big bar, or even a
  container box"): one line, no border, no background, no bar of kinds.
  ▸, "24 tool calls" small and muted, "·", then what the run is doing:
  while it is the log's last block and the agent works, the call running
  now ("RUN Run the tests $ go test ./pkg/2/... — ok pkg/2/sub3", its
  output's last line after the dash) or, when a thought is the run's last
  row, that thought's title in italics; after, the breakdown ("7 runs · 6
  edits · 6 searches · 4 reads · 1 other"), or the last call when there
  is one kind. Then "2 images" (a click opens the viewer on the run's
  images, `images/`), "✕ 1 failed" in red, a spinner while live, and the
  time from the first call's start to the last one's end ("✕ 1 failed"
  is a button: failed calls, from the line, below). The whole
  summary is the line's tooltip. It is 26px high, as a thought's line.
- **Open**, a line per call and thought, in a box of at most 40vh that
  scrolls in place and follows its bottom while the run grows (No
  bounce, below). A call's line: ▸, kind, title, a command after it in
  mono when it differs; an edit's +added −removed; "N images" (the viewer
  on that call's); its time; ✓, "failed" or a spinner. A click opens the
  call's full card in its place (the diff, the output, the terminal, the
  image grid); the card's head, with ▾, folds it back.
- **A lone call** (one call, no thought) is drawn as that call's line (as
  IntelliJ does), with the same chips and, while it runs, its output's
  last line on the line. There is no peek under it: lines under it that
  go when it ends were the bounce.
- **Always shown, the run shut**: a failed call's line, in red, with the
  first two lines of its output; the call a permission question is about
  (`session/request_permission`'s `toolCall.toolCallId`), open as its card,
  marked "waiting for you", above the question itself; and, while the
  run's turn runs (it is held, No bounce), the run's latest thought, open,
  so thinking is read as it streams.
- **Failed calls, from the line** (Carl 2026-12-11: "I want to be able
  to click the failed, have the box open, scroll to the failed and open
  that one. It should open the last failed command, and if there's more,
  have a way to navigate to the previous or next"). A call failed when
  its status is failed or its command exited non-zero (`session.ts`
  keeps `exit` from the agent's `rawOutput`: `exitCode`, `exit_code`,
  `exitStatus.exitCode`, `returncode`; `groups.ts` `isFailed`). The
  line's "✕ 2 failed" is a button, shown while the run shows, during the
  turn and after it. A click (or Enter on it) opens the run, opens the
  last failed call as its card, outlined and briefly flashed (no flash
  with reduced motion), and scrolls the run's box so the call is in it
  (its top at the box's top when it was not wholly in view); the log
  scrolls only to bring the run into view, as scrollIntoView's
  "nearest" would, on the log alone. With more than one, the marker
  reads "✕ failed 2 of 3" and ‹ › ("Previous failed call", "Next failed
  call") step through them; in the run, `[` `]` and Alt+↑ ↓ do too (with
  none shown yet, either goes to the last), Esc ends the walk. Keyboard
  mode has every key while it is on, so its `[` `]` (tabs) never reach
  the run; outside it nothing else uses them, nor Alt+↑ ↓ outside a text
  box. Decisions: **a step folds the card it leaves**, unless the person
  had it open before: the box stays a list of lines with one card in it,
  so where the walk is reads at a glance and a 40vh box is not a stack
  of outputs; **it stops at the ends** (‹ or › disabled), as "1 of 3"
  says where it is, and a wrap would jump the box from one end to the
  other; a step that reaches an end gives the focus to the marker, so
  the keys stay in the run. **Nothing moves**: while a walk lasts the box
  does not follow its bottom (`useFollow` leaves a box with
  `data-nofollow`), never gets shorter (a folded card does not shrink
  it), and the run is never shorter than it was shut (its failed rows,
  with a card open among them, can be taller than the box). A call
  alone shows the same "✕ failed" / "✕ exit 2" on its line; a command
  that exited non-zero shows its output's last two lines under it (a
  status failed, its first two).
- **What is open** (`fold.ts`) is kept per session in memory, outside the
  rows: a run by its first call's id, a call by its id, a thought by its
  place. It lasts through re-renders, the log's paging (Long sessions) and
  new turns, until the page is reloaded. **Expand all** opens every run
  and call (as cards) and **Collapse all** shuts them; one opened or shut
  after that keeps its own state. Both are in the message bar's tool calls
  menu (the ≡ icon) and on Ctrl+Shift+E (⌘⇧E), which turns between them.
- **The setting** in the same menu: Tool calls **Grouped** (the default)
  or **Always expanded** (every call its card, as before), kept in
  localStorage (`dun-acp.tools.view`).
- **Times**: the gateway's log carries no times, so a call is timed only
  when this desk saw it live (`session.ts`: `applyNotes`'s `now`, set by
  `store.ts` for a live notification, gives a call `started` when first
  seen and `ended` when it first finishes). A run replayed after a reload
  shows no time.
- **Incremental**: `groupLog` takes the last step's blocks and the items;
  items are only added at the end (a changed item is replaced by one of
  the same kind), so only the log's last run is walked again; another log
  (a reload: a new first item, or a shorter log) or a new /clear is
  walked whole. The tile keeps it in a ref and works it out when the
  items change. With the log's window (Long sessions) a run that begins
  above the window is drawn whole (`blockAt`). A run's row is memoized on
  its calls and thoughts, so a streamed chunk elsewhere does not draw it.
- **The phone**: the same; each line is its text's height plus 3px a side
  (no 44px floor: the line's button spans its width), the failure marker
  44px wide.
- Tests: `groups.test.tsx` (boundaries, thoughts in a run, prose and
  notes ending one, a lone call, the /clear, the window's block, random
  streams grown a step at a time equal to a whole walk, a session's live
  updates, the summary and breakdown, times live and replayed, the peek;
  drawing: shut, live with current and peek, failed rows shown, the call
  waiting on permission open, Expand/Collapse all per session, a lone
  edit's counts and an images chip; the setting in localStorage). The fake
  agent's `toolrun N [MS]` (`faketoolrun_test.go`: N calls of four kinds,
  one failing, a thought half way, two images, an edit asking permission
  and waiting) checked in headless Chrome at 1440x900 and 390x844: the
  line and its growing count and current while it runs, the peek, the
  failed row while shut, the images chip and its viewer, the waiting call
  open, the time when done, opening the run and a call's card and folding
  it, the state kept across a new turn, Ctrl+Shift+E both ways, the
  menu's Expand all, Collapse all and setting (kept across a reload), the
  phone's full-width lines. The failure marker: `failnav.test.tsx` (failed
  statuses and non-zero exits counted, not exit 0 nor a running call;
  `rawOutput`'s exit kept; the marker kept after the turn; a click opens
  the run at the last failed call, its card outlined; ‹ › in order,
  folding the card left, not one the person opened, stopping at the
  ends; `[` `]` Alt+↑ ↓ Esc; one failure has no steps; a lone call's
  marker; the box's and the log's scroll). The fake agent's `thinkrun N
  [MS] [W] [F]` fails every F-th call (a run's command exits 1, status
  completed; a read or search fails), checked in headless Chrome at
  1280x720 with `thinkrun 21 150 0 7` (3 failures): the marker during
  the turn, clicked live, the focused call kept in the box as rows came
  and 0 shrinks of the log; after the turn "✕ 3 failed" on the 26px
  line; a click opens the 288px (40vh) box with the last failed call's
  card in its view; ‹ ‹ › walk them in order, the left card folded; the
  keys; the message above the run moved 0px over the open, the steps
  and the keys (the log at its bottom), and never down when pinned; on
  the phone the marker is 44px wide, the line's height.

### Thinking

Carl 2026-12-11: thinking "doesn't need to be two lines"; "Long thinking
needs to be boxed as well"; "We used to have a convention of influencing
thinking with # Show To User. And that would end up being the summary
line"; "we don't want to prefix it, it can just be '# I should check the
logs'". `desk/src/tools/Think.tsx` (drawing), `think.ts` (the title).

- **One line**: ▸, the thought's title in muted italics, then how long
  and how much: live "Reading updates.go · 4s · 120 words" (the time
  ticks), finished "Checked the release flow · thought for 8s · 312
  words". A replayed thought (the gateway's log has no times) gives its
  words only. `session.ts` times a thought seen live from its first chunk
  to its last.
- **The title, as the TUI reads it** (`internal/tui/thinking.go`
  `thinkTitle`, `boldTitle`, `headingValue`, `thinkHeadline`, ported rule
  for rule): a line that is only a bold span (`**what**`, `__what__`, a
  colon allowed) or a plain Markdown heading (`# what`, levels 1 to 3,
  outside a code fence); the older `# Thinking: what` (the title is what
  follows the prefix) and `# Summary: what`, any case, any number of #s.
  Live, the latest title, swapped in place as it streams; finished, the
  last Summary, else the latest title, else the first line. A line still
  arriving counts as it stands; a bold span counts once it is closed.
  The cases are `desk/src/tools/thinktitle.json`; `think.test.ts` also
  runs the TUI's `internal/tui/testdata/thinktitle.json` when that file
  is there, so the two cannot drift.
- **Its text**, open: Markdown (titles as small headings) in a box of at
  most 40vh that scrolls in place and follows its bottom while it
  streams, unless the person scrolled up in it; a fade at an edge with
  more beyond it; a thin rule at its left, no background. Short text is
  its own height.
- **Open while its turn runs, then its line**: a thought of the turn
  running now shows its text (boxed, so a long one never pushes the log
  down more than 40vh); after the turn it folds to its line once it is
  out of view (No bounce). The person's own open or shut, and Expand all
  / Collapse all, win (`fold.ts` `said`).
- **Keys**: the line is a button with `aria-expanded`; Enter or Space
  opens and folds it.

### No bounce

Carl 2026-12-11: "like the TUI, the web UI should strive to not have
bounce - I see with toolcalls/thinking, we remove the last causing the
box to jump up". The TUI's rule (`docs/ui-decisions.md`): while a turn
streams, what is on screen only grows. `desk/src/tools/hold.ts`.

- **What bounced**: a run's live area came and went under its line (the
  "current:" line and its three-line peek went between calls and at the
  end; "thinking…" took their place and went); a lone call's peek went
  when it finished; and a thought after a lone call was drawn whole, then
  folded into the run, a line, when the next call came. Pinned to the
  bottom, each was the log shrinking: everything moved down by it, then
  up again as the next line came. Measured over the fake agent's
  `thinkrun 20 150 2500` at 1280x720: 19 shrinks of the log, up to 83px
  each; an earlier message moved down 7 times, up to 83px; the long
  thought was 4999px of italic text, the open run 776px.
- **A block of the turn is held** (`useHold`): a thought or a run in the
  turn running now (after the person's last message) never gets shorter;
  its min-height is the tallest it has been, set on the element (no
  render, so a measure cannot loop). Its line is one line live and
  finished, so a call ending, the next starting, a thought folding into
  its run change no height.
- **After the turn, let go out of view**: a held block lets go (a thought
  folds to its line, a run drops its thought) only once it is out of the
  log's view (an IntersectionObserver), so nothing the person is looking
  at moves; above the view, the browser's scroll anchoring keeps what is
  in view still (by hand where there is none: the scroll less what it
  gave up).
- **The person's toggle is theirs**: opening or shutting a run or thought
  takes its own height at once, held from there.
- **Long content scrolls in place** (`useFollow`, CSS `.sbox`): an open
  run's rows, a thought's text, a call's output and diff are boxes of at
  most 40vh (2/5 of the screen) that scroll; one follows its bottom while
  it grows unless the person scrolled up in it.
- Tests: `hold.test.ts` (held never shorter while its turn runs; let go
  only out of view; held again at a new turn; not held from a replay; a
  toggle's own height; the scroll given back; the turn's start; thought
  times and their line), `think.test.ts`, `groups.test.tsx` (one line,
  no bar, no second line; the thought on the line and open under it while
  its turn runs, gone after). The fake agent's `thinkrun N [MS] [W]`
  (`faketoolrun_test.go`: a titled thought W words long, N calls with a
  long output every fifth, a titled thought every fourth call, a
  Summary) in headless Chrome at 1280x720, sampling every frame, DOM
  change and scroll: during `thinkrun 20 150 2500`, 0 shrinks of the log
  and an earlier message never moved down (it moves up only as far as
  the log grew, pinned); after the turn the answer in view moved 0px over
  2 s; the run's line 26px, no border or background; the 3871-word
  thought's box 288px (40vh), scrolling; the open run 288px of 698px;
  Enter folds a thought; scrolled away and back, the turn's thoughts
  are their lines.

### The plan

Carl 2026-12-11: "this pesky, large plan box that is not really relevant:
Plan → Current ask: talk to me ... I keep chatting and it remains the
same, and it's large, floats high, and is not possible to get rid of".

- **Why it said "Current ask"**: its one entry was the fold's ask node
  (`internal/harness/fold.go`, `proto.AskTag`), bookkeeping that holds the
  person's current ask and is rewritten only when the fold runs, so it
  went stale while the chat moved on. The open-work counts already skip
  it (`proto.IsAskNode`); the ACP plan did not. Now `planEntries`
  (`internal/acp/convert.go`) leaves it out, and `/plan`'s text and
  counts with it: a plan of only that node is sent as `entries: []`,
  which clears the editor's plan (the desk's `case "plan"` takes the
  list as it is). The TUI shows no plan box; its `/plan` screen is the
  graph itself, ask ledger and all, opened on purpose, and its open-step
  count already skipped the node (`exitask.go`).
- **One quiet line** (`desk/src/tools/PlanLine.tsx`, `plan.ts`): where
  the box was, after the transcript, a line like a run of tool calls,
  no border: `▸ Plan 2/5 · → <the step in progress>` (else the first
  open step; `✓ all done` when none). Shut by default; a click or Enter
  opens every step in a box of at most 40vh that scrolls (`.sbox`).
- **Gone when done or hidden**: not drawn with no entries, nor once
  every entry is completed and the turn is over (while it runs, "5/5 ✓
  all done" stays). The × ("Hide the plan") hides it until its steps
  change: keyed by the steps' text, so a step done does not bring it
  back, a step added, removed or reworded does. In memory per session,
  like the tool folds.
- **No bounce**: the line is held like a run (`useHold`): cleared or cut
  while the turn runs, its block keeps its height (empty); after the
  turn an open list lets go only out of view, but a block with nothing
  left to show (cleared, every step done) goes at the turn's end: held
  in view, it would be a blank gap that stays. The person's open, shut
  and × are theirs, at once.
- Tests: `TestPlanEntries_SkipsAskNode`, `TestPlanSent_AskNodeClears`
  (`internal/acp/convert_test.go`: the wire form is `"entries":[]`);
  `desk/src/tools/plan.test.tsx` (the count and the step named, the key,
  open and shut, × until the steps change, gone when all done after the
  turn and when cleared, held while the turn runs).

### A plan's owner, from the desk

(aw4 i_1ma0rwrba00jpkcfb2j31h; docs/sessions.md "Spawned plan owners".)
The desk starts a session that owns a plan the way it runs any of dun's
commands: `/plan spawn <plan.md> [--folder DIR] [--model M] [--sandbox S]`
typed in a session's composer, the slash menu offering it from the
engine's published commands (`spawn` among `/plan`'s choices). Nothing is
built in the desk for it: the prompt goes to the engine as control
`slash` (`internal/acp/turns.go`), which routes it as the TUI's would.

- The originator is **you**: a line typed in a client is the person's,
  never the model's (the model spawns with `dunctl plan spawn`, and then
  the originator is its session).
- The answer is the command's reply line (the owner's name, folder,
  sandbox and turn bound); the new session joins the side bar as any new
  session on that host does, from the host's session list.
- What an owner has for the person (done, a step blocked on you, a run
  stopped short) is a `plan` notification in the owner's own session:
  nothing is sent to another session, and nothing opens. A session's
  owner words for another session arrive there as a `[scheduled … from
  session …]` message.
- The sandbox is the session's or stricter: a looser
  `--sandbox` is refused here too; widening a session stays the gateway's
  confirmed change ("Sandboxes (as built)").
- Its plan and its asks show in the desk's Plans and Asks (below).

### A sub-agent's chat

(Carl 2026-12-17: every sub-agent is a full, chattable session;
docs/sessions.md "Sub-agents are sessions".) `store.openAgent(host, id,
how)` opens whoever works something by its address (`address.ts
parseAddress`, proto.ParseAddress's mirror, `[<kind>:]<id>[#<step>][@<host>]`):
an owner session's dund id opens
its session; a sub-agent's own session id, `<dund id>.<n>`, opens that
session as its own tab (Carl 2026-12-28: never its parent's), by its own
row on its host's list (its agent and folder), else on its parent's agent
and folder; `how` is the caller's (a tab on the phone). A second click
brings the same tab up. Neither on the desk: a toast says which and why.
`<dund id>#<n>` is step n of that session's plan: it opens that session.

Who works a step is `plans.ts stepWorker`, the one rule every surface
(the side bar's trees, the Plans window's step rows) reads: the step's
`owner: child <id>` (an older engine's `child N` is `<session>.<N>`,
`agentId`); the tracked `worker` when it is another session; the newest
legacy sub-agent row of the session whose title is the step's; else the
plan's own session. A step's spawned child (6d) is
`owner: child <its session id>`; the plan entry's `_meta.dun.session`
names it (6f), and the desk opens it as any session (`composer.ts
planAgent`).

Since 6f a child is a row plus attach: a spawned session, its row under
its spawner by `spawned_by`, opened and attached as any session. The
child view (`_dun/agent` view/leave/tell, `agents/ChildTile.tsx`,
`store.openChild`) is deleted, with the gateway's agent-view routing and
internal/acp childview.go. A saved agent window from before reopens as
the session window `<owner>.<N>` (`hosts.ts migrateWins`). dund opens a
legacy `S.n` session (an older engine's in-process child) read-only:
session/load replays its transcript; a prompt is refused
(docs/sessions.md "Sub-agents are sessions").

### Plans and asks in the desk

(aw4 i_1ma0rwrba00jpkcfb2j31h, i_1ma0ssd3ea1nmnc05gctdc; docs/sessions.md
"Asks on plan steps".) The gateway serves dund's plans per host, with its
own beside them (its ACP agents' plans and delegated steps' owners:
"System tools: the built-in dun MCP server, plan owners in the gateway"), and the desk merges them
across hosts as it does sessions.

- **One ask** (docs/decisions.md "One ask"): every ask is one object of
  three kinds, `choose` (options, or images), `approve` (a document, an
  agent's request to allow, or a proposal: artifacts for a use), `clarify`
  (readings and routes, or the person's words). It is the session's that asked and shows as
  a card in that session's chat (`plans/AskCard.tsx`), in Waiting on you and on
  the phone, one card component with the kind's content; answered on any
  of them, it is gone from all. The old kind words (`answer`, `text`)
  read as `choose` and a plain `clarify`.
- **Live asks** (`internal/acpgw/liveasks.go`): an agent's request held
  open on a session now, a `session/request_permission` (a tool, dun's
  file access, a loop's gate: `approve`) or an `elicitation/create` form
  (dun's questions: `clarify`), is listed beside the kept asks, its id
  `live:<agent>:<request id>`, its row's `live` the request (`{method,
  params}`). It is answered by the same route with the request's
  `result` (or `approve`/`reject`, which pick its allow or reject
  option, or decline a form): the gateway answers the agent as a desk
  would (`fromDesk`), and withdraws it from every desk that has it
  (`$/cancel_request`). It lives as long as the request: the agent waits
  on it in its turn, so it is not kept across a restart.
- **A live ask is never lost under a waiting turn** (Carl 2026-12-17: an
  `ask_user` row ran on, and Waiting on you said 0). Two paths dropped
  the request while dun's engine, in dund, still waited on it. A desk's
  error (one that does not hold the session) was the request's answer
  once no other desk had it; dun's bridge then parked the question as
  text, and no ask was left. Now a live ask waits on any error
  (`fromDesk`): it stays in the Asks, answered there or by the next desk
  that loads the session; the desk does not answer a question for a
  session it does not hold. And a task owner with a question open counted
  as idle (`OwnersNow`): the yield stopped its process, the request went
  with it, and the session slept. An open live ask is busy now
  (`asksOpen`). The tool window (Tool calls, below) says so plainly when
  a running call has no question open.
- **A desk's first load of a session brings its open question**
  (2026-12-18). Loaded through the gateway for the first time (an ask
  step's owner, opened from the queue), dun's bridge raises the session's
  open ask while it attaches, before the load's answer and so before the
  gateway holds the session: the request reached no desk until another
  load's reattach, which then sent it again to a desk that had it. On the
  load's answer the gateway now asks every open request of that session
  (`ask`, once per desk), so the desk has it once.
- **Routes** (`internal/acpgw/plans.go`, each also at `/h/<host>/…`):
  `GET /plans` (open plans and the asks, kept and live, sessions named as
  the desk opens them; `dund: false` when dund is not running; each plan's `tracked`
  rows, below; `finished`, the plans every step of which is closed, apart;
  503 "dund did not answer within 5s" when dund's `plan_list` is late, never
  a listing without dund's part: the desk keeps its last lists and says
  "<host> is slow to answer; showing what it last said"; a closed ask
  without its `docText`, `trimmed` set: the closed asks were 4 of a busy
  host's 4.4 MB), `GET /plans/ask?id=` (one ask as `/plans` lists it, open
  or closed, with its document; 404 none: a window that opens an ask
  shows what the lists have at once and reads it here, never waiting on a
  whole listing), `POST
  /plans/answer {id, choice | pick | approve | reject | ask | result,
  note, doc_hash}` (404 when the ask is gone; `reject` on any kind, `note` its
  optional reason; `ask` a clarify route, whom to ask; `result` a live
  ask's; `doc_hash` an approval of a document: `sha256:<hex>` of the text
  the desk showed, refused "the text changed since you read it" when it
  is not the ask's text now; none is refused only on an ask that makes
  acts), `GET /plans/image?ask=&n=` (image
  n, only from the ask's roots: the session's workspace and its plan
  dir). There is no `/plans/fork` (since 2026-12-17: discussing an ask is
  its session's chat).
- **Tracked rows.** Each plan row has `tracked`, its tracked steps
  (docs/plan-format.md "Tracked steps"), in the plan's order, nested
  across all the plans the response has (`plansvc.NestTracked`):

  ```
  {"step": "2", "title": "Hero copy", "status": "todo|doing|done|blocked|dropped",
   "move": "you|someone|checking|scheduled|agent",          (none once closed)
   "worker": "<a plan row's session>",                       (the owner, else the plan's own)
   "workerSession": {"agent", "sessionId", "name", "cwd"},  (worker as the desk opens it)
   "child": "child 2",                                       (the engine child in worker that works it)
   "parent": "<session>#<step>"}                             (the tracked step above it; none: the top)
  ```

  The desk's `Plan.tracked` (desk/src/plans/plans.ts `TrackedStep`) reads
  them, and the side bar hangs them under each session (below).
- **Tracked work under a session** (Carl 2026-12-17; desk/src/nav/tree.ts,
  TreeRows.tsx). A session row with tracked work has a quiet count at its
  right, everything inside, nested items too; a click opens or shuts its
  tree. Every tree starts shut, and nothing opens one. The tree holds the
  tracked steps of the plans the session owns: by its id, the agent id
  behind a rebuilt log, or a plan whose owner it is. They nest by `parent`,
  across plans, so a delegated owner's top steps hang under the step
  delegated to it, and a sub-agent's sub-plan under the step it works.
  Then come the sub-agents that work no tracked step, each with its own
  plan's top steps. A step's icon is the sessions' legend: ✓ done, the
  part ring doing, ! your move, a clock scheduled, a ring the rest. The
  word at its right is whose move it is, when it is not the agent's. A
  click opens the chat of whoever works the item (`store.openAgent`, by
  `stepWorker`: `<parent>.<n>` for a sub-agent, also once it ended, else
  the owner's id), as its own tab. A step nobody works
  opens its place in the plan: the Plans window's `{host, session, step}`,
  scrolled to that step and marked. A step whose move is the person's
  (! and "you") opens its ask instead, by the plan view's rule
  (`plans.ts stepAskOf`, below; Carl 2026-12-30), else its place, which
  says why no ask shows; the host's asks are read again. Its word names
  the session its ask waits on (owner first), not "you". Siblings whose
  three words match (two "Proposal: Push branch" steps) show their whole
  titles, and the step's id ("· step 4") when those match too
  (`tree.ts distinctTitles`).
- **A row's "needs you" words open what needs the person** (Carl
  2026-12-30: "needs you · Step 4 of 6 · Proposal…" did nothing). With
  an act (Review, Answer), its ask; with none, the step that needs the
  person (the ask layer's step need, else the plan's first step marked
  "you"), opened as a tree's step is; Open is its act. The rest of the
  row opens its chat. A pinned row that needs the person is drawn twice
  by design (docs/product.md principle 12: in Needs you and in Pinned,
  under Pinned's heading, its tree there only).
- **The Plans window finds a plan in three lists** (Carl 2026-12-28: a
  plan item "often" opened "This plan is done, or its host has not said
  yet"). The side bar's ask trees (`nav/asktree.ts`) take a plan from the
  host's model, which carries finished plans and is read before
  `GET /plans`; the window read only `/plans`' open plans. It now reads
  `/plans`' open plans, then its `finished`, then the model's plan record
  (`model/asks.ts planInModel`). A session not started (asleep, or an
  owner queued for a slot) is listed as any other: its plan opens with
  its steps, and a worked step opens the session, which starts it
  (`openPlanSession`). A finished plan's head says "This plan is done:
  <goal>" above its steps. In none: "<host> no longer lists this plan."
  once its plans were read, "<host> has not answered." when it is
  unreachable or its read ended with no list, "Reading <host>'s plans…"
  while the first read runs.
- **An ask's tree under its row** (docs/notes/desk-asks.md phase c;
  desk/src/nav/asktree.ts). With the side bar grouped by what was asked
  (`dun-acp.navGroupByAsk`), a row that is an ask has the ask's tree from
  the host's model in today's tree's place, read from its chat record's
  AskView (model/asks.ts asksFromModels), derived from nothing else. Under
  a node, its plan's steps, each with its own signal (the same icons, the
  move word, a running step's time against its box at the right: "12m of
  20m", "over 20m" in the waiting colour, from the step's `started`
  and `box_at`); a step run in another folder has that folder's name
  before its title (unless its own stream's row under it names the
  folder: then the title has the room), and its owner's own steps under it; then the chats it
  started that no step names: a stream, named by its folder ("fix-login
  Trim the password"), its signal its own ask's state, else its record's
  light; a sub-agent likewise. Each nests the same way, at any depth. A
  step's label also says how a closed step ended ("Withdrawn by its
  discussion: drop this") and what it wrote ("wrote friday-summary.md").
  The ask's tree starts shown under its row, its deeper levels shut; only
  the person folds or opens one, a state change (done among them) leaves
  it as it is, and a done ask keeps it. It is drawn once: a row repeated in
  Needs you has none there. An ask whose tree is empty (an old host, no
  plan, nothing started) has today's tree; so does one whose tree throws,
  computed (askSafe) or drawn (AskLayer: today's count and rows both, for
  the page's life). Off, today's tree, unchanged.
- **A tree folds its finished items** (Carl 2026-12-28; docs/product.md
  principle 12; desk/src/nav/tree.ts `splitTree`, TreeRows.tsx
  `TreeList`). The rule is the same for an ask's tree and today's, at
  each level. An item shows when it is live: its icon says it waits on
  the person (a step on the person's move, a chat that needs them) or
  works (a step doing, a chat working or planning), or an item under it
  is live. Live items keep the tree's order. The rest (done, dropped,
  todo, blocked on another, an idle or stopped chat) go in one line at
  the level's end, **N more** ("2 more"), N the items at that level, a
  chevron before it; with done ones among them it counts them ("102
  more, 98 done": a step closed done, a sub-agent in state done); all of
  them done, the count alone ("1 done"). It
  starts shut. A click opens it: its items show
  under it, at the same depth, last update first (`TreeItem.at`: the
  chat's record's last update, a step's runner's, else the step's
  start; with none, later in the plan first, after those with a time).
  Each line's open or shut is the desk's, by its tree's key
  (`more:<key>`), for the page's life, as the tree's own (TreeRows.tsx
  `folds`): not config, not kept across a reload. A tree with nothing
  live is that one line. A nested level (a step's owner's steps, a
  sub-agent's chats) has its own line under its item, not one rolled up
  into the top's: a finished item stays under its parent, and an
  unopened level draws nothing. The row's count still counts every
  item. Not the section's **Recent (N)** (below), which opens a
  searchable window of rows; this one opens in place.
- **A tree has nodes and asks; a sub-agent only folded under its node**
  (Carl 2026-12-30; docs/product.md "The person works with plan nodes,
  asks, proposals and watches"; docs/graphs/plan-card.yaml increment 4).
  A step's worker is not a row: the step's row keeps its own signal, its
  tip says it "opens the chat of whoever works it", and its click opens
  the worker's chat; the worker's own steps stay under the step. A
  sub-agent or stream that works no step of the tree has no row
  (desk/src/nav/tree.ts `sessionTree`, asktree.ts `askTree`); its asks
  show in Needs you and in its parent's chat.
- **A sub-agent's state** (Carl 2026-12-30; since plan-card increment 4
  no tree draws a sub-agent row: the plan card's node says its worker's
  state in these words, plans/plancard.ts; desk/src/nav/tree.ts
  `AgentState`, asktree.ts `chatState`). A chat row in a tree shows one
  state, its word at the row's right in the span a step's move word uses,
  its icon by it. First that holds:
  - **waiting on you**: its own ask needs the person, its light's run is
    asking, or its outcome is blocked-you. Amber !.
  - **working**: its light's run is working (no light: its row is busy),
    or its own ask works or plans. Amber arc.
  - **waiting on <session>**: its own ask's turn is over and its waits
    name a session; the deepest one, by its folder when it has its own,
    else its title. Part-drawn ring.
  - **dropped**: its step in its parent's plan was dropped. The tip says
    why: the step's reason.
  - **done**: its light's outcome is done, or its step closed done, or its
    own ask is done. Green check. dund sets the outcome done on a child
    whose work is over: its step or discussion ended it, or it sent its
    report to its spawner and its engine stopped (`SessionSummary.Done`,
    `ModelSession.Done`, hostmodel `lightOf`; dund's run "done" in
    `dunctl q`). A child whose engine runs again is not done.
  - **dropped**: it was closed, or its parent finished before it did. The
    tip says which. A ring with a dash.
  - **stopped**: its run is stopped or its outcome failed. The tip gives
    its last words, else "its last turn ended short". Red ×.
  - **waiting on its parent**: its turn is over, none of the above, and
    its step in its parent's plan is open past todo (doing, review,
    blocked): the parent owes the next move, to check its report and
    close the step (Carl's beta, 2026-12-30: 28 such rows read "idle").
    Part-drawn ring.
  - **finished its turn** (state idle): none of these: no turn runs,
    nothing waits, no open step of its own. The plain ring, for idle
    only. Never the bare word "idle".

  A sub-agent is never "your turn". Today's tree (from /plans) maps the
  side bar's activity: your turn and scheduled are idle (the tip says
  scheduled). Only waiting on you, working and waiting on a session are
  live (above).
- **The title bar's ask line** (docs/notes/desk-asks.md phase d;
  desk/src/plans/askwait.ts, ChatAsks.tsx `AskWaitLine`). With the side
  bar grouped by what was asked, a chat that is an ask has, in the title
  bar's "N waiting on you" slot (the tab head; on the phone the top
  bar's About menu), what its ask waits on, from its chat record's AskView: on
  the person, the wait dot and "Waiting on you · Approve PR #41 for
  merge" (the first item of the chat's and its sub-agents', "+2" for
  more) with Review or Answer at the right, opening its card; on work it started, "Waiting on fix-login · idle"
  (the deepest node of the AskView's `waits`, named by its folder when it
  works in another than its parent's, else its title, then its state
  word) with Open at the right, opening that node's chat. Nothing waits:
  hidden. Off, a chat that is no ask, or a throw computing (askSafe) or
  drawing it (AskLayer): today's "N waiting on you", hidden when nothing
  waits. Every "waiting on you" there opens what waits (Carl 2026-12-30:
  "it's unclickable, so I'm unsure of what 'waiting on me' wants";
  plans/stepask.ts `waitGo`): an item, the first's card in its chat
  (ChatAsks.tsx `openAsk`); the chat's own open request (a permission, a
  question), counted as one, its ask, else the chat's last message; an
  ask the model counts that the queue does not list, that ask; a step
  the ask's model says needs the person, its ask by `stepAskOf`, else
  "Waiting on you · Reading…" (while it reads) opening the step in its
  plan; a sub-agent waiting on the person, its ask, else "Waiting on you
  · Reading…" opening its chat; the model's needs with nothing asked and
  the turn ended, "Your turn", opening the chat's last message and its
  composer. Never the queue: it opens from the switcher (docs/asks.md
  "Where an ask renders").
  Its tip says what it wants: "Approve or reject: <title>", "Answer:
  <question>". The count and the words come from the one lookup. A
  session row's "waiting on you" (the session list, the host window, the
  phone's cards) opens the chat, where its request is. From increment c
  of docs/asks.md "Where an ask renders" (Carl 2026-12-30), a click
  scrolls the chat to its card instead.
- **Sub-agent rows nest** (aw4 i_1ma1psp5d814fnx3xvv34e). dund's list
  says a sub-agent's `parent`, and its brief's first line as its title.
  `dun sessions --json` passes both (sesslist.Row), and /sessions passes
  them on (`parent`, `title`). In the side bar a sub-agent's row leaves
  Today and Earlier for its parent's tree, when the side bar rows that
  parent. One waiting on the person stays under Waiting on you, and a pinned
  one in Pinned. In the session list's Previous it follows its parent's
  row, indented.
- **The Tasks summary and the Tasks view went** (2026-12-26,
  docs/notes/desk-asks.md phase h): what runs is Working's count, what
  waits on the person Needs you's; each plan's tracked work is its
  session's tree; each open plan is a switcher row, "Plan: <folder>
  <goal>", its progress beside it, also one whose session no row holds.
  A Plans window kept on the Tasks view opens the queue.
- **Nav** (as it was until 2026-12-26: Waiting on you became Needs you,
  and Tasks went in phase h; the side bar as built is "The side bar (as
  built)"). "Waiting on you" and "Tasks" always show (Carl 2026-12-17:
  hidden when empty, nothing said they exist). Asks and proposals are one
  section and one list (Carl 2026-12-17: both are things a session cannot
  finish without the person; docs/decisions.md "Asks and proposals are
  one list"). "Waiting on you" counts the open asks, a proposal once
  among them, plus the sessions waiting on the person none of those asks
  is the reason for (as the badge does); empty, it is its heading and a
  0, nothing under it. Under it, a row per item in the queue's order
  (below, "The queue"; "<folder> asks: <tl;dr or question>", "<folder>
  proposes: …", a stale one's state beside it, a pin on hover), then the
  waiting sessions' rows. A row opens the queue at it. "Tasks" lists each
  open plan: the folder and a short title, "4/9", and "N asks" in the
  wait colour. A plan opens its view: the steps with their marks
  (✓ → ! … ○), the owner and the originator as links; a step whose ask
  waits on the person opens that ask in full, with its Approve, Reject and
  Withdraw (Carl 2026-12-28: "I am unable to click on things and address
  them"); a step a sub-agent works or worked opens that sub-agent's own tab
  (`stepWorker`, below: "sub-agent N works it" or "worked it" in its
  tooltip; `store.openAgent` opens one sub-agent's chat); another step
  being worked opens its owner's session. A step marked "you" (!) always
  opens something (Carl 2026-12-30: "waiting on you" did nothing on
  click; PlansWin `stepAskOf`): its ask, found by the step across the
  open asks (the person's and those waiting on a session) and the closed
  ones, the plan's own session first, then its tree (a sub-agent
  "<plan>.<n>", a session it spawned), opened with `openAsk`: its card in
  its chat, its Full Ask View beside (the head at once, the rest from
  `GET /plans/ask`); with none listed, the
  step's place in the plan, under it one line: "Its ask is not listed
  yet: <host> is reading", or "…: no ask names this step". An ask waiting
  on a session reads "waiting on <session>", not "waiting on you".
- **The queue** (Carl 2026-12-17, docs/asks.md; the Plans window's
  `{queue: <host>\n<id>}`, `plans/QueueView.tsx`, `plans/waitqueue.ts`):
  one item at a time. On the desktop, one pane beside the list and the
  chat it was opened from, never zoomed (Carl 2026-12-30: the zoom hid
  the list and the chat he came from, "very annoying on desktop"): the
  Plans window, reused, placed right of the focused pane when it is not
  in the layout. The switcher's "Waiting on you, one at a time" opens
  it; an item opened from Needs you or Waiting on you opens its card in
  its chat instead (ChatAsks.tsx `openCard`, docs/asks.md increment e).
  `store.openAskFull` opens the Full Ask View (docs/asks.md increment b): the ask's tab beside the chat
  that asked; the item pane only when the desk does not hold that chat,
  or the listing does not have the ask yet. Once the person
  answers, the pane shows the next waiting item, or closes when none is
  left (`plans/queue.test.tsx` "the item pane"). The phone: the whole
  screen, as before.
  On top the briefing (`brief` on the ask row): the
  tl;dr, each option with its pros, cons and risks, the recommended one
  in the accent colour and marked "recommended", why, and the links (a
  new tab) and files (the desk's editor); then the answer (the one
  AskCard, a proposal's Approve primary on the right); then the owner's
  chat, loaded, with its composer, to talk it through. A proposal or kept
  ask the asking session owns itself is discussed by a session that one
  spawned instead, one per item (6e; with none yet, a box and Discuss start it; docs/asks.md "One discussion per
  item"). "Later" moves it
  to the end for the page's life, "Next" goes on, "N of M" between them;
  when the item resolves the next takes its place, and with none left it
  is "All dun!". Order: pinned first (section `asks`, pinned.ts), then by
  plan, plans ranked by the item that blocks the most open steps
  (`blocks`, transitive), then the oldest, a plan's items together.
  `/plans` adds `askSteps`: an ask step whose owner has no ask open,
  `stopped` (dund says its engine does not run: the item opens its chat,
  and the session/load starts it; its question comes back) or `ended`
  (its owner's plan is gone, the step not decided: "Hand to <parent>"
  sends the step's parent the question, the last briefing, `brief.json`
  beside the owner's plan, and the owner's id, to re-delegate). An ask
  row is `stale` when its owner's parent plan or step is no longer open:
  "Reopen with <main session>" sends it to that session.
  (internal/acpgw/askqueue.go `joinAsks`.)
- **Waiting on you, the view** (gone 2026-12-26, docs/notes/desk-asks.md
  phase h: Needs you's rows are the list, the queue answers one at a
  time, and a window kept on it opens the queue; as it was:
  the Plans window's "asks";
  `store.openProposals` opens it as "proposals", the same view with the
  proposals filter on, so a link to a proposal lands right): one list,
  the longest waiting first, asks and proposals mixed, each row naming
  its kind as a verb, "<session> asks: <question>" or "<session>
  proposes: <title>", the plan's goal under it. A row opens its card
  below it (the one AskCard; a proposal's leads with What, On Approve,
  Changed for a revision, and Why, then its text open, the version before
  folded; Reject and Discuss left, Approve right: docs/decisions.md "What
  opens: the signal of the thing in focus"); no row opens by itself.
  On a phone a row opens the ask in place of the list (a live one its
  session; Back returns). Above the rows a quiet filter, "Asks N" and
  "Proposals N", off by default: one pressed shows only its kind,
  pressed again both. A session's own asks are cards in its chat (no
  Discuss there: it is the discussion); a session whose spawned plans have
  asks waiting shows one quiet line above its composer, a card per ask on
  a phone. Empty, the view says "All dun!" and lists the sessions (the
  working ones first, then by last activity) with the switcher's search,
  focused on the desktop when the view opens; no sentence under it (Carl:
  '"Nothing waits on you" is dumb, very llm-ese').
- **Reject** with an optional reason is on every kind, left of the
  primary action, and Discuss beside it (the session that asked; not in
  its own chat). A live permission's reject is its reject option, and
  "Reject, and tell the agent…" sends the words as the session's next
  message (from Waiting on you, into its composer when this desk does not hold
  it). A choose's own words are behind "Other…"; a
  clarify ask shows its readings (each with what it would do), the
  recommendation, whose call it is and why, and the routes: a reading or
  "Other…", "Ask <the requester>", "Ask someone else…".
- **An ask in full** (`desk/src/plans/AskFullView.tsx`; Carl 2026-12-29,
  docs/ux-desk.md "An ask in full"): one column, the same on a phone and
  a desktop. The ask's head and question, over the page's scroll (in view as
  it scrolls); the document or proposal; the meeting's items for an
  intake list (F19); the step's context folded to one line that names
  what it holds ("› Context: why · main.go"), shown only when it says
  more than the head; the node's own discussion
  once the person presses Discuss, grown from its content, the page
  following its end unless the person scrolled up; the answer bar at the
  bottom, Reject left, the primary action right, Discuss a plain action
  in it. Words selected in the document show "Quote “…”" over the bar:
  it opens the discussion with the words quoted in its composer. The view re-reads `/plans` while
  open. Discuss opens the step's discussion child (Discussion.tsx,
  docs/asks.md "Closed asks"), never the asking session's chat. A closed
  ask has no bar: its record is the first section under the question
  (who, when, the words, what happened after), Discuss on its right; an ask with no record says "No
  record of this ask". No tabs, no composer of its own, no sheet or
  dialog over an ask.
- **Parts**, so the view can serve another artifact later:
  `artifact/DocumentPane` (a document: markdown, text or an image set,
  with revisions, the revised mark and the diff), `artifact/ChatPane` (a
  session's chat by key), and `plans/AskAnswerBar` on top; `plans/AskCard` is the card every list
  and chat shows.

### Watches and artifacts in the desk

(aw4 i_1ma185xtk7tts6v1s18sft; docs/sessions.md "Watches and artifacts";
`desk/src/plans/living.ts`, `Living.tsx`.)

- **Routes** (`internal/acpgw/living.go`, each also at `/h/<host>/…`; a
  dund session's go to dund as `plan_live`): `GET /plans/living?session=`
  (the plan's items), `GET /plans/living/item?session=&key=`, `GET
  /plans/living/file?session=&key=` (the artifact's file: an image by its
  type, else text, sandboxed), `POST /plans/living/poke {session, key}`
  (run it now), `GET /plans/living/runs` (the history), `GET
  /plans/living/run?…&n=` (entry n's output), `GET /plans/living/script`
  (the script's text) and `POST` the same `{session, key, text}` (the
  person's edit), `POST /plans/living/pause {session, key, paused}`, `POST
  /plans/living/raw {session, key, text, version}` (409 when the file
  moved on from version). The key is a step's watch `step-N`, a plan's
  `watch-N`, an artifact's file name.
- **The plan view** lists the artifacts under the steps under "Kept
  current", one line each: the name, what keeps it (its script, dun, by
  hand), and when it last ran or changed. An artifact the plan keeps
  shows open (it is what the person asked for); dun's plan.mmd and the
  watches are folded, a click away (docs/decisions.md "What opens: the
  signal of the thing in focus"). A pinned one shows open, first. A step's watch is a quiet line under its
  step: when it was checked, when it last changed, Check now.
- **Opened**, an artifact renders (markdown, a mermaid diagram, an image,
  text) and is read again when its version moves; the view polls every
  5 s, every second while one runs. Under it: Definition, Edit script,
  Pause or Resume, Discuss (the owner's session), Pin, and on the right
  Run now (a watch: Check now; a raw one: Edit). A scripted one says that
  its script writes it, and says so louder when it was edited by hand.
- **Definition**: its fields as written, its script's text, its triggers
  and the next run, the last run (time, exit, error, stderr), and the
  history; an entry shows the artifact as it was then, with Back to now.
- **Edit script** and a raw **Edit** open in place, Cancel then Save. A
  raw save sends the version it was read at; a conflict says to open it
  again.

### Outbox and proposals

(Carl 2026-12-17: "Outbox is for anything that will be public as me";
"propose an artifact for a use"; no hard publish gate. docs/plan-format.md
"Proposals".)

- **The outbox is a toggle** (a toggleable rules append, "some people
  don't care"; docs/modes-plan.md "What the harness enforces",
  `acpgw/outboxtoggle.go`, `internal/outbox/toggle.go`). On, the session's
  instructions carry the outbox section (`plansvc.OutboxSection`, after
  the built-in server's strategies): what publishes as the person is
  proposed first with the built-in server's `propose` tool, checked with
  `proposal_status` before use, and published exactly as approved. Off, no
  section. Nothing refuses a call: there is no publish gate, no `_outbox`
  argument and no gated proxy (inline servers go to the agent as they
  are). A desk's session/new names it in `_meta.dun.outbox` (true or
  false), beside the profile; a start naming none gets the gateway's
  default: dun's config.json `outbox` when set, else off. It is fixed for
  the session (the log's header keeps it) and combines with either
  profile. dun is passed the setting in `_meta.dun.outbox` (its bridge's
  `--outbox=on|off`), so its engine applies the same rule. `GET /host`
  says the default (`outbox`); the picker offers host's default, on and
  off, the last pick kept as the desk's default (`outboxSetting.ts`).
- **The tools** (`acpgw/sysmcp.go`): `propose {artifacts: [{link,
  version} | {text, name?, mime?}, …], use, why}` writes the proposal as a step
  of the session's plan (a plan with no steps gets the goal "Proposals")
  and keeps it as an approve ask in the gateway's ask store; it answers at
  once, `{id, status: "pending"}`. `proposal_status {id, artifacts?}` is
  the gateway's record of the person's answer, for the session that
  proposed it: pending, approved, rejected, or changed when an artifact
  given is not the one approved. dun's own engine has the same as
  `dunctl propose` (dund keeps its record).
- **The desk's proposals** (in Waiting on you, `plans/PlansWin.tsx`
  WaitingList, `ProposalDoc.tsx`): among the asks, oldest first; each a list of its artifacts, a link
  at its version, a text shut until opened; then what it is for and why,
  once; Reject and Discuss on the left, Approve on the right, one answer
  for the whole. A text (and an approve ask's document) has "Open in a
  window" on the desktop (Carl 2026-12-17: the artifact is very large,
  open it in another tab or window): a desk window of its own
  (`artifact/ArtifactWin.tsx`, `store.openArtifact`) split beside the asks,
  which give up being maximized for it, the discussion left where it was;
  opened again it is the same window; its tile's pop-out moves it to a
  browser window. It shows the ask's head and the text by its type, and
  keeps it, marked answered, once the ask is.
  A text shows by its type (`artifact/kind.ts` `textKind`: the
  artifact's `mime`, else its name's extension, else sniffed: Markdown
  structure is drawn as Markdown), in the proposal, a review's folded texts and the window
  alike (`artifact/TextShown.tsx`): `.html`/`.htm` is drawn in the
  preview's sandboxed frame (`preview/frame.tsx`: the preview's sandbox,
  no allow-same-origin; srcdoc with a CSP that blocks network), as tall
  as the page up to 70vh, then it scrolls inside; a drag of its bottom
  edge sets its height (no higher cap, at least 8rem; kept until the desk
  reloads; no grip on a touch screen); on a phone a fixed 60dvh, and the
  page's name opens its window, the whole screen. In a window whose
  content is the page (a file's tab, the artifact window) the frame fills
  the free height. `.md` is rendered (raw HTML stays text), `.svg` is an `<img>` of
  a data: URL. Each has Source (the text as it is) and back: Page, or
  Image. Any other type is the text as it is. Changed and the
  version before stay the source's. On a phone there is no room beside: the ask in full, one
  column. A proposal is an ask like any other (the one card, the
  one route, `POST /plans/answer`); its row has `artifacts` (`label`,
  `name`, `link`, `version`, `text`) and `use`.
- **Only the person approves.** An answer comes through `/plans/answer`
  (the desk, with the gateway's token) and reaches the host that keeps the
  ask; the agent's own tools have no way to answer. For dund's sessions,
  dund refuses an answer to a proposal from a process run inside a
  session (docs/sessions.md "Plan asks"). The approved message can be
  imitated, so the rule says to check the status.
- **Every ACP client is asked** (aw4 i_1ma2a71c4ey30gej46tpcq,
  `acpgw/proposalperm.go`): a pending proposal of the gateway's own is a
  `session/request_permission` of the gateway's (not the agent's, as a
  loop's gate is) on its session's clients, so an editor that is not the
  desk (Zed, another ACP client) can approve or reject it. Its title is
  "Approve <the artifacts' labels> for <use>", its content the why and
  each artifact (a link at its version, a text in full), its options
  Reject and Approve, and `_meta["dunacp/proposal"]` `{id, step, use,
  artifacts}`. A client's Approve or Reject is the person's answer on the
  kept ask, through the same path as the desk's card (`taskHub.answer`):
  the step closes, `proposal_status` says so. A cancelled outcome answers
  nothing. The kept ask is the record and the request follows it: one
  request per pending proposal, raised at start, after a proposal, an
  answer and a plan change, and withdrawn (`$/cancel_request`) from every
  client when the ask is answered anywhere (a client, the card, the
  queue) or goes with its step. A client that attaches later gets it on
  its load. The approval stays the person's: the agent never sees the
  request or its answer, and a request of the agent's own that carries
  the marker has it taken out before any client sees it. The desk does
  not show the request (it has the proposal card from `/plans`), and
  `/plans` lists the kept ask once. Discuss is the desk's (a client has
  the chat). dund's proposals (dun's own sessions, `dunctl propose`) are
  not asked this way yet: dund keeps those, and the gateway has no feed
  of their changes.

### Diagrams and highlighting

Carl 2026-12-11: "Mermaid diagrams, code snippet hilighting?"

- **Mermaid**: a ` ```mermaid ` block is drawn as a diagram
  (`markdown/DiagramBlock.tsx`, `mermaid.ts`, `diagram.ts`). `mermaid` is
  imported on the first diagram, in its own chunks (mermaid.core 670 kB,
  166 kB gzipped, plus its parser and the diagram type's chunk); the main
  bundle only gains the loader. Agent text is untrusted:
  `securityLevel: "strict"` (labels are text; no click callbacks or
  scripts; mermaid sanitises its SVG), `htmlLabels: false`, and those
  settings are in mermaid's `secure` list so a diagram's `%%{init}%%`
  cannot undo them. Strict still turns a `click <id> href "<url>"` into a
  live anchor, so `renderMermaid` strips `href` and `xlink:href` from
  the rendered SVG before caching it; a diagram with no anchor is left
  unchanged. `mermaid.parse` runs before `render`, so a bad diagram
  never becomes mermaid's error picture; renders run one at a time and
  are cached by text.
- **While a reply streams** the block's text grows: it is drawn once the
  text rests 250 ms; the last good drawing stays (dimmed, "updating…")
  while a newer partial text fails; a text that rests failing 1.5 s more
  shows its source as code with "diagram didn't parse". Before the first
  drawing the source shows.
- The diagram scales down to the tile's width; Source/Diagram switches,
  Copy copies the source; a click opens it full size over the page (Esc,
  a click, or Back: a `useBackLayer` layer). The same on the phone.
- The editor has no Markdown preview, so diagrams are in messages only.
- **Tool calls** (`tools/ToolCard.tsx`): a read's output and edits' diffs
  (writes are diffs from nothing) are coloured as the file's language,
  from its name (`highlight.ts` `languageOfPath`: language-data's
  filename and extension matchers, plus Containerfile/Dockerfile.*, shell
  dot files and `.jsonc`; no Makefile mode exists, so it stays plain). A
  read's text may come bare, fenced, or as numbered lines (`12\t`,
  `12→`), maybe under a header line (`tools/readout.ts`): the fence and
  numbers stay as they are, only the code is coloured. A diff colours the
  old and new texts whole, and each row takes its line from its side; the
  added/removed backgrounds stay. Command output stays plain.
- **Untagged blocks** are coloured only on a sure, cheap guess
  (`guessLanguage`): a shebang names the interpreter, or the block is a
  JSON object or array that parses.
- **Size cap**: code over 200,000 characters or 5,000 lines stays plain
  (`MAX_CODE`, `MAX_LINES`), in messages and tool calls alike. Colouring
  waits until the text rests 120 ms.
- Tests: `diagram.test.ts` (drawing at rest, stale while streaming, parse
  error to source, late renders ignored), `mermaid.test.ts` (mermaid
  mocked: the strict config, href stripping, no render after a parse
  error, one render at a time), `highlight.test.ts` (languages from
  paths, the caps, the guesses), `readout.test.ts`. The fake agent's `code` prompt sends a Go
  read and a TypeScript edit; checked in headless Chrome at 1440x900 and
  390x844 with a streamed reply holding two diagrams, a bad one, Go and
  untagged JSON: no mermaid code loaded before the first diagram, no
  console errors.

### Images

Carl 2026-12-11: screenshots a tool wrote, and an agent's image URLs,
showed only as text; "image previews". `desk/src/images/`:

- **Where images come from** (`ref.ts`): an ACP `image` block (base64 and
  its type; PNG, JPEG, GIF, WebP, SVG, AVIF, BMP only), a `resource` whose
  blob is an image or whose `file://` uri is one, a `resource_link` to an
  image file or URL; in a tool call's content (`ToolPart` `image`) or in
  a message (the item's `images`, shown after its text; the person's own
  attachments stay named). A **tool's text output** is read for image
  paths: dun's mcp.call label (`[image image/png 4.4MB → /path]`,
  `internal/mcpx/render`), dun's readfile line (`/path.png: image/png,
  3324×1528, …`), and an absolute image path alone on its line. A path
  inside other text (code naming `logo.png`, a quoted string, a numbered
  file line) is not taken; at most 50 per text. A guessed path that is no
  image there (404, 415) shows nothing; a refused or too-large one says so.
  **Markdown** `![alt](src)`: a data: image of those types or a host path
  is shown; a link to an image URL gets a "preview" beside it.
- **Host files** come from `GET /fs/image?path=` (`internal/acpgw/images.go`)
  through `gwFetch` (net.ts), so the same on a host's own desk, through
  another host's gateway (`/h/<host>/`), and in the hostless app over the
  relay's tunnel. It serves an image only (sniffed; an SVG by its name and
  `<svg>`), at most 20 MiB (413 with `X-Size`), with `nosniff` and a
  sandboxing CSP, from a session root or from where dun's tools write:
  dun's private roots (`ctl.RunDirs`: a session's isolation tmp, where mcp.call
  puts a screenshot), `$TMPDIR/dun-*` (before v0.27) and
  `$DUN_HOME/mcp-out` and `images`. Anything else is 403.
- **Thumbnails** (`Thumb.tsx`, `ImageStrip.tsx`): one image in a card or
  message is bounded (360×240, the tile's width on a phone), aspect kept.
  Two or more are a **grid** of equal 4:3 cells, each cover-cropped (the
  viewer shows it whole): 2 side by side, 3 and 4 two by two, more three
  across once shown; two across on a phone, as wide as the log. A card's
  image blocks and the paths its output names are one grid. The first 4
  show, the rest behind "Show N more". A web image not allowed is a
  placeholder cell (where from, Load; a click opens the viewer, which has
  the other choices). One loads when it comes within 800px of the log's
  view (an IntersectionObserver on the log) and lets go of its image past
  that, keeping its size. An SVG is only ever an `<img>` from a blob URL:
  it runs nothing.
- **Memory** (`load.ts`): one object URL per image, shared; images whole
  (96 MB) and thumbnails (24 MB, drawn at 720px on a canvas, GIFs and SVGs
  as they are) in two caches; an entry no one holds goes oldest first past
  its budget and its URL is revoked. With the log's own windowing (Long
  sessions) a long session keeps a bounded few decoded.
- **The viewer** (`Viewer.tsx`), on a click: the image whole over the desk
  (the whole screen on a phone), Fit or a zoom (− and +, `+`/`-`/`0`/`1`,
  Ctrl and the wheel; drag to pan), its size, Download, × ; Esc and Back
  (a `useBackLayer` layer) close it.
- **Several images** (Carl 2026-12-11, "what about multi-image?";
  `set.ts`, `ctx.ts`): the viewer pages through a set, by default the
  images of the card or message it was opened from (each log row provides
  its own, `itemImages`: a message's Markdown images and links to web
  images in order, then its image blocks; a card's blocks, then its
  guessed paths). ← and →, Home and End, the ‹ › buttons beside the image
  and a sideways swipe (touch, at Fit) move, stopping at the ends; "3 of
  7"; a filmstrip of the set along the bottom (a click jumps; it scrolls
  to keep the current cell in view). Each image starts at Fit. The image
  shown and its neighbours (±1) are held whole; a filmstrip cell loads its
  thumbnail when it scrolls near (an IntersectionObserver on the strip).
  - **All images in this session** (a toggle under the image) pages
    through every image of the session in log order (`sessionImages`),
    including those above the log's rendered tail: gathered from the
    session's items and tool calls as refs, nothing loaded until shown.
    Toggling keeps the image shown (found by its row and bytes; else the
    card's first). The set is taken when toggled on.
  - **Compare**: "Compare with…", then a pick in the filmstrip: two
    images **side by side** (one above the other on a phone) with one
    zoom and one pan (the other pane follows to the same place in its
    range), or one over the other: a **slider** (drag on the image or the
    range) or **onion skin** (the range is B's opacity). Esc and Back (a
    second layer) return to the one image.
  - A web image not allowed is its placeholder in the set, in the viewer
    (the same choices) and in the filmstrip ("web"), and is not asked for
    until allowed; Load there shows it in place.
- **Images from the web are not loaded by themselves** (`policy.ts`):
  loading one tells its site this browser's address and that the message
  was read. A placeholder says "Image from upload.wikimedia.org" with
  **Load** (this one, for the page's life), **Always from
  upload.wikimedia.org** and **All in this session**, both kept in
  localStorage (`dun-acp.images.remote`). An allowed image loads with no
  referrer. Data: images and the host's files are not the web's and load
  at once.
- Tests: `images.test.tsx` (paths: dun's label and readfile line, plain
  paths, false positives; blocks; rendering; the remote policy),
  `load.test.ts` (sharing, budget, the cap), `images_test.go` (`/fs/image`:
  roots, dun's dirs, 403 elsewhere and through links, not an image, SVG,
  413). The fake agent's `images DIR` prompt; checked in headless Chrome
  at 1440x900 and 390x844: thumbnails from an image block, a command's
  output and a readfile line; a message's block, data: image and host
  file; the placeholder (no request to the site until Load), Always from;
  the viewer's zoom, Back and Esc. Several images: `set.test.tsx` (a
  message's Markdown images, set order, session-wide order across cards,
  keeping the image when the set changes, navigation bounds, neighbours,
  compare state, the grid's columns and placeholder cell); the fake
  agent's `gallery DIR` (five blocks in a card, two host files in a
  command's output, three blocks and a web image in a message, one alone),
  checked in headless Chrome after `images DIR` and `flood 120` and a
  reload (so the first images are above the rendered tail): the grids and
  their cells, the viewer's counter, arrows, Home/End, buttons, filmstrip
  jump, zoom reset, the session-wide toggle crossing cards and reaching
  unrendered rows, the web image's placeholder in the set (no request
  until Load), compare side by side (zoom, synced pan), slider, onion
  skin, Esc and Back; on the phone the two-across grid, swipes (CDP touch
  events), the filmstrip following the image, compare stacked.

### Links resolve to previews

Carl 2026-12-11: "I tried to get a dun session to show me images, is it
that the models don't know how to do this? … if there's a 127 or a
localhost or a path, if we can resolve these, we should be able to render
them … HTML would render in an iframe (and would load related resources).
Text files would be editors. Images rendered." And then: "We want to scan
the output, and ask the session host if they can/or do proxy the
resource. Proxied resources have a LRU." Decisions: docs/decisions.md
"dun-acp: links resolve to previews".

- **Why images did not show.** Before this, a path was shown only as an
  image block, a path alone on a line or a readfile line in a tool's
  output, or `![](path)` in a message. A model that wrote "saved to
  `/tmp/shot.png`" got nothing, and nothing told it the desk renders
  anything. Both ends are fixed:
  - **The agent is told** (`deskNote`, `internal/acpgw/procenv.go`): the
    session's instructions carry (first after a work style's note) what
    the desk renders and how to use it: write the file, then put its
    absolute path alone on a line or link it; an image shows as a
    thumbnail, an HTML file as a card that opens a sandboxed preview of
    its folder, read only, a text file in an editor; a dev server is
    named as `http://localhost:PORT/` and the desk asks the person
    first; never start a proxy, a static server or a browser to show
    something (Carl 2026-12-27: an agent asked for an HTML view proposed
    a proxy, an iframe or a browser). 560 bytes. Only when the agent was
    initialized by the desk (`clientInfo.name` `dun-acp-desk`; zed or
    another client gets none); it rides the instructions route
    ("Instructions: the mcpx note and the rules"), the prompt's prefix
    for dun. dun's engine prompt has no desk section of its own.
  - **The desk scans** (`desk/src/refs/scan.ts`). In a message: inline
    code that is one whole path or URL, a Markdown link's target, and the
    prose's words. A path is absolute, `~/`, `./`, `../`, or `dir/file.ext`;
    a bare `name.ext` only in code or with a line (`notes.txt:3`);
    `path:12`, `path:12:3` and `path#L12` go to a line. A loopback URL is
    `localhost`, `*.localhost`, `127.x.x.x`, `[::1]` or `0.0.0.0`, with or
    without `http://` (a bare host needs its port). Fenced code, the web,
    versions, `and/or`, `Node.js` and the like are not taken; at most 24 per
    text; a last word still streaming is not asked. In a tool's output only
    a loopback URL anywhere and a path alone on its line (a grep's
    `file:line:` would make the output all links).
- **The host answers** (`POST /h/<host>/resolve`, `internal/acpgw/preview.go`):
  one request per batch (the candidates seen within 25 ms, per host and
  folder, up to 64), with the session's folder. Per candidate: `ok`, its
  kind (`image`, `html`, `text`, `dir`, `other`; `app` for a port), the
  resolved path, size and mtime, the port and path, and whether a preview
  of it is open there (`proxied`) or its cache holds it (`cached`). A file
  must be one the host user can read (`personRoots`, `files.go`); a port must be listening (a 400 ms dial). The desk
  keeps a yes for 5 minutes and a no for 15 seconds, asked again on the
  next new answer (new output). **A candidate is text until the host says
  yes**: no stat per thumbnail, and a missing or refused file stays as
  written.
- **A path the host will not open says why** (`refs/RefLink.tsx`
  `NoOpen`, words in `refs/act.ts` `whyWords`): it stays quiet text, and
  hover, keyboard focus or a long press on touch shows the host's reason:
  "Not found on box", "Outside this chat's folders", "This chat has no
  folder to look in", "box did not answer". Nothing opens it: the
  session's folders are the only ones a link opens.
- **How each kind shows** (`refs/RefLink.tsx`, `refs/RefStrip.tsx`,
  `refs/act.ts`): the words become links (dotted underline), and under the
  message:
  - **image**: a thumbnail (the image strip, `/fs/image`), and the link
    opens the viewer. One the message's `![](…)` shows already is not
    repeated.
  - **html**: a card ("HTML", name, path, size, "open on box" when a
    preview is open there); a click opens a **preview window**.
  - **app** (a port): a card ":5173 localhost:5173"; a click opens a
    preview window, which first asks. When the session's host is the
    machine this browser runs on (the desk is served by its gateway on
    loopback, or the app's loopback path to it is connected), a click
    opens `http://localhost:5173/…` in a tab of its own instead: the app
    at its own origin, so cookies, OAuth redirects and devtools work as
    it expects (Carl 2026-12-15; `desk/src/preview/local.ts`). On another
    host, a port the person already let the desk show opens the same way
    through a forward when a dun-acp on this machine is connected ("Forwarding
    a port to this machine", below).
  - **text**: the link opens the editor, at the line when one was given.
  - **dir** and **other**: the link opens the files window there.
  - An explicit `[text](path)` keeps its old meaning (the editor) until
    the host answers, and when it did not answer (an older host); a no
    makes it quiet text with the reason, as above; `[x](http://localhost:3000/)` opens a new tab until
    then, and the preview after.
- **The preview window** (`desk/src/preview/`, window kind `preview`): a
  bar (reload, where, "In box's browser" for a port, and a direct
  `localhost:5173 ↗` when this browser is on the host itself), and a
  sandboxed frame:
  - `POST /h/<host>/preview/open` `{path}` or `{port}` (gated as every
    route) gives a **capability**: `preview/c/<cap>/…`, 24 random bytes,
    for the HTML file's folder or the port (one per target, reused; idle
    12 h; at most 256).
  - `GET /h/<host>/preview/c/<cap>/<rest>` serves the folder's files
    (confined to the folder: `..`, a symlink out and anything outside the
    read places are refused; a folder's `index.html`; read only) or
    proxies the port (any method, streamed, WebSocket too). It is the only
    route the capability opens, and it takes no other credential.
  - Root-relative URLs (`/style.css`, as a dev server writes them) mean
    the capability's root: in an HTML page's attributes and CSS they are
    made relative, an import map sends a module's `/src/main.ts` there,
    and a small script first in the page does the same for `fetch`,
    `XMLHttpRequest`, `WebSocket` and `EventSource` (also for
    `http://localhost:PORT/…`). Redirects to the port's own origin stay
    under the capability. An app that routes by `location.pathname` sees
    the capability's path; for those, "In box's browser" shows it live in
    the host's own browser window (`POST /browser/windows` takes a `url`).
  - **A port asks first**: "Show localhost:5173 from box?" (Cancel left,
    Show right), kept per host and port in this browser
    (`dun-acp.previews.ports`). A folder does not ask: it is a file the
    person can already open.
- **Security** (decisions.md has the reasoning):
  - The frame is an **opaque origin** twice: its `sandbox` lacks
    `allow-same-origin`, and every answer of `/preview/c/` carries
    `Content-Security-Policy: sandbox …; frame-ancestors 'self'`, so even
    opened in a tab of its own it is opaque. Checked in Chrome: it cannot
    read the desk's `localStorage` or document, has no `document.cookie`,
    and its requests to the gateway carry **none of the desk's cookies**
    (SameSite Lax and Strict are not sent from an opaque origin, `Origin:
    null`); the desk's API answers 401/403 (and its CORS is closed).
  - Answers are stripped of `Set-Cookie`, `Clear-Site-Data`, HSTS,
    `Alt-Svc`, `Service-Worker-Allowed` and the app's own CSP and CORS
    headers, so a previewed app cannot set or clear the gateway site's
    cookies; they carry `Access-Control-Allow-Origin: *` without
    credentials (an opaque origin's modules and fetches are cross-origin),
    `nosniff`, `Referrer-Policy: no-referrer`.
  - The proxy reaches **only this host's loopback**: the dialer ignores
    the URL's host and dials `127.0.0.1:PORT`, then `[::1]:PORT`, and
    refuses a connection whose far end is not loopback. No name is looked
    up, so DNS rebinding has nothing to aim; `resolve` refuses a URL whose
    host is not a loopback name or address as written (`localtest.me`,
    `10.0.0.1`, `example.com`). The request reaches the port without the
    desk's cookies, `Authorization` (a relaying gateway's bearer token),
    `Referer`, the relay header or `X-Forwarded-*`; its `Origin` is the
    port's own (`http://localhost:PORT`).
  - Through another gateway, `/h/<host>/preview/c/` is relayed **ungated**
    (the frame has no credential to give); the far host checks the
    capability. `resolve` and `open` are gated as every route.
- **The cache** (`internal/acpgw/lru.go`): on the host, least recently
  used first past 64 MiB or 4096 entries (8 MiB an item). A file is kept
  by its path, mtime and size (an edit is a new key). A port's answer is
  kept when it is a 200 to a GET without `Range`, not `no-store`, with no
  `Vary` but `Accept-Encoding`, and with an `ETag` or `Last-Modified` (asked
  again each time, a 304 served from the cache) or a `max-age` (served
  while fresh). Every answer carries an ETag the browser revalidates, so
  a repeat view crosses a hop or the tunnel as a 304. `GET
  /h/<host>/preview/stats` gives entries, bytes, hits, misses and open
  previews (the hosts window no longer shows them: 2026-12-15, below).
- **Through the relay (the hostless app).** The desk reaches a host only
  from JavaScript, through the end-to-end tunnel; a frame's own requests
  would go to the relay's origin in the clear. A service worker cannot
  carry them: checked in Chrome, it does not control an opaque-origin
  document (neither a sandboxed frame's navigation nor the subresources of
  a document its own answer sandboxed). So the hostless app asks for the
  page with `?dun-bundle=1`: the host inlines its stylesheets (and their
  `url()`s and `@import`s), scripts and images as `data:` (up to 24 MiB),
  through the tunnel, and the frame gets it as `srcdoc`, sandboxed, with a
  CSP that allows no network at all. The bar says "snapshot": what the page
  fetches later does not load; "In <host>'s browser" shows it live (the
  browser window streams through the tunnel).
- Tests: `desk/src/refs/refs.test.tsx` (detection in prose, inline code,
  relative, `path:line`, every loopback spelling, false positives, the
  cap, a streaming last word; tool output; one batch per host and folder,
  per-host answers, a no forgotten soon, an unreachable host; text until
  yes; links by kind; thumbnails and cards; opening each kind; the port
  permission per host). `internal/acpgw/preview_test.go` (`resolve`'s
  kinds and refusals and its auth; a folder's preview: no credential
  needed, sandbox and CORS headers, rewriting, ETag/304, `..`, encoded
  `..` and a symlink out refused, read only, unknown capability, the API
  refusing `Origin: null`, the cache's hits, the bundle; a port: the
  desk's cookie and tokens never reach it, its `Set-Cookie` and
  `Clear-Site-Data` dropped, revalidated from the cache, `no-store` not
  kept, redirects, streaming, a preflight, WebSocket, a closed port; the
  dialer reaching only loopback whatever the URL names; relayed through
  another gateway without a credential, gated `resolve`; the desk note).
  Headless e2e: the fake agent's `previews DIR PORT` with two gateways
  (box relaying far) and a site on loopback.


### Forwarding a port to this machine

Carl 2026-12-15: "if we have a dun-acp agent at the local box, this
enables us to tunnel to that and directly open links in the native
browser". A port on a session's host opens at `localhost` on the machine
the browser runs on, as `ssh -L` would: the app at its own origin, with its
cookies, OAuth redirects, service workers and devtools, which the sandboxed
preview cannot give it.

- **This machine** is a host whose loopback path is connected (the app;
  its handshake proves it) or the gateway serving the desk on loopback
  (`desk/src/preview/local.ts`). A port on this machine needs no forward: it
  opens directly.
- **The routes** (`internal/acpgw/forward.go`, gated as every route):
  `GET /forward/listen?port=P&any=1` listens on `127.0.0.1:P` (another free
  port when P is taken) and says `{"port": bound}`, then `{"conn": id}` per
  connection; `GET /forward/conn?id=ID` is that connection's bytes (claimed
  once, closed if not claimed in 30 s); `GET /forward/dial?port=P` is the
  host's own `127.0.0.1:P`. All WebSockets of binary messages; at most 32
  listeners per gateway.
- **The desk carries the bytes** (`desk/src/preview/forward.ts`): host to
  host links are not built (docs/relay.md), so for each connection it holds
  a socket to this machine's `/forward/conn` and one to the session host's
  `/forward/dial`, and pipes them. A forward works while the desk is open,
  and closes after 30 minutes with no connection, or by its × in the
  preview window's bar.
- **When**: a click on a port link opens through a forward when the port
  was allowed for that host (the preview's ask, `allow.ts`) and a dun-acp
  on this machine is connected; otherwise the preview opens, and its bar
  has "Open here" (or the open forward's `localhost:N ↗` and ×).
- **Exposure**: the listener binds loopback only; while it is open any
  process on this machine can reach the forwarded port, as with `ssh -L`.
  A pinned port matters to an app that checks its origin (an OAuth
  callback): when the port is taken here, the forward takes another and
  the URL says which.
## The look (as built)

Carl 2026-12-11: "make the font more readable, the NEON border and agent
colors are too painful on the eyes. The message icons are too large, and
have too much padding." The desk's look is a handful of variables at the
top of `desk/src/styles.css` (`:root`); every other stylesheet uses them
rather than its own pixel values.

- **Type.** `--font-ui` is ui-monospace, SF Mono, JetBrains Mono, Menlo,
  Consolas (theme 5c, person 2026-12-14: the whole desk in mono, one step
  larger than before); `--font-mono` is the same. No web font is
  downloaded. The sizes: `--fs-xs` 12px (badges, counts, kbd),
  `--fs-sm` 13px (meta lines, hints), `--fs-ui` 14px (dense chrome: tabs,
  tool titles, the side bar), `--fs-md` 14px (the default: buttons,
  inputs, lists, dialogs), `--fs-body` 15px (messages), `--fs-lg` 17px,
  `--fs-xl` 20px, `--fs-2xl` 22px, and `--fs-mono` 14px (code blocks, tool
  output, diffs, the editor, the terminal). Line heights: `--lh-prose` 1.55, `--lh-ui` 1.45, `--lh-mono`
  1.5, `--lh-tight` 1.25. `--measure` (84ch) caps a message's paragraphs,
  lists, quotes and headings; code blocks, tables, diagrams and tool output
  use the whole width.
- **Spacing.** `--sp-1`..`--sp-5`: 4, 8, 12, 16, 24px; radii `--r-1`..`--r-4`:
  4, 6, 8, 12px. The log's items are `--sp-3` apart; a tool card's head is
  6px by `--sp-3`, its output `--sp-2` by `--sp-3`; the side bar's rows,
  section heads and host rows share one left edge (`--sp-3` inside an
  `--sp-2` gutter).
- **Colour.** Theme 5c (person 2026-12-14): warm dark, dimmed amber. Text
  is `#eee5d2`, not near-white; `--text-2` (`#d8cdb6`) is output and
  quotes, `--muted` (`#a89c85`) meta, `--faint` (`#8d8168`) the quietest
  labels (a tool's kind and status). The accent (`#c49148`, links and
  focus rings) and the primary button (`#9c6824`) are dimmed ambers; the
  ground is warm (`--bg` `#0e0c09`). `--sunken` is code and
  output, `--hover` and `--select` the row states.
- **Themes.** The amber 5c above is the default (`:root`). Four more —
  ember, stone, contrast, sepia, takes on the dark-variants gallery — are
  `[data-theme]` blocks on the same variables; the side bar's foot Theme
  button walks them, and the pick is remembered (`dun.theme` in
  localStorage, applied at import so the first paint is themed). The cool
  chrome washes (user bubble, toast, composer, palette, queue, the
  empty-desk glow) are variables too — `--user-bub`, `--wash`, `--cfield`,
  `--wash-line`, `--chip`, `--code-bg`, `--ed-glow` — so a theme warms
  them with its own; the default keeps the blue-grey. State colours
  (`--ok`, `--bad`) and the terminal's ANSI-style colours stay across
  themes.
- **The focused window** has a border a few steps lighter than the rest
  (`--line-focus`, `#6b5d44`) and a 2px mark on its
  tab in the session's colour (or the accent); no glow. A session's
  window is otherwise tinted 22% toward its colour.
- **Identity colours** (Session identity above) are muted: OKLCH chroma
  0.07–0.09 instead of 0.12–0.17, each 4.9:1 or more on the panel; the
  identicon's square is 12% of its colour.
- **Icons and badges.** A session's icon is 16px in the side bar, 18px in
  the rail and the phone's title bar, 20px in the drawer; an agent's letter
  is 18px (24 on the empty desk) in a grey square. A tool card's kind
  (TOOL, RUN, READ, EDIT) is an 11px uppercase label with no box, and
  "done" is `--faint`; the message bar's icons are 19px in 34px buttons.
- **The phone** sets the scale on `.phone` — tight (person 2026-12-14, the
  phone density mockups): `--fs-body` 15px and less air around the prose;
  every input stays 16px (`--fs-input`, so iOS does not zoom); `--fs-md`
  15, `--fs-ui` 14, `--fs-sm` 13, `--fs-xs` 12, `--fs-mono` 14; the message
  bar's buttons are 44px.
- **Drawn text** follows the same variables: xterm reads `--font-mono` and
  `--fs-mono` when a terminal opens (`desk/src/look.ts`), CodeMirror's
  scroller uses them in its theme, and mermaid's theme the UI face and the
  softer text colour.
- **Checked** in headless Chrome at 1440x900 and 390x844 (a session with
  prose, a table, code, a diagram, tool cards, images and an ask; the side
  bar; the hosts window; the empty desk; the phone's session and drawer),
  before and after.

## Many hosts as built (step 4)

Code: `internal/acpgw/hosts.go` (the hosts file, the routes, the relay,
`/hosts`), `cmd/dun-acp` (`serve --name`, `dun-acp hosts`);
`desk/src/hosts.ts` and the callers of it. The browser reaches one gateway,
the desk's; that gateway reaches the others.

- **The hosts file**: `hosts.json` beside `agents.json` (in
  `$DUN_ACP_HOME`, else `~/.config/dun-acp`):

      {"hosts": {"box": {"url": "http://10.100.0.5:7477", "token_file": "box.token"}}}

  `token_file` holds that gateway's token (what `dun-acp token` prints
  there); a relative path is relative to the hosts file, `~/` is the home.
  `"token"` inline also works, but then the hosts file is a secret. Names
  are checked like agents' (letters, digits, `.`, `_`, `-`, up to 64). The
  URL is http or https with no user, query or fragment (`/hosts` shows it);
  a path is a prefix the gateway is served under. A missing file is no
  other hosts; a bad one, or a host named as this gateway is, stops `serve`.
  `dun-acp hosts` lists the file (never a token).
- **This gateway's name**: `serve --name NAME`, by default the host's name
  (cut at its first dot if the whole is not a valid name). `/agents`
  reports it as `host`.
- **Addressing**: every host-scoped route is reachable at
  `/h/<host>/<route>`. For this gateway's own name that is served here, as
  is the bare `/<route>` (kept, so scripts and older desks work). The
  host-scoped routes are `agents`, `setup-model` (Agents on a host as
  built), `a/<name>/acp` (WebSocket), `term/*` (Terminals as built) and
  `fs/*` (HTTP and the `fs/ws` WebSocket).
  `/login`, `/auth/*`, `/desks*`, `/hosts` and the desk's files are the
  desk's gateway's own and are not under `/h/`; `/h/<host>/desks` is a
  404.
- **The relay**: `/h/<other>/<route>` is gated at this gateway (its token,
  cookie or signed-in session, and its Origin check), then reverse-proxied
  (`httputil.ReverseProxy`) to `<url>/<route>` with the query unchanged.
  - The far gateway gets that host's token as `Authorization: Bearer`, and
    `Dun-Acp-Relayed-By: <this name>`. It does not get the browser's
    `Authorization`, cookies, Origin, Referer, `X-Forwarded-*` or token
    subprotocol. With no Origin, its Origin check passes the request as a
    non-browser one.
  - A WebSocket is relayed as raw bytes both ways once the far side
    answers 101: frames, pings and closes pass unchanged, and TCP's own
    backpressure bounds it (no queue grows in the relay). A browser that
    offered its token as a subprotocol gets that subprotocol answered by
    this gateway.
  - The far gateway's `Set-Cookie` is dropped. Its token never reaches the
    browser or the log: errors name the failure (`host box is unreachable:
    dial tcp …: connection refused`, 502), not the request.
  - **One hop**: a request carrying `Dun-Acp-Relayed-By` to `/h/…` is
    refused (403), so gateways whose hosts files name each other, or a URL
    pointing at another gateway's `/h/`, cannot loop.
  - An unknown host is a 404 and a host that does not answer is a 502.
    Reaching it is bounded by 5s, and its answer's headers by 2 minutes (a
    `find` over a big tree takes a while).
- **`GET /hosts`** (gated like `/agents`): `{"self", "hosts": [...]}`, this
  host first, then the others by name. Each has `name`, `url` (never the
  token), `reachable`, and either its `/agents` answer (`agents`,
  `rfdRevision`, `home`) or `error`. The far `/agents` are asked in
  parallel with a 3s timeout, and each answer is kept 5s.
- **Auth**: the person signs in to the desk's gateway only (token, cookie or
  OIDC, as before). The other gateways trust it by their tokens, which it
  holds.
- **An agent's `fs/*`** stays on the agent's own gateway, where its files
  are. A desk editing a far host's file holds a `/h/<host>/fs/ws` through
  the relay, so that agent's `fs/read_text_file` gets the desk's unsaved
  buffer across the relay, and its writes reach the desk's editor.
  - **Where a session's workspace will differ from its agent's host**
    (Carl: a session may move to another agent or host while its files
    stay put): today a session's workspace host is always its agent's.
    The one place an agent's `fs/*` is answered is `Agent.fsRequest`
    (`fsagent.go`). There, a session that names another workspace host
    would hand the request to that host's `/fs/` through `hosts.go`'s
    relay instead of to `a.files`. Terminals and browsers would follow the
    workspace host too.
- **The desk**:
  - Everything that lives on a host names it. Connections are keyed by
    host and agent and connect to `/h/<host>/a/<agent>/acp`. Sessions are
    keyed by host, agent and id, since two hosts' agents may both call a
    session `s1`. Buffers are keyed by host and path, with one `fs/ws` per
    host. The file API, the finder and the files window use
    `/h/<host>/fs/…`. Every address goes through `/h/<host>/`, this host's
    too.
  - A session window has `host`, where its agent runs, and `workspace`,
    where its files are (equal today; set when it starts). Everything
    about its files (the files window, tool-call and Markdown file links,
    the finder from its tile) uses `workspace`.
  - A saved desk without hosts is migrated on load: windows with no host
    are on this gateway's, and a session with no workspace has it equal
    to its host.
  - (Superseded by "A window per host (as built)": one window per host
    replaced the stacked one; what follows is its history.) The hosts
    window listed every host from `/hosts` with its agents and a
    New session per agent. The working directory is remembered per host
    and agent, falling back to the old per-agent one on this host and
    then to that host's home. A host that is down shows its error with
    New session disabled. The list is asked for again every 15s while the
    window shows, and ↻ asks at once.
  - **Signals only** (Carl 2026-12-15: "The hosts window is horrid";
    `desk/src/tiles/HostsTile.tsx`, `Updates.tsx`). A host is one line:
    its dot, name, short build ("dun-acp v0.24.2 unstable"; the full one, the
    transport revision and where it is in the tooltip) and Terminal ·
    Browser · MCP & rules as quiet text. Each agent is one line: its short
    name ("dun v0.24.3 unstable"), where, "default" in words, its state, and
    New session…, which opens the folder picker (recent folders first;
    no standing path field); Make default shows on hover. An update is on
    the line it is about, and only when there is one to take, one
    running or one that failed (dun-acp's own under the host's line); the
    host's last line is the newest release, when it was checked, Check
    now and the auto-update switches. No boxes, no help paragraphs: what
    they said is in the buttons' tooltips.
  - The switcher names the host on every row: sessions, files, "Files:
    dir @ host" per workspace and directory, and "New session: agent @
    host" per agent on each reachable host. `@host` filters on the row's
    host. With nothing matching, Enter starts the session on the host
    `@host` names, if any.
  - Titles: a session is always `agent @ host`; an editor or a files
    window adds `@ host` when it is not this gateway's. The phone shows
    the same titles.
- **Tests**: `internal/acpgw/hosts_test.go` runs two gateways (and an echo
  server standing in for a far one) with the fake agent:
  - a prompt and a reattach mid-question through `/h/remote/a/fake/acp`,
    the session held by the far gateway;
  - the bare and `/h/<self>/` routes, and 404s for routes that are not
    host-scoped;
  - `/hosts` with a down host;
  - an unknown host (404), a down one (502, HTTP and WebSocket), the
    edge's token and Origin, a second hop refused, a hosts entry through
    another gateway's `/h/`, and a wrong far token (`/hosts` says so);
  - the headers the far side gets and the cookie it may not set;
  - the token subprotocol answered by the edge;
  - the file API and `fs/ws` through the relay, the far agent reading a
    dirty buffer held on the near side, and its write reaching it;
  - the hosts file's checks and the probe's cache.

  Every response, header and log line is checked for the far token.
  `desk/src/hosts.test.ts` covers addressing, keys, the migration, the
  workspace host and titles. Checked end to end in headless Chrome
  against two gateways (`desk` on 7495 relaying `remote` on 7496): the
  hosts window with both, a session on each with prompts, the remote
  session's files window and an editor on a remote file, the remote
  agent reading the editor's unsaved text, a save to the remote disk and
  the agent's write shown, `@remote` and `@desk` in the switcher, a
  reload reattaching both and the remote editor, and the phone's title
  `r.txt @ remote`.

- **Either browser** (Carl 2026-12-15: "An option to load it on local
  browser or co browse with agent"): a port's card has "Co-browse", which
  opens it in the host's browser window, which the agent sees and drives;
  the browser window's bar has ↗, which opens its page in a tab of this
  browser (directly, or through a forward for a port on another host;
  `mineHow`, `openMine` in `desk/src/preview/forward.ts`).
- **WebGL in the host's browser**: headless Chrome has no GPU, and gives a
  page no WebGL context without `--use-angle=swiftshader
  --enable-unsafe-swiftshader` (WebGL 2 in software; a Mapbox map did not
  draw). The gateway passes both (`browserengine.go`).
### Adding a host-scoped route

A route that belongs to a host (a terminal, a browser: "on host X", with
X's `localhost`) is one line in `NewServer` (`server.go`):

    s.hostRoute("/term/", s.serveTerm) // "/term" alone for an exact path

That gives it:

- `/term/…` and `/h/<this host>/term/…`, both served by `serveTerm`, which
  sees the bare path (`/term/…`), never `/h/…`;
- `/h/<other>/term/…` relayed to that host's gateway's `/term/…`: HTTP and
  WebSocket, the query, the method and body, that host's token added, the
  browser's credentials and Origin removed, one hop only, 404 for an
  unknown host and 502 for one that is down.

A route registered with `s.hostRoute` answers 503 in setup mode; one with
`s.setupRoute` is served there too (`/agents`, `/setup`, `/updates`,
`/term/`, `/api/`: "Setup mode: a gateway needs dund").

The handler gates its own requests with `s.gate(w, r)`, as `serveAgents`
does, and answers a WebSocket with the subprotocol `gate` returns. A
relayed request arrives already gated by the desk's gateway and is gated
again by this one against its own token. In the desk,
`hostPath(host, "term/…")` (and `wsURL` for a WebSocket) in
`desk/src/hosts.ts` is the address. A terminal or browser of a session
goes on the session's `workspace` host, not its agent's `host`.

## Terminals as built

Code: `internal/acpgw/term.go` (ACP `terminal/*`, `/term/ws`),
`shell.go` (the person's shells), `term_linux.go`/`term_other.go`;
`desk/src/term/`. Decisions: docs/decisions.md "dun-acp's terminals".

- **Agents are offered terminals** (`clientCapabilities.terminal: true`),
  which the gateway answers itself, on its host (`Agent.termRequest`):
  - `terminal/create` `{sessionId, command, args?, env?, cwd?,
    outputByteLimit?}` → `{terminalId}`, at once. `cwd` (default: the
    session's) must resolve inside the session's directory, as `fs/*`
    paths must, and be a directory; else -32602. No `args`: the command
    line runs in `bash -c` (`/bin/sh -c` without bash); with `args`, the
    command is executed directly. stdin is `/dev/null`; stdout and stderr
    go to one pipe, in order. `env` is added to the gateway's environment
    (less tmux's, the terminal program's and the service manager's
    variables). At most 64 live terminals per agent.
  - `terminal/output` → `{output, truncated, exitStatus?}`: the newest
    `outputByteLimit` bytes (1 MiB when unset, 16 MiB at most), cut at a
    UTF-8 boundary, so possibly a few bytes fewer.
  - `terminal/wait_for_exit` → `{exitCode?, signal?}` (`SIGTERM`, …), once
    the command exits.
  - `terminal/kill`: SIGTERM to the command's process group, SIGKILL
    after 2s; the terminal stays for `output` and `wait_for_exit`.
  - `terminal/release`: kills it, and the id stops working for the agent
    (-32002). Desks can still watch it (the last 64 released are kept).
  - A terminal of another session, or an unknown id, is -32002.
- **Nothing outlives the gateway**: an agent that exits takes its
  terminals with it (its sessions went), `Close` kills the rest, and on
  Linux the kernel kills a command whose gateway died (`Pdeathsig`).
- **Desks watch** at `GET /term/ws?id=<terminalId>` (WebSocket,
  host-scoped, gated): `hello` `{command, args, cwd, sessionId, agent,
  output, truncated, exitStatus?, released}` with the newest 1 MiB of
  output, then `output` `{data}` as it comes and `exit` `{exitCode?,
  signal?}`.
- **The tool card** (`term/AgentTerm.tsx`): a tool call's
  `{type: "terminal", terminalId}` part connects to its session's
  workspace host and shows the output as text: escape sequences dropped,
  a carriage return redrawing its line (`term/ansi.ts`), a frame at a
  time. The command (unless the card already shows it), `● live` while
  it runs, then `exit N` (red when not 0) or the signal; past 12 lines
  only the newest 12, with "Show all N lines". After a gateway restart
  the output is gone and the card says so.
- **The person's shells** (`/term/shell`, host-scoped, gated):
  - `POST {cwd, cols?, rows?}` starts `$SHELL -l` (else `/bin/sh`) on a
    pty, as the gateway's user, with `TERM=xterm-256color`. `cwd` must be
    a session's directory or under one, or the home (Many hosts' roots,
    plus the home so a host with no sessions has a terminal). At most 32
    live shells per gateway (429 beyond).
  - `GET ?id=` → `{id, cwd, shell, cols, rows, running, exitStatus?}`;
    `DELETE ?id=` hangs it up (SIGHUP to its group, SIGKILL after 2s) and
    forgets it.
  - `GET /term/shell/ws?id=` (WebSocket): `hello` (JSON text), the
    scrollback (the last 512 KiB, binary), then the output live (binary)
    and `exit` (JSON text). The desk sends binary `0x00` + keys and `0x01`
    + cols, rows (big-endian uint16s), as `internal/webterm` does. Several
    desks may attach; each gets everything. A desk 1,024 frames behind is
    dropped and reattaches.
  - A shell outlives its WebSockets; an exited one is kept (the last 32)
    so a reattach shows how it ended.
- **Terminal windows** (`{kind: "terminal", host, cwd, shell?}`,
  `term/TerminalTile.tsx`, xterm.js with the fit addon, loaded with the
  first terminal):
  - Opened from the hosts window's **Terminal** per host (its home), the
    switcher's "Terminal @ host" and "Terminal in <dir> @ host" (each
    session directory, on its workspace host) and its rows for open
    terminals, and the message bar's terminal button next to the folder
    (the session's directory on its workspace host; it shows the one
    already open there, if any). The others always open a new one.
  - The window starts its shell and saves its id in the desk, so a reload
    (or another browser on the desk) reattaches with the scrollback; a
    shell the gateway no longer has (it restarted) is replaced by a new
    one, saying so. When the shell exits, Enter or New shell starts
    another in the same directory.
  - Its xterm and WebSocket live outside the tile, so hiding the window
    (another tab, another window on the phone) keeps its screen and
    connection. Closing the window ends the shell.
  - It fits its tile (a ResizeObserver, and the visual viewport on a
    phone) and tells the pty.
  - **Keys** go to the shell while it has the focus, except the palette's
    `Alt+X` (`⌘K` on a Mac; twice, keyboard mode); `Ctrl+K`, `Ctrl+P`
    and `Ctrl+B` are the shell's (`⌘P` still finds a file). No Emacs keys
    from the desk: the shell has its own. The focused tile's terminal
    takes the focus when keyboard mode or the palette ends.
  - **On the phone** it fills the screen under the top bar, with a row of
    keys the on-screen keyboard lacks: Ctrl (held for the next key: Ctrl,
    then c, is ^C), Esc, Tab and the arrows. A press keeps the focus, so
    the keyboard stays up.
- **Security**: every route is gated as the file API is (token, cookie or
  signed-in session; Origin checked; relayed to other hosts with their
  tokens, one hop). A shell is the gateway user's login shell: whoever
  holds the token can run anything as that user, as they already could
  through an agent. The start directory is checked, not the shell's later
  `cd`s.
- **dun and terminals**: dun takes the offer but runs its commands
  itself (`internal/harness/editor.go`, docs/acp.md "What the editor
  offers"), so a dun session's commands do not show as terminals; its
  tool calls carry their output as text, as before. An agent that does
  use `terminal/*` would have its commands sent to the session's
  workspace host from `Agent.termRequest` when sessions can move.
- **Tests**: `internal/acpgw/term_test.go`: the fake agent's `term`,
  `termkill` and `termhold` prompts (output and exit code, a cwd under the
  root, args without a shell, env, the byte limit cut at a rune, cwds
  outside the root and through a symlink refused, kill with SIGTERM and
  with SIGKILL after the grace, release, the agent exiting, `Close`); a
  desk watching live and after release, Origin and token; a shell started,
  typed into (`echo`), resized (`stty size`), reattached with its
  scrollback, exited, deleted, at bare and `/h/<self>/` paths; a far
  agent's terminal and a far shell through `/h/remote/`.
  `desk/src/term/term.test.ts`: the text folding and the windows and
  switcher rows. Checked in headless Chrome against a gateway with the
  fake agent at 1440x900 and 390x844: a terminal from the message bar
  (`echo`, `pwd` in the session's directory), a resize followed by the
  pty, the palette's key from the terminal and Ctrl+P going to the shell,
  an agent's command shown live and then `exit 0`, a failing one folded, a second terminal as a tab and the first's screen and shell
  kept, a reload reattaching the same shell with its scrollback, a closed
  window's shell gone, and the phone with its key row (Ctrl then c, ↑)
  and a shorter viewport.

Not yet: the agent's terminal in a tile of its own (xterm), copying a
terminal's text on a phone, a terminal moving with a session to another
host.

**Tabs** (Carl 2026-12-10: "terminal windows should be able to have
multiple tabs"): a tile showing a terminal has a + after its tabs, which
opens another terminal on the same host, in the same folder, as a tab of
the same tile. While a terminal has the keys: Ctrl+Shift+T a new tab,
Ctrl+Shift+W closes it (its shell ends, without asking: the gateway does
not say whether a program other than the shell is running),
Ctrl+PageUp/PageDown, or Cmd+Shift+[ / ] on a Mac, the previous or next
tab. Chrome keeps Ctrl+Shift+T, Ctrl+Shift+W and Ctrl+PageUp/PageDown for
itself in a browser tab (a page never sees them); they reach the desk when
it runs as an installed app, and the + and keyboard mode's `[` `]` work
everywhere. A tab is titled by what its shell calls itself (OSC 0 or 2:
"user@host: ~/src/dun" is "dun"; a program's own title is kept), else its
folder. On the phone, + in a terminal's top bar opens another terminal.

**Ctrl+D closes the window** (Carl 2026-12-10): a shell that ends cleanly (exit code 0: Ctrl+D, `exit`) closes its terminal window, as a terminal emulator does. A shell that fails or is killed by a signal stays, with its status, and Enter starts a new one.

## Cobrowsing as built

Code: `internal/acpgw/cdp.go` (a CDP client), `browser.go` (the browsers,
the windows, questions), `browserengine.go` (engines, starting a
browser), `browsernamed.go` (named browsers), `browserguard.go` (password
guards), `browsercast.go` (the screencast), `browservideo.go` and
`captureext/` (video), `browserhttp.go` (routes, the windows'
WebSocket), `browsermcp.go` (the offer in session/new, the MCP endpoint,
the stdio shim), `browsertools.go` (the tools), `browserowner.go` (who
owns a window, below); `desk/src/browser/`, `desk/src/ident.ts`. The
design's first way, CDP; the proxied iframe is not built.

- **The browsers**: one process per engine for throwaway windows and one
  per open named browser ("Browser engines and named browsers" below), each started
  on first use and stopped with the gateway (Browser.close, then its
  process group; on Linux also killed if the gateway dies). They run
  headless with CDP on a pipe (`--remote-debugging-pipe`), not a port.
  `browser.json` in the gateway's home, every field optional:

      {"command": "/path/to/chrome", "args": [], "no_sandbox": false, "cdp_url": "",
       "engines": {"shell": {"command": "…"}, "chrome": {"command": "…", "args": [], "no_sandbox": false}},
       "default": "shell", "browser_default": "chrome"}

  A browser.json from before engines (`command`, `args`, `no_sandbox`)
  works as it did: `command` is the throwaway engine's binary, and `args`
  and `no_sandbox` apply to every engine that does not set its own.
  - **The sandbox**: Chromium's sandbox needs unprivileged user
    namespaces, which Ubuntu 23.10 and later restrict unless an AppArmor
    profile allows the binary (Playwright's headless shell has none). The
    browser then fails to start; the gateway's error says so and names
    `"no_sandbox": true`, which runs pages with the gateway's own rights.
    It is never turned off by default.
  - **A person's own Chrome**: `"cdp_url": "http://127.0.0.1:9222"` (a
    Chrome started with `--remote-debugging-port=9222`) or its `ws://`
    URL. Windows then open as tabs in its default context, with the
    person's logins; the gateway closes its tabs when it stops and leaves
    the browser running.
- **Windows**: each its own browser context (cookies, storage), made at
  1280x800 until a desk says its tile's size. Routes, host-scoped
  (`/h/<host>/browser/…` reaches another host's browser, whose localhost
  is that host's):
  - `GET /browser/windows`; `POST /browser/windows` with `{}` (a person's
    throwaway window), `{"engine"}` (in that engine), `{"browser"}` (in
    that named browser; `{"profile"}` before 2026-12-17) or `{"agent",
    "sessionId"}` (that session's, made once; with `browser` too when the
    desk reopens one that was in a named browser);
    `GET` and `DELETE /browser/windows/<id>` (closing closes its page and
    context, nothing else; a named browser's last window closes it);
    `GET /browser/windows/<id>/stats` (the transport's counters: frames,
    chunks, bytes, drops);
  - `GET /browser/windows/<id>/ws`: the desk's first message is its
    hello, `{"t":"hello","binary":true,"video":["avc1","vp8","vp09"]}`
    (the codec families it decodes). The gateway sends `{"t":"state",
    url, title, loading, canGoBack, canGoForward, driver, agent?,
    sessionId?, asks, acts, acting, width, height, browser?, engine,
    video, pageScale, gone?}` on every change (`agent` and `sessionId` are
    its owner; `acts` counts the owner's tool calls and `acting` is true
    while one runs; `video`: the window can send video), `{"t":"video",
    codec, width, height}` before video of a new configuration,
    `{"t":"error", message}`, and the page as binary messages ("The
    transport" below). A desk that sends no hello (another host's older
    desk) gets `{"t":"frame", data, meta}` (a JPEG, base64, with CDP's
    metadata) as before. The desk sends `hello`, `keyframe` (its decoder
    needs one), `resize` (its
    tile's size, device pixel ratio, and whether it is a phone: mobile
    emulation and touch), `mouse`, `wheel`, `key`, `text` (IME and paste),
    `nav`, `back`, `forward`, `reload`, `stop`, `take`, `give`, `answer`,
    and `assign` (`{agent, sessionId}`: give the window to that session;
    empty: release it).
  - The page goes as the screencast or as video ("The transport" below)
    while a desk watches, at the size of the tile that last said its size
    (others show it scaled to fit). A frame that is identical — every
    byte of the JPEG and every field of the metadata — to the last
    accepted one is dropped and acked at once, so a still page sends no
    picture; any difference goes out at once, with no coalescing and no
    tolerance. The screencast goes at the pace of the slowest desk:
    frames are acked once every desk has sent the newest, and a frame a
    desk has not sent yet is replaced by the next.
  - Input and navigation reach the page only while the person drives: in
    a person's own window always; in a session's, after **Take over**,
    until **Give back**. Only http, https and about:blank load (not
    `file:`); a typed URL gets `https://`, or `http://` for localhost and
    127.x. A page's `alert()` and `confirm()` are accepted, as no one is
    there to answer them.
- **The agent's tools**: in `session/new` and `session/load` going to the
  agent, the gateway adds `dun-acp-browser` to `mcpServers`, bound to the
  session by a secret (32 random bytes) made then and bound when the
  agent answers with the session's id:
  - **HTTP** when the agent's `agentCapabilities.mcpCapabilities.http` is
    true: `{"type":"http","url":"http://127.0.0.1:<port>/browser/mcp",
    "headers":[{"name":"Authorization","value":"Bearer <secret>"}]}`.
    Streamable HTTP, answered as JSON (no SSE stream): `initialize`,
    `ping`, `tools/list`, `tools/call`. Only the secret opens it; the
    gateway's token does not.
  - **Else stdio**, which every ACP agent takes: `dun-acp mcp-shim`, with
    `DUN_ACP_MCP_URL` and `DUN_ACP_MCP_SECRET` in its environment, which
    posts each line to that endpoint and writes the answers back.
  - The URL is the address `serve` listens on (a wildcard as loopback), so
    an agent on this host reaches it; an agent run elsewhere (`ssh` in its
    command) cannot. A session's browser belongs on its workspace host;
    they are the same today, and `Agent.offerBrowser` is where an offer
    naming another host's gateway would go.
  - Tools, each on the session's window and no other (got on first use,
    "Browser ownership" below; driven by the agent): `browser_navigate`, `browser_back`, `browser_forward`,
    `browser_reload`, `browser_click` (a CSS selector, visible text, or
    viewport coordinates; scrolled into view; waits for a navigation it
    starts), `browser_type` (into a selector or the focused element;
    `clear`, `submit`), `browser_press` (`Enter`, `Control+a`),
    `browser_scroll`, `browser_read` (the text, and an outline of
    headings, links, buttons, fields and forms, each with a selector),
    `browser_screenshot` (a PNG, as an image), `browser_eval` (the value
    as JSON, promises awaited), `browser_wait` (a selector, a text, or the
    next load). Actions answer with where the page is now.
  - The agent's first use tells the session's desks
    (`_dunacp/browser`, `{sessionId, browserId, reason: "opened"}`); a desk
    not showing the window opens it as a new window (a new leftmost
    column, else a tab of the leftmost tile) without moving the
    focus (on the phone, a window in the recents, and a toast). `reason`
    is also `"ask"` (below), `"given"` (the session owns the window now)
    and `"lost"` (it no longer does); a desk refreshes who owns what on
    every note.
- **Asking first**, in the window, as a choice list (ChoiceList: rows
  stacked, the primary first, Refuse last and muted); the tool call waits
  up to five minutes, and the desk is told again (`reason: "ask"`):
  - `browser_eval`: Allow once (primary), Allow for this site, Allow all
    sites in this window, Refuse. It runs without asking when any of
    these is true (Carl 2026-12-28, docs/decisions.md "Browser scripts:
    allow all, per window or always"):
    - the page's origin is loopback: `localhost`, `*.localhost`,
      `127.0.0.0/8`, `[::1]` (the agent's own dev server);
    - the person answered Allow for this site on this origin in this
      window;
    - the person answered Allow all sites in this window: every later
      `browser_eval` of the session that asked, on any origin, in this
      window, until the window closes. Another window, and another
      session given this window, are asked;
    - the host's setting "Agents may run scripts on any site" is on (off
      by default; a row per host in the desk's settings (Keyboard
      shortcuts, System…); docs/decisions.md "Only the person turns on
      scripts on any site"):
      - **On** is a system change, op `set`, subject
        `browser.scripts.<HostID[:16]>`, value `{"on": true, "request",
        "summary"}`: the desk makes the request id, its device signs the
        change, and the person approves it at that host with the passkey
        or the code (`Approve`, as a sandbox loosening is). The gateway
        reads the setting from the system's log (`LogState.Settings`,
        device-signed and host-approved by the fold), never from a file.
        A host in no system cannot turn it on.
      - **Off** is anyone's: `PATCH /browser/settings
        {"scriptsAnySite": false}` records the grant's request id as off
        (`browser-scripts.json` in the gateway's home, a state file). The
        log's grant stays; a new grant (a new request) is on again.
      - `GET /browser/settings` is `{scriptsAnySite, subject, system}`.
        `PATCH {"scriptsAnySite": true}` changes nothing: 200 when the
        setting is on, else 403 "the person turns this on in the desk's
        settings, with a passkey or the code", so a caller with the
        gateway's token alone (an agent can read it) cannot.
      - `scripts_any_site` in `browser.json`, the setting before
        2026-12-28, is ignored.

    Asked, the question warns when a filled guarded field is on the
    page. Unasked by the window's grant or the setting, with a filled
    guarded field on the page, the window's strip says so in one line:
    "Script ran on <origin> with a filled password field on the page"
    (`scriptNote`, the latest such run, until the window closes). Grants
    are in the gateway's memory, per window; the setting is the only one
    that outlives the window.
  - a document request that is not GET or HEAD (a form posted, a POST
    navigation) to an origin the window's main frame has not been at,
    while the agent drives: Allow once, Allow for this site, Refuse. None
    of the script grants or the setting skip it. Refused, it is aborted
    and the page stays where it was, and the tool says the person
    refused.
- **While the person has taken over**, the agent's actions fail at once:
  "the person has taken over this browser window: your actions are
  refused until they give it back". `browser_read`, `browser_screenshot`
  and `browser_wait` still work.
- **The desk**: a `browser` window (`{host, browser, agent?, sessionId?}`,
  the owner kept up to date from the window's state) with Back, Forward,
  Reload (Stop while loading), the URL bar, the strip saying who has it
  ("Browser ownership" below), the screencast scaled to the tile, and the
  questions over it. The mouse, the wheel and keys map to the page's CSS pixels
  (`browser/input.ts`, the page's zoom on a phone included). Keys go to
  the page from a hidden field while the tile is focused and the person
  drives, so IME composition and pasting work; the palette's `Alt+X`
  (`⌘K`) is still the desk's, and no Emacs keys reach the field. On the phone a tap clicks (and raises the
  keyboard) and a drag scrolls. A window whose browser closed (or whose
  gateway restarted) offers a new one in its place. Opened from the hosts
  window's **Browser** per host, the switcher ("Browser @ host", "Browser:
  agent @ host" for each session's, and the open ones by page title), and
  the agent's first use.
- **Tests**: `internal/acpgw/browser_test.go`, with a real headless
  browser (skipped, saying how to get one, where there is none) against
  local pages: a window, its screencast at the tile's size, clicks and
  keys, the URL bar and Back, `file:` refused, closing one window leaving
  the other and the browser, the browser gone with the gateway; the MCP
  endpoint (only its secret opens it), every tool, script asked and
  refused then allowed for the site, a post to a new origin asked and
  refused then allowed, actions refused while taken over; the fake agent
  driving the browser through the server it was offered; the offer (HTTP
  or the shim, bound and forgotten); the shim; a window on another host
  through the relay. `browserscript_test.go`: script unasked on loopback,
  "Allow all sites in this window" covering another origin in that window
  for that session only, not another window, the strip's note over a
  filled password field, the setting on (unasked, from the log) and off
  (asked), a token's PATCH to turn it on refused, `browser.json` ignored,
  the off record kept across a restart, and the post ask under all of them (the tests
  map `*.test` to 127.0.0.1, so their pages are not loopback).
  `desk/src/browser/input.test.ts`: the coordinates and keys;
  `BrowserTile.test.tsx`: the asks' answers and the strip's note;
  `scriptsettings.test.tsx`: the setting's row, on through the approval, off by a click. Checked end to end in headless Chrome (a gateway with the fake
  agent): a browser from the hosts window, the URL bar, a click and typed
  and IME text reaching the page, the palette's key from the page,
  Back, the switcher's rows, an agent's first `browse` opening its window
  beside the session with the focus kept, a click refused while the agent
  drives, Take over and a click, the agent refused while taken over,
  script asked and allowed, a post to a new site asked and refused, and on
  a phone (390x844) a tap after Take over and an agent's click on a page
  shown zoomed out.

### Session identity

Every agent session has a colour and an identicon, derived from its
session key (host, agent, id: `desk/src/ident.ts`), so every desk shows the
same session the same way and two agents can be told apart at a glance.

- **The colour**: FNV-1a of the key picks one of twelve hues, even steps
  of OKLCH hue from 112° to 345° (lime through pink), alternately light
  and deep so neighbouring hues still differ, and muted (chroma 0.07 to
  0.09: "The look"). No red, orange or amber:
  the desk uses those for danger and for waiting on the person; the blue
  is deeper than the desk's focus blue.
- **The icon**: a GitHub-style 5x5 pattern, the left three columns from
  fifteen bits of a second hash and mirrored, in the session's colour on
  a faint square of it; a pattern too sparse or too full to read as a
  shape is redrawn from the next hash.
- **Where**: a session window's tab (the icon) and its tile's border (a
  faint tint of its colour; focused, the calm focus border and a thin mark
  in its colour on the tab); a
  browser window's tab, border and strip while a session owns it
  (neutral otherwise); the phone's title bar (the icon, and a thin line in
  the colour under the bar); the switcher's rows for sessions and browser
  windows. `vitest` checks it is deterministic (the hash pinned), mirrored
  and readable, spread over the whole palette, and free of red and amber.

### Browser ownership

`internal/acpgw/browserowner.go`; the desk's side is
`desk/src/browser/Driver.tsx` (the strip), `owners.ts` (who owns what)
and `BrowserChip.tsx`.

- **A window has at most one owner, a session**, or none (a person's own
  window, or one released). Its owner is in its state (`agent`,
  `sessionId`).
- **A session's browser tools act on the window it owns, and on no
  other.** A tool call checks the window's owner before it acts (reading
  and screenshots included); a window another session owns answers "this
  browser window belongs to another session … (this action was
  refused)". The tools name no window, so a session cannot ask for
  another's; the check holds across a hand-over that lands mid-call.
- **A session with no window gets one on its first browser call**, one at
  a time per session: an unowned window a desk is watching, if the person
  there allows (below), else a new window of its own, as before.
- **Asking to use an unowned window**: the newest unowned window someone
  watches, not refused to this session before, with no other session
  asking there, gets a question (`kind: "claim"`, with the asking
  session's `agent` and `sessionId`): "Give it its own window" on the left,
  "Let it use this one" (primary) on the right. Allowed, the window is the
  session's and its agent drives; refused, or unanswered in 30 seconds,
  the session gets its own window and is not asked about that one again.
  Nobody watching: nobody is asked.
- **The person gives a window to another session** ("Give to…" in the
  window: the sessions of this desk on the window's host, by icon, agent
  and title; `assign`). The gateway checks the session exists. The new
  owner's agent drives; the questions the old owner had open are
  refused; a window the new owner already had becomes unowned (the
  person keeps it, so a session never holds two). The old owner's next
  tool call fails, saying the person gave its window away and that this
  call did nothing; the call after gets it a window of its own. The new
  owner's next result starts "The person gave you a browser window, at
  <URL>". Both sessions' desks are told (`"lost"`, `"given"`).
- **The person releases a window** ("Release: no agent has it"): it is
  unowned and the person drives it; the old owner is told as above.
- **Taking over stays as it was**: the owner keeps the window while the
  person drives it, and its actions are refused until Give back.
- **The strip**, under the URL bar: nobody ("No agent has this window",
  You are driving) or the owner by its icon, agent and session title (else
  its directory), with "connected" while it is bound and idle, "driving"
  while a tool call runs (the strip flashes in its colour on each call),
  and "You are driving · <agent> connected" after Take over; then Give
  to… and Take over or Give back. The window's border is the owner's
  colour while it has one.
- **The session window's row**: "Browser" and the page its browser is at,
  in the computer menu of its message bar (The composer's bar); choosing
  it shows the window (opening it beside the session if this desk does
  not show it). None while the session holds no window.
- **Tests**: `browserowner_test.go`, with two (and three) sessions of the
  fake agent on a real headless browser: each gets its own window, one's
  tools refused on the other's (navigate, read, click), a hand-over to a
  missing session refused, the hand-over (the new owner's old window
  unowned, the old owner told once and doing nothing, then given a new
  window; the new owner told and reading the page), the release, and an
  unowned watched window asked for: refused (a window of its own), then
  allowed for a third session (its own). Checked end to end in headless
  Chrome (a gateway with the fake agent, two sessions browsing): different
  colours and icons, each browser window bordered in its owner's colour,
  the second session's click never reaching the first's page, Give to…,
  both agents told, Release, the claim asked and allowed, and the phone's
  title bar and browser strip.

### Browser engines and named browsers

`internal/acpgw/browserengine.go`, `browsernamed.go`; the desk's side
is `desk/src/browser/Browsers.tsx` and `browsers.ts`. A named browser was
a "browser profile" until 2026-12-17 ("profile" now means a session's
work style only: decisions.md "One meaning of profile"); the old names on
the wire are still read, said below.

- **Two engines, built in**: `shell`, chrome-headless-shell (light, no
  extensions; throwaway windows by default), and `chrome`, full Google
  Chrome run with `--headless=new` (extensions, so tab capture and video;
  named browsers by default). Each is found by itself: `shell` as
  `chrome-headless-shell` on PATH, `/opt/chrome-headless-shell/`,
  Playwright's newest headless shell, else a Chromium or Chrome binary;
  `chrome` as `/opt/google/chrome/chrome`, the Mac's Google Chrome.app,
  `google-chrome`, `google-chrome-stable`, else Chromium. `browser.json`'s
  `engines` names other binaries for them, or other engines (which need
  a `command`); `default` is the throwaway windows' engine and
  `browser_default` a new named browser's (`profile_default`, its key
  before 2026-12-17, is still read). An engine not found falls back to
  the other built-in one; the windows say which engine they are in.
- **One process per engine** for throwaway windows, each window its own
  browser context, with the engine's data in `<home>/browser/engines/
  <engine>` (the windows' contexts keep nothing there). **One process per
  open named browser**: each is a Chrome user-data directory, and Chrome
  allows one process per directory; it starts with its first
  window and stops (Browser.close, so its cookies are written) when its
  last window closes, and with the gateway. The gateway waits for it to
  exit (SIGTERM if Browser.close is not answered); past 8 s it logs that
  the profile is still saving. One not gone 60 s after the close is
  killed, and the log says "<name> didn't exit in 60s and was stopped;
  its last logins may not be saved". Chrome itself gives up saving about
  10.6 s after Browser.close, so only a hung browser is killed. Closing
  the last window answers once the browser is gone.
- **A named browser** is `<home>/browser/profiles/<name>/` (0700; the
  directory and file keep their old names):
  `profile.json` (0600: engine, the agents allowed, extensions, created)
  and `chrome/`, the user-data directory. Its windows share the default
  context, so its logins, cookies and storage persist across windows,
  closing, and gateway restarts. **It holds live logins**: on a host with
  no OS keyring (a headless server) Chrome stores its cookies encrypted
  with a fixed key, so anyone who can read the directory can use them.
  The directory is private to the user the gateway runs as; nothing else
  protects it, and the desk says so where one is made.
- **Extensions only in named browsers**: throwaway windows run with
  `--disable-extensions`. A named browser's `extensions` (unpacked directories)
  are loaded at its start through CDP's `Extensions.loadUnpacked`
  (Chrome 137 and later ignore `--load-extension` in branded Chrome).
  dun-acp's own capture extension is loaded the same way ("The
  transport").
- **Routes** (`/browser/profiles/…`, their path before 2026-12-17, is
  still served): `GET /browser/browsers` (`browsers`, `engines` and
  whether each was found, `throwaway`, `browserDefault`, `browsersOK`);
  `POST /browser/browsers`
  `{"name", "engine"?, "agents"?}`; `GET`, `PATCH` (`{"name"?, "engine"?,
  "agents"?, "extensions"?}`; renaming is refused while it is open) and
  `DELETE /browser/browsers/<name>` (its windows close, its directory is
  deleted). Names: letters, digits, space, `_`, `.`, `-`, up to 64,
  starting with a letter or digit.
- **The desk**: opening a browser shows a chooser in the new tile:
  Throwaway window (primary), Throwaway window in Chrome, the named
  browsers, and New browser… (a name; Cancel left, Create right), and Manage…:
  rename, delete (asked: Keep it left, Delete right) and the agents that
  may use it without asking. The URL bar starts with where the window
  is: "Throwaway" (dashed) or the named browser's name. A window opens in
  one with `{"browser": <name>}` (`profile`, before 2026-12-17, still
  read).
- **Agents**: every browser tool takes an optional `browser` (`profile`
  still read); `browser_list` lists them and which this agent may use
  (`browser_profiles`, its name before 2026-12-17, still answers, not
  listed). A session whose window is not in the named browser it names gets one that is (its old
  window let go to the person, as in a hand-over). An agent on its
  list gets it without asking; any other is asked in a window of it
  (`kind: "browser"`, `"profile"` before 2026-12-17): Refuse on the left, Always for
  this agent, then Allow once (primary) on the right. Always adds the
  agent to its list. A watched unowned window of it is
  asked about this way instead of with the plain claim; else a new window
  of it asks, kept from other sessions while it does, and is
  closed if refused. Refused, the tool says so and did nothing.
- **A person's own Chrome** (`cdp_url`): its windows open in it as
  before; named browsers and engines are not offered then.

### Password guards

`internal/acpgw/browserguard.go`. What an agent's tools return never
carries a password the person typed, as far as the page can be read:

- **Guarded fields**: `type=password`; `autocomplete` of
  `current-password`, `new-password` or `one-time-code`; and every input
  in a form that looks like a login (it has a password input, or its
  action, id, name or class says log in, sign in, auth, session,
  password, OTP, 2FA or MFA): best effort, as a page can name its form
  anything.
- **`browser_read`** shows a guarded field by its role and name and
  "(filled; its value is not shown: a password field)", never its value;
  its text skips the values too. `browser_type` into one still works.
- **`browser_screenshot`** paints over every filled guarded field (a
  password's dots still tell its length; a one-time code and a login
  form's other fields show in clear) and says how many it painted over. The
  screencast and video the person sees are not painted.
- **`browser_eval`** is asked first, but for loopback pages, the
  window's grants and the setting ("Asking first" above); the question
  warns when a filled guarded field is on the page, since script can read
  it, and a script run unasked by a grant or the setting notes it on the
  window's strip.

### The transport: screencast and video

`internal/acpgw/browsercast.go`, `browservideo.go`, `captureext/`;
`desk/src/browser/stream.ts`.

- **Binary frames**: a screencast frame goes as a binary WebSocket
  message, `1`, a u32 length, CDP's metadata (JSON), then the JPEG as it
  came, not base64 in JSON (a third fewer bytes, no parse of a large
  string). A video chunk: `2`, flags (1: a keyframe), an f64 timestamp
  (µs), the chunk. The desk shows the JPEG in its `img` from a blob URL,
  and the video on a canvas.
- **Adaptive screencast**: a frame identical to the last accepted one
  (same JPEG bytes, same metadata) is dropped and acked at once — a
  still page sends no picture; any difference goes out at once, with no
  coalescing and no pixel tolerance (`castDupes` counts the drops).
  JPEG quality 60 while the page moves; when
  frames queue (three dropped within a second, or a desk taking over
  150 ms to send one) it restarts at 35 until the next motion. ~300 ms
  after the last frame a sharp frame (a screenshot at 85) replaces it
  (Chrome's screenshot makes one more screencast frame, which is
  swallowed). Frames are capped at the tile's device pixels.
- **Video**, in windows of a named browser on the `chrome` engine, for desks
  whose browser decodes it (WebCodecs): dun-acp's capture extension
  (`captureext/`, embedded in the binary, written to
  `<home>/browser/capture-ext` and loaded with `Extensions.loadUnpacked`;
  its key pins its id, which is allow-listed with
  `--allowlisted-extension-id` so `chrome.tabCapture` needs no gesture)
  runs a page in the named browser that connects back to the gateway
  (`/browser/capture`, its origin and a one-time secret checked). Per
  window it captures the tab (`tabCapture.getMediaStreamId`, the tab
  found from CDP's target id by `chrome.debugger.getTargets`), at the
  window's device pixels, encodes with WebCodecs' `VideoEncoder` (the
  first family the desks decode, best first: H.264 Annex B, VP8, VP9;
  realtime, a per-frame quantizer where the encoder takes it, else
  variable bitrate), and sends chunks; the gateway relays them to the
  desks on video. Input frames are dropped while the encoder is behind;
  ~300 ms after motion stops the last frame is encoded again sharp.
- **Keyframes and backpressure**: a desk starts at a keyframe, dropping
  deltas until one comes, and asks for one (`keyframe`, at most every
  half second) after a decoder error or a new configuration. A desk
  whose queue passes 45 chunks or 4 MB drops its queue and waits for a
  keyframe, which the gateway asks the encoder for; the extension drops
  and forces a keyframe when its own socket backs up. A desk whose
  decoder keeps failing goes back to the screencast (`hello` with no
  video); a window whose capture fails goes back to the screencast for
  good. Throwaway windows, the `shell` engine and a person's own Chrome
  have the screencast only (tab capture cannot see a window in a created
  browser context).
- **Measured** (`browsermeasure_test.go`, `DUN_ACP_MEASURE=1`; a
  1280x800 window, a page with a moving box and a long text, scrolled
  continuously by wheel events, idle; latency: a click to the first
  frame or chunk after it, median; this machine, software encoding):

  | | idle B/s | scrolling B/s | msg/s | latency |
  |-|-|-|-|-|
  | before: JSON base64, q70, shell | 0 | 8.9 MB/s | 58.5 | 32 ms |
  | screencast, shell (throwaway) | 0 | 5.4 MB/s | 54.0 | 43 ms |
  | screencast, chrome (named) | 0 | 5.7 MB/s | 57.2 | 41 ms |
  | video H.264, chrome (named) | 0 | 748 KB/s | 29.8 | 37 ms |
  | video VP8, chrome (named) | 0 | 705 KB/s | 29.8 | 29 ms |
  | video VP9, chrome (named) | 0 | 3.3 MB/s | 29.5 | 35 ms |

  Idle is nothing on every path (no frames while nothing changes, after
  the one sharp frame). Video is ~30 fps (tab capture's rate) at about
  an eighth of the screencast's bytes; VP9 from Chrome's software
  encoder is several times H.264's and VP8's, so the desk offers it last.
  Latency is the same within noise.
- **Tests**: `browsernamed_test.go`: engines chosen and falling back,
  a legacy browser.json; a named browser made (0700), one process per one,
  a cookie kept across closing its window and a gateway restart, renaming
  refused while open, deleting; an agent asked for a named browser (refused,
  then always), then not asked, a watched window of it asked
  about as the browser and allowed once; password guards on a real login
  page (read, screenshot painted, eval's question); binary frames and the
  JSON fallback; video chunks from a keyframe on and a keyframe on
  request; the extension's id from its key. `desk/src/browser/
  stream.test.ts`: frames parsed, the video sink's keyframe rules,
  decoder errors, codec probing, browser names. Checked end to end in
  headless Chrome (a gateway with the fake agent, both engines): the
  chooser, a throwaway window on the shell (binary screencast), a new
  named browser on Chrome showing video on the canvas (not blank), logging in
  to a local page by clicks and keys on the video, the throwaway window
  not logged in, an agent asked for the named browser (Always), its read and
  screenshot not showing the password it typed, the named browser
  stopping with its last window, reopening still logged in, a gateway
  restart and still logged in with video, the manager, and the window on
  a phone (390x844) as video.

Not yet: the proxied iframe; downloads, file choosers and pop-up windows
(a page's `window.open` makes a page no window shows); several pages
(tabs) in one window; dun's ACP agent offering `mcpCapabilities.http`;
giving a window to a session no desk of the person's shows (the gateway
takes any; the menu lists only the desk's).

## Session logs as built

Code: `internal/acpgw/logs.go` (the files, the window, pruning, the
transcript), `restore.go` (bringing a session back), `logs_test.go`. The
decision it builds toward: decisions.md, "dun-acp: moving a session".

- **Where**: `<home>/logs/<agent>/<session id>.jsonl`, the home being
  `$DUN_ACP_HOME` (else `~/.config/dun-acp`). Directories 0700, files
  0600. A session id is the agent's choice, so the name keeps letters,
  digits, `_` and `-` and writes any other byte as `%XX` (`a/b` is
  `a%2Fb.jsonl`); an id whose name would pass 200 bytes is `%h` and its
  SHA-256. A gateway with no home (tests) keeps no files.
- **What**: the first line is a header, `{"dunacpLog":1, "sessionId",
  "agentSessionId"?, "cwd", "info"}` (`info` is `session/new`'s result less
  the id: modes, models, config options). Every other line is one entry of
  the session's log as desks are sent it: the agent's `session/update`s,
  the desks' prompts as `user_message_chunk`s, `_dunacp/prompt_done` and
  `_dunacp/session_restored`. **A log is the session's full transcript**:
  prompts, answers, tool calls with their output and diffs, the files the
  agent read. Anyone who can read the home can read them, as they can the
  token.
- **Bytes**: an entry the gateway did not change is the bytes it read
  (the agent's line, or the file's), compacted: never decoded and encoded
  again. Its fields are found in those bytes (`msg.get`, `rpc.go`); no
  copy or map is kept per entry. One a hook changed (a session id, a
  title) is a copy, encoded once for the log and every desk
  (`msg.encoded`). The JSON is
  the same; the key order and escaping are the sender's, not
  `encoding/json`'s.
- **The window**: the file holds the same window as memory, 50,000 entries
  or 64 MiB, newest kept. It may run a quarter over (62,500 entries or
  80 MiB) before it is rewritten without the oldest entries, as a
  temporary file renamed over it, so a full session is rewritten once per
  16 MiB of new traffic rather than on every message.
- **Writing**: each entry is appended and flushed as it is recorded, with
  no fsync. The write lands in the page cache, so a slow disk does not
  hold up the message path (only a cache full of dirty pages would), and a
  gateway that is killed loses nothing it had recorded; a power cut may
  lose the last seconds. A write that fails stops that session's file (it
  is logged); the session goes on in memory.
- **After a restart** (of the gateway, or of the agent, which forgets its
  sessions), `session/load` for a session the gateway does not hold but
  has a log of:
  - **An agent with `loadSession`** (dun) is asked to load it, by its own
    id. Its replay is the log from then on, with the saved log's older
    entries above it (`earlier.go`): dun replays its own store, which has
    what its last compaction left, and the turns it folded were then
    gone from the desk (Carl 2026-12-28: "Why can't I scroll back"). The
    two are cut at one entry both have: the newest tool call of the saved
    log the replay has (by `toolCallId`), else its newest person's message
    the replay has (by text); the saved log up to it, the replay from it.
    With neither (an agent whose replay shares nothing), the replay alone,
    as before. The file is started over with the result, seqs from 1, so
    the history is not doubled. If the load fails, the gateway rebuilds.
    The gateway's own cap (the window, below) still drops the oldest entries.
    The splice is a stopgap: dun is to own a session's full history in one
    append-only record (decisions.md "dun owns a session's full history:
    one append-only record (Carl 2026-12-28)"), page it itself, and the
    splice goes for an agent that does (increments 3 and 4 there).
  - **The load's cost** (Carl 2026-12-30: "opening is quite slow";
    `BenchmarkSessionLoadLong`, 8000 turns, the gateway's CPU 815 ms, 1068
    before I0): the whole saved file read and parsed (`logStore.read`,
    ~5%); the agent's whole replay, each update through every hook
    (`agentNote`: the id map, `heldConfig`, `configUpdated`, `noteTitle`,
    `record`, the background and side bar tracks; ~57%); the splice
    (`keepEarlier`, ~17%); the file written again (`startLog`, under 1%,
    6% before I0); the desk's window (`sendWindow`, ~6%). The desk waits
    for all of it. A session the gateway holds answers from memory: 66 ms
    at 2000 turns. I0 (built): a message keeps the bytes it was read from
    and indexes its fields in them, so nothing encodes it again and the
    log window holds no map per entry: the loaded session's heap is 14.8
    MiB, 22.3 before.
  - **The incremental load, as the review ruled (2026-12-30)** (graph
    `docs/graphs/session-history.yaml`, nodes "Change (I2a)" to "(I2d)"):
    - **The redesign (R1-R4), as the architecture review ruled
      (2026-12-30)** (nodes "Change (R1)" to "(R4)"). Three review rounds
      found one bug class: an entry existed three times, in three orders
      (its event, its record line, its commit event the bridge held). The
      order was dun's choice: agentkit writes through dun's store. The
      bullets below that describe the commit event, its holding, the
      replay from W's commit and the text tombstone are replaced one
      increment at a time:
      - R1 (built), the engine: the store calls its after-write hook for each
        entry it writes, after the write, in record order, with the seq.
        The entry's event goes from there with `record_seq`: a reply's
        `message` (each assistant entry with text), a `tool_call`, a
        `tool_result` (the dispatch's notes kept by call id until the
        write), a user entry's `delivered` (one per entry, the turn's own
        message included). The echoes stay live-only, with no seq: the
        turn's goes before CompleteAsk and Rephrase, which can call a
        model, and a held message writes no entry. The load drops an echo
        with its delivered, by id. `committed` followed each entry's
        event until R3. A tool call shows at its write: a round's second
        call shows before the first ends. The bridge says one delivered
        per prompt (a steered message that started a turn gets the
        engine's too).
      - R2 (built), the bridge: the seq goes on the entry's own update
        (a streamed reply's and a delivered message's alone, at the
        event), live and in the replay; the gateway reads it from any
        update. Deleted: the holding and the done flush; the bridge
        ignores `committed`, which dund's replay from W's commit reads
        until R3. A tombstone whose seq is on a replayed user chunk
        removes that chunk only.
      - R3 (built), dund: last first; the record's tail after W to its
        last line R (or the whole history and R, the newest seq of the
        transcript's entries); from the log after last, every event but
        the entry events at or below R, their deltas since the entry
        event before and a delivered's echoes (`afterRecord`). An echo
        and an older engine's entry event with no seq go by the items, by
        id. The snapshot's `after` is last. Deleted: the replay from W's
        commit, `committed`, the retry. `BenchmarkSessionLoadAfterW` at 8000 turns
        after R3: 95 ms gateway CPU, held 17 ms (load 33).
      - R4 (built), the gateway: a tombstone is a dropped entry's seq;
        the gateway removes the line that carries it and the message
        lines it names. No text match, no count.
      - **Only when idle** (built; the review of R1-R4, 2026-12-30). Its
        findings 1 and 2 were the same class again: live-only events (an
        echo, a held message, stream tokens) racing the record. So the
        incremental load runs only for a session that is idle: no turn
        running (a turn starts at its received message's echo), no question open,
        no message in turn_state's queue. dund reads that under actMu
        with the log's last seq; a busy session's snapshot carries no
        `record_after`, the bridge says no `dun/afterSeq`, and the gateway
        takes the full path. Most opens are of idle sessions.
      - **The person's message is received first** (built; the final
        reviews, 2026-12-30). The engine took a turn's message, ran
        CompleteAsk and Rephrase (either may ask a model) and AskAs's
        preparation, then wrote the entry; the echo went before all of
        it. A load in that gap lost the message on both paths. The entry
        cannot move first: the transcript holds only the rewritten text
        (the model's input), and the turn's block, asides and healed
        results go before the message, which ends the prompt
        (docs/decisions.md "The person's message ends the prompt"). So
        the record takes the message first, as a mark the model never
        reads: `{"dunRecord":"received","entry":ID,"text":T}`, the
        person's words under the message's id, written when the turn
        takes it. The echo goes from that write with its seq, like an
        entry's event. Both history reads place a received message at its
        mark, with the mark's seq and text, as live, and leave its user
        entry's line (the model's copy, maybe rewritten) out: the full
        path moves the entry's item to the mark, parts and all; a mark
        with no entry in the transcript (the turn failed or stopped) is a
        new item at its seq; the tail after W shows a mark after W and
        gives it its entry's parts. A turn's asides, written between the
        mark and the entry, come after the message on every path. A
        [loop] firing's text is in dunctl's words (loopText) on the mark,
        as on its entry. dund counts a turn running from a received
        message's echo (one with a seq) only: an older engine's echo of
        an answer in chat has none. A message given back
        (images refused) gets a drop mark: its tombstone. dund keeps no
        store of its own. An answer typed in the chat sends no
        user_echo: it is the question's tool_result. A message with
        images is written under its id (AskImages, the describe path).
        Held and queued messages are not received until a turn takes
        them, and send no echo before, as before.
      - **A call's state** (built). The write's `tool_call` says `pending` (the
        event's `pending`); the dispatch sends `tool_started`, live only,
        which the bridge sends as a `tool_call_update` to `in_progress`.
        The desk times a call from that update. A round's second call
        shows pending while the first runs. An engine that sends no
        `pending` (a release's) shows its call running, as before.
      - **A turn's own message** (built) is named on its `delivered` by `entry`,
        not `ids`: `ids` are the queued and lifted messages, as a
        release's bridge reads them, so it sends no second delivered
        steering note. The bridge names the seq line from `entry`.
      - **A steered message's tombstone** (built) matches by its
        `dunacp/steered` id, which the bridge says again on its seq line.
      - **The matrix** (built) also runs a release's gateway (its
        dun-acp, from the signed manifest: testfixture.ReleaseGateway) on
        this build; this dund with a release's engine (the release's dund
        is killed, its engine runs on, this dund adopts it and moves it to
        this build at its next idle); and a release's bridge with this
        engine. None of them loads by record seq.
    - **The engine stamps the seq.** `enterLocked` returns the entry's
      record seq; the engine puts it on the entry's event (R1), not on
      each chunk. dund carries it as a plain `proto.Event` field
      (`record_seq`). The bridge copies it to the update's
      `_meta["dun/recordSeq"]` (R2). An old dund drops it, and the gateway
      takes today's path. Replayed items carry it too: dund's snapshot
      reads the record (I2b).
    - **One numbering.** The gateway's seq is the only number the desk's
      window uses. The record seq is a watermark W kept in the saved log
      (its entries' newest `dun/recordSeq`). The bridge says in
      `initialize` that it can load by record seq; `session/load` then
      takes `afterSeq` and `max` in `_meta`. The gateway takes the load as
      incremental only when the answer says `afterSeq` back, which the
      bridge does only after dund's snapshot said `record_after` (a
      snapshot with seqs). So the capability is declared always: the
      ruling's "only after a snapshot with seqs" is the echo's rule. An
      old dund, or a rolled back one, sends no echo, and the gateway takes
      today's path (`TestRecordSeq_IncrementalLoadMatrix`). On
      a load the gateway cuts its saved entries after W (an uncommitted
      tail), asks for `afterSeq`=W, and appends the replay with its seqs
      continuing: no splice, no renumbering from 1, no rewrite. A gap over
      `max` drops the cache and loads in full; a tombstone removes its
      entry. Paging below the cap is out of scope.
    - **Track state from the saved log.** `logs.read` folds the side bar
      and background tracks in its one pass, one decode per entry; the
      replay applies on top. Never in the header: rewriting the first
      line rewrites the file. `logs.read` reads only the file's tail (the
      window and W).
    - An agent that does not declare it keeps today's load.
    - **As built (I2c).** The bridge's `initialize` says
      `agentCapabilities._meta["dun/loadAfterSeq"]`. The gateway's
      `session/load` then carries `_meta["dun/afterSeq"]` (W) and
      `["dun/max"]` (the window's entry cap). The bridge asks dund for the
      record's entries after W (`subscribe` `record_after`,
      `record_max`); dund's snapshot says `record_after` back only when
      the record has W and nothing after it that it cannot replay (a
      gap mark, a `/clear`, more than `record_max` entries), with
      `dropped`, every entry at or below W the record says was dropped
      (`{seq}`). The
      bridge's answer then says `_meta["dun/afterSeq"]` W, and
      `["dun/dropped"]`. With no `dun/afterSeq` in the answer (an older
      bridge or dund, a gap, over the cap) the replay is the whole
      conversation and the gateway takes today's path.
    - The cut: the gateway keeps its saved entries up to the line that
      carried W, drops the ones after it, the gateway's own lines among
      them (the restore's note is sent again), and appends the replay.
      The file is cut to that line's end and appended to; a tombstone
      rewrites it (rare: a person's message the engine gave back). A
      tombstone (R4) removes the line that carries its seq and the user
      chunks that line names: `_meta["dun/prompt"]`, the key the gateway
      put on the `session/prompt` and on each chunk it logged of it, which
      the bridge says again on the message's seq line; or
      `_meta["dun/message"]`, dun's id, on the bridge's echo of a message
      from elsewhere and on its seq line. A replayed message carries its
      seq itself. A seq the log no longer has is no change. A steered
      message's lines are named by their `dunacp/steered` id, which the
      bridge says on the seq line as `_meta["dun/steered"]`. The load's
      own `_meta` keys stay out of the header's `info`.
    - A fold's entries are left out of the tail, not emitted live. A
      recap's summary replaces entries the desk has, and the bridge sends
      no update for it, so a commit for it would move W past an entry the
      desk never got, and the tail would show it at the bottom. The desk
      keeps the originals, as it showed them live; a full load (a rebuild,
      over the cap) shows the summary in their place. A compaction's
      marker is no history item.
    - A call at or below W with no result in the record is running as
      far as the desk knows, and the items after W do not start it. dund's
      snapshot says such calls (`open_calls`); the bridge notes them as
      it notes a full history's calls, and ends them when no turn runs
      (orphans.go, the 2026-12-18 bug). Its end lands after W's line, so
      the next load's cut drops it and that load ends the call again. A
      result after W of a call at or below W is named as its call was
      (`ask_user`).
    - **As built (I2d).** `logs.read` reads the file in one call and
      folds the background track in the same pass: each open call's
      messages and the last jobs list, found by walking the entry's keys,
      not by a decode. The cut takes the fold as of W's line; the replay
      applies on top. An entry's kind is a byte search, then a walk of
      its keys (`updateKind`): a text chunk is not decoded by the tracks,
      the window's plan search or the W scan. The side bar is still seeded
      lazily from the newest 5000 entries. The tail read is not built:
      the window's older pages, the transcript and the reviews read the
      in-memory log, so a tail read needs pages from the file (out of
      scope above). Gateway CPU for a windowed load at 8000 turns
      (`BenchmarkSessionLoadAfterW`): 280-307 ms after I2c, 106-125 ms
      after I2d; a held session 16-18 ms.
  - **An agent without** (or that failed) gets a **rebuild** (Carl: "We
    rebuild the session with our message log"): the desk is sent the
    logged entries, the agent gets a `session/new` in the session's
    directory (the header's `cwd`, not the desk's), and the desk keeps its
    old session id. The gateway maps it to the agent's new id both ways,
    in `params.sessionId` and `result.sessionId` of everything that
    passes: requests, responses and notifications, the agent's
    `session/request_permission`, `fs/*` and `terminal/*` included. The
    map is the header's `agentSessionId`, so a second restart works.
  - **The earlier conversation** goes to the rebuilt agent once, as the
    first block of the next prompt: a plain transcript of the log ("User:",
    "Agent:", and "Tool call: title (status)"; no thoughts, plans or tool
    output), framed as the earlier conversation given as context, not a
    request. It is an embedded resource (`dun-acp:transcript/<id>`,
    text/plain) when the agent's `promptCapabilities.embeddedContext` says
    it takes them, else text. Past 256 KiB its start is left out. The
    prompt the log records is the person's own, without it.
  - **The desk is told** with `_dunacp/session_restored` (`how`: `rebuilt`
    or `reloaded`, and a `message`), which it shows as a note in the
    conversation: "Rebuilt from the gateway's log: the agent was restarted
    and given the earlier conversation." or "Reloaded by the agent: it
    replayed the conversation from its own store." The note is logged, so
    a later replay shows it where it happened.
  - Another desk's `session/load` while one is under way waits for it and
    is then answered as a reattach.
- **New sessions and old ids**: an agent that numbers its sessions afresh
  each time it starts (the tests' fake does) can hand out an id that a log
  on disk, or a rebuilt session, already has. The desk then gets the
  agent's id with a `~` and a random suffix, mapped as above, so an old
  log is never overwritten by a new session.
- **Closing**: `session/close` from a desk removes the session's file and
  forgets it; it goes to the agent only when the agent offers it
  (`sessionCapabilities.close`), else the gateway answers it. The desk
  sends it only from End in its session list, after asking: closing a
  session's window is not ending the session (another desk, or the
  switcher, may show it), so its log stays until pruned.
- **Listing**: `GET /sessions` (host-scoped, gated) lists the sessions
  with a log, live or not, newest first, at most 200: agent, id, cwd, the
  first prompt (its first 200 characters), the latest title, last write,
  size and whether the gateway holds it now. Only the first 256 KiB of
  each log is read. The desk's session list and recent locations use it
  (below).
- **Pruning**: at startup, `serve` removes logs untouched for
  `--log-days` days (default 30; 0 keeps them) and temporary files a crash
  left behind.
- **Tests** (`logs_test.go`): a rebuild after a restart (the same replay,
  the note, the header's map, the desk's id on every update, a question
  and a file read through the map, the transcript once, a new session
  that would reuse an id, a second restart); `ACPGW_FAKE_LOAD=1` (the
  agent's replay starts the file over, no doubled history) and `=fail`
  (falls back to a rebuild); the window on disk with small caps;
  `session/close`; pruning; file names; the transcript. Checked in
  headless Chrome: a prompt, the gateway killed (SIGKILL) and started
  again, the desk reloaded: the history, the note, and the next prompt
  answered with the earlier conversation given first.

## Sessions: closing, reopening, starting (as built)

Carl 2026-12-10: "I closed a window with q, and it said sessions 1, and I
couldn't open it back up?"; "getting back active sessions or restoring
previous sessions would be good"; "The dun open session should use the
nice file browser (with search) and have recent locations". Code:
`desk/src/sessions.ts`, `SessionList.tsx`, `recent.ts`,
`FolderPicker.tsx`, `EmptyDesk.tsx`; the gateway's
`internal/acpgw/sessions.go`.

- **Why it was lost**: closing a session's window removed the window and
  kept the session in the desk's store (so the top bar counted it), but
  the switcher listed sessions only from their windows, and the saved
  desk held only windows. The session ran on at the gateway with no way
  back to it, and a reload forgot it.
- **Closing a session's window hides it; it never ends it.** The session
  keeps running and the desk keeps it: it is in the switcher ("closed,
  still running"), the session list, the empty desk and the phone's
  overview, and the saved desk lists it (`kept`), so a reload holds it
  again (Attaching on a reconnect, below: not attached until a window
  shows it). The desktop says so in a toast as the window closes. Opening it
  again makes a new window for it (a tab on the phone). The exception
  is a session with nothing in it: its last window's close deletes it
  (Closing an empty session, below).
- **Finishing a session** is Close… (a reason) or Delete… (for good):
  Closing, archiving and deleting sessions, below. End session… is gone,
  folded into Close…, so there is one way to finish a session.
- **The session list**: the top bar's count is a button ("2 sessions",
  and "1 closed" when some are). It opens a list grouped by host:
  **Active** (the desk's sessions, with a window or closed: status, folder,
  Show or Open, Close…) and **Previous** (sessions the host has logs of
  that the desk does not hold: first prompt or title, agent, folder, when;
  "running" if the gateway still holds one). Opening a previous session is
  `session/load` with its id and folder: the gateway reattaches a live
  one, and brings back an ended one (the agent reloads it, or the gateway
  rebuilds it from the log; Session logs as built). The switcher lists
  both kinds too.
- **The empty desk**: with no window open the desk shows one centered
  column: sessions still running, a few previous sessions, a new session
  per agent (the first one's Start is primary), Files / Terminal /
  Browser / Hosts as four tiles, and the keys (the palette, Ctrl/Cmd+P,
  keyboard mode). The phone shows the same in one column, the tools two by
  two, without the keys. A desk saved with nothing open opens empty, and
  so does a new desk since the side navigation (below) lists the hosts.
- **Starting a session picks its folder** (`FolderPicker.tsx`): the hosts
  window's New session..., the switcher's New session rows, the empty
  desk's agents and the phone's + open a dialog on the agent's host with:
  - **Recent locations**: the folders of the host's logged sessions and
    those this browser started sessions in (localStorage), most recent
    first, twelve; one click starts there.
  - **A folder browser**: the files window's crumbs and listing, folders
    only, from `GET /fs/dirs?path=` (host-scoped, gated; under the gateway
    user's home or a session root; names folders and counts files, never
    names them). `/` filters the folders as the files window does; the
    arrows and Enter go in, Backspace goes up. There is no Everywhere
    here: a home is too big to walk.
  - **The path**, to type or paste (Enter, or Ctrl/Cmd+Enter anywhere,
    starts there); browsing fills it in.
  - Cancel on the left, **Start session here** (primary) on the right; the
    agent is chosen in the corner when the host has several. Enter in the
    hosts window's field still starts at the typed path at once. The
    phone's + in a terminal opens another terminal instead.
  - **A folder that is not there** (Carl 2026-12-28: "creating a new
    session should offer to mkdir -p the directory if it doesn't exist";
    `folders.ts`, `MissingFolder.tsx`). Before an absolute path starts,
    the desk reads it with `GET /fs/dirs`: a 404 is missing, a 409 (an
    older host: a 400 "not a directory") is a file. The answer is one line
    above the path, with no buttons of its own: the footer keeps one
    Cancel and one primary. Missing: "<dir> doesn't exist on <host>.";
    the footer's primary becomes **Create directories and start session
    here**: `POST /fs/dirs?path=<dir>` (mkdir -p, 0755), then the start.
    A file: "<dir> is a file, not a folder."; the primary, Start session
    here, is off. The browser, at a folder that is not there before
    Start, says "<dir> doesn't exist yet. Start session here offers to
    create it."; while the question shows, it says nothing more. A host
    whose POST answers 404 or 405 (dun-acp before this route): the line,
    "This host's dun-acp can't create folders; it needs an update." and
    "Or run: mkdir -p <dir>" with Copy; the primary is Start session
    here again, which reads the folder again. A read that fails otherwise (no answer,
    a 5xx, no `/fs/` route) is the host window's "Couldn't read folders"
    line (Failed reads) and the start goes on; a 403 (outside the home)
    starts too, and the agent says what it found.
  - **A start that failed on its folder** (dun's "cwd is not a
    directory", an agent's "no such file or directory": the folder went
    after the pick, or a start from the switcher or a project): the
    session window reads the folder once and, missing, says "<dir>
    doesn't exist on <host>." with **Create directories and retry** (the
    same POST, then Retry); a file, "<dir> is a file, not a folder."; there after
    all, the start's own line with Retry.
  - **`POST /fs/dirs?path=DIR`** (gated like every `/fs/` route: the
    desk's token, its origin): makes DIR and its missing parents, mode
    0755, and answers `{path, made}` (made false: it was there). Only
    where `GET /fs/dirs` lists: under the gateway user's home or a session
    root, resolved as the file API resolves (a symlink followed, the
    longest existing prefix for the rest). Elsewhere a 403: "dun-acp makes
    folders only in your home or an open session's folder; <dir> is
    outside them." A file at DIR or on the way: a 409 "<file> is a file,
    not a folder." A relative path: a 400.
- **Tests**: `desk/src/sessions.test.ts` (closing keeps, reopening, the
  phone, kept and ended sessions, previous sessions, recent locations),
  `tiles/files.test.ts` (the filter's ranking, the tree), `term/
  term.test.ts` (terminal tabs), `internal/acpgw/sessions_test.go`
  (`/sessions`: order, first prompt, title, live, bound, gate;
  `/fs/dirs`: folders only, confined to the home; `POST /fs/dirs`: nested,
  again, a file at or on the path, outside, relative, no token),
  `desk/src/missingfolder.test.tsx` (missing, a file, there, an older
  host's mkdir line and Copy, a failed read, the session window's Create
  it and retry). Checked in headless
  Chrome at 1440x900 and 390x844: q in keyboard mode, the switcher and the
  session list reopening it, the empty desk centered, a reload keeping
  the closed session, a desk without it finding it under Previous and
  resuming it with its conversation, the folder picker (recent, browse,
  `/`, Enter, start), the files window's `/`, arrows, Esc, Tab and Enter,
  terminal tabs, End asking first, and on the phone the empty desk, the
  picker and the overview's closed sessions.

Not yet: removing a previous session's log from the list (it is pruned
after 30 days), the picker searching a whole home, and previous sessions
of agents the gateway no longer configures.

### Attaching on a reconnect (as built)

The incident, Carl's Mac, 2026-12-11: about sixty `dun --engine …
--resume <id>` processes started in the same second, one per session the
desk held (most of them old, closed, with no window). dund hung later and
the provider answered 429. Code: `desk/src/store.ts` ("Attaching"),
`sessions.ts` (`attachFirst`, `keptOf`), test `desk/src/attachlazy.test.ts`.

- **Why**: when a connection opened, `onConnState` sent session/load for
  every session of that host and agent the desk held, window or not, all
  in one tick; and a page load did the same for the saved desk's `kept`
  sessions. A session/load of a session the gateway holds is cheap (it
  replays its log; an asleep one stays asleep until its next message,
  `fromClientLocked`), but after the gateway restarted it holds none, so
  each one is `restore` (restore.go): a process of its own for the
  session, that is an engine started per session. Listing does not start
  engines: /sessions reads the logs and runs `dun sessions --json` for
  dund's; an agent with session/list (claude-agent-acp) is run once for
  its list, cached 10 s (listed.go).
- **Now** the desk attaches at once only the sessions a window shows (a
  tile, or a tab of one) and the busy ones (working, or with a question
  open when the connection dropped), the focused window's first, and at
  most `ATTACH_AT_ONCE` (3) session/loads on the way at a time, for every
  session/load the desk sends (a reattach's retries too). The others are
  held as the desk last had them, **detached**: status `detached`, "not
  attached" in the session list, no dot in the side bar (not an error),
  folded and cleared as an idle one is. A window showing one attaches it,
  ahead of those waiting (`set` sees the layout change: the side bar, the
  switcher, `reopenSession`, the phone); a message sent to one waits in its
  queue and attaches it. A reload holds the `kept` ones detached with the
  title they were saved with, and attaches at once those saved busy. A
  retry whose window closed meanwhile stops, detached. Undo of a removal
  attaches those it opens a window for and the busy ones.
- The reconnect speed-ups stay as they were: acp.ts's `RETRY_FIRST_MS`
  (250 ms) and `wakeAll` (dial at once on tab shown, focus, online), and
  store.ts's reattach backoff `RETRY_MS`.

Checked in headless Chrome against a gateway of its own (port 7561, the
fake agent counting its starts with `ACPGW_FAKE_STARTS`, loads offered
with `ACPGW_FAKE_LOAD=1`): 10 sessions with a message each, 10 windows,
8 closed, then the gateway killed and started again with the page open.

| | session/loads | agent starts |
|---|---|---|
| main's desk, gateway restarted, page open | 10 | 11 |
| this desk, the same | 2 | 3 |
| this desk, a closed one opened from the side bar | 1 | 1 |
| main's desk, gateway restarted, page reloaded | 10 | 11 |
| this desk, the same (3 windows by then) | 3 | 4 |

The one start beyond the loads is the agent's process for the desk's
`initialize`, one per connection. Not done here: the gateway itself does
not bound how many restores start processes at once (an older desk, or
several desks, can still wake many); filed as an issue.

### Closing an empty session (as built)

Carl 2026-12-11: "When we close AN EMPTY session, it should go away - if
we enter text in it, it should stay, but if has NO text, and NO history,
it should be auto deleted". Code: `desk/src/emptyclose.ts`, `drafts.ts`,
`store.ts` (`closeWin`, `emptyOnClose`, `closeEmpty`), `popout.ts`;
`internal/acpgw/closeempty.go`; dun's `internal/acp/deleteempty.go`;
dund's `DeleteEmpty` (`internal/dund/service.go`, `proto.DeleteEmpty`);
`harness.RemoveUnaskedSession` (`internal/harness/emptysession.go`).

- **The empty rule**, checked at every layer that knows a part of it, the
  agent last:
  - *the desk* (`emptyclose.notEmpty`): no user message, tool call or
    form in its log (sent from this desk, by another client, or replayed
    by `session/load`: a resumed session with history is never empty);
    no draft text or attachment in its message box in any window of this
    browser (`drafts.ts` keeps the text per session in localStorage, so a
    pop-out's page and a reload see it); no turn running, no question, no
    queued message; connected; and no other window of this desk shows it;
  - *the gateway* (`notEmpty`): no prompt or `user_message_chunk` in its
    log, no turn, no open question, no queued, held or steering message,
    no earlier conversation waiting to be given to a rebuilt agent, no
    agent terminal running; and no other desk attached;
  - *dun's dund* (`notEmptyLocked`): no user message sent to its engine in
    this dund's life (`session.asked`, set by every engine write of a user
    message), none in its transcript or an archive of it
    (`harness.SessionAsked`, the rule `PruneSessions` keeps by), no turn,
    question, job or sub-agent, no resume, queued or restored message, no
    schedule, and persist off.
- **When**: the last window showing it closes (its tab's ×, keyboard
  mode's q, a pop-out's ×, the phone's close: `store.closeWin`,
  `closeOnPhone`). A reload, a crash or a closed browser tab closes no
  window, so nothing is deleted: a session opened and left stays until a
  window of it is closed. A pop-out lets go of its session on the gateway
  (`_dunacp/session/leave`) before it closes, so the desk's close that
  follows does not count it as another desk.
- **The protocol**: the desk asks `_dunacp/session/close_empty
  {sessionId}`. The gateway answers `{closed: true, deleted, removed}`,
  `{closed: false, elsewhere: true}` (another desk has it: this desk lets
  go of it, and that desk's close decides), or `{closed: false, kept}`
  (it stays exactly as any closed window's session does). No
  confirmation: there is nothing to lose. The desk logs "closed empty
  session X; removed ..." to the console and says so in a toast.
- **dun's sessions are deleted**: dun's `initialize` offers
  `_meta["dun/deleteEmpty"] = {method: "_dun/session/delete"}`; the
  gateway asks it `{sessionId, ifEmpty: true}` (a stopped session is woken
  first). `dun acp` refuses while a prompt of its own runs, and asks dund
  `delete_empty` on a link of its own. dund decides under `session.mu`,
  the lock every engine write takes, so a prompt from another client
  racing the delete either reached the engine first (the session is
  asked, the delete refused) or is refused itself ("the session was
  deleted"); a used session is never deleted. Then dund stops the engine,
  removes exactly what the engine wrote at `session/new`: `<id>.jsonl`
  (claimed empty), `<id>.meta.json` (profile), `<id>.harness.json`,
  `<id>.timings.jsonl`, the `<id>.plan/` directory (and `forgetSession`'s
  sidecars, which an unasked session has none of); the engine removes
  `$DUN_HOME/run/<id>.person` as it exits; dund forgets the registry entry
  and its UI state. A session with a worktree of its own is refused (a
  worktree is a person's to discard). The gateway removes its own log.
- **Other agents** (claude, codex): closed as `session/close` closes it,
  the gateway's log removed; the agent's own transcript files are its
  own and stay.
- **Empty sessions from before**: `/sessions` leaves out logs with no
  message in them (and no live session) and counts them (`empty`); the
  session list offers **Clean up N empty sessions**, `POST
  /sessions/cleanup`, which removes those logs. dun's own empty
  transcripts were already hidden from dund's list and are pruned by dun
  (`PruneSessions`).
- **Tests**: `desk/src/emptyclose.test.ts` (draft text, sent text, loaded
  history, a running turn, a question, queued messages, a second window,
  a pop-out's page, drafts in localStorage),
  `internal/acpgw/closeempty_test.go` (deleted through the agent, a
  prompted session kept, the agent's refusal kept, another agent closed,
  the last of two desks deletes, a pop-out's leave, a stopped session
  woken), `sessions_test.go` (empty logs hidden and cleaned up),
  `internal/acp/deleteempty_test.go` (against a real dund),
  `internal/dund/deleteempty_test.go` (exactly its files; a transcript, a
  sent message, a turn, a job refused; a racing prompt never loses a used
  session), `internal/harness/emptysession_test.go`. Checked in headless
  Chrome against a gateway with a real dun: a new session closed is gone
  from the side bar, the list, the gateway's logs, dund's registry and the
  session directory; one with a draft is kept and reopens with it; one a
  prompt was sent in is kept; Clean up removes old empty logs.

## The side navigation (as built)

Its sections, rows, foot and tabs were replaced on 2026-12-15 by the
folding side bar (The side bar (as built), below); what follows is how it
was, kept for its reasons, and still holds for favorites (now Pinned),
removing, and the drawer's gestures.

Carl 2026-12-11: "mobile drawer and desktop collapsible sidenav". Code:
`desk/src/nav/` (`model.ts`, pure and tested; `SideNav.tsx`, one
component in both places; `Drawer.tsx`, the phone's; `nav.css`).

- **It draws signals only** (Carl 2026-12-12: "less is more, focusing on
  minimizing visual information to the bare essentials and signal
  providing"; docs/decisions.md "The side bar shows only signals"): names,
  one status dot, the current row in weight. No borders, boxes, card
  backgrounds, dividers, count chips or per-row icons; spacing and type
  weight group it. **Names flush with headings; status and actions share
  the right edge** (Carl 2026-12-12, variant 3): no indent and no dot
  gutter, so sessions, hosts, agents, windows and All sessions… start
  where their heading's text does; a row's status sits at its right edge
  on the name's line, and on hover or focus its actions take that place
  (the row never widens). In the phone's drawer, which has no hover, the
  status stays and a session's actions are its swipe and long press; a
  host's buttons and an agent's New session show beside it.
- **What it lists**: the sessions in three groups, then the windows and
  the hosts.
  - **Sessions, grouped** (Carl 2026-12-12: "the expected flow is having
    something like 100 sessions, 6 active, 3 favorite, 10 total recent",
    and "100 sessions wouldn't be active in the backend, they would be in
    the following states: active, waiting for user interaction, waiting
    for user, plan finished, working on plan (subagents active),
    archived, and deleted"; `nav/model.ts`, docs/decisions.md "The side
    bar's sessions in groups, by state"). Each session has one state,
    derived on the desk by `sessionState` (`session.ts`): **interaction**
    (a permission or question card waits), **plan-finished** (the turn
    ended with every plan entry completed), **working** (a turn runs),
    **plan-working** (a turn runs on a plan, an entry not done, or with
    subagents), **your-turn** (the turn ended, nothing asked) and
    **archived** (closed with a reason: Close…, `s.archived` or its host's
    row's `archived`). A deleted one (ended: its log is gone) has none.
    Each session is listed once, in the first group it belongs to, under a
    plain heading; an empty group is not shown; an ended one is listed only
    as a favorite, and an archived one in no group at all, Favorites
    included (it stays a favorite, and shows again once opened). The
    switcher lists archived ones last, dimmed.
    - **Favorites**: the sessions the person pinned (the row's menu:
      **Favorite**, **Unfavorite**, **Move up**, **Move down**), in their
      order, whatever their state. One that no longer runs (its host's log
      only, or not even that) is still listed, dimmed, and opening it
      resumes it (`session/load`). They are kept on the gateway that
      serves the desk (`GET`/`PUT /favorites`, `<home>/favorites.json`,
      `internal/acpgw/favorites.go`), so the desktop and the phone show
      the same ones; each keeps its host, agent, id, folder and title, so
      it shows when no host lists it. A change reads the list fresh, then
      puts it, so two devices do not undo each other. The hostless app
      keeps them in this browser.
    - **Needs you**: interaction, then plan-finished.
    - **Working**: working and plan-working. Where the agent says that
      subagents run (a running tool call whose input names one: Claude
      Code's Task tool, `subagent_type`), a quiet count after the name,
      "·2"; none for an agent that says nothing of the kind.
      Sessions another client runs (dund's, an agent's own) that ask or
      work join these two, by their host's word (asking, busy).
    - **Recent**: the desk's your-turn sessions, the most recently active
      first (by their host's log), `RECENT_MAX` (10) at most. A window
      open does not change a session's group.
    - **All sessions (N)…**, a quiet row after the last group: N is every
      session known (the desk's, the hosts' logs, the favorites) less
      those listed. It opens the switcher on sessions alone (every one,
      not the first few per host), which searches name, last message and
      folder. It replaced Previous sessions… and Running elsewhere: one
      way in.
    Each row is the session's name (its title, else its folder's name:
    `dun`, never its agent, host or first prompt) and at its right edge
    one dot for its state: amber while it waits on you, pulsing blue
    while it works, a red ring while it reconnects, none when idle; a
    loop's ↻ just before it. On hover or focus ⋯ (the row's menu: Open,
    Favorite or Unfavorite, Move up and down for a favorite, Remove from
    list and Stop loop for the desk's own, Close…, Delete…) and × (Remove;
    the desk's only)
    replace them. The current one's name is bold; a closed one's dimmer,
    an ended or not running one's faint. Under the name, as the side
    bar's setting says (`nav/snippet.ts`, kept in this browser; in
    Keyboard shortcuts and the System dialog, and the palette's `> Side
    bar, under each name: …`): **Names only**; **While active** (the
    default: under a session that waits on you what it asks, in amber,
    under one that works its last message; an idle one is its name
    alone); **Always** (every row's last message). The agent, host and
    folder are in the row's tooltip and label. A click shows its window,
    or opens a new one if it was closed. + (on the first group's heading)
    starts a new session like the focused one (else with this gateway's
    first agent) through the folder picker. No star on the rows: the
    Favorites heading is the signal.
  - **Windows**: the terminals, browsers, files and editor windows on the
    tiles, by title (their paths in the tooltip); a click focuses one.
  - **Hosts**: each host by name, a red ring only when it does not
    answer, at its right edge; its Terminal, Browser and MCP buttons
    replace it there on hover or focus. A host that does not answer is its
    name, a quiet "offline" and the ring: why (the error) is its tooltip,
    and its likeliest fix ("How to restart it") and Details… take the
    ring's place on hover or focus (in the phone's drawer, Details…
    alone, which has the fixes). Its
    agents are rows whose **New session** (on the right, on hover) opens
    the folder picker. ↻ asks for the hosts again (they are also asked
    every 15 s while the nav shows); the window icon opens the Hosts &
    agents window.
- **Desktop**: a rail left of the tiles, 248px expanded, 52px collapsed.
  Collapsed it is icons with tooltips: + (new session), the identicons of
  the favorites and of those that need you or work, with their state's dot at the
  corner (none when idle; a not running favorite's faint), All sessions,
  each window's kind, and the hosts at the bottom, a red ring on
  one that does not answer (a click expands the nav). The toggle at the top of the side bar toggles it, as do **Ctrl+B** (Cmd+B)
  and keyboard mode's **b**, outside a text box. In a terminal Ctrl+B
  stays the shell's (back a character, tmux's prefix), in a text box
  Emacs's (back a character), and in the editor with Vim on Vim's (a page
  up); Cmd+B, keyboard mode's b and the palette's `> Side bar` work
  there. Expanded or
  collapsed is saved with the desk (`sidenav`).
  Clicking in the nav does not take the keys from the focused tile (its
  mousedown does not focus); Tab reaches every row.
- **The hosts window is no longer opened by default**: a new desk opens
  empty, the nav and the empty desk offering a new session. It is still
  in the switcher, the empty desk's tools and the nav's Hosts header.
- **Phone**: the same component as a drawer from the left, over a scrim:
  the menu button at the left of the top bar opens it, and so does a
  swipe in from the left edge (the drawer follows the finger; it opens
  past a third of its width or on a flick). A tap on the scrim, Esc,
  Back, ×, or a swipe back to the left closes it, and so does anything
  done in it (a session, a window, New session, a terminal...). Rows are
  48px; the hover-only actions show. It is a modal dialog
  (`role="dialog"`, `aria-modal`) and takes the focus as it opens.
  All sessions… opens the switcher on sessions, as on the desktop.
  The overview, search and + are unchanged.
- **Tests**: `desk/src/nav/model.test.ts` (the sections from the store's
  state, the order, the new-session target, where the drawer settles).
  Checked in headless Chrome against a gateway with the fake agent: at
  1440x900 the first run (empty desk, no hosts window), a new session from
  the nav, a prompt's round trip, a terminal from the host row, the
  waiting and working badges, a closed session reopened from the nav, the
  focus staying in the tile, Ctrl+B, keyboard mode's b, the toggle
  button, the tooltip, a reload keeping it collapsed, keyboard mode
  and Ctrl+K; at 390x844 with touch the menu, a session tapped, the
  edge swipe (and a short one that springs back), Esc, the scrim, the
  swipe back, Back, Previous sessions, the overview and a round trip.

Not yet: dragging favorites into order (the menu's Move up and Move down
do it), Favorite from the switcher, renaming sessions there, and a
keyboard way into the nav other than Tab. Removing a session from the
list, the menu and the swipe: Removing sessions from the side bar, below.

### Removing sessions from the side bar (as built)

Carl 2026-12-11: "How do I get rid of old sessions? They crowd my menu
bar?"; "perhaps context menu on right click?"; "and a swipe left to
archive (exposes a confirm button)". Code: `desk/src/nav/SessRows.tsx`
(the rows, their question and menu, the swipe's pointer handling),
`nav/swipe.ts` (the gesture, pure), `nav/model.ts` (`lastActive`), `store.ts` (`releaseSessions`,
`restoreSessions`, the toast's button), `Toast.tsx`.

- **One word: Remove.** The ×, the menu's **Remove from list** and the
  swipe's **Remove** all do the same
  non-destructive thing. "Archive" was not used: nothing is moved
  anywhere, the session is simply no longer the desk's, and **End
  session…** stays the only destructive action.
- **What Remove does** (`store.releaseSessions`): the desk drops the
  session and closes its windows, and tells its gateway it lets go
  (`_dunacp/session/leave`, the pop-out's call). The saved desk no longer
  keeps it, so a reload does not bring it back. A toast says "Removed
  “title” from the list. All sessions… has it." with **Undo** for 6 s,
  which makes it the desk's again in its old place in the list,
  reattached (`session/load`), its window reopened if it had one.
- **What the host does with it.** The gateway keeps a session it holds
  until it is closed, the gateway restarts or its agent exits: a leave
  only detaches this desk (`session.detach`). Nothing new was needed
  there: the gateway already puts an idle session's agent to sleep after
  `idleMinutes` (30 by default; `stopIdleProcs`) and wakes it on its next
  use, so a released session costs a sleeping entry and its log. Its log
  stays, so `/sessions` lists it and the desk shows it under **All
  sessions…** (and Previous sessions in the session list); opening it
  there is `session/load`, which reattaches it with its history. It is
  never taken for one another client runs: those are dund's and an
  agent's own sessions the gateway does not hold or log, and the dedupe
  (`dundsessions.go`, `listed.go`) drops a dund or agent row whose id the
  gateway holds or has a log of; a released one is the gateway's on both
  counts. A turn that was running goes on, on the gateway.
- **Exceptions.** One with nothing in it (the empty rule, Closing an
  empty session) goes as closing its last window would: `close_empty`
  deletes it, and Undo leaves it gone. An ended one is only forgotten by
  the desk; there is nothing to tell its gateway.
- **Asks first** only while it works or waits on the person: "It is
  working. Remove it from the list? It keeps running on box; All
  sessions… brings it back.", as a choice list: Remove first, Cancel last
  and muted. The rest is undone with Undo instead of asked.
- **Close…** and **Delete…** in the menu finish a session (Closing,
  archiving and deleting sessions, below). Remove from list stays as it
  is: it only hides.
- **Where.**
  - **×**: on a row's hover or focus, over the end of the row (its
    badge), `aria-label` "Remove <title> from the list". Tab reaches it
    after the row. Not in the phone's drawer (the swipe and the long press
    are there).
  - **The menu**: right-click, a long press (550 ms, touch), Shift+F10 or
    the Menu key on a row, the collapsed rail's icons too: Open (Show),
    Favorite (or Unfavorite, Move up, Move down), Remove from list, Stop
    loop, Close…, Delete…. ↑ ↓ Home End move, Enter picks, Esc or Tab
    closes it and gives the row the focus back; a click outside closes it.
    From the collapsed rail, Close…, Delete… (and a Remove that asks)
    expand the side bar to ask in the row.
  - **The swipe** (touch, the drawer and the desktop's side bar): a
    swipe left slides the row to show **Remove** on its right; a tap on it
    removes. A tap anywhere else, a tap on the row or a swipe back closes
    it; one row is open at a time; however long the swipe, it only shows
    the button. The gesture is the row's only once it is clearly
    sideways (more than 10 px, more sideways than up or down), so a
    vertical drag scrolls the list. A leftward swipe on a session row is
    the row's, not the drawer's (the row stops the drawer's handler); a
    rightward one on a closed row, and any swipe elsewhere in the drawer,
    stay the drawer's, which still closes on a swipe left there. With
    reduced motion the row moves without the slide.
- **Remove N and the older fold are gone** (2026-12-12, with the
  groups): Recent's cap keeps the list short whatever the desk holds, so
  nothing needs folding or clearing in bulk; the rest are in All
  sessions….
- **Tests**: `desk/src/nav/swipe.test.ts` (the axis lock, which swipes
  are the row's, the offset, where it settles, a long swipe only
  showing), `nav/model.test.ts` (the groups),
  `nav/remove.test.tsx` (the store: windows closed, leave told and no
  session/close, the toast, Undo's order, reattach and window, an empty
  one deleted, an ended one; the rows: the ×'s label, asking while
  working, the row's click still opening, the menu by right-click,
  Shift+F10 and the Menu key, its keys and focus, Delete… confirming, the swipe showing Remove and removing only on
  its tap, one row open, a tap elsewhere and a swipe back closing, a
  vertical move and a rightward swipe left to the list and the drawer).
  Checked in headless Chrome against a gateway with the fake agent: four
  sessions; the × on hover removing one (its window closed, the toast
  with Undo); it under Previous sessions and not Running elsewhere,
  reopened with its history; the menu by right-click, Esc returning the
  focus, Shift+F10, End, Enter on End session… asking; Remove 2 after
  closing two windows, Undo putting them back in place and reattached; a
  removed one staying out after a reload; at 390x844 with touch, a
  vertical drag not swiping, a long swipe left showing Remove without
  removing and the drawer staying open, a tap on Remove removing, and a
  swipe on the drawer's head still closing the drawer.

### No header bar (as built)

Carl 2026-12-11: "header bar on desktop (switch to, domain, session,
closed) doesn't need to exist; session should be full height". The
desktop desk has no top bar; the side bar and the tiles take the full
height. What the bar held moved to the side bar's ends
(`desk/src/nav/NavEnds.tsx`, outside `SideNav.tsx`):

- **The side bar's toggle** and **Switch to…** (with the palette's key) are
  its first row; collapsed, both are icons at the top of the rail.
- **The foot**, expanded only and small: `dun-acp <host>`, the sessions'
  count (its list opens above it, beside the side bar), and, signed in
  with OIDC, the email and Log out. Collapsed, the rail's hosts stand for
  it.
- **The hostless app's marks** (the system, "development build", not
  admitted) were already in the side bar's Hosts section (`SystemNav`).
- The "Main" desk tab, a placeholder for several desks, went with the bar.
- The bottom hint bar stayed then; it went on 2026-12-12 (no standing
  help: Keyboard shortcuts has the keys). The phone is unchanged.

## The side bar (as built)

Carl 2026-12-15, on docs/mockups/sidebar.html: "Proposed, a lot" (commit
f751be86; aw4 issue i_1m9yk3j06dpjs5t5pvrxbc). It replaces the groups, the
foot and the Main / Projects tabs of the side navigation above; removing,
the menu, the swipe, renaming, Close… and Delete… are as they were. Code:
`desk/src/nav/` (`model.ts` the sections, pure; `tiers.ts` Active and
Recent, held, and Active's sort; `seen.ts` when each row was last seen;
`fold.ts` the folds;
`split.ts` the line; `SideNav.tsx`; `SessRows.tsx` the rows; `NavEnds.tsx`
the top row and the last line; `Drawer.tsx`; `nav.css`). The data is the
gateway's (The side bar's data, below).

- **No icon bar; named sections that fold**, as IntelliJ's do: a heading
  is a chevron, the name, its actions (on hover or focus) and a count.
  A click on it opens or shuts the section; each section's state is kept
  in this browser (`dun-acp.navFold`) and **nothing opens by itself**: a
  section that appears or fills is as it was left, else as it starts
  (open: Needs you, Pinned, Working, Waiting on others, Background;
  shut: Scheduled, Windows, Hosts). Recent is no section (a line in each, below); a fold
  kept for it before is ignored, and so are Your asks' and Tasks'
  (`yours`, `plans`: the sections went, docs/notes/desk-asks.md phase h).
- **The top row**: the hide toggle (Ctrl/Cmd+B as before; the edge still
  drags it wider, NavResize.tsx), **Switch to…** with the palette's key,
  and **+** (a new session like the focused one). The phone's drawer has
  Switch to… and + (it closes by the scrim, Esc, Back or a swipe). The
  side bar's settings are in the Keyboard shortcuts table, found in the
  switcher (by name, or ?), on the phone as on the desktop (Back closes
  it there).
- **No Asks entry** (Carl 2026-12-26: "I don't want the mode. I want the
  benefits of the mode to be tastefully folded into the desk."): the
  side bar's first row was **Asks**, a switch to the Asks view in place
  of the desk, on the laptop and in the phone's drawer; it, the view, its
  phone layout and the empty desk's Switch to Asks are gone, and
  **Overview** is the first row. A browser that kept the switch on
  (`dun-acp.asksView`) gets the desk. With something waiting, the empty
  desk says "N need you" and offers **Answer them one at a time** (the
  queue). What the view did that the desk did not is folded into the
  desk's own surfaces: an ask's tree under its row (phase c, above); the
  title bar's ask line (phase d, above; docs/notes/desk-asks.md
  phases d and g).
- **Usage & Cost**: above Needs you, beside **Overview**, a single
  row that is one click from the window in both places the side bar is
  drawn (the rail and the phone's drawer, which closes on the click):
  `store.openUsage` (`usage/UsageWin.tsx`, one window per host,
  `usage:<host>`; the desk's own host, else the first host, when none is
  named). At its top, the host's spend in the person's window
  (`/usage?kind=spend`): its total, by context (the folder the ask's log
  names), then ask (a root session), then chat, each line opening its
  chat. Folded under it, the window reads the host's `/usage` route
  (`usage/usage.ts` `fetchUsage`) for a session, a run (a turn) or a
  period, and shows the
  tokens and cost as the ledger reported them — a figure with no costed
  round reads "not reported", and a token count the route did not send
  has no row.
- **The sessions, at the top**, grouped by responsibility, the folder on
  each row (docs/product.md principle 12; docs/decisions.md "The side bar
  groups by responsibility"; `navModel`, `grouped.ts` `groupedNav`). One
  layout, no setting; each section a quiet tinted container (the theme's
  `--bar`; Needs you warmer while it holds anything), its name small text
  inside it, its rows flush with its padding, no border or indent:
  - **Needs you** (always shown): each session waiting on the person
    (its `activity` waiting: the agent's or the gateway's question) and
    each the ask layer says needs them (its AskView, or a queue item for
    it), in the order first seen, each with its act at the right
    (Review, Answer); each session whose plan has a tracked step on the
    person's move with no ask (dund's /plans, `move: "you"`;
    nav/waitsteps.ts), its line "step 3 waits on you · Pick the logo"
    and Open (the plan at that step) at the right; then the queue's
    items (asks, proposals, stale ask steps) whose session has no row
    there, then such steps whose session has no row ("site: Pick the
    logo", "step 3 waits on you"; a click opens the plan at it). An
    answered or unblocked item leaves at once (Carl 2026-12-27). Never
    capped. Its name is amber while anything waits.
  - **Pinned**: the person's favorites (kept on the gateway, as before),
    in their order, whatever their state; not drawn when there are none.
    A pinned row that needs the person is in Needs you as well; every
    other row is in one section. A row's pin (on hover) or its menu's
    **Pin** / **Unpin** puts one in or takes it out; **Move up** /
    **Move down** order them.
  - **Working** and **Waiting on others** are Active (principle 12,
    "Pinned, active, recent"; `tiered`, `tiers.ts`): every row that
    needs the person (shown in Needs you) plus the latest others not
    cleared, Active's count of them: 10 by default, a setting ("Active:
    the latest N sessions", `dun-acp.navActive`), one count for both.
    Waiting on others holds the rows that wait on another session, ask
    or step ("waiting on fix-login": the ask's wait, plans/askwait.ts,
    for an ask whose own run is idle; else dund's plan `waitingOn`), and
    shows while it has a row or a Recent; Working the rest (dun's move), always shown,
    its + (on hover) starting a session. While the bar is in use a row
    keeps its side of the two (`SplitHold`).
    - **Active's two sorts**, the person's pick: a quiet word after
      Working's name, "Working · **last seen**" (the default) or
      "Working · **last activity**", ordering both sections; a click
      picks the other, kept in this browser (`dun-acp.navSort`). Last
      seen is when the person last looked at the row: opened it, or had
      it as the focused window while the page was visible (`seen.ts`,
      kept in this browser, `dun-acp.navSeen`, the newest 500), or used
      it; a row not seen here is placed by its time when the bar first
      had it, so it does not move as it works. Last activity is when the
      session last did something (its host's last update) or was used:
      a row moves as it works. Either way Active is sorted again only at
      rest (below), or at once when the person picks the other sort; in
      use, arrivals take the top and one back from Recent by the count
      the end.
    - **Recent**: the rest, cleared (done; closed with Close…; an ask
      done) or past Active's count, **per section** (Carl 2026-12-27;
      principle 12): Needs you, Working and Waiting on others each end
      with one line, **Recent (N)**, N that section's whole Recent, no
      cap; none at 0 (nothing to open). Waiting on others with no row
      and an empty Recent is not drawn. Pinned has none. A session's
      tree has its own line, "N more", a fold in place ("A tree folds its finished items",
      above), not this window. No pane and no search on the bar
      (Ctrl+K is the search); All sessions · N went with the pane (the
      switcher, Ctrl+K, lists every session). Which Recent a row is in
      is `grouped.ts` `LeftFrom`: the section it was last seen in on the
      bar (a pinned row: its state's), else its state when first seen
      cleared (waiting on another: Waiting on others; else Working).
    - **The Recent window** (`nav/RecentWin.tsx`, `store.openRecent`,
      one per section, `recent:<section>`): a click on Recent (N) opens
      it as a tab, titled "Needs you · Recent". Its title line has a
      search at the right (a quiet underlined field, no box): by title,
      line (the ask layer's too) or folder (name or path), case aside;
      Escape or its × clears it; "None match." when none does. Its rows
      are the section's Recent, newest first by last update or the
      person's last use, whole, each drawn as the bar's row, with **Pin**
      and **Pull back** at its right. A click opens the row; Pin pins
      it (Pinned, off this list); Pull back puts it in Active as the
      newest (`tiers.touch`), in its state's section, and the oldest of
      the count goes to its Recent. The window reads the same model as
      the bar (`nav/bar.ts` `useBar`), so its rows are the line's N.
    - **Using a row** (opening it from anywhere, sending in it, answering
      its permission, or answering or withdrawing its ask from Needs you
      or a proposal's card: the answer's ask id is mapped to the ask's
      session, `plans.ts` askUsed) brings it back to Active as the
      newest; the oldest of the count goes to Recent. A closed one opened
      again is Active until it is cleared again.
    - **Nothing moves under the finger**: while the side bar is in use
      (under the pointer, or touched less than 10 s ago) a row stays
      where it is, but one that comes to need the person and one the
      person just used. Cleared rows, the count's moves, the split
      between Working and Waiting on others and the sort wait until it
      rests; drawn fresh (the drawer opened, the rail shown) it is at
      rest. The places are kept for the page's life.
    - An ended one (its log gone) is listed only when pinned. A closed
      pinned one is in Recent, not Pinned. Only the person's Remove or
      Delete takes a row off the bar.
- **A session's row**: its status icon (11px; 13px on the phone) in the
  heading chevron's column; its name, its title (cut by the row's width);
  its cost at the right ("$1.84"; an estimate
  says so in the tooltip). A row with no title of its own (an older
  session, an agent that skipped the rename, one read only from its
  host's log) is named by what it was asked: the three most telling
  words of the person's first message, in order, with question words,
  auxiliaries, articles, pronouns, prepositions and "please" dropped
  (its first three words when that leaves none; dun's notices, the
  rename nudge, instructions and anything tagged `[dun-acp]` skipped),
  or its ask's title; a real title wins, and the
  folder alone is the last fallback (nav/model.ts askedOf, askedShort,
  askrows.ts name); a row so named shows no line that only says that
  message again (the message itself, or a reply opening "You said
  “…”"; echoesAsked). Under them,
  from the icon's left edge, its
  line: its state first (nav/rowstate.ts: "asks you to approve",
  "question", "needs you", "waiting on fix-login", "running 4m",
  "scheduled", "idle", "done 2h", "stopped", "reconnecting"), then the
  ask's signal, else what it asks while it waits, "next run 09:00 · …"
  while scheduled, else the last tool call's `title_for_user`, else that
  call in plain words ("Edited tools.go", "Ran go test", "Searched for
  budget", "Read go.dev", "Updated the plan"; an unknown tool its name
  with spaces for underscores; tools/plain.ts), else its last
  message (a change of the person's its host has not confirmed takes
  that place, whatever the setting: "Approve · sending…" in italics, no
  act while it sends; refused, "Not done: approve · the step is closed"
  with **Retry** as the row's act; askrows.ts pending, from the desk's
  changes, model/changes.ts); and its folder last, at the right, muted, cut first with an
  end ellipsis (12 characters at most on the phone), "~" for the host's
  home, "dun · hz" where two hosts have a folder of that name (the host
  cut first); its hover title is the path and host. message. The search finds a row by this name too. On hover or focus **pin** and **⋯** (the menu) take the cost's
  place. The icons, by `activity`: amber ! waiting on you, an amber arc
  working (it turns; still with reduced motion), a part-drawn ring on
  a plan, a clock scheduled, a green check done, a plain ring your turn,
  a red × stopped; a red ring while it reconnects. Inside it, a dot
  while its sub-agents (any depth) work or wait: amber pulsing while
  they work, blue while one waits on you, pulsing blue when others still
  work; it takes the place of the icon's own mark, but for !, which
  stays (decisions.md "The plan sheet shows its sub-agents; the side
  bar's dot says they work"). Done and your-turn
  names are quieter; the current one's row is the selection colour; a
  pinned one that no longer runs is dimmed. The side bar's setting
  (`nav/snippet.ts`) says whether what it last did shows after its
  state: **Always** (the default), **While active**, **Never**; the
  state and the folder always show. Remove from list is in
  the menu and the swipe (no × on hover now).
- **The line that drags** (`split.ts`): under the sessions, a 1px line;
  dragged, the bottom is that tall (kept in this browser,
  `dun-acp.navSplit`), between one heading (28px) and the room less the
  top's least (72px); ↑ ↓ on it move it by 24px; a double-click gives the
  bottom back to its content (as tall as what it holds, half the side
  bar at most). Each half scrolls.
- **Docked below** (each section drawn only when it has rows, but
  Hosts, always). **No Your asks or Tasks** (Carl 2026-12-26, "Yes", to
  docs/notes/desk-asks.md phase h: at 1440x600 they and Hosts took half
  the bar): what the person asked is the Your asks window, opened from a
  chat's title bar ("Your asks N") and the switcher ("Your asks", "Your
  asks: the journal"); one of your asks opens as a chat, the ask the
  first item of its discussion's log (docs/asks.md "The ask's page is a
  chat"). A plan opens from its session's tree, the chat's details
  (Plan) and the switcher ("Plan: site Launch the beta", every open
  plan); the queue from Needs you, the title bar and the switcher
  ("Waiting on you, one at a time").
  - **Scheduled**: the hosts' `loops` (`useHostLoops`), as each host
    sent them: a clock, the session's name as its row names it (else
    dund's name, else what it sends), and when ("09:00", "Fri", "Dec 20",
    "idle, if <gate>"); its prompt, pace and gate in the tooltip; a
    click opens its session when the desk knows it.
  - **Background** (was Background jobs; The Background section, below):
    what runs on every host, from each host's `/background`; a gateway
    without it gives the running jobs (`s.jobs`, `_meta.dun.jobs`) of the
    sessions the desk holds, as the section listed them before.
  - **Windows**: the terminals, browsers, previews, files and editors on
    the tiles: their kind's icon, title and host.
  - **Hosts**: a dot (green up, amber with an update, grey offline), the
    name, a quiet word (its version, "update ready" which opens the Hosts
    window, "offline" whose why is the tooltip); its Terminal, Browser and
    MCP buttons (a down one's fixes) take the word's place on hover; its
    agents under it, "new session" on hover. It starts shut, as one
    line: each host's name and dot after the heading's name, "Hosts
    laptop ●", no count (phase h); the heading opens it, and
    the person's fold is kept. The heading's gear opens the
    Hosts & agents window (`store.openHosts`). The hosts are asked again
    every 15 s while the side bar shows; the ↻ went (the window has it).
- **The last line**: today's spend ("$6.05 today": the cost so far of
  every session active today, per currency; decisions.md "Today's spend
  is the cost of today's sessions"), then **Theme**, **Debug**, **Report a
  bug**. The install offer and, signed in with OIDC, the email and Log out
  show above it only when there are such. `dun-acp <host>` and the
  sessions' count went (All sessions · N).
- **Phone**: the drawer, the same sections, a 13px icon and the
  desktop's row spacing (a row is its text plus 2px a side, the 44px
  button floor lifted for its rows; Carl 2026-12-27); its hover-only
  actions show.
  **No panes and no line** (Carl 2026-12-26: stacked, they fit a phone
  at no split): the drawer's session area is one column that scrolls
  (`nav.css`, `.phone .pDrawer`): Overview, Usage & Cost, Waiting
  on you (Needs you), Pinned, Working, Waiting on others, each with its
  Recent (N), then the docked sections (Scheduled, Background, Windows, Hosts),
  then the last line. Folds are as on the desktop; nothing folds by
  itself. A split dragged on the desktop is kept but not used here.
- **Colours**: the side bar is the desk's `--panel` (it was a cool grey
  of its own), its hover and selection `--hover` and `--select`.
- **Tests**: `nav/model.test.ts` (the sections: Active by the count and
  Recent the rest, cleared and closed ones in Recent, Pinned in order, a
  waiting one only under Waiting on you and back once answered, every row
  listed, the tiers held, used, and held while in use; a row's fields,
  `whenText`, today's spend), `nav/sections.test.tsx` (the folds' defaults
  and memory, nothing opening by itself, the line's bounds and memory,
  Scheduled and Background jobs rows, the bottom drawn, the Usage & Cost
  item's one click in the rail and the drawer), `nav/groups.test.tsx`
  (at scale: 100 logs, the headings, Active's 10, Working's Recent (90)), `nav/tiers.test.tsx` (drawn: a cleared row held while
  the pointer is on the bar and moved 10 s after it leaves, fake timers;
  a row opened from Recent; the count's setting), `nav/grouped.test.tsx`
  (the grouped bar's recent rows and the count across folders),
  `nav/recentwin.test.tsx` (each section's Recent (N), 0 included;
  which Recent a cleared row lands in; the window's search, Pin and
  Pull back; every row of Recent in exactly one section's),
  `baseproof*.test.tsx` (Active and Recent with the ask layer absent and
  throwing),
  `nav/remove.test.tsx` and `nav/loop.test.tsx` (the row, its pin, its
  menu). Checked by eye in headless Chrome on a throwaway page with fake
  data (300x980 and the drawer at 390x844), not against a gateway.

## Asking the person: one choice list (as built)

Carl 2026-12-12: "Sameness is simpleness": every ask should look like the
agent's ask_user choice list. The desk had about eight ways of asking,
each with its own box, button row and order. Now there is one component,
`desk/src/forms/ChoiceList.tsx`, and every ask is drawn with it. The
design is the decisions.md entry "One choice list for every ask; in a
list the main action comes first".

- **The list.** The question in bold, with no "who" line, since the tile
  already says whose session it is. Under it, what the question is about
  (a command, a diff, a page's script). Then the answers stacked as
  full-width rows: a number key (1–9) on the left and the label; an
  optional muted detail line under a label; an optional "recommended" in
  plain green on the right.
  - No borders or boxes. Hover and the highlight are a background only.
  - The recommended answer, else the first, starts highlighted.
  - A click or its number answers at once. Enter picks the highlighted
    one, ↑ ↓ move it, and Esc cancels or skips ("Esc cancel" or "Esc
    skip" at the foot).
  - An optional free-text row: numbered among the answers ("Something
    else…", "Reject, and tell the agent…"), where Enter sends its words,
    or unnumbered under them (Close…'s "Note (optional)"). Digits typed
    there are text.
  - An optional footer, left of "Esc cancel": Close…'s "Review this
    session".
- **Order.** In a vertical list the main action comes first and is
  highlighted, so Enter takes it; Cancel, Skip and refusals come last, in
  muted text. Carl's primary-on-the-right rule still holds for buttons in
  a row, such as a form's Send.
- **Every kind**:
  - **Permissions** (`tiles/SessionTile.tsx` AskCard): the narrowest
    allow first, then the broader allow, then the refusals, muted; last,
    "Reject, and tell the agent…", which rejects (the agent's reject_once)
    and sends the words as the next message (`store.send`: steered into
    the turn, or held for its end). The command or diff stays above.
  - **Agent forms and dun's ask_user** (`forms/FormCard.tsx`): a single
    choice answers on a click, with no Submit; its custom answer is the
    "Something else…" row, second to last; Decline and Cancel became one
    last, muted **Skip**, which declines. A deadline is quiet text,
    "decides itself in 4:59 · then …". Multiple choice and forms with
    fields keep their fields, Send at the bottom right. Secrets are
    handled as before. dun's keys (`_meta.dun`, docs/acp.md "The choice
    list"; `askMetaOf` in `forms/form.ts`): `options[].detail` is each
    row's detail line (else a `oneOf` entry's `description`), the
    recommended one (`recommended`, or an option's `recommended: true`)
    starts highlighted; "Something else…" shows only when `freeText` is
    not false, "Skip" only when `skip` is not false (without it Esc
    cancels, which leaves dun's question open as text); "Question 2" when
    `index` is above 1 (there is no total); the countdown counts
    `timeoutSeconds` from when the desk first saw the form, else to
    `deadline`.
  - **```ask and ```quiz fences** (`markdown/MdForm.tsx`): one question
    with one answer is a list; the rest keep fields and Send. The widget
    message's "Send this message?" (`markdown/WidgetMarkdown.tsx`) is
    Send, then Cancel.
  - **Confirms**: the side bar's Remove (while working) and Delete…,
    Close… itself, the fork question (`SessionList.tsx` ForkAsk), the
    browser's window claim, named-browser, script and form-post questions and
    its named browser's delete, the port preview, and the pin banner's Continue
    or Not now. The action first, Cancel last and muted.
- **Answered.** Every kind folds to one line, "question · you chose
  answer" (`Answered`), which a click opens to the whole question again.
  A permission's line is the desk's own (an `answered` item); a form's
  is its `_dunacp/form_done` outcome ("skipped" for a decline); a fence's
  reads the message that answered it, a quiz's answers marked right or
  wrong. Nothing stays open.
- **The waiting signal** is the session's dot, not a box: the amber
  `.ask` box styles are gone.
- **Tests**: `forms/ChoiceList.test.tsx` (keys, Enter, Esc, a click,
  the highlight, the text row), `forms/asks.test.tsx` (a permission's
  order, its reject with words, ask_user's list, Skip and Esc, a form's
  Send, the answered line), `markdown/forms.test.tsx`,
  `close/close.test.tsx`, `nav/remove.test.tsx`.

## Closing, archiving and deleting sessions (as built)

Carl 2026-12-12: "100 sessions wouldn't be active in the backend, they
would be in the following states: active, waiting for user interaction,
waiting for user, plan finished, working on plan (subagents active),
archived, and deleted - when we close a session, we should be able to
cite the reason quickly." His choices: the review runs when the person
asks for it on close, its proposals land in a review session, and the
review uses the same agent as the reviewed session (the review session
was replaced on 2026-12-18 by two background reviews: The session
review, below). Code:
`internal/acpgw/archive.go`, `internal/acpgw/review.go`;
`desk/src/close/` (`close.ts`, `CloseAsk.tsx`), `forms/ChoiceList.tsx`,
`store.ts` (`closeSession`, `deleteSession`). The design is the
decisions.md entry "Close with a reason; review on request".

### Session states

A session the desk shows is in one of these states. The side bar groups
them (the grouping is its own change); the gateway gives what it needs:

- **Active**: a turn runs. **Working on a plan**: a turn runs with
  subagents.
- **Waiting for interaction**: a question (a permission, a form) is open.
- **Waiting for the person**: its turn ended; it is the person's turn.
  **Plan finished** is that, after a plan.
- **Archived**: closed with a reason (Close…). Its log stays, so it is
  searchable and resumable. `/sessions` rows carry `archived: {reason,
  note?, at, review?}`, and the live session hears it as
  `_dunacp/session_mark`.
- **Deleted**: gone from the gateway's record (Delete…).

### Close…

- **Where.** The side bar row's ⋯ menu, and the session list's Close… (it
  replaced End…). Both ask in the row. Where no row shows the session,
  the switcher's "Close this session…" (the focused window's) opens a
  minimal dialog with the same prompt.
- **The cascade** (6c; docs/sessions.md "The cascade"). A dun session's
  children by SpawnedBy, every level, close with it: the gateway has dund
  stop their engines first (`stop-tree`, as Stop all does), then archives
  each (`treeUnder` over dund's rows), for the same reason, no review, the
  note "closed with <id>". The prompt names them: "Close
  “A” and the 2 sessions it started (B, C) because…" (the host's model,
  `model/chain.ts` descendantsOf).
- **The prompt** is a choice list (Asking the person: one choice list,
  below): "Close “name” because…", then **Done, Abandoned, Superseded,
  Duplicate, Blocked**, stacked. One click on a reason closes, and so does
  its number key, 1–5. Enter takes the highlighted one; Esc cancels.
  - An optional one-line **Note** can be typed before the click.
  - **Review this session**, at the foot, is ticked by default for Done
    and Abandoned and unticked for the others. Until the person touches
    it, it shows the highlighted reason's default. When the person toggles
    it and then picks a reason, that choice is remembered for that reason
    (localStorage `dun-acp.closeReview`) and is its default from then on.
- **What it does.** The desk asks the gateway
  `_dunacp/session/archive {sessionId, reason, note?, review, title, cwd}`
  → `{archived, reviewing?, reviewError?}`.
  The gateway:
  - keeps `{reason, note, at}` in `<home>/archive.json`, beside
    titles.json and loops.json;
  - stops the session's dun_loop, since a firing would bring it back;
  - lets the session go: its desks hear `_dunacp/session_mark` with
    `archived` (another desk drops it too), what waited on it fails, and
    its own process stops. On a shared process the agent is sent
    `session/close`, which an agent takes as a detach;
  - keeps its log, so `/sessions` lists it with `archived`.
  The desk then drops it and its windows, and says "Closed “name” · Done."
- **Archived sessions** are in no side bar group: `sessionState` says
  archived (from `s.archived` or the host's row), and a favorite closed
  leaves Favorites at once (the desk marks its host's row before the next
  list) while staying a favorite, so it shows again once opened. Close…
  works on a row the desk does not hold too (a favorite, a host's row).
  In the switcher they come
  after the other sessions, dimmed, the reason first in the snippet:
  "Done · merged as #412 · the last message…".
- **Unarchive** is opening it. Opening an archived session from the
  switcher is `session/load`, which resumes it as any earlier session and
  clears its archive. `_dunacp/session/unarchive {sessionId}` does it
  without opening.
- **One way to finish.** End session… was folded into Close…: ending a
  session with no reason deleted its log, which lost the work it did.
  Close… keeps the log. **Remove from list** stays as it was: it only
  hides a session from this desk, which keeps running on its host.

### Delete…

- In the ⋯ menu, with a confirm in the row: "Delete “name”? Deletes the
  gateway's log, name, loop and archive of it, for good. The agent's own
  files (Claude Code's transcripts, dun's session files) stay." Delete
  first, Cancel last and muted.
- `_dunacp/session/delete {sessionId}`: the gateway ends the session as
  `session/close` did (its log and its `.mcp.json` go) and removes its
  entries in titles.json, loops.json and archive.json (and the favorites,
  this host's, in its `favorites.json`; a desk served by another gateway
  removes it from that one's list itself).
- **It never deletes the agent's own files.** Claude Code's transcripts
  under `~/.claude`, and dun's session files, belong to the agent; the
  agent's own session list may still show the session.

### Restarting a session's engine

Carl (2026-12-17): a turn stuck on a lost question, and the only way out
was ps and kill. In a dun session's ⋯ menu, **Restart engine…**, with a
confirm in the row: "Stops this session's engine and starts it again; the
conversation is kept, an open question is asked again." Cancel on the
left, Restart on the right. Only a dun session has it (its host's agent
says `kind: dun`).

- `_dunacp/session/restart_engine {sessionId}` → `{restarted: true}` or an
  error in dun's words, which stays in the row. The gateway runs the
  host's `dun session <id> restart` with the agent's command and
  environment, as it runs `dun sessions` (`restartengine.go`); dund does
  the restart (docs/sessions.md "Stopping, restarting, archiving and
  deleting sessions").
- The session's `dun acp` stays attached to dund through it. When the
  answer comes, the desk loads the session again (a reattach), and the
  re-asked question shows as any open question does.

### Bridges follow a dun update

Carl (2026-12-18): `dun update` replaced dun and dund moved its engines,
but the session's `dun acp`, started by the gateway, ran the old build
until dun-acp restarted; Restart engine leaves the bridge as it is
(decisions.md "Bridges follow a dun update"). Code:
`internal/acpgw/bridges.go`.

- **Older.** A dun agent's session process is older when the file it
  started from (real path, size, mtime, inode) is not its install's as the
  detection last verified it, or its initialize's version is not the
  install's. For the managed dun the install is the current version's
  folder; for any other, its file.
- **No move loop.** A process started from the install's file that says
  another version than the detection's makes the detection take it
  before the process is ready ("A session's process corrects the
  version"), so no look moves a session for a stale version. A session
  is moved toward an install (its file and version) once: when the move's
  new process still says another version (a wrapper that picks its build
  by working folder), it is not moved toward that install again; a new
  install moves it. Carl's box (2026-12-27): the wrapper `~/.local/bin/dun`
  was cached at the build it ran on Dec 16, each new process said the
  current one, and the session moved every 30 s, its MCP servers and the
  desk's chat reopened each time.
- **Moved.** The session's process is stopped and a new one started from
  the install; the session is loaded in it (session/load, so dund's
  session goes on; a rebuild from the log if the load fails) and pinned
  to it (its log header). Its desks get `_dunacp/session_restored` ("dun
  was updated: the session moved to dun v…") and reload it, as after
  Restart engine.
- **A move that fails goes back.** When the new build cannot start the
  session, the session is woken once more on the file it is pinned to,
  the build it ran; a prompt sent during the move waits for that wake and
  is answered there. Its desks get `_dunacp/session_restored` ("dun was
  updated to v…, but the session could not start on it (why): it went
  back to dun v…"). The why is one of "its process exited", "it refused
  to start", "it did not answer"; never the agent's own error. The
  session stays pinned to that build and is not moved toward the failed
  install again; a new install moves it. That mark is in the gateway's
  memory only: after a dun-acp restart the session tries the failed
  install once more, and gets one more note.
- **Only the managed dun can go back.** It keeps the previous version's
  folder. A dun that `dun update` replaced in place keeps its path, which
  now runs the new build: the way back fails too, and the prompt's error
  says both, the move's failure first ("dun was updated to v…, but the
  session could not start on it (why), and dun v… is no longer
  installed: …", the pin error's code and data). Found by TestManagedDun
  at load 96 (2026-12-31): the move's process exited and the prompt
  failed with "the agent exited", the session on no build.
- **Never mid-turn.** A session in a turn, one waiting on the person's
  question too, moves when its turn ends; the question is answered on the
  bridge that asked it (its prompt is that bridge's). The agent's own
  request open on the old bridge (a permission or form outside a desk's
  turn) holds the move too: it dies with that bridge. The gateway's own
  requests (a proposal, a loop's gate) do not: they are carried across
  the move, same ids, and the desk keeps the one it has (decisions.md
  "Open asks are carried across a restart"). A session asleep keeps its pin (its next wake is
  the pin's, "Sessions pinned to their install"). Other agents and
  agents.json's shared process are not moved.
- **When.** After every detection (`/agents` and `/updates` see a changed
  file once it kept still; a desk-started update and the managed dun's
  install re-detect); every 30 s while a dun session's process runs, which
  is how a `dun update` in a terminal is seen (dun does not tell the
  gateway); every 30 s while a row's probe failed transiently, which probes
  it again (a new dun whose first probe failed: the session moves when it
  verifies); and `POST /h/<host>/agents/follow {"id"}`, which detects and
  moves that agent's now, answering with `/agents`.
- **What the desk shows.** `/agents`' row has `bridges: {older, running,
  waiting}` while any of its sessions' processes is older. The host
  window's dun row says "running dun …dev.487; dun …dev.519 is installed ·
  Restart" (the versions from where they differ); Restart is the follow
  route. Nothing shows when none is older.

### The Background section

docs/desk-sections.md "Background" is the design; this is what was built
(Carl 2026-12-17). Code: `internal/acpgw/background.go`, `bgtrack.go`,
`pinned.go`; `internal/acp/jobctl.go`; `desk/src/background/`,
`desk/src/pinned.ts`, `desk/src/tools/JobView.tsx`.

- **The data**: `GET /background` (host-scoped: `/h/<host>/background`)
  → `{host, items, dund?: {up, error?}}`. Each item: `kind` (`engine`,
  `agent`, `job`, `call`, `task`), a stable `key`, the owner session
  (`agent`, `sessionId`, `cwd`, `owner` its name), `title` (what runs),
  `started`, and as its kind has them `state` (an engine's busy, asking,
  idle), `parent`, `step`, `dund` (a session of dund's the gateway does
  not hold), `job {id, owner}`, `call {id, name, kind, args}`.
  - engine: `dun sessions --all --json`'s running sessions (the listing
    /sessions makes, reused for 5 s), since their last event; a session
    the gateway holds is named by the gateway's id.
  - agent: a session dund hosts for a parent (its row's `parent`), and a
    held session's running call that starts a sub-agent
    (`rawInput.subagent_type`).
  - job: a held session's running jobs, as its `dun acp` last listed them
    (`_meta.dun.jobs`), each owner's (main, child N).
  - call: a held session's tool call running for more than 30 s
    (`bgCallMin`), while its turn runs; from when the gateway saw it start.
  - task: an owner the gateway runs for a plan step (tasks.go) with a
    running slot.
  A held session's jobs and calls are listed only while its agent's
  process runs. The gateway keeps them per session (`bgTrack`), applied to
  each message the session records, as the side bar's fields are.
- **The section**: in the bottom, where Background jobs was (its fold id
  `jobs`, so its open or shut carries over). Grouped by kind: Agents
  (engines, sub-agents, tasks), Commands (jobs), Tool calls; the kind says
  how it ends and how long is long, and the owner is on every row and one
  click away. A subheading only when two groups show. A row: the status
  icon, what runs, "owner · 4m" (the desk's clock, a second at a time).
  Read every 10 s while the page shows, and again (at most every 1.5 s)
  when the desk's sessions' activity or running jobs change.
- **A click opens it**: a job or a call in the tool window (its session
  held, attached, so the window follows it live; `store.openRunning`), an
  engine, a hosted sub-agent or a task as its session. On hover: Pin, the
  plan step (when the row works one and the desk has its plan), the owner
  session, and for an engine (or a hosted sub-agent of dund's) Stop
  engine, asked in the row: "Stop this engine? The conversation is kept;
  the next message starts it again." Cancel left, Stop engine right.
- **A job in the tool window** (`JobView.tsx`; the window's `job: {id,
  owner}`, call `job:<owner>:<id>`): run, `job #3` (and its owner when a
  child's), the command; its state, start and time, its step; Kill, when
  the job is the session's own and the agent offers `_dun/job/kill`; the
  command formatted as a call's (argfmt.ts) with Copy; the output, the
  log's end (`_dun/job/output`, the last 64 KB, "(the end)" when cut),
  read every 2 s while it runs, with Copy; its exit code.
- **Kill** is `_dun/job/kill {sessionId, jobId}` (docs/acp.md "Background
  jobs"): the engine's `/jobs kill <n>`, which ends the job's process
  group. A sub-agent's job is refused there: it is ended in the sub-agent.
- **A sub-agent's row** (a hosted sub-agent, not a call) has Stop in
  Stop engine's place, in two layers (Stop all, below): nothing under it,
  and Stop stops its turn (stop_engine, which for a sub-agent is an
  interrupt); something, and it asks in the row, Stop agent or Stop all.
- **Stop engine** is `_dunacp/session/stop_engine {sessionId}` →
  `{stopped: true}`, the gateway running `dun session <id> stop` as
  Restart engine runs `restart` (above); the id may be dund's own.
- **Pins** (`desk/src/pinned.ts`, `internal/acpgw/pinned.go`): `GET
  /pinned` → `{pinned: [{section, key, host?, title?, at?}]}`, `PUT`
  replaces it; on the gateway that serves the desk (`<home>/pinned.json`),
  so every device of the person's has them; the hostless app keeps them in
  the browser. Generic: a section's id and its own item key; the desk
  changes the list as read just now, as the favorites do. Background's
  key is `<host>|<item key>`. A pinned row stays at the top of the
  section; one no host lists any more shows dimmed, "ended", until
  unpinned.

### Stop all

Carl (2026-12-17): "Stop should have two layers: when you stop a session
or a subagent in desk, offer to just stop the agent, or all downstream
tasks (count them, subagents, and background tasks)." decisions.md "Stop
has two layers". Code: `internal/acpgw/stopall.go`, `internal/acp/
stopall.go`, `internal/harness/stopall.go`, `cmd/dun` (the `stop-all`
control); `desk/src/tiles/StopAsk.tsx`.

Since 6e no child runs in its parent's engine, and the engine's
`StopAll` stops no sub-agent (6f). A spawned child (a dund row whose
`spawned_by` is the session, `agent` 0) is in Background as an engine
row, not under its parent. dund stops them: Stop all runs `dun session
<id> stop-tree --json` (`proto.StopTree`, `internal/dund/stoptree.go`;
docs/sessions.md "Stop all").

- **Stop** (the square by the composer, and a sub-agent's row in
  Background) first asks the gateway what runs under the session
  (`_dunacp/session/downstream`, at most 2 s). Nothing, no answer, or a
  gateway without the route: Stop stops the turn as it always did
  (`session/cancel` with `_meta["dun/stopTurn"]`), no question.
- **Something**: an ask inline, under the conversation (in the row for a
  sub-agent), no dialog: "Running under this session: 2 sub-agents, 3
  commands and 1 tool call. Stop all also stops the sub-agents, kills the
  commands and ends the tool call." **Stop agent** on the left (focused:
  Enter takes the conservative one), **Stop all · N** on the right
  (primary). Escape closes it; so does the turn's end.
- **Stop agent** is today's Stop: the turn ends; a running command is
  handed off as a background job; sub-agents go on.
- **⌘↵ / Ctrl+↵** with nothing typed stops the turn alone, as before:
  the shortcut never asks.
- **Downstream** (`_dunacp/session/downstream {sessionId}` → `{count,
  agents, commands, calls, tasks, items}`): /background's rows
  (`backgroundMin`, every running call, no 30 s threshold) that are the
  session's: its jobs (each owner's, a hosted sub-agent's included), its
  running calls (one that starts a sub-agent counts as a sub-agent), the
  sessions it spawned, every level (dund's rows by `spawned_by` whose
  engine runs or that wait in the queue: sub-agents, with the jobs and
  calls of one the gateway holds), an older engine's sub-agents
  (`parent`) that are not idle, and the task owners the gateway runs for
  its plan's steps (`gwOwner.By` is its plan); then each of those
  sessions' own, as far down as they go, each row once.
  A sub-agent's session (`<parent>.<n>`) has its jobs (its parent's rows
  of owner `child n`) and its calls. Only what the gateway sees counts: a
  session it does not hold has no jobs or calls listed (Background as
  built), so its Stop does not ask.
- **Stop all** (`_dunacp/session/stop_all {sessionId}` → `{turn, agents,
  commands, calls, tasks, failed, message}`), in this order:
  1. the agent's `_dun/session/stop_all {sessionId}` (docs/acp.md "Stop
     all"), for an older engine's sub-agent its parent's with `agent: n`:
     the bridge stops the turn as Stop does, then the engine's `stop-all`
     control runs harness `StopAll`: the turn (interrupt, so the model
     starts nothing new); the session's commands, every job still
     running, those the interrupt just handed off and those in their
     grace, each process group killed and waited for; then the calls
     still running (`EndCall`). The notices these ends make (a killed
     job's) are asides: they ride the next turn and wake none, so nothing
     starts again behind it. The session's engine runs on;
  2. the sessions it spawned, every level: `dun session <id> stop-tree
     --json` (`proto.StopTree`), after its turn, which spawned them, has
     stopped. dund marks each stopped (none starts or spawns again), then,
     deepest level first, runs each running one's `stop-all` and stops its
     engine; its answer (`proto.StopAllResult`) lists their ids in
     `agents`, what their engines ended in `jobs` and `calls`
     (docs/sessions.md "Stop all"). A dund without `stop_tree` fails it,
     under not ended;
  3. each task owner of the session's plan, the same way, then paused
     (`plan_paused: stopped`, its turn bound off) so the queue does not
     start it again, and its process stopped (`StopOwner`).
  An agent without `_dun/session/stop_all` has its turn stopped
  (`session/cancel` with `dun/stopTurn`). Nothing is ended by pid from
  the desk or the gateway: dund and the engine do it.
- **The line**: the gateway records `_dunacp/session_stopped {sessionId,
  message}` in the session's log and sends it to its desks, a note in the
  conversation: "Stopped: the turn, 2 sub-agents and 3 commands." (a
  sub-agent: each session `stop-tree` stopped, or an older engine's
  in-process child). What did
  not end follows ("Not ended: job #2 … has not exited yet."). Again,
  with nothing left: "Nothing else was running." A second Stop all while
  one runs is refused by the bridge ("it is being stopped already") and
  listed under not ended.
- Tests: `internal/harness/stopall_test.go` (children first across two
  levels, every process group gone, a sub-agent's alone, the turn's
  command killed, not handed off; a second Stop all ends nothing),
  `internal/acp/stopall_test.go`, `internal/acpgw/stopall_test.go` (the
  counts with nested sub-agents, jobs, calls and a task; a sub-agent's
  own; Stop all through the parent; the task paused; the line; an agent
  without the method; the spawned tree counted and stopped by
  `stop-tree`), `internal/dund/stoptree_test.go` (every level and a
  queued one stopped, deepest first, the queued one never started; a
  spawn racing the stop refused or stopped; `stop` does not cascade), `desk/src/tiles/stopask.test.tsx`,
  `desk/src/background/background.test.tsx`.

### The session review

Carl (2026-12-18), on the review as it was (a session window started on
close): "it delays the closing of the session, and it creates a window
that takes a while to setup and outputs the review directly in the desk
system -- we should give it access to the review target session's
folder, and deny any other ask/access request"; "how do I submit those
reviews?"; "it's to be expected that these are both project and dun
reviews -- that's their purpose, perhaps we split up the review -- one is
reviewing the harness friction (dun mcp tools), the other is the project
and harness configuration friction". Two reviews he shared mixed the two:
one proposed an AGENTS.md workaround for a dun bug (`dunctl plan show`
and `$DUN_PLAN` disagree), the other found `dunctl rename` friction among
project items. decisions.md "Session reviews: instant close, two
background reviews, approve to submit".

**As built.** Code: `internal/acpgw/reviews.go` (the runs, the kinds,
the logs), `reviewrun.go` (the engine), `reviewprops.go` (the proposal,
the answer, the submission), `review_harness.md` (the harness review's
instructions, embedded), `review.go` (the lookups, the transcript);
`desk/src/plans/` (AskCard, AskAnswerBar, ProposalDoc, QueueView,
friction.ts: the harness review's report), `desk/src/debug/BugDialog.tsx`
(Report a bug, prefilled), `desk/src/background/`.

- **Close is instant.** With Review ticked, `_dunacp/session/archive`
  archives the session and answers `{archived, reviewing: true}` at once;
  the reviews start after, on their own goroutine. The desk says "Closed
  “name” · Done. Reviewing it in the background." No session, no window,
  nothing in the desk's chats.
- **Two reviews per close**, each its own engine, at once:
  - **harness**: friction in dun itself (its tools and MCP tools,
    dunctl, its prompts, the plan and ask machinery). Its instructions are
    dun's own (`review_harness.md`); its log is dun's,
    `<home>/reviews/harness.log` (the gateway's home), so friction that
    recurs across projects shows. It is told to describe dun problems
    without the project's names, paths and code; the gateway also takes
    the project's folder, its checkout's top and name (as a word, but
    "dun") and the home folder out of its text ("<project>", "~").
  - **project**: friction in the project and its configuration for dun.
    Its instructions are the project's (below) else the default, which
    says a dun bug is not the project's to work around; its log is the
    project's `.dun/reviews.log`.
- **The engine** (`reviewEngine`): a process of the reviewed session's
  agent the gateway starts for the review, with `DUN_ACP_REVIEW=<kind>`
  in its environment, in the session's folder, and of which the gateway
  is the only client. It is offered `fs.readTextFile` only (no write, no
  terminal) and no MCP servers (not the gateway's: no dunctl, no ask, no
  propose). The gateway answers every request itself:
  - `fs/read_text_file`: a path in the folder, or the transcript itself
    (symlinks resolved); anything else is refused;
  - `session/request_permission`: its reject option (else cancelled);
  - `elicitation/create`: declined;
  - anything else (`fs/write_text_file`, `terminal/*`, an extension):
    refused.
  Each refusal is logged; none reaches a desk. A dun agent's own tools
  do not go through the client, so dun bounds them itself:
  - **no exec** (`_meta.dun.exec: false`, the session's `dun --no-exec`;
    coordinator 2026-12-18: "the review must edit nothing"): it is
    offered no bash tool, and a call by any of its names (bash, exec,
    shell, run, terminal) is answered that this session runs no
    commands. So no dunctl and no sub-agent either: both start through
    exec. Exec could not be held read only instead: it does not run in
    an agentkit box yet (harness/sandbox.go), so the sandbox's mode for
    the tree does not reach it;
  - **the tree read only**: before the review's prompt it is told by its
    own allow-list that its tree is read only (`/file mode . read`, at
    session scope) and that the transcript may be read (`/file add
    <transcript> --no-index`). Each line's reply is that command's own:
    the text with its prompt's answer, else the first text after it (the
    bridge answers a command's prompt after slashWait, 3 s, and sends a
    later reply after the answer; acpgw holdReadOnly). The gateway
    checks the first reply says "is read only"; a dun that does not (one
    older than 2026-12-18, when cmd/dun's slash router passed only /file
    add and remove, and `--no-exec` came) is not reviewed: the log says
    "failed | this dun cannot be held read only for a review; update
    dun", and nothing is proposed. A slash prompt sent before the
    engine's command list has reached the bridge waits for the list, or
    the session's end, with no timer (internal/acp awaitCommands). Before
    2026-12-18 it went to the model as text; until 2026-12-28 the wait
    ended at 10 s, and under load the model answered "ok" in the
    command's place;
  - the stricter of the secure sandbox and the host's minimum, and no
    outbox.

  A question it would ask comes as a permission and is refused. Another
  agent's own tools are bounded only by what it asks the gateway. The run is
  one turn (20 minutes at most); the text the agent said in it is the
  review. Then its stdin is closed and its process stopped and waited
  for; closing the gateway stops the runs and waits for them.
- **Background** lists each run while it runs: kind `review`, "Harness
  review: <name>" or "Project review: <name>", under Agents. Its row
  opens nothing and has no owner link: opening the session would
  unarchive it.
- **Its prompt** is two blocks: the instructions (marked `dunacp/
  instructions`, kind `review`), then the contract, then the handoff: the
  closed session's name, agent, id and folder; the path, size and line
  count of the compact transcript the gateway writes to
  `<home>/reviews/<agent>/<id>.md` (the person's and the agent's messages
  and the tool calls, without thoughts or tool output; never pasted into
  the prompt); and its log's last 50 lines, or that it is the first.
- **The contract**, after either kind's instructions: the review only
  reads and asks no one; it answers with a line `Task kind: …`, then its
  proposals as a numbered list (a one-line title, then a few lines of
  what to change and why), or "No items.".
- **Only significant harness friction is proposed** (Carl 2026-12-18:
  "only include the harness problems if there is significant
  friction"). `review_harness.md` asks for an item only for a dun defect
  (a wrong result, a hang, a crash, a command that misbehaves), friction
  that cost roughly 10+ tool calls or several minutes, or friction the
  harness log holds from earlier reviews (with the log's own title), and
  for each item's text to begin with `Kind: defect|friction`, `Cost: …`
  (counted from the transcript) and `Recurs: yes|no`; lesser friction is
  listed too, with its small cost. The gateway checks it (`sift`,
  reviews.go): it takes those three lines out of the item into its
  fields, and proposes an item only when its kind is defect, its cost
  says at least 10 calls, 5 minutes or any hours, or it recurs: its
  title is in the harness log's last 2000 lines (whatever its Recurs
  said), or it says it recurs and the log is not empty. The rest are
  minor: a line each in the harness log, `| minor | <title> (<cost>)`,
  so a recurrence shows next time, and no proposal. The kept items are
  numbered again from 1; a review whose items are all minor delivers
  nothing.
- **The project's instructions**: the lookup is the subprojects'
  (`nearestText` in `projectsrun.go`): from the session's folder up, the
  nearest folder that has them wins, and within a folder
  `.dun/session-review.md` comes before a `## Session review` section in
  AGENTS.md, then CLAUDE.md. An empty file does not count. The project's
  log is the nearest `.dun/reviews.log` up from the folder, else at the
  top of the git checkout, else in the folder.
- **The default project review**, as the agent reads it:

    Review the closed session below for friction in this project and its configuration for dun. Read its transcript first.

    Identify:
    1. Churn: repeated failures, re-discovery, wrong turns, and what caused each.
    2. Hard-won research worth keeping.
    3. Whether the project's rules, docs, helpers and tooling (AGENTS.md, CLAUDE.md, .dun, scripts, make targets) made this task easy and obvious for its complexity.

    Read the review log first, and call out a task kind that recurs in it.

    Propose changes to the project: rules (AGENTS.md or CLAUDE.md), docs, a helper script or make target, its dun configuration (.dun), or a fix in the project. Prefer a generic helper for the task kind over a one-off note: if the session had to work out how to do a kind of task, make that kind easy and obvious next time. Friction in dun itself (its tools, dunctl, its prompts, the plan and ask machinery) is not this review's: another review covers it, so do not propose a project workaround for a dun bug.

- **What it found** is kept beside the transcript
  (`<home>/reviews/<agent>/<id>.<kind>.md`), and its log gets a line:
  `2026-12-18 | <task kind> | proposed | 1. <title>; 2. <title>` (or
  `none`).
- **One proposal per review**, or none when it found nothing: an approve
  ask in `/plans` (id `review:<hex>`, its own `session`), its artifacts
  the numbered items ("1. <title>", the item's text), `use` what approving
  does ("you read the report, edit it if you like, and send it with
  Report a bug", "applied on a new
  branch, review/<name>-<date>, by a session in <folder>", "filed in the
  project's tracker (…)"), `why` the review's text before its list, and
  `review: {kind, of, items: [{n, title}]}`. A harness review's items also
  carry `body`, `sort` (defect, friction), `cost` and `recurs`, its
  `taskKind`, and each artifact's text begins with "Defect. Cost: 14
  tool calls. First seen." (or "Recurs: in the harness log from earlier
  reviews."). The record is the
  gateway's, `<home>/reviews/proposals.json` (state); `GET /reviews` lists
  every proposal with what came of it. Deleting the session drops its
  proposals.
- **In Waiting on you** it is a proposal like any, headed "<folder>:
  Harness review of “name”, 3 items". Each item has a tick, all ticked;
  the primary on the right is **Approve**, or "Approve 2 of 3" with some
  unticked (none ticked: disabled). Reject and Discuss on its left (in
  the queue its pane is its discussion, as any proposal's). A harness
  review's primary is
  **Report to <label>** (the label from `/debug/info`), below.
- **The answer** is POST `/plans/answer`, the one answer path: `{id,
  approve: true, items?: [1, 3]}` (no items: all) or `{id, reject: true,
  note?}`; a number it does not have is a 400, a second answer a 404.
  Nothing is filed or applied before it, and nothing in the review's own
  text is read as an answer: "approved" in an item is only text.
- **Harness items are reported through Report a bug** (Carl
  2026-12-18: "if we wire this up to the report issue and only include
  the harness problems if there is significant friction", "Then after
  the review, we can offer the user to review and submit the friction
  report"; decisions.md "Harness review items go through Report a
  bug"). **Report to <label>** opens the desk's Report a bug form
  prefilled with the friction report of the items ticked
  (`desk/src/plans/friction.ts`): one report for them all, headed
  "Friction in dun, found by a harness review of a closed session (task:
  …)", each item its number and title, its cost line and its text; kind
  bug when one is a defect, else feature; the debug report and the
  screenshot not attached unless the person ticks them. The person reads
  it, edits it if they like, and sends it with the form's own **Report
  to <label>** (primary, right): it goes to the server that served the
  desk, `POST /debug/report`, through the same `bugreport.Handler` as any
  report (its scrub, redaction, rate limits; the person's words as
  written). Only then does the desk answer, `{id, approve: true, items,
  report: {issue, url?}}`; Cancel sends nothing and leaves the proposal
  open. One report a review reads better in the tracker than one an
  item (one issue to triage per session), and keeps a review well inside
  the form's 10 an hour. The gateway sends nothing and runs no command:
  a harness approval without `report` is a 400; with it, each approved
  item's outcome is the issue and its link the url, and the harness log
  gets `| reported | 1. <title> -> <issue> <url>` per item. With no
  tracker (`/debug/info` unavailable) the proposal says "Bug reports
  are not set up here" and its primary is **Copy** (the same report, as
  text); nothing is sent, and the proposal stays until reported or
  rejected. A review that failed (its engine did not start or answer, or
  a dun that cannot be held read only) has a log line too: `| failed |
  <why>`.
- **`session_review.harness_tracker` is gone** (one path). An old
  config.json that sets it is ignored: the gateway logs once that it is
  no longer read (`dunconfig.HarnessTrackerSet`), and nothing runs it.
- **Approved project items** are filed in the project's tracker when it
  names one, `.dun/session-review.json`'s `{"tracker": {"command",
  "dir"}}` (the nearest up; `dir` relative to that folder), the same way;
  else applied on the branch `review/<name>-<date>` by a session of the
  reviewed agent in the folder, titled "Apply review: <name>", which
  makes the branch, commits there and does not push or merge. It is a
  session like any: it writes in the folder, and what it asks goes to
  the person.
- **The outcome links back**: each item keeps its own (the report's
  issue and link; the project tracker's last printed line: an issue's id
  or link; "branch review/…"; or its error), and the log gets a line per
  report (`| reported | 1. <title> -> i_123 <url>`), per filing (`| filed
  | 1. <title> -> i_123`),
  per branch (`| applied on review/… | 1. <title>`) or for a rejection
  (`| rejected | <note>`).
- **Discuss is the items' one discussion** (Carl 2026-12-19: "Since a
  review is basically a proposal"; docs/asks.md "A review is a
  proposal"; `reviewdiscuss.go`, harness `discussreview.go`). A lazy
  spawned session (6e; the answer's `sessionId`), one per review, rendered by the desk's `ItemDiscussion`
  below the review in Waiting on you and in the ask in full. Its parent
  is the review's **host**: a session the gateway starts on the person's
  first message (or Discuss) in the reviewed folder, of the reviewed
  agent (else the gateway's first agent that offers `_dun/discuss`),
  with the review engine's bounds (`_meta.dun` exec false, outbox
  false, the review's sandbox; `/file mode . read` answered "is read
  only", else it is not used; `/file add <transcript> --no-index`),
  titled "Review: <name>", never prompted itself. Its id is kept on the
  review (`host`, `hostAgent`). The sub-agent `<host>.<n>` inherits
  those bounds: it reads the folder and the transcript, runs nothing,
  writes nothing, approves nothing. POST `/reviews/discuss {id, start}`
  → `{n, started?, agent, parent, sessionId, cwd, name}` (n 0: none yet;
  start false starts nothing; start absent is true, for a desk from
  before 2026-12-19, which opens `sessionId`, the sub-agent's chat). The
  gateway sends the host `_dun/discuss {review, item, start}` (item: the
  review as the gateway has it), loading the host first when it does
  not hold it. The person's answer ends it (`_dun/discuss {review, end:
  true}`): dismissed with no report. A review pending from before (no
  host; its discussion, if any, a session of its own) works the same:
  its old session stays an ordinary one (`discuss` is read, not
  written). Why the host and not the reviewed session: that session is
  archived, and loading it would bring it back; the review's engine is a
  process the gateway stops with its turn, no client of it a desk can
  attach to. The host is what the engine was, kept, with no turn of its
  own.
- **The decision is recorded on the review** in the one shape of a
  resolution (docs/asks.md "One wake for every resolution"),
  `resolution`: `[dun] the project review of “name” approved by you`,
  then `Items 1, 3 of 3, <what approving does>.`, or `rejected by you`,
  `Nothing of it is submitted.` and `Their words: "<note>"`. Its owner,
  the closed session, is told nothing.
- **Tests**: `cmd/dun/reviewnoexec_test.go` (the whole path: a real
  dund and dun behind the gateway; the review's model tries to write by
  bash, exec and the write tool, and the folder is unchanged; without
  `exec: false` it is not); `internal/harness/noexec_test.go`
  (`--no-exec`: no exec tool, any of its names refused, the read-only
  tree refuses the write tool); `internal/acp` (`_meta.dun.exec` is
  `--no-exec`; a slash prompt waits for the command list);
  `internal/acpgw/reviews_test.go` (close answers before any
  review starts, held at its start, with no review process started;
  Background lists both; the engines' processes gone after; the engine
  reads the folder and the transcript and is refused a read outside, a
  write, a permission, a terminal and a form, none of it reaching the
  desk; an empty review delivers nothing; the two kinds' instructions,
  logs and prompts, the transcript not pasted, the harness text with no
  project path or name; TestReviewHarnessReported: nothing reported
  before the person's report, a harness approval without one refused,
  the report through the gateway's /debug/report, then 1 and 3 approved
  by its ref, the review's own "approved" approving nothing, the
  outcomes and log lines, a minor item logged and not proposed, a
  second answer refused; TestReviewHarnessTrackerIgnored: the old
  setting logged once and nothing run; TestReviewHarnessOnlySignificant:
  only minor findings deliver nothing and are logged, one found again is
  proposed as recurring; the project apply on its branch, the project's
  tracker, Reject, the discussion: none before the person writes, one
  host held as the engine is, found again, ended on the answer, the
  resolution; TestReviewOldPendingKeepsWorking: a proposals.json from
  before, listed, an old desk's Discuss, approved by number, rejected);
  `harness/discussreview_test.go` (lazy, one per review, no exec and the
  tree read only inherited, no revision, dismissed with no report);
  `archive_test.go` (the archive, the
  lookup order, the log's place); `desk/src/plans/friction.test.tsx`
  (Report to <label> opens the form prefilled, Cancel sends nothing, the
  edited words are what the form's Report sends, then the answer with
  its ref; no tracker: Copy, nothing sent), `plans.test.tsx` (the ticks,
  Approve 2 of 3, the items sent, Discuss opens the queue at it),
  `queue.test.tsx` (no chat; its pane the discussion),
  `discuss.test.tsx` (the review's discussion through its host), `close/close.test.tsx`,
  `background/background.test.tsx` (the review row opens nothing).

## Pop-out windows (as built)

Carl 2026-12-11: "there should be a way to break a tab out into its own
window". Code: `desk/src/popout.ts` (tested in `popout.test.ts`), the
tile in `App.tsx`, `store.ts`'s `popout`/`popped` and `loadPopout`.

- **Any window** (session, terminal, files, editor, browser, hosts) pops
  out from its tile's ↗ button or keyboard mode's **o**: `window.open` of
  `/?win=<window id>`, named `dun-win-<id>` (popping it again reaches the
  same window), sized and placed as the tile. A blocked pop-up is a toast
  saying to allow pop-ups for the desk's address. An editor with unsaved
  changes asks to save first. Not on the phone.
- **The pop-out is the desk's own page** in single-window mode: it boots
  as the desk does (its own gateway calls and ACP connection, or in the
  hostless app its own relay tunnels from the device keys and system in
  this browser's storage: the relay takes many channels per mailbox), so
  it keeps working if the desk closes. It shows the one tile full size,
  with Bring back and × in its tab bar; no side bar, switcher or window
  mode, and narrow it is still a tile (never the phone view). It saves
  nothing: the desk is the desk's to save. Something it opens (a file a
  session links) opens on the desk. Back in it does nothing harmful (it
  has no layers, and no page before it).
- **The desk keeps the window in its layout**, its tab marked ↗ and its
  body "in its own window" with Show it and **Bring back**. A session
  stays attached on the desk too (its badges in the side bar go on); a
  terminal's client on the desk is dropped while it is out (two would
  fight over the shell's size) and reattaches with the scrollback when it
  is back.
- **Sync**: a BroadcastChannel (`dun-acp.popout`). The pop-out says
  `out` at start and to every `who`, `win` when its window changes (a
  terminal's shell id, a browser's id), `gone` on pagehide, `back` and
  `close` for its buttons; the desk says `who`, `back`, `close` and
  `ack`. The window as the desk had it is kept in localStorage
  (`dun-acp.popout.<id>`), which the pop-out reads and a desk starting up
  takes as out until shown otherwise.
- **Liveness**: on https or localhost the pop-out holds a Web Lock
  (`dun-acp.popout.<id>`) while it lives and the desk waits on it, so a
  closed or crashed pop-out frees it and the tile comes back; elsewhere
  (plain http on another address, no locks) the desk asks `who` every
  10 s and a pop-out that did not answer the last one is gone. A `gone`
  waits 2 s for the same window's `out` (a reload). The desk's own handle
  to the window (`closed`) is checked every second while it has one.
- **Bring back** from the desk closes the pop-out; from the pop-out, a
  desk that has it answers `ack` and the pop-out closes; with no desk
  open in this browser the pop-out becomes the desk (it loads `/`).
  Closed (×) on either side closes it on both.
- **Checked** in headless Chrome against a gateway with the fake agent:
  the side bar's ends (no header, the tile at the top, Switch to… and
  Ctrl+K, the toggle and its collapsed icons, the foot's sessions list,
  keyboard mode, 820px wide); a session popped out (one tile, its log, a
  round trip in it, Back), the desk reloaded while it is out, the pop-out
  reloaded, closed (the tile back with the pop-out's messages), window
  mode's o, Bring back from each side, a terminal popped out and back on
  the same shell, a blocked pop-up's toast; and in the hostless app (a
  relay, a paired host): a session popped out over its own tunnel, a
  round trip, closed and back.

## Dragging tabs (as built)

Carl 2026-12-11: "Dragging a tab should be able to move the tab to
another window or out of a window." Code: `desk/src/wm.ts` `moveTab`
(tested in `wm.test.ts`), `desk/src/tiles/tabdrag.ts` (where a drop
lands; `tabdrag.test.ts`), `desk/src/tiles/TabDrag.tsx` (the drag and
what it shows), the tab strip in `App.tsx`. Keyboard mode's H J K L still
move a whole tile.

- **Where a tab can go**, shown while it is dragged (a ghost of the tab
  under the pointer):
  - another tile's **tab strip**: before the tab whose half the pointer
    is in (a caret between tabs); its own strip **reorders**;
  - a tile's **body**: its middle adds the tab there (the body shaded);
    its edges (the outer quarter on each side) **split** the tile and put
    the tab in the new half (the half shaded, as VS Code and IntelliJ
    do). Its own tile splits only if it has other tabs;
  - the desk's **outer edge** (24px inside the left, right and bottom
    edges, 10px at the top where the strips start): a new full-height
    column or full-width row along that edge, 30% of the desk (window
    mode's H J K L at the edge make the same);
  - **out of the desk**: see below.
  Dropped where it changes nothing (beside itself, its own body's
  middle), nothing is shaded and nothing moves.
- **One layout step**: `wm.moveTab(layout, tab, target)` with a target
  of `{pane, index}`, `{split pane, side}` or `{desk edge side}`; pure,
  saved with the desk like any layout change. A tile left with no tabs
  goes (as closing its last tab does); the focus follows the tab, its tab
  active; a zoom ends. An unknown tile, a lone tab to its own tile's edge
  or the desk's only tab to an edge are no-ops.
- **Out of the desk** is the pop-out (popout.ts, above). Browsers say
  nothing about a pointer drag dropped outside the page, so: while a tab
  is dragged the **side bar becomes a drop zone**, "Drop here to open in
  its own window" (it is never a place for a tab, and it is towards the
  outside); and a mouse **released past the page's edge** pops it out
  too, the window opening where it was let go (the tab holds the
  pointer's capture, so Chrome keeps reporting the moves and the release
  outside the page while the button is down; checked in headless Chrome).
  A new window needs the click that asked for it (transient activation,
  about 5 s in Chrome): a drag held longer than that gets a small "Open
  in its own window" button at the top instead, which opens it with its
  own click (Esc or 10 s dismiss it). A tab already out shows its
  window.
- **Pointer events**, so mouse, pen and touch: a mouse or pen starts a
  drag after 5px (a click still selects; the tile's × is its own button);
  a finger by holding still 450ms (a long press), so a swipe is still a
  swipe. Esc cancels (keyboard mode does not see it). The phone has no
  tiles and no drag; a pop-out's own tab does not drag.
- **A moved session keeps its state**: its tile remounts in the new
  place, so SessionTile keeps, per session in memory, its draft, its
  attachments, whether it was at the bottom, its scroll position and the
  rows rendered, and the next tile for that session starts from them.
  The log is the store's (no reload). The same holds when another tab is
  shown in its place and back: before, a tile's session view was reused
  across its tabs, and a draft followed the tile, not the session.
  Terminals reattach with their scrollback as before; editors keep their
  buffers.
- **The tab strip** lets a long folder in the active tab ellipsize, so
  the other tabs and the tile's buttons stay in reach (they were pushed
  out of the strip, and could not be clicked or dropped beside).
- **Checked** in headless Chrome against a gateway with the fake agent
  (CDP mouse and touch events): a click still selects; reorder; a move
  to another tile's strip (its tile goes); a drop on a body's middle;
  a split by each edge; the desk's right edge; Esc; the drop zone (a new
  `?win=` target appears, Target.targetCreated); a release past the
  page's right edge; a drag held past 5 s (the button); touch: a swipe is
  not a drag, a long press then a move is; a moved session's draft,
  scroll and rendered rows (no session/load); the layout kept on reload.

## A tab's menu (as built)

Carl 2026-12-28: "Dun needs a context menu on the tabs -- rename, close,
etc." Code: `desk/src/tiles/TabMenu.tsx` (the items, what each calls),
`desk/src/forms/Menu.tsx` (the desk's one menu and its name field, also
the side bar rows' menu, nav/SessRows.tsx), the tab strip in `App.tsx`,
`tiles/TabDrag.tsx` (the long press). Tests: `tiles/tabmenu.test.tsx`.

- **Opens** on a right-click, Shift+F10 or the Menu key on a tile's tab,
  and on touch by a long press let go without a move (a long press then
  a move is still the drag, "Dragging tabs" above). It lists what
  applies to that window; an item that does not apply is left out, not
  greyed. ↑ ↓ Home End move, Enter picks, Esc or Tab closes it and the
  tab gets the focus back; a click outside closes it.
- **Three groups**, a gap between them, no divider; closing last:
  - **Rename…**: the tab's name becomes a field in place; Enter saves,
    Esc or a click away leaves, an empty or unchanged name changes
    nothing. A chat's tab renames its session on its host
    (`recent.ts` `renameSession`, the side bar's Rename… too). Any other
    window gets a label on this desk (`store.setWinLabel`, the window's
    `label`): desk state saved with the desk, not config; its title is
    the label from then on.
  - **Pin** / **Unpin**: a chat's tab; the side bar's favorites
    (`nav/favorites.ts`).
  - **Copy chat id** (a chat: its session id) or **Copy path** (a file,
    a files window, an HTML preview): to the clipboard, "Copied." Left
    out where the browser has no clipboard (plain http).
  - **Pop out** (`popout.popOut`), or **Show its window** for one
    already out; not in a pop-out.
  - **Maximize** / **Restore**: the tile's zoom, the tab shown in it.
  - **Move to the tile on the left** / **on the right** (`wm.neighbor`,
    then `wm.moveTab` to the end of that tile's tabs) and **Move to a
    new column** (`wm.placeTab` to the desk's right edge, as a drag
    there): each only when it changes the layout; a move arranges what
    is drawn (`wm.commit`), as a drag does.
  - **Close**, **Close other tabs** (this tile's), **Close tabs to the
    right**: each tab as its × closes it (`store.closeWin`): a chat's
    session keeps running.
- **Not offered**: a pop-out's own tab (it has no tile to arrange); the
  phone's recents (its windows are cards, not tabs; not built yet).

## The desk as an app (as built)

Carl 2026-12-11: "no install pwa on the client? I'd like to be able to
install it as an app on osx". The desk installs as an app (a PWA): its
own window and Dock icon on macOS, a home screen icon on a phone. Code:
`desk/public/` (the manifest and icons, copied to the desk's root by
Vite), `desk/index.html` (the links and metas), `desk/src/pwa.ts`
(tested in `pwa.test.ts`), the install row in `desk/src/nav/NavEnds.tsx`
and `Drawer.tsx`, the manifest's type in `internal/acpgw/server.go`
`serveDesk` (`TestDeskAppFiles`). Why each choice:
docs/decisions.md "the desk installs as an app".

- **The manifest** (`/manifest.webmanifest`): name and short_name
  "dun", `id`, `start_url` and `scope` all `"./"` (relative to the
  manifest, so the desk's root on whatever origin serves it: a gateway's
  own address or app.dun; the app is per origin, so each is its own
  app), display `standalone`, theme and background `#111318` (the
  desk's `--bg`), icons 192 and 512 (`any`: the dun man on a rounded
  dark tile with the macOS icon margin) and 512 `maskable` (full bleed,
  the man inside the safe circle). Served as `application/manifest+json`
  and `no-cache`, without the session cookie (a browser fetches it
  without credentials), like every desk file.
- **index.html**: `<link rel="manifest">`, `theme-color`, a 32px
  favicon, `apple-touch-icon` (180, opaque: iOS and Safari round it),
  `apple-mobile-web-app-capable`, `-status-bar-style` black (the
  tablet-sized desk has no safe-area padding at the top),
  `apple-mobile-web-app-title` and `application-name` "dun" (Safari's
  Add to Dock names the app from these, not from the page's title, which
  changes).
- **No service worker for the app.** Nothing about the API, websockets,
  `/h/`, `/preview/`, the relay or the loopback path changes: no request
  of the desk goes through one. A new desk is still found by
  `version.ts`. The one worker there is (`/sw.js`) is push only,
  registered when the person turns notifications on, at scopes no page
  is at ("Notifications" below).
- **The install offer**, in the side bar's foot (the phone: the
  drawer's foot), never a banner: where the browser fires
  `beforeinstallprompt` (Chrome, Edge, Android) the desk keeps the event
  (no mini-infobar) and shows **Install dun as an app**, whose click
  shows the browser's dialog; Safari 17+ on macOS, which has no prompt,
  gets the line **Safari: File → Add to Dock**; iOS (and an iPad that
  says it is a Mac) **Install: Share → Add to Home Screen**. Nothing
  once it runs installed (`display-mode` standalone, or iOS's
  `navigator.standalone`), after `appinstalled`, on Firefox, or on a
  Chrome that has not offered (already installed; or a plain-http
  address other than localhost, where nothing installs: put the gateway
  behind https, or use app.dun).
- **The badge**: the desk sets the app's badge (`navigator.setAppBadge`)
  to the number of sessions waiting on you (an ask or a permission,
  `status` "waiting"), and clears it at none; a pop-out leaves it alone
  (the badge is the app's, one for all its windows). Where there is no
  Badging API, or the page is not installed, nothing happens. Safari
  shows a web app's badge only once it may notify.
- **Titles**: the desk's window is titled by its focused window, a
  session by its title (else its folder) and agent, "Fix the build ·
  claude — dun"; a pop-out by its one window, "Fix the build · claude";
  nothing focused, "dun". So the Dock's window list and the window
  switcher tell the windows apart.
- **Pop-outs** are unchanged: `window.open` of `/?win=<id>` with the
  `popup` feature. From an installed app's window that is in scope, so
  Chrome and Edge open it as an app pop-up window (the app's title bar,
  no tabs or address bar), not a browser tab; in Safari's Dock app it
  opens a window of the web app. Drag-out from a tab is the same call.
- **Links to other sites** open in the browser: the desk's links already
  say `target="_blank"`; a capturing click handler gives `_blank` to any
  link to another origin that has no target, so none replaces the desk
  in the app's window. The relay's install.sh link opens in a new tab
  too.
- **Not done**: `window-controls-overlay` (the tabs in the title bar).
  macOS puts its window buttons over the top left, which is the side
  bar's toggle and Switch to…; it would need a drag region and a layout
  for the title bar's height. Standalone keeps the system title bar.
- **Installing on macOS**: in Chrome or Edge, open the desk (a gateway
  over https, or app.dun), then **Install dun as an app** in the side
  bar's foot, or the install icon at the end of the address bar, or ⋮ →
  Cast, save, and share → Install dun…; it opens in its own window, is
  in ~/Applications/Chrome Apps and Launchpad, and shows in the Dock
  while it runs (right-click → Options → Keep in Dock). In Safari 17+
  (macOS Sonoma or later), File → Add to Dock; it is then an app in
  ~/Applications with its own window and Dock icon. Chrome's app shares
  the browser's cookies, so it is signed in; Safari's keeps its own
  (Safari copies them when it is added), so sign in again inside it if
  it asks.
- **Checked** in headless Chrome 159 against a gateway with the fake
  agent: the manifest linked, parsed with no errors and its fields
  (`Page.getAppManifest`), its type, every icon loading at its size,
  **no installability errors** (`Page.getInstallabilityErrors`), no
  service worker registered and no response from one (CDP Network: the
  `/h/…/acp` websocket, `/hosts` and the rest from the network),
  `beforeinstallprompt` fired and the side bar's Install row, the
  titles, `setAppBadge(1)` when a session asked and `clearAppBadge` when
  answered, a pop-out (its title, Bring back); with `display-mode:
  standalone` (matchMedia, as an app window answers) no offer and a
  pop-out still working; as Safari 17 on macOS the Add to Dock line; as
  an iPhone the drawer's Add to Home Screen line. Headless Chrome has no
  `PWA` CDP domain, so installing and an installed window's pop-out were
  not driven; the pop-out's app window is Chrome's documented handling
  of a `popup` window.open from an app window.

## Notifications (as built)

Carl 2026-12-17: "Yep, go" (aw4 i_1ma15smpf3dcs4z8ee8smn, push.md).
The desk tells the person when something new waits on them, on two
levels; off until they turn it on. Code: `desk/src/notify.ts` (tested in
`notify.test.ts`), the row in `desk/src/nav/NotifySettings.tsx`, the
worker `desk/public/sw.js`, the gateway's `internal/acpgw/push.go` and
`internal/webpush`. Why: docs/decisions.md "Desk notifications".

- **The setting**: one row, **Notifications**, in the settings (the
  keyboard dialog's settings, and the hostless app's system panel): Off,
  **On (this device)** on the right, and **Show titles** under it once
  on. The browser's permission is asked from On's click, never on load.
  Kept in this browser (`dun-acp.notify`). Where it cannot work, one
  line says why: iOS not installed, a browser with no notifications, a
  site the browser blocks.
- **What waits on the person** (`KINDS`, one list on each side): an
  **ask** (a plan ask from
  `/plans`), a **budget** pause (a budget ask: `/plans`' ask rows say
  `budget`), and a **permission** (a session a permission or a form
  waits on: the desk's own sessions, and the side bar's rows that say
  `waiting` for those it does not hold). A session whose open ask is why
  it waits is the ask, not a second item.
- **The badge** counts the same: sessions waiting plus open asks, a
  session once when its ask is the reason (`badgeCount`).

### Level 1, while a desk runs

- A new item shows a system notification: "Waiting on you", its kind
  (and host, with more than one), or its title with Show titles; several
  at once are one notification ("3 things wait on you", "2 asks, 1
  budget pause").
- **Once**: the keys shown are kept in localStorage (`dun-acp.notify.seen`)
  and changed under a Web Lock, so a reload or a second desk window does
  not show one again; a notification's tag is its item's key, so a race
  replaces rather than doubles it. A key is forgotten when the desk knows
  the item no longer waits (its host's data read), so it is news if it
  waits again; and after 30 days. Pop-outs show none. While on, the
  hosts' asks and rows are read every 30 s even with no list showing.
- **A click** focuses the desk and opens the item: an ask's card in its
  chat (`openAsk`), a waiting session's window.
- Turning on marks what waits already as seen: no burst.

### Level 2, Web Push

- **Keys**: the gateway makes a VAPID P-256 key pair the first time it is
  asked, in its home: `push.key` (mode 0600, JSON with the private
  scalar), as it does `host.key`. No account and no registration with any
  push service: a subscription made with this public key is the contract.
- **Routes** (host routes: bare, at `/h/<host>/…`, through the hop and
  the relay's tunnels; gated like the rest):

      GET    /push/key             {key}: the public key, base64url
      POST   /push/subscriptions   {endpoint, keys: {p256dh, auth}, host, titles} → 204 (again: replaces it)
      DELETE /push/subscriptions   {endpoint} → 204

  Subscriptions are kept in `push/subscriptions.json` (0600, at most 64,
  the oldest goes), one per device and host; `host` is the gateway's name
  as that desk knows it, which the push names. An endpoint must be https.
- **Sending**: the gateway reads what waits every 10 s while a device is
  subscribed, and at once when a permission is asked. A new item is sent
  once (`push/seen.json` keeps what was, across restarts; the first read
  ever sends nothing), coalesced over 3 s into one push per device:
  RFC 8291 aes128gcm, a VAPID JWT (RFC 8292, ES256, `aud` the push
  service's origin, `exp` 12 h, `sub` dun's site), `TTL` one day,
  `Urgency: normal`, `Topic: waiting` (a newer push replaces one not yet
  delivered), a 10 s timeout. A 404 or 410 drops the device. dund not
  answering forgets nothing (its asks are not news again when it is back).
- **The payload**: `{host, counts: {ask: 2, budget: 1}, kind, open,
  waiting}`: counts and kinds of the new items, the newest to open
  (`ask:<id>`, `wait:<agent>/<sessionId>`), and how many wait in all (the
  badge). With Show titles, up to three titles (120 characters each).
- **What the push services see** (Google's FCM for Chrome, Mozilla's
  autopush, Apple's for Safari): when a push is sent, its size (one
  record, padded only by its own length, under 4 KiB) and the device's
  endpoint; never its content (encrypted to the device's key) and never
  the gateway's address beyond its IP. Off Show titles, the device's own
  notification says only counts and kinds, which is what a lock screen
  shows.
- **The worker** (`/sw.js`): push and notificationclick only, no fetch
  handler, no cache. A push shows a notification tagged as level 1 tags
  it and sets the badge; a click focuses a desk window (not a pop-out)
  and posts it the item to open, else opens `/?open=<host>\n<item>`,
  which the desk opens once its hosts are back. The gateway serves it
  `no-cache` (`serveDesk`), as the hostless app does (`DeskHandler`,
  the same files): every origin the desk is opened on serves its own
  worker, at its root.
- **One registration per host.** A subscription is bound to one VAPID
  key, and a registration holds one subscription; each gateway has its
  own key. So On registers `/sw.js` once per reachable host, at scope
  `/push/<host>/`: a path no page of the desk's is at, so the worker
  controls no page (nothing of `/h/…`, `/preview/`, `/relay/` or the API
  can pass through it, and it has no fetch handler anyway). Each host's
  key and subscription calls go to `/h/<host>/push/…`: on a gateway's
  desk through its hop to that host, in the hostless app through the
  host's tunnel. The pushes go from each host's gateway to the push
  service directly, never through the relay. A host added later is
  subscribed when the desk next sees it (where the browser allows a
  subscription without a click: not Safari, where turning On again does
  it). A host this device is subscribed on is left to its pushes: level
  1 does not show its items too.
- **Platforms**: Chrome and Edge (desktop and Android) and Firefox: both
  levels, in a tab or installed (Chrome on Android shows level 1 only
  through a worker, so there it needs push on). Safari 16+ on macOS: both
  levels, in Safari or the Dock app. iOS and iPadOS 16.4+: only in the
  installed app (Share → Add to Home Screen), both levels; in Safari the
  row says so in one line. The badge where the Badging API is (Chrome,
  Edge, Safari's installed apps once they may notify; not Firefox).

## Forms and session settings (as built)

### Forms

An agent asks for structured input with `elicitation/create` (form mode).
The gateway advertises `elicitation: {form: {}}` in the `initialize` it
sends the agent, and the desk advertises it to the gateway.

- **Routing.** Every desk on the session gets the request (above, An
  agent's question); the first answer wins and the others get
  `$/cancel_request`. The agent's own `$/cancel_request` (it withdrew the
  question) goes to every desk holding it. A desk that reattaches gets
  every open question again, so a reload shows an open form.
- **The log.** The gateway records `_dunacp/form` (`formId`, `message`,
  `requestedSchema`) when asked and `_dunacp/form_done` (`formId`,
  `action`: accept, decline, cancel, withdrawn or error, and `content`)
  when settled, and broadcasts both. A replay shows each form as a line,
  "Asked: … → answer"; a settled form is never asked again.
- **Secrets.** A field with `writeOnly`, `format: password`,
  `_meta.secret` or `_meta.dun.secret` is a password input. Its value goes
  to the agent and nowhere else: the log records the field's name under
  `secret` and drops the value; the desk's store, its local storage and
  the console never hold it.
- **Fields.** string (text; email, uri, date and date-time inputs), enum
  or titled `oneOf` (radios up to six choices, a select past that),
  number and integer, boolean (a checkbox), and arrays of enum or `anyOf`
  (checkboxes). Required fields have a marker; defaults are filled in;
  the desk checks required, lengths, ranges and patterns before sending.
  Any other kind is asked as text with a note saying so.
- **The custom answer.** A string field marked as JetBrains Air marks
  it (`_meta._askUserQuestionCustomAnswer` or
  `_meta.jetbrains.air.customAnswer`; dun's "Other") is the "Something
  else…" row: for a single choice its words are the answer; for a multi
  choice both are sent.
- **Keys and buttons.** A single choice is a choice list (Asking the
  person: one choice list, below): a click or its number answers, Enter
  takes the highlighted one, Esc and the last row, Skip, decline. A form
  with fields or several picks has "Esc skip" on the left and Send on the
  right; Enter sends.

### dun's asks: the rendering contract

dun (`internal/acp/elicit.go`) sends a `dunctl ask` as a form with
`_meta.dun`: `agent`, `question`, `seq` and `index`, `recommended` (the
recommended choice, at most one), `options` (per option `{value, detail?,
recommended?}`), `freeText`, `skip`, `multi`, and, with `--timeout`,
`deadline` (RFC 3339), `timeoutSeconds` and `onTimeout`. The keys and
what each answer sends back are in docs/acp.md "The choice list": the
desk's one choice list (Carl 2026-12-12) reads those names.
For an editor that reads only the schema it also writes what it can into
the text: the field's title names the recommendation ("Choose one
(recommended: A)"), the default is the recommendation, the message starts
"Question N: " from the second ask of a prompt, and a deadline adds
"Answer within 2m (by 15:04 UTC); after that the question closes and dun
decides without your answer."

| Row | The desk (desktop) | The desk (phone) | An ACP editor (schema only) |
| --- | --- | --- | --- |
| 1. One choice, one recommended | radios; a "recommended" badge on it, preselected | the same, full-width rows | the title names it; it is the default |
| 2. No recommendation | no badge, nothing preselected | the same | plain title, no default |
| 3. Several, several recommended | checkboxes; a badge on each recommended one, all preselected | the same | the title names them; they are the default |
| 4. Typed words | a text field | the same | a text field |
| 5. "Other…" | an entry that reveals and focuses the text field; typed words replace a single pick | the same; the card keeps its buttons in sight | a separate "Other" text field (its description says it replaces the choices) |
| 6. A timeout | a countdown in the header and what happens at the deadline | the same | the deadline and its outcome in the message |
| 7. Several asks in a prompt | "question 2" beside the asker | the same | "Question 2: " in the message |
| 8. Who asks | "dun asks", and the session's name and host | the same | "dun asks" as the schema's title |

Notes on the rows:

- A sub-agent's `dunctl ask` goes to its parent as a notice and never to
  the person, so the asker is always the session's dun; `_meta.dun.agent`
  is there for an agent that does pass them on.
- A multi answer goes back to dun joined with ", "; the harness splits
  picks one per line (`splitPicks`), as from the TUI.
- The token rules are unchanged: an ask is posted only from inside its
  session.
- An editor cannot show a badge, a live countdown or an "Other…" entry
  that reveals a field; it gets them as text. Titled `oneOf` is not used,
  as editors' support for it is unverified.

### Session settings and usage

- **Config options** (`configOptions` from `session/new` or
  `session/load`, and `config_option_update`) render by category: `model`
  and `thought_level` behind the message bar's weight icon (the model a
  type-ahead, thinking a choice list; the agent's other options after
  them); `mode` and dun's `_turn_cap` behind its done-when check (The
  composer's bar). dun's mode shows an amber dot and "The next message
  you send is the goal" while `_meta.dun.goalPending` says the goal waits
  for the next prompt. With no `mode` option the old modes
  (`session/set_mode`) are in the done-when menu.
- **Setting** goes through `session/set_config_option`; the picker
  changes at once and shows a spinner until the answer (a model switch can
  take minutes). An error reverts that picker and shows a toast. The
  gateway turns a successful set (or `set_mode`) into a
  `config_option_update` (or `current_mode_update`) for the session's
  other desks and its log, and keeps the session's options current, so a
  desk attaching later sees them.
- **A reopen** (the gateway opens a session again on a new bridge: a
  restart, a move to a new build, a wake) replaces the session's options
  with the new bridge's: each key its session/load (or session/new)
  answer has replaces the saved one, an answer without `configOptions`
  leaves them. A `config_option_update` the bridge sends before that
  answer is the newer list and wins over the answer's. When the options
  changed, every attached desk and the log get one
  `config_option_update` with them, before the desks' messages that
  waited for the reopen. A cold engine's answer has the provisional model
  option; its full list follows as the bridge's `config_option_update`,
  which goes to the desks as any other. The menu a desk shows is the list
  the session takes.
- **Usage** (`usage_update {size, used, cost}`): a context meter (green,
  then amber from 70%, red from 90%) and the cost, "≈" when
  `_meta.estimate`. It is in the message bar just before Send (the percent
  over the tokens and cost; the percent alone on a narrow bar, then in
  its ⋮ menu: The composer's bar); on the phone also a ring round Send,
  and tapping the session's title opens a sheet with the usage and the
  settings. The side bar's tooltip for a session adds the cost. Usage is
  in the log, so a reload shows it.

Tests: `internal/acpgw/forms_test.go` (two desks and first-wins, a
reattach, a withdrawal, an error waiting for another desk, redaction on
disk and in the replay, settings set, updated, refused and slow, usage in
the replay), `internal/acp/askcontract_test.go` (a test per row),
`desk/src/forms/form.test.ts`. A headless run at 1440x900 and 390x844
against a gateway with the fake agent (its "form", "formall",
"formmulti", "formwithdraw" and "config" prompts) and against dun
checked each row and setting on 2026-12-11.

## Forms in Markdown (as built)

Carl 2026-12-11: "Forms in markdown! See flowdown?" An agent that writes
Markdown can ask with a form in its reply, without the protocol:
[flowdown](https://github.com/localixai/flowdown)'s fences, the
`ask` one (```` ```ask ````) and the `quiz` one (```` ```quiz ````), and
its Generative Markdown widgets. Agents may
use them in any session on the desk (a client that is not the desk shows
the fence as code, which still reads as a list of choices).

**How it relates to ACP's forms.** Elicitation (above) is for questions
an agent asks through the protocol: the turn waits for the answer, the
answer goes back as the request's result, and secrets never reach the
log. A form in Markdown is for any agent that writes Markdown: it is part
of the reply, the turn has ended (or goes on), and the answer is the
person's next message, plain text in the log. Nothing secret belongs in
one.

### Syntax

- ```` ```ask Title ```` holds a list: one pick by default; `- [ ]`
  items for several; `- [x]` picked to start with; `- Other: ___` (or
  `- ___`) a choice with the person's own words; a list of one `- ___`
  is a typed answer. `## Headings` make several questions in one form;
  words between a heading and its list are the question's text
  (Markdown). `{#id}` after the title names the form.
- ```` ```quiz Title ```` is the same with the right answers marked
  `- [x]`: one marked is one pick, several marked several picks, every
  item marked a typed answer (the items are the accepted answers). Words
  after a list explain the answer, shown once answered.
- A fence with no list stays code. ```` ```cards ```` (flash cards) is
  not drawn: it stays code.
- Generative Markdown: `<state name="" langs={[]} />`, then
  `<form onsubmit={send("My answers", { name, langs })}>` with
  `<input bind label>`, `<textarea bind>`, `<checkbox bind value>`,
  `<radio-group bind>`/`<radio value>`, `<switch>`, `<slider>`,
  `<button submit>` and `</form>`; layout (`<card>`, `<row>`, `<col>`,
  `<grid>`), figures (`<metric>`, `<progress>`, `<chart>`),
  `<let x={…} />`, `{expression}`, `{#each}`/`{#if}`, and
  `<button onpress={…}>` with `set`, `toggle`, `push`, `send` and
  `app.copy`. Tags are lowercase and unindented, at the start of a line.

### How the desk draws them

- **Keep react-markdown, add flowdown where it is needed** (route (a) of
  two; docs/decisions.md). A message without forms renders as before. An
  ```` ```ask ````/```` ```quiz ```` fence reaches the desk's `pre`
  handler (`markdown/Markdown.tsx` `Fenced`), which loads
  `markdown/MdForm.tsx`: flowdown's `/quiz` reads the fence into its
  model (questions, choices, blanks, the key) and the desk draws it with
  the elicitation form's classes (`forms/forms.css`): one question with
  one answer as a choice list, a click answering; several questions or
  picks as fields, Send on the right; on the phone, 44px rows. Answered,
  it folds to one line (Asking the person, below). The question's own words, the intro and
  the explanations are cut from the fence by flowdown's positions and
  drawn by the desk's Markdown. A fence still streaming shows "being
  written…" and takes no answer until it closes (`fences.ts`
  `tailFence`).
- **Widgets.** A message with a widget tag at the start of a line
  (outside code; `fences.ts` `hasWidgets`) is drawn by flowdown's
  `<Markdown>` with the widgets extension (`markdown/WidgetMarkdown.tsx`),
  and the desk's own links, images, code blocks, diagrams, tables and
  ask/quiz forms passed in as its components; `html={false}` (raw HTML
  is dropped, as react-markdown shows it as text), no coloured words.
  flowdown's `widgets.css` is used with its colours set to the desk's.
- **Lazily.** MdForm (10.5 kB, 4 kB gzipped) and flowdown's parser
  (32 kB, 13.6 kB) load on the first form; WidgetMarkdown (116 kB,
  42.9 kB, plus 16 kB of CSS) on the first widget message. The main chunk
  grew 2.6 kB (582.5 → 585.0 kB; 180.6 → 181.6 kB gzipped).

### How an answer returns

- **The answer goes as the person's next message**, through the
  same path as the message bar (`store.send`): at once when the agent is
  idle, queued (steered into the turn, or held for its end) while it
  works. The log shows it as the person's message:

      Answers to "Which database?":
      - Which database?: Other: DuckDB

  The list is flowdown's `answerText` (a quiz adds "(right)"/"(wrong)");
  the heading names the form by its title, else its first question.
- **Answered is read from the log** (`markdown/answers.ts`): a form is
  answered when a message the person sent after it (or one queued) holds
  its heading; the lines are read back into the picks and words, so a
  reload, a replayed log, or the phone shows it read-only with the same
  choices, and a quiz with its marks and explanations. A later agent
  message asking the same form again ends the search, so each copy has
  its own answer. Nothing is recorded besides the message itself.
- **A widget's send** is shown first ("Send to fake, as your next
  message", the exact text, Cancel left, Send right); Send sends it as the
  person's message: the `send` text, then a line a value
  (`- name: dun`, a list joined with ", "). Cancel sends nothing and
  draws the form again with its values. A sent widget message is drawn
  inert with the values it had, recorded on this desk in local storage
  (by the session and the message's text): the agent writes the send's
  text, so the log cannot name which widget a message came from. Another
  desk shows it open.

### The policy for widgets

flowdown evaluates its own expression language (no `eval`, a step
budget) and calls the host for three kinds of event; the desk's policy
(`markdown/widgets.ts`):

| Event | Verdict | What happens |
| --- | --- | --- |
| `send` | ask | shown to the person, sent as their message only on Send |
| `state` | allow | the values stay in the page; nothing leaves it |
| `action` | deny, but `copy` | `app.copy(text)` writes the clipboard; any other `app.*` is dropped before it reaches the desk |

No network and no script: links and images go through the desk's own
(web links open in a new tab on a click, images are links), raw HTML is
dropped, and flowdown's HTML parser, math and mermaid are not loaded.

### The Markdown forms note

A draft for the session-instructions route (being built separately): the
text an agent is given so it knows the desk draws these.

> The person reads your replies in dun-acp's desk, which draws forms in
> Markdown. To ask a question with choices, write a fence:
>
> ````
> ```ask Which database?
> - Postgres
> - SQLite
> - Other: ___
> ```
> ````
>
> One pick by default; write `- [ ] item` lines for several picks; `- ___`
> alone asks for typed words; `## Headings` make several questions. A
> ```` ```quiz ```` fence is the same with the right answers marked
> `- [x]`. The person's answer comes back as their next message:
> `Answers to "Which database?":` and a line per question. For a form of
> fields, write Generative Markdown: `<state name="" />`, then
> `<form onsubmit={send("My answers", { name })}>`,
> `<input bind="name" label="Name" />`, `<button submit>Send</button>`,
> `</form>`, tags unindented. The person sees and confirms what is sent.
> Do not ask for secrets this way; a question the turn must wait on is
> asked through the protocol (elicitation) instead.

### What flowdown could not do

- Its quiz React parts are drawn only inside its own `<Markdown>`
  renderer and look like flowdown, not the desk; the desk uses its model
  (`readForm`, `answerText`, `grade`) and draws the form itself.
- Its remark plugin (`/remark`) is the dialect's callouts and containers,
  not the quiz or the widgets, so react-markdown cannot draw them through
  it; widgets need flowdown's renderer.
- A widget `<form>` marks itself sent on submit whatever the host's
  policy says; the desk draws it again when the person cancels.
- `onSend` gets the text without the data (`onEvent` has both).
- Its quiz steps one question at a time by default; the desk shows every
  question at once with one Submit, as its elicitation form does.

Tests: `desk/src/markdown/forms.test.tsx` (a fence becomes a form, a
fence without a list stays code, a streaming fence waits, the answer
message and reading it back, answered from the log with the picks, a
quiz's marks, the log window, widgets found outside code only, a widget
message drawn with the desk's code and links, the policy, the send's
text). A headless run at 1440x900 and 390x844 against a gateway with the
fake agent (`echo` of each kind) checked an ask with Other, a quiz with
several right and a typed answer, a widget form with Cancel and Send,
actions (`app.open` denied, state kept local), an answer queued
during a turn, a reload, and an answer on the phone, with no console
errors, on 2026-12-11.


## MCP, mcpx and rules (as built)

The design is decisions.md "dun-acp: MCP servers for any agent, inline
or mcpx, at global, project and session scope". What was built, and where
it differs:

### Scopes and the config

- **Three files, all in the gateway's home** (mode 0600, written
  atomically; `internal/acpgw/mcpconfig.go`):
  - global: `mcp.json`, this host's, for every agent's sessions;
  - project: `mcp-projects/<sha256(folder)[:8]>.json`, with the folder in
    its `path`. A session uses the nearest project at or above its
    folder. Kept in the home, not the repo, so a token never lands in a
    commit;
  - session: `logs/<agent>/<session>.mcp.json`, beside the session's log.
    Closing the session or pruning its log removes it.
- **An entry** is dun's server entry (`id`, `command`/`args`/`env`,
  `url`/`bearer`/`headers`, `timeout`, `description`, `disabled`), plus:
  - `on`: a switch at this scope;
  - `via`: `inline` or `mcpx`, mcpx when unset. dun's `direct` and
    `standalone` read as inline; `shell` and `scripted` read as mcpx;
  - `image`: run with rootless podman, as `podman run -i --rm -e K=V…
    <image> <args>…`. Never docker, and so never the docker group.
- **Env values.** A value that is only `$NAME` or `${NAME}` is read from
  the gateway's environment when the server starts.
- **Ids.** `<host>:<id>` (`desktop:github`) is a host-provided server
  (built 2026-12-15, "Sharing between hosts" below): named at any scope
  with only `on` and `via`, never a definition, env, bearer or headers
  (refused: they are its host's). The resolver points it at dund's share
  listener (`hosted`). Any other id with `:` is refused.
- **Resolution** (`resolveServers`): the nearest scope that says
  something decides each of three things on its own: the definition, the
  on/off and the via.
  - So a session can switch off, or make inline, a server the host
    defines, by naming only its id.
  - A defined server is on unless something says off.
  - An entry with no definition anywhere is a **reference**: dun's server
    of that id (below).
- **Rules** are joined host, then project, then session, each at most
  16 KiB.

### Inline servers

- **Where they go.** Resolved inline servers go into `mcpServers` of
  `session/new` and `session/load`, after the desk's own entries and the
  browser server. A name the desk already sent is not sent twice.
- **Transport.**
  - With `mcpCapabilities.http`, a url server goes as `{type: "http",
    url, headers}`, with the bearer as `Authorization`.
  - Otherwise a url server is not offered (the log says so).
  - A command or image server goes as stdio `{name, command, args, env}`.
- **Changing the set.** A change to a live session's inline set or its
  instructions (compared by hash) reloads the session:
  - `session/load` in a new process when the agent can load;
  - otherwise a rebuild from the gateway's log.
  - A busy session reloads at the end of its turn.
  - The desk gets a `_dunacp/session_restored` note: "The session's
    servers or instructions changed …".

### One process per session

- **Each session has its own agent process** (`process` in agents.json:
  `session`, the default, or `shared`).
  - The process that answers the desk's `initialize` is only a probe. It
    stops after `min(idle, 2 min)` with no session.
  - `session/new`, `session/load` and a restore each start their own
    process.
- **Its environment** (`procenv.go`):
  - the gateway's own, with `DUN_MCP_TOKEN`, `DUN_CTL`,
    `DUN_SESSION_TOKEN`, `DUN_SESSION` and `DUN_SESSION_ID` removed (so
    dund's owner token never reaches an agent);
  - then the agent's `env`;
  - then `PATH=<home>/bin:$PATH`, where `<home>/bin` links `dunctl` and
    `dun` to the dun next to `dun-acp` or on PATH;
  - `DUN_CTL=<the gateway's mcpx socket>`;
  - `DUN_SESSION_TOKEN=<a random token for this process>`.
  - The gateway's `terminal/create` shells for that session get the same
    three.
- **Idle.** A process with no turn running, no request in flight and no
  desk activity for `idle_minutes` (default 30; below 0 never) is
  stopped.
  - The session stays and is marked asleep.
  - Its next request wakes it: `session/load` in a new process, or a
    rebuild with the note "the agent's process had stopped while idle".
  - Requests that arrive meanwhile are queued, then sent in order.
  - A crash still ends the session as before. Only a deliberate stop
    leaves it asleep.
- **Cost, measured on 2026-12-11.** Each figure is the median of 5:
  spawn, `initialize`, then `session/new`, then RSS one second later.

  | agent | spawn to `initialize` answer | spawn to `session/new` answer | RSS per process |
  |---|---|---|---|
  | fake agent (test binary) | 5 ms | 5 ms | 12.4 MiB |
  | dun v0.19.0-27 (`dun acp`) | 38 ms | 278 ms | 48.9 MiB |

  - dun's own work (the engine, about 58 MiB per workspace, under dund)
    is shared across its sessions in a workspace, as before. Only the
    `dun acp` front is per session.
  - The first `dun acp` on a host also starts dund: under systemd in a
    transient scope of its own (`systemd-run --user --scope`), not in the
    gateway's service, so the gateway's restart (its update) leaves dund
    and its turns running. The gateway's start runs `dun dund wake`,
    which starts dund at once when its last stop left work (a turn to
    continue, a question, engines to adopt): what an old gateway's
    restart or a reboot cut resumes with no desk open (decisions.md "A
    gateway restart leaves dund running").
  - Twenty open dun sessions therefore cost about 1 GB of fronts while
    awake. The idle stop is what keeps that bounded.

### The mcpx socket

- **Where.** `<home>/run/mcpx.sock`; if that path is too long for a
  socket, `<socket root>/acp/<hash>.sock` (`ctl.SockRoot`:
  `$XDG_RUNTIME_DIR/dun`, else `$TMPDIR/dun-<uid>`; private, 0700). Its
  instructions files and bin links with no home go in
  `$TMPDIR/dun-<uid>/acp/`. It speaks the mcpx
  protocol (`internal/mcpx/serve`, the methods `mcp.servers`,
  `mcp.tools`, `mcp.bindings` and `mcp.call`) over dun's ctl envelope.
- **Who may call.** Only this uid (`SO_PEERCRED`), and only with a token
  the gateway gave a running process.
  - The token binds to that process's session(s). A token sent with
    another session's id is refused, as is an unknown one.
  - A stopped process's token is revoked.
- **What runs where** (`sessionBackend` in `mcpx.go`):
  - A server **defined at a gateway scope** runs in the gateway, with
    agentkit's MCP manager (as dun's sessions and dund do). It keys on the
    server's spec, so one connection serves every session that uses it.
    It stops 2 minutes after its last call.
  - A **reference** (an id with no definition at any gateway scope) is
    dun's: it is called through dund's mcp socket with dund's owner token
    when dund runs, so it shares dund's connection. Otherwise the gateway
    runs it from dun's config (`mcpserver.Resolve` for the session's
    folder).
  - **Deviation:** the design passed every call through dund. But dund's
    socket runs only servers in dun's own config; it cannot run one that
    exists only in dun-acp's files. So gateway-defined servers run in the
    gateway (one connection across the gateway's sessions), and only
    references go to dund.
- `dunctl mcp` from the agent's bash lists, describes and calls them,
  exactly as in a dun session (it finds `DUN_CTL` and
  `DUN_SESSION_TOKEN`).

### Instructions: the mcpx note and the rules

- **What is sent.**
  - The note, when the session has mcpx servers on and the host has
    dunctl: "This session's tool servers (MCP) are reached from bash with
    `dunctl mcp` …".
  - Then "Rules from the person you work for:" and the joined rules.
  - Nothing, if neither applies.
- **The route** is the agent's `instructions` in agents.json:
  - `param`: ACP's `systemPrompt: {mode, content: [text]}` on
    `session/new` and `session/load` (`key`, and `mode` `append` by
    default or `override`).
  - `meta`: a dotted `_meta` key on the same requests (for example
    `systemPrompt.append`).
  - `arg`: arguments added to the agent's command.
  - `env`: a variable of its environment. For `arg` and `env`, `{text}`,
    `{json}`, `{file}` and `{dir}` are filled in, the file being
    `<home>/run/instructions/<hash>/instructions.md`.
  - `prompt`: a text block before the person's on the session's first
    prompt, and again after a reload or rebuild.
  - `none`.
  - **Unset:** `param` when the agent's `initialize` offers
    `agentCapabilities.sessionCapabilities.systemPrompt`, else `prompt`.
- **The prompt route's block** is headed "[Instructions for this session,
  from dun-acp; they are not the person's message]". The gateway adds it
  as the request goes to the agent. The log keeps the desk's prompt, so
  the desk and a replay show the person's words only.
- **Shared processes** cannot carry `arg` or `env` per session. Those
  routes then carry nothing.
- **Routes in the adapters**, read from their sources on GitHub `main` on
  2026-12-11. The pages showed no line numbers, so the references are by
  file and function:

  | agent | route | adds or replaces | source |
  |---|---|---|---|
  | Claude (`agentclientprotocol/claude-agent-acp`, formerly `zed-industries/claude-code-acp`) | `param`, found from its capability; also `_meta.systemPrompt` | `append` adds to the `claude_code` preset; `override` replaces it; a string `_meta.systemPrompt` replaces it, an object one (`{append}`) adds | `src/client-system-prompt.ts` (`clientSystemPrompt`, `sessionSystemPrompt`; it covers `session/new`, `load`, `resume` and `fork`; advertises `SYSTEM_PROMPT_CAPABILITY = {mode: {override: {}}}`) |
  | Codex (`agentclientprotocol/codex-acp`, which replaced the archived `zed-industries/codex-acp`) | `param`, append only | adds (as developer instructions) | `src/ClientSystemPrompt.ts` (`clientSystemPromptText` refuses anything but `mode: "append"` with text) |
  | Gemini CLI (`google-gemini/gemini-cli`) | none per session: `prompt` | `GEMINI_SYSTEM_MD` would *replace* the whole base prompt, for the process; not used | `packages/cli/src/acp/acpSessionManager.ts` (`newSession({cwd, mcpServers})` reads neither `_meta` nor `systemPrompt`); `packages/core/src/prompts/promptProvider.ts` (`GEMINI_SYSTEM_MD`) |
  | dun | `param`, found from its capability; append only | adds, as session-scope rules rendered into every request | `internal/acp/server.go` (`systemPromptText`; the engine's `rules-text` control, `harness.SetRuleText`) |

  - The ACP schema has `SessionCapabilities.systemPrompt`
    (`schema/v1/schema.json` in `agentclientprotocol/agent-client-protocol`).
    The gateway also accepts `agentCapabilities.systemPrompt` from older
    drafts.
  - Claude's adapter notes that the CLI records the system prompt on the
    first request and reuses it on resume, so a changed prompt on a later
    resume takes effect at the next compaction. A rebuild starts fresh and
    has no such delay.
- **dun** (named `dun` in `initialize`, or `"dun": true`):
  - gets no note: dun reaches its own mcpx in its own sessions;
  - keeps its own global and project layers;
  - is handed only the gateway's session layer, every server inline (dun
    decides what to do with each), plus the browser server and the
    session's rules (by the param route: dun advertises
    `sessionCapabilities.systemPrompt` and holds the text as session rules).

### The desk

- **The "MCP servers & rules" panel** (`desk/src/mcp/`) opens from:
  - the plug on a host's row in the side bar;
  - "MCP & rules" in the hosts window;
  - the plug in a session's message bar, which opens its session scope;
  - "Servers & rules" in the phone's session sheet.
- **Layout.** One tab per scope: This session, Project (a folder; known
  projects are offered), Host.
  - Each server row has on/off, inline/mcpx, Edit and Remove. A server
    defined below can be "switched here".
  - The rules text sits below the servers.
  - For a session, an "In effect" list says where each server's switch,
    via and definition came from.
  - Revert and Save sit at the right. In the server form, Cancel and then
    Add/Done, the primary action on the right.
- **Secrets.**
  - The gateway sends env values, header values and bearers masked
    (`KEY=••••••••`). `$NAME` references are shown as they are.
  - A save that sends a mask back keeps the stored value.
  - The desk keeps nothing in localStorage, and nothing is logged.
- **Routes.** `GET /mcp/config?agent=&session=&cwd=`, `PUT /mcp/global`,
  `PUT /mcp/project?path=`, `PUT /mcp/session?agent=&session=` and
  `DELETE /mcp/project?path=`. These are host routes, so `/h/<host>/mcp/…`
  reaches another host's.

### Tests and checks

- **Go:** `internal/acpgw/mcp_test.go` covers:
  - `TestResolveServers` and `TestMaskAndPodman`: layering, masking, ids
    and podman's argv;
  - `TestProcessPerSession`: a pid per session; the env has the token
    and dunctl but not dund's owner token, though the gateway has it;
  - `TestMCPXSocket`: a wrong token or another session's is refused; a
    call goes through the gateway's runner, one start across three
    sessions; a session's off switch; a closed session's token revoked;
  - `TestDunctlFromAgentBash`: the host's real dun as `dunctl mcp`, from
    the fake agent's `sh`;
  - `TestInlineAndReload`;
  - `TestInstructionsRoutes`: `prompt`, `param`, `meta`, `env` and `arg`,
    with no prefix in the replay;
  - `TestIdleStopAndWake`.
- `mcpdund_test.go`: a reference passes through a stand-in dund socket
  with the owner token.
- **Desk:** `desk/src/mcp/mcp.test.ts`.
- **Headless e2e on 2026-12-11.** A gateway on its own port and home,
  with the fake agent and `dun acp` (its own `DUN_HOME`):
  - the fake agent's env and `dunctl mcp` from its bash, with a wrong
    token refused;
  - the prompt route, and a masked save that keeps the secret;
  - the reload on a session change, and the replay without the prefix;
  - dun given a session-scope server: on reload it took the server
    inline, called it through its own `dunctl mcp`, and followed the
    session's rule;
  - the panel at 1440x900 and 390x844.
- No other ACP agent (Claude's adapter, Codex, Gemini) was installed on
  the test host, so their routes are read from source only.


## System tools: the built-in dun MCP server, plan owners in the gateway

(aw4 i_1ma11v0ca0qw7j866cyq3x, step 3; decisions.md "dun-acp gives every
agent dun's system tools, and hosts tasks with no dund", then "One plan
package, no tasks".) Carl 2026-12-17: "dun-acp needs to expose the base
system tools to the acp agent and that includes mcpx and these planning
tools". The planning system and its owner layer (`internal/plansvc`, one
package since tasksvc folded into it) are what dund runs; the gateway is
their second host.

### The server

- **Offered** in `session/new` and `session/load` to every agent's session
  but dun's, as `dun`, beside `dun-acp-browser` and `dun-acp-msg`
  (`internal/acpgw/sysmcp.go`).
- **Transport**: the one the gateway's own servers use. Streamable HTTP at
  `/sys/mcp` with the session's secret as the bearer when the agent's
  `mcpCapabilities.http` says so, else `dun-acp mcp-shim` on stdio carrying
  each line there. The secret is the browser's and the messaging server's,
  made per session and bound at the session's answer; the gateway's token
  does not open the server.
- **No plan tool and no task tool** (Carl, 2026-12-17: "plan read and write
  are also bad. It should be a watched file."). The ten plan tools and the
  task tools are gone (and tasks with them): the plan is `plan.md` in the
  session's directory, `~/.dun/acp/<agent>-<session>/` (docs/sessions.md "The
  session directory"), which the agent edits with its own tools and the
  gateway watches.
- **What it carries: the proposals' two** ("Outbox and proposals" above,
  "The tools"; `internal/acpgw/sysmcp.go` `sysTools`): `propose`, an
  artifact for the person to approve, and `proposal_status`, the gateway's
  record of the person's answer. `tools/list` is those two and nothing
  beyond them; a `tools/call` of any other name is refused, and the refusal
  says the plan is a file the agent edits with its own tools.
- **Beside it, the structure server**: `structure`, at
  `/sys/structure/mcp`, the same per-session secret and transport
  (`internal/acpgw/sysstructure.go`). It mounts dun's own
  `structdoc.Tools()` and `Docs.Call` — `doc_outline`, `doc_read`,
  `doc_edit` over Markdown, JSON, YAML and TOML by address
  (docs/structure-mcp.md) — rooted at the session's folder, with the
  session's plan file allowed as `$DUN_PLAN` and its edits through
  `plansvc.DocValidator`, so an ACP agent gets the ratchet and the guard
  too, not just the read. Nothing of it is added to the built-in
  server: the plan is still a file the agent edits with its own tools,
  and these are the reading hand for a watched file (Carl 2026-12-18:
  the three tools come from mounting the structure server).
- **Instructions**, in `initialize`: the session's own
  (`plansvc.SessionInstructions`): the file's path; read its contents block
  first, then the sections it needs by their line ranges; edit it with its
  own tools; read the block again after saving, where every error is with
  its line; `overview.md` beside it lists the open plans, their tracked
  steps and the asks; then `plansvc.Strategies` (and
  `plansvc.OwnerStrategies` for an owner). Claude
  Code puts a server's instructions in its system prompt; whether every
  client keeps them is not checked (an owner's kickoff names the file
  too, and the session's first prompt does not).
- **Not in it: mcpx.** It is already every session's from its bash
  (`dunctl mcp` on the mcpx socket, and the note in the instructions); MCP
  tools in front of it would put back into the model's tool list what mcpx
  keeps out.
- **Off at a scope** like any server: `{"id": "dun", "on": false}` in
  `mcp.json`, a project's file or a session's. A switch reloads a live
  session, as a change of its inline servers does. An entry that defines
  `dun` (a command, a url, env) is refused: the server is the gateway's.
- **With no home** (a gateway that keeps nothing) it is not offered.

### What each agent gets

| agent | its plan | a step handed off | where its plan is |
|---|---|---|---|
| dun | `$DUN_PLAN`, its write tool and `dunctl plan` | `delegate: spawn` in the file, or `dunctl plan spawn`, through dund | `~/.dun/acp/dun-<id>/plan.md`, its store dun's sidecar |
| Claude Code, Codex, Gemini, any other | `plan.md` in its session's directory, its own tools | `delegate: spawn` in the file; `overview.md` to read | `~/.dun/acp/<agent>-<session>/plan.md`, its store the gateway's home |

dun is offered nothing here: its plan tools are native, and `dun acp`
always runs dund beside it, so its owners are dund's. A plan is never in
both stores.

### Plans in the gateway

- **Store** (`internal/acpgw/tasks.go`): `<home>/tasks/plans/<id>.plan.json`
  in dun's sidecar format, `<id>` URL-escaped. A session's own plan is
  `<agent>:<session>`; a delegated step's owner's is `owner-N` (`task-N`
  before tasks went, still read), which its owner's session maps to once
  it has started.
- **The file**: each plan's `plan.md` is in its session's directory (an
  owner's: `<agent>-<its session>`), with `.store` naming the store and
  `overview.md` (read-only) beside it (a `tasks.md` from before is
  removed). `plansvc.Watcher` applies each save
  (`Service.ApplyText`: CheckText, then the closes' done-when checks, the
  asks, the delegations) and writes back the contents block; the host's own
  writes (answers, check results, another plan's word) are small and
  atomic: the steps that changed, then the block. Nothing is written into
  a repository or an owner's folder; the old mirror there is gone, and a
  plan from before is written from its store into the directory when the
  gateway starts.
- **Permissions**: the agent's `session/request_permission` for an edit or
  read under its own session's directory is allowed by the gateway with no
  question to a desk (`selfAllowed`; containment checked after resolving
  symlinks); its `fs/*` calls may use the directory as well as its folder.
  Codex is started with no sandbox flags (KnownAgents), so no writable root
  is added for it.
- **Checks**: a done-when's backticked command runs with bash in the plan's
  folder, in a process group of its own, killed at its timeout (5 minutes
  unless `check_timeout`), as a loop's gate runs. **Not confined**:
  sandboxes are not enforced on checks yet
  (i_1ma0752xe41bskdabrzvcm).

### Plan owners in the gateway

(Named "plan owners without dund" before setup mode: the gateway hosts
these owners still, now always beside a dund, whose model they reach as
the gateway's source. Routing them through dund itself is not done.)

`delegate: spawn` on a step of a session's plan hands the step to a new
ACP session: a plan of its own whose root is the step
(`plansvc.DelegatedPlan`). Its root closes under the root rule
(docs/plan-format.md "The root rule"). The gateway is the owner layer's
host:

- **Engines.** The owner is a session of the caller's agent (or the one
  `agent` names; dun is refused: a dun owner is dund's) in the caller's
  folder (or `folder`). It starts on a running slot (`plans.running`, 4
  by default; `DUN_PLANS_RUNNING` or dun's `plans` nudge), as the gateway's
  own client starts any session (`startPrompted`), with its kickoff as its
  first prompt. To give the slot back its process is stopped: the session
  sleeps, and its next prompt wakes it (`session/load`, or a rebuild from
  the log).
- **Writer.** What dund sends an owner as commands, the gateway does:
  `plan-import` and `plan-answer` change the plan in its store;
  `plan-owner` is recorded at the spawn; `until` is the gateway's turn
  bound (below). The rest goes as one prompt, `$DUN_PLAN` and dunctl's
  verbs put in the file's words (`plansvc.FileWords`); the kickoff names
  the plan file. Notices (`[dun] <plan> step N: <event> by <who>`) are
  routed and merged as docs/sessions.md "Who is told" says: one that needs
  action is a prompt (at once when the session is idle, at its turn's end
  when it is busy), one that does not rides its next prompt.
- **The turn bound** (dun's `/until plan`): at the end of each turn with
  its plan still open (a step todo or doing), the owner is sent one line to
  carry on, up to `plansvc.OwnerTurns`. Two turns in a row that change
  nothing in the plan stop the run, as do a step blocked on someone and no
  step left to do.
- **Feed.** The owner's session as the gateway holds it: its process, a
  turn under way, messages held for the turn's end. An idle owner gives
  its slot back when another waits; one paused at its budget always does.
  One working owner per folder.
- **Spend.** The session's last `usage_update` cost. An agent that reports
  none leaves the plan at "spend unknown", where its budget (`plans.budget`,
  $2) cannot trip. At the budget the plan pauses and the person gets the
  three-option ask (add, stop, once).
- **Waker.** A prompt to the session (woken, or brought back from its log).
- **Approver and the asks.** `plansvc.Asks` in `<home>/tasks/plan-asks.json`,
  ids `pag1`, `pag2`, … so they never meet dund's `pa…`.
- **State.** `plansvc.DirState` in `<home>/tasks`: `owners.json` (each
  owner's agent, session, folder, budget, turn bound and queued prompts)
  and the asks. A restart finds the owners that were owed work and queues
  them again.
- **Not applied yet**: `model` (the agent's own), `sandbox` (for ACP
  owners) and `worktree` (refused: a worktree of its own
  is dun's).

**How a Claude Code owner runs.** A Claude Code session writes
`delegate: spawn` on a step of its plan file and saves it. The gateway
writes `owner-1`'s plan, makes the step need `owner-1#1`, and queues its
kickoff. When a slot is free it starts a new Claude Code session in the
folder, prompted with the kickoff, which names its plan file
(`~/.dun/acp/claude-<its session>/plan.md`). It reads the contents block,
works, and closes the step by saving `[x]` with its account (the check
runs); at each turn's end with the plan open the gateway sends it on.
Blocked on the person, it writes `[!]` · `blocked by: you` · `ask: …` and
ends the turn; idle, it gives its slot to the next waiting owner (its
process is stopped). The person's answer is a prompt to it: the gateway
wakes the session (`session/load` in a new process) and sends it. Its
close reaches the delegating session as a notice (XNeeds: need met).

### In the desk

- `/plans` lists the gateway's plans and asks beside dund's, each session
  and each ask once. A gateway owner opens as its agent's session (its
  `owner-N` until it has started).
- `/plans/answer` goes to the host whose ask it is: the gateway's own for
  `pag…`, dund for the rest.
- **A gateway owner's ask is discussed like any other**: in its
  session's chat (since 2026-12-17 there is no fork, so no ask lacks a
  discussion).

### Tests

- `internal/acpgw/tasks_test.go`: the server offered with the proposals'
  two tools and nothing beyond (no plan tool, no task tool), the
  instructions naming the session's plan file, a tool it does not carry
  refused with what the server is for, a check run in the session's
  folder, the plan and its markdown in the home and not in the folder
  (`TestSysServer_OfferedWithPlanTools`), switched off at a scope and a
  definition refused, not offered to dun (`TestSysServer_NotForDun`);
  a delegated step's owner made, started with its kickoff in the tools'
  words, plan.md mirrored outside a repository, the turn bound's stall
  stop, a second owner queued at `plans.running` 1 and started when the first
  yields, "spend unknown" (`TestTasks_CreateQueueAndTurnBound`); an ask
  listed as a choose of the owner's session, answered through
  `/plans/answer` and delivered (`TestTasks_AskAnswerThroughDesk`); the budget ask, the
  Waker, the check runner, the mirror's rule, and the real host type
  (`TestTaskHub_RealTypes`); the tracked rows on `/plans`, an owner's
  nested under its delegated step (`TestPlans_TrackedRows`).
- `desk/src/plans/plans.test.tsx`: an ask is a card in its session's
  chat and only there; Discuss opens the asking session; a live
  permission listed in Waiting on you answers through the route.
- `internal/acpgw/liveasks_test.go`: a permission held open is listed,
  answered from the route, withdrawn from the chat's desk, and gone.

## Sharing between hosts (as built)

Carl 2026-12-15 (aw4 `i_1m9ym2mga4x82d004myfyd`, mockup
`docs/mockups/routing.html`): a host offers a provider or an MCP server
to any of its other hosts; each receiving host chooses per edge the
scope (every session on the host, one folder, one session) and, for an
MCP server, the mode (scripted, the default, or inline). The thing runs
where it lives and nothing secret is copied. The transport, the offer's
checks and the meter are dund's (`internal/hostshare`; docs/multi-host.md
"Sharing providers and MCP servers"); the gateway's part is the scopes
and the endpoints below. Decisions: decisions.md "Hosts share providers
and MCP servers".

### How a session reaches a shared server or provider

- **MCP.** A scope file names `{"id": "desktop:github", "on": true, "via":
  "mcpx"|"inline"}`. `hosted` (mcpconfig.go) gives it the definition
  `url: http://<share listener>/m/desktop/github`, `bearer: <this host's
  share token>`, DefScope `host:desktop`; from there it is a remote server
  like any: inline in `mcpServers` (an agent that takes HTTP servers; a
  stdio-only agent is not offered it, as with any remote server), or
  scripted through the gateway's mcpx socket. The token is this host's
  own (`<dun home>/dund/share.json`); desktop's token is added on desktop.
- **Provider.** dun's config gains `{"name": "desktop:corrallm", "kind":
  "peer"}`; its URL and key resolve on every read to
  `http://<share listener>/p/desktop/corrallm` and the local token
  (`internal/dunconfig/peer.go`), and are not saved. It is used host-wide.
- **Offline.** A call while desktop is offline fails with HTTP 503
  `{"error": {"message": "desktop is offline", "type": "host_offline"}}`;
  nothing falls back to another provider or server. With dund not running
  the URL is `http://dund-is-not-running.invalid/…`.

### The endpoints

Host-scoped (`/h/<host>/shares…` reaches another host's), behind the
gateway's token. Bodies and answers are JSON.

- `GET /shares` →
  ```
  {"host": "hz",
   "system":   true,            // in a system: an offer is approved there (below)
   "offers":   [MadeOffer],     // what this host offers
   "received": [Received],      // each paired host and what it offers this one
   "uses":     [Use],           // where this host uses what it is offered
   "error":    "…"}             // set when dund's part is missing (not running)
  MadeOffer = {"kind": "provider"|"mcp", "name": "corrallm",
               "hosts": ["hz", "mac"], "models": ["…"], "capUSD": 5,
               ZDRTerms,                                 // the owner's answer (below)
               "at": "<RFC 3339>", "approval": "system"|"local",
               "subject": "provider:desktop:corrallm",
               "today": {"hz": Usage, …}}            // the owner's count, by caller
  Received  = {"host": "desktop", "online": true, "path": "lan"|"public"|"overlay"|"tunnel"|"hub"|"relay",
               "latencyMs": 3.2, "error": "…",
               "offers": [{"kind", "name", "models", "capUSD", ZDRTerms,
                           "today": Usage,           // this host's use today, as the owner counts it
                           "id": "desktop:corrallm",
                           "used": true}]}           // provider: in dun's config
  Usage     = {"usd": 1.21, "calls": 4, "promptTokens": 900, "completionTokens": 120, "refused": 1}
  ZDRTerms  = {"zdr": true,                        // it honours ZDR (zdrHow set): an older reader's flag
               "zdrHow": "openrouter"|"gateway"|"local",   // absent: it can't
               "noZdrIds": ["remote-x"],           // its gateway's models without ZDR
               "blessed": true,                    // the owner's person blessed the whole provider
               "blessedIds": ["remote-x"]}         // … or these models
  Use       = {"id": "desktop:github", "kind": "mcp"|"provider", "host": "desktop", "name": "github",
               "scope": "host"|"folder"|"session", "path": "/abs/folder", "agent": "claude", "session": "<id>",
               "mode": "scripted"|"inline"|"", "on": true}
  ```
  `latencyMs` is a peer ping's round trip on the link (cached 5 s);
  `received` lists every paired host, offline ones with `online: false`
  and no offers. A `mode` of `""` leaves it to the scope below.
- `POST /shares/offers/check` with an offer `{"kind", "name", "hosts",
  "models", "capUSD"}` (no ZDR term: the owner decides) → `{"subject": "provider:desktop:corrallm",
  "value": "<base64 of the offer's JSON>", "offer": Offer}`: the host's
  draft of the system's change (its terms checked here, `at` stamped);
  `400` with the reason (no such provider or server on this host, a
  provider with no `capUSD`, a name that is not lower-case, a subject past
  64 characters, …). Nothing changes until the change is approved.
- `PUT /shares/offers` with the same offer → the MadeOffer (`today`
  empty), on a host in **no system** only (an old single-host setup):
  makes or replaces it, recorded there (`approval: "local"`), at once; a
  host no longer named loses it at once. A host in a system answers `409`
  ("…is a change to the system…"); `400` as above.
- `DELETE /shares/offers/<kind>/<name>` → `{"withdrawn": true}`, in no
  system only (`409` in one); `404` when not offered. Calls and MCP
  sessions under way on it end.
- `PUT /shares/use` with `{"kind": "mcp", "id": "desktop:github", "scope":
  "host"|"folder"|"session", "path": "<abs folder>" (folder), "agent",
  "session" (session), "mode": "scripted"|"inline"}` → the Use. Writes
  `{id, on: true, via}` into that scope's file (`mcp.json`,
  `mcp-projects/<hash>.json`, the session's `.mcp.json`), replacing an
  entry of that id there, and reloads the sessions it touches.
- `PUT /shares/use` with `{"kind": "provider", "id": "desktop:corrallm"}`
  (scope `host` or none) → the Use; dund first checks that desktop offers
  it to this host now (`404` when not, `503` when desktop is offline).
- `DELETE /shares/use` with the same body → the Use with `on: false`;
  the entry goes from that scope's file (or the provider from dun's
  config).
- With dund not running: `GET` answers with `error` and the uses alone;
  the rest answer `503`.

### dund's control API

The gateway's endpoints wrap dund's share listener's `/share/…` (the
same bodies; `Authorization: Bearer <share.json's token>`; a request
with an `Origin` refused): `GET /share/state` (host, system, offers,
received), `POST /share/offers/check`, `PUT /share/offers`, `DELETE
/share/offers/<kind>/<name>`, `PUT|DELETE /share/providers/<host>/<name>`,
and `POST /share/system` → `{"system": true, "offers": 2}` (fold the
system's log again: the gateway calls it on every change to its log). The
listener also serves `/p/…`, `/p-zdr/…` and `/m/…` (docs/multi-host.md).

### Approval

An offer, and its withdrawal, is a change to the system (docs/relay.md
"Every change is approved"): `acpsys.OpOffer` with subject
`<kind>:<owner>:<name>` (`hostshare.Offer.Subject`, the owner's dund name)
and value the offer's JSON (`Offer.Value`), or `acpsys.OpWithdraw` with
the subject.

1. The desk asks the owner to draft it (`POST /h/<owner>/shares/offers/check`).
2. `relay/Approve.tsx` drafts the change at a host of the system that is
   on, signs and proposes it, and approves it with this device's passkey
   or the authenticator's code there.
3. The host gossips it (internal/hostlink); when the owner's gateway has
   it in its log (`system-log.json` in its home) it tells dund (`POST
   /share/system`), and dund folds the log (`hostshare.FromLog`, the
   offers whose subject names it) and takes them as its offers
   (`approval: "system"`). It also folds on start and on each `GET
   /share/state`, so a dund that was down catches up.
4. A withdrawal is a removal in the log: it wins over a concurrent offer
   of the same subject and needs no majority; once the owner folds it,
   the calls and MCP sessions under way on it end. A narrowed offer ends
   those of the hosts no longer named.

While a host is in a system, dund does not read `offers.json`: its offers
are the log's, and local `PUT`/`DELETE` are refused (`409`). A host in no
system (no `system-log.json`) keeps the local path. dund finds the log
where it finds the gateway's `mcp.json`: `$DUN_ACP_HOME`, else
`$XDG_CONFIG_HOME/dun-acp`, else `~/.config/dun-acp`.

### ZDR on a shared provider

Carl 2026-12-16 (aw4 `i_1m9zns5vr8pqhgn00e7tph`): no vouch. The owner
decides zero data retention for what it offers from its own config, by
the rules a session on it would use ("The data policy"): OpenRouter, a
ZDR gateway (with its per-model `zdr`), a plain model server on the
person's own machines, or the person's blessing. dund's provider lookup
(`internal/dundcli/share.go`, `zdrTerms`) computes `hostshare.ZDRTerms`
on each call and each listing.

- **The offer shows the answer**: `/shares`' offers (made and received)
  carry `ZDRTerms` (above), and the desk says "ZDR: OpenRouter", "ZDR:
  gateway" (", 1 model without"), "ZDR: local", "no ZDR · blessed" or
  "no ZDR".
- **A call asking for ZDR** (`/p-zdr/…`, or `X-Dun-ZDR: 1`) goes to a
  model that honours it there, with OpenRouter's field `provider: {zdr,
  data_collection: "deny"}` added for an OpenRouter or a gateway upstream
  (it enforces it), as it is for a local one; to a model the owner's
  person blessed, as it is (no field: the gateway serves it); anything
  else is 403 `zdr_not_honoured` ("this session asks for zero data
  retention, and desktop can't honour it on corrallm for <model>").
- **A call that does not ask** (`/p/…`: the person confirmed the model
  without ZDR on the user's host, or blessed it there) is never refused
  for it.
- **The user's marks**: the owner's `/models` answer through the share
  carries, per model, `dun_zdr` (it honours ZDR there) and `dun_blessed`
  (its person blessed it). The user's dun keeps them as the list's facts
  (`dunconfig.ModelFacts.Shared`, `NoZDR`, `Blessed`), so its pickers mark
  such a model "no ZDR" (asked about: "Use it without ZDR", then `/p/`)
  or "no ZDR · blessed" (unasked, `/p/`). Only a peer provider's list may
  bless; another endpoint's `dun_blessed` is ignored.

### Not yet

- **Re-offering** what a host was offered (office → desktop → hz, the
  issue's proposal): refused. A peer provider, or a server named
  `<host>:<id>`, has no definition on its user, so it cannot be offered
  there.

### The desk (as built)

Carl's mockup `docs/mockups/routing.html`. Code: `desk/src/tiles/shares.ts`
(the data, the words, the forms and the Map's nodes and edges; pure,
tested in `shares.test.ts`), `tiles/Shares.tsx` (the dialogs, the Map,
the model step's option; `sharesui.test.tsx`) and `tiles/HostWindow.tsx`
(the rows). Each host window asks its host's `GET /shares` every 15 s
while shown, as it asks `/host`.

- **Providers** (a new section, before MCP servers): dun's providers on
  the host, from `/host`'s `providers` (below). The host's own say "shared
  with hz, mac · hz $1.21 today" (the owner's count by caller; an MCP
  server's in calls) or "this host only", and after the name where it is
  ("on this machine", "openrouter.ai", "key here") and its ZDR answer:
  "no ZDR" or "no ZDR · blessed" always (the signal), "ZDR: OpenRouter",
  "ZDR: gateway", "ZDR: local" when shared (the offer's answer), and
  "blessed: m1, m2" for models blessed one by one. One another host
  shares says "from desktop · its key stays there · ZDR: gateway" (the
  owner's answer; "blessed here" when this host blessed it) and, on the
  right, the path, the latency, the cap and today's spend: "peer link · 3
  ms · cap $5/day".
- **Bless / Unbless** (on hover of a Providers row a blessing means
  something on: one that can't honour ZDR, a gateway with per-model
  answers, a shared one): Bless asks in the row first, "Bless corrallm:
  its models without zero data retention run without asking, marked "no
  ZDR · blessed"", Cancel (left) and Bless (right); Unbless goes at once
  (it restores the normal rules) and takes back the provider's model
  blessings too. `POST /providers/bless` (below); the row takes the
  answer's provider.
- **MCP servers**: the host's own say "shared with hz" or "this host
  only" (a problem still says its fix in amber, an off one "off"); another
  host's say "from desktop" and the scope, mode and latency: "every
  session · scripted · 6 ms", "~/src/horizon · inline", or the session's
  name. The uses in one folder or one session come from `/shares`' `uses`
  (`/host` lists the every-session scope only).
- **Offered to <host>**: what an online host offers this one and it does
  not use yet ("linear · from desktop · not used yet"; a provider adds its
  models, cap and ZDR), with **Use on <host>…** always shown.
- **The owner offline**: its rows say "desktop is offline", faint; its
  offers are not listed (it cannot say them), and nothing switches by
  itself.
- **Share…** (on hover of the owner's rows; the owner only): With (the
  owner's paired hosts, from `/shares`' `received`), Models (all, or the
  ids picked), Cap (a dollar amount a day for each host, filled in with
  $5; required: Share stays disabled, with the reason, until there is
  one), Data (no checkbox: "Every call asks for zero data retention;
  desktop decides it by its own config: ZDR: gateway.", or ": no ZDR. A
  call is asked about first on the host making it ("Use it without
  ZDR")." or ": no ZDR · blessed. Its blessed models run without ZDR,
  unasked."; from the owner's `/host` row), Approve, and Stop sharing (left, on
  an offer), Cancel, Share (right). An MCP server's has no models, cap or
  data rows. On an owner in a system the buttons are the approval's
  (below); in no system, the Approve row says "<owner> is in no system:
  the offer is recorded on <owner> and takes effect at once".
- **Use on <host>…**: For (every session on the host, the default; one
  folder, an absolute path or one under `~`, offered from the host's
  sessions' folders; one session, from the host's sessions) and Mode
  (scripted, the default; inline), then "Runs on desktop, with desktop's
  token; hz only calls it"; Cancel, Use it. A provider's is host-wide:
  no scope or mode, its terms shown. `PUT /shares/use`.
- **The Map**: the Hosts section's ⋯ → "Map: who uses what". The desk
  asks every reachable host's `/shares` and draws one SVG: a node per
  host (what it offers, what it uses), an edge from each owner to each
  host it offers something, solid and labelled with what is used and the
  user's path ("corrallm, github · peer link"), dashed for what is only
  offered ("linear offered"). A user whose `/shares` did not answer is
  drawn from the owner's side: its offer's hosts, and its count of that
  host's calls today.
- **New host's model step** (and a host window's "needs a model"): above
  the URL and key, each provider an online host shares with this one,
  with its models, cap and latency; Use it, a model from the offer's list
  (or typed, when it offers all), and it is dun's model there:
  `PUT /shares/use {kind: "provider", id}`, then `POST /setup-model
  {provider: id, model}`.

**The approval.** The Share… dialog asks the owner's `/shares` whether
it is in a system (`system`). In one, the Approve row says "a change to
the system: a passkey or your authenticator; it takes effect on <owner>
once approved", and the buttons are `relay/Approve.tsx`'s: Stop sharing
(left, on an offer), Cancel, Share (right), the code's field above them
(or the passkey). Share asks the owner to draft the offer
(`offerDrafter`: `POST /shares/offers/check`, once per terms, so a wrong
code's retry approves the same change; the owner's 400 is shown and
nothing is proposed), then approves `{op: "offer", subject, value}`. Stop
sharing turns the dialog into "Stop sharing <name> with <hosts>: their
calls and sessions on it end once <owner> has the change", Back (left)
and Stop sharing (right, a removal), approving `{op: "withdraw",
subject}` (`withdrawAsk`: the offer's `subject` from `/shares`). Approved,
the dialog closes and the window asks `/shares` again. In no system, Share
and Stop sharing are `applyLocal`: `PUT /h/<owner>/shares/offers` (or
`DELETE …/offers/<kind>/<name>`), recorded on the owner, at once.
`Approve`'s `ask` may be async for this (it is awaited when the person
approves), and its `left` slot holds Stop sharing.

**Gateway additions for it.**

- `GET /host` answers `providers`: dun's providers on the host, from its
  config, with no URL and no key:
  `[{"name": "openrouter", "at": "openrouter.ai", "key": true, "active":
  true, "zdr": "openrouter"}, {"name": "ollama", "at": "127.0.0.1",
  "local": true, "zdr": "local"}, {"name": "fireworks", "at":
  "api.fireworks.ai", "key": true, "zdr": "none", "blessed": true,
  "blessedModels": ["glm-5.3"]}, {"name": "desktop:corrallm", "kind":
  "peer", "zdr": "shared"}]` (`at` the endpoint's host name; `local` on
  this machine's loopback; `key` a key is saved; `active` dun's main model
  is on it; `zdr` how it honours ZDR by dun's rules on the host,
  `datapolicy.HowOf`, "none" it can't, absent from an older gateway;
  `blessed`, `blessedModels` the person's blessings).
- `POST /providers/bless {"provider": "fireworks", "model": "" | "<id>",
  "blessed": true|false}` → `{"provider": HostProvider, "message"}`: the
  person's blessing (model "" the whole provider), or its taking back
  (false on the provider: every blessing of it, its models' too); `404`
  for a provider dun does not have here. Through `ProviderOp`
  bless/unbless, dun's one writer.
- `POST /setup-model {"provider": "desktop:corrallm", "model": "qwen3"}`
  makes a provider dun's config has already (a shared one) and that model
  the defaults: no URL or key comes with it (`400` if one does), `404`
  for a provider not there. A peer provider's URL and key stay unsaved.

Tests: `internal/acpgw/hostproviders_test.go`, `bless_test.go`.

## The data policy (as built)

Carl 2026-12-15 (aw4 `i_1m9yt6q8eaxjja88apc7vs`): "can we configure zdr on
our weight model effort configuration?", then "ZDR is REQUIRED by
default", then "There's no global ZDR on/off, it's always confirm
through." agentkit carries the policy (v0.51: `llm.DataPolicy`,
`Client.AccountZDR`, refusal before send: `llm.ErrDataPolicyUnsupported`;
v0.52: `Client.Gateway`, a gateway's refusal as `*llm.DataPolicyError`
with `Reason`);
dun's side is `internal/datapolicy`. Decisions: decisions.md "Zero data
retention, always asked" and "Blessing, local again, the owner's ZDR".

- **Every request asks for zero data retention**: the session's turns,
  its folds and side calls, its sub-agents', the vision describer's. There
  is no setting, option or flag a person sets to turn it off.
- **The exceptions are the person's: a pick, or a blessing.** A model whose provider cannot honour
  ZDR is marked; using it is the person's confirmation of that model,
  each time it is picked: the new engine runs with `--data off`, and the
  next switch to any model asks for ZDR again. The desk asks ("Use it
  without ZDR": the composer's picker, the ⋮ menu's model row and the
  phone sheet's select), and so does the TUI's /model: such a model's rows
  say "no ZDR" ("no ZDR · blessed" when blessed: not asked), and a pick of one (from the list or typed, `/model <id>`)
  asks on the status line, "esc cancel · enter use it"; the yes restarts
  the engine with `--data off` (the restart's args, `TuiOpts.Data`). A
  sub-agent spawn or a fallback onto such a model is asked about as a
  model approval (below), and refused without the person's yes.
- **Who can honour it** (`datapolicy.HowOf`, "how"; `Honours`): a
  shared provider (`kind: peer`: its calls go on the owner's `/p-zdr/`
  route and the owner answers by these rules on its own config: "Sharing
  between hosts" → "ZDR on a shared provider"); OpenRouter, the one
  endpoint with a request flag (its host is openrouter.ai, or the
  provider's reasoning dialect is named openrouter); a **ZDR gateway**
  ("gateway: serves ZDR models only"), because it enforces it, with its
  per-model answer; a **plain model server on the person's own
  machines** ("local: a model server on your own machines",
  `datapolicy.LocalNoRetention`): loopback, a private, link-local,
  overlay (100.64/10) or unique-local address, a name resolving only to
  those (`OwnHosts`), or a host of the person's system (`SystemHost`: an
  address a paired dund was reached at or announced, from `<dun
  home>/dund/peers.json`), unless it is a gateway, whose per-model answer
  applies. Everything else cannot honour it, and is refused before a
  byte is sent unless the person confirmed or blessed the model.
- **Blessing** (Carl 2026-12-16, aw4 `i_1m9zns5vr8pqhgn00e7tph`): the
  person's word that a provider, or one model of it (`provider/model`),
  may run without ZDR. A blessed model that cannot honour ZDR is still
  marked, "no ZDR · blessed", wherever "no ZDR" shows (the desk's picker
  and ⋮ row, the TUI's /model, the ACP option's `_meta` and description,
  the host window's rows, the share offers), but runs without the
  confirmation: its engine runs with `--data off` (`datapolicy.Under`, at
  the engine's start and in every client the engine builds), so no ZDR
  field goes (a gateway serves it: corrallm all its models), and the
  settings say off, so the weight icon's dot shows as for a confirmed
  pick. A model that does honour ZDR (OpenRouter's field, a gateway's
  `zdr: true`, a local server) shows no mark and keeps ZDR, even on a
  blessed provider. A sub-agent or a side call on a blessed model is not
  asked about either (`HonoursData` is `datapolicy.Allowed`, by model).
  Only the person blesses: the host window's Providers row (`POST
  /providers/bless`), the TUI's `/model bless <provider>[/<model>]` (and
  ctrl+b on the picker's row), the engine's `/model bless …` from any
  client, or `ProviderOp` `{"op": "bless"|"unbless", "name": "<provider>",
  "model": "" | "<id>"}`; never a model, a peer's offer or a fallback.
  Unblessing the provider takes back its model blessings too: the normal
  rules again. Saved on the provider in dun's `config.json`: `blessed`
  (the whole provider), `blessed_models` (one by one). A sharing owner's
  person's blessing reaches the user's host as its list's `dun_blessed`.
  (`account_zdr`, its name in beta builds of 2026-12-15, is no longer
  read: no release had it.)
- **An agent other than dun is a model pick without ZDR** (Carl
  2026-12-16: "isn't this a model selection problem?"; decisions.md
  "Agents other than dun: no profile, a pick without ZDR";
  `internal/acpgw/externalagent.go`, `desk/src/agents/zdr.ts`). Whether
  Claude Code, Codex or another ACP agent keeps data is the person's
  account with it (Claude Code Enterprise can be ZDR; other plans are
  not), which nothing can detect, so it counts as no ZDR. It is marked
  "no ZDR" where the desk picks an agent (New session's agent select, as
  a model's row is marked), and starting one asks first: the warning,
  then Deny on the left, Allow for this session, and Allow once
  (primary) on the right. Allow once is that start; Allow for this
  session lasts the desk's session (later starts of it on that host go
  unasked until the page loads again). The gateway refuses a
  `session/new` without the yes, so a start nobody is there to confirm
  (a subproject started from a prompt) is refused. **Blessing** it, once,
  from its row in the host window (Bless, asked in the row; Unbless at
  once), marks it "no ZDR · blessed" and it starts unasked. A start from
  the switcher or a project that needs the person opens New session's
  folder picker to ask. Under a minimum sandbox its start is
  also a loosening ("Sandboxes", below); both at once are one
  approval.
- **A ZDR gateway** is an OpenAI-compatible endpoint that reads
  OpenRouter's request field `provider: {"zdr": true, "data_collection":
  "deny"}` and enforces it: corrallm serves only models that retain nothing
  under it and refuses the rest with 403 `zdr_unavailable` before any
  upstream call. dun knows one two ways:
  - **corrallm, by itself**: its `/v1/models` entries are `owned_by:
    "corrallm"`. A model list this process fetched (the picker, the models
    event, a login's check) is kept five minutes (`dunconfig.FactsAt`);
    with none kept, a provider on the person's own hosts (loopback,
    private, overlay, or a name resolving only there) is asked
    (`dunconfig.GatewayAt`, GET `/v1/models` with its key). A provider at a
    public address is never probed with its key to find out: until a list
    has shown it, name it. A failed ask is kept fifteen seconds and is
    never taken for an answer by a client being built: it asks again,
    and a provider on the person's own hosts that still does not answer
    is named `provider-fields` (it may be a corrallm that is down; a
    plain server ignores the fields), so its requests carry them once it
    is up.
  - **named by hand**: `gateway: "corrallm"` or `gateway:
    "provider-fields"` (any gateway enforcing the same fields) on the
    provider in `config.json`, as agentkit's `llm.GatewayCorrallm` /
    `llm.GatewayProviderFields` spell them; the `ProviderOp` `{"op":
    "gateway", "name": "<provider>", "gateway":
    "corrallm"|"provider-fields"|"none"}` (the engine's providers control,
    as `bless`); the gateway's `POST /setup-model` takes `gateway`
    (absent: keep what is saved; "" none) and answers with it. A login
    again keeps it.
- **The field on the wire** (`internal/datapolicy/field.go`,
  `gatewayFor`): each client for a gateway is built with agentkit's
  `Client.Gateway` (`llm.GatewayCorrallm` for corrallm, named or known by
  its list; `llm.GatewayProviderFields` for any other named gateway, and
  for one on the person's own hosts that does not answer at the build).
  agentkit then sends, under a policy, `provider.data_collection: "deny"`
  and, under ZDR, `provider.zdr: true` on every chat request and on the
  context probe's (`DiscoverContext`), on whatever dialect is in force,
  and the gateway enforces them. A client whose policy is off (the
  person's confirmed "Use it without ZDR", a blessed model) sends
  neither. `Client.AccountZDR` is the account's promise (a blessed
  provider, a plain local server, a shared provider): no fields; it is
  not set for a gateway, so a gateway's non-chat requests under a policy
  (tokenize, token counting, embeddings: no `provider` object, and
  corrallm's passthrough skips its ZDR filter) are refused before a byte
  is sent. A sharing owner forwarding to its own gateway still puts the
  field on itself (`datapolicy.AddField`, `hostshare`).
- **A gateway's per-model mark**: when corrallm's `/v1/models` entries
  carry `zdr` (true or false: whether that model or lane may serve a ZDR
  request), a `zdr: false` model is marked "no ZDR" in the picker (the TUI's
  and the desk's) and asked about on a pick, as a provider that cannot
  honour ZDR is, unless the person blessed it ("no ZDR · blessed", sent
  no field). An older corrallm sends no `zdr`; nothing is marked, the
  field goes on every model of it, blessed or not, and its 403 is the
  refusal.
- **The refusal** reads "no ZDR route for <model>" wherever it surfaces: a
  turn's error (agentkit's refusal, OpenRouter's "no endpoints matching
  your data policy", a sharing owner's `zdr_not_honoured`, a gateway's
  403 `zdr_unavailable` or the same reason in a stream's error event:
  `*llm.DataPolicyError`, `Reason` `llm.ReasonZDRUnavailable`, on a
  stream `StreamChunk.DataPolicy`; `errors.jsonl` keeps its status, body
  and reason as `code`), a spawn, a
  tier that fell to the child default and could not either, a model switch
  without the confirmation.

### On the wire

- The models event's providers (`proto.ModelProvider`) carry `data`
  (`["no_train","zdr"]`: what they can honour), `noZdr` (true: they
  cannot honour ZDR), `noZdrIds` (a provider that can: the models its
  gateway's list, or a sharing owner's, marks `zdr: false`; absent when
  it marks none), `blessed` (the whole provider blessed), `blessedIds`
  (models blessed one by one, here or by a sharing owner's person) and
  `dataNote` ("gateway: serves ZDR models only", "local: a model server
  on your own machines", "shared: its owner decides", "OpenRouter: ZDR
  endpoints only", or "blessed: runs without ZDR, without asking"). An
  engine older than these sends none, and nothing is marked. The ACP
  model option marks a `noZdrIds` model as it does a `noZdr` provider's,
  and refuses a switch to it without `withoutZdr` unless it is blessed.
- The settings event's `data`: `zdr`, or absent (off: a confirmed pick, or
  an engine older than the policy).
- ACP: the model option's `_meta.dun.data` is `"zdr"` or `"off"` (with
  `"blessed": true` when off because the model in use is blessed); a
  model choice that cannot honour ZDR has `_meta.dun = {"noZdr": "no
  ZDR", "warn": "<model> can't honour zero data retention: <provider> may
  keep this session's data"}` and a description starting "no ZDR: " for
  an editor that reads no `_meta`; a blessed one `{"noZdr": "no ZDR ·
  blessed", "blessed": true, "warn": "<model> can't honour zero data
  retention; you blessed it, so it runs without ZDR and without asking"}`
  and a description starting "no ZDR · blessed: ". `session/set_config_option`
  on the model to a no-ZDR choice is refused (-32602, "no ZDR route for
  <model>: confirm this model without zero data retention to use it")
  unless the request carries `_meta: {"dun": {"withoutZdr": true}}`; to a
  blessed one it goes, with `data: "off"`, unasked. There is no `data`
  option.
- An agent other than dun: `/agents`' row carries `noZdr` (`"no ZDR"`, or
  `"no ZDR · blessed"`), `blessed` and `warn` (the question's words);
  dun's rows carry none, nor does a gateway with the check off. Its
  `session/new` goes when the agent is blessed or the request carries
  `_meta: {"dun": {"withoutZdr": true}}`; else it is refused before the
  agent starts, JSON-RPC code -32052, data `{"need":
  "zdr_confirmation", "agent", "noZdr", "warn"}`. The blessing is dun's
  `config.json` `blessed_agents` (dun-acp's agent ids, `/a/<id>/acp`),
  written by `ProviderOp` `{"op": "bless"|"unbless", "agent": "<id>"}`
  or `POST /providers/bless {"agent": "<id>", "blessed": true|false}`
  (answers `{"agent": {"name", "noZdr", "blessed"}, "message"}`; 404 for
  an agent not served, 400 for dun).
- dund: `switch_model` gains `data` (`""` zero retention, `"off"` the
  confirmed pick), which sets or removes the engine's `--data` flag;
  `move_request` with a model does the same, so `/model` from any client
  is back on ZDR. `--data` is an allowed engine flag (off, no_train, zdr).
- The host's provider setting: `ProviderOp` `{"op": "bless"|"unbless",
  "name": "<provider>", "model": "" | "<id>"}` (the engine's `provider`
  control, the TUI's writer), `POST
  /providers/bless` ("Sharing between hosts" → "The desk"), and the
  gateway's `POST /setup-model` takes `blessed` (absent: keep what is saved; its answer and `/agents`' `dun` status
  carry `blessed`).

## Model approvals (as built)

aw4 `i_1m9yg0fd4fr56dbt93de4x` (Carl 2026-12-15: "model cost increase
should be approved, model lateral and downgrade is fine") and
`i_1m9yvy1fv077jsw1be6daj` ("If a model, a sub-agent spawn or a fallback
would move to a non-ZDR model, the person is asked the same way … without
the click it's refused"). Built in `internal/harness/modelgate.go`; the
question's words and options in `internal/modelperm`. Decisions:
decisions.md "Model approvals: what the issues left open".

- **What is checked.** Work dun moves to a model the person did not pick:
  - a sub-agent's model (`dunctl agent run --model`, `--tier`, a step's
    `effort` whose integer picks a tier, the child default a tier fell
    to), against the session's model;
  - a side call's retry on the session's model after its tier failed
    before replying (`tierRetry`), against the tier's model.
  The person's own pick (`/model`, the composer's model) is not a move and
  is never asked about again. A sub-agent on the session's own client
  (no model named, no tier model) is no move either.
- **Same price or cheaper goes, nothing said.** The price is dun's table:
  `$DUN_HOME/prices.json` over the shim's built-in list, per million
  tokens in and out; a provider on the person's own machines
  (`datapolicy.OwnHosts`: loopback, the LAN, an overlay) has no per-token
  price (0). Costlier is
  either rate higher, or either price unknown.
- **Costlier, or no ZDR: the person is asked**, one question for both,
  through the session's ask (the TUI's picker; ACP's
  `session/request_permission`, or a form for an editor with forms):
  "The main agent wants a sub-agent for step 3 on big on local, which
  costs more (picked: $1 / $5 per Mtok in/out → big on local: $10 / $50
  per Mtok in/out). This is one ask about this move: Allow once covers it
  and nothing else, Allow for this session covers that model for this
  session. A sub-agent that stays on this session's own model is never
  asked. Allow it?" The question says what the answer covers (Carl
  2026-12-18: "are we blocking all subagent runs this way?" — no: only a
  move to a costlier or unknown-price model, or to a provider that cannot
  honour zero retention, is asked). An unknown price is named as what it
  is — "dun cannot show the move costs no more (…: price unknown)", never
  "costs more" beside "price unknown" — and the same model is never
  printed twice. The options are `Allow once`, `Allow for this session`,
  `Deny` (recommended: Allow once). Over ACP they are a kind each,
  primary on the right: Deny (`reject_once`), Allow for this session
  (`allow_always`), Allow once (`allow_once`). A sub-agent's question is
  its own session's.
- **A spawn's question is a kept ask of dund's** (Carl 2026-12-30: "I'm in
  a bad loop, asking for a more expensive model, and not being able to
  approve it"). Why: `dunctl agent run` runs in bash, which hands a
  command past 30s to a background job. The call returned, the turn
  ended, the ACP bridge withdrew the turn's form at its end (`endPrompts`:
  "no longer asked"), and the engine's question was left open with
  nothing to answer it; every retry asked again. A first fix kept the
  question in the engine past its call; review found it had three stores
  (the engine's open questions, the bridge's forms, a sidecar) each acting
  as the truth. Now dund keeps the question, as it keeps a budget ask
  (`budgetTrip`, `budgetAnswer`), and owns its whole life:
  - **The ask.** Kind `model` (`proto.AskModel`), on no plan step, its
    move in `StepAsk.Move`, to the person (`To` ""). Its options say what
    each grants: "Allow once"; "Allow <to> instead of <from>, this
    session" (any sub-agent of the session on that move); "Deny for this
    session" (this sub-agent's move, its retries refused). The engine
    names the models (`ToName`, `FromName`); an answer gives the label, or
    the choice's name (`plansvc.ModelChoice`). The fallback's in-engine
    question keeps modelperm's words. An engine's `plan_ask` cannot make one.
    It lives while its session is known (`plansvc.StillOpen`), across a
    dund restart and an engine restart. An older dund drops the kind at
    load (`OpenAsks`).
  - **The move's identity is a fingerprint** (`plansvc.MoveFingerprint`):
    the session, the asker (a step's id, or a hash of the brief), the
    from model and the to model. A different brief is a new ask.
  - **The engine asks first** (peer op `move_ask`, `harness
    approveMove`). dund answers from its record, in one step under its
    lock (`plansvc.ModelGrants.Check`): Allow for this session for that
    move (session, from, to: any asker); a Deny for that fingerprint; an
    Allow once for that fingerprint, spent by this spawn; else the open
    ask for that fingerprint, or a new one. A retry with the same
    fingerprint gets the same ask id: two spawns at once ask once.
  - **The spawn returns at once**: "waiting on the person to allow
    <model> (<reason>), ask:<id>; don't retry until told. Use the
    session's model (leave --model and --tier out), or wait". No question
    waits in the call, the turn or a client. The asker is `step:<id>`
    (`StepAsker`) or `brief:<hash of the brief>` (`BriefAsker`).
  - **The answer is the person's only.** Like a proposal's: refused from a
    process inside a session (`PlanAnswerFrom`, insession.go) and over the
    peer op `ask_answer`. A client's `model-answer` or `plan-answer`
    control is refused (`dundControl`): only dund sends those. dund records it against the fingerprint (its
    state file `model-grants.json`, `plansvc.ModelGrants`), then tells the engine with the stdin
    control `model-answer`; the engine (`ModelAnswerCmd`) wakes the model
    with it ("run the same dunctl agent run again", or "use the session's
    model"), quietly when the person pressed Stop after the spawn asked
    (no turn starts). dund keeps that Stop with the ask (`Move.Stopped`,
    set at the person's `interrupt`) and sends the answer `quiet`, so it
    holds past an engine or dund restart. A control that did
    not reach the engine is sent when the session's engine next starts
    (its `ready`); the engine tells each ask's answer once. The grant
    itself never leaves dund: each spawn asks `move_ask`, and dund spends
    an Allow once there, so an engine restart keeps nothing stale.
  - **Fallback.** A dund without `move_ask` ("unknown peer op") or no dund:
    the engine asks in the call, through the session's one question, as a
    side call does; a no lasts the session. Past bash's 30s the call is a
    background job and the turn's end withdraws the question, as before
    this change: only a dund with `move_ask` keeps it.
  - **The desk** renders the ask on the ask card with its options' words:
    Deny for this session on the left; Allow <to> instead of <from>, and
    Allow once, the primary, on the right. The fallback's form is a
    card in its chat too (`isPersonAsk` is false for it, as for the
    file-access allow).
  Built in increments: dund's kind (1), the engine on it (2), the desk
  (3), the first fix's stores deleted (4): the engine's open questions and
  their answer routes, the bridge's `moveForms`, `<session>.moves.json`.
  No release had them.
- **A yes** runs it: once, or for the session for that model (a cost yes
  is for that move, from that model; a ZDR yes for that model). A no-ZDR
  yes builds the child's client without the policy
  (`llm.DataPolicyUnset`); the child's own clients (its side calls) still
  ask for ZDR.
- **A no, or nobody to ask, is a refusal the model reads**, as the spawn's
  error: "a sub-agent on big on local refused: costs more (…), and the
  person said no. Use a model that costs the same or less (picked: $1 / $5
  per Mtok in/out), or leave --model and --tier out to run on this
  session's own model." The person's own words after a no ride along.
  Nobody to ask is a session without an Ask (`-p`, `--non-interactive`) or
  a round dun added (`autoRound`): never allowed. A side call's no fails
  the call and lasts the session (it would ask again on every call); a
  side call's question waits in its call, as before.
- **A tier on a model without ZDR, nobody to ask:** it falls to the child
  default as before (that is checked in turn). With a person there, the
  tier's model is asked about; a no fails the spawn.

## Messages between sessions (as built)

The design is the decisions.md bullet "Sessions message each other,
whatever their agent". It is built in `internal/acpgw/msg.go`, with
`dun msg`'s session route in `cmd/dun/msgcmd.go`.

- **One namespace.** It holds the gateway's sessions, of every agent, and
  dund's live sessions, each by name or id.
  - A gateway session is named `<folder>-<agent>`, with `-2`, `-3` … when
    two share a name: `proj-fake`, `sub-claude`.
  - A dun session under dun-acp is one entry, with dund's name for it. Its
    `where` is `dun-acp+dund`.
  - Each entry carries its state (idle, working or asleep for the
    gateway's; dund's own), its agent, its workspace, dund's task line and
    "you".
  - A target `<host>/<name>` is refused with "messages between hosts are
    not built yet". `msgRemote` is the hook for the system's tunnel.
- **Reaching it.** There are two ways:
  - **The tools `dun_sessions` and `dun_send`**, named and shaped as in
    `dun mcp`. dun_send takes `session`, `text`, `timeout_s` (default 600;
    0 sends only) and `no_wake`.
    - They come in a second MCP server, `dun-acp-msg`, which the gateway
      offers in every `session/new` and `session/load` beside
      `dun-acp-browser`, over HTTP (`/msg/mcp`) or the stdio shim.
    - It uses the same per-session secret as the browser server, so the
      gateway's own token does not open it.
  - **`dun msg` from the agent's bash.** `dun msg --who` and
    `dun msg <to> <text>` first try `$DUN_CTL`'s `msg.who` and `msg.send`
    with `$DUN_SESSION_TOKEN`.
    - Under dun-acp that is the gateway's mcpx socket, so the message goes
      as that session.
    - Anywhere else (a dun session's own socket answers "unknown method",
      or there is no socket), `dun msg` talks to dund as before.
- **Delivery to a gateway session** (`Agent.deliver`):
  - **Idle:** the message is sent as a prompt. A session whose process
    stopped while idle is woken for it.
  - **Busy:** it is sent as `_session/steering`. If the agent answers
    -32601, it is held and sent as a prompt when the turn ends; several
    held messages go as one prompt.
  - **`no_wake` to an idle session:** it waits and goes before the
    session's next prompt, whoever sends that prompt.
  - **What the agent receives.** The block's text starts with "[Message
    from `<name>` (a `<agent>` session, id `<id>`), through dun-acp. Your
    reply in this turn goes back to it; dun_send reaches it later.]".
    The block's `_meta["dunacp/from"]` is `{name, id, agent, msg}`. It is
    logged like any user message, so every desk and every replay has it,
    and the desk shows "from `<name>`" above the text, without the header.
  - **The reply** is the text of the turn that read the message, from the
    message to that turn's end. Its sender waits up to its timeout; if
    none comes, dun_send says "no reply within …".
- **dund's sessions** (with `dun-acp serve` only: `Server.UseDund`; tests
  never see the host's dund):
  - **Listed** with dund's `msg_who`.
  - **Sent to** with `msg_send`, as a dund listener named for the sending
    session. A dun session's `dunctl msg` reply to that name comes back as
    the reply.
  - **Every gateway session is a dund listener**, kept every 30 seconds.
    So a dun session sees it in `dunctl sessions` and reaches it with `dunctl msg`,
    and `dun msg <name>` from a shell reaches it. What arrives is
    delivered as above, from that dun session, or from "dun msg (a
    shell)".
- **Same system only.** Every session on this host may message every
  other. The person sees each message in the target's history, and in the
  sender's as the tool call that sent it.

**Tests.** `internal/acpgw/msg_test.go`:

- `TestMsgBetweenSessions`: who, send, the reply, the mark for a desk and
  in the log, by id, to itself, another host, nobody;
- `TestMsgToBusySession`: steered, and held then prompted for an agent
  without steering;
- `TestMsgNoWake`;
- `TestMsgToolsAndSocket`: offered beside the browser, the secret, the
  tools; `msg.who` and `msg.send` with a session's token, a wrong one
  refused.

`desk/src/session.test.ts` covers the mark.

**Headless e2e on 2026-12-11.** A gateway on its own port and DUN_HOME,
with two fake sessions and a `dun acp` session built from this tree:

- `dun msg --who` and `dun msg sub-fake …` from the fake agent's bash;
- the dun session listed once;
- dun calling `dun_sessions` and `dun_send` (through its own
  `dunctl mcp dun-acp-msg`) and getting the fake's reply;
- a fake session messaging dun, which answered in its session;
- `dun msg sub-fake …` from a plain shell reaching the gateway session
  through its dund listener.


## Session names and loops (as built)

Carl, 2026-12-12: "The agents don't have the ability to start a loop, or
rename themselves. As such, it's incredibly hard to tell the sessions
apart." Built in `internal/acpgw/names.go` and `internal/acpgw/loops.go`.
The tools come in `dun-acp-msg`, beside `dun_sessions`, so every agent has
them. The design is the decisions.md entry "Sessions name themselves;
loops are the gateway's".

### Session names

- **A session's name, one order on every surface** (Carl 2026-12-28; the
  desk's `hosts.ts sessionName`, and `nav/model.ts navName` for a row):
  1. its own title: the name set by the person's Rename or `dun_rename`,
     else the agent's own. A name equal to its folder's counts.
  2. what it was asked: the ask layer's title, else the telling words of
     its first message.
  3. its folder's name.
  A stamp is no name (`hosts.ts stampTitle`): dund's `<folder>:<time>`,
  the session's id or a prefix of it, dun's `[dun] …` and `[dun-acp] …`.
  The side bar's row, its trees, the switcher, the title bar, the tab,
  the host window, Scheduled and the chat's details name it so. The
  desk takes its own title from its socket, else from its host's
  `/sessions` row.
- **`dun_rename {title}`** sets the calling session's title. The title is
  one line, spaces collapsed, at most 40 characters.
  - The gateway makes a `session_info_update` with the title, records it
    in the session's log and sends it to every desk on the session. A
    desk takes it as it takes an agent's own title, so the side bar, the
    switcher and the window title change at once.
  - It is kept in `<home>/titles.json` too. `/sessions` reads its titles
    from there first, since it scans only the start of a log. An agent's
    `session/load` replay starts the log over without the gateway's
    update, so the gateway sends the title again after such a load, when
    dun_rename's title is still the latest.
  - The latest title wins between the agent's and dun_rename's: an
    agent's own title after a dun_rename replaces it, in titles.json as
    well. The person's name is not replaced (below).
  - `dun_sessions` shows a session's title as its task.
- **The person's rename** (2026-12-15: "no obvious way to rename
  sessions"). It is the side bar's row menu's Rename…, which makes the
  row's name a field: Enter renames, Esc leaves it. It goes to
  `POST /sessions/rename {agent, sessionId, title}`, with the title kept as
  dun_rename's is.
  - A session the gateway holds is renamed as dun_rename renames it: in
    its log, and on every desk.
  - A session only in the logs gets its new title in titles.json, by
    `person`, which `/sessions` reads.
  - It also counts as the latest title, sent again after a load. An
    agent's own later title does not replace it: the gateway logs and
    sends the person's in its place (`names.go noteTitle`). A later
    dun_rename does.
- **A dun session is named beside its turns** (2026-12-23, aw4
  i_1majer4nm3rk5bvagrk8p1, i_1majka2dvbhwms3we8gg53). When a new
  session's first turn ends with no title and its agent offers
  `_dun/session/name` (initialize's `agentCapabilities._meta["dun/name"]`:
  dun), the gateway asks it for a name at once, instead of the nudge.
  - dun answers with one side call (harness `NameSession`, kind `name`):
    the person's first message and the latest answer, quoted, and "3
    words or fewer". Not a prompt, so not a turn: the session is not
    marked working, nothing is added to its conversation, and a message
    the person sends meanwhile neither waits behind it nor is steered into
    it. Its spend is the session's, as every side call's.
  - The title is given as dun_rename gives one: in the log, to every desk,
    in titles.json (so it is sent again after a load) and in the host's
    model at once. A title the agent, the person or dun_rename gave first
    wins; a failed call leaves the session as it was (its first words).
  - It goes once per session, to a session started with `session/new`
    through this gateway, as the nudge does; it needs no `dun-acp-msg`.
- **The nudge**, for an agent without `_dun/session/name` (Claude Code,
  Codex). A new session's first turn may end with no title. Then
  the gateway sends it one prompt: "[dun-acp] Not from the person: name
  this session for the task at hand: call dun_rename with a title of 3
  words or fewer (shorter is better). Reply with nothing else." Its tag
  is one dun reads as a message in the person's place (harness
  `autoTag`), so the nudge's turn is not the person's: it archives no
  finished steps and sets no goal (before, "[From dun-acp, …" read as
  the person's, and a plan's done steps went from view mid-plan).
  - Its block carries `_meta["dunacp/nudge"] = {kind: "rename"}`. The desk
    shows it as a muted note line, "Asked the agent to name this session",
    not as the person's message.
  - It goes once per session, and only to a session started with
    `session/new` through this gateway. A resumed or rebuilt session has
    had its first turn already.
  - It does not go to a session that was offered no `dun-acp-msg`, since
    it could not call the tool. Nor does it go to one the agent or
    dun_rename has titled.
  - **Its timing.** The nudge waits 2 seconds after the first turn's end
    (`renameNudgeAfter`). An agent that sends its own title a moment
    later is not nudged. If a turn starts in those 2 seconds (the person's
    next prompt, the desk's queued message, a held message), that turn
    goes first, and its end arms the nudge again. So a prompt the person
    sends right after the first answer is never mixed with the nudge or
    steered into it.

### Loops

- **`dun_loop {prompt, every, count?}`** sends the calling session
  `prompt` as a turn every `every`.
  - `every` is a Go duration: `5m`, `1h`, `1h30m`. The shortest is 1m.
  - `count` stops the loop after that many firings. With no count, it runs
    until stopped.
  - Each session has one loop. A new dun_loop replaces it.
  - The prompt's block carries `_meta["dunacp/loop"] = {every}`.
- **A gate** (`gate`, after dun's own `dunctl loop gate` and
  `/loop --gate`) is a bash command run in the session's folder before
  each firing (`internal/acpgw/loopgate.go`).
  - The loop fires only when the gate exits 0. Any other exit skips that
    firing quietly, and the next one is scheduled as usual.
  - The loop's info counts the skips since it last fired and keeps the
    gate's last exit code, for the tooltip (dund's `Gated` and
    `GateLast`: the loops run on dund's trigger engine,
    docs/scheduling.md "One engine"). A skip is logged only with
    `DUN_ACP_DEBUG` set.
  - The gate runs off the engine's look, in a process group of its own,
    for at most 60 s (`gateTimeout`) and under half the interval (a 1m
    loop's gets 30 s). Past that the whole group is killed, and the
    timeout counts as a failing exit (-1). The output kept is capped at
    4 KB. A pass fires at the engine's next look, after the session is
    checked again: a turn begun meanwhile defers it, and the gate runs
    again then.
  - A failing gate skips without bringing back a session the gateway
    does not hold.
  - **The person allows every gate.** The gateway runs a gate on the
    model's word, outside the agent's own permission prompts. So a
    dun_loop with a gate, or a new gate from **`dun_loop_gate {gate}`**,
    first sends the session's desks a `session/request_permission` of
    the gateway's own. The question shows the exact command (as `$ …`)
    and the folder, with Reject on the left and Allow on the right.
    - The loop starts, or its gate changes, only once the person allows
      it. A reject changes nothing.
    - With a desk on the session, the tool waits for the answer, up to
      5 minutes. With none, the question waits for a desk to attach, and
      the tool answers at once that it waits on the person.
    - A loop without a gate needs no approval, and neither does clearing
      a gate (`dun_loop_gate {gate: ""}`).
    - The folder allowed is kept with the gate in loops.json, so the
      gate runs there after a restart with no new question.
- **`dun_loop_stop {}`** stops the calling session's loop. A desk stops it
  with `_dunacp/loop/stop {sessionId}`, which answers `{stopped}`.
- **A running turn.** A firing that comes due while a turn runs waits for
  the turn's end. At most one firing waits, however long the turn runs.
- **Restarts.** Loops are kept in `<home>/loops.json`; `dun-acp serve`
  runs them (`Server.StartLoops`).
  - An overdue loop fires once after a restart, not once per missed
    interval. Its next firing is counted from that one.
  - A session the gateway does not hold yet (it restarted, and no desk
    has reattached) is brought back from its log first, as a desk's
    session/load would bring it.
  - A loop whose session is gone (ended: no session, no log) is dropped,
    and the drop is logged.
- **What the desks see.** A `_dunacp/loop` note carries
  `{sessionId, loop: {every, prompt, next, left} | null}`. It is sent when
  the loop is set, after each firing and at its end, and it is in the
  session's log. It is also sent again after a load's replay.
  `/sessions`' rows carry `loop` too.
  - The side bar row shows ↻ after the session's name, with the tooltip
    "Loops every 5m: `<prompt>`", or with a gate "Loops every 5m, if
    `make check` passes: `<prompt>`". After a skip the tooltip adds
    "(skipped 2 times; last exit 1)".
  - The row's menu has **Stop loop**.

**Tests.**

- `internal/acpgw/names_test.go`:
  - `TestRename`: the desk gets the title, /sessions lists it, the length
    cap; the title is kept over a restart and sent after the agent's
    replay; the agent's later title wins.
  - `TestRenameNudge`: once, after the first turn; none for a titled or
    renamed session, nor without the tools.
  - `TestRenameNudgeNotOnResume`.
  - `TestRenameNudgeAfterTheNextPrompt`: the person's turn goes first.
- `internal/acpgw/loops_test.go`, on a fake clock (`loopHub.now`, with
  `tick` called by the test):
  - `TestLoopFiresAndCounts`: fires when due and stops at its count;
    every under 1m is refused.
  - `TestLoopWaitsForTheTurn`: no stacking.
  - `TestLoopReplaceAndStop`: also covers the desk's stop.
  - `TestLoopAfterRestart`: the overdue loop fires once, and the ended
    session's loop is dropped.
- `internal/acpgw/loopgate_test.go`:
  - `TestLoopGate`: the question comes first; then exit 0 fires and exit
    1 skips; dun_loop_gate changes the gate (asking again) and clears it
    (asking nothing).
  - `TestLoopGateRejected`: no loop, and no gate.
  - `TestLoopGateWaitsForADesk`.
  - `TestLoopGateTimeout`: the firing is skipped and the gate's
    background `sleep` is killed with its group.
  - `TestLoopGateAfterRestart`: the gate is kept, allowed already, and a
    failing one skips without bringing the session back.
- `desk/src/session.test.ts`: the nudge line, and the loop note.
- `desk/src/nav/loop.test.tsx`: the ↻, its tooltip, and Stop loop.

## Agents on a host (as built)

Carl 2026-12-11: "When we start an agent in a host, we should be able to
select any agent, and it should be able to see what ACP enabled agents we
have on the host; if none, we propose dun." The decision is decisions.md
"dun-acp finds a host's ACP agents, installs dun from its signed release,
and pins sessions to their install". Code: `internal/acpgw/detect.go`
(finding and verifying), `managed.go` (the managed dun), `agents.go` (the
gateway's routes and state), `pin.go` (sessions pinned to an install),
`cmd/dun-acp/agentscmd.go` (the CLI), and the desk's `src/agents/`.

### Finding agents

At start (`serve --detect`, on by default) and on Refresh, the gateway
gathers candidates, in this order, and verifies each:

| Source | What | Run as |
|---|---|---|
| `agents.json` | every entry, as written (highest priority; its name is its id) | its `command` and `args` |
| managed | the dun dun-acp installed (`dun.managed`) | `<dir>/dun/<version>/dun acp` |
| PATH and install folders | the table below, by file name | the table's arguments |

| Kind | Files | Arguments | Setup guide |
|---|---|---|---|
| dun | `dun` | `acp` | github.com/iodesystems/dun |
| claude | `claude-agent-acp`, `claude-code-acp` (older name) | none | github.com/agentclientprotocol/claude-agent-acp |
| codex | `codex-acp` | none | github.com/agentclientprotocol/codex-acp |
| gemini | `gemini` | `--experimental-acp` | github.com/google-gemini/gemini-cli |

The table (`KnownAgents`) is the one place to add a kind. Nothing that is
neither on it nor in agents.json is ever run. The install folders searched
beside PATH (a service's PATH is short) are `~/.local/bin`, `~/bin`,
`~/go/bin`, `~/.npm-global/bin`, `~/.bun/bin`, `~/.volta/bin`,
`~/.cargo/bin`, `~/.local/share/pnpm`, `/usr/local/bin` and
`/opt/homebrew/bin`; `DUN_ACP_AGENT_DIRS` (a PATH-style list) replaces
them.

- **Verified, not assumed.** Each candidate is started with its arguments
  and sent one `initialize`; its answer's `agentInfo` (name, title,
  version) and `agentCapabilities` are kept. A program that writes
  something other than JSON-RPC ("not an ACP agent: it wrote …"), exits,
  or does not answer within 10 s (`DUN_ACP_PROBE_TIMEOUT`) is a failure,
  with its reason and stderr's tail. The probe is killed by its PID as
  soon as it answered or timed out; at most four run at once.
- **Cached by file.** A result is kept in `<home>/agents-cache.json`,
  keyed by the real path, size, mtime, inode, arguments and environment; a
  rebuilt binary is probed again. A failure about the file (not an ACP
  agent, refused initialize, exited, no `protocolVersion`, not found, no
  permission) is retried only on Refresh.
- **A dun script is probed again in the background.** A dun whose file is
  not an ELF, Mach-O or PE binary (a wrapper such as a `~/.local/bin/dun`
  that execs the build `managed.json` names) may run another build with
  its file unchanged: the bridge watcher's tick (every 30 s, while a dun
  session's process runs, or while the script's row failed) probes it
  again, success or failure (`Detected.script`, `LookBackground`): a
  script's failure is no more its file's verdict than its success.
  Requests reuse the cache. Other kinds' scripts (gemini,
  claude-agent-acp are node scripts) are not: only dun's sessions follow
  their install, and a probe of each would start node every 30 s.
- **A background look never probes a changed file.** A file whose state
  is not its cached probe's keeps that probe's row; the watcher's tick
  first detects changed files the settled way (below), so a file being
  written is not run half-written by the re-probe.
- **A session's process corrects the version.** A process the gateway
  started from a row's file, that file unchanged since the row's probe,
  that answers `initialize` with another version: the row, its label and
  the cache take that version (the file runs it now). No second probe:
  that answer is one, of that file, at that moment.
- **A transient failure is probed again in the background.** A start
  refused as busy (`ETXTBSY` past five tries 50 ms apart) or for want of
  processes, memory or descriptors (`EAGAIN`, `ENOMEM`, `EMFILE`,
  `ENFILE`), no initialize answer within the timeout, or the look's
  context ending say nothing about the file (`probeResult.Transient`), and
  are never its verdict. The bridge watcher's tick (every 30 s, while any
  row failed so, any agent's) probes each again, the file unchanged, every
  tick until it verifies or fails for a reason about the file
  (`LookBackground`). A look that answers a request (`/agents`, `/updates`,
  the desk's reads, a `dun-acp agents` command) reuses the failure and
  does not wait on that probe (`LookAnswer`); Refresh probes every failure
  (`LookRetry`). The first probe of a changed file is the request's, as
  above. A dun that answered before and fails so keeps its `/updates`
  row, at its last known version, its note starting "Not answering
  (<why>)", until a probe answers (`Detected.last`). The last known
  version is the last answer's; after the gateway's own release install,
  the build its install record names, while the file is as the install
  left it (`Detector.Installed`). Every
  failure is logged (`dun-acp: detect: <file> (pid N): <why>`, no pid for
  one that did not start).
- **A file that changed is seen without Refresh.** Each `/agents` and
  `/updates` stats every row's file (its symlinks resolved again): one
  whose size, mtime or inode is not what was probed, whose link now leads
  elsewhere, or that is gone, is detected again once it has kept still
  (the same on two looks 1 s apart, up to five looks; `Detector.Settle`,
  `After`), so a file still being written is not run. Only it is probed;
  a gone one is no longer offered. One look at a time; a request that comes
  meanwhile waits for it. The gateway's own writes do the same:
  `managed.json` and `updates-settings.json` (each install's last update
  run, the update timer's too) changing re-detect on the next look.
- **One install, one agent; deduped by real path.** Two names for one file
  (a symlink, PATH listing a folder twice) are one row. Each install has a
  stable id: the file name and its folder relative to the home
  (`dun.local-bin`, `dun.opt-dun-bin`, `claude-agent-acp.local-bin`);
  where that is not unique or not a valid name, the file name and 8 hex of
  the path's sha256. agents.json's keep their own names; one with the
  same command as a detected install hides that install's row.
- **Labelled to be told apart.** `dun v0.19.0-27 · ~/.local/bin (source
  build)`, `dun v0.20.0 · managed`: the agent's name and version (`-g<hash>`
  dropped), where it is, and for a Go binary whose build info says so,
  "source build" (`main.srcDir` set) or nothing (a release).
- **What it needs.** A dun with no model configured (dunconfig: no
  provider, or no main model) says `dun needs a model: run \`dun --setup\`
  on the host (or /login in dun's TUI)`; the desk shows it under the
  agent. Setting a model up from the desk is not built (aw4 issue).

`dun-acp agents` prints the same: agents.json's path, the managed dun's
state, each agent (`*` the default) with its path and what it needs, and
what failed and why.

### The default

New session starts with the host's default: the one set (`dun-acp agents
default ID`, or the Hosts window's selector; kept in
`<home>/agents-settings.json`), else the newest managed dun, else the
first found. A default that is no longer found falls back the same way.

### The managed dun

`dun-acp agents install dun` (or Install dun in the desk) installs dun
from dun's signed release for dun-acp's own use, never on PATH and never
over a dun the person installed:

- **Where.** `$DUN_ACP_HOME/agents` if `DUN_ACP_HOME` is set, else
  `$XDG_DATA_HOME/dun-acp/agents`, else `~/.local/share/dun-acp/agents`;
  each version in `dun/<version>/dun`, and `managed.json` saying which is
  current and which previous. A Mac uses the same `~/.local/share` path
  rather than `~/Library/Application Support`: dun-acp's other files are
  under `~/.config` and `~/.local` there too, and a path without a space
  is simpler in units and in agents.json.
- **Checked as dun-acp update checks itself.** The manifest's minisign
  signature with the keys this build pins (or an endorsed `key_next`), the
  trusted comment, the replay and downgrade refusals (the replay state is
  the same `update.json`), the archive's size and sha256; a version that
  is not a plain `vX.Y.Z[-pre]` is refused before it names a folder. An
  unsigned release, another key's, or a bad archive installs nothing and
  says why. A development dun-acp installs from the same signed releases:
  the check is the key's.
- **Updated with dun-acp.** `dun-acp update` (and its timer) updates the
  managed dun first, also in a development build, before it updates
  itself. A new version goes beside the old; the current one becomes the
  previous, and older ones are removed unless a process runs from them:
  each dund and engine started from a version folder holds a shared
  `flock` on its `.inuse` for its life (internal/managedrun), and a held
  folder stays until a later update finds it free. `dun-acp agents
  rollback dun` swaps them back. The gateway notices `managed.json`
  change on its next `/agents` and serves the new version for new
  sessions; the running ones move to it.
- **dund follows it.** A dund that runs a managed dun moves onto
  `managed.json`'s current when that is another version (an update, a
  rollback): it looks every 2 s, makes the upgrade pending, and re-execs
  into current once no turn, job or sub-agent runs; the engines on the
  link are adopted and move at their idle (engine-adoption.md). Before
  this (2026-12-23) a dund started from build 585 ran on after the
  updater removed 585's folder, spawned engines from that path, and every
  prompt failed with systemd-run's "Failed to find executable". A spawn
  from a removed file now says what is gone and how to restart dund; a
  bridge talking to an older dund turns that systemd-run error into the
  same fix. Such a dund (started through `dun acp` in a scope of its
  own) inherits the gateway's `INVOCATION_ID` and is not a service: dund
  is a service only as its unit's own process (`SYSTEMD_EXEC_PID`, else
  a `.service` cgroup not dun-acp's; under launchd, a label not
  dun-acp's), so it re-execs rather than hand over to no manager.
- **Running sessions move to it.** A session's process is the file it
  started until the gateway sees the new version; then it is moved, at the
  end of its turn if it is in one ("Bridges follow a dun update"). The
  previous version's file stays while it is the previous, for sessions
  that are only logs.

### Sessions pinned to their install

A session's log header (`logs/<agent>/<sid>.jsonl`) carries its install:
`"agent": {"id", "version", "path", "label"}`, the version being what the
process said in `initialize`. A later process for it (a wake after idle,
a `session/load` after a restart) runs that path, and must say that
version:

- the file is gone, or its agent no longer detected: **gone**;
- the file says another version (a rebuilt dun): **version**.

Either is the JSON-RPC error `-32050` with `data: {reason, pinned,
current, default}`; the session is not started on anything else. The
desk shows it on the session ("This session started on dun v0.19.0-27 ·
~/.local/bin, which is no longer on box.") with Not now (closes its
window) and, on the right, Continue with the default. Continuing is a
`session/load` with `_meta: {"dunacp/agent": {"accept": true}}` on the
same agent (pinned again to it as it is), or `{"from": "<old id>"}` on
another: the gateway moves the log to that agent's folder (refused while
the session runs, or when that agent already has a session of the id)
and rebuilds the session there from it. An agent whose install is gone
but whose logs remain is served as "gone" (initialize answers with
`_meta: {"dunacp/gone": true}`) so its sessions' desks are told rather
than refused. agents.json's shared-process agents are not pinned.

### Routes and the desk

`GET /h/<host>/agents` adds `defaultAgent`, `failed`, `agentSetup`
(`install: ["dun"]` and the setup guides, when nothing is found), and
`install` (the managed dun's install: `state`, `version`, `done`,
`total`, `error`) to each agent's `kind`, `version`, `path`, `source`,
`label`, `default` and `setup`. Each `/hosts` row embeds the host's
`/agents` answer whole (hosts.go `HostStatus` embeds `agentsAnswer`;
its `host` is the name the host calls itself, `name` this gateway's name
for it), and the hostless app's `/hosts` (relay/app.ts) spreads it the
same way, so all of it works relayed. `POST /h/<host>/agents/refresh`, `.../default {"id"}`
and `.../install {"kind": "dun"}` (asynchronous; the desk polls
`/agents`) answer with the new state.

In the desk, every place that starts a session (the empty desk, the side
bar's host rows, the folder picker, the phone's +, the switcher) lists
every agent by its label, the default first, or, with none, "No ACP
agents here", Install dun (its progress, its error) and links to the
Claude, Codex and Gemini adapters' setup. The Hosts window shows each
agent's source, path, id and what it needs, what failed and why, the
default selector, Install dun when there is no managed dun, and Refresh
agents. An agent other than dun is marked "no ZDR" in the picker and its
host-window row (Bless / Unbless there), and its start is asked about
first ("The data policy"; under a minimum, "Sandboxes").

### Sub-agents at once

Carl 2026-12-28; decisions.md "agents.max in the desk's settings". Code:
internal/acpgw nudges.go, desk/src/agents/SubAgentsSettings.tsx.

- **The row.** "Sub-agents at once" in the settings (Keyboard shortcuts,
  System…), one per reachable host, named when there are several. It
  shows dun's `agents.max` as a session there reads it now, and where it
  comes from: "Default.", "Set here (default 2).", or "Set by
  DUN_AGENTS_MAX=N in this host's environment, which wins over this
  setting." (the number read-only, no buttons). A number 1 to 16; Save
  (right) when it differs; Reset to default when it is set here. One
  line under it: "Running sessions use it within a second. One session:
  /limits agents N." (dun reads config.json's nudges live; docs/nudges.md
  "Config".) A host that answers no `/nudges` is left out.
- **The route.** `GET /nudges` answers `{settings: [{key, value,
  default, source, env, min, max}]}`, `agents.max` only. `POST /nudges
  {"key": "agents.max", "value": N}` saves it, `{"key": "agents.max",
  "reset": true}` removes it from config.json; both answer the settings
  and the writer's message. The write is `harness.EditNudge`, the code
  `dun nudges set|reset` runs (docs/nudges.md "Limits"). 400: another
  key, or a value outside 1 to 16. 409: the env var is set (read from
  the gateway's environment, which the dun it starts inherits); a reset
  is let through. Gated as every host route; not served in setup mode.
- **Running sessions** read a saved value within a second, mid-turn;
  none restarts (docs/nudges.md "Config"). A raise starts the queued
  sub-agents; a lower stops none: the running ones finish, new spawns
  queue. A session's `/limits agents N` wins there.

### Updates of the duns found

The hosts window's Updates section, and `GET /updates`, say for each dun
found here (and for dun-acp itself) where it came from and where it stands
against the newest signed release; the side bar's host row shows a dot
when one has an update. The managed dun is updated with dun-acp's own
install, a release dun with its own `dun update` (and, when its Update
automatically is on, by the update timer), and a go install, Homebrew or
source build is told how, never touched. docs/relay.md "What the desk is
told" has the check, the origins and the routes.

### Known gaps

- `dunctl` in a session's tools folder links to the host's own dun, not
  the managed one.
- The probe process the desk's `initialize` is answered from is the
  agent's at start; a pinned session's later process may be another
  version.
- Model setup from the desk is not built (see "What it needs").

## dund's sessions in the desk (as built)

Carl 2026-12-11: "I have a ton of sessions in intellij acp, why do they
not show up? ... I thought the ACP would still be using the dund system."
It does: IntelliJ runs `dun acp`, which is a dund client. The desk listed
only the sessions the gateway had logs of. The decision is decisions.md
"dun-acp lists dund's sessions through dun, and opens them as dun does".
Code: `internal/acpgw/dundsessions.go`; dund's origin in
`internal/dund/session.go` and `service.go`; the desk's `recent.ts`,
`SessionList.tsx`, `Switcher.tsx`, `nav/`.

- **What is listed.** `GET /h/<host>/sessions` adds dund's sessions to the
  gateway's own: those dund runs and the saved ones dun can resume,
  whatever started them (an editor, the TUI, the web app, another
  gateway). The list is dun's own `dun sessions --all --json -n N
  --workspace /` (`--workspace /`: no workspace first, newest first), run
  with the host's dun agent's file and environment. It is what `dun
  sessions` and the TUI's `/resume` list: dund's live columns for the
  sessions it knows, the session files for the rest, the last request
  read from the end of each listed transcript only.
- **Which dun.** The host's default agent when it is a dun, else the first
  dun (by name). A dund session is dund's, not one install's: every dun on
  the host talks to the dund its `DUN_HOME` names, so the default dun is
  the entry whose dund it is. An agents.json dun whose command is not dun
  itself (arguments other than `acp`) or that runs shared is not used.
  With no dun agent, nothing is added.
- **Each row** is a `/sessions` row with `dund: true` and:
  - `status`: **live** (an engine runs and a client follows it), **idle**
    (an engine, no client) or **saved** (stopped, or a file only);
    `state`, the engine's (busy, asking, idle);
  - `source`, who started it: the editor's name without its version
    ("IntelliJ IDEA"), "terminal" (the TUI), "web" (the HTTP API),
    "dun-acp" (a gateway's own `dun acp`), else "dun";
  - `clients`, those attached now, by the same names;
  - `prompt` (the last request, one line, 200 bytes), `cwd` (its
    workspace), `updated` (its last activity) and `agent`, the dun agent
    it opens with.
- **Where the source comes from.** dund keeps each session's **origin**,
  the first client that said what it is (`client_state`: tui, or acp and
  the editor's `clientInfo`), or web for one the HTTP API created
  (`SessionSummary.Origin`, kept in `sessions.json`). The gateway also
  remembers every origin it sees (dund's, else the first named client) in
  `<home>/dund-origins.json` (first seen wins, the newest 5000), asking
  dund's socket every 30 s with `serve` (`ListSessions`, answered from
  memory). So a session an editor closed, which dund forgets, is still
  marked once it is only a file. A session dund forgot before either knew
  is "dun".
- **Shown once.** A gateway dun session is a dund session too. A dund row
  whose id is one the gateway holds or has a log of (its id, or the log
  header's `agentSessionId`), on a dun agent, is dropped; the gateway's
  row gets dund's `clients` ("also open in IntelliJ IDEA").
- **Paging.** `?dund=N` asks for N (default 30, at most 500; 0 skips
  dund). The answer's `dund` says `{up, agent, total, shown, asked,
  error?}`; the session list's **More…** shows 20 more rows, and asks the
  host for 30 more of dund's when it runs out and `total > asked`.
- **Freshness.** A listing is reused for 5 s (every list, the switcher and
  the empty desk ask at once), one `dun sessions` at a time. The desk asks
  again when the session list opens, and every 30 s while the page shows.
  dund pushes no list changes, so there is nothing to subscribe to.
- **Opening one** is `session/load` of its dund id and workspace on that
  dun agent, which the gateway sends to a `dun acp` of its own
  (`loadSession`). `dun acp` subscribes to the session when dund has it
  (live: attached beside the editor; stopped: dund starts its engine on
  the next prompt), else has dund resume the saved conversation
  (`Create` with `Resume`). Its replay, which dun streams before it
  answers, reaches the desk (it used to be dropped for a session the
  gateway held no log of). From then on it is a gateway session with a
  log, and its later loads are the gateway's.
- **Concurrent clients.** dund multiplexes a session's clients: each
  subscribes to the one event log, and a prompt from any of them is a
  message to the one engine, which takes them in turn. A bridge shows
  another client's prompt as the user's (`onEcho`), so a prompt from the
  desk shows in IntelliJ and one from IntelliJ in the desk. The unsafe
  case was two clients **resuming one saved conversation at once** (the
  desk and an editor opening it in the same second): each `Create` saw no
  session and spawned an engine on the same transcript. dund now holds a
  resume in progress per id; a second waits for it and gets the session
  it started (or fails with "session … is being resumed by another
  client" after the create timeout), which the desk shows as the load's
  error.
- **Relay and hostless.** It is `/sessions`, a host-scoped route: the
  relay and the direct path carry it as before.
- **The desk.** The session list's Previous, the empty desk and the
  switcher show dund's rows with a mark before the title ("IntelliJ IDEA ·
  live", "terminal · idle", "dun · saved"; green while live). The side
  bar lists the running ones the desk does not hold under **Running
  elsewhere**, with their source's initial; the phone's drawer is the
  same component. Opening any is one click (or Enter in the switcher).
- **Only this user's sessions.** The gateway runs dun as its own user
  with its own `DUN_HOME`, so dun reads that user's session files and asks
  that user's dund, and dund answers a connection with the sessions its
  peer's uid is a member of. The socket the gateway asks itself (origins)
  passes `ctl.CheckSocket`'s owner check first, as msg.go's does. Desk
  users are already the gateway's (its token or its sign-in).

**Tests.** `internal/acpgw/dundsessions_test.go` (a fake `dun sessions`):
live, idle and saved rows with their marks, the dedupe with the gateway's
own session and its clients, newest first, `?dund=2` and `0`, the
arguments, the origin remembered after dund forgets it, opening a dund
session (its replay reaches the desk, it becomes the gateway's, a second
desk attaches with the history), and dun refusing a load; `sourceOf`.
`internal/dund/origin_test.go`: the origin from the first client_state,
kept across a client change and a restart; web from the API; four
concurrent resumes of one saved session start one engine.
`desk/src/recent.test.ts`: the marks, More, Running elsewhere.

**Headless e2e on 2026-12-11** (a scratch `HOME`/`DUN_HOME` with its own
dund, dun and dun-acp built from this tree, the `tools/ux` stub model, a
Python ACP client standing in for IntelliJ with `clientInfo` "IntelliJ
IDEA 2026.3"): the editor's session listed as "IntelliJ IDEA · live" in
the empty desk, the session list and Running elsewhere; opened, with its
history; a prompt from the desk received by the editor client, and one
from the editor shown in the desk; the opened session listed once, as the
gateway's, with both clients; a saved session (forgotten by dund, a file
only) resumed from the switcher with its history and a new prompt; the
phone's drawer.

Not yet: the session window does not say another client has it open; a
saved session's mark is "dun" when dund forgot it before the gateway saw
it.

## A window per host (as built)

Carl's mockup, `docs/mockups/hosts.html` ("Nice. Very good"); aw4 issue
i_1m9ykndjf8sfbj18z8dq9d. One window per host replaces the stacked Hosts &
agents window: `desk/src/tiles/HostWindow.tsx` (the window),
`tiles/hostwin.ts` (its data, pure: tested in `hostwin.test.ts` and
`hostwindow.test.tsx`), `tiles/NewHost.tsx` and `tiles/newhost.ts` (the
setup), `tiles/ModelSetup.tsx` (the model step). A window is
`{kind: "host", host}` (id `host:<name>`), New host is `{kind: "newhost"}`;
a saved desk's old `hosts` window becomes this gateway's host window.

- **Opened from** the side bar's Hosts section (a host's name; its "update
  ready"; the gear opens this gateway's), the switcher ("Host <name>", "New
  host"), the empty desk's Hosts, and the update badge.
- **Header**: name; then address (its `hosts.json` URL's host, this page's
  for this gateway), how it is reached ("this gateway", "through <desk's
  gateway>", "by the relay", "direct, this machine", "peer to peer"),
  uptime (`/host`'s `started`) and today's spend (the side bar's
  `todaySpend` over this host's rows); Terminal and Browser icons.
- **dun-acp**: its version and "up to date", or (amber) "vA → vB is ready"
  with What changed (left: the release's summary, shown on click) and
  Upgrade <host> (right). The line under it says what happens to running
  work from `/host`'s `turns`: Upgrade is `POST /host/upgrade`, which waits
  until no session has a turn in flight, then starts dun-acp's update
  (the restart); the sessions come back from their logs. Without an update
  timer the command is shown with Copy.
- **Failed reads** (`desk/src/readfail.ts`; Carl 2026-12-28: his Mac's
  older gateway answered `/updates` with 405, the desk dropped it, and the
  Mac was never offered its update): under dun-acp's line, one amber line
  per kind of read of the host that failed: updates (`/updates`), this
  host's details (`/host`), shares (`/shares`), files (`/resolve`),
  folders (`/fs/dirs`, a new session's folder). It
  names what failed and why: "Couldn't read updates: this host is on
  v0.26.0-rc.2.dev.682 and needs an update" (a 404 or 405, no route: the
  version from `/hosts`), "Couldn't read updates: 502 from the host",
  "Couldn't read files: no answer from the host", else the host's message.
  The next read of that kind that works clears it. Each reader reports
  to `readfail.ts` and keeps no error of its own; a failed action is
  still a toast.
- **Running**: the host's sessions working or waiting (waiting first), each
  with its status icon, state, age and cost, and the background jobs of
  the sessions the desk holds. **Sessions**: the rest, newest first, three,
  then "N more".
- **dun versions** ("Agents" when a non-dun agent is among them): every
  agent found, hidden ones too, with where it is and how many of the
  host's sessions use it. The star is the default (`/agents/default`);
  clicking another's moves it. The switch hides one from New session and
  the switcher (`agentsOf` leaves hidden ones out; its sessions stay):
  `POST /host/hide`, kept in `agents-hidden.json` in the gateway's home,
  said on each `/agents` row as `hidden`. The default cannot be hidden.
  A dun with no model says "needs a model", which opens the model step.
- **MCP servers**: the global scope's (`mcp.json`: every session's on the
  host), transport (stdio, http, podman, dun's own, or "from <host>" for a
  host-provided one) and health (an mcpx
  server's from the gateway's runner; an inline one's is each session's).
  A problem is amber with its fix: "not installed", "did not start",
  "sign in again" (a 401 or 403 from the server); a row opens MCP & rules.
- **Offline**: the last state seen up in this page, faint, "offline · last
  seen 14:02", Forget (left: Remove, or Remove from hosts.json) and Try
  now (right).
- **Phone**: the same window as a screen; MCP servers and Sessions start
  folded to their counts.

`GET /h/<host>/host` (internal/acpgw/hostinfo.go):

```json
{"host": "box", "started": "2026-12-12T09:00:00Z", "hidden": ["dun.old"],
 "turns": 1, "upgrade": {"state": "waiting", "since": "…"},
 "mcp": [{"id": "github", "transport": "http", "via": "mcpx", "on": true,
          "state": "failed", "auth": "needs_login", "error": "…", "tools": 0}],
 "mcpError": "…"}
```

`POST /host/hide {"id", "hidden"}` and `POST /host/upgrade` answer the
same; `POST /host/model-check {"url", "key"}` answers `{"ok", "refused",
"models", "error"}` (the key goes only to that URL's `/models`);
`GET /host/local-models` answers `{"servers": [{"name", "url", "models"}]}`
(Ollama, LM Studio, llama.cpp, vLLM on their usual loopback ports).

### New host, and the fresh user's story

The same window as a setup: each step ticks as the host reports it
(`newhost.ts newHostSteps`). In the hostless app: **Run this on the new
machine** (the pairing line with the relay, Copy, "Download and check it
first", the code's time left), **Approve and name it** (its hostname,
renamable; the authenticator's code; Refuse left, Add the host right),
**dun on it** (found, or Install dun with its progress), **A model** (a
local server found on it, or a provider URL and key that stays there,
checked with the provider before it is saved), **First session** (Pick a
folder). On a gateway's own desk this machine is a host already: the
window starts at dun and the model (the local-first story) and says how
another machine joins (`hosts.json`). The first visit to the app is the
Welcome page: Make your system (this browser's key, the authenticator's QR
and code; or join with a code), Add your first host (New host opens next),
a model and the first session. The empty desk says first when a host's dun
has no model.

Approve comes after the machine reports, not first as in the mockup:
the approval is of the change that adds the host, which needs the host's
key. The first host is approved with the authenticator's code, checked in
the desk (no host has the secret yet), and the new host approves its own
addition to the log the desk made (`Pending.confirmFirst`). A later host
is the **Approve** component (below): its addition is drafted, signed,
proposed and approved at a host of the system (a passkey or the code), the
answer's `totp_secret` and the log go to the new host (`Pending.join`),
and the desk carries the new log to the other hosts.

### Approving a change

Every change to a system goes through one component,
`desk/src/relay/Approve.tsx` (docs/relay.md "The desk, as built"):

```tsx
<Approve
  ask={{ op: "offer", subject: "mcp:desktop:files", value: b64(json) }} // or () => Ask | null | Promise<…>, awaited when approved
  action="Offer it"            // the primary button's words (right)
  onDone={({ approved, approval, at }) => …}  // approved: acpsys.Approved; at: the host's mailbox
  onCancel={() => …}           // Cancel (left); cancelLabel="Refuse" to rename it
  danger?                      // a removal
  avoid?={mailbox}             // a host not to approve at while another is on
  before?={async () => …}      // runs before the draft (an invite-only relay's vouch)
  disabled?                    // a field the caller holds is not ready
  left?={<button>…</button>}   // another way out, first on the left (Share…'s Stop sharing)
>
  <p>What the change does, in the person's words.</p>
</Approve>
```

`ask` is the `/_sys/draft` body (`log.ts Ask`: op add, remove, rename,
set, offer, withdraw; kind, key, dh, name, subject, value as the op
needs; byte values base64): a remove with a key goes to `/_sys/revoke`, a
rename to `/_sys/rename`, the rest to `/_sys/draft`. The component shows
the passkey as the approval where the device has one (and "Use the code
instead"), else the code's field; a wrong code says so and keeps the
proposal for another try; an expired (410) or stale (409) proposal is
drafted again on the next try. Errors are in the person's words
(`approvalWords`). Nothing else is drawn: no box, no border.

What the window shows for each failure (tested in `freshuser.test.tsx` and
`newhost.test.ts`):

| Failure | The window |
| --- | --- |
| No code from the relay | step 1 red: "The relay: <why>. Check the connection, then get a new code." New code |
| The code expired | step 1 red: "The code expired before the machine reported…" New code |
| A wrong code was tried (CPace) | step 1 red: "…this code is now spent. If that was not you, someone is guessing." New code |
| The install script fails on the machine | step 1 stays waiting; under the line: "If the script stops with an install.sh: line, that line says why: fix it and run the same line again while the code is good." (the script's last line is on the machine; it does not reach the app) |
| A wrong authenticator code, first host | step 2 red, "That code is not right…"; checked here, nothing sent: type it again |
| A wrong authenticator code, later host | step 2: the Approve window says "That code is not right…"; the proposal waits: type it again |
| Approved, but the new host did not join | step 2 red: "<why>. This pairing is spent…" New code (the log has its addition: Devices can revoke it) |
| Refused | step 2 red: "You refused it: nothing was added." New code |
| It joined but does not answer yet | step 3: "Waiting for <host> to answer through the system…" |
| It has no dun | step 3: "No dun on <host>. Install it…" Install dun; with no release to install from, red: install dun there |
| The dun install fails | step 3 red: "The install failed: <why>…" Try again |
| No model | step 4: "dun has no model on <host>: nothing here works until it has one." the model form |
| The provider refuses the key | under the form: "the provider refused the key (401): check the key…"; the key is cleared, nothing saved |
| The provider has no such model | "The provider has no model X: it lists …" |
| The provider does not answer | "no answer from <host>: <why>" |

## Trust: the one elevation (as built)

aw4 issue i_1m9zs2qc08c3can1bpjyec ("Offer and recommend running dun-acp
as a separate unprivileged user"); Carl's "sudo once, with trust" and
"trust first". dun-acp can run as a user of its own (`dun`), confined to
the folders its person grants it. Making that user, its service and its
grants needs root. Root is asked for **once**, at install, and that one
elevation sets up **trust** (agentkit's `trust`, at go.mod's agentkit).
Every later privileged step is a **trust run**: a script shipped in the
release, pinned by its sha256, that the person approves and root runs.
There is one code path for it, and no other way to root.

### What each install exposes (the security note)

- **As your own user** (the default line, no `--user`): no root at all.
  dun-acp and its agents can reach everything your account can: your
  files, git credentials, SSH and GPG keys, cloud logins, browser
  profiles. The desk labels this "your own user · less isolated".
- **As a separate user** (`--user dun`, recommended): dun-acp runs as
  `dun`, a system user with no login shell, in its own home
  (`/var/lib/dun` on Linux, `/var/dun` on a Mac). Its service is
  sandboxed (below). It reaches only the folders you grant it, through
  ACLs, and never your secret folders (below). Root changes only through
  runs you approve.
- **What does not carry over** to a separate user: your git credentials,
  your MCP servers' logins, dun's provider keys and your browser. They are
  yours, and the point is that it cannot read them. Log in again as `dun`
  where it needs them (an MCP server's sign-in, a provider key in the
  model step). The Security window lists what that user holds.
- **What a separate user still can do**: everything with the folders
  granted to it, and its own home. A run that root makes runs only a
  shipped script, with arguments the gateway checked against the
  script's own checks. A grant needs this device's signature, which the
  host never has.

### The one elevation

`install.sh --pair CODE --relay URL --user dun` (`internal/relay/
install.sh`) downloads dun-acp's release and checks its signature and
sha256 as before. The `dun-acp_<os>_<arch>.tar.gz` now carries `trust`
too (Makefile `archives`). Then it writes the shipped scripts out
(`dun-acp trust scripts DIR`) and runs `sudo sh trust-setup.sh …` (or
doas, or pkexec; a Mac asks for the password). That is the only root it
asks for. `trust-setup.sh` (`internal/hosttrust/scripts/`):

1. checks that it is root, that the person is not root, and that the user
   is not the person;
2. installs `/usr/local/bin/trust` (agentkit's; it is also the queue's
   drain, `trust exec --drain`);
3. creates the user (`user-create.sh`: `useradd --system`, no shell; on a
   Mac, `dscl` with a uid in 400–499);
4. installs dun-acp in `$home/.local/bin`, and the queue
   `/var/lib/dun-acp-trust/queue` (`root:dun 1730`). No install record
   (`dun-acp.release.json`): root never reads a file the person or the
   user can write, as a check then a copy in shell is a race a symbolic
   or hard link wins (to /etc/shadow, copied 0644 into the user's home).
   dun-acp's first update check, as the user, writes the record by a
   relabel, nothing downloaded (docs/notes/build-once-promote.md);
5. pairs as the user (`runuser -u dun -- dun-acp pair …`);
6. links trust. As the user, `dun-acp trust link` writes the gateway's
   `trust.json` and its link key, and prints the exec config
   (`trust.ExecConfig`; its bytes are read back with `ParseExecConfig`
   and checked with `Validate(ExecValidation{Hostname, RequireQueue:
   true})` before it is printed). That config pins every device in the system, each for
   root runs on this host only, with no secrets, for at most 15 minutes,
   and names the queue (`"queue"`). Once the system has a split key
   ("Split-key signing" below), a link pins that key alone, with the same
   scope. It goes to `/etc/trust/exec-link.json`
   (0600). A device added to the system later is pinned by linking again
   (`trust-setup.sh --link-only`). `trust exec --init --json` makes trust
   exec's own key and prints one `trust.ExecInit` line, and `dun-acp
   trust host-key` takes that line (its `link_key`, once its `names`
   include the host and its `queue`, when given, is the setup's);
7. installs the hardened service (`service-install.sh`), the queue's path
   unit (`dun-acp-trust.path`, `DirectoryNotEmpty=`, whose service is
   `trust exec --drain QUEUE`; on a Mac a LaunchDaemon on
   `QueueDirectories` with the same arguments), and a sudoers line for
   the person only:
   `carl ALL=(root) NOPASSWD: /usr/local/bin/trust exec *`, checked with
   `visudo -cf`. The dun user has no sudo, and its service has
   `NoNewPrivileges`.

### Moving a paired host in place

`trust-setup.sh --move-home DIR` — what `install.sh --user dun --move-home
DIR` runs; the Security window does not offer it until the move stops the
person's own units — moves
a host that is already paired and installed as its person's own user to the
separate user, with no new pairing. The one elevation does what it does for a
fresh install (the user, the build, the link, the service, the queue's units,
the sudoers line), except where the pairing goes: `DIR`, the person's
DUN_ACP_HOME, is moved to the user's home (`/var/lib/dun/.config/dun-acp`) and
chowned to the user — the pairing's system keys, the host's log and the
sessions move with it — and trust links again from where it landed, reusing
those keys. `--pair` beside `--move-home` is refused before anything changes:
the host keeps its pairing, its name and its label. So is a move onto a user
that already has a gateway home (`mv` would nest DIR inside it). Before the
move, the person's own gateway units (its `dun-acp` service, its update
oneshot and its update timer, or their launchd agents) are stopped and
disabled — best effort, since a host
installed with `--no-service` has none — so no unit is left running against a
home that has moved. The gateway that starts in the moved home then
offers each folder its sessions used (the cwd of the moved session logs,
`internal/hosttrust` `SessionFolders`) as a pending folder-grant run —
offered, not automatic: the move itself grants nothing, and the person
approves an offer in the window like any asked run. The person's MCP logins
and provider keys are in their own dun home (`$DUN_HOME`), which the move
does not carry: they stay the person's, and the window says what to log in
again.

### A run

The gateway embeds a trust **Authority** (`internal/hosttrust`
`Service`; Embedded, on the system's primary host: other hosts would
dial it, Delegated, which is a seam). Its socket is
`$DUN_ACP_HOME/trust.sock`, its runs are kept in `trust-store.json`
(`trust.NewFileStore`: every change saved before it returns, one process
per file by a flock on `trust-store.json.lock`; a second gateway on the
home is told "another gateway has this home's trust store open"), and its
audit in `trust-audit.jsonl`. `dun-acp trust status` reads the runs
beside a running gateway (`trust.OpenFileStoreReadOnly`, no lock).

1. **Ask**: the desk's `POST /host/trust/ask {"step", "arg"}`. The step
   is grant, revoke, restart, remove-service or remove-user (and
   `BuildStep`: install a build by its approved sha256). Each maps to a
   shipped script with fixed arguments. A folder is checked by the
   script's own rules first (`CheckFolderForm`, `Denied`), so a refusal
   comes back before anything is approved. The policy accepts only a run
   of a shipped script, on this host, as root, with no secrets. It
   answers the run, pending, with its draft: the grant's canonical bytes,
   the domain, and the key that must sign. The draft is the asking
   device's: the desk names its own key (`?device=` on `GET /host/trust`,
   `"device"` in the ask and the approve), the gateway passes its key id
   as `trust.Decision.Key` to both `Draft` and `ApproveSigned`, and the
   grant names that key. Any pinned device can approve; with no device
   named it is the first pinned. The run also carries trust's
   `fingerprint` (six base32 characters, drawn at the filing) and
   `fresh`, what an approval needs (`trust.View.Fresh`: `code+fingerprint`,
   `code`, or empty).
2. **The system's approval**: the desk proposes a system change, op
   `set`, subject `trust.<HostID[:16]>`, value
   `{"request", "grant": sha256(canon), "step", "summary"}`, approved at
   that host with the passkey or the authenticator's code (Approve with
   `at`). History has it. This is the run's Fresh vouch:
   `hosttrust.ApprovedIn` requires that change, approved, by the device
   that signs the grant, naming this request and this grant.
3. **The device's signature**: the desk signs domain ‖ canon with this
   device's key (`relayApp.deviceSign`, the system's Ed25519 device key,
   one of the pinned ExternalSigners), then sends `POST /host/trust/approve
   {"id", "canon", "sig", "device", "fingerprint"}`. The Authority checks
   it (`ApproveSigned`) and hands the run to the queue, as an empty file
   named by its id (a grant id, `trust.GrantIDRE`; the queue refuses
   any other).
   **The fingerprint** (agentkit v0.55, Carl's option 1): the window
   shows it beside the run it approves ("request code K7Q2AB"), and the
   desk sends it back with the approve, when `fresh` names it. The
   gateway passes the desk's as `trust.Decision.Fingerprint`; it never
   reads it from the pending request, which would make the check
   nothing. A missing or other one is refused before the run moves
   (`trust.ErrFingerprint`, 409 "the code doesn't match this request"),
   and the run stays pending. It is not in what the device signs: the
   system's approval names the request id and the grant's sha256, and
   the device signs the grant itself, so the proof is bound to the one
   request already. The fingerprint is trust's binding for a bare code,
   which dun-acp never takes.
4. **Root runs it**: the path unit runs `trust exec --drain QUEUE`, which
   checks each entry (its name a grant id, a regular file of at most 128
   bytes, not a link), removes it and runs it as `trust exec ID` would
   (docs/trust.md "The queue" in agentkit). trust exec claims the run
   over the gateway's link, checks
   the grant against its pins (the device's key, the scope), checks the
   script's sha256, and runs the script in a clean environment. Then it
   reports the result, which the run shows. A restart is delayed 10 s
   (`systemd-run --on-active=10`) so the report goes out first.

### Split-key signing

The system's split key (agentkit's `trust/keypart`, dev 8050edc, a nested
module; aw4 i_1m9zsy82t3cqk03tn4ctm9): FROST-ED25519-SHA512-v1, 2 of 3.
Part 1 is on the system's **primary host**, part 2 on the person's device
(sealed under its passkey's PRF), part 3 is the backup. Root runs are
signed by it once root pins it; then no device signs one alone, and a
host alone signs nothing.

The ceremony's logic is keypart's. dun-acp mounts it and implements its
hooks (`internal/trustkp`):

- **Store**: `keypart.json` in the gateway's home (part 1 and the wraps,
  0600, flocked).
- **Passkeys**: the devices' passkeys from the system log
  (`passkey.<device id>`), with the log's counters. Each tap's counter is
  a compare-and-swap (`acpsys.Host.PasskeyUsed`). There is no Registry:
  a passkey is registered by the log's own flow, so keypart's
  `/passkeys/register/*` and `/passkeys/remove` answer 404.
- **Approve**: every Begin's `ref` is the hash of a change the device
  proposed at the primary. The tap approves that change, and the
  ceremony's challenge and assertion become the log's proof
  (`acpsys.Host.ApproveVerified`). The proof is not checked again, since
  keypart already moved the counter. So one tap is both the History
  entry and the signature. The change must say what is signed: a run's
  `trust.<host>` approval names the request and the grant's sha256, and
  the split's proof names the `trust.keypart` setting (this host, this
  key). Anything else is refused at the tap.
- **RP.Check**: the log's own origin check (sysorigin).
- **Notify**: each event is kept in `trust-events.jsonl`, as keypart's
  `Event` JSON is, and pushed to the
  desks as `_dunacp/trust` `{host, event}`.
- **Host**: this host's id.

A device calls keypart through its tunnel to the primary:

```
POST /_sys/keypart/<route>  {"method": "GET"|"POST", "origin": "<the page's>", "in": {…keypart's body…}}
```

The answer is keypart's own status and JSON. `GET /history` is dun's: the
host's records, newest first, and whether it is the primary. The person is
`Person{Sub: the device's id, Name, Owner: a device of the system, Recent:
unlocked here, Origin: the origin the desk claims}`. A tunnel stream
carries no Origin a browser set. The claim is safe because keypart checks
that the tap's own origin (in the signed clientDataJSON) maps to the same
RP ID. A wrong claim fails the tap; it cannot widen what the tap allows.
Neither the bodies nor the answers are recorded: a split carries part 1,
and an unlock carries a wrap.

- **The primary** is the host the `trust.keypart` setting names
  (`{host, key_id, group}`). Before a split, it is whichever host the desk
  splits at. The split's proof tap approves that setting, so the log names
  the key before the key signs anything. Another host answers its
  ceremonies 409 `not_primary`, naming the primary.
- **A run on another host** is drafted there; its grant names the split
  key (`DraftView.split`). The desk proposes the run's approval at the
  primary and begins `POST /draft/begin` there with the draft's domain,
  canon and key, and with the proposal's hash as `ref`. After the tap and
  the round, it delivers the signature to that host's `/host/trust/approve`
  (with the approving device). That host checks that its log has the
  approval, which arrives by gossip. Its Authority has the split key from
  the log's setting, as an external signer, and reloads its keys when the
  setting changes (`trustkp.Watch`, keypart's `Reload`). A refused
  reload is keypart's `key.reload_failed`, through Notify.
- **Root's pin.** Moving root runs to the split key is a re-link
  (`trust-setup.sh --link-only`). It writes `trust.json`'s `split` and an
  `exec-link.json` that pins the split key alone. The gateway reads
  `trust.json` at each draft, so a re-link counts at once. Until then,
  devices sign with their own keys, as before.
- **The desk's client** is `desk/src/relay/keypart.ts`. It recomputes the
  challenge and refuses a tap over other bytes. The challenge is
  SHA-256 of the domain, the ceremony, the kind, SHA-256 of the message,
  SHA-256 of the comment, SHA-256 of the ref, the host's commitment and
  the nonce; an empty comment or ref hashes as SHA-256(""). The client
  signs the device's FROST round with `@noble/curves`, and drops the PRF
  results before Unlock. dun's passkeys carry the device's key as their
  WebAuthn user ID, which the PasskeySource gives keypart
  (`Passkey.UserID`), so the tap's `userHandle` goes as it is. It is
  checked against keypart's
  `client_vectors.json`, copied to `desk/src/relay/testdata/`. New
  passkeys ask for PRF at creation (`extensions: {prf: {}}`).
- **Security → Trust** says whether root runs here are the split key's,
  that a run is given no secret, and the split key's History. A tap whose
  round never signed reads "approved, not signed".
- **Setting up the split** (`relay/keypartflow.ts` `setUpSplit`): while
  the system has none, Trust offers "Set up the split key…" (Cancel,
  Split). The device deals 2-of-3, proposes the `trust.keypart` setting
  at this host (which becomes the primary), hands it part 1 (`/split`,
  ref the proposal), and runs the proof. The one tap approves the
  setting and seals part 2 here: keypart's device record v1 (trust's
  device.mjs), mode `prf`, AES-256-GCM under HKDF-SHA256(the passkey's
  PRF output ‖ the host's wrap), in localStorage
  `dun.keypart.part.<minisign id>`. Part 3, as its `trust-part-v1.` text,
  is shown once, to keep off this device: in a password manager, or the
  downloaded file kept somewhere safe or printed (Done, Download part 3).
  A passkey with no PRF keeps nothing here; part 2 is then shown too, to
  keep the same way. The device-key fallback (mode `device`) is not
  offered.
- **Approving a split-key run** (`approveWithSplit`): the window shows the
  run with Refuse and Approve. One tap: the run's approval is proposed at
  the primary, `/draft/begin` starts with the proposal as ref, and the
  device checks that the ceremony is that draft. The tap opens the sealed
  part. With no copy here, the window asks for part 2 or 3 pasted from
  the backup, and seals it for next time. The round is signed, and the
  signature is delivered to the owning host's `/host/trust/approve`,
  with the run's fingerprint, retried while gossip brings the approval
  (409, up to five tries).
- **Re-linking.** A host whose root is not pinned to the split key yet
  shows the system's key and the re-link command with Copy.

Secrets exposure has nothing to show: a run here is given no secret, and
agentkit's API reports no other exposure.

### The scripts (sha-pinned, shipped)

POSIX sh in `internal/hosttrust/scripts/`, embedded in dun-acp, each run
by its sha256 (`hosttrust.Scripts`, `RunScriptBySHA`). Tested with a fake
root and command shims in `scripts_test.go`.

- `service-install.sh`: the system unit, `User=dun`, `Group=dun`,
  `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=tmpfs`,
  `ReadWritePaths=<home> <queue>`, `PrivateTmp=yes`,
  `ProtectKernelTunables=yes`, `ProtectKernelModules=yes`,
  `ProtectControlGroups=yes`, `RestrictSUIDSGID=yes`,
  `LockPersonality=yes`, `UMask=0077`. With it come an empty grants
  drop-in (`dun-acp.service.d/grants.conf`), the restart-on-update path
  unit, and the update timer. On a Mac it is a LaunchDaemon with
  `UserName`.
- `folder-grant.sh` / `folder-revoke.sh`: an ACL for the user (`setfacl
  -R -P -m u:dun:rwX`, the default ACL too, `--x` on the parents up to
  the home; `chmod +a` on a Mac), and a `BindPaths=` line in the drop-in
  (with `ProtectHome=tmpfs` the folder is the only one of the home it
  sees). Refused: the home itself; a symlink at any component; a folder
  the person does not own; system folders (`/etc`, `/home`, `/Users`, …);
  and the deny list (`.ssh`, `.gnupg`, `.aws`, `.kube`, `.docker`,
  `.password-store`, `.config/gh`, `.config/dun-acp`, `.local/share/
  keyrings`, `Library`, …).
- `service-restart.sh`, `service-remove.sh`, `user-create.sh`,
  `user-remove.sh` (refused while its service is there; its home is
  kept), `build-install.sh` (a release archive in the user's home, by its
  approved sha256).
- `trust-setup.sh` is not a run: it is the one elevation. The drain is
  agentkit's `trust exec --drain`, not a script of dun's.

### The routes

`GET /h/<host>/host` gains `"isolation": {"user", "separate", "person",
"folders"}`. `GET /h/<host>/host/trust` (`internal/acpgw/trust.go`):

```json
{"isolation": {"user": "dun", "separate": true, "person": "carl", "folders": 1},
 "linked": true, "hostKey": true, "host": "box", "unit": "dun-acp",
 "subject": "trust.0123456789abcdef", "devices": ["<base64>", …], "device": "<base64: the first>",
 "steps": ["grant", "revoke", "restart", "remove-service", "remove-user"],
 "scripts": [{"name": "folder-grant.sh", "sha256": "…", "run": true}],
 "machine": {"folders": ["/home/carl/src/dun"], "hardening": ["User=dun", "NoNewPrivileges=yes"], "installed": true},
 "runs": [{"id", "state", "script", "sha256", "args", "summary", "created",
           "decided", "ended", "draft": {"device", "key", "domain", "canon", "sha256"},
           "result": {"exit_code", "stdout", "stderr", "error"}}],
 "sandboxes": {…GET /host/sandboxes' answer…}}
```

`POST /host/trust/ask {"step", "arg", "device"}`, `/approve {"id", "canon",
"sig", "device"}` (base64; `device` the approving device's key, which
`GET /host/trust?device=` drafts for) and `/deny {"id", "reason"}` answer
the run. A reason trust refuses as key-like (`reason_secret`) answers 400
"this looks like a key or token: rephrase or drop it". A host as its
person's own user answers 409 to these; a step the scripts refuse
answers 400. With no system approval, a bad signature or a stale draft,
`/approve` answers 409. `sandboxes` is the sessions' sandboxes
("Sandboxes (as built)" below).

### The desk

- **The host window** has one line, "runs as dun · 3 folders ·
  Security…" (or "runs as carl, your user"), which opens **Security**.
- **Security** (`{kind: "hostsec", host}`, id `hostsec:<host>`,
  `tiles/HostSecurity.tsx`, `tiles/hostsec.ts`) shows:
  - which user the host runs as, and what that exposes;
  - Can reach: the folders, each with Remove, and Add folder (asked,
    then approved: Refuse on the left, Approve on the right);
  - Sandbox: the unit's lines;
  - Privileged changes: the runs;
  - Held by dun: MCP logins and provider keys, and what does not carry
    over;
  - Trust: linked or not, the scripts with their sha256, and "Remove the
    helper", a command shown with Copy, since removing it is root's;
  - Sandboxes (below).

  A host as your own user offers "Set up a separate user…" (New host).
- **New host** offers the separate user first. Its line has `--user dun`
  and says it asks for root once; "Run it as your own user instead" is
  the less-isolated line. The steps are then: run (trust first), approve,
  **Its folders** (Add folder… opens Security; it ticks when one is
  granted; your own user is "less isolated"), dun, the model, the first
  session.

Moving a host that runs as its person to a separate user in place is the
move elevation (`trust-setup.sh --move-home`, `install.sh --move-home`, the
Security window's move line): the person's DUN_ACP_HOME moves to the user's
home, is chowned to it, and nothing pairs again — the host keeps its pairing,
its name and its label, and its sessions go with the home. What remains of
moving the host — stopping the person's own units — is the rest of aw4
i_1m9zv41wdeactx7wd5x3jw. The sessions' folders are offered as runs when the
gateway starts in the moved home (above).
Not built: pinning a device added after the link without linking again (key lists);
the desk's split setup and split-key approval ("Split-key signing"
above, aw4 i_1m9zsy82t3cqk03tn4ctm9); Delegated Authorities on other hosts.
docs/decisions.md "Trust, the one elevation: what was left open" has the
reasons.

## Sandboxes (as built)

aw4 i_1m9zsm0bh0bznfmgm0s9qp (Carl 2026-12-16: "running a session can be
chosen to use an available sandbox. And host and systems can
have a minimum security profile (expanding on a session requires secure
confirmation)", "Most of this is solved, we are in configuration and
plumbing"). The sandboxes are agentkit's isolation profiles
(`agentkit/isolation`, v0.52.0: docs/isolation-profiles.md there; dun
calls them sandboxes, "profile" meaning a session's work style only since
2026-12-17, decisions.md "One meaning of profile"): `open`, `loose`, `balanced`, `secure`,
`paranoid`, weakest first, each named exactly by its stamp (name,
revision, content hash: `isolation.LookupProfile`). dun defines none of
its own; "none" is no sandbox. dun's side is `internal/sandbox`.
Decisions: decisions.md "Isolation profiles: what was left open".

**Not enforced yet.** dun records, gates and reports a session's sandbox;
its exec does not run in an agentkit box yet, so a command at `secure`
runs as one at `none` (aw4 i_1ma0752xe41bskdabrzvcm). The Security window
says so.

- **Choosing one.** A session's sandbox is chosen when it starts: the
  desk's New session (a select beside the agent, dun agents only,
  starting at the host's default: "The default"), `dun --sandbox secure` (or
  `secure@v0.51`; `--profile secure`, its flag before 2026-12-17, is still
  read as it), an editor's `session/new` with `_meta: {"dun": {"sandbox":
  "secure"}}` (the bridge adds `--sandbox` to the engine's flags; a
  `profile` there that names a sandbox is still read as it). It is
  kept in the session's meta (`SessionMeta.box`), so a resumed engine
  runs at it; a kept stamp this release does not verify
  (`isolation.VerifyStamp`: an unknown or empty revision, another hash)
  is refused (start it again with `--sandbox`).
- **What a loosening is.** agentkit's `isolation.CompareProfiles` judges
  one stamp against another by content, per dimension: a loosening is
  anything the new sandbox allows that the old denies, on any dimension
  (`Loosens`), whatever the names or revisions. So `balanced@v0.50` to
  `balanced@v0.51` is the same, not asked. No sandbox (`none`, agentkit's
  zero stamp) is the loosest, judged by content too: moving from it
  loosens nothing; moving to it loosens every dimension from `balanced`
  up, and from `open` only `filesystem`, `syscalls` and `secrets` (the
  rules a profiled box always carries; `open` allows the rest). A stamp
  this release cannot verify counts as a loosening (asked). The ladder
  (agentkit's `ProfileNames`) only orders sandboxes for display.
- **Sub-agents and plan steps** run at the session's sandbox, or a
  stricter one (`dunctl agent run --step N --sandbox paranoid`;
  `--profile` still read); a looser
  one is refused, saying only the person widens it and which dimensions
  it would widen. A model, a sub-agent
  or a fallback never loosens: it can only ask.
- **The minimum.** The system and each host may set one: approved system
  settings (op `set`), `sandbox.minimum` (the system's) and
  `sandbox.minimum.<host id[:16]>` (the host's), each a stamp in JSON
  (empty: none; `profile.minimum` and `profile.minimum.<host>`, their
  subjects before 2026-12-17, are read when the new ones are unset).
  Both apply: a sandbox that loosens either is asked
  (`Minimum.Breaches`: one per minimum it is looser than, with the
  dimensions, the shape of agentkit's `ProfileFloorBreach`). A
  new dun session that names no sandbox starts at the stricter (the
  gateway fills in `_meta.dun.sandbox`; when neither loosens the other,
  the ladder picks, the later revision). A
  setting this release cannot read (an unknown revision, another hash)
  fails closed: every start is asked.
- **The default.** The system and each host may set one too (Carl
  2026-12-28: "system/host settings should have default isolation"):
  approved system settings (op `set`), `sandbox.default` (the system's)
  and `sandbox.default.<host id[:16]>` (the host's), each a stamp in JSON
  (empty: unset). Setting one needs the same approval as the minimum: a
  passkey or the authenticator's code, kept in History. A new root
  session that names no sandbox starts at the host's default, else the
  system's, else the minimum (the rule before defaults:
  `sandbox.Start`); the gateway fills in `_meta.dun.sandbox`. A default
  looser than either minimum gives the minimum, and the Security window
  says so ("Below this host's minimum (secure): new sessions start at
  secure"). A host's default cannot be `none` over a system's: empty is
  unset, so the system's applies. A default this release cannot read is
  skipped (the minimum still binds) and the Security window says why.
  The default is a starting point, not a floor: a named sandbox wins; one
  looser than the default but at or above the minimum asks nothing; one
  below the minimum is asked, as before. It applies where the minimum
  fills in a sandbox: a `session/new` through the gateway (the desk's New
  session, an editor on dun-acp). It does not apply to a sub-agent or a
  plan owner (each starts at its parent's, or stricter), a review (secure,
  or the minimum when stricter), `dun` run by a person without
  `--sandbox`, an editor on a bare `dun acp`, or a session dund starts on
  its own: none of these reads the system's settings today (they start at
  none, or the session's kept sandbox, as before).
- **Tightening is free; loosening is confirmed.** A start below the
  minimum, or widening a running session (to anything looser than it
  runs at, minimum or not), goes only with the person's confirmation: a
  system change, op `set`, subject `sandbox.loosen.<host id[:16]>`, value
  `{"request", "agent", "session", "sandbox", "hash", "from", "minimum",
  "summary"}` (a value with `profile` for `sandbox`, its key before
  2026-12-17, is still read), approved with the passkey or the authenticator's code at
  that host (`desk/src/SandboxConfirm.tsx`, the Approve component;
  History keeps it). The request is a nonce the desk makes; the
  `session/new` (`_meta.dun.sandboxApproval`; `profileApproval` still
  read) or the `session/set_config_option` of `sandbox` (the same
  `_meta`) names it. The gateway (`internal/acpgw/sandbox.go`) takes it only when the
  system's log has it approved, signed by a device, for exactly this
  agent, session ("" for a new one), sandbox ref and hash, and not used
  before; it records each in `profile-loosenings.jsonl` in its home (the
  file keeps its name).
  Without one the request is refused, JSON-RPC code -32051, data
  `{"need": "sandbox_confirmation", "subject", "agent", "session",
  "sandbox", "hash", "from", "minimum", "widens"}`; `widens` (and the
  message's "it widens network, filesystem") is agentkit's
  `LoosenedDimensions()`: past the minimum, or past the session's
  sandbox. Each record in `profile-loosenings.jsonl` keeps its `widens`. A host in no system has no
  minimum and cannot confirm: a running session is not widened there
  (start a new one).
- **Mid-session** a change is the `sandbox` config option (docs/acp.md
  "Config options"): dund's `switch_sandbox` restarts the engine at it,
  the same conversation, as a model switch does.
- **Another agent's sessions** (Claude Code, Codex, any ACP agent other
  than dun) carry no sandbox: they run at none, the loosest (Carl
  2026-12-16; decisions.md "Agents other than dun: no profile, a pick
  without ZDR"). With no minimum nothing is asked. Under a minimum,
  starting one is a loosening to none, confirmed exactly as a dun
  session's is (the same subject and value, `sandbox` and `hash` empty,
  used once, recorded in `profile-loosenings.jsonl`), whatever
  `_meta.dun.sandbox` the request names; the Security window lists the
  session, "<agent> · no sandbox · below the minimum", with who
  confirmed it. Such an agent's start is also asked about without ZDR
  ("The data policy"); the gateway checks that first, so its refusal
  spends no confirmation.
- **The minimums move to agentkit when exec runs in boxes.** agentkit's
  `HostPolicy.MinimumProfiles` (a list; a box must meet every entry)
  refuses any box looser than one of them (at Acquire and Resolve,
  UpdateProfile and UpdateSyscalls; no grant passes it), with a
  `*ProfileFloorError` listing each breach and its dimensions. dun does
  not set it yet: there is no box to apply it to. When exec runs in a box
  (aw4 i_1ma0752xe41bskdabrzvcm), the system's and the host's minimums
  both go into `MinimumProfiles`, and the gateway's gate stays for the
  person's confirmation.

### On the wire

- The settings event's `box`: `{"name", "revision", "hash"}`; absent: none.
- ACP: the `sandbox` option, category `_sandbox`, `_meta.dun.box` the
  stamp; `session/new`'s `_meta.dun.sandbox` and `sandboxApproval`, and
  `_meta.dun.profile`, the work-style profile (docs/sessions.md
  "Profiles"). Before 2026-12-17 the option was `profile` (`_profile`)
  and the meta `profile`/`profileApproval`; the gateway and the desk read
  those as the sandbox's when they name one (`open` … `paranoid`,
  `name@rev`, `none`).
- dund: `switch_sandbox {sandbox}`; `--sandbox` is an allowed engine flag
  (a sandbox ref or none), `--profile` too (the work-style profile, or a
  sandbox ref as before).
- `GET /h/<host>/host/sandboxes` (also `/host/trust`'s `sandboxes`;
  `/host/profiles` serves the same, for a desk from before 2026-12-17):

```json
{"sandboxes": [{"name": "open", "revision": "v0.51", "hash": "…"}, …],
 "minimum": {"system": {…}, "host": {…}, "error": ""},
 "effective": {"name": "secure", …},
 "default": {"system": {…}, "host": {…}, "error": ""},
 "start": {"name": "paranoid", …},
 "subjects": {"system": "sandbox.minimum", "host": "sandbox.minimum.0123…", "loosen": "sandbox.loosen.0123…",
              "systemDefault": "sandbox.default", "hostDefault": "sandbox.default.0123…"},
 "system": true,
 "sessions": [{"agent", "session", "title", "sandbox": "open", "below": true,
               "external": false, "by": "laptop", "method": "passkey", "at": "…"}]}
```

A session row's `external` is an agent other than dun (`sandbox` is then
`none`). `start` is what a new session that names none starts at
(`sandbox.Start`). A host from before defaults has no `default`,
`start` or default subjects: the desk starts at `effective` and shows no
default.

### The desk

- **New session**: the sandbox select beside the agent, starting at
  `start` ("paranoid — default", "secure — minimum"); a pick below the minimum shows the confirmation under the
  header (Cancel left, "Start at open" right), then starts. An agent
  other than dun has no select; under a minimum its start shows the same
  confirmation ("Start with no sandbox"), and when it is asked about
  without ZDR too, that one approval answers both: its words name both,
  "Start without ZDR or a sandbox", and the start carries the
  `sandboxApproval` and `withoutZdr`. The work-style profile's select
  (the host's default, vanilla, task-driver) is beside it, for any agent. No second prompt.
- **The session**: the weight's label says "sandbox secure", and its pop's
  Settings tab lists the sandboxes; a stricter one goes at once, a looser one shows the
  confirmation ("Widen to open") first.
- **Security** (`{kind: "hostsec", host}`), Sandboxes, folded:
  the minimum (the system's and the host's), agentkit's sandboxes (their
  stamps in the title), the sessions looser than the minimum or widened,
  each with who confirmed it (or "not confirmed: started before the
  minimum"), "Not enforced yet", and Set the minimum… (whose: the host's
  or the system's; to what; approved). Beside the minimum: the default
  ("default paranoid · the system's none · box's paranoid"), "Below this
  host's minimum (secure): new sessions start at secure" when it is, and
  Set the default…, the same control (whose, to what, approved).

## The side bar's data (as built)

Carl's mockup (docs/mockups/sidebar.html, "Proposed") draws every session,
the ones the desk has not opened too: per row a status icon, the name,
the spend so far and, under it, the last tool call's `title_for_user`;
and a Scheduled section of the host's loops ("09:00", "Fri", "idle, if
gh run fails"). The data is the gateway's; the desk only draws it. Code:
`internal/acpgw/sidebar.go`, dund's `sched_list` (`proto/schedule.go`,
`internal/dund/schedule.go` `SchedList`), the gateway source
(`internal/acpgw/model.go` `modelSource`), the desk's `recent.ts`
(`toLogged`, `toLoops`, `patchRows`, `applySessionsNote`, `withModel`,
`useHostLoops`).

- **In `GET /h/<host>/sessions`.** Each row may carry four more keys, each
  absent when there is nothing to say:

  ```json
  {
    "agent": "dun", "sessionId": "s1", "cwd": "/home/me/src/dun", "live": true,
    "updated": "2026-12-15T14:02:11Z", "size": 81234,
    "cost": {"amount": 1.84, "currency": "USD", "estimate": true},
    "line": "Running the e2e suite",
    "activity": "stopped",
    "next": {"from": "gateway", "at": "2026-12-15T15:00:00Z", "every": "10m",
             "gate": "make check", "prompt": "check CI"}
  }
  ```

  and the answer has the host's loops beside `sessions`:

  ```json
  {
    "host": "desktop", "sessions": [...], "empty": 0,
    "loops": [
      {"from": "gateway", "at": "2026-12-15T15:00:00Z", "every": "10m", "prompt": "check CI",
       "agent": "dun", "sessionId": "s1", "left": 3},
      {"from": "dund", "at": "2026-12-16T09:00:00Z", "every": "24h", "prompt": "draft the changelog",
       "agent": "dun", "sessionId": "s7", "id": 4, "name": "release notes", "runs": 3},
      {"from": "dund", "idle": true, "every": "self", "gate": "gh run list | grep -q failure",
       "prompt": "watch CI", "agent": "dun", "sessionId": "0b4c…", "id": 5, "name": "watch CI"}
    ]
  }
  ```

  - `cost` is the session's last `usage_update` cost: `amount` (a number),
    `currency` ("" when the agent named none), `estimate` (true: the agent
    priced it itself, the cost's `_meta.estimate`, dun's). One of dund's
    rows (`dund: true`) has none: `dun sessions` does not say it.
  - `line` is the last `tool_call` or `tool_call_update` that had a
    title: its `rawInput.title_for_user` when it has one, else its
    `title` (dun already makes the title the title_for_user,
    internal/acp/tools.go `callTitle`), on one line, at most 200 bytes and
    an ellipsis. None for dund's rows.
  - `activity` is one of `waiting | working | plan-working | scheduled |
    done | your-turn | stopped`, the first that holds:
    1. **waiting**: a question the agent asked (a permission, a form) or
       the gateway's own (a loop's gate) waits on the person;
    2. **plan-working**: a turn runs, and the last plan has an entry not
       completed, or a tool call whose `rawInput` names a
       `subagent_type` runs;
    3. **working**: a turn runs;
    4. **stopped**: the last turn ended with a `stopReason` other than
       `end_turn` (`max_tokens`, `max_turn_requests`, `refusal`,
       `cancelled`) or in an error; a new prompt clears it;
    5. **scheduled**: a loop or a scheduled message is set (`next`);
    6. **done**: the last plan's entries are all completed;
    7. **your-turn**: otherwise.

    The desk's `sessionState` (session.ts) is the same order, with
    scheduled and stopped added: waiting is its interaction, done its
    plan-finished. For one of dund's rows it is from dund's engine
    `state`: asking is waiting, busy working, else scheduled or
    your-turn. It is `activity`, not `state`: a row's `state` is dund's
    engine's (busy, asking, idle), which the top bar and the switcher
    read (decisions.md "The side bar's state is `activity`").
  - `next` is the session's next firing: its gateway loop's (dun_loop,
    "Loops" above), else the soonest of dund's entries for it (by its id,
    or the agent id dund knows a gateway dun session by). `at` is RFC
    3339; `idle: true` with no `at` is a self-paced loop waiting for the
    session's turn to end (the mockup's "idle"). `every` is the pace
    ("5m", "24h"; "self" for a loop the model paces; absent for a message
    scheduled once). `gate` is the command that must exit 0 first (the
    mockup's "if gh run fails"). `from` is `gateway` or `dund`.
  - `loops` is every loop and scheduled message on the host: the
    gateway's (dun_loop's, `left` the firings a count leaves) and dund's
    (`/loop` and `/schedule`, what `dunctl loop ls` and `/schedule` list:
    `id`, `name` the session's name, `runs` so far), soonest first, the
    idle ones last. Each names its session as the rows do (`agent`,
    `sessionId`): a dund entry on a session the gateway holds names the
    gateway's session; else the host's dun agent and dund's id. Never
    absent from a new gateway (an empty list); an older one sends none.
- **Where it comes from.** A session the gateway holds: what it keeps of
  its messages as they are recorded (seeded once from the newest 5000
  entries of its log window), and whether a turn runs and a question
  waits. A log only: the log's last 256 KB, so a cost from further back
  is not found. One of dund's: dund's engine state and dund's schedule.
- **dund's schedule** is `sched_list`, a client command on dund's main
  socket with no session: dund answers `SchedListing{entries}`, every
  scheduled message and loop of the caller's (`proto.SchedEntry`, names
  filled), by when they fire. A dund before it answers "sched_list needs
  a session", and the gateway lists no dund loops. The gateway reuses an
  answer for 5 s.
- **Pushed as it changes.** The gateway sends `_dunacp/sessions` on every
  desk connection that asked for it in its `initialize`
  (`clientCapabilities._meta["dunacp/sessions"]: true`; the desk does,
  acp.ts), on each of the host's agents:

  ```json
  {"host": "desktop",
   "rows": [{"agent": "dun", "sessionId": "s1", "live": true, "updated": "2026-12-15T14:02:12Z",
             "cost": {...}, "line": "...", "activity": "working", "next": {...}}],
   "loops": [...]}
  ```

  - A row is sent for a session the gateway holds when its cost, line,
    plan, running subagents, turn or questions change, coalesced over
    300 ms (`sideDelay`). It carries all four keys: one absent is none
    now (a loop stopped: no `next`). `updated` is when it was sent.
  - `loops`, when present, replaces the host's list. It is sent when a
    gateway loop changes (set, fired, gated, stopped) and when dund's
    schedule differs from the last one sent; the gateway looks at dund's
    every 30 s (with the dund origins) and on each push. With `loops`,
    every held session's row comes too (its `next` may have moved).
  - A desk on two agents of a host gets each note twice: applying one
    twice is applying it once. A row the desk has not listed yet makes it
    read `/sessions` again (`applySessionsNote`).
  - A desk with no connection to a host gets no pushes from it; its rows
    and loops are as fresh as its `/sessions` reads (when a list opens,
    and every 30 s). A row of dund's (one the gateway does not hold)
    changes only there too; its `next` can be read from the pushed
    `loops` by (agent, sessionId).
  - An editor's ACP client and other clients that do not ask get nothing.
- **In the host's model** (2026-12-27, docs/notes/api-stack.md increment
  c). The gateway source (`modelSource`) puts the same facts into dund's
  model, as fields of the chat records (proto.Chat; docs/model.md "The
  bodies"):
  - a session the gateway has attached (its agent's process runs it
    through the gateway: pushSide's rows) is `attached: true`, with
    `cost`, `line`, `activity` and `next` as the push sends them; one
    absent is none. A chat not attached has none of the four: its row's
    are `/sessions`'.
  - each loop of `loops` (above) goes on its session's chat, as `loops`
    (soonest first, the idle ones last), attached or not; `agent` and
    `sessionId` are left out, since the chat names them (its `agent`, and
    its `open_id`, else its id).
  - A session no listing of the gateway's names (a review, a log past
    `maxListed`, the 200 newest), when attached or named by a loop, gets
    a row of its own (`ModelSession.FactsOnly`): a chat record with its
    facts and loops, never an ask by itself. So nothing the push shows
    is missing from the model.
  - **Only to a dund that reads them.** dund says so in its model's
    replies: `ModelReply.ReadsFactsOnly` (`reads_facts_only`), set on
    every reply of a dund whose model derives `FactsOnly` and the chat's
    side bar facts. The gateway takes it from the first reply of each
    follow (`model_subscribe`), false until then. A dund that does not
    say it (an older one) gets no FactsOnly row and no loop without a
    chat: those sessions are out of the model, as before, and an older
    dund's chats carry no side bar facts at all.
  - They change when the gateway source is put: `modelPutDelay` (1 s)
    after a mark (pushSide marks it, as does a log written), so up to
    about 1 s after the push.
  - After a dund restart (a new epoch) the gateway puts its source again
    on the new dund's first reply, so the facts are back with it.
- **The desk's choice, per host: the model answer's `sidebar`.** A new
  gateway's model answer has `sidebar: true` (GET `/model`, the query
  model, the `_dun/model` deltas; not a reset) when the dund reply it
  is made from says `reads_facts_only`; else none. The desk keeps the last
  applied answer's value per host (model/store.ts `HostModel.sidebar`).
  - `sidebar` true: the side bar's rows are `/sessions`' with each
    attached chat's facts laid over its row (live, and as new as the
    chat), and the host's loops are its chats' (`withModel`).
    `_dunacp/sessions` is not applied (`applySessionsNote`).
  - Absent (an older gateway, one rolled back, or an older dund behind a
    new gateway: its next answer has none): `/sessions` and
    `_dunacp/sessions`, as above.
  - The signal is the host's own gateway's answer. A gateway that relays
    `/h/<host>/model` or `/h/<host>/api/` passes the body through; no
    other answer copies the field.
  - The desk asks for the pushes (`_meta["dunacp/sessions"]`) unless its
    subscriptions to the host are live and the host's model says
    `sidebar` ("The subscriptions" below): the same flag asks for
    `_dun/model` and `_dunacp/trust`, and an older desk reads
    `_dunacp/sessions` as before.

### Host-wide pushes (as built)

Three notes go to every desk that asked, not to one session's desks:
`_dunacp/sessions` (pushSide), `_dun/model` (pushModel, model.go) and
`_dunacp/trust` (PushTrust, trust.go). One host-event hub sends them
(internal/acpgw/hub.go, 2026-12-27; decisions.md "The host-event hub"):

- **Publish once.** Each push builds its note and publishes it to the
  hub under its topic (sessions, model, trust). The hub sends it to every
  subscriber registered for that topic. Publishes are serialized, so
  every desk gets them in the same order.
- **An ACP connection registers at initialize**, before the gateway adds
  it to the agent's peers, with the topics its `initialize` asked for:
  all three with `clientCapabilities._meta["dunacp/sessions"]: true`,
  else none. A second `initialize` replaces what it asked. It unregisters
  when its socket ends, as it is detached. The gateway's in-process peers
  (msg.go, stopall.go, projectsrun.go) never register.
- **A slow desk holds no one.** The hub sends under its own lock, and a
  send only queues: `conn.send` appends to the connection's queue and
  returns; a desk that falls `connQueueBytes` (256 MiB) behind is dropped
  and reattaches with session/load; a closed one's send does nothing.
  This is the policy the three loops had (they sent under each agent's
  lock).
- **The second kind of subscriber**: a gat subscription (apisubs.go
  hubStream; "The subscriptions" below). It registers when the desk
  subscribes and unregisters when the desk completes it or its socket
  ends. Its send queues too; past `streamQueueBytes` (16 MiB) the stream
  ends and the desk subscribes again from its seq.

## The typed API (as built)

gat (github.com/iodesystems/gwag/v2/gw/gat, v2.13.0) in the gateway,
2026-12-27: docs/notes/api-stack.md increment b; decisions.md "gat in
the gateway: the query model"; code
internal/acpgw/api.go.

- **One host-scoped route, `/api/`** (a `setupRoute`), behind `s.gate`.
  Served under it: `POST /api/graphql` (one document, or a JSON array of
  documents, gat's batch, answered as an array in the same order), `GET
  /api/graphql` and `GET /api/schema/{graphql,openapi}`. `/h/<host>/api/…`
  is relayed to that host's gateway by the host routing, as every
  host-scoped route; an older gateway, or an older one on the path,
  answers 404 (it relays only the routes it registered).
- **The ops.** The query `dun { v1 { model(since: Long,
  epoch: String) } }`, two subscriptions ("The subscriptions" below),
  and the mutations and the reads the model will not hold ("The
  mutations and the reads" below).
  The query is the answer GET `/model?since=&epoch=` gives, from
  the same read of dund (`modelRead`), `sidebar` too ("The side bar's
  data" above). `seq`, `schema` and a record's
  `version` are `Long`: a decimal string. A record's `body` and a
  pending's `op` are `JSON`. The query answers no `reset` and no `setup`:
  those are the `_dun/model` push's (`modelPush`).
- **Only `dun.v1.op`** (`VersionedOnly`): a desk names the version it was
  built against, so a later version (`RegisterHumaVersion`) does not
  change what an older desk reads.
- **Every op registers in `newAPI`** (from `NewServer`), before
  `gat.RegisterHuma` builds the schema. `StrictRegister(true)`: a later
  `Register` panics, naming the op.
- **Setup mode is per op.** An op setup mode serves sets
  `Metadata["dun.servedInSetup"]: true`; one huma middleware
  (`setupPolicy`) answers every other op in setup mode with 503, which a
  GraphQL field gets as its error with `extensions.status` 503. gat runs
  huma middleware on its in-process calls. `model` is not served in setup
  mode, as `/model` is not. The route table is not copied.
- **No REST op is served.** Each op is a huma operation with a REST path
  on the API's own mux, but `/api/` passes that mux only paths under
  `/api/`, and no op path is there.
- **The schema is committed**: internal/acpgw/api.graphql.
  `TestAPISchemaCommitted` fails when the build's SDL differs, and names
  the commands: `DUN_UPDATE_GOLDEN=1 go test ./internal/acpgw/ -run
  TestAPISchemaCommitted`, then the desk's documents (below).
- **Cost**: dun-acp's `go list -deps` went from 538 to 567 packages: 11
  of graphql-go (IodeSystems/graphql-go/v3), 8 of huma, 6 of gwag (gat,
  ir, ir/oas and three internal), 4 of nhooyr.io/websocket. No grpc,
  protobuf, connect or kin-openapi.
- **The desk's client** (desk/src/gql/): typed documents generated by
  graphql-codegen (`@graphql-codegen/core` with the
  `typescript-operations` and `typed-document-node` plugins, dev
  dependencies) from api.graphql and the desk's `.graphql` files, each
  module's beside it (model/model.graphql). `documentMode: "string"`: a
  document is its text, so the bundle has no graphql runtime. The
  generated graphql.ts is committed; gen.test.ts makes it again and fails
  when it differs (`cd desk && DUN_UPDATE_GOLDEN=1 TZ=UTC npx vitest run
  src/gql/gen.test.ts` rewrites it).
- **The fetcher** (client.ts `gql`) POSTs on `gwFetch` to
  `/h/<host>/api/graphql`. Calls made in one tick (one microtask
  checkpoint) to one host go in one POST as gat's batch; a call made with
  `{ alone: true }` (a slow read) goes in its own. A field's error rejects
  its own call (`GqlError`, with `extensions.status`).
- **The desk picks per host by the path.** A 404 or a 405 to a host's
  `/api/graphql` means the old routes for that host (`NoAPI`), remembered
  until `/hosts` gives that host another version (`hostVersions`). The
  405 is a gateway older than `/api/`: its desk files refused the POST with
  "GET" (Carl 2026-12-28: Approve on another host's proposal printed
  "GET"). A gateway now answers a POST to a path it does not route with
  404. Any other failure is not the old routes.
- **The model read**: `readModel` (model/store.ts) asks the query model
  where the path serves `/api/`, else GET `/model`; `answerOfQuery` gives
  the query's answer `/model`'s shape (a Long as a number, a null as
  absent). Rollback: a desk on a host without `/api/` reads `/model`, as
  before; the old routes stay served.
- **Tests** (internal/acpgw/api_test.go): model equals `/model`'s
  snapshot and since answers, at `/api/graphql` and `/h/<this
  host>/api/graphql`, alone and in a batch of two; relayed to another
  host; gated; no REST op; the setup policy, an op marked and one not; in
  setup mode the query model's 503 (setup_test.go inSetupMode). Desk:
  gql/client.test.ts (one POST per host per tick, alone, the 404
  remembered until the version changes, a field's error, a 502),
  gql/gen.test.ts (the documents are current), model/changes.test.tsx
  (the model read on each path).

### The desk against an older host (as built)

Carl 2026-12-29: "Couldn't read updates: Cannot query field "check" on
type "dun_SelfStatus"". 0ab47638 added `self { check }` to the Updates
document; a host's dun-acp from before it refused the whole query, so
its Updates screen, the one that updates it, failed. Decisions: "An
older host's /api/: older documents, and a guard".

- **What a host's /api/ refuses.** graphql-go validates a document before
  it runs any of it: one field the schema lacks refuses the op, with no
  data. A host's schema is its dun-acp's build.
- **The older document** (desk/src/gql/older.ts, generated): each op
  without the fields `gql/skew.ts` `OPTIONAL` lists, but for the op's own
  path (`dun`, `v1`, the op's field). gen.test.ts makes it with graphql.ts;
  the same command rewrites both.
- **The client retries once** (client.ts `gql`). An answer with no data
  whose every error is graphql-go's word for a schema that lacks something
  (`Cannot query field`, `Unknown type`, `Unknown argument`, `Schema is not
  configured for`) is sent again as the op's older document. No older
  document, or that refused too: `Lacks`, a `NoAPI`, so `orOld` takes the
  op's old route; the host's other ops still go to /api/. Which one the host
  took is remembered per op until `/hosts` gives the host another version.
  Any other error is the call's, not sent again.
- **What the desk shows without a field** is `OPTIONAL`'s value. Updates
  without `check`: dun-acp's line without its check, no Roll back;
  Update dun-acp works (UpdateSelf's older document, or `POST
  /updates/self`).
- **Subscriptions** take no older document: a stream that fails leaves the
  desk on ACP's pushes (model/live.ts).
- **The guard** (desk/src/gql/skew.test.ts): every desk document against
  each `internal/acpgw/api.graphql` from `PIN` to now: `PIN`'s, each
  commit's since that changed it (`git rev-list PIN..HEAD -- <file>`,
  `git show`; no network; a shallow clone fails), and the working tree's.
  Against each, an op is valid as it is, or its older document is, or the
  schema lacks the op's own field (its old route). A field some schema
  lacks and `OPTIONAL` does not list fails, naming the commit; an entry no
  document selects, or that every schema has, fails as stale.
- **The pin.** `PIN` is bde95865, the first commit with /api/: unstable
  builds from it on are in the field. No release has /api/ (v0.25.0,
  v0.26.0-rc.1, rc.2 predate it); a host on one answers /api/ with 404 and
  takes the old routes. Once the oldest release the desk serves (the last
  released minor's .0) has api.graphql, `PIN` becomes that tag; the stale
  check then names each entry to drop.
- **Not checked:** an input field a newer desk sends that an older input
  type lacks. The desk sends only what it sets (undefined is left out of the
  JSON).
- **Tests:** gql/skew.test.ts (the guard), gql/gen.test.ts (older.ts is
  current), gql/client.test.ts (the older document once, remembered per
  version; Lacks to the old route; another error not retried),
  tiles/updatesolder.test.tsx (a host that refuses `check`: Updates reads,
  Update dun-acp is enabled and sends the older UpdateSelf, no check line, no
  Roll back).

## The subscriptions (as built)

docs/notes/api-stack.md increment d, 2026-12-27; decisions.md "The
subscriptions and the desk's fallback"; code internal/acpgw/apisubs.go.

- **Two ops**, each `gat.RegisterSSE` in `newAPI`: GraphQL
  `Subscription.dun_v1_modelDeltas(since: Long, epoch: String)` and
  `Subscription.dun_v1_trustEvents(device: String)`, over
  graphql-transport-ws: `GET /api/graphql` upgraded, subprotocol
  `graphql-transport-ws`. `/h/<host>/api/graphql` is relayed as every
  host-scoped WebSocket; the tunnel carries it.
- **Auth is s.gate's**, before gat: the cookie, `Authorization: Bearer`
  or the token subprotocol (the relay and hostlink drop it and send their
  Bearer). gat's own origin check (Origin == Host) is off
  (`WSSkipOriginCheck`): s.gate checked the origin, and allows origins
  gat would refuse. `connection_init` carries no token.
- **gat's deadlines: 90 s** (`wsDeadline` = `readWait`, the ACP socket's
  write deadline) for `connection_init` (`WSInitTimeout`) and for each
  write (`WSWriteTimeout`). gat's defaults, 3 s and 5 s, are missed on
  the relay and WebRTC paths and by a phone's tunnel waking.
- **gat sends no ping and sets no read deadline.** The desk pings; a
  desk that vanished is found when a write misses 90 s, or by TCP. Its
  stream stays in the hub until then, its queue bounded.
- **Hub subscribers.** Each subscription registers with the hub for its
  topic before it reads, so a push published while it reads is queued,
  not missed. It unregisters when gat cancels its context: the desk
  sent `complete`, or the socket ended.
- **`modelDeltas(since, epoch)`.** First: what the query `model(since,
  epoch)` answers (a snapshot, or the deltas after `since`; the same
  `modelRead`). Then each `_dun/model` push (`modelPush`, the same type),
  as pushModel made it:
  - A reset (dund restarted: a new epoch) and a setup note pass as they
    are.
  - Deltas at or below the seq sent are dropped (the first read can be
    past the follower's pushes).
  - Deltas that do not follow the seq sent, or in another epoch, become
    a reset: the desk reads the model again.
  - A failed first read ends the stream with nothing sent.
- **`trustEvents(device)`.** First: `{host, snapshot}`, the snapshot GET
  `/host/trust?device=` answers (`trustState`), as JSON. Then `{host,
  event}` per `_dunacp/trust` push, the event typed (keypart.Event: kind,
  at, ceremony, sub, name, keyId, request, detail). No cursor; a new
  subscription gets the snapshot again.
- **Setup mode**: neither is served (`setupPolicy`, as `/model` and
  `/host/` are not): the subscribe gets an `error` frame. One that runs
  when setup mode starts goes on, and `modelDeltas` carries the setup
  note.
- **ACP's pushes are unchanged.** An `initialize` with
  `_meta["dunacp/sessions"]` still gets `_dunacp/sessions`, `_dun/model`
  and `_dunacp/trust`: an older desk is served as before.
- **The desk** (desk/src/gql/ws.ts, desk/src/model/live.ts; desk/src/model/live.graphql):
  - **Its own graphql-transport-ws client** on `gwSocket`, so the tunnel
    carries it in the hostless app; no graphql-ws dependency. One socket
    per host, both subscriptions on it. It pings every 30 s (`PING_MS`)
    after the ack; a socket that sent nothing since the last ping, or was
    not acknowledged by the first, is closed. A dial that does not open in
    8 s (`DIAL_TIMEOUT_MS`, as an ACP socket) is closed. Neither applies
    inside a host's tunnel (the hostless app, `dialBound`): the tunnel
    delivers the answer, however late, or closes the stream (docs/relay.md
    "What counts as lost").
  - **When**: after the desk read the host's model through the query (the
    path serves `/api/`; a 404 means the old routes: no socket).
    `modelDeltas` from the desk's seq and epoch; `trustEvents` with no
    device.
  - **A stream is live from its first message.** The desk's ACP
    connections to the host ask for the pushes unless both are live and
    the model says `sidebar` (`wantsPushes`). The flag brings
    `_dunacp/sessions` too, which a host without `sidebar` (an older dund)
    still needs: there the flag stays, and the pushes and the streams both
    come.
  - **Asking or not is an initialize**: on a change each open connection
    to the host initializes again with the flag set or not
    (`AcpConn.askPushes`); the gateway answers from its cached initialize,
    and the hub's register replaces what the connection asked. A
    connection that opens asks what `wantsPushes` says then.
  - **A stream that ends** (an `error` frame, a `complete`, the socket
    closed or silent): the flag again on every connection, then, once
    they are answered, the model read from the desk's seq (as on a gap)
    and the trust listeners told. One resubscribe at once. After that
    only on an event: an ACP connection to the host opens, setup mode
    ends, the desk wakes (`onWake`: the tab shown, the window focused,
    the network back). No timer.
  - **Once each.** A delta by its seq: `applyAnswer` skips one applied
    and reads a snapshot on a gap, whichever path brought it. A trust
    event by its fields (kind, at to the ms, ceremony, sub, name, key,
    request, detail; `key_id` on ACP, `keyId` on gat); the newest 64 per
    host are kept. `_dunacp/trust` on ACP goes to the same function.
  - **The trust listener**: the host's Security window reads GET
    `/host/trust` again on a trust event (`onTrust`); its 10 s look
    stays, since a run's state changes without an event.
  - **Rollback while the desk runs**: a gateway rolled back closes the
    socket, the desk asks for the pushes, the resubscribe fails, and the
    next query's 404 marks the path.
- **Tests** (apisubs_test.go): modelDeltas' first message (deltas from a
  seq; a snapshot with none), a change, a dund restart as a reset, the
  ACP push beside it, the stream leaving the hub; `after` (follows,
  overlaps, sent, a gap, another epoch); trustEvents here, relayed
  (`/h/remote/api/graphql`) and by this host's name: the snapshot equals
  GET `/host/trust`, an event, the snapshot again on a resubscribe;
  gated (no token, an origin s.gate refuses, one it allows); a stream cut
  past its queue. setup_test.go inSetupMode: both refused in setup mode.
  Desk: model/live.test.ts (subscribed after the read; the flag dropped
  with both live and sidebar; a delta on both paths applied once; a
  stream failing mid-run: the flag again, the model from its seq, nothing
  lost or doubled, one resubscribe; a second failure waits for an event; a
  silent socket closed at the next ping; a reset on the stream; no sidebar:
  the flag stays; a 404: no socket; setup mode's error frame; a trust
  event once from either path), reconnect.test.ts (initialize asks as
  `wantsPushes` says; `askPushes` asks again on a change).

## The mutations and the reads (as built)

docs/notes/api-stack.md increment e, 2026-12-27; decisions.md "The
mutations and the reads"; code internal/acpgw/apiops.go.

- **Queries** for the reads the model will not hold, each the old
  route's answer from the same function:
  - `usageSession(session)`, `usageRun(session, turn)`,
    `usagePeriod(since, until)`, `usageChat(session, since, until)`,
    `usageSpend(since, until)`: GET `/usage?kind=…`, one query per kind
    (`usageSession`, `usageRun`, `usagePeriod`, `usageChat`,
    `usageSpend` in usage.go). Times are RFC 3339 strings, checked by
    the route's own parse.
  - `setup(wait, have)`: GET `/setup` (`setupLook`); with `wait`, after
    the status's key changes from `have`, or in 50 s.
  - `updates`: GET `/updates` (`updatesAnswer`).
  - `downstream(agent, sessionId)`: `_dunacp/session/downstream`
    (`sessionDownstream`). A read, so a query.
- **Mutations**, one argument `body`: the old route's JSON body, or the
  ACP method's params with the session's `agent` (the method's
  `/a/<agent>/acp`).
  - Routes: `renameSession` (POST `/sessions/rename`),
    `cleanupSessions` (`/sessions/cleanup`), `answerPlan`
    (`/plans/answer`), `withdrawPlan` (`/plans/withdraw`),
    `reverseDecision` (no route: the mutation only; F13, docs/asks.md
    "Decided for you"), `discussReview` (`/reviews/discuss`), `startSetup` (POST `/setup`),
    `checkUpdates`, `runUpdate`, `setUpdateChannel`, `setUpdateAuto`,
    `updateSelf` (POST `/updates/{check,run,channel,auto,self}`, each
    answering what GET `/updates` does).
  - ACP methods: `archiveSession`, `unarchiveSession`, `deleteSession`,
    `restartEngine`, `stopEngine`, `stopAll` (`_dunacp/session/*`),
    `stopLoop` (`_dunacp/loop/stop`). `sessionAct` and the op call one
    function each; the connection is used only to answer.
  - `deleteSession` passes an in-process caller (`replyPeer`, as msg.go's
    `gatewayPeer`) to `deleteSession`: its `_dunacp/session_mark`
    `{deleted: true}` goes to every desk on the session, the caller's
    own too (dropping a session twice does nothing). It answers when
    `closeWith` does (the agent's answer to `session/close`), or 504 when
    the request ends first: the records are gone by then.
- **Stay on ACP**: `_dunacp/session/leave` and `close_empty` read the
  calling connection.
- **Errors**: the old route's status as `extensions.status`, its words as
  the message. For an ACP method's op: no `sessionId` 400, no such agent
  404, an unknown archive reason 400, `dun session <id> restart`'s
  failure 502 (the method answers each with `-32602`, as before).
- **Setup mode**: `setup` and `startSetup` are served (`/setup` is a
  `setupRoute`); every other op answers 503, as `hostRoute`'s routes and
  `/a/` do.
- **Inputs are fields, not embedded structs**: gat's in-process call
  leaves an embedded struct's fields of an input unset, so
  `answerPlan`'s body is `planAnswer` (liveAnswer field for field) and
  `archiveSession`'s `sessionArchive`. Outputs may embed (`chatSpend`).
- **A Go `int` is `Long`**: a decimal string on the wire (usage figures,
  counts). The desk turns the ones it reads into numbers.
- **The other write routes** moved in e's rest ("The other writes (as
  built)" below), but for the offers relay. Stay routes for good: file
  bytes and uploads (`/fs/`), images (`/plans/image`), byte streams
  (`/term/`, `/browser/`, `/forward/`, `/preview/`), MCP (`/msg/mcp`,
  `/sys/mcp`, `/sys/structure/mcp`), ACP (`/a/`).
- **Old routes and methods**: served, unchanged.
- **The desk** asks each op where the path to the host serves `/api/`,
  and the old route or ACP method where `/api/graphql` answers 404 or 405
  (`orOld` in gql/client.ts; the per-host choice of increment b).
  `routeShape` turns an op's answer into the route's JSON (a null left
  out, a Long a number), so each reader is unchanged. Callers: store.ts
  `downstreamOf`, `stopAll`, `stopEngine`, `stopLoop`, `closeSession`,
  `restartEngine`, `deleteSession`, `setupRead`, `setupDund`; recent.ts
  `cleanUpEmpty`, `renameSession`; plans/plans.ts `sendAnswer`,
  `sendWithdraw`, `discussReview`; updates.ts `updatesCall`;
  usage/usage.ts `usageRead` (`fetchUsage`, spend.ts). No desk caller
  of unarchive. An op's 404 on answer or withdraw is gone, as the
  route's. Mutations made in one tick go in one batch (gat runs a
  batch's documents in order); alone: `restartEngine`, `stopEngine`,
  `stopAll`, `deleteSession`, `startSetup`, the update acts,
  `setup(wait)` (aborted with the follower). Tests: desk
  src/gql/ops.test.ts (each op, its variables, no ACP call; a 404 the
  old calls; the batch and the alone ones; refusals in the host's
  words; usage, updates and setup in the route's shape),
  model/changes.test.tsx (answerPlan's sent, refusal, gone).
- **Tests** (apiops_test.go and beside each route's): the usage queries
  equal `/usage`, kind for kind, and its 400s; `updates` and
  `checkUpdates` equal GET `/updates`, `setUpdateAuto`, `runUpdate` and
  `updateSelf` refuse as their routes do, `setUpdateChannel` runs the
  route's switch (updates_test.go); `startSetup` and `setup(wait)` take
  a host out of setup mode, and in setup mode `setup` equals GET
  `/setup` while the other ops answer 503 (setup_test.go); the
  session-admin mutations: archive tells both desks and lets the session
  go, an unknown reason in the method's words, unarchive, stopLoop,
  delete's mark at both desks (apiops_test.go TestSessionAdminMutations);
  restartEngine and stopEngine run `dun session`, refusals in its words,
  no sessionId, no such agent (restartengine_test.go); downstream equals
  the method and stopAll tells the desk (stopall_test.go); renameSession
  (names_test.go), cleanupSessions (sessions_test.go), answerPlan to
  dund, relayed to another host, a gone ask 404 (plans_test.go,
  liveasks_test.go), withdrawPlan (proposalwithdraw_test.go),
  reverseDecision (decisions_test.go),
  discussReview (reviews_test.go).

## The other writes (as built)

docs/notes/api-stack.md increment e's rest, 2026-12-27; decisions.md
"The other writes"; code internal/acpgw
apiops.go. Each mutation calls the function its route calls; the route
is served, unchanged. An error is the route's status and words. None is
served in setup mode (503).

- **Agents and the host's model**:
  - `refreshAgents`, `setDefaultAgent`, `followAgent`, `installDun`:
    POST `/agents/{refresh,default,follow,install}` (`agentsDo`), body
    `{id, kind}`, each answering GET `/agents`'s answer. Detection off:
    404, either path.
  - `setupModel`, `editModel`: POST `/setup-model`, `/edit-model`
    (`setupModel`, `editModel`), body the route's form. No key is
    answered; none is logged.
  - `blessProvider`: POST `/providers/bless` (`bless`).
  - The query `nudges` and `setNudge`: GET and POST `/nudges`
    (`nudgesNow`, `setNudge`; "Sub-agents at once").
  - `upgradeHost`, `hideAgent`: POST `/host/upgrade`, `/host/hide`
    (`upgradeHost`, `hideAgent`), each answering GET `/host`'s answer.
  - The query `modelCheck(url, key)`: POST `/host/model-check`
    (`modelCheckFor`, up to 10 s). It changes nothing, so a query; the
    key goes only to that URL.
- **Trust**: `askTrust`, `approveTrust`, `denyTrust`: POST
  `/host/trust/{ask,approve,deny}` (`trustAsk`, `trustApprove`,
  `trustDeny`), each answering the run (hosttrust.RunView). The op calls
  `hosttrust.Service.Approve` with the bytes the route passes: the
  system's approval of the draft's sha256 by that device, then trust's
  check of the device's signature by its pinned key. `fingerprint` is
  the run's, as the desk showed it (`trust.Decision.Fingerprint`).
  `canon`, `sig` and `device` are base64 strings, decoded as encoding/json decodes the
  route's `[]byte` (standard base64); a bad one is 400 `<field>: base64`.
  A draft's `canon` and `device` are answered as base64 strings, as the
  route's JSON carries them.
- **Living items**: `pokeLiving`, `pauseLiving`, `writeLivingRaw`,
  `editLivingScript`: POST `/plans/living/{poke,pause,raw,script}`
  (`liveItemDo` over `liveAsk`, the routes' one path), body `{session,
  key, text, version, paused}`, each answering the item
  (plansvc.LiveItem, decoded from the answer the plan's host gives).
- **MCP**: `setMCPGlobal`, `setMCPProject`, `setMCPSession`,
  `clearMCPProject`: PUT `/mcp/{global,project,session}` and DELETE
  `/mcp/project` (`mcpPut`, `mcpClearProject`). The body is the scope's
  `{servers, rules}` with the route's query (`path`; `agent`,
  `session`). Each answers `{saved: true}` where the route answers 204.
- **Projects**: `markProject`, `unmarkProject`, `setProjectStatus`
  (`projectDo`) answer GET `/projects`' answer; `projects` is the tree as
  JSON, as its depth has no bound and a GraphQL selection has one.
  `newSubproject`: POST `/projects/new`.
- **Shares**: `useShare`, `stopShare`: PUT and DELETE `/shares/use`
  (`shareUseDo`).
- **Push**: `subscribePush`, `unsubscribePush`: POST and DELETE
  `/push/subscriptions` (`pushSubscribe`), `{saved: true}`.
- **Artifact chat**: `bindArtifactChat`: POST `/artifacts/chat`
  (`bindArtifact`). `agent` is a Long.
- **Links**: `resolveRefs`: POST `/resolve` (`resolveRefs`). A mutation:
  it opens previews.
- **Stay routes**: `/shares/offers` PUT, `/shares/offers/check` POST,
  `/shares/offers/<kind>/<name>` DELETE: the gateway relays the body to
  dund and dund's status and bytes back, unread; an op would declare a
  type the gateway does not read. `/host/sandboxes` has no write (GET
  only). The reads (GET `/agents`, `/host`, `/host/trust`, `/mcp/config`,
  `/projects`, `/shares`, `/plans/living*`, `/artifacts/chat`) stay
  routes: increment e moved the writes.
- **Setup mode**: none of these is served; each answers 503, as its
  route.
- **The desk** asks each op where the host's path serves /api/, and the
  route where `/api/graphql` answers 404 (gql/client.ts `orOld`); the
  answer is the route's shape (`routeShape`: a Long a number, a null
  left out). Callers: store.ts (agents' acts, setup-model),
  tiles/shares.ts (use, stop, edit-model, bless, the shared model's
  setup), tiles/hostwin.ts (hide, upgrade, model-check), tiles/hostsec.ts
  (ask, deny, approve: both approve sites), mcp/mcp.ts `saveScope`,
  projects/api.ts (mark, unmark, status, new), notify.ts (push),
  plans/living.ts (poke, pause, script, raw: a 409 is a ConflictError
  either path), refs/resolve.ts. A Long goes as a string (`toLong`: an
  MCP server's `timeout`). `bindArtifactChat` has no desk caller: POST
  `/artifacts/chat` has none either. Tests: desk/src/gql/opsrest.test.ts.
- **An empty required argument is huma's 422**: a query's required
  string sent as "" (`usageSession(session: "")`) is refused before the
  function, where the route answers 400 in its words. gwag v2.14.0's fast
  path let it through to dun; v2.14.1 drops an empty query value as huma
  does; v2.14.2 refuses a required body property that is not sent
  ("expected required property X to be present") on the fast path, GraphQL
  included, where v2.14.1 filled in a zero. Every other refusal is the
  route's.
- **Optional fields stay optional**: a field the route takes absent is
  `required:"false"` (setup-model's `url` and `key`, bless's
  `provider`). `DetectAnswer` is exported: huma leaves an unexported
  embedded struct out of the schema.

## Claude's sessions in the desk (as built)

An agent that offers ACP's `session/list` has its own sessions listed
beside the gateway's (internal/acpgw/listed.go). claude-agent-acp does: it
lists Claude Code's transcript store (`<config>/projects/<encoded cwd>/`),
so the list holds the sessions IntelliJ's Claude, the `claude` CLI and any
other client wrote, not only the gateway's.

**Which agents.** One whose initialize (the detection's probe, else its
running process's) has `loadSession` and `sessionCapabilities.list`, and
that is not a dun agent (dun's sessions come from dund, the section
above). claude-agent-acp 0.117.1 advertises both at protocol version 1.
Its kind (claude, codex, gemini) names the mark: "Claude".

**Listing.** A process of its own: initialize, then `session/list` pages
(`cursor` from `nextCursor`) until N rows or the end, then the process is
killed by its PID. The gateway declares no AIR extension, so the adapter
answers with its plain path (the agent SDK's list, newest first): rows of
sessionId, cwd, title and updatedAt, and no `_meta` state. One listing at a
time; it is reused for 10 seconds. `/sessions?agents=N` asks N (30 by
default, as `dund=`); the answer's `listed` gives each agent's shown,
asked, more and error, and the desk's More asks 30 more, as for dund.

**In use.** There is no attaching. Every ACP client runs its own adapter
process; loading a session IntelliJ has open runs a second Claude on one
transcript and the two diverge. So a row says whether it looks in use:

- *live*: Claude Code's live registry (`<config>/sessions/<pid>.json`,
  config being the agent's `CLAUDE_CONFIG_DIR`, else the gateway's, else
  `~/.claude`) holds it. Read with the rules the adapter's own writer guard
  uses (session-index/live-registry.ts): only `<pid>.json` files whose pid
  is the file's, of this machine's pid domain, alive, whose recorded
  `procStart` is the process's (field 22 of /proc/<pid>/stat), a record
  past a day old only when that start matches, and by session the newest
  status. The row carries the status (busy, idle) and the entrypoint.
  The gateway only reads the registry.
- *recent*: its updatedAt is within two minutes (an older Claude Code
  writes no registry).
- *saved*: neither.

**Opening.** A saved one: session/load through the gateway, as any
previous session (the gateway's own process, with the replay). One in use:
the desk asks first (ForkAsk) and never resumes it silently. "This Claude
session is open in another Claude process (…). It may be open in IntelliJ
or another client. Resuming it here runs a second Claude on the same
conversation, and the two diverge." Cancel on the left, Resume anyway, and
Fork, the primary, on the right.

**Fork.** The desk sends `session/fork` (sessionId, cwd). For a session the
gateway does not hold, the gateway starts a process of its own, sends the
fork, then `session/load` of the fork on the same process, so the desk gets
the conversation so far (session/fork replays nothing, and the adapter
copies the transcript). The desk is answered with the load's result and
the fork's id; the fork is then an ordinary gateway session, logged, and
the desk opens it with session/load from the log. The original is not
touched.

**Not done.** The AIR writer guard (`clientCapabilities._meta.jetbrains.air`
with `sessionWriterGuard`) would make the adapter refuse a load of a
session another process writes (`thread_active_writer`). Declaring any AIR
meta makes the gateway an AIR client, which changes the adapter's behavior
in many places, so the gateway does not; it reads the same registry
instead, and a session opened between the list and the click is not
caught.

**Tests.** TestListedSessions (a fake adapter: paged session/list, a
registry dir with this test's own pid holding one session, a dead pid, a
wrong pid and a stranger file; open, fork, a second desk loading the fork).
recent.test.ts covers the marks and More. The e2e used a fake
claude-agent-acp (a Python stand-in; no real Claude, no spend).

## Projects (as built)

Carl 2026-12-11: "I frequently, in IntelliJ, have organization of agents,
so I can quickly start new goals within some sort of project context. A
project folder with subfolders, and I can create a new subfolder from a
prompt ... nested arbitrarily, backed on a host in a folder somewhere";
"it should be a tree of projects — the sidebar can be switchable between
main, projects". The decision is decisions.md "dun-acp: projects are
registered folders; a project's AGENTS.md says how its subprojects start
and finish". Code: `internal/acpgw/projects.go` (the registry, the tree,
the routes), `projectsrun.go` (instructions, creating, finishing, the
tools); the desk's `src/projects/` and `src/nav/modes.tsx`.

### Projects and subprojects

- **A project is a folder the gateway was told about**, kept in
  `<home>/projects.json` on its host: path, title, the prompt it was made
  from, status, created and done dates, its agent, the sessions started
  for it, the last outcome an agent reported. Nothing is written into the
  folder.
- **The tree is the paths' nesting.** A project's parent is the nearest
  project above it; one with none is a top project. Nesting is arbitrary;
  a subproject several folders down shows its path from its parent
  (`goals/fix-login`).
- **Marking.** "Add project…" in the Projects view (the folder picker in
  its mark mode) or "Mark as project" in the New session picker registers
  a folder: a top project, or a subproject of the project holding it.
  Forget / Remove from projects unregisters it (the folder stays; its own
  subprojects move up to the next project). Under the user's home only,
  and never the home itself, unless the host's `projects.json` says
  `"allowOutsideHome": true` (set by hand there; no route sets it).
- **What the tree reads**: each project's git checkout (its top, branch,
  whether it is a linked worktree, from `.git` without running git), and
  where its instructions come from. Cached 3 s; any change the gateway
  makes drops it. The desk asks again every 15 s while the view shows.

### How subprojects start and finish

A project says it in its own AGENTS.md (CLAUDE.md when AGENTS.md has
none), which the agents working there read anyway:

```markdown
## Subprojects

### Startup
Make a git worktree on branch goal/{slug} in this subproject's folder, from main.

### Teardown
Rebase on main. If there are conflicts, ask me before resolving them.
```

- Any heading level works: the section is a heading named Subprojects,
  its subsections deeper headings named Startup and Teardown, each to the
  next heading at its level or above; headings in fenced code do not count.
- **Inherited.** A new subproject's startup is looked up from its parent
  folder up to the top project, and a subproject's teardown from its
  parent up; the nearest folder with the subsection wins. So the section
  describes a project's subprojects, and a subproject that is a parent
  overrides for its own subtree. (A worktree carries the repo's AGENTS.md:
  its own subprojects then find the same text in it.)
- `{slug}`, `{path}`, `{parent}` and `{title}` in the text are filled in.
  The header the model reads says them too.
- **The tree also gives context for free**: a session in a subproject's
  folder is under its parents, so dun's rules, Claude Code's CLAUDE.md and
  other agents' AGENTS.md walks find the parent projects' files as they
  find any parent folder's.
- `GET /projects/instructions?path=` and the `dun_project_instructions`
  tool give what is in effect for a folder.

### New subproject from a prompt

On a project's card (Projects view), New subproject opens a dialog:

- **The prompt** (several lines): the new session's first message.
- **The folder's name**, from the prompt (its first sentence's words less
  filler, five words and 40 bytes at most; no model is asked), checked
  free on the host as it changes (no folder there, and in a git checkout
  no `goal/<name>` branch); editable; lower-case letters and digits
  joined by single `-`, `_` or `.`.
- **The agent**: the host's agents, the parent's agent or the host's
  default first.
- **What it starts with**: the startup instructions in effect, collapsed,
  with their file; or, with none anywhere up and the parent in a git
  checkout, "New git worktree on branch goal/<name>". Then the gateway
  makes the worktree itself at the subproject's folder and adds its path
  to the repo's `info/exclude`, so the parent's `git status` and
  `git add -A` pass it by.
- Cancel on the left, **Create** on the right (Ctrl/Cmd+Enter).

Create is `POST /projects/new {parent, prompt, slug, agent, worktree,
start}`: the folder (empty: startup may make it a worktree), the
registration, then a session there whose first prompt is two blocks, the
startup instructions (with a header for the model and
`_meta["dunacp/instructions"]: {kind, from, file}`) and the person's
prompt. The gateway is that session's first client and leaves once the
turn has it (its answer, or the agent's first question, which then waits
for a desk). The desk opens the session (`session/load` reattaches it):
the prompt is the person's message, the startup above it collapsed as
"Startup instructions from <project>".
The same mark with kind `brief` is a discussion's brief, which is in its
system prompt, not its conversation (docs/asks.md "The brief is in its
system prompt"): the bridge sends it as the chat's first update, and the
desk folds it to "Brief · N lines" at the chat's top.

### Done, and teardown

- **Done** on an active subproject's card: with a teardown in effect, it
  becomes **finishing** and the teardown goes as a prompt to its last
  session the gateway holds (woken if asleep; held for its turn's end if
  busy), else to a new session in its folder with its agent. Without one,
  it is **done** at once.
- **The agent reports** with `dun_project_status`:
  - `done`: it moves to Done (collapsed under "Done (n)" in its parent);
  - `open` with a reason: back to active; the card shows "Kept open:
    <reason>";
  - `blocked` with the question: it stays finishing, waiting on the person.
  A teardown may run long and ask (permission requests, forms): the
  gateway lists that session as asking, and the tree shows "finishing:
  waiting on you".
- **A turn that ends with no report** since the teardown started marks it
  "teardown didn't finish": Retry teardown, Mark done anyway, Reopen.
- Reopen on a done one makes it active again. Nothing is ever deleted.
- `POST /projects/status {path, action}`: done, retry, force-done, reopen.

### The tools

In the `dun-acp-msg` MCP server every session is offered (beside
`dun_sessions` and `dun_send`), on the same host only:

| tool | does |
|---|---|
| `dun_projects` | the tree: title, status, folder, sessions and their states; "(you are here)" on the session's project |
| `dun_subproject` | `{prompt, slug?, agent?, parent?, start?}`: a subproject of the session's project (or of `parent`), started as from the desk (startup included); answers its folder and its session's name (for `dun_send`) |
| `dun_project_status` | `{status: done, open or blocked, reason?, path?}`: the outcome, for the session's subproject unless `path` |
| `dun_project_instructions` | `{path?}`: the startup and teardown in effect, and their files |

### The side bar's views

- The Main / Projects tabs went with the folding side bar (The side bar
  (as built), below the side navigation's section). **Projects** takes the
  sessions' place at the side bar's top when picked from the switcher
  (its **Projects (the side bar)** row; **Sessions (the side bar)** goes
  back) or with keyboard mode's 2 (1 is the sessions); its **‹ Sessions**
  comes back. The bottom (Scheduled, Background jobs, Windows, Hosts) and
  the last line stay. In keyboard mode (the palette's key twice)
  Ctrl/Cmd+digit is the browser's, for its tabs, and a page cannot take
  it; a hidden side bar is shown; the choice is kept in this browser.
- A view is an entry in `navModes` (`desk/src/nav/modes.tsx`): an id, a
  label and what it lists.
- **Projects** lists host → its projects → their subprojects. A row: the
  title, its path (top projects) or its relative path or state, its
  sessions' count, and a mark: a spinner while one works or the teardown
  runs, an amber ! while one waits on you, a red ! for a stalled
  teardown, ✓ for done, a grey dot when its sessions are idle. Done
  ones sit under a collapsed "Done (n)" per parent.
- **A click selects** a row and opens its card under it: its folder and
  branch, its prompt (collapsed to the first line), its state line, the
  last outcome's reason, its sessions (a click opens one: the desk's
  window, or loads it), New session here, **New subproject** (primary),
  and Done… / Retry teardown, Mark done anyway, Reopen / Forget.
- **Sessions are grouped by folder**: a session belongs to the deepest
  project holding its cwd, whatever started it (the desk, the tool,
  dund's and Claude's own sessions the host lists), and to the project
  that lists it as its own.

### Relay and hostless

`/projects` and `/projects/…` are host-scoped routes: `/h/<host>/projects`
direct, through another gateway's hosts.json, and through the hostless
app's tunnels.

### Tests

- `internal/acpgw/projects_test.go`: the section parser (levels, fences,
  outside the section); names and titles; marking (twice, outside the
  home, the home itself, relative, allowOutsideHome, a deep folder as a
  subproject, unmarking the top); a plain subproject (no file written,
  the prompt alone as the first message, the answer, unique names, a taken
  or invalid name, a parent that is no project, nesting, Done with no
  teardown, Reopen); the gateway's worktree (branch, the parent's clean
  status, git info, the branch taking the name); startup and teardown
  (the startup block marked and filled in, then the prompt; Done →
  finishing → the agent asks → asking in the tree → a desk answers → the
  agent reports done → done; an overriding teardown that ends with no
  report → stalled; open with a reason → active; open without a reason
  refused; force-done); the tools (create from a session with its
  CLAUDE.md startup, the tree with "you are here", the instructions, the
  top project's status refused, a session in no project, tools/list).
- `desk/src/projects/model.test.ts`: owners by prefix, sessions grouped
  under the deepest node, marks, Done (n), the slug preview, the
  instructions item in a session's log. `desk/src/nav/modes.test.ts`: the
  mode keys and the remembered mode.
- **Headless e2e on 2026-12-11** (a gateway on its own port and home, a
  Python fake agent that makes the worktree its startup asks for, asks
  during teardown, and reports with `dun_project_status` over the MCP
  server's HTTP): Ctrl+2; Add project…; Mark as project from the New
  session picker; New subproject with the startup shown, the worktree made
  by the agent on `goal/<name>`, the session opened with the startup
  collapsed and the prompt; a sub-subproject; Done → finishing → waiting on
  you → the question answered in its session → done, under Done (1); Done →
  the person keeps it open → active with the reason; a project with no
  instructions (no worktree offer outside git, Done is done at once); the
  gateway-made worktree in a repo with no instructions (the parent's status
  clean); a reload keeping Projects; the collapsed rail and Ctrl+1
  expanding it; the phone's drawer, a node's card and the dialog. And
  through a second gateway relaying `/h/box/projects…`: the tree, a new
  subproject and Done.

Not yet: unregistered folders under a project are not listed (Mark as
project from the picker registers one); renaming a project; moving a
subproject; the organizer's Inbox mode.

## The debug panel (as built)

Carl (2026-12-11) asked for a debug chord so he could get app.dun debug
logs: network, rendering, timings. Ctrl K's "Debug
panel" (or the side bar's foot) opens it as a window like any other: it
docks, splits, and pops out (a popped-out panel shows the desk's figures
over a BroadcastChannel, `dun-acp.debug`). The panel has no chord of
its own: its actions have ids
(desk/src/debug/actions.ts: `debug.toggle`, `debug.open`,
`debug.report`), and keyboard mode (the palette's key twice) binds `d` to
`debug.toggle`, so a keymap change moves one line.

**Recording** (desk/src/debug/recorder.ts) is always on and costs a counter
per event: ring buffers (500 requests, 300 socket events, 200 errors and
retries, 120 one-second buckets), no timers, no React state. Measured in
headless Chrome: 0.9 µs a React commit, 0.4 µs a socket frame, 12 µs a
request (most of it redacting the URL). With the panel closed the desk's
commits are the same as before it opened (0 over 5 s idle, both before and
after; one commit right after closing as the side bar drops its row).

- *Network*: every `fetch` (method, the redacted path, status, ms, bytes),
  every WebSocket (relay, direct tunnel, the ACP socket, terminals: opens,
  closes with code and reason, frames and bytes a second), the hostless
  tunnels' state and path (direct or relayed), and each retry with its
  backoff and reason (tunnel.ts, acp.ts).
- *Rendering*: React's Profiler around the root, the side bar, hosts, the
  session tile, the transcript and each tool group. The release build uses
  `react-dom/profiling` (vite.config.ts aliases `react-dom/client`) so
  `onRender` runs there too. Commits a second, per component, the top
  ones, *idle* commits (in seconds when nothing came in: no frame, no fetch
  answer, no input), long tasks, layout shifts, DOM mutations on the
  transcript.
- *Timings*: the navigation timing, the first session shown,
  session/new's time, its first update, dun's `_meta["dun/phases"]`, each
  prompt's time to its first chunk, the last turn.
- *Errors*: console errors and warnings, uncaught errors and rejections,
  error boundaries (each tile's body and the desk have one, with Try
  again), failed fetches; the same message is one row with a count.
- *Context*: the desk's build, the gateway's or app's version, each host
  with its dun and dun-acp versions, the browser, display mode, window size.

**The panel** (Panel.tsx) renders in its own React root, so its renders are
never in the counts, and reads the recorder at most twice a second. Tabs:
Overview (flags, figures, context), Network, Rendering, Timings, Errors.
Flags: red for an idle render loop (more than 4 commits a second for 3
idle seconds; it names the busiest component), a reconnect loop (5 a
minute), and errors; amber for a hot component (30 a second), a slow
request (3 s), warnings, long tasks, layout shift. loop.test.tsx mounts a
component that re-renders from its own effect (the shape of the session
view's "flashing" bug) under the real Profiler and checks it is flagged,
and a quiet one is not. `dunDebug.report()` in the browser's console gives
the same report as Download.

**Redaction** (redact.ts), applied as each event is recorded and again to
the whole report on Copy, Download and sending: no bodies, ever; query
values and fragments become `‹redacted›`; the segment after `/preview/c/`,
`/tunnel/`, `/relay/dev/`, `/relay/host/`, `/invite(s)/`, `/pair/`,
`/login/`, `/token/`, `/oauth/`, `/callback/`; `Authorization`, `Cookie`,
`Bearer …`, `token=`-like pairs and JSON keys; runs of four or more
pairing words (an invite code); token-shaped strings (16+ base64
characters with letters and digits); any object key naming a token,
secret, password, cookie, authorization, invite, capability, nonce or API
key. The server scrubs a report again (bugreport.Scrub) and strips its own
secrets (the tracker's key) before anything leaves it.

## Bug reports and error logs (as built)

Carl (2026-12-11): "Perhaps we need to integrate with aw4 to get bug
reports!", "and error logs", then: hide it behind an interface; every user
may report; the reporter is the system and the device.

**Where.** "Report a bug" (the panel, Ctrl K, the side bar's foot) is a
form: something wrong or something missing (bug, feature), what happened,
an optional name and contact, "Attach the debug report" (on), "Attach a
screenshot" (off; the browser asks which screen; one JPEG frame). Cancel
left, "Report to <label>" right. The desk posts to the server that served
it: `GET /debug/info` (`{available, label, screenshots, signed}`), `POST
/debug/report`, `POST /debug/error`. The hostless app (app.dun) answers on
its own origin; a gateway on its own. A user's host never forwards
anything. With no tracker the form says "Bug reports are not set up here"
and offers Copy report and Download; errors stay in the panel.

**Error logs.** Uncaught errors, unhandled rejections and error boundaries
go to `/debug/error` once per distinct error (its message and top stack
frame) per page load, at most 10 a page, with the last ten seconds of the
recorder (flags, requests, socket events) as context. The System dialog's
"Send this app's errors to its issue tracker" turns it off (on by
default; kept per browser).

**The interface** (internal/bugreport): a `Sink` (`Name`, `Label`,
`Screenshots`, `File(ctx, Report) (Ref, error)`, `Secrets`) and a `Handler`
for the routes, with per-device rate limits (10 reports and 30 errors an
hour, 300 a server) and a 6 MB body limit. The core knows no tracker; the
config picks one: `none` (the default) or `aw4` (internal/bugreport/aw4).

**Config** (`serve --reporter-config FILE`, default `reporter.json` in
dun-acp's home; on app.dun and on an operator's gateway only; no real URL
or key is in the repo):

```json
{"kind": "aw4",
 "url": "https://aw4.example.org",
 "ingest_key_file": "/etc/dun-acp/aw4-ingest-key",
 "label": "dun's tracker",
 "issue_url": "https://aw4.example.org/p/dun/issues/{issue}",
 "reporter_field": false}
```

- `ingest_key_file`: aw4's project ingest key (report-only), relative to
  the config's directory if not absolute. No write token, no person's
  token: the sink has no field for one. It is never logged, never in a
  response, and scrubbed from errors.
- `label`: what the form calls the tracker. `issue_url`: a link for the
  answer (`{issue}` is replaced); without it the issue is shown as text.
- `reporter_field`: send the `reporter` object (below). Off by default,
  because aw4's `POST /api/v1/report` refuses unknown fields today (huma's
  decoder; `AllowAdditionalPropertiesByDefault: false`); aw4 tracks adding
  it as i_1m9kxv7gy8ry6qa0ngwxbc.

**To aw4**: `POST /api/v1/report` with `Authorization: Bearer <key>` (and
`X-Aw4-Key`, which aw4 reads today). Kinds: bug, feature, crash (uncaught),
handled (an error boundary). `summary` and `detail` are the person's words,
`contact` what they gave, `version` the desk's build and the server's
version, `doing` the route, `message`/`stack` for errors, `context` a
string map: the redacted debug report (`debug_report`) or an error's
recent context (`recent`), and the reporter as unverified labels:
`reporter.system`, `reporter.device`, `reporter.deviceName`,
`reporter.displayName`, `reporter.verified`, and when known
`reporter.user.id`, `.name`, `.email`, `.emailVerified`. With
`reporter_field` on, `reporter: {system, device, deviceName, displayName,
user}` too. aw4's answer `{issue, first, status}`: when `status` is there
(`awaiting_approval`: every report is read by an agent and approved or
declined by a person) the form says "Reported as <issue>; waiting for
review". A `status` that is a path (aw4's follow-up link, which carries a
reporter token) is never passed on.

**Who reported it: the trust chain.**

- *On app.dun* the device signs each report with its Ed25519 device key:
  `SignedBytes` = "dun-report-v1\n" then, each with a 4-byte length, the
  system's relay id, the key, the time (ms, 8 bytes), a 16-byte nonce, and
  the payload's SHA-256 (the wire is `{payload: "<json>", auth}` so the
  bytes signed are the bytes sent; both sides test one vector). The app
  checks the signature, the time (±10 minutes), the nonce (once), and that
  the relay admitted the system with this key as a member
  (`relay.Server.Member`).
- *On a gateway* the session's login is the identity: the gateway's name
  as the system, the token's holder or the OIDC email as the device.
- *What it proves*: the report came from a device holding a key that a
  system admitted to this relay has as a member (and so from that
  system), sent within ten minutes, once. On a gateway, from someone
  logged in to it.
- *What it does not*: who the person is; the device's name and the display
  name are what the device says ("unverified" in context); on an open
  relay (no admissions) the system id is only as the device states it
  (`reporter.verified` says which); a member device can still send
  nonsense, inside the rate limit.
- *A user* (`reporter.user = {id, email, name}`): app.dun's user ids are
  being added separately. `bugreport.Signed.Users` takes a `Users`
  (`UserOf(system) *User`); setting it in `hostlessReports` is the one line
  that fills it.

## Build order

1. **Gateway, one host:**
   - the agents file and stdio spawn;
   - an ACP proxy over WebSocket at `/a/<name>/acp`, and `/agents`;
   - the token, the Origin check, and the update log with `session/load`
     replay;
   - tests with a fake agent and with `dun acp`.
2. **The desktop:**
   - the window manager;
   - the host and agent list;
   - the session window: streaming, tool calls, permission and question
     forms;
   - desks.
3. **The editor:** CodeMirror tiles, the gateway's file API, then `fs/*`
   (buffers first) and `terminal/*` offered to agents.
4. **Many hosts:** add a host by URL, relaying through a gateway, and
   agents run over ssh.
5. **dun's extras** from `_meta`: the plan, sub-agents and jobs.
6. **Retiring dun-web:** done 2026-12-12: `mobile/`, its web export,
   dund's `--web-root` and dund's HTTP API are removed (decisions.md).

## Open questions

- Tokens: one per gateway (generated at first start, like dund's), or one
  per person with several people on one gateway?
- Desks: per gateway, or carried by the browser?
- Does Streamable HTTP, which the RFD requires a client to support, wait
  until an endpoint that offers only HTTP appears?
