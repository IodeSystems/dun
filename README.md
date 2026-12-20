# dun

[![CI on dev](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2FIodeSystems%2Fdun%2Fbadges%2Fci-dev.json)](https://github.com/IodeSystems/dun/actions/workflows/ci.yml?query=branch%3Adev)
[![CI on main](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2FIodeSystems%2Fdun%2Fbadges%2Fci-main.json)](https://github.com/IodeSystems/dun/actions/workflows/ci.yml?query=branch%3Amain)
[![Latest release](https://img.shields.io/github/v/release/IodeSystems/dun?label=release)](https://github.com/IodeSystems/dun/releases/latest)
[![Beta](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fgithub.com%2FIodeSystems%2Fdun%2Freleases%2Fdownload%2Fbeta-channel%2Fdun-manifest.json&query=%24.version&label=beta&color=orange)](https://github.com/IodeSystems/dun/releases/tag/beta-channel)
[![Unstable](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fgithub.com%2FIodeSystems%2Fdun%2Freleases%2Fdownload%2Funstable%2Fdun-unstable-manifest.json&query=%24.version&label=unstable&color=red)](https://github.com/IodeSystems/dun/releases/tag/unstable)

A coding agent that gets things *dun* — a Claude-Code-in-Go that composes iode's
own tools into one agent working inside an isolated workspace:

- **[agentkit](https://github.com/iodesystems/agentkit)** — the engine (tool
  loop, context shaping, proactive RAG, token accounting).
- **poly-lsp-mcp** — semantic code: navigate, read, edit/rename/refactor with
  live diagnostics (gopls/tsserver/pylsp + tree-sitter).
- **[raglit](https://github.com/iodesystems/raglit)** — search your docs/code +
  proactive suggestions.

Git'rdun! dun is for long jobs: it plans,
delegates, manages its own context and keeps going until the work is done.
It works with any OpenAI-compatible model, hosted or local, and is tuned for
cheap models and modest hardware: reliability, not peak capability. Evidence
and its limits (Terminal-Bench 2.1): https://dun.iodesystems.com/

## Build from source

You need `make` and `git`; `make doctor` checks the rest (Go, and node and
pnpm for dun-acp's desk) by running each tool, and `make doctor FIX=1`
installs what is missing or broken: apt on Debian/Ubuntu (sudo when not
root), brew on macOS. Go and node come from go.dev and nodejs.org,
sha256-checked, into `/usr/local/go` and `/usr/local/node`.

```sh
sudo apt-get install -y make git     # macOS: xcode-select --install
make doctor FIX=1
export PATH=$PATH:/usr/local/go/bin:/usr/local/node/bin   # if doctor says so
make install                         # ~/.local/bin/dun
```

`make fresh-build` proves these steps on a fresh `ubuntu:24.04` container
(docker; `TEST=1` adds `make test`).

## How to use dun

**Use the desk.** The desk is the recommended way to use dun. Run the
gateway on this machine and open it in a browser:

```sh
dun-acp serve          # desk at http://127.0.0.1:7477/ (--addr 127.0.0.1:7477)
```

No relay, DNS, or special domain name is needed for local use: the desk
runs on a plain local origin, on `127.0.0.1` (a LAN address with
`--addr`). The desk asks for the gateway's token once; `dun-acp token`
prints it. The gateway runs the agents in `agents.json` (and those found
on the host) and serves each over ACP. Design: `docs/dun-acp.md`.

**The TUI is deprecated.** Running bare `dun` still opens the terminal UI,
and it still works, but it is deprecated: no new features, and it will
eventually be removed. Its remaining unique ground is a terminal with no
browser — an ssh-only host, or a machine reached only over ssh — where the
desk needs a browser that can reach the gateway. For everything else, use
the desk above. The one-shot (`-p`) and programmatic (`--engine`) forms
below are not the TUI.

## MCP servers

dun knows two tool servers of its own: `poly-lsp` (poly-lsp-mcp) and `raglit`.

**Neither starts on its own.** `poly-lsp` and `raglit` are opt-in: each costs real
startup time (poly-lsp-mcp indexes the repo; raglit has to ingest the workspace
before it answers anything), and a machine that lacks one of those binaries
should still get a working dun. Turn them on per session, or once for good:

| command | does |
|---|---|
| `/rag` · `/lsp` | status: on or off, which switch decided, and the command that changes each |
| `/rag on` · `/lsp on` | on for this session (kept across a resume) |
| `/rag off` · `/lsp off` | off for this session |
| `/rag auto` · `/lsp auto` | on for this project, every session (= `on --project`) |
| `/rag manual` · `/lsp manual` | off for this project (= `off --project`); it stops now |
| `/rag login` · `/rag logout` | a raglit with keys: mint dun's own raglit token, or revoke it |

**poly-lsp refuses a root that is too big.** Before poly-lsp starts, dun counts
the repos under the root (depth 3) and its files. With 3 or more repos, or over
50,000 files, poly-lsp starts on an empty placeholder root and indexes nothing:
pick one repo (a `node_*` call naming a path in it restarts poly-lsp there).
`/lsp index-anyway on` lifts the guard for the project; only you set it, no tool
or model can. dun never raises poly-lsp's index budget on its own. The same
guard keeps dund's code index and the raglit workspace ingest off such a root.
poly-lsp-mcp v0.5.1+ bounds its daemon by default (child count, RSS, idle stop),
so dun no longer passes `lsp_max_rss_mb` or `lsp_idle_stop`; a config that still
has them loads and ignores them. `dun doctor` lists each running poly-lsp root
with its child LSPs, their RSS and indexed files. Detail:
`docs/mcp-and-tools.md`, "poly-lsp guards".

**MCP from bash, Python and JS:** `dun mcp`, `dunctl mcp`, `dun_mcp` and
`@iodesystems/dun-mcp` call your servers' tools from a shell or a script
(`docs/mcpx.md`).

**Every server has three switches** — global (`$DUN_HOME/mcp.json`, every
workspace), project (`$DUN_HOME/projects/<id>/dun.local.json`) and session
(the session's `.mcp.json` beside its `.jsonl`). The session's wins if set,
then the project's, then the global one; global is on or off, the other two
can also be unset. The same three scopes hold a server's **mode** —
scripted (the default: bash reaches its tools through mcpx, and no schema is
in the request) or direct (its tools are also in the model's list, every
schema in every request) — and each tool's on/off. dun connects to the
server in both modes. A running session follows a global or project change at its
next turn, unless it set that switch itself.

| command | does |
|---|---|
| `/mcp` | the table: `server · proto · global · project · session · mode · → state`; in the TUI `g`/`p`/`s` cycle a column, `m` the mode (`M` then `g`/`p`/`s` picks its scope) |
| `/mcp on\|off <id> [--global\|--project\|--session]` | a switch (bare: this session) |
| `/mcp unset <id> --project\|--session` | clear one |
| `/mcp mode <id> direct\|scripted\|unset [--scope]` | the mode (`via` and `move` still work; `standalone` is direct; files store scripted as `"via": "shell"`) |
| `/mcp toggle <id> <tool> on\|off\|unset [--scope]` | one tool |
| `/mcp add [preset]` | a form; presets: playwright, chrome-devtools, mobile, figma |

A repo's committed `dun.json` `autostart`/`via` is not a fourth scope: it is
the project value while the project's own switch is unset.

**A raglit with keys needs `/rag login` once.** raglit's daemon answers no
request without a credential. `/rag login` mints a token for dun with your own
(on this machine raglit finds its admin token; elsewhere `$RAGLIT_TOKEN`) and
keeps it in `$DUN_HOME/oauth/raglit.token`. Each session then mints its own
key from it, and searches with that key. What a fold or a recap takes out of
the context goes into the session's own branch of the sessions index, so a
search still finds it; raglit deletes the branch 7 days after its last write.
`/rag logout` revokes the token and every session key under it. An older
raglit, without keys, needs none of this.

**What `/rag` indexes.** In a git repo, the files git shows (tracked plus
untracked-not-ignored); outside one, a walk that honors `.gitignore`. Then,
automatically skipped: dependency, build and cache directories by name
(`node_modules`, `.venv`, `dist`, `build`, `__pycache__`, `target` beside a
`Cargo.toml`/`pom.xml`, ...), any directory whose files add up to more than
5,000 or 200 MB (skipped whole, at the highest such directory — never the
workspace root), files over 1 MB, and binary files. `/rag on`, the ready line
and a bare `/rag` say what was skipped:

    docs: indexing 1,234 files · skipped node_modules/ (dependencies), data/ (12,345 files, 2.3 GB),
    14 files over 1 MB (largest: dump.json 310 MB) — to include one: "rag": {"include": ["data/"]} in dun.json

```jsonc
// dun.json — include overrides every automatic skip; exclude wins over include
"rag": {"include": ["data/", "docs/big.json"], "exclude": ["fixtures/"],
        "max_file_kb": 1024, "max_dir_files": 5000, "max_dir_mb": 200}
```

Patterns are gitignore syntax and add up across layers. Inside a dependency
directory only a pattern naming it or a path in it (`node_modules/foo/`)
reaches; a bare `*.json` does not reopen every `node_modules`.

**More in the index, or less, while it runs.** These act on raglit's side of
this workspace's index (the `--index` dun serves it with), not on `dun.json`:

| command | does |
|---|---|
| `/rag include FILE\|DIR...` | a directory is **watched**: `raglit watch DIR --index <this index>`, so changed and new files are read; a file is read once (MCP `ingest`) |
| `/rag add-document FILE\|DIR...` | read **once**, never watched: a directory's files as they are now |
| `/rag exclude GLOB [--keep]` | `manage_index ignore` (no new matches), then `purge` (removes the indexed ones and lists them); `--keep` skips the purge |
| `/rag unexclude GLOB` | `manage_index unignore` |
| `/rag excludes` | `manage_index status`: the ignore, builtin and allow lists |
| `/rag prune [--yes]` | documents whose file is gone (a removed worktree or directory) are already out of search; this lists them per directory (`manage_index prune`), and `--yes` removes them. Every index at once: `raglit prune [--yes]` |

A GLOB matches the absolute path (`**/build/**` is a directory anywhere); one
with no `/` matches the file name (`*.log`). Quote one the shell would
expand: `/rag exclude '**/*.log'`.

**Extensions** (`examples/extensions/*/extension.json`; your own in
`$DUN_HOME/extensions/<id>/`, a project's in `.dun/extensions/<id>/`; `/ext`
lists them) give their slash command more commands the same way, in the
manifest — raglit's above are this:

```jsonc
"slash": {"name": "raglit", "commands": {
  "include": {"help": "FILE|DIR... — …", "steps": [
    {"if": "dir",  "cli":  ["watch", "{{path}}", "--index", "{{index}}"]},
    {"if": "file", "tool": "ingest", "args": {"index": "{{index}}", "paths": "{{paths}}"}}]},
  "exclude": {"help": "GLOB [--keep] — …", "steps": [
    {"tool": "manage_index", "args": {"action": "ignore", "index": "{{index}}", "pattern": "{{arg}}"}},
    {"tool": "manage_index", "args": {"action": "purge", "index": "{{index}}", "pattern": "{{arg}}", "confirm": true},
     "unless": "--keep"}]},
  "excludes": {"help": "…", "tool": "manage_index", "args": {"action": "status", "index": "{{index}}"}}}}
```

A command is one step inline or `steps`, run in order; an error stops the
rest. A step is `tool` + `args` (a call of the extension's own server — a tool
in `server.disable` works) or `cli` (argv for `roles.index.cli`, run with the
serve args' `--home`/`--daemon`/`--project`). `if: file|dir` runs a step with
only those of the paths typed (by stat, when it runs); `unless: --flag` skips
it when the flag is typed, and `with: --flag` runs it only then. Placeholders: `{{arg}}` the text (quotes removed,
case kept), `{{paths}}` each word as an absolute path (a whole value: a JSON
array, or one argv element per path), `{{path}}` one path (the step runs once
per path), `{{index}}`/`{{project}}` the names the server is started with,
`{{workspace}}`. The answer is each step's reply. Bare `/rag` and the
completion list each command with its `help`.

`--rag` / `--lsp` force one on for a single run (`--rag=false` forces it off,
and `--no-rag` / `--no-lsp` say the same), above whatever is saved. `--no-tools`
is a plain chat: the model gets no tools at all (no commands, files, servers,
agents) and no server starts. `--media <file>` (repeat for more) attaches a png,
jpeg, gif or webp to a one-shot task: `dun --media shot.png -p "what is wrong here"`. Startup names what is off, so a missing tool family is
never a silent absence. A server that fails to start is reported and skipped —
it costs you that family, not your session.

**User rules.** In every session dun reads your own rules files before the
project's: `~/AGENTS.md`, `~/CLAUDE.md` and `~/.claude/CLAUDE.md` (the same
bytes count once), within their own size budget, so the project's rules refine
them. `/rules` lists each file and whether it was read. `DUN_USER_RULES=0`
leaves them out (the Harbor adapter's default, for repeatable runs);
`DUN_WORKSPACE_RULES=0` leaves the project's out. See
`docs/decisions.md`, "User rules files".

**dun writes nothing into the repos it works on** — no `.dun/`, no
`.gitignore` entry to ask of anyone (the session's plan file is in
`$DUN_HOME` too; `docs/sessions.md`). What it keeps per project lives in
`$DUN_HOME/projects/<id>/` (default `~/.dun`):

    $DUN_HOME/projects.json                  absolute repo dir → id (minted on first sight)
    $DUN_HOME/projects/<id>/dun.json         optional, yours to write
    $DUN_HOME/projects/<id>/dun.local.json   the project switches (/rag auto, /mcp on --project) (0600)
    $DUN_HOME/projects/<id>/worktrees/       --worktree session trees
    $DUN_HOME/projects/<id>/overlays/<dir>/  one linked worktree's own state

The id is the directory's name plus a random suffix. A git worktree (dun's,
`git worktree add`, Claude Code's) belongs to its source repo's project, and
what dun saves while working in it goes to that worktree's overlay, which wins
over the project's. A go.mod `replace => ../x` still resolves inside a session
worktree: a symlink `worktrees/x` points at the real sibling.

A repo MAY commit `dun.json` or `.dun/dun.json` (the PROJECT — "this repo
needs a db tool"); dun reads them and never writes them. Precedence:

    built-in defaults (or Servers set in Go)  <  $DUN_HOME/mcp.json  <  dun.json
      <  .dun/dun.json  <  projects/<id>/dun.json, dun.local.json  <  overlay
      <  the session's switches

(mcp.json is the global scope; everything after it up to the overlay is the
project scope.)

A `dun.local.json` or `.dun/dun.local.json` in the repo is the older layout:
still read (just below the project dir), and copied into the project dir the
first time dun sees the repo. dun says so once; the repo copy can then go.
Session worktrees an older dun made in `<repo>/.dun/worktrees/` keep working
(resume, prune) where they are.

Servers merge **by id**, and omitted fields inherit — overriding one binary path
does not mean restating its args, and adding a fourth server does not mean
re-listing the first three. Set `"disabled": true` to drop one, `"autostart":
true` to spawn one at startup. `{{workspace}}` and `{{raglit_home}}` are
substituted at spawn.

See `dun.example.json`.

A server's `notifications/message` reaches the model in its next tool result, so an idle
session does not hear it until someone types. `"wake": true` on a server lets its messages
start a turn: at most one every 30 seconds and 20 an hour, per server, and anything over that
waits for the next turn. Each wake is a turn you pay for, so it is off by default. Index, setup
and daemon reports, and JSON notices, never wake a session.

## Status

**Slice 1 (headless composition) works.** dun spawns its MCP tool servers,
bridges their tools into an agentkit loop, and works a task against any
OpenAI-compatible endpoint.

```sh
make install   # builds the stamped binary into ~/.local/bin/dun (BINDIR=… to change)
# poly-lsp-mcp and raglit only if you use /lsp, /rag; `dun doctor --fix`
# installs them (a release build downloads both; any other build go-installs
# poly-lsp-mcp, which needs Go)
# `dun doctor` lists what is missing or behind; `/upgrade` compares dund and
# each tool with the version this dun pins.
# `/upgrade --channel=release|source` switches a source build to signed releases
# (release to source prints the `make install` hint).

dun --setup   # Bubble Tea wizard: log in to a provider (an OpenAI-compatible
              # URL, bearer optional) and pick a model. In the TUI or
              # dun-acp: /login [name] (asks the address and a key; the name
              # comes from the address — /login rename <old> <new> changes
              # it), /logout <name>, /model. Saves to
              # ~/.dun/config.json. There is no built-in provider: dun talks
              # to no model until you log in. Precedence: --flag > env > config.
              # /model [provider] <name> saves the default, as enter in the
              # picker does; add --session (alt+enter in the picker) for this
              # session only. /status shows the build, workspace, model,
              # tools and servers (the splash a new session opens with); it
              # is not saved to the session or sent to the model.

# The stamped binary updates itself from this source tree
# (cmd/dun/selfupdate.go). A plain `go install ./cmd/dun` leaves srcDir empty
# and never updates.
#
# `make install-launcher` instead puts a LAUNCHER script (tools/dun.sh) on
# $GOPATH/bin: on each launch it rebuilds from the source tree if any .go /
# go.mod changed — this repo AND any local `replace` target in go.mod — then
# execs the result. ~55ms when nothing changed. The binary it manages lives in
# ~/.cache/dun (override: DUN_BIN); skip the check with DUN_NO_AUTOBUILD=1.
# Plain build without install:  go build -o dun ./cmd/dun

# interactive Bubble Tea UI (TUI) — deprecated, still works; use the desk above (no flag needed)
DUN_LLM_KEY=... dun --workspace ./my-project

# one-shot: the work on stderr, the answer on stdout (or the task on stdin: echo ... | dun -p)
DUN_LLM_KEY=... dun --workspace ./my-project -p "find the greet function and explain it"

# programmatic: line-delimited JSON events in/out (the TUI is a client of this)
echo '{"type":"user","content":"..."}' | dun --engine --workspace ./my-project
```

**TUI keys.** The screen has three focus zones: the composer, the
conversation, and the activity strip (agents and background jobs, shown only
when there are any).

| key | does |
|---|---|
| tab / shift+tab | move between zones — the only keys that do. In the `/` palette tab completes first. The activity zone is skipped when it has nothing in it; a finished or failed job keeps it reachable. |
| ← → ↑ ↓ | act inside the focused zone only (cursor, select, open/close a block, scroll). At an edge they stop. → on an empty composer accepts the suggestion; ← leaves an agent's view. |
| ctrl+tab | type a literal tab in the composer. Needs a terminal that reports ctrl+tab as its own key: dun asks for the kitty keyboard protocol and xterm modifyOtherKeys at start (kitty, ghostty, wezterm, foot, xterm). Any other terminal sends plain tab for ctrl+tab, and that cannot be told apart. Inside tmux it needs `set -g extended-keys on` (seen working with `always` and `extended-keys-format csi-u`). A pasted tab is always kept. |
| ctrl+t | thinking: every thought as one line (its latest `**bold**` title line, which the prompt asks for at each step), or in full. For the session; enter on a thought opens it in the pager either way. |
| alt+enter / shift+enter / ctrl+j | newline in the composer |
| esc | one level out: a search, a box, the conversation's selection, the activity zone (back to the composer), an agent's view, then interrupt a running turn |
| → / enter on a job | the job view: the command on top (open; enter/→/← shut and open it), the log under it as a tail that follows while the job runs. ↑/↓ pgup/pgdn g/G scroll, `/` `?` search, `n`/`N` step, ← or esc back. `x` on a job row kills it. |

**tmux.** In tmux the TUI marks its own window with the window options
`@dun_icon` (⚙ a turn is running, ❓ a question or a login waits for you,
✓ a turn ended while you were away; unset when idle) and `@dun_state`
(`working`, `question`, `done`, `idle`). ✓ clears on your next key press, or
when the terminal reports focus. tmux shows the icon only when the window
list asks for it: `dun tmux` prints the lines to add to `~/.tmux.conf`,
built on your current formats, and says whether this tmux shows it already:

```
set -g window-status-format '#{?@dun_icon,#{@dun_icon} ,}#I:#W#{?window_flags,#{window_flags}, }'
set -g window-status-current-format '#{?@dun_icon,#{@dun_icon} ,}#I:#W#{?window_flags,#{window_flags}, }'
```

dun never renames a window or edits tmux.conf. A question also rings the
terminal bell once, which tmux flags in the window list with no
configuration and which works outside tmux too; `DUN_BELL=off` turns it off.

**iTerm2 tabs** (experimental, iTerm2 only: `--exp-iterm-tabcontrol`; off by
default). With the flag, in iTerm2 (`TERM_PROGRAM=iTerm.app` or
`LC_TERMINAL=iTerm2`), the same states title the tab (`⚙ dun · <workspace>`)
and colour it: amber working, pink question, green done, the default when
idle. A question also asks iTerm2 for attention (the dock icon bounces;
`DUN_BELL=off` turns that off with the bell). The title and colour are put
back at exit. Inside tmux the escapes need `set -g allow-passthrough on`
(`dun tmux` says so under iTerm2); without it the `@dun_icon` mark is what
shows.

The engine speaks a small JSON event protocol (`--engine`): out `ready`/`token`/
`tool_call`/`tool_result`/`message`/`usage`/`done`/`error` + `ask`/`notification`/
`retry`/`queued`; in `{"type":"user",...}` / `{"type":"answer","value":...}` /
`{"type":"stop"}`. The TUI is just a client of it, so the engine stays headless
and scriptable.

**Waiting on the provider:** a 429, a 5xx, or a gateway that isn't answering is
retried with exponential backoff, and every wait is reported as a `retry` event —
attempt, delay, elapsed/budget, and (from a fair-share proxy like corrallm) the
queue itself: slots busy, requests ahead, and why. The TUI shows a live banner
that counts down instead of a frozen cursor. A stream that dies MID-generation is
retried at the TURN level, resuming from the conversation on disk so completed
tool calls are not redone; the half-streamed reply is discarded. If it eventually
gives up, the session is still intact — sending another message pairs off whatever
was interrupted and picks up from there. The policy is the operator's, not
hardcoded: `DUN_RETRY_BUDGET` (negative = unbounded, right for a single-slot local
endpoint) and `DUN_RETRY_5XX_ATTEMPTS` set the per-request policy;
`DUN_TURN_RETRY_BUDGET` bounds the turn-level retry (`0` disables it) and
otherwise inherits the per-request budget.

**Talking mid-turn:** you don't have to wait for the agent to finish. A message
sent while it's working is buffered and lifted into the next tool result, so it
lands *inside* the running turn — no extra round-trip — and several batch in
order.

**A dead turn is not a dead session, and a dead engine is not a dead TUI.**
`--timeout` (default 30m) bounds a *turn* in an interactive session and the
*whole run* one-shot. It is a pausable clock, not a deadline: time you spend
answering `ask_user` is not dun working and is not charged to it, so a question
left open never kills the turn that asked it. A turn that hangs is cut off; the
engine stays up and the next message starts a fresh turn.

If the engine dies anyway — crash, OOM, kill, or a config it refuses to start
with — the TUI restarts it, reattaches to the same session id, keeps your
scrollback, and turns your `/rag` and `/lsp` servers back on. That includes the
*first* engine: a TUI that will not open is a TUI that cannot show you the
error, so it comes up regardless and retries from inside. Three attempts per two
minutes, then it stops and waits for `/reconnect` (`dun --continue` still has
everything). An engine that *chose* to exit (ctrl-C, `/quit`) says so and is
left alone.

**Context shaping is off unless you say otherwise, and never silent.** Set
`DUN_CONTEXT_TOKENS` to your model's window to enable it (dun shapes to 90% of
it: oversized old tool results become stubs first, and only then is the oldest
history folded into a summary). **Unset means no shaping at all** — nothing can
tell a 32k window from a 180k one without minutes of multi-megabyte probing, and
guessing low compacts a large window for nothing.

Every fold is reported — `🗜 compacted: oldest 12 entries → summary (1.5k), newest 5 kept (6.5k) ·
history 30.0k → 8.0k tokens · over budget` — in the TUI, on stderr, and as a `compaction` event on `--engine`. More than
one fold in a single turn is called out as thrashing, because that means the
budget cannot fit one turn's floor (system prompt + tool schemas + the pristine
tail) and every turn will re-summarize what it just summarized.

**The UI does not compete with your keyboard.** The worst offender was not a
loop at all: glamour's auto-style asks the terminal for its background colour
and waits up to **five seconds** for a reply, tmux frequently never answers, and
dun rebuilt the renderer on every `WindowSizeMsg` — so every resize froze the UI
for 5s with keystrokes queued behind it. The style is now resolved once, before
the event loop starts, from `COLORFGBG` or a single query, and skipped entirely
inside a multiplexer (`DUN_MD_STYLE=dark|light` overrides, `DUN_MD_QUERY=1`
forces the round trip).

 Beyond that: redraws are capped at 30Hz while text
streams in, each conversation block caches its wrapped render, and the viewport's
own render is memoized on (content, offset, size) — Bubble Tea calls `View()`
after *every* message, so without that last one a token still cost 353µs of
re-slicing whatever the pacing did.

| | before | after |
|---|---|---|
| a resize (silent terminal) | 5.0 s | 0.3 ms |
| `View()`, 200 blocks | 353 µs | 23 µs |
| one 100-token reply | 973 ms | 4.8 ms |
| per token | 9.7 ms | 1.7 µs |

dun notices its own stutter: past a tenth of frames over 16ms it says so once
and writes a dump with per-stage timings (update / view / refresh, with
p50/p95/max) and the message type behind the slowest frame.
`DUN_PPROF=127.0.0.1:6060` serves `net/http/pprof` from any mode.

**A mangled screen.** `/repaint` clears the screen, resets the terminal
modes a stray write can change (alt screen, colours, charset, margins,
mouse, bracketed paste, cursor), asks for the size again and redraws
everything from dun's state. First it saves a capture to `$DUN_HOME/bugreports/<time>/`
(mode 0700): the screen dun believes it drew, what the terminal shows
(inside tmux, from `capture-pane`), a row-by-row diff of the two, the
sizes, layout and terminal settings, and the last 200 UI messages.
`README.txt` in the directory says what each file is. Nothing is sent
anywhere.

`/repaint report` does the same, then has the session's model redact the
capture and explain it. A mechanical pass goes first ($HOME, the user and
host names, e-mail addresses, token-shaped strings), so the model never sees
those; the model then replaces paths, names and conversation text with
placeholders of the same width (`[path]___`), so every row keeps its width
and the mangling stays visible, and writes `explanation.md`: which rows
differ, the likely cause, how to reproduce it. The result goes through the
mechanical scan again, and anything it still finds is listed. When the
model's endpoint is not local (loopback, a private or link-local address,
or a LAN name), dun asks before sending. It prints the `gh issue create
--web` line to draft an issue and never runs it.

**Switch sessions without leaving.** `/resume` opens a picker of every saved
session for the workspace — newest first, each with its age, entry count and
**opening message** and its latest one, because an id is a timestamp and a
timestamp says when but never which. `/resume <id>` goes straight there. Switching restarts the engine on
that conversation and replays its transcript; the scrollback you were looking at
is cleared, since it belongs to the session you just left.

**See what every session is doing.** `/sessions` (and `dun sessions` in a
shell) lists the sessions dund runs with their clients (tui, acp and the
editor's name), busy, asking or idle, the editor prompts waiting and the
oldest's age, and the engine's last event. `SPINNING` marks an editor that
waits on prompts while dun is not busy and has said nothing for 30s.

**A plain `dun` picks up where you left.** Started without `--resume` or
`--continue`, dun asks dund for this workspace's newest session that no client
(another terminal, an editor, a desk) is attached to, and resumes it — so sessions
opened and left do not pile up. The first line says so: `resumed <id> (5m ago,
4 messages) — /new for a fresh session`. Only a session started in the same
directory with the same flags counts: one under another worktree or with
`--docker` is another workspace. dund makes the pick, so two terminals started at
once never land in the same session. `/new` (or `dun --new`) starts a fresh one.

**Record a session, replay it exactly.** `DUN_TRACE=t.jsonl dun` writes every
engine event with its offset from the first one; `dun --replay t.jsonl` feeds
them back into the real TUI at the original pacing — minus the dead air. Only
the *short* gaps carry load: tokens 25ms apart are what stutters, while the 90
seconds you spent reading the last reply reproduce nothing but 90 seconds. Gaps
over `--max-gap` (default 2s) collapse to it and every burst stays verbatim, so
a 4m33s session replays in 9s and still reproduces the load:

    replayed 128 events over 4m33s · 3 idle gap(s) compressed, replayed in 9s

The replay always says what it did to the recording — a replay that silently
rewrites time is not evidence. `--max-gap 0` replays the real wall clock,
`--replay-speed 4` scales proportionally, `--input-delay 0` fast-forwards (CI)
and `--input-delay 5ms` imposes a fixed gap (hunting a load ceiling). No LLM, no subprocess, the same events in the same
order with the same gaps.

This exists because every performance number above had to be inferred from
benchmarks written after the fact — a 5s stall was found by attributing frames
to message types, not by reproducing it. `dun --replay t.jsonl` is
a measurement anyone can repeat. It is also the only honest way to test the UI
against a *real* session rather than one someone imagined.

**A changed tool set announces itself, for free.** Turning raglit or poly-lsp on or off
mid-session buffers an *aside* — which tools appeared, which are gone. The
schemas already travel in every request; what the model cannot see there is that
they CHANGED, and one that reasoned earlier about not having `search` will keep
acting on that. The aside rides the next tool result, or joins the next turn
that was going to run anyway. It never schedules one of its own: an LLM
round-trip whose only output is "ok, noted" is not worth buying.

**Human-in-the-loop:** the agent can call `ask_user{question, options}` when a
decision is yours — the turn pauses, you're asked (a picker in the TUI), and it
resumes with your answer. The last row of the picker, `› type an answer…`,
takes your own words in place: any printable key types there (space toggles on
a multi-select option), and ctrl+d on an option adds a detail to it. An ask
that must be one of its options has no text row. **Proactive docs:** relevant docs are pushed as 🔔
notifications as the conversation moves (raglit's index watched via agentkit's
FinderPreparer). **Background work:** an `exec` that is still running after 30s hands itself over
to a background job (the full test suite, a long build); when it finishes the
agent is notified and reacts on its own — no blocking, nothing is killed. Their output
streams to a log file whose path the agent gets (so a big log is grepped, not
pasted into the context), and `jobs` tunes what a running job reports —
`buffer_bytes` to hear from it periodically, `grep` to hear only matching lines,
`ignore` to mute it, `kill` to end it and everything it started. A job says
nothing until it exits unless asked to. You stop one with `/jobs kill <n>` (bare
`/jobs` lists them, `/jobs kill all` ends every one after a y/n) or `x` on its row
in the activity pane. An interrupt does not stop the turn's jobs; it lists the
ones still running, with the kill command.

**Sub-agents:** a child starts only on a plan node (`docs/taskplan.md`): `agent`
takes no `prompt`, and a call with no node, or a done or dropped one, is refused
with nothing started. `agent{node}` spawns a child agent on a plan node to spend ITS
context instead of yours — read a huge log, fetch and digest a page, survey how something is used
— and hand back the conclusion. There is no free prompt: the node's title,
details and done_when are the child's brief, and it publishes its answer onto
the node. A child works in the parent's worktree and shares
its tool servers (no second index), runs on `--child-model` if you set one, and
cannot spawn agents of its own or reach you directly. With more than one provider
logged in, a child can run on another one: `agent{node, provider, model}`, or
`--child-provider` with `--child-model` for the default — a session on the Claude
API can hand work to a smaller model on a local server. With model tiers set in
`config.json` or `/model` (`"tiers": {"low": …, "medium": …, "high": …}`,
`docs/providers-and-cost.md`), a plan step's effort picks the child's model by the
kind of work (1.0-3.9: the tier and its thinking level; low 1.5, medium 2.5, high 3.5); `--model` still overrides it. Its tokens count in the
session's spend, billed to its own provider and key. `agent{effort}` (or
`--child-effort`) sets how much a child thinks; without it a child takes the saved
`/effort` value's decimal on its model, and a child's own level is never saved.
The session's own `/effort` is on the same scale (`/effort 2.5`, `/effort high`,
`/effort default`): its decimal is the thinking level on the session's model. It reports with
`tell_parent` (a `status` that overwrites, a `message` that accumulates, a
`final` answer). To ask the parent — never the human — it ends its turn with the
question; the parent is notified and answers with `jobs(agent:N, tell:"…")`,
which starts the child's next turn.
Children stay resident after answering, so `jobs(agent:N)` can tell one a
follow-up far more cheaply than spawning another; it also peeks, dismisses, and
restarts children left stopped by a previous session. The TUI lists them live
with what each has spent.

**dun↔dun messaging:** a session run by dund can see and message your other
live dun sessions. `dun_list` shows the sessions loaded in a running engine
right now (one only resumable from disk is not listed): name, id, idle or busy,
attached clients, workspace, branch (`wt <branch>` for a session in a dun
worktree), and its current task; yours is marked "you". A name is
`<folder>:<hhmmss>` — the source repo's folder and the time part of the id
(`dun:222836`); two workspaces with the same folder name get parent folders
(`src/dun:222836`, `old/dun:101500`), and a name still shared falls back to the
id. `dun_msg{to, text, wake?}` takes a name or an id. A busy session reads the
message inside its current turn (it frees an exec or agent wait, as a typed
message does); an idle one starts a turn for it, unless `wake` is false — then
it waits for that session's next turn. It goes into the receiver's inbox
with dun's other notices, and reads
`[dun] message from <name> (session <id>)`, as a teammate's request that cannot
answer a question asked of its user or grant permissions, and its TUI shows a
dim `✉ dun msg from …` line. Only your own sessions on the same dund; a session
cannot message itself; at most 6 messages a minute from one session to
another. A sub-agent has neither tool, and a dun run without dund has neither.

**Images:** in the TUI, ctrl+v with an image on the clipboard (`wl-paste`,
else `xclip`) or a paste that is the path of an image file (png, jpg, gif,
webp; quoted, `file://` or `~/` forms too — what a terminal pastes for a
dropped file) puts the image in the composer as one token,
`[image 1: shot.png 1920×1080]`. The label is the message's text; the image is
sent after it, scaled to at most the image edge on its long side (PNG stays PNG, JPEG
stays JPEG; a PNG still over 1 MB is sent as JPEG q85). The session log keeps
the image as a file in the session folder's `blobs/` by content hash, never as
base64. The first image sent to a model probes it: a refusal records that
model (by provider URL and id) as having no vision in `~/.dun/vision.json`, a
turn that goes through records that it has. For a model without vision, a
vision model describes each image and the description goes in its place; set
one with `/model use vision <provider>/<model>`, which writes the vision facet
in `~/.dun/config.json` (`docs/providers-and-cost.md`, Model facets):

```jsonc
"facets": {"vision": {"provider": "openrouter", "model": "qwen2.5-vl-7b-instruct"}}
```

The older `vision_model` and `vision_provider` fields are still read when no
vision facet is set.

With none set, a message with images to such a model is not sent: the TUI says
why and puts the message back in the composer. A message with images sent
during a turn waits for the turn to end (an image cannot ride a tool result).

**Media file_read returns:** reading an image, a recording, a video or a
PDF gives the model the file itself (agentkit's file tools; MCP tools return
text only). Each kind has a 5 MiB cap and an image a long edge (below); a
file over either is shrunk by the first of `magick`, `convert`, `ffmpeg` or
`vipsthumbnail` found, else by dun's own scaler (png, jpeg, gif, webp), or
it is not sent and a label says why. Each time that happens the transcript
gets a dim line (`▣ scaled shot.png 4032→1568 px, 3.1 MiB→412 KiB
(magick)`). A model recorded without vision and with no vision model gets
images off; with a vision model, the image is described in its place
(`[image/png from file_read — description: …]`). Every view (the TUI, the
desk, ACP, the history) shows `[image/png, 412 KiB]` where the image was,
never base64. `/media` shows the policy and changes it for the session:
`/media images off`, `/media cap 20MB`, `/media cap video 50MB`,
`/media edge 2048`, `/media scale off`, `/media scaler /usr/bin/magick`.
The image edge is 1568 px for an Anthropic model (its API scales larger
images down to that anyway) and 2048 px for any other; `DUN_IMAGE_EDGE` or
`/media edge <px>` sets another. The session file keeps
the media in `blobs/`, never as base64. After 4 model rounds a read's media
is no longer resent: the model sees a label naming `media:<hex>` and reads
it back with file_read on that path if it needs it again.


## The task plan

For work with several steps the model keeps a plan: a graph of tasks (the `plan_add`, `plan_update`, `plan_close` and `plan_show` tools,
the built-in group `dun:plan`), each with a title, details, what "done" means
(`done_when`) and the nodes it needs. A node is ready when everything it needs is
done; a dropped node keeps its dependents waiting until they are re-pointed to a
replacement. While the plan has open nodes each turn carries a few lines saying what
is in progress and what is ready. The plan is kept in `<session>.plan.json` beside
the session.

| | |
|---|---|
| `/plan` | the graph as a tree; a node with several parents shows under each. `a` approves, `t` tells a node's owner what to change, enter shows a node |
| `/plan mode on\|off` | plan mode, off by default. On, `exec`, `file_edit`/`file_write`/`file_delete`/`file_move`, `agent`, `mount`, `loop_ctl`, `dun_msg`, the shell server's tools and MCP tools named for a write are refused until the plan is approved; reading, searching and `plan` work |
| `/plan approve` | lets the model change things in plan mode (an edit to the plan afterwards keeps it) |
| `/plan tell <id> <text>` | what the screen's `t` sends: the node's owner changes the plan to match |

The plan's content changes in its file (`$DUN_PLAN`) alone: edit it, or tell the
owner. Marking a node done is the model's.

## Loop detection

`/context config loops` says what agentkit's loop detector has found in the model's replies,
thinking and tool calls, and sets how far it goes, for every session:

| command | does |
|---|---|
| `/context config loops off` | only the guard on the same bytes back to back |
| `/context config loops count` | the default: find and count loops, cut only what that guard cuts |
| `/context config loops cut` | cut a reply that continues a loop; the round is retried |
| `/context config loops tolerance N` · `default` | the loop count that cuts (3) |
| `/context config loops tools N` · `count` · `default` | the same for tool calls; `count` never cuts them |

`DUN_LOOP_DETECT` (`off`, `count`, `cut`) wins at start. `"loops"` in
`config.json` also takes `window`, `min_share`, `similarity` and `tool_window`.
The refusal of a third identical tool call is separate: `DUN_LOOP_REPEATS`
sets it, and no tool is exempt.

## Claude costs

Anthropic reports tokens and no money, so dun estimates a Claude cost from a price list.
An estimate is labelled `~$… est` wherever it is shown, and it is its own currency in the
spend ledger: it is never added to an amount a provider reported. The Console is the real
figure.

`$DUN_HOME/prices.json` overrides the list, in USD per million tokens, by model or model
prefix; it is read at start:

```json
{"claude-opus-5-5": {"input": 4, "write_5m": 5, "write_1h": 8, "read": 0.2, "output": 20}}
```

**Spend this month.** Anthropic's replies carry exact tokens and no money, so `dun spend` is a
ledger: those tokens times the prices, labelled as an estimate. It covers what went through
this dun.

```
dun spend                  # ~$… est this month, and the budget left
dun spend budget 100       # a monthly budget in USD
dun spend reconcile 41.20  # the real figure off the Console; only what follows is estimated
```

Reading Anthropic's own cost report takes full admin on an organization account, and an
individual account cannot have it. If yours can, `dun spend login` runs Anthropic's `ant` CLI,
or put an Admin key in `$DUN_HOME/oauth/anthropic-admin.key` (mode 0600), and `dun spend` shows
the billed figure. Nothing else needs it.

In the TUI the same figures are on the Spend tab of `/usage` (this month's spend, billed or
estimated, and the budget left, then this machine's spend and this month's tokens by model).
`/usage spend reconcile 41.20` and `/usage spend budget 100|off` take the place of the old
`/spend` command.

## Isolation

dun works in an isolated **git worktree** (a fresh `dun/<ts>` branch off HEAD),
so the agent's edits never touch your checked-out branch — review the diff at the
end and turn the branch into a PR. Its `exec` tool (build/test/git) runs on the
host by default, or **contained in a Docker container** with the worktree
mounted and no network:

```sh
dun --workspace ./repo --docker=true             # entire process in bundled docker image
dun --workspace ./repo                              # then /isolate docker image golang:1.26 (or a Dockerfile): commands only, in your image
dun --workspace ./repo                        # exec runs on the host
dun --no-worktree ...                               # work in place (no isolation)
```

The container is the sandbox, so model-authored commands can't reach the host —
no per-action approval prompts, the isolation does the work.

Next: run the MCP servers inside the container too.

### File tools

`file_read`, `file_edit` and `file_write` are built in (agentkit's `files`
package), rooted at the session's working tree — the worktree when there is
one. A path that climbs out, by `..`, an absolute path or a symlink, asks the
person first (`/file`, docs/mcp-and-tools.md) — except the files dun saved for this session
(job logs, clipped output), which `file_read` reads by absolute path with no
question. Reads are line-numbered and capped (8KB with no range,
64KB with one, and the result says how to page); a read of a directory lists
it, and a read with `grep` searches a file or a tree (respecting `.gitignore`,
with `rg` when it is on PATH). A head or tail read of a file of 64KB or more
ends with a note to search it instead. Edits replace text that must match
exactly once and return the diff. `file_grep`, `file_list`, `file_delete` and
`file_move` exist but are off unless listed:

```jsonc
// dun.json
"files": {"tools": ["read", "grep", "list"], "ignore": ["testdata/golden/"]}
```

`"tools": []` turns them off; `"read_only": true` keeps read, grep and list.

## Vision

```
dun (host: TUI + agent loop + LLM)
  ├─ git worktree of the repo          → isolated changes
  ├─ Docker container (toolchain)      → safe exec/build/test
  ├─ poly-lsp + raglit + your MCP     → code · knowledge · anything
  └─ end: review the diff → branch/PR
```
