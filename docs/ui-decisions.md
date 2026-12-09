# TUI decisions

Rules for `cmd/dun`, with the reasons. Most are the owner's calls; they were
made after seeing the failure on a real terminal, usually a phone over tmux.
Structure and cache details are in `tui-architecture.md`. Engine-side rules
are in `decisions.md`.

## Standing owner rules

- **No bounce.** A change that adds rows keeps the view's top row (a pinned
  view follows the bottom). A change that removes rows keeps the top row and
  fills blanks below, only down to the bottom of the view as it was, so the
  furthest scroll is where the view is (`holdTop`, `holdShrink`,
  `cmd/dun/askpark.go`, `bounce_test.go`). Cause of the original bug: the ask
  picker is several rows, the composer one; on close the pane grew, pinned to
  the bottom, and every row moved. A terminal resize (the phone keyboard) still
  anchors the bottom. Holds end when content reaches them, at a new width, and
  on reset, session switch and repaint. A shrink while holding keeps the top
  row and cuts the hold (a held form at 48 columns once left the pane blank).
- **The view moves by itself only to follow the bottom (USER, 2026-10-28).**
  A pinned view follows new output and nothing else: it no longer holds the
  last user message on screen while a reply streams (that pulled a reader who
  scrolled to the bottom back up, and swung between the message and the
  bottom around tool calls). The turn's message shows as the head bar while
  the turn runs. A turn ending, an error and a delivered message never
  re-pin; only sending, ctrl+end and the cue do. Scrolled up, the divider's
  right end reads "↓ newest · ctrl+end" and is clickable; it is on the
  divider so showing it changes no row count. ctrl+g was the first choice for
  the key, but it interrupts a turn (`interrupt.go`); with a key map, a
  person can move both (below).
- **Key maps translate; the handlers keep their keys (USER, 2026-10-28).**
  `cmd/dun/keymap.go` is one table of rebindable actions (scope, defaults).
  The key pressed in the conversation or composer is looked up and the
  action's own key is delivered, so no handler changed; a default whose action
  was moved is dropped. A key bound twice in a scope is refused at load and
  the error names both actions; a key that types text cannot be bound there.
  `~/.dun/keys.json` holds a preset (emacs, the defaults; vscode) and your own
  bindings; a broken file is said once and the defaults stay. The interrupt is
  global and asked for by name, never translated: ctrl+g is "global switch" in
  the MCP lists. Pagers, pickers, forms, "/", "y" and esc keep fixed keys. Not
  built: a modal (vim) composer, which is a different composer, not a table.
