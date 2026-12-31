# dun in editors: the Agent Client Protocol

`dun acp` is dun as an [ACP](https://agentclientprotocol.com) agent: an
editor starts it and speaks ACP (JSON-RPC 2.0, one message per line) on its
stdin and stdout. The bridge is a client of dund over dund's unix socket, as
the TUI is, and starts dund when nothing listens. dund owns the sessions;
the bridge translates events and commands and keeps only what a translation
needs. Code: `internal/acp`, `cmd/dun/acp.go`. Why: `decisions.md`, "ACP
bridge".

## Configure an editor

`command` must find dun: `dun` on the editor's PATH, or an absolute path
(`which dun`). Log lines go to stderr, which the editor keeps in its agent
log; `dun acp --debug` adds the SDK's diagnostics.

**Zed** (`settings.json`; or Agent Settings, External Agents, Add Custom
Agent). Format checked against zed.dev/docs/ai/external-agents, 2026-11-24:

```json
{
  "agent_servers": {
    "dun": {"type": "custom", "command": "dun", "args": ["acp"], "env": {}}
  }
}
```

Zed's command palette `dev: open acp logs` shows the messages.

**JetBrains IDEs, Air in IDEs and AI Assistant** (`~/.jetbrains/acp.json`;
Agents page, Edit acp.json; merge with entries already there, then restart
the IDE). Format checked against jetbrains.com/help/air
(air-in-ides-manage-agents), 2026-11-24. The command must be an absolute
path:

```json
{
  "agent_servers": {
    "dun": {"command": "/home/you/.local/bin/dun", "args": ["acp"], "use_idea_mcp": true, "use_custom_mcp": true}
  }
}
```

`use_idea_mcp` and `use_custom_mcp` give the agent the IDE's MCP servers;
dun connects them as this session's servers (below, "The editor's MCP
servers"); set them false for none, or turn them off in dun with
`/mcp map auto off --global`. **Unverified:** what the IDE sends for them
(stdio or http, and whether a stdio command runs off the IDE's host). **Unverified:** the
standalone JetBrains Air app; its docs name custom ACP agents only through
an organization's Agents page (a JSON entry in the ACP registry format).
Not run in any JetBrains product yet.

**Neovim** (CodeCompanion, avante.nvim and others): each plugin has its own
adapter config; give it the command `dun` and the args `["acp"]`.
**Unverified.**

## Trace (`DUN_ACP_TRACE=1`)

Off by default. With `DUN_ACP_TRACE=1` in the bridge's environment, `dun acp`
appends one line per JSON-RPC message, in and out, to `~/.dun/logs/acp-trace.log`
(`$DUN_HOME/logs/`) and prints that path once to stderr. A line has the UTC time
(ms), `pid=`, `in`/`out`, the method (`result`/`error` for answers), `id=` and
`session=`. Never params, prompt text or tool args. `session/prompt` and
`session/cancel` also get a `--` line from the bridge: `turn_running=` and
`action=queued|started|cancelled-running|nothing`. Use it to see whether an
editor sends `session/cancel` before a new `session/prompt`. Code: `trace.go`.

The bridge numbers each prompt of a session (`id=N`, the bridge's own, not the
JSON-RPC id) and logs its life:

- `prompt id=N queued_behind=k`: sent; k prompts of the session still wait.
- `prompt resolved id=N stop=end_turn|cancelled|- err="…"|- age=…`: every
  answer, whatever ended it (the turn's done, an error, a cancel, a gap). `-`:
  none. `prompt dropped id=N`: the send to dund failed.
- `STUCK id=N echoed= inTurn= gap= slash= age= untilHeld= suspended= ask=
  cancel=`: once per prompt, when it is older than 60s and dun's last
  `turn_state` was idle. The fields are the bridge's state that keeps it
  unanswered: `echoed` (dun named the message), `inTurn` (its turn's end
  answers it), `gap` (held by a snapshot gap), `slash` (a command),
  `untilHeld` (a stop condition's run holds it), `suspended` (the engine
  stopped with a question open), `ask` (a question waits for the next prompt),
  `cancel` (a session/cancel waits). The watchdog looks every 10s. Code:
  `watch.go`.

Independent of the trace, the bridge tells dund how many prompts wait
(`client_state`, docs/sessions-and-dund.md, "Client state"); `/sessions` and
`dun sessions` show it, and `SPINNING` where dun is not busy.

## Icon

Files in `release/acp/`:

- `icon.svg`: the ACP registry icon. A hard hat, 16x16 viewBox, one
  colour (`currentColor`), no hardcoded colours. Meets the registry's
  validation (FORMAT.md, CONTRIBUTING.md "Icon Validation"). Use this one.
- `icon-mascot.svg`: the foreman (`internal/tui/mascot.go`, 13x11 pixel
  grid) as a one-colour pixel silhouette, same rules. Candidate; the hat
  reads better at 16 px.
- `icon-color.svg`: the hard hat in yellow, hardcoded colours. For places
  that allow colour (site, org console). Not valid for the registry.

How an icon reaches an editor: only through the registry. A registry
`agent.json` has `"icon": "<url of icon.svg>"` and the registry repo holds
`<agent-id>/icon.svg`. The ACP schema's `initialize` response carries no
icon (`agentInfo` is name, title, version, `_meta`). JetBrains
`~/.jetbrains/acp.json` and Zed `agent_servers` document no `icon` field
(checked against their docs, 2026-11-24), so a locally configured agent
shows the editor's default icon. No change to `internal/acp` helps.

## What an ACP session is

- `session/new` creates a dund session in `cwd`, **in place**: no
  worktree, so dun edits the files the editor has open, on disk (dun's
  default; the bridge passes no `--worktree`). The engine runs with
  `--no-suggest`: no ACP client shows suggestions, and each one is a side
  call. The session id is dund's: `dun --resume <id>`, the TUI's session
  list and dun-acp's desk open the same session, and what one client does
  every other shows (another client's message is a `user_message_chunk`).
- `session/load` takes a dund session id. A session dund does not have
  (stopped, or older than dund) is adopted from the workspace's session
  file. The conversation is streamed before the answer: user messages,
  thinking, replies, and each tool call with its result and diffs. dun's
  own notices are left out. Each entry's record seq rides its last
  update, as the entry events' row below sends it live; an entry with no
  update that can carry it (a notice) sends it alone (an entry the record
  does not have, none). Each text is what entered the session: a result
  stubbed or clipped since is sent whole. `initialize` says
  `agentCapabilities._meta["dun/loadAfterSeq"]`: a load with
  `_meta["dun/afterSeq"]` N (and `["dun/max"]`) streams only the
  record's entries after record seq N, and its answer says
  `_meta["dun/afterSeq"]` N, and `["dun/dropped"]` (`[{seq}]`, the
  entries at or below N the record says were dropped), when dund could
  (docs/session-events.md "Snapshots and reconnects"); otherwise the
  whole conversation and no `dun/afterSeq`. The seqs come in record
  order: the engine sends each entry's event from its write. A
  `session/prompt` with `_meta["dun/prompt"]` (the gateway's key for its
  lines) has the key said again on its message's seq line; a message
  from elsewhere is echoed with `_meta["dun/message"]` (dun's id), and
  its seq line says the same; a steering message's seq line has
  `_meta["dun/steered"]`, the client's `dun/steeringId`: a tombstone
  finds the message by them.
- Closing the editor detaches; dund keeps the session. `session/close`
  (advertised) cancels the session's turn as `session/cancel` does, ends
  its prompts `cancelled`, and detaches.
- An unknown session id (prompt, or a load with no dund session and no
  session file in the workspace) is `-32002` with `data.sessionId`; a
  request before `initialize` is `-32600`.
- A lost dund connection (dund restarting into a new build) is redialed
  for 2 minutes and resubscribed after the last event seen; a prompt
  waiting meanwhile is answered when its turn ends. A restarted dund's
  log is a new epoch whose seqs start again: it answers with a snapshot,
  and the bridge takes the snapshot's epoch and seq whatever the seq. The
  turn's `done` may be lost in the gap, so after any snapshot that stands
  in for missed events, the engine shown idle (`turn_state` idle, nothing
  queued, no question) answers the prompts that were in a turn
  `end_turn`: from the snapshot, or from a `turn_state` that comes later.
  A snapshot with no `turn_state` shows the engine idle (an engine says
  one when a turn starts), unless its engine state is an engine the new
  dund adopted (`docs/engine-adoption.md`), which may be mid-turn: its
  next `turn_state` or `done` says. A turn that starts first answers them
  with its own end. Not while a question the restart suspended waits to
  be asked again, nor while a stop condition's run goes on (see "Stop
  reasons", "Config options"). Code: `session.go` (`afterGap`,
  `gapIdle`). Each new connection says hello first (next section).
  A prompt that comes while the link is down (dund between its stop and
  its restart) waits for the redial instead of failing, and says so at
  once. A restarted dund does not keep a session nothing was asked in (a
  `session/new` with no prompt yet) and answers the resubscribe "no such
  session": the bridge starts it again under its id (`create` with
  `resume`), so the editor's session goes on (`resubscribe`).
- dund's pending upgrade (`upgrade` broadcast, `docs/sessions-and-dund.md`
  "Coordinated upgrade") is said in the session as agent text: at the start
  of each prompt while one is pending (the build, what dund waits for, the
  time it restarts anyway, that the prompt runs, and that `/upgrade now`
  restarts dund at once), and in a running prompt when what it waits for
  changes, when dund restarts, when it is back, or when the upgrade fails.
  Not at every `upgrade` event: dund repeats it on each new link. dund
  holds no message a person types, so the prompt is not held; the TUI's
  banner says the same thing. Code: `pending.go`.

## dund's build

The bridge says `hello` with its build first on every connection to dund
(session/new, session/load, each reconnect), as the TUI does when it
attaches. dund's reply names its build, and the reply frame's `v` is the
protocol dund speaks (`docs/event-protocol.md`, "Protocol version").
Code: `upgrade.go`.

**Another protocol, or a dund too old to answer hello.** The bridge sends
nothing else to that dund. At session/new or session/load the request
fails, and the JSON-RPC error's `message` is the explanation itself (not
`Internal error` with the text in `data`, which may be all an editor shows:
JetBrains users report "Failed to initialize ACP session. Error: Internal
error"). It names both
builds and says what to do: if the agent is the newer build, stop dund
(`kill $(cat ~/.dun/dund.pid)`) and send the prompt again, and dund starts
from the agent's build; if dund is the newer one, restart the dun agent in
the editor. When a reconnect finds such a dund (dund restarted into an
incompatible build), the prompts waiting fail with the same message, and
so does each later prompt; each one first tries dund again, so the prompt
after the person restarted dund goes through, on the same session.

**dund moves to a new build** (its `upgrade` broadcast with state
`restarting` to a build other than the bridge's, or a reconnect's hello
naming one): the bridge goes on working with it (the protocol matched),
but the bridge is still the old binary, so a fix in the bridge reaches
this editor only when the editor starts the agent again. Each session says
so as agent text: `[dun] dund now runs build X; this dun agent is build Y
…`, at once in a prompt that is running, otherwise at the start of the next
prompt (an update between turns is shown by some editors and dropped by
others). A session opened later says it too. A dund at another build when
the bridge first meets it is only logged: dund did not change under the
bridge, and the TUI is what moves dund to a newer build.

**The bridge does not exit by default.** The issue that asked for this
(i_1m8q3sfqfen03491p6env1) proposed exiting so the editor respawns the
agent and replays via session/load. What editors do when an ACP agent
exits (checked 2026-12-08, their docs and issue trackers): Zed shows the
thread in an error state ("Server exited unexpectedly", zed commit
bc2108c) and does not respawn it; JetBrains' AI Assistant docs say nothing
of a restart, and users report "process exited unexpectedly" errors that
needed the IDE restarted. Neither documents a respawn followed by
session/load. Exiting would trade "fixes arrive late" for "the chat
breaks", so the default is the note, and the person restarts the agent
when it suits them. `dun acp --exit-on-upgrade` is for an editor that does
respawn: on such a build change the bridge exits (status 0) once nothing
is in flight: no prompt of any session running or queued, no permission
request open, no editor request being answered; it checks again after
500 ms so the last prompt's answer is written first. While a prompt runs
it waits, and exits when that prompt is answered. A permission request
open in a turn another client started holds the exit until the next
prompt ends. Not yet run against an editor.

## Updates

| dun event | ACP `session/update` |
|---|---|
| `token` | `agent_message_chunk`; a `message` (one per reply entry) sends its text only when it came whole, not as tokens |
| `reasoning` | `agent_thought_chunk` |
| `tool_call` | `tool_call`, `pending` when the event says `pending` (the call's write; a round's later calls wait), else `in_progress` (a release's engine, a replayed call), kind from the table below, `title` the call's `title_for_user` when the model sent one (the line it wrote for the person watching; docs/decisions.md "title_for_user"), else the tool and its main argument (exec as `bash: <command>`, first line, 80 characters), `locations` the files its arguments name, `rawInput` the arguments |
| `tool_started` | `tool_call_update` to `in_progress`: the call runs now. The desk times the call from it |
| `tool_result` | `tool_call_update`, `completed` or `failed` (`is_error`); content: the result text, then a `diff` per `edits[]` file (`oldText` absent for a created file); a `skipped` edit is a text line naming the file and why |
| `plan` | `plan`: the tree in order, a repeat row once, dropped rows left out; todo and blocked are `pending` (ACP has no blocked), doing `in_progress`, done `completed`; a ready todo is priority `high`, the rest `medium`. Since ACP has no blocked, a blocked entry's text says it: a blocked node no child owns (it waits on the person) reads `Waiting on you: <why> (<title>)`; one a child owns (`child N`, `agent:N`) reads `Blocked: <title>: <why>` at `medium`. Waiting on you is the least urgent of what waits on the person, after a permission and a question (see "Questions"; Carl 2026-12-07), but neither of those is ever a plan entry, so within the plan it stays `high`: the person's to act on, beside a ready todo (the agent's). A node's why is free text with no kind, so the bridge cannot tell a node waiting on a question from other waiting. A turn that ends (`end_turn`) with nodes blocked on the person ends on them: the agent's last text is `Waiting on you:` and each node's title and why, said once per change of that list, not at every turn's end. After them comes `Left open:` and each other open node (todo, doing, blocked on a child) with its status, under the same once-per-change rule: a turn that ends silently with open nodes reads as done. A blocked entry also carries `_meta.dun` = `{"status":"blocked","waitingOn":"you"|"child N","why":…}` for an editor that reads it; one waiting on you adds `"step"`, its id, and the desk's plan card draws that node's ask under it (asks.md "The plan is one card in the chat"). A main agent's ask node reads `Waiting on you: <question>`, its fixed reason left out. An entry whose node a child owns (any status) carries `_meta.dun.child` (N) and `_meta.dun.title` (the node's own title, without the text's `(child N: <state>)`): the desk's plan card names that sub-agent under the step, "worked by sub-agent N · show work", opening its window (asks.md "The plan is one card in the chat"). The stop reason stays `end_turn`: ACP has no "waiting on the user", and each other reason says something false (a limit hit, a refusal the editor drops from history, a cancel). Before 2026-12-07 such a node read as an untouched todo and the turn ended "done" with its question unseen (i_1m92ax8046wc7yxanm0hjs). The question is text, not a `session/request_permission`: a blocked node is not a question the engine holds open, and a turn's end cannot wait on an answer. An editor that advertises `clientCapabilities.plan` (or JetBrains Air's `planContentDelta` or `planFile` in `_meta.jetbrains.air.capabilities`) gets the same entries as the unstable `plan_update` instead (`plan.type` `items`, `planId` `dun-<session id>`: a session has one plan), as the plan-operations RFD says to. The plan persists: the engine says it once at start when it has rows (so dund's snapshot and `session/load` carry it), and the bridge keeps the last plan sent and sends it again at the start and at the end of each prompt (an editor may clear its plan per turn; each update replaces the plan, so a resend is harmless) |
| `commands`, `catalog` | `available_commands_update`: dun's commands, a command's usage (or its choices) its input hint; then the skills that are on (see "Skills"), sent again when the catalog's skills change |
| `user` (another client's) | `user_message_chunk` |
| an entry event's `record_seq` (`tool_call`, `tool_result`, `message`, `delivered`) | `_meta["dun/recordSeq"]`, the entry's seq in the session's record, on the entry's own update: the `tool_call`, the result's `tool_call_update`, a whole reply's `agent_message_chunk`. A streamed reply (its chunks went before the write) and a delivered message (its line is the gateway's own, or the echo's) send a `session_info_update` with only that field, at the event. The gateway's watermark for an incremental `session/load` (docs/dun-acp.md "The incremental load"). An event without `record_seq` (an older engine, a replayed call's start) carries none. |
| `request` (done), `spend` and `usage` | `usage_update`, see "Usage, context and cost" |
| `upgrade` (dund's broadcast, no session) | `agent_message_chunk`, `[dun] dund is restarting into build X …`: at each prompt's start while pending, and in a running prompt when its state or waits change (not on a repeat); `restarting`, the reconnect ("dund is back") and `failed` likewise in a running prompt. See "What an ACP session is" |

Tool kinds:

| kind | tools |
|---|---|
| `read` | file_read, file_list, node_read; `read` |
| `edit` | file_edit, file_write, node_edit, node_refactor; `write` |
| `delete` | file_delete, node_delete |
| `move` | file_move, node_rename_file |
| `search` | file_grep, node_query, search, docs_search, lookup, any `*_search` |
| `execute` | exec, eval; `bash` |
| `think` | recap, asks, plan_* |
| `fetch` | fetch, web_fetch |
| `other` | anything else |

An MCP server's tool (`<server>__<tool>`) is looked up by its own name.
dun's `bash`, `read` and `write` reach the bridge as exec,
file_read and file_write/file_edit (`session-events.md` "Tool calls"); the
names in the table are for an older engine. An exec (or bash) call
whose command is a dunctl command takes that command's kind:
`dunctl plan …`, `dunctl recap`, `dunctl agent …` are `think`;
`dunctl bash …` is `execute`; `dunctl mcp <server> <tool> …` is the
tool's kind by the table (node_edit `edit`, docs_search `search`), else
`other`. Code: `internal/acp/tools.go` (`toolKind`, `dunctlKind`).

Only the tools `event-protocol.md` "File edits" lists carry diffs, and a
plan-file write (dun writes the plan itself and records its edit): exec,
eval, node_refactor and node_rename_file change files the editor is not
shown a diff for. On `session/load` a result with no recorded edits (a
session from before the edits sidecar) gets its diff from its call's
arguments: each `{old, new}` of file_edit (or dun's write) as a diff of
the two texts, a whole-file write's `content` as a new file's; a section
or node write has none (`convert.go` `argEdits`).

### Usage, context and cost

`usage_update {size, used, cost}` goes out after each model round
(`request` `done`: `used` = its prompt + generated tokens, `size` its
window), after each round's cost lands (the engine sends a `spend` event
after every round; its `session_cost` moves `cost`, so the cost grows per
round, not per settle) and at each turn's end (`usage`: `used` = `active`, the context now;
`size` = `window`). An update equal to the last one is not sent.
`session/load` sends one with the session's last `usage`. Nothing is sent
until a window size is known.

`_meta.dun.answeredBy` on a `usage_update` is the model the gateway said
answered the last turn when it is not the one dun asked for
(`usage.turn_stats.answered_by`, decisions.md "Answered by"). It is state:
on every update while it holds, absent once a turn is answered as asked,
and a change of it alone sends an update.

`cost` is `usage.spend.session_cost`, the session's cumulative spend. It is
sent only when dun has one in `USD` or `USD estimate` and not mixed with
another currency (other currencies, such as old "credits", are not ISO 4217
codes and are not sent). Both go out as `USD`; for `USD estimate` (a price
dun computed itself) the cost's `_meta` is `{"estimate": true}`, since ACP's
Cost has no estimate flag. It is a sum of the costs the gateway reported per
response. A client that wants "exact" must not assume it. Rounds from before the cost was reported, or a
provider that reports none, are not in it.

The desk's composer does not show this figure: it shows the chat's spend
in the person's window, its own and its sub-chats', from the host's
`/usage?kind=chat` (`internal/acpgw/usage.go`, `harness/spendwindow.go`),
read again on each `usage_update`. A sub-agent's rounds are in the stats
ledger under its root session with `child: "child#N"`; that chat is the
session `<root>.<N>`.

The prompt response carries `usage` (ACP's unstable field, SDK v0.20.0):
the turn's own totals from `usage.turn_stats`, sub-agents and side calls
included. `inputTokens` = `prompt` (cached part included), `outputTokens` =
`completion`, `cachedReadTokens` = `cached`, `cachedWriteTokens` =
`cache_write` (both omitted when 0), `totalTokens` = input + output. dun
does not count reasoning tokens apart, so `thoughtTokens` is never sent. A
turn with no `turn_stats` (cut before its first round, or an older engine)
has no `usage`. When one turn's end answers several queued prompts, each
gets the same totals.

## Prompts

A prompt's text blocks are the message; a `resource_link` is
`[file: <path>]` (the model reads it with its tools); an embedded text
resource is quoted with its path. dun advertises `promptCapabilities.image`
and no audio; an audio block is dropped with a note.

An `image` block is passed as the TUI passes a pasted image: its bytes are
written to `$DUN_HOME/images/<sha256>.<ext>`, the text gets a label where
the block was (`[image 1: shot.png 1920×1080]`, numbered across the
session; the name is the uri's last element, else `image.<ext>`), and the
`user` message carries `images: [{path, label}]`. A `file://` uri with no
data, inside the session's cwd, is used in place. Types are png, jpeg, gif
and webp (checked by decoding, not by `mimeType`); the limit is 20 MiB. Bad
base64, another type, too large, a file outside the cwd, and an `http(s)`
uri (dun does not fetch) each leave a note in the text, `[name was not
attached: why]`, and no image. Whether the model reads the image, has it
described by the configured vision model, or refuses the message is the
engine's: a refusal (`image_refused`) is shown as the agent's text and
ends the prompt with `end_turn`. While the vision model describes, a
thought says so (a media notification). A steering message carries no images.
A prompt that starts with `/` and names one of dun's commands is run as
that command (control `slash`): its reply is the agent's text, and the
prompt ends with it, or after 3 s for a command that says nothing, or with
the turn when the command starts one. A reply that comes after those 3 s
(a command waiting on a server start or a model call) is still shown, as
agent text after the prompt's end, for 5 minutes; a reply to another
client's command is not shown. A command whose answer is a view's data,
which the TUI draws as a screen, has it as text: the bare `/plan` (the
plan, besides the `plan` update), `/mcp tools`, `/suggest`, the bare
`/context` (the TUI's Context tab as text: the window used of its size,
the system prompt, compactions, recaps, truncated tool results, the
settings; `contextview.go`), the bare `/model` (the TUI's roles window as
text: every role's model and where it came from, and what each request
runs on now; `modelview.go`), the bare `/usage` (the TUI's Usage tab as
text: the session's tokens, side calls, cache, cost and limits, and this
month's spend and budget; `usageview.go`) and `/usage spend`, `repairs`
and `perf`. `/model <provider> <name> [--session]` and `/model use …`
set a model from the editor: the save is the TUI's
(`dunconfig.ApplyProviderOp`), and a switch of main restarts the engine
on it, on the same conversation, at its next idle (a `move_request` with
the model, which dund carries out as it does `switch_model`); the model select
then follows the new settings. The select (Config options) is the
session-only switch, `/model … --session` without the slash.
`/usage spend login` answers with the terminal command (`dun spend
login`): the Console login opens a browser or reads a pasted code.
The bare `/config` is the session's model settings as text (provider,
address, model, whether a key is set, the config file; `configview.go`);
`/config reset <role>` and `/config effort <tier> <value>` are the TUI
roles window's `x` and `e`, saved through the same writer
(`dunconfig.ApplyProviderOp`) and used by what starts next. The bare
`/status` is this session as text (the engine's build, the workspace,
the model and effort, the tools and their cost, the context, the spend,
then each server, skill and rules file; `statusview.go`); a TUI's own
build, when it differs from the engine's, is said only in the TUI's
`/status`. The bare `/provider` (or `list`) is each AI service you are
logged in to as text: the one in use and its model, its address, `key
set` or `no key` (never the key), and its models or why it lists none;
`/logout <name>` and `/provider logout <name>` forget one, and `/login
rename <old> <new>` renames one (`cmd/dun/login.go`). `/login [name]`
(and `/provider login [name]`) takes the key in a form, never as prompt
text: the engine asks a form question (`ask` with `fields`: name,
address, and the key, `secret`), which the bridge sends as an
elicitation form, the key's field marked `secret` in `_meta` (ACP's
string schema has no password format, so masking is the editor's) and
with no default. The accepted values go to the engine as the answer and
nowhere else: the `answered` event says `(answered in a form)`, the
trace has the fields' kinds only, and the reply says `key set`. The
service is asked for its models with the key before anything is saved,
through the TUI's writer (`dunconfig.ApplyProviderOp`). A decline or
cancel answers the question's one option, `cancel`. From an editor with
no elicitation, `/login` is refused by the bridge (run `dun login` in a
terminal), and a `/login` line with more than a name is refused from any
editor; neither is sent to dun, but the typed line stays in the editor's
own chat. A
command whose view the TUI draws itself
is offered to an editor only when the engine's list carries it and the
engine answers it with one control event of text. A plan event
with no message answers only the bare `/plan`: `/plan summary` ends on its
summary, not on the plan it sends while summarizing. Before 2026-12-07
these showed nothing in the editor (i_1m99h9epd9wgnp38dak8ey).

### Skills

Before 2026-12-08 an editor saw no skill, and `/skill <name>` reached the
model as plain text. The bridge now offers them from the session's
`catalog` event (the skills the engine found from the session's cwd:
`.dun/skills`, `.claude/skills`, a repo's `skills/` its AGENTS.md or
CLAUDE.md names, `~/.dun/skills`, `~/.claude/skills`, Claude Code's
installed plugins as `<plugin>:<skill>`, MCP servers), each that is on as
a command of its own; the TUI does the same since 2026-12-15:

- `/<name>` per skill, its description the skill's. A user-only skill
  (`disable-model-invocation: true`) is offered too: a person starting it
  is what it is for. A skill switched off (`/skill off`, `proto.Skill.off`)
  is not offered.
- A skill whose name one of dun's commands has keeps the command on the
  bare name; the skill is offered as `skill <name>` (Carl, 2026-12-08).
- `/skill <name> [text]` works for every skill that is on, and is the
  bridge's: the turn is the prompt's own. The rest of `/skill` is the
  engine's since 2026-12-09 (`cmd/dun/skillcmd.go`), and the editor is
  offered the engine's `/skill`, once: alone (or `list`, `info`) every
  skill as text, on or off and the scope that decided it, its source and
  the mode; `on|off|unset <name|glob> [--global|--project|--session]` and
  `mode listed|surfaced|unset [--scope]` switch them (the catalog follows,
  and with it this list); a skill that is off, or part of a name, is
  answered; `drop <name>` takes off a skill the agent wears (the catalog
  follows); `drafts|show|approve|reject …` are the skill drafts' review.
  With an older engine, whose list has no `/skill`, the bridge offers its
  own: alone it lists the skills that are on, and the drafts' words go to
  the engine.

Choosing one sends the message the TUI's `/skill <name> [text]` sends
(`harness.SkillUse`): ``Use the skill <name> (run `dunctl skill show
<name>` first): <text>``. The model loads it through bash, as any
session does: the engine is the same as the TUI's, with `dunctl` first on
bash's PATH, the session's `DUN_*` variables, and the project root the
ACP cwd (checked end to end 2026-12-08: `dunctl skill ls` and `show` find
the cwd's `.dun/skills`). The list is sent again whenever the skills
change: on disk (the engine's poll, `CheckSkills`) or switched on or off
(the engine sends the catalog after a skills switch), and when the
session puts a skill on or takes one off (`dunctl skill use|drop`): a
worn skill's command says `(worn; /skill drop <name> takes it off)` first
(`(worn)` with an older engine, which has no drop), and the change is a thought
line, `[dun] wearing the skill <name>: …` (the engine's `notification`,
kind `skill`). Code: `internal/acp/skills.go`.

### dund's commands

Some of the TUI's commands are about dund's state, not one engine's: the
sessions it runs, whether a session persists, who is live, the processes
dun runs, the peer dunds, the session's engine. The engine's list cannot
carry them (its control `slash` runs in the engine), so before 2026-12-09
an editor had none of them (i_1m9eq7fc64n9shdxsafvrg). dund now has its
own:

- dund lists them in its `hello` reply (`commands`, the engine's
  `CommandSpec`s; `proto/dundcmd.go`). Every link says hello first, so
  the bridge has the list before the session's first snapshot, and again
  at each reconnect (a new dund may list others: the editor gets the new
  list). Its own, not the session's: one list for every session.
- The bridge offers them after the engine's commands and before the
  skills'. A name the engine's list has stays the engine's; a skill of the
  same name is offered as `skill <name>`, as beside an engine command.
- A prompt naming one goes to dund as `dund_command {line}` (the line
  without its slash) in the session's envelope, not to the engine. dund
  runs it against its own state and answers that link alone with
  `dund_reply {text}`: the agent's text, fenced when its columns line up,
  as an engine command's reply, and the prompt ends `end_turn`. An error
  ack (no such session) fails the prompt with its text. A dund that says
  nothing within 3 s has the prompt ended anyway; a reply after that is
  still shown.
- A dund older than them lists none: none is offered, and `/sessions` is
  a message to the model, as any `/word` no list has.

The commands (`internal/dund/commands.go`):

- `/sessions`: the TUI's `/sessions` screen as text (the rows are
  `sesslist.LiveText`'s, the layout the screen uses): each live session,
  every workspace, with its clients, busy or idle, the editor prompts
  waiting, its last event, the workspace, when the model last answered,
  the last file edited and the last request; the asking session marked
  `•`; then how many others are stopped or saved.
- `/persist [on|off|status]`: the TUI's `/persist`, through the same
  service call (`SetPersist`). Bare: on, or the status if already on. For
  an editor it differs from the TUI in what it guards against: a TUI's
  `/exit` stops the engine at once unless the session persists, but an
  editor never leaves that way (closing it detaches), so its engine ran on
  without persist anyway, until dund's idle stop (30 minutes with nobody
  following it and nothing under way). Persist is what keeps it past
  that stop. The reply says so in words for either client.
- `/who`: the TUI's `/who` list as text (`sesslist.WhoText`; the screen
  lays out the same rows with `WhoSession`, `WhoAgent`, `WhoListener`):
  a line with this session's name and the counts, then this session
  marked `(you)`, its sub-agents under it as a tree (as its engine's last
  `agents` event said them, a working one's time counted on), every
  other live session of the caller (dund's `Peers`: the names `dun_msg`
  takes) and the `dun msg` listeners (`Listeners`).
- `/ps`: `dun ps`'s table and footer, one reading: every process dun
  runs, by session, with CPU, memory and IO over one second (the reply
  waits that second). dund reads the process table itself through the
  CLI's code (`internal/pssample`), its sessions from its own `Procs` and
  retrieval. Read-only: killing and stopping stay in `dun ps --watch`.
- `/dund [peers | connect <host:port> | pair <code> | unpair <name> |
  name <name>]`: the peer dunds (`docs/multi-host.md`), through the peer
  ops `dun dund …` and the TUI's `/dund` use (`Server.SetPeers`,
  `dundcli.PeerOps`), in their words (`dundpeer.FormatPeers`,
  `FormatConnect`). Bare and `peers` list them; `name`, `pair` and
  `unpair` say what they did or why not. `connect` answers once the other
  dund has shown its code, with the code to type there and that dund's
  key; the pairing waits on inside dund until the code is typed or
  expires, and `/dund peers` shows the link once it is up (dund's
  `dund_peer` notice says so too). No answer from the other dund within
  15 s: the reply says so, and dund goes on trying.
- `/reconnect`: restarts this session's engine on its flags and
  conversation (`Restart`, the session kept). Every client follows the
  engine's events, so each sees it stop and start and gets its history.
  The reply says whether it restarted a running engine or started one
  that had given up or stopped, and what it ended (a turn running, jobs,
  sub-agents): it does not wait for idle, as the TUI's does not.
- `/upgrade [now [--force] | off | on | --channel=release|source]`
  (`cmdupgrade.go`): bare, dund's build and this session's engine's, the
  pending upgrade and what it waits for (the TUI's `/upgrade` detail in
  words for any client), and each tool (raglit) against the
  version this dun pins, read with `dun tools --json` from dund's binary.
  `now` restarts dund into the pending upgrade (`UpgradeNow`; cut work
  resumes after); with none pending it moves this session's engine to
  dund's build when it runs another (`MoveEngine`; `--force` though
  busy), else says nothing needs a restart. The reply is queued before
  the restart is asked for, and the restart drains every connection's
  queue, so the editor reads it; the bridge then redials the new dund
  ("What an ACP session is"). `off|on` is the daily release check (the
  global config) and `--channel=release` on a source build installs the
  newest release over dund's binary and makes dund's move to it pending,
  as the TUI's (`internal/relswitch`, shared). Installing the tools stays
  a client's step: `dun tools --upgrade`, `dun doctor --fix` or the TUI's
  `/upgrade now`; the reply says so. A download or `go install` runs for
  minutes and its errors are read in a terminal, and dund restarting
  under an editor's prompt would cut its link. The TUI keeps its own
  `/upgrade`, which installs them.
- `/new`: a fresh session in this session's workspace, on its engine
  flags, made as the TUI's `/new` makes one (`create` with no `resume` and
  no `reuse_idle`: `Service.Create`), held for the asker as a fresh
  `reuse_idle` session is, so a plain `dun` starting meanwhile does not
  take it. The reply names it in `open` (below). This session runs on.
- `/resume [id]`: bare, this workspace's sessions, saved and running, as
  text (`sesslist.Collect`, the TUI picker's and `dun sessions`' listing;
  `sesslist.ResumeText`), this one marked `•`. With an id: the session
  dund has (any workspace of the caller's), or one adopted from this
  workspace's session file as `session/load` adopts it (`create` with
  `resume`); no file, no session, and the reply says so. Its `open` names
  it. The TUI keeps its own `/new` and `/resume` (its picker), which
  switch its screen.

`dund_reply`'s `open` (2026-12-09) names a session for the asking client
to open instead of its own. A client that can switch (the TUI, the web
app) opens it. **An editor is not switched.** ACP has no agent-initiated
switch: `session/new` and `session/load` are the editor's requests, and no
`session/update` asks the editor to open a session (SDK v0.20.0; the
unstable `subagent` update announces a child session the agent owns,
which `/new`'s is not). The bridge does not rebind the editor's session
id to the other dund session either: the editor would show one
conversation under another's id, and its `session/load` of the old id
would bring the old one back. So the bridge shows dund's text and then
`[dun] this editor stays on session <id>: …`, with the other session's id
and how to open it: load session `<id>` in the editor if it loads a
session by id, or `dun --resume <id>` in a terminal. The editor's next
prompt goes to its own session. `open` naming the editor's session adds
nothing.

None of these names is in the engine's list (a test pins it against
`enginecmd.OwnCommands`), so the bridge sends each to dund.

### Prompts while a turn runs

ACP does not say what an agent does with a `session/prompt` that comes
while one is running (prompt-turn spec, 2026-11-24). dun queues it, as for
any client (`mid-turn-messages.md`): the message is delivered into the
running turn's next tool result, or, if the turn ends first, it is the next
turn's input. **A prompt is answered when the turn that gave its message to
the model ends**, with that turn's stop reason:

- a prompt that started a turn (`user`, not queued): that turn's end;
- a queued prompt delivered into the running turn (`delivered` with a
  call): that turn's end, so one `done` can answer several prompts;
- a queued prompt the turn ended before (`delivered` without a call, at
  the next turn's start): the next turn's end;
- a queued prompt taken back (`withdrawn`): `cancelled`.

A prompt is matched to dun's `user` event by its text, oldest first: dun
names a message only when it takes it. The SDK cancels a prompt's context
when a newer prompt of the session arrives; the bridge ignores that
context, so the earlier prompt still waits for its turn.

**The queue is said to the client** (2026-12-17): a message the person
sends while a turn runs must render in the conversation where it was
sent, above the composer, in the order it was queued, and sending it
must move no row. Before, dun took the queue to itself: the echo of a
queued message matched its prompt and was said to no one, and delivery
was silent, so no client could draw the waiting message — the desk drew
it below the composer from its own bookkeeping. Now the bridge says the
queue with the extension notification **`_dun/queue`**
`{sessionId, id, text, state, callId?}`, one per queued message, in the
order dun queued them:

- `queued`: dun took the message into the running turn (its `user` echo
  carries `queued`); `id` is dun's id for the message, `text` its
  content;
- `delivered`: the model has it — `callId` is the tool call whose result
  took it, absent when the next turn took the message as its input;
- `withdrawn`: taken back before the model read it (control `unqueue`:
  `session/cancel`, `_session/unsteer`, another client's unqueue).

An extension notification and not a `user_message_chunk`, as
`_dun/steering` is: a client that shows its own message would show it
twice, and unknown notifications are ignored. initialize says it in
`agentCapabilities._meta["dun/queue"]`: `{"notifications": true}`. An
echo with no id (an engine older than ids) is said not at all: delivery
and withdrawal match on the id, and a row said now would never settle. A
steering message is said by `_dun/steering` alone (below), not here: one
announcement per message. Code: `turns.go` (`onEcho`, `onDelivered`,
`onWithdrawn`); test `TestQueuedPrompt_AnouncedToTheClientOnce`.

**Every prompt is answered exactly once.** A merged prompt is answered when
the turn that took it ends, not at once: its stop reason is that turn's.
When no turn will end it, dun's engine going idle does (`settle`,
`turns.go`): a `turn_state` idle with no question open, and no other
`turn_state`, turn or question for 2 s after it (`settleWait`; a turn's
`done` or `error` comes within it and gives the stop reason), answers

- each prompt whose turn started and got no `done`: an engine that stopped
  or crashed mid-turn sends none, and dund says the session idle for it;
- each queued prompt in no queue now, neither delivered nor withdrawn: the
  queue went with its engine.

They end `end_turn` (`cancelled` after a `session/cancel`). Not while a
question a restart suspended waits for the next engine, nor while a stop
condition's run holds the prompt. A question left open as text is closed by
the same idle state, and a prompt sent while dun's last `turn_state` is
idle is a message, never an answer: an answer that no question takes
started no turn, so nothing answered its prompt. Before 2026-12-08 only a
lost link ended such prompts. The editor waited on them with dun idle, and
an editor that sends its queued messages one at a time showed them held
behind the unanswered one ("Waiting for the unconfirmed message before
it"). The engine side of the same hang: an answer no question took stopped
the engine's input reader for good (`cmd/dun/inputstream.go`, `answer`),
so no later message was read.

A `$/cancel_request` for one prompt is not honoured on its own: the SDK
cancels the same context for a newer prompt, so the two cannot be told
apart. `session/cancel` is the way to end a prompt early.

### Steering (`_session/steering`)

JetBrains Air sends a message typed while a turn runs as the extension
request `_session/steering`, not as a second `session/prompt`. dun takes
it as it takes a mid-turn prompt (above): a queued user message delivered
into the turn's next tool result, or the next turn's input. The request is
answered at once with `{"status": "queued"}`; nothing waits for a turn's
end. Any other `_` method but `_session/unsteer` (below) is -32601; an unknown session -32002; params with
no text -32602. Code: `steer.go`.

**Inferred, not published:** an Air debug bundle (2026-11-24, keys
pseudonymised, values redacted) shows the params as `{sessionId, <string>,
<array of objects of two strings>}`, read as an id and content blocks
(`{type, text}`), and the response as an object of one string member whose
key is unknown. So the bridge takes the text from the first array that
reads as content blocks; else a string under `text`, `message`, `content`,
`prompt`, `steering` or `input`; else the params' one string. Params with
several strings and none of these are refused. Not yet run against Air.

**What became of it** (2026-12-10, for dun-acp's desk: Carl wanted a
message sent during a turn to float as queued until the model has it,
then land in the conversation where it was delivered). The response says
nothing of delivery, and dun sent the client nothing more: a steering
message's prompt is tracked like any (echo, `delivered`, `withdrawn`), but
nothing waited on it. Now the bridge says it with the extension
notification **`_dun/steering`** `{sessionId, id?, text, state, callId?,
stopReason?}`:

- `delivered`: the model has it: in the tool result of `callId` (dun gives
  it to the model as a user message after that round's results,
  `internal/harness/midreply.go`), or with no `callId` as the input of the
  turn that starts next (the turn ended before a tool result took it);
- `withdrawn`: taken back before the model read it (`session/cancel`,
  `_session/unsteer`, another client's unqueue);
- `done`: the turn that took it ended (`stopReason`). For one delivered
  with no `callId` this is the only end the client hears of that turn: no
  prompt started it.

dun's engine says `delivered` only of a message it queued. Two more are
the model's at once, and the bridge says `delivered` of them itself
(2026-12-17: a client showed them queued for good): one dund took while
its engine was idle (the turn the client saw running had just ended), the
input of the turn it starts (no `callId`); and one that answered the
question the turn waits on (asked as text), with that question's call as
`callId`. `delivered` may come before the request's answer.

`id` is the client's own, from the request's `_meta["dun/steeringId"]`.
An extension notification and not a `user_message_chunk` at the delivery
point: a client that shows its own steering message (Air) would show it
twice, and unknown extension notifications are ignored. initialize says it
in `agentCapabilities._meta["dun/steering"]`: `{"notifications": true,
"unsteer": true}`.

**`_session/unsteer`** `{sessionId}` takes back the session's queued
messages the model has not read, without stopping the turn: dun's control
`unqueue`, which takes back every queued message of the session, any
client's (dun has no way to take back one). Each steering message taken
back gets `withdrawn`. Answered `{"status": "sent"}` once sent.

**When dun delivers** (the engine): a steering message, like any message
typed mid-turn, goes into the session's one inbox (docs/sessions.md "The
inbox"; `Harness.SayAs`, `internal/harness/inbox.go`), beside dun's own
notices (a plan's change, a peer's `dun_msg`, dund's word), and is given to
the model after the next tool round's results (`liftQueued`, then
`deliverMidTurn` as its own user message). A tool that blocks (exec's
grace, an agent wait) returns early when a message is waiting
(`userWaiting`). dun's notices waiting with it ride that round's tool
result, as one `[dun] …` message; the person's words are their own user
message after it, never inside the envelope. If the model is writing its final text (no tool call
left), the message waits for the turn's end: `flushQueued`
(`internal/harness/turn.go`) publishes it at once as the next turn's input,
which starts right away. No settle delay is involved: settle
(`internal/harness/settle.go`) is a separate 2-minute review wake that a
person's message cancels, and the bridge's `settleWait` (2 s) only answers
prompts no turn will. Delivering sooner than a tool round boundary would
mean interrupting a streaming reply: an engine change, not made.
Code: `steer.go`, `turns.go` (`onDelivered`, `onWithdrawn`); tests
`steernotes_test.go`.

### Stop reasons

`done` is `end_turn`; `done {reason: interrupted}`, or any turn end after
a `session/cancel`, is `cancelled`. A turn that fails (`error`) answers its
prompts with a JSON-RPC error carrying dun's message. dun reports no token
limit or refusal as a turn end, so `max_tokens`, `max_turn_requests` and
`refusal` are not sent.

`done {reason: suspended}` (the engine stopped with a question open: a
kill, dund's restart, a model switch) is **not** a turn end: the prompts
stay held, with no `cancelled` or `end_turn`. A form or permission request
still open stays open. The next engine asks the same question again (same
`ask_id` and `call_id`; `docs/event-protocol.md`, "Questions across a
restart"): one still open is kept, one the bridge dropped (a cancelled
request) is raised again, and an `ask` for another id is a new question.
The reply is sent as the `answer` with that `ask_id`; the continuation
turn (no new user message) ends the prompt with its stop reason and the
usage of both turns added up. A snapshot that shows the session idle while
suspended does not end the prompt either, unless its history holds the
result of the question's call: it was answered while the bridge was away,
and nothing asks it again. Code: `turns.go` (`onDone`), `ask.go`
(`onAsk`), `session.go` (`afterGap`).

### A child is a session (6f)

A child is a session dund spawns, with its own ACP session: list and
load it as any. The `_dun/agent/*` view (view, leave, tell, the
`dun/agentView` capability, `childview.go`) is deleted. A plan entry a
spawned child works carries `_meta.dun.session`, the child's id.

### Ending one tool call (`_dun/tool/end`)

End call (Carl 2026-12-17): the client ends one running tool call, not the
turn. Advertised in initialize's
`agentCapabilities._meta["dun/toolEnd"] = {"method": "_dun/tool/end"}`; a
client shows End call only when it is there (else only Stop turn,
`session/cancel`).

    → _dun/tool/end {sessionId, toolCallId, reason?}
    ← {ended: true}   or an error: the call is not running (it ended already)

The bridge sends the engine control `tool-end` (`{"call", "reason"}`) and
waits for its answer (15 s at most). The engine cancels that call's own
context (harness `toolend.go`): a bash command's process group is killed
(and the call waits for it to go, as `/jobs kill` does), a question is
withdrawn (`answered` with `by: "ended"`, so every client closes it), an MCP
request is cancelled, a sub-agent the call started is stopped. The call's
result is `The user ended this call: <reason>` (`The user ended this call.`
with none; a bash command's output so far follows it), which the model
reads; its tool_call_update is the usual one, status `failed` with that
text. The turn goes on: the model takes the result and continues. A second
end, or one for a call that ended, is refused and changes nothing. A
call the engine does not run but its conversation holds with no result
(an orphan of an engine that restarted) is ended while no turn runs: the
result is recorded for the model's next turn, and its tool_call_update
comes the same way (docs/sessions.md "Ending one tool call"). A
sub-agent's hosted session takes no `tool-end` yet.

### Asking a call's question again (`_dun/ask/again`)

Ask again (Carl 2026-12-18): the desk shows a call that asks the person
running with no question it can answer (its form lost on the way: a desk
that dropped it, a question parked as text after a cancel, a gateway that
restarted while the engine kept waiting). Advertised in initialize's
`agentCapabilities._meta["dun/askAgain"] = {"method": "_dun/ask/again"}`.

    → _dun/ask/again {sessionId, toolCallId}
    ← {asked: true}   or an error: dun is not asking that call's question now

When the engine still waits on that call's question (the bridge keeps the
last one asked, until it is answered or its turn ends), it is raised
again as a new form or permission request with the same ask id, so its
answer is the one the engine waits for; a form still out for it is
withdrawn first. Otherwise the error says End call ends the call.

### Discussing one item (`_dun/discuss`)

One discussion per item (Carl 2026-12-18; docs/asks.md "One discussion
per item"): a proposal or a kept ask of the session's own plan is talked
over with a sub-agent of the session, one per item, keyed by its step.
Advertised in initialize's
`agentCapabilities._meta["dun/discuss"] = {"method": "_dun/discuss"}`.

    → _dun/discuss {sessionId, step, ask?, start?, say?}
    → _dun/discuss {sessionId, yours, start?, say?}   one of the person's asks (2026-12-19)
    → _dun/discuss {sessionId, review, item?, start?}   a session review (2026-12-19), from the gateway
    → _dun/discuss {sessionId, review, end: true}       the review decided: its discussion dismissed
    ← {agent, started, said?}   or an error: the engine's words

The bridge sends the engine the control `discuss` with `{step, ask,
start}` and answers with its reply (harness `Discuss`): `agent` is the
discussion's sub-agent (0: none yet, for a lookup), `started` that this
call started it. Its chat is the sub-agent's own session,
`<sessionId>.<agent>`. Refused: a step that holds no proposal or ask
waiting on the person, a sub-agent's session, no slot for a sub-agent.
With `yours` (an item of Your asks, docs/asks.md "As built
(2026-12-19)") the control is `{yours, start}` (harness `DiscussYours`),
keyed `yours:<id>`; refused also for an item not open in the session.
With `review` (a session review's id, `review:<hex>`; docs/dun-acp.md
"The session review") the control is `{review, item, start, end}`
(harness `DiscussReview`, `ReviewClosed`), keyed by the id; `item` is
the gateway's account of the review, needed to start; `end` dismisses
it with no report.

`say` (2026-12-28) is the person's first message. A discussion this call
starts runs it as its first user message, no kickoff turn, and the
answer says `said: true`. An existing discussion, a lookup, or an
engine older than `say` answers no `said`: the client sends the message
to `<sessionId>.<agent>` itself. dund keeps `say` in its heard record.

### Calls left running (2026-12-18)

A call whose end never comes would stay running in the editor for good:
its engine stopped (a restart, a kill, an upgrade) and the next one did not
ask it again, or the bridge is new (a woken process) and the history it
loads holds a call with no result. Carl's desk showed an ask_user running
with no question open. The bridge keeps the calls it told started and not
ended (and a snapshot's tool_calls with no tool_result); when the turn is
over (a `done` that is not `suspended`, the engine idle with no question
open, a Stop with no turn to end) each is sent as a `tool_call_update`,
status `failed`, text "Not running: its turn ended before the call
returned …", `_meta.dun.ended: "turn"` (internal/acp `orphans.go`). A
question a restart suspended is not: the next engine asks it again in the
same call, and its `tool_call` starts it again. The engine's conversation
still holds the call with no result: its next turn heals it (and tells
its end), and End call ends it before then. The gateway lets this update
through a woken session's load, whose replay it otherwise drops.

### session/cancel

Prompts dun has not taken yet are answered `cancelled` at once. Queued ones
are taken back (control `unqueue`; it takes back every queued message of
the session, another client's too) and the turn is interrupted; its `done`
answers the rest `cancelled`. A cancel never hangs: the rest are answered
`cancelled` at once when the engine replies that no turn runs ("nothing to
interrupt": an idle engine, or a turn whose end the bridge missed) or the
interrupt cannot be sent, and 3 s after the interrupt when no `done` came
(`cancelWait`). A question suspended by a restart is cancelled the same
way. A cancel with no prompt of the editor's in a
turn sends nothing: another client's turn is not stopped. The person's
Stop says otherwise: a cancel with `_meta["dun/stopTurn"]: true`
(advertised as `agentCapabilities._meta["dun/stopTurn"]`; the desk sends
it) interrupts the engine's turn whoever started it, a turn begun before
the client opened the session, a continuation or a replay included. The
gateway wakes a session whose agent process sleeps for such a cancel (a
plain one it drops: nothing of that process runs), since dund's engine
runs on without it (Carl 2026-12-17: a `dunctl ask` ran on under the
desk's Stop). A bash command the interrupt cuts stays a background job,
as for any interrupt (its note says `/jobs kill N`); End call
(`_dun/tool/end`) kills one, and Stop all (below) every one. Race left open:
a prompt sent but not yet echoed when the cancel comes is answered
`cancelled`, but dun may still take it and run a turn for it.

### Stop all (`_dun/session/stop_all`)

Stop's second layer (Carl 2026-12-17; docs/dun-acp.md "Stop all"):

    → _dun/session/stop_all {sessionId, agent?}
    ← {turn, agents: [...], jobs: [...], calls: [...], failed?: [...]}

Advertised as `agentCapabilities._meta["dun/stopAll"]` (`{method}`). The
bridge stops the turn as the person's Stop does (above), then sends the
engine the `stop-all` control and answers with its result
(`internal/acp/stopall.go`): the turn, the commands killed (one line
each, as `/jobs kill` says it), the tools of the calls ended, and what
did not end (`failed`: a job that has not exited after the kill's
wait). `agents` is always empty since 6f (no child runs in the engine);
`agent: N` is refused. One at a time per session: a second while one
runs is refused.

## Questions

What waits on the person goes by urgency (Carl 2026-12-07,
i_1m92ax8046wc7yxanm0hjs): a **permission** first, then a **question**,
then **waiting on you**.

- A permission: dun's one is the file-access allow question (its options
  are `fileperm.AllowOptions`; `fileperm.IsAllow`): an ask carries no
  kind, so its options tell it. An editor with forms gets it as a form
  (Carl 2026-12-10, below); one without, as the editor's own approval UI,
  `session/request_permission`. From 2026-12-07 to 2026-12-10 every editor
  got the request, then a reason form after a no, then a scope field on
  the form after a yes.
- A question (`ask_user`, `dunctl ask`, the expand question) is a form
  when the editor takes forms, else a request or text, as below. The
  engine holds it open, so the turn does not end before it: its text, when
  it is text, is the turn's last.
- Waiting on you (a plan node blocked on the person, no question held
  open) is the plan entry and the note at the turn's end (`plan`, in
  "Updates"), at priority `medium`.

dun's `ask` (an `ask_user` call, a session's `dunctl ask` bash call,
or a file tool's question about a path outside the workspace,
`harness/fileaccess.go`). A `dunctl ask` question is on its bash call
(`call_id`), so the request or form names that tool call; its
`--recommend` is the form's default, `--multi` the multiple-choice form:

- **Options, one answer**: `session/request_permission`, one option per
  answer (id = its index), on the tool call that asked. Kinds are read from
  the words: "no" is `reject_once`; "yes, project" and "yes, global"
  (before 2026-12-09 "yes, for this project", "yes, everywhere") are
  `allow_always`; anything else `allow_once` (for an
  `ask_user` choice the kind is only the button's look). The chosen option
  is sent as the `answer`. The file-access allow question, asked so only
  of an editor without forms (or one that failed the form), is the
  exception (Carl 2026-12-09; `permOptions`, `ask.go`): three options, one
  per kind, since an editor may collapse options by kind (IntelliJ sent
  "yes, project" for a click on "yes, global", both `allow_always`), in
  this order, the primary action on the right (Carl 2026-12-10): "Deny"
  (`reject_once`, id 3, sends "no"), "Allow always (every project)"
  (`allow_always`, id 2, sends "yes, global"), "Allow for now (this
  session)" (`allow_once`, id 0, sends "yes, session"). Each label reads
  action, duration, scope. Without forms there is no project scope and no
  reason from ACP, and allow always is global, as its name says. `cancelled` sends nothing: the editor cancels
  the turn with `session/cancel`, and the interrupt ends the question. A
  question answered by another client withdraws the request. The
  file-access question has two stages (`internal/fileperm`): after an
  allow comes a second request on the same tool call, "Expand access?",
  with an `allow_once` button per path (just this file, parent directory,
  git root). Another directory is typed text: a request has no field for
  it, so on this path it is not offered; a form (below) has `other`.
  Kinds are `fileperm.OptionKind`.
- **Multiple choice, no options, or a request the editor failed**: the
  question and its options as the agent's text; the next prompt is sent as
  the `answer`, not as a message, and is answered with the turn it
  continues.

An editor that advertises `clientCapabilities.elicitation.form` gets every
question as an `elicitation/create` form instead (`elicit.go`), scoped to
the session and the tool call that asked. The form's message is the
question; its fields:

- `answer`: the options as a string `enum` (one answer) or an `array` of
  the enum (multiple choice), the recommended option(s) as its `default`;
  with no options, a required text field.
- `other`: a text field for the person's own words, when the question has
  options and takes other answers (an `ask_user`, and the file-access
  expand question, where it is another directory). Its `_meta` is `{"_askUserQuestionCustomAnswer": true,
  "jetbrains": {"air": {"customAnswer": true}}}`, the keys JetBrains Air's
  own agent puts on its custom-answer field (seen in an Air debug bundle,
  2026-11-24; the spec names no such field). With it neither field is
  required; without it `answer` is.
- The file-access allow question is its own form (Carl 2026-12-10,
  approved as a mockup; `allowRequest`): `answer`, a required select of
  "yes, this session", "yes, this project", "yes, everywhere (every
  project)", "no", this session its default, each sent back as its option
  ("yes, session", …); and `other`, the custom-answer field (the `_meta`
  above), for typed words: "no, that's my tax folder", "yes project, for
  the notes", sent as typed for `fileperm.ParseAllow` (the scope after a
  yes, the rest the note for the model; neither a yes nor a no asks once
  more). Typed words win over the pick. A separate `reason` field, the
  first try, was shown by IntelliJ as a step of its own ("2/2", after a
  yes too): it shows each plain field as a step, and only the
  custom-answer field inline. `decline` or `cancel` is a no. The question after
  a yes (the expand or the write question, `fileperm.IsFollowup`) has no
  scope field: the allow form picked it. Its default is the narrowest
  choice, and `decline` or `cancel` opens that choice: the person said
  yes to it. Two screens: yes or no and how long, then how much.

`accept` sends the answer: `other` when filled, else the pick; for
multiple choice the checked options and `other`, joined ", " as the TUI
joins them. A value in `answer` that is none of its options is typed
words (an editor may put a custom answer there, not in `other`; Carl
2026-12-09) and is the answer when the question takes words; `other`
still wins over it. With `DUN_ACP_TRACE=1` the trace has a line per
accepted form naming each key of its content and whether the value was an
option, custom words, empty or another type, never the words. `decline` is the skip for a question that has one (every
`dunctl ask`, "The choice list" below); for any other it sends the
question's "no" option when it has one. `cancel`, `decline` with no "no", or an
`accept` with no usable value leaves the question open as text, the next
prompt its answer (the TUI's esc parks a question the same way). A
question answered elsewhere cancels the request (the SDK sends
`$/cancel_request`; the spec has no withdraw) and a late reply is not
read. An editor that fails `elicitation/create` is asked as above.

### The choice list (`_meta.dun`)

Every question the model asks (`dunctl ask`) is one vertical choice list
on the desk (Carl 2026-12-12; docs/decisions.md "One choice list"): one
click answers; each option may have a muted detail line; one option is
recommended and starts highlighted; "Something else…" (free text) is
second to last, "Skip" last. A multiple-choice question, or a form with
fields (`/login`'s), keeps a Send button. dun sends what the list needs in
the form's `_meta.dun` (`askMeta`, `elicit.go`); an editor that ignores
`_meta` gets the same schema as before (the `answer` enum, the `other`
field) and the details in the `answer` field's `description`
(`"SQLite: one file · Postgres: a server"`).

| Key | Type | Meaning |
| --- | --- | --- |
| `question` | string | the question's own words |
| `agent` | string | who asks: always `"dun"` |
| `options` | array of `{value, detail?, recommended?}` | the rows, in order: `value` is the option as sent back (the `answer` enum's string), `detail` its tradeoff in one line (absent: none), `recommended: true` on the one recommended |
| `recommended` | array of string | the recommended option; at most one for a model's question (kept a list for older readers) |
| `freeText` | boolean | offer "Something else…": typed words go in the `other` field. `false` for a closed set (`dunctl ask --closed`); absent with no options |
| `skip` | boolean | offer "Skip": answer with `decline` |
| `multi` | boolean | several may be picked: an `array` field and a Send button |
| `index` | integer | the question's number since the person's last prompt, from 1 (`seq` is its older name, same value) |
| `deadline` | string | RFC 3339: when the question closes unanswered (`--timeout`) |
| `timeoutSeconds` | integer | seconds left when the form was sent, for a countdown that does not trust the clocks ("decides itself in 4:59") |
| `onTimeout` | string | what happens then, in words |

There is no `total`: the model asks one question per call and the next
after this one's answer, so dun does not know how many follow.

What comes back:

- **A pick**: `accept` with `answer` the option's `value`. The model reads
  it as written.
- **Something else…**: `accept` with `other` (the typed words). The model
  reads `the person's own words (none of your options): …`.
- **Skip**: `decline`. dun sends the engine `answer {ask_id, skip: true}`
  (`proto.Answer.Skip`) and the model reads `the person skipped: decide
  yourself and say what you decided`. A timeout reads the same after `no
  answer in 5m: `. `cancel` still leaves the question open as text.
- An editor without forms gets "Skip" as the `session/request_permission`
  request's last option (id `skip`, kind `reject_once`, or
  `reject_always` beside a "no" so an editor that merges options by kind
  keeps both). Text has no skip: the next prompt is the answer.

The question's skip is `proto.Ask.skip`; only the model's questions have
it. The file-access question and `/login`'s form do not: their `decline`
keeps its meaning (a "no", or the question left open).

**The reason after a no** (2026-12-08 to 2026-12-10). While the
file-access allow question was a request even with forms, a no there was
followed by a reason form (`denyReason`). The allow form's `reason` field
replaced it: one screen, and the reason goes with a yes too.

## Config options

session/new and session/load answer with `configOptions` (ACP session
config options), all `select`, in this order:

| id | category | values | current | set sends |
|---|---|---|---|---|
| `model` | `model` | every saved provider's models (control `models`, as the web app's picker): one group per provider when there are several, a provider whose list failed left out; value `<provider>/<model id>` | the `settings` event's model and URL, listed even when its provider's list did not come | dund `switch_model {url, model}`: the engine restarts on the same conversation with its other flags (the web app's switchModel; the TUI's /model without saving a default) |
| `effort` ("Thinking") | `thought_level` | the `effort` command's choices in the `commands` event: `default` (nothing sent) and the effort scale's named points, value the point and name the word with it (`1.0` "lowest (1.0)", thinking off, `1.1` low-low, `1.5` low, `1.9` low-high, `2.1` medium-low, `2.5` medium, `2.9` medium-high, `3.1` high-low, `3.5` high, `3.9` highest); each description says its tier and the level it sends on the session's model | that command's state (a value set elsewhere, `2.7`, is listed too) | control `effort <value>`: dun's /effort, which is saved for every session (docs/sessions.md "The main session's effort") |
| `mode` ("Run until") | `mode` | `off`, `goal`, `plan`, `goal+plan` | the `until` event's conditions | control `until <line>` (dun's /until), with the turn cap's condition kept; `goal` waits for its text (below) |
| `turn_cap` | `_turn_cap` (custom) | `off`, `5`, `10`, `20`, `50`, and a cap set elsewhere (the TUI's `/until turns 15`) | the `until` event's `turns` condition | control `until <line>`, with the mode's conditions kept |
| `sandbox` ("Sandbox"; `profile` before 2026-12-17, still taken) | `_sandbox` (custom) | `none` and agentkit's sandboxes, weakest first (`open`, `loose`, `balanced`, `secure`, `paranoid`), and a `name@revision` the session runs at from another revision; offered once the engine's settings came | the `settings` event's `box` (its stamp in the option's `_meta.dun.box`) | dund `switch_sandbox {sandbox}`: the engine restarts at it, the same conversation (dun-acp.md "Sandboxes": the gateway asks the person first for a loosening) |

session/new does not wait for the model list, the settings and the
commands (it waited up to 5 s until 2026-12-11; "Startup phases" below);
an option whose events come later arrives as a
`config_option_update`. Until the engine's settings come, session/new's
model option is the model dun's config and environment name for the main
role (the engine resolves the same with no `--model`), on its saved
provider: an editor that re-applies a saved model does so only when the
response has a model option (JetBrains: "the agent has no such control"
otherwise). A model value the option does not list yet waits, up to 15 s,
for the engine's model list (control `models`): a pick can come before it,
from the menu a desk had before a reopened session's list reached it (the
gateway sends a reopened session's options to its desks, dun-acp.md "Session
settings and usage"; a cold engine answers `models` late). session/load
answers with the options as they are then (a cold engine: the provisional
model option) and the rest follows as `config_option_update`, as after
session/new. Then it is checked against the list. A value `<saved provider>/<model id>`
on a saved provider whose list failed or did not come in time is taken as
it is, on session/new and session/load alike, and the engine's switch says
whether the model is served. `session/set_config_option` waits for the engine to
report the new value (15 s; a model switch 2 min) and answers with the full
list. A change from any client (the TUI's /model or /effort) is a
`config_option_update` with the full list; the change a set answers is not
sent again.

Refused: a value not in the option's list, an unknown option id, or a
boolean value (`-32602`; a model the list does not offer says so and names
the first ten values in it: "model a/nope is not in this session's model
list, which now has a/m1, b/x"; a menu that follows the session cannot pick
one, so it is a hand-sent value or a pick sent before a new list reached
the desk); a model switch while the model generates for a prompt of the editor's
(`-32600`: the restart would end the turn with no `done`; a switch is
allowed while every prompt waits on an open question, because the
restart suspends the question and the new engine asks it again, see "Stop
reasons"; a queued message or a command also waits, so it is refused); a switch
dund refuses or a value the engine does not report in time (`-32603`).

### Stop conditions (mode, turn_cap)

dun's `/until` (`decisions.md`, "Stop conditions") is a set of conditions;
a select holds one value, so two options. `mode` is what the run waits
for, `turn_cap` the most turns it takes:

- mode `off`, turn_cap `off`: one turn per prompt (`/until off`).
- mode `off`, turn_cap N: run N turns (`/until turns N`).
- mode `goal`, `plan` or `goal+plan`: until the goal is met or the plan is
  drained (no node ready or under way), whichever comes first; at most the
  turn cap's turns, 20 with the cap off.
- **A goal's text is a prompt's.** Chosen while a prompt of the editor's
  runs, the goal is that prompt's text and is set at once. Otherwise the
  set sends nothing, the option shows `goal` (pending), and the next
  prompt sends `/until goal "<its text>" …` before itself, so the turn it
  starts is the run's first. A `--check` command is not offered here; set
  it with the `/until` command (a prompt that starts with `/until`).
- The conditions stay for later prompts until changed, or until the
  engine clears them (`/clear`, or a run that settles with the session's
  plan done: decisions.md, "/until conditions clear"); the options then
  read `off` from the `until` event. A goal stays the
  first prompt's text: to give a new goal, choose `off`, then `goal` again.
- **A prompt is answered when its run stops**, not when its first turn
  ends: a `done` while the `until` event says `running` is held, and the
  `until` event that stops the run answers it (`end_turn`, or `cancelled`
  after session/cancel). An error answers it at once, as before.
- Progress is agent text: `until: step N of M` as each step of the run
  starts, and `until: stopped · <why>` when it stops.
- session/cancel during a run interrupts the turn running, or, between
  turns (the goal being judged), stops the run.
- **A question pauses the run** (the engine's `ask_user` or file-access
  question, sent as session/request_permission): the `until` event says
  `paused` and still `running`, so the held prompt stays held. The answer
  resumes the run; session/cancel while paused cancels the request and
  stops the run (the prompt is answered `cancelled`). An engine that
  stopped with the question open comes back paused and owes no turn: the
  prompt stays held until the next prompt (the answer) runs, or
  session/cancel stops the run.

The stop conditions are the `mode` config option, not a session mode
(below). Plan mode (`/plan mode on|off`) gates file changes until
approval; it is not a run type and is not shown.

## Modes

A task-driver session (docs/sessions.md "Profiles") has four ACP session
modes: `research`, `thesis` (shaping the plan), `grilling` (testing it) and
`execute` (docs/modes-plan.md "Modes"). A vanilla session lists none:
session/new and session/load carry no `modes`.

- **Listed** in session/new's and session/load's response
  (`modes.availableModes`, each with a description, and `currentModeId`).
  The engine owns the mode: its `settings` event says the session's
  `profile` and `mode`. A new session's response can come before the
  engine's first settings (dun starts instantly), so the bridge guesses
  the profile until then: `_meta.dun.profile`, else config.json's
  `profile`, else vanilla (`internal/acp/modes.go` `guessProfile`; the
  engine also reads `DUN_PROFILE` from dund's environment, which the bridge
  does not see). A loaded session's comes from its meta and its settings.
- **`session/set_mode`** sends the control `mode` with the mode's id and
  answers once the engine's settings say it (up to 15s); no
  `current_mode_update` repeats the answer (the gateway tells the other
  desks, acpgw forms.go). A mode the profile lacks is -32602; nothing is
  sent.
- **The model's switch** is `dunctl mode <name>` (bare: the mode now and
  the others): the engine reports it in its settings, and the bridge sends
  `current_mode_update`.
- **Kept** beside the session (`<session>.mode`): a resumed engine has the
  mode it had. A new session starts in `research`.
- **A hint.** The mode changes no tool, prompt or gate: the system prompt
  does not change with it (the prompt cache), and nothing the bridge or the
  desk shows depends on it; an ask, a blocker or running work is always
  visible. The desk shows the current mode's name on the composer's bar
  with a picker behind it, for any ACP agent that lists modes.

## Startup phases

session/new answers once dund has the session's id: the engine names its
session before its worktree, servers, provider probes and tools, and the
bridge does not wait for its settings (above). The start goes on after
the answer, and each of its phases reaches the editor as it runs: a
`session_info_update` (ACP's update of a session's metadata) whose
`_meta["dun/phases"]` is

```json
{"scope": "startup", "running": "tools", "elapsedMs": 140,
 "done": false, "summary": "…", "bridge": {…}, "engine": {…}}
```

`scope` is `startup` (the engine's start, from its process start to
ready) or `turn` (a turn's work from the message to its first model
request: setup, docs and memory recall, the prompt's build). `running` is
the phase in progress; the last update of a scope has `done` and
`summary` ("0.32s (tools 0.04, …; background: housekeeping 0.02)").
`engine` and `bridge` are timings (`total_ms`, `phases[]` of `name`,
`start_ms`, `ms`, `bg` for a phase beside the path); `bridge`, on
startup's, is the bridge's own part of session/new: reaching (or
starting) dund, its hello, the create (the engine's process start to its
session's id), the subscribe and the first snapshot. Updates that come
before session/new's response are held and the latest is sent with the
first prompt (an editor drops updates for a session it does not know
yet), unless one of its scope was sent live since: that one is newer,
and the held one is dropped (sent after the done, it froze the desk on
"Starting dun: setup… 0.3s", 2026-12-11). An editor that does not know
the key ignores it. The desk shows "Starting dun: <running>… <elapsed>"
and keeps the summaries in the session's settings ("Startup", "Last
turn, before the model"); it does not show a start once the session has
had a turn (the agent said something, or a prompt ended), nor one that
has had no update for 60 s (desk/src/session.ts startupLive).

`dun acp --timings` (or `DUN_TIMINGS=1` in its environment) prints the
bridge's phases and each scope's summary to stderr, the editor's agent
log; the bridge logs the session/new summary at info always
(`acp: session open … timing=…`). The engine logs `dun: startup …` and
`dun: turn N: first model request after …` in its log
(`$DUN_HOME/dund/engines/<pid>.log`) and keeps every ledger beside the
session (`<id>.timings.jsonl`); `dun doctor` shows the newest session's.
Why: `decisions.md`, "Startup: instant, and every phase timed".

## Config edits

dund restarts idle engines when a config file they read at start changes
(sessions-and-dund.md "Config edits"). Its `config_reload` event reaches
the editor as a `session_info_update` whose `_meta["dun/config"]` is
`{"waiting": true}` (marked, restarts when idle), `{"restarted": true}`
(restarted on the change; live only, never from a snapshot), `{"error":
"… does not parse: …; sessions keep their config"}`, or `{}` (nothing to
say). One that comes before session/new's response is held for the first
prompt, as the phases are. An editor that does not know the key ignores
it; the desk shows waiting and the error as a quiet line and a restart as
a line in the conversation.

## Background jobs

The session's background jobs (the `jobs` tool's, and each sub-agent's)
reach the editor as a `session_info_update` whose `_meta.dun.jobs` is the
whole list:

```json
{"dun": {"jobs": [
  {"id": 3, "cmd": "go test ./internal/acp/... -count=1", "state": "running",
   "started": "2026-12-15T18:02:11Z", "owner": "main"},
  {"id": 1, "cmd": "npm run build", "state": "failed", "started": "2026-12-15T17:58:40Z",
   "ended": "2026-12-15T18:00:02Z", "exit": 2, "owner": "child 2", "step": "3.1"}
]}}
```

- **What is in it:** the jobs that run and those that ended in the last 10
  minutes; the session's own first (`owner` `main`), then each child's
  (`child N`, with `step`, the plan step it works, when it works one).
  `id` is the job's number within its owner (`/jobs kill 3` is main's).
- **`state`:** `running`, `done` (exit 0), `failed` (a non-zero exit, or
  the command did not run), `stopped` (killed: `/jobs kill`, a `/clear`
  that stopped it, a child's stop). `exit` only with `done` and a failed
  exit; `ended` once it is not running. Times are RFC 3339, UTC.
- **`cmd`:** the command line as one line (runs of white space are one
  space), clipped at 200 characters with `…`. It is what the model wrote:
  no environment, nothing the shell expands.
- **When:** when the list changes, from the engine's `jobs` and
  `agent_jobs` events (a job started, ended or was stopped); never on a
  timer, so an ended job leaves the list at the next change after its 10
  minutes. The same list is not sent twice; an empty list is sent only
  after one with jobs (no key: no change; `[]`: no jobs). When the engine
  stops (dund's `engine` `stopped`, `restarting`, `gave_up`; not
  `start_failed`: no engine ran) the list is
  empty. A list from before session/new's response is sent with the first
  prompt, as the phases are. A reconnect's snapshot is the list then.
- Other keys of `_meta.dun` on other updates are not part of it: a client
  reads `jobs` when it is there and keeps its list otherwise. An editor
  that does not know the key ignores it. Code: `internal/acp/jobs.go`.
- **A job's output and Kill** (the desk's Background section): `_dun/job/output
  {sessionId, jobId, owner?}` → `{text, bytes, truncated, state, cmd}`,
  the end of the job's log (64 KB at most, from a line's start when cut),
  read by the bridge from the path the engine named; `owner` is the row's
  (`main`, the default, or `child N`). `_dun/job/kill {sessionId, jobId}`
  → `{killed: true, message}`: the engine's `/jobs kill <n>` (the job's
  process group: SIGTERM, SIGKILL after the grace), its words the
  message; refused without asking the engine for a job that is unknown,
  not running, or a child's (ended in the child). Offered in initialize's
  `agentCapabilities._meta["dun/jobOutput"]` and `["dun/jobKill"]`
  (`{"method": …}`). Code: `internal/acp/jobctl.go`.

## What the editor offers (`/acp`)

At each session/new and session/load the bridge sends the engine the
editor's offer (control `editor`, `offer <json>`, proto.EditorOffer): the
clientInfo, `fs.readTextFile`, `fs.writeTextFile`, `terminal`, the other
capabilities by name, the session's cwd and each `mcpServers` entry. It
sends it again after each later snapshot and at each engine start: a new
engine has none. The engine keeps it in memory; the servers' env and header
values are never shown, logged or saved, only their names. The control
command `editor` gets no reply event, so it cannot answer an editor's
slash prompt.

`/acp` (in the editor, and in the TUI on a session an editor opened) lists
the offer and, beside each item, what dun does with it.

### The editor's MCP servers

By default each server the editor offers is connected as a dun server of
this session: a session-scope definition (docs/mcpx.md "Scopes") laid over
the files' ones, with the description "the editor's MCP server <name>
(<client>)", so it is in `/mcp` and reached through mcpx (`dunctl mcp
<id> ...`) like any server, one prompt line. Its instance is
`session`: dund does not share it with other sessions. The definition,
with the editor's env and header values, is held in the engine's memory
only; the bridge sends it again to a new engine.

- Id: the editor's name in lower case, other characters as `-`; a name
  that is a built-in's or an extension's gets `editor-` before it.
  `/mcp map <name> as <id>` picks another. At session scope the editor's
  definition wins over a global or project server of the same id; a
  `/mcp add --session` of that id is yours and stays.
- Transports: stdio (dun runs the command, args and env on the dun host:
  an IDE path that is only on the IDE's machine fails, and the failure is
  in `/mcp` and `/acp`) and http (Streamable HTTP, the headers sent as
  given). sse and acp servers are shown, not connected. At `initialize`,
  `agentCapabilities.mcpCapabilities` carries `http: true` — the agent
  connects Streamable HTTP servers the editor offers — and no sse, since
  sse servers are never connected.
- Choices, kept per scope in `acp.json` (session: `<session>.acp.json`
  beside the session file; project: `$DUN_HOME/projects/<id>/acp.json`;
  global: `$DUN_HOME/acp.json`), the nearest scope that names a server
  deciding, then the nearest `auto`:

| command | does |
|---|---|
| `/mcp map` | the same as `/acp` |
| `/mcp map <name> [as <id>] [--session\|--project\|--global]` | connect it (bare scope: this session) |
| `/mcp unmap <name> [--scope]` | do not connect it |
| `/mcp map <name> unset [--scope]` | clear that scope's choice |
| `/mcp map auto on\|off\|unset [--scope]` | connect the servers no scope names (default on); `off --global` is the opt-out |

`<name>` is the editor's name, or the id it is made into (a name with a
space cannot be typed as one argument). `auto` names the switch: an editor
server named `auto` follows the switch and has no choice of its own.
`/acp` prints the command that changes each server.

### read and write through the editor (`/mcp map fs`)

`/mcp map fs read|write|both|unset [--scope]` and `/mcp unmap fs [--scope]`
(`fs` in the same `acp.json`, nearest scope wins) route dun's read and
write tools through the editor's `fs/read_text_file` and
`fs/write_text_file`, for the capabilities the editor offered and only for
paths in the session's cwd. **Off by default**: a read through the editor
shows a buffer's unsaved text, which bash, the tests and write's
`{old, new}` (on the disk) do not see; a write the editor takes replaces
a buffer the person has not saved. Not checked against a real editor.

The disk stays the truth:

- read runs as before (file access grants, the overwrite guard's record).
  When the editor's text differs from the disk's, the result is the
  editor's text, numbered as a read is, with a note that it is not saved.
  A read with grep, `at`, an outline or a node reads the disk.
- write (whole, `{old, new}`, a section) runs as before: dun's checks, the
  disk, then the post-edit diagnostics. Then the editor is sent the new
  whole text, so the IDE has it in its buffer and history.
- The engine asks the bridge with the event `editor_fs` (proto.EditorFs);
  the bridge answers with control `editor`, `fs <json>`. No answer in 10s,
  or an error: the disk's result stands, with a note in the tool result. A
  request older than 30s (replayed after a dropped link) is not run.
  A file over 1 MiB stays on the disk only: its text would ride one event
  line.

`terminal/*` is not mapped: bash's background-job hand-off, output caps
and process-group kill need dun's own process; `/acp` says so.

### The editor's session system prompt

At `initialize`, `agentCapabilities.sessionCapabilities.systemPrompt` is
advertised: a `session/new` or `session/load` may carry a `systemPrompt`
(`{mode, content}`) beside the prompt, cwd and mcpServers. Only
`mode: "append"` is accepted — the text is appended to the session's
rules, not a replacement of dun's; any other mode is `-32602`. `content`
is a list of content blocks; the text blocks are joined into the rules
text (other kinds are refused). A `session/load` on a known dund id (dun's
resume) takes the same parameter: a load that carries a `systemPrompt`
replaces the text the session held; a load without one keeps it (there is
no way to clear it from ACP but to load with other text).

The text is held as session-scope rules — the same layer `/rules` writes
(harness `SetRuleText`, `.context-files.json` sidecar): the bridge sends
the engine the control command `rules-text` (`action` carrying the text)
once the session is established, and answers `session/new` or `load` only
after the engine's answer (bounded, 10s), so the editor's first prompt
runs with the text. The answer is the bridge's own, never a slash
command's reply. The harness renders it into the system prompt
of every request ("Session rules (session instructions)", docs/rules.md),
surviving compaction, resume and engine restarts. It is never a prefix on
the first prompt: without it the rules layers dun ships (host, project,
session scope) render exactly as they do without an editor.

## Not supported

- The editor's sse and acp MCP servers: shown by `/acp`, not connected.
- Client `terminal/*`: dun runs commands itself. Client `fs/*` only by
  `/mcp map fs` (above); off, the editor sees the files change on disk.
- Boolean config options, the unstable model selection
  (`models`, `session/set_model`: not in SDK v0.20.0), `session/list`,
  `session/resume`, `session/delete`.
- Sign-in: there is none. initialize advertises one `agent` auth method
  (id `dun`) because editors such as JetBrains Air wait for one and the ACP
  registry requires one. `authenticate` with `dun` succeeds with no check;
  any other id is -32602. Sessions do not need it. Providers are set in dun
  (`/login` in the TUI); the bridge is the user's own process and dund
  checks the socket's peer. `agentCapabilities.auth` is the SDK's zero
  value (`{}`), not set by dun.
- Audio in prompts.
- An image in a tool result as an `image` content block: the
  `tool_call_update` carries the result's text with a label where the image
  was (`[image/png, 412 KiB]`, `event-protocol.md`). `proto.ToolResult`
  carries no media, so the bridge has no image to send.

## Verified

- Unit: `internal/acp` tests drive the bridge with the SDK's client side
  and a fake dund (initialize, new, prompt with a diff, cancel, queued
  prompts, load replay, permission, text question, slash command, config
  options: listed, set, refused, changed elsewhere; stop conditions: mode,
  turn_cap, a goal from the next prompt, a prompt held to its run's stop;
  for an editor that advertises them: plan_update, elicitation forms
  (select, multiple choice, text, custom answer, decline, cancel,
  withdrawn, fallback); `_session/steering`). Forms, plan_update and
  steering are not yet run in any editor. dund's build (`upgrade_test.go`):
  hello on each link, a dund of another protocol or from before hello
  refused at session/new and after a restart (and the prompt after dund
  came back goes through), the build note, `--exit-on-upgrade` exiting
  when idle and waiting for a running prompt; the hello against a real
  dund server, its reply decoded strictly.
- Live (2026-11-24, against a running dund): initialize, session/new, a
  prompt streamed to `end_turn`, session/load of that session replaying it.
  Not yet live: cancel, queued prompts, permission requests, any editor.
- Live (2026-11-24, a private dund and `ux llm`): `/until turns 3`, then a
  prompt: three turns ran, the progress notes and the stop reason came as
  agent text, and the prompt was answered once, `end_turn`, at the stop.

## Conformance kit (manual)

[acp-tck](https://github.com/agentclientprotocol/acp-tck) (v0.5.0, commit
7c71c4d, 2026-11-24) launches the agent as a stdio subprocess, one process
per test. It needs network to fetch its Python 3.14 and dependencies (uv),
so there is no make target. Run it with a private dund and a stub LLM, never
the real dund: build `go build -o $D/dun ./cmd/dun` and `go build -o $D/ux
./tools/ux`; start `$D/ux llm --port-file $D/llm.addr`; make a wrapper that
`exec env HOME=$D/home DUN_HOME=$D/home/.dun DUN_URL=http://<addr>/v1
DUN_MODEL=<a model the stub lists> DUN_LLM_KEY=x $D/dun acp`; then, in a
clone of the kit:

    uv run acp-tck --agent-cwd $D/wd --timeout 60 --test-timeout 180 -- $D/agent.sh

Stop the private dund (kill the PID in `$D/home/.dun/dund.pid`; dund has no stop command)
and the stub afterwards. Result 2026-11-24 (after plan_update, forms and
steering): 75 passed, 1 failed, 74 skipped; 0 mandatory failures.
ACP-PLAN-002 (plan_update when the client advertises `plan`) now passes.
One advisory failure remains, out of scope: ACP-SESSION-004 (the editor's
MCP servers are not started). Many capability tests skip: modes, config
options, list, resume, delete, images, subagents.
