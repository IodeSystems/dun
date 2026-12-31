# Event Protocol

The TUI is a **client** of the headless `dun --engine` engine. It re-execs `dun --engine`,
writes user events to its stdin, and renders the JSON event stream on stdout.
The engine stays headless; the UI is pure presentation.

## Direction: Engine → TUI (stdout, line-delimited JSON)

The engine emits events as line-delimited JSON objects. Each has a `"type"` field.

| Type | When | Key Fields |
|------|------|------------|
| `workspace` | Engine starts, reports worktree | `branch` |
| `session` | Session created/resumed | `id` |
| `ready` | The engine takes messages; servers still starting join later | `tools[]`, `servers[]`, `hint`, `startup` (`total_ms`, `phases[]` of `name`, `ms`: where the start's time went), `caps` (as `link_hello`'s: `private-tmp`) |
| `server` | Server status changed (`/rag`, `/mcp`) | `id`, `action`, `message`, `tools[]`, `servers[]` |
| `token` | Streaming assistant text | `text` (chunk) |
| `tool_call` | A tool call is in the session's record (its write, before its dispatch: agentkit writes a round's calls before it runs the first). A call an earlier engine wrote and this one runs again (a replayed question) sends it again at the dispatch, with no `record_seq` | `call_id`, `tool`, `args`, `pending` (true from the write: not running yet; `tool_started` says it runs). A root's bash call that is only `dunctl ask …` (and shown to the user) is sent as `tool` `ask_user` with `args` `question`, `options[]`, `recommended[]`, `multi`, as are its `tool_result` and the `history` items: the ask panel and question row are its row, no bash row. Other bash calls are `exec` |
| `tool_started` | A tool call's dispatch began; live only, no `record_seq` | `call_id` |
| `tool_result` | A tool result is in the session's record (the dispatch's notes, `elapsed_ms`, `edits`, `ran`, kept by call id until the write) | `call_id`, `tool`, `result`, `is_error`, `elapsed_ms`, `edits[]` (see File edits), `ran` (the call as dun ran it, one line, `exec(command=…)`: dun's tool name and its arguments, clipped; only for a call its tool reported; `dun -p` prints it) |
| `message` | A reply is in the session's record: each assistant entry with text, the prose before a tool call included. None at the turn's end | `role`, `content`, `id` (the reply's history item id) |
| `suggestions` | Predicted next messages | `items[]` |
| `notification` | Proactive notification (RAG, background) | `kind`, `text` |
| `ask` | Agent waiting on user input | `ask_id`, `call_id` (the ask_user, `dunctl ask` bash or file call asking), `question`, `options[]`, `multi`, `recommended_all[]`, `no_custom` (answer must be an option), `details[]` (per option its tradeoff, one line, `""` none), `skip` (the person may skip: `answer` with `skip`), `deadline`, `fields[]` (a form, /login's: `{name, title, description, default, required, secret}`, answered with a JSON object of the values; see session-events.md Questions). Sent again, same `ask_id` and `call_id`, by the next engine when the last one stopped with it open (see Questions across a restart) |
| `queued` | Message buffered mid-turn | `text`, `count` |
| `usage` | Token accounting | `total`, `active`, `cached`, `processed`, `generated`, `turns` |
| `done` | Turn completed | `reason` (`interrupted` when the user stopped it; `suspended` when the engine's stop cut an open question, which the next engine asks again) |
| `until` | The stop conditions (`/until`) or their run changed; kept as state | `conds[]` (`kind` turns/goal/plan, `n`, `goal`, `check`, `progress`), `cap`, `turn`, `running`, `paused` (with `running`: a question to the person is open; the run goes on when it is answered), `stopped` (why the last run stopped), `line` (one line for a status bar, idle too: `until: plan · turns 15`, `until: step 3/15 · plan 4 open, 2 ready`, `until: paused (question) · step 3/15`). A run's stop is also a `notification` of `kind` `until` |
| `error` | Turn failed | `error`, `fatal`, `end` (on the error that ended a turn: `failed`, `endpoint` (the model endpoint failed, its retries spent), `cut` (the `--timeout` cut); absent on any other error) |
| `retry` | Provider outage, retrying | `note`, `due`, `seen` |
| `clearing` | A `/clear` came while a turn ran: the turn is interrupted, and the clear waits for it to stop. A message sent meanwhile is queued for the cleared conversation. The `reset` that follows ends it | `waiting` (what the turn was doing: a tool, `the model's reply`) |
| `clear_confirm` | A `/clear` was not done: background jobs run, or acknowledged asks or plan items are open (messages the model never acknowledged are always dropped by `/clear` and never asked about), and the line did not say what becomes of them. The client asks, then sends the slash line `clear jobs=keep\|stop plan=keep\|drop` (only the categories listed); sending nothing cancels. A turn running runs on until the answer. A client that does not ask shows `message`, which names that line | `jobs[]` (as in `jobs`), `plan[]` (`kind`: `ask`/`node`, `id`, `title`), `message` |
| `reset` | Store cleared (`/clear`); the queue is kept. Kept jobs and items are told to the new conversation in one `[clear]` aside on its first turn; stopped jobs send no completion notice | `timing` (`total_ms`, `phases[]`) |
| `jobs` | A background job of the session's started, ended, or was re-tuned (muted); kept as state, the whole list each time | `jobs[]`: `id`, `command`, `log`, `state` (`running`, `ok`, `failed`, `error`, `killed`), `bytes`, `started`, `ended` (unix seconds; 0 running), `code`, `muted`, `pgid` |
| `agent_jobs` | An engine of v0.26.x only (its in-process children's jobs); this build sends none, and its ACP bridge reads it until after v0.27.x. An in-process sub-agent's background job started, ended, or was re-tuned; kept as state, every child's jobs each time (a stopped child keeps its list). `jobs` has the session's own | `jobs[]` as in `jobs`, each with `agent` (the child's id) and `step` (the plan step it works; absent for none) |
| `control` | Control action done (`/isolate`, `/prompt`) | `id`, `action`, `message` |
| `compaction` | Context compacted | `text` |
| `nudge` | A cue or notice from the nudge registry was given to an agent (docs/nudges.md); for eval counts, no client shows it | `name`, `agent` (the child's id; absent for the root) |
| `compacting` | A fold began (`phase: start`); or ended without a `compaction` (`phase: end`, `error` when it failed or was cancelled, none when nothing was folded). Every start ends with one of the two | `phase`, `error` |
| `exit` | Engine leaving voluntarily | `reason` (`input closed`; `jobs quiet`: the input closed and every job left running went quiet; `stopped`; `interrupted`), `end` (how the last turn ended when it failed, as `error`'s `end`; a `--non-interactive` run's exit status is read from it: `endpoint` 3, `failed` 1, else 0) |
| `image_refused` | A message with images not sent (no vision, no `vision_model`; or an unreadable image) | `message`, `content`, `images[]` — the client puts the message back in the composer; `done` follows |

### Token Streaming

Tokens arrive as individual `{"type":"token","text":"..."}` events. The TUI
accumulates them in `m.cur` (a `string` field, not `strings.Builder` — Bubble
Tea copies the model each `Update`). Rendering is deferred via `renderDue` +
`renderTickMsg` to cap redraws at `renderHz` (~20 fps) instead of per-token.

### Tool Call / Result Pairing

`tool_call` is sent when the call starts, `tool_result` when it returns; both
carry `call_id`, and a client pairs them by it (`session-events.md`).

A result with media (an image a tool returned) is text on the wire: its
`result`, and the `history` event's `tool_result` item, carry the text, then
one label per media part, `[image/png, 412 KiB]`. No event carries the media
itself; the session keeps it in `blobs/` (`harness/toolmedia.go`).

### File edits

A `tool_result` whose call changed files carries `edits[]`, one per file:
`{path, old_text, new_text, created, deleted, skipped}` (`proto.FileEdit`),
the whole text before and after, what an ACP `diff` tool-call content
(`{path, oldText, newText}`) needs. `path` is absolute. `created`: no file
before (`old_text` empty); `deleted`: none after (`new_text` empty). Every
field but `path` is omitted when empty; an engine before it sends no `edits`.

The engine reads the files itself, before and after the call
(`internal/harness/fileedits.go`), so the tool's own result is unchanged and
the model is not sent the texts. Read: dun's file tools that write (`edit`,
`write`, `delete`, `move`: a move is the old path deleted and the new one
created). Not read, so no `edits`: `exec`, `eval` (an old session's), any
MCP server's tools (poly-lsp's `node_edit` and `node_delete` were read until
it was removed, 2026-12-28), and a sub-agent's calls. A file another process
changed during the call is in its edit too. A write of the plan file is
saved by dun, not the file tools; its edit is recorded the same way
(`tools.go` `withWrite`).

`skipped` names a file whose texts are left out: `too_large` (over 1 MiB,
before or after), `binary` (a NUL byte, or not UTF-8), `directory`,
`symlink`, `unreadable`, `call_cap` (the call's texts passed 2 MiB),
`history_cap` (in a replay, below).

The edits are kept in the session's `<id>.edits.jsonl` sidecar (a text over
8 KiB as a content-addressed blob, so one version of a file is kept once),
and the `history` event's `tool_result` items carry them, the newest within
8 MiB of texts (older ones `skipped: history_cap`). `/clear` removes the
sidecar with the transcript.

### Queued Messages

A message typed while a turn runs is echoed as `user {id, queued: true}`; the
engine later sends `delivered {ids}` or `withdrawn {ids}` for it
(`session-events.md`). `delivered` goes from the user entry's write, one
per entry, with `record_seq` and `entry` (the user entry's id); `ids` are
the queued and lifted messages only, so a turn's own message's delivered
has `entry` and no `ids`.

### Entry events and `record_seq`

An entry the store writes to the session's record sends its event from
that write, after it, in record order, with the envelope's `record_seq`
(the entry's line in the record): a user entry's `delivered`, a reply's
`message`, a `tool_call`, a `tool_result`. One per item the history makes
of the entry (`internal/harness/recorded.go`), so a live event and a
replayed item agree. Other entries send none. A turn's message is
received first: the record takes the person's words as a `received` mark
when the turn takes the message, before CompleteAsk, Rephrase and the
entry (docs/dun-acp.md "The incremental load"), and its echo (`user`, not
queued) goes from that write with the mark's `record_seq`. A queued echo
carries none: a queued or held message is not received until a turn
takes it. An answer typed in the chat sends no echo: the question's
`tool_result` is its line. A client that reads no `record_seq` ignores
it.
The TUI draws a queued message below everything the turn shows, the reply
still streaming included, and delivered makes it a user row at the end of the
conversation, where it already was (`internal/tui/tui_scroll.go` drawOrder).
An ACP bridge says the same three to its client as `_dun/queue`
notifications — queued (id and text, in order), delivered (with the call
that took it), withdrawn — so a client draws the message in the
conversation where it was sent and settles the row without drawing
another (docs/acp.md "Prompts while a turn runs").

### Editor fs (`editor_fs`)

`{"type":"editor_fs","id":"fs1","op":"read|write","path":"/abs","content":"…"}`:
the engine asks an ACP bridge to read or write a file through the editor
(docs/acp.md "read and write through the editor"). Other clients ignore
it. Live delivery carries `content` (file text). dund's log ring, which
serves replay, resubscribe and state, keeps a copy without it: `size`
(bytes), `sha256` (hex) and `"redacted":true`. The bridge never runs a
`redacted` request, so a replay does not re-read, re-write or re-send text.
The bridge answers with `{"type":"control","id":"editor","action":"fs {\"id\":\"fs1\",\"content\":\"…\",\"error\":\"…\"}"}`.

## Direction: TUI → Engine (stdin, line-delimited JSON)

| Type | Purpose | Fields |
|------|---------|--------|
| `user` | Send a message | `content`, `images[]` (optional: `{path, label}` — a file on the engine's machine and the text in `content` that stands for it) |
| `answer` | Respond to `ask_user` | `value`, `ask_id`, `skip` (the person skipped; `value` ignored) |
| `server` | Control a server (`/rag`, `/mcp`) | `id`, `action` (`status`/`on`/`off`/`auto`/`manual`) |
| `reset` | Clear the session store: as a bare `/clear`, so it may be answered by `clear_confirm` (the slash line `clear …` carries the answer) | — |
| `interrupt` | Stop the turn in flight, keep the session (see below) | `reason` (optional: what stopped it, when not the user) |
| `stop` | Stop processing, exit | — |
| `quit` | Quit entirely | — |

A message sent while a turn is running is **not** queued behind the turn. The
engine calls `Harness.Say()` which buffers it into the next tool result via
`liftQueued()`. Multiple messages batch without limit.

### Questions across a restart

A question open when the engine stops (a kill, a crash, dund's restart, a
model switch, `stop`) is not lost (harness `replay.go`, docs/decisions.md
"Questions survive a restart"). On `stop` the engine ends the turn with
`done` `{"reason":"suspended"}` and sends no `tool_result` for the call;
a kill sends nothing. The next engine, after `history`, opens a turn
(`turn` `{"kind":"continue"}`), sends `tool_call` for the same `call_id`
and the `ask` again with the same `ask_id`. An `answer` to it is that
call's result (`tool_result`), and the turn goes on. An `interrupt`
cancels it: the result says the user cancelled it, and the turn ends
(`done` `interrupted`). A client that matched the first `ask` by
`ask_id` shows the second as the same question.
The questions that survive: ask_user's, the file-access question, and a
bash call that is only `dunctl ask …` (docs/sessions.md "Asking the
user"). A question whose own timeout passes (`dunctl ask --timeout`) is
closed with `answered` `{"by":"timeout"}`.

### Interrupting a turn

`interrupt` (also `/interrupt`, and in the TUI ctrl+c, ctrl+g or esc while a turn
runs) cancels the current turn only. The engine (`Harness.Interrupt`):

1. records the reply text the cut round had streamed as an assistant entry,
   answers a tool call left in flight as interrupted by the user, and appends
   a notification `[the user interrupted this turn] …` with a short note on
   the discarded reasoning (duration, length, last sentence — never the
   reasoning itself);
2. ends the turn with `done` `{"reason":"interrupted"}` — no `error`, no retry;
3. starts the next turn at once when messages were queued during the cut
   turn; otherwise it waits for the next message as usual.

With no turn running, the answer is a `control` event (`id` `interrupt`)
saying so.

With a `reason` (dund sends one when a restart cuts a turn short), the
notification starts `[<reason>] …` instead, a cut tool call's result names
the reason, and the note does not tell the model to wait for the user.

### dund upgrades (service frames)

dund broadcasts `upgrade` `{state, version, exe, waiting, deadline}` to every
connection, with no session in the envelope, when an upgrade is pending (its
own binary was replaced, or a client of another build sent `upgrade`), each
time `waiting` changes, and once as `state: "restarting"` before it restarts.
`waiting` lists `{session, what: turn|question|job|agent, id, detail, hint}`.
A new connection gets the current one at once; an HTTP session stream carries
it too. dund restarts when `waiting` is empty, on `upgrade {now: true}`
(`/upgrade now`, the web's Restart now), or at `deadline` (10 minutes).
A restart (or SIGTERM) that cuts work short interrupts each turn with the
reason, records the session in dund's registry, and the next dund sends that
session's engine a user message starting `[automatic] ` that says what was
cut and to resume. A session whose transcript ended mid-turn less than 30
minutes before dund starts (a crash) is resumed the same way. The next dund
starts at once, with no client: dun-acp runs `dun dund wake` at its own
start, which starts dund when its last stop left such work (or engines to
adopt) and nothing otherwise; and a dund a client starts from inside a
systemd service (the gateway's `dun acp`) runs in a scope of its own, so
a restart of that service (dun-acp's update) does not stop it
(decisions.md "A gateway restart leaves dund running").

### Protocol version

Every frame carries `v`, `proto.Version` (`proto/proto.go`), 1 since the
protocol began. It counts breaking changes only:

- **Bump** when a frame of the new build would be misread by a peer of the
  last version: a field or type renamed, removed or retyped, a field's or a
  command's meaning changed, the envelope changed.
- **Do not bump** for what an older peer already copes with: a new frame
  type (a decoder that does not know it gets a map), a new optional field
  (non-strict decoding ignores it), a new value where the type's doc says
  clients ignore one they do not know. Most changes are these.
- A bump means frames of two versions never meet: each side refuses the
  other, neither translates.

On a mismatch:

- dund refuses an engine link of another version (`link_hello`'s `proto`,
  `internal/dund/enginelink.go`).
- A client sends `hello {version: <its build>}` first and reads `v` on
  dund's `hello` reply (`proto.CheckVersion`). The ACP bridge, on another
  version or a dund too old to answer `hello`, sends nothing else to that
  dund and tells the editor which build to restart (`docs/acp.md`, "dund's
  build"). The TUI's hello (`internal/tui/upgrade.go`) compares builds but
  does not check `v` yet.
- dund checks `v` on every command it reads, hello or not, and refuses one
  of another version (a missing `v` is 0) with an ack naming its build and
  protocol; `hello` itself is answered at any `v`. Until 2026-12-08 it did
  not, so a client that skipped hello was served with no check at all
  (i_1m9c66z3d5ma102sf3frqf). dund does not require hello: clients of this
  protocol send none (`dun mcp`, `dun watch`, `dun msg`, `dun oauth`, the
  engines' rag link, `dun dund ps|sessions|web`), and refusing them would
  break each, and the long-lived ones an older build started, at every
  upgrade. Every one sends `v`, which is the check.

`internal/acp`'s `TestHelloAgainstDund` decodes a real dund server's hello
reply strictly and checks its `v`; `cmd/dun/proto_compat_test.go` decodes
the engine's emitters strictly. `cmd/dun/acp_crossbuild_test.go`
(`TestCrossBuildHandshake`) is the test across two
builds: the newest pinned real release, and this tree's dun with
`proto.Version` one higher (the test binary playing dun), and runs each
build's ACP bridge against the other's dund; both pairs must
be refused at `session/new`, naming both builds and protocols, with no
session created, while the same-build pair opens one. The new side is
this tree with one number moved, not another commit: the bump is all the
hello reads.

## Engine Supervision

The TUI outlives its engine. When the engine process exits:

- **Announced exit** (`exit` event): the engine chose to leave (ctrl-C, stop,
  stdin closed). The TUI may respawn with `--continue` to reattach.
- **Unannounced exit** (EOF on stdout): the engine crashed. The TUI respawns
  up to `engineRestartMax` times within `engineRestartWindow`, then gives up
  with a fatal error.

A respawned engine replays the conversation history (`history` event). The TUI
sets `skipHistory = true` to avoid doubling the scrollback.