- **Total height never decreases (USER, 2026-10-22).** A tool run and the
  thinking between its calls form one grow-only box; every block is held at the
  most rows it has drawn (`maxH`; property test `noshrink_test.go`). Thinking
  is a bounded box (USER: "expand to some reasonable size, and subscroll
  there"): it grows to min(10, pane/3) rows, then scrolls inside, following the
  tail while live.
- **Fold only under scroll pressure (owner, 2026-10-27: "not yielding matters
  most").** A block on screen keeps its full height and its content. It folds
  only once it is wholly above the view: a run's finished thought becomes its
  one line, and the held height (`maxH`, a box's `peak`) is released. The
  same refresh moves the view's top up by the rows removed, and a bottom hold
  (`convoHold`) with it, so no visible row moves (`cmd/dun/scrollfold.go`,
  `scrollfold_test.go`). Before, a thought folded to one line when the next
  call came, on screen, and the rows it gave back were blank or showed older
  steps. Not while a panel, a mouse drag, a new width or a new pane height
  keeps its own offsets; not the selected block. A block the person opened
  stays open. The total height drops only by these rows (`foldedRows`, the
  exception to the rule above). Replayed history comes back folded.
- **Focus moves by tab only (USER, 2026-10-23).** Quote: "the movement between
  panes is incredibly obnoxious ... arrow key back shouldn't go between the
  focus groups. it should be tab, and ctrl+tab should be the insert raw tab".
  Arrows never change zone; at an edge they are no-ops
  (`TestFocus_ArrowsStopAtEveryEdge`). Exceptions: right arrow on an empty
  composer accepts the suggestion; left leaves an agent's scope; up/down at the
  composer's edge scroll the conversation.
- **Vertical axis rule.** Up/down move inside whatever you are in (composer
  caret, suggestion picker, palette, ask options) and at its edge fall through
  and scroll the conversation. Reason: on Termux with mouse tracking off, a
  finger swipe arrives as plain up/down keys. A question you cannot scroll
  behind is one you cannot answer. History moves to ctrl+up/down (and up on an
  empty composer).
- **Focus is a pane name on the divider: accent, bold, in brackets. Never
  lower a pane's contrast for focus.** The owner's cue; do not recommend
  dimming. The divider is one dim centered `─` line, labels left-aligned
  (`─ input ─[messages]─ jobs ───`), clickable (2026-11-17; it replaced the
  half-line lean).
- **Process stays visible.** Calls stay in the turn, one readable line each;
  never hide or demote how an answer was produced. Server-prefixed tool names
  are shown as words (`notes · project notes`); logs, inspector and copy text
  keep the real name.
- **Contrast.** `stSecondary` (246 on dark, 240 on light) is for content one
  step below the answer: previews and expanded bodies. `stDim` (240, 2.5:1) is
  for chrome only (arrows, rules, hints, labels). Orange means attention
  (a failed job, not-logged-in; an old transcript's blocked agent); neutral facts are not
  orange. Answer prose wraps at `bandCap` (100) columns, a reading
  width (long lines are hard to follow back); `DUN_READING_WIDTH=<cols>|off`
  changes it. A message the user typed is not capped: it keeps every line
  break and wraps at the composer's width (`typedRowAt`), as typed. Prose wraps at spaces only, so a URL moves whole to the next row.
  Collapsed one-row kinds (notice, tool call, thought) use the whole pane and
  are cut once, at its edge.
- **URLs are OSC 8 links** (`hyperlink.go`): every row of a wrapped URL carries
  the same `id=`, so cmd/ctrl-click and "copy link" give it whole, and a drag
  across the wrap copies it unbroken (`selText`). On for terminals known to
  support it (iTerm2, WezTerm, kitty, Ghostty, VS Code, Windows Terminal, VTE
  0.50+); off for unknown ones, Terminal.app and tmux/screen.
  `DUN_HYPERLINKS=on|off` overrides.
- **Wide blocks scroll sideways, never wrap** (`wide.go`): a code block or
  table wider than the prose column renders at its own width, is cut at the pane
  edge with `... +N cols`, and scrolls with left/right. The streaming reply
  renders the same way, so finishing moves no row.
- **Text is selected, then descended with `▸`.** Right arrow opens and
  descends, left ascends: the same gesture on the activity strip, its rows,
  a job's log and the docs blocks. Selection is stored by identity, not index,
  because rows are rebuilt on every event and a new agent would shift an index
  under the reader's eyes.
- **Panels do not push the conversation.** A panel opening below (palette,
  form, picker) keeps the view's top row; it takes the blank rows, then covers
  the newest rows (`panelHeld`). Draft text survives an ask: the composer is
  copied when a question opens and restored on every kind of close.
- **First-run copy.** "AI service" replaces "provider" on first-run surfaces
  only. A question asked before login is held and put back after the model pick.
  `/login` takes an address and a key; the name is derived from the address.
  `/mcp add` takes one field ("what you were given": a command, an address or a
  preset).
- **Slash commands: bare opens the view, complete acts, partial opens the view
  at that place** (USER 2026-10-24). `/<command>` alone opens its status and
  config view (as `/mcp` opens the switch table). Arguments are operations on
  the config: when they are complete the command does the thing with no view
  (`/mcp off vay --project`); when they are not, it opens the view at that
  section with what was given filled in (`/mcp add` with no target opens the
  add form). `/skill` and `/rules` follow it (`/rules` took over
  `/context-file`, USER 2026-10-25: one name for the rules files). A list's
  status (mode, cost, what it depends on, a warning) is a pane above it,
  never a row; under 80 columns a row is two lines, the name above its
  switches and cost.
- **`/rules` is a tree, with where it looks below** (USER 2026-11-06:
  "we should have those in a tree, with the estimated ctx size, and we
  should also have a lower pane that shows our search paths"). Each
  `@path` import sits under the file that imports it, depth first, one
  indent a level; a missing or unread import is a row that says why. A file
  that imports others shows its cost and, beside it, the cost with every
  import under it that is on. The pane under the list names each root file
  dun looks for, the user's in the home directory first (USER 2026-11-10;
  with sizes; "off" under `DUN_USER_RULES=0`), then the workspace's (✓
  found, ✗ not there, · not read because the other spelling is), the import
  rule and depth, the caps, and what is not read (subdirectories, the
  workspace's `.dun/` and `.claude/`; an `@path` brings one in). Bare
  `/rules` lists each user file, read or not, on one line. Any switch list whose rows have parents keeps its
  rows' spacing, so the indent shows (the indexes under raglit in `/rag`
  too: their parent never reached the TUI before).
- **`/file` filters as you type** (Carl 2026-12-09; reverses USER
  2026-11-06, where a search started only after `/` or `~` and bare letters
  were keys on the row). Every letter is the filter's, as in the other
  switch lists, so j, k and q are filter text too; ↑/↓ move, esc clears,
  then closes. One field is both the filter and a new path: a filter that
  starts with `/` or `~` is a path (every path starts with one of the two,
  and a leading `~` filters as the home), so space is part of it and enter
  adds it for the session, read only. Otherwise space is the session's
  switch and enter on a row opens its picker under the row: scope
  (session, project, global), mode (read only, read and write), on/off;
  ↑/↓ the field, ←/→ the value, buttons "esc cancel · enter apply" with
  apply on the right. It opens on the scope that decides the row and
  sends only what changed; another scope sets both there. The row keys
  are ctrl: ctrl+g/p/s cycle a scope, ctrl+r read only, ctrl+w read and
  write. ctrl+r is whoview's "ask again", but that is another view; ctrl+s
  is XOFF only to a tty with IXON, and raw mode clears it; ctrl+g
  interrupts while a turn runs, in every switch list.
- **The skill reader is a pane below the list** (owner, 2026-10-27): enter
  on a skill opens it; the reader has the keys (tab is its next link, not
  the next pane) until esc on the skill itself closes it. Under 80 columns
  it takes the whole screen instead of a split: at 48 columns a split left
  about ten rows of text, too few to read a skill. References are read the
  way authors already write them, no new syntax: a path to a file in the
  skill's folder is a link, an `@path` (Claude Code's import) is inlined
  (dun/skillview.go). The model's view of a skill does not change.
- **Splash rows are fixed height per width,** so the layout never grows as
  facts arrive (counted estimate, then exact, then spend). Context turns orange
  at 60% of the window (`contextHeavy`).

## Terminal mechanics

- **Mouse mode 1003 (any-motion).** tmux forwards the active pane's mouse mode
  to the outer terminal. Termux raised the keyboard on tap for claude's panes
  (1000/1002/1003/1006) but not dun's (1002 only). dun requests all-motion
  (`/mouse all|cell|off` switches live). Measurement trap: a pty capture of
  another TUI from an untrusted cwd stops at its trust prompt and shows no
  mouse mode; capture from a trusted directory.
- **Bubble Tea v2 replaced a hand-built scroll region.** v1's line renderer made
  dun grow its own DECSTBM scroll region, and that created a bug class: two
  owners of what the screen shows, with commands racing (a clear overtaking
  its sync left rows frozen while the offset moved). v2's renderer is a cell
  diff with hard-scroll optimisation, so the region, the key filter, the kitty
  probe and the SGR packer were deleted rather than ported. v2 negotiates
  kitty keyboard and modifyOtherKeys itself. `normalizeKey` folds shift+enter to
  ctrl+j (keypad enter decodes as plain "enter" and would send).
- **Measure bytes, not CPU.** dun felt slow over ssh on a phone while CPU was
  fine; the cost was 1.8 MB written for a 15 s stream. Colour packing and a
  scroll region cut it 17x (v1 era; v2's renderer now does the equivalent).
  `tea.WithFPS` was rejected: 7% fewer bytes for double the keystroke latency.
  `--replay` of a recorded stream makes byte counts reproducible.
- **A blocking terminal query is not a slow render.** Dependencies can query
  the terminal in package init (`lipgloss.HasDarkBackground`, a 5 s OSC 11
  timeout that bare terminals do not answer; tmux TERMs skip it). Probes must
  run in raw mode with a deadline and accept only a valid reply; an earlier
  probe did a blocking read on a canonical tty and needed an Enter to get
  past.
- **`/repaint` captures before it fixes** (`cmd/dun/repaint.go`): expected
  (the last View) against actual (`tmux capture-pane`), the diff rows, state and
  an event ring, under `$DUN_HOME/bugreports/`. `/repaint report` redacts
  deterministically, then optionally through the model, and prints a
  `gh issue create` line; it never runs gh. Reason: mangled screens were
  reported without evidence, and the next step is to ask which side diverged.

## Interaction details with a reason

- **Descending into a sub-agent (2026-10-27).** Enter or → on an agent row
  in the activity strip shows that child's conversation in the conversation
  pane, rendered like the root's and live while it runs (its history, then
  each transcript entry, through dund for every client). The strip becomes
  the header `↰ agent #N · <task> · ← esc back`; under 60 columns it is
  `↰ #N · <task> · ← esc`, and the task is what is cut, never the way back.
  The task is secondary, not dim: it is content. esc (or ←) returns to the
  root's conversation at the row the reader left it; the root's events that
  arrived meanwhile were applied to it, not to the child's view. A question
  from the root (ask_user) leaves the child's view, because it needs the
  screen.
- **Dismissed agents are one stack (2026-11-04).** A dismissed child is
  history, so all of them are one row, `≡N dismissed <tokens>`, after the
  live agents, in the one-line strip and in the table. → (or enter) on it
  lists them under it, indented, where each can still be descended into; ←
  on the stack or one of them folds it. The strip never lists it open. The
  table's head still counts every agent.
- **The open table is most recent first (2026-11-04).** Opening the
  activity table (tab, →, a click) sorts agents and jobs together by their
  last activity: running rows first, then by when an agent last changed or
  a job ended. The order is taken when the table opens and kept while it is
  open, so rows do not move under the selection; a row that arrives
  meanwhile goes at the end. The selection starts on the top row. The
  one-line strip stays in id order.
- **/plan shows who works what (2026-11-05).** A tree whose every node is
  done or dropped folds into one row at the end, `≡ N trees finished · M
  nodes`, which opens to them; the graph keeps them. A node a child owns is
  drawn in that child's colour (a palette with no green, red, orange or
  pink: those already mean something) and tagged `agent N <state>`; a
  working owner's open nodes spin, the main agent's node in progress spins
  during a turn and shows a pink/orange `?` while it asks. Motion, not
  dimming, says what is active. enter on a node a child owns dives into
  that child; on the main agent's working node it closes the screen;
  otherwise it opens details, as → always does.
  The selection and open rows follow their node when an update moves the
  rows (a tree finishing above the cursor), so the next key acts on the
  node the person was on.
- **Talking to a plan node lends the composer (2026-11-05).** `t` on a node
  closes /plan, the placeholder and status say `tell <owner> about node N`,
  and enter sends `/plan tell`; esc sends nothing. Either way /plan comes
  back. The owner changes the plan to match: the words are an instruction,
  not an edit.
- **`/who` is one searchable screen (USER 2026-11-06).** A status pane
  ("you are <name>", the counts, a dund failure) over one list: this
  session, its sub-agents under it as a tree (`├─ #N state`), then the other
  live sessions, then the `dun msg` listeners. The names are dund's
  (dun_list's), so a name on the screen is one dun_msg takes; with no dund,
  this session is its id and the others are not listed, and the pane says
  why. It is type-to-filter like `/skill` (space adds a word once one
  letter is typed); a sub-agent that matches keeps
  this session above it. Sub-agents update from agents events; the sessions
  are asked once on open and again on ctrl+r (`whoview.go`). A sub-agent
  has no name, only its number, and no children, so the tree is one level.
- **Typing while descended tells the child** (a `jobs tell`: its next
  message), and the placeholder says so. Chosen over a read-only view
  because the reason to open a child is usually to correct it, and the
  other way (go back, ask the root to tell it) costs a root turn and the
  root's context to relay one sentence. The message is shown when the
  child's transcript takes it, as the root's are, so every client shows the
  same. The parent is told too, as an aside before the child's next report:
  live, a parent that was not took the report for "a leftover instruction".
  A running child takes a tell as any session takes a message mid-turn
  (decisions.md, "Telling a working sub-agent", USER 2026-11-20): it is
  queued and lifted after the child's next tool result, or read in a turn
  of its own after its last round. Sub-agents are addressable like any
  session.

- **Interrupt.** ctrl+g interrupts a busy turn (`interruptKey`; ctrl+k was
  tried first and took the composer's kill-to-end-of-line, USER 2026-10-22).
  esc interrupts after every other esc consumer. ctrl+c interrupts too; a
  second ctrl+c within 2 s quits the TUI, and the session keeps running. The cut
  round's streamed reply is saved, an orphan call is answered with a
  user-interrupt result, and a marker notes the reasoning's duration and last
  sentence, never the reasoning itself. Typed messages stay pending and start
  the next turn at once. Running background jobs are listed in the marker,
  not stopped.
- **/exit asks about work under way (Carl 2026-12-09).** With a turn
  running, a sub-agent working, a background job running or open steps
  in the session's plan, /exit (and /close) asks on the status line:
  `s stop the work and close · c close, leave it running` (c, the
  primary, on the right; enter takes it). s interrupts the turn, kills
  the jobs, then leaves (dund stops the engine unless /persist is on or
  another client is attached; with either, sub-agents run on). c quits
  as ctrl+c does: no leave, the session runs on. Nothing under way: /exit
  leaves and quits at once. ctrl+c is unchanged: it stops the turn, and
  quits without stopping the session. esc's hint no longer pairs them:
  `to exit: /exit (ctrl+c quits, the session runs on)`.
- **Killing jobs is explicit.** `/jobs kill`, `x` on a row, or
  `exec_monitor kill`; "kill all" asks y/n. Host shells get SIGTERM to the
  group, SIGKILL after 2 s; Docker uses `docker stop --time 2` on the named
  container. A killed job's completion notice says it was killed, not that it
  failed.
- **The own-words answer is a row of the list (USER 2026-11-10).** The last
  row, `› type an answer…`, is a text field in place: highlighted, it takes
  the keys; a character typed or pasted on any other row moves there and
  types. Every printable key types ("no" is a common answer), except space
  on a multi-select option row, which toggles. A detail is ctrl+d
  (single-select), not a letter. esc clears the
  words, then parks the question. In multi-select the words are one more
  checked entry; enter keeps them as an option. An ask with `no_custom`
  (proto `Ask.NoCustom`) has no text row.
- **Edit an answer.** Tab or right arrow on an ask option puts what enter
  would send into the text row. `multi` is described to the model as
  "pick several"; models never set it before the description named the cases.
- **ctrl+tab types a tab.** Pasted tabs are kept (bracketed paste); a tab in
  the composer is a literal tab.
- **Thinking is one line; ctrl+t shows all of it.** Reading it all was too
  much. The prompt asks for a bold title line, `**<what>**`, at each step
  (decisions.md, "Thinking titles are bold"); a thought is one row (title,
  time, words): the latest title, else the first line. ctrl+t flips
  every thought, in tool runs too, for the session. Folded from the start, so
  the end of a round moves nothing; a flip keeps the view's top row. Open, the
  body is Markdown in the thought's colour. Search and enter (pager) always
  have the full text.
- **ask_user is one question at a time** (the answer to one guides the next).
  A turn that ends for any reason closes and settles its open question.
- **Where trust shows.** Agent previews show state and spend.
  Exec shows the verdict and the last informative line, not a bare `FAIL`.

## Why the scroll bugs hid

The scroll-overlay hunt (2026-08-06 to 08-09) cost a session and ended on code
that was correct. `scrollOverlay` was right the whole time; the frame it drew
into was one row too tall, Bubble Tea's renderer keeps the last h lines, and
the row was deleted before display. Nothing in the code or the tests could see
it, for structural reasons that shaped the current code:

- **No value represented the frame.** Geometry lived in three places written by
  different functions at different times: the viewport (offset and height),
  `convoEntry.rowOffset` (render output written back into model state, valid
  only until the next `refresh()`, with no way to tell it is stale), and a
  parallel `blockH` slice. `View` computed a fourth copy inline, and that copy
  drifted. The `frame` value in `cmd/dun/tui.go` is the answer: one pure
  layout holding rows, block heights, offsets, convo height and wrap width,
  stored as `m.frame`, so "does the frame fit the terminal" is a field
  comparison and not a rendered-string assertion.
- **Tests took the leaf shortcut.** Because layout was observable only as a
  rendered string, every overlay test called the leaf function and compared its
  output; the trace replay re-implemented the leaf's search inside the test. Ten
  tests, none able to fail on the real defect. Test the frame, not the leaf.
- **`refresh()` does four jobs** (wrap blocks, measure them, set the
  viewport content, decide where to scroll) and still has about 100 callers
  (`grep -c 'refresh()' cmd/dun/tui.go`). Most want only the first three.
  Scroll policy has several owners (`updateScrollPin`, `refresh`, the mouse
  handler, resize). A change in that code should split content from scroll
  policy first; do not start it cold, it has no user story of its own.
- **Measured cost of `refresh()`** (2026-08, a resume-sized conversation of
  about 7.2k rendered lines, 4.6 MB, 550k escape sequences, Ryzen 9). Fixes
  that got it: skip refresh when only the height moved, skip wrapping blocks
  that already fit, and stop handing the viewport a joined string it only
  splits back (`convoPane`).

  | | before | after | why |
  |---|---|---|---|
  | height-only resize | 12 ms | 23 us | refresh skipped |
  | width nudge (80 to 79) | 136 ms | 0.29 ms | blocks that fit skipped |
  | width halve (80 to 40) | 143 ms | 4.1 ms | genuine re-wrap |
  | token append | | 25 us | |

  The remaining 4.1 ms on a halving is real work. `refresh()` still
  re-renders every block per call; the constant is small enough that nobody
  notices, which is how it grows back.
