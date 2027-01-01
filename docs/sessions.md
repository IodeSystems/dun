# Sessions

A dun session gives the model three tools, keeps the plan as a Markdown
file, and runs plan and sub-agent operations as dun commands through bash
(Carl, 2026-11-28; first built 2026-11-27, aw4 i_1m8f8y9z8bb1yrbabtpevh).
Why, and the choices made where the spec was silent: `docs/decisions.md`,
"Lean mode" and "Default profile". "Lean" was this mode's name until
2026-12-10 and "default" until 2026-12-17; both names are gone (below).

## Profiles

"Profile" means one thing in dun: the session's work-style profile (Carl
2026-12-17; `docs/modes-plan.md` "A profile, selected"; `docs/decisions.md`
"One meaning of profile"). A session runs under one, by name, fixed when it
starts, so the system prompt never changes in it (the provider's prompt
cache). A profile changes only prompt sections, nudges and defaults; it
never disables a feature: every profile has the same tools, plan file, asks
and sub-agents.

- `vanilla`: the plain agent; no section added. A session whose meta says
  `default` (the one profile's name, 2026-12-10 to 2026-12-17) is vanilla.
- `task-driver`: the modes and principles, the nudges, tracked steps and
  sub-agents doing the churn (`docs/modes-plan.md`).
  - **Its prompt section** (`internal/workstyle` `taskDriverSection`, about
    1.7k characters, under the 2048 some clients keep of instructions): the
    modes and the eight principles, each with one example. The outbox's
    section is separate (its own toggle). Irreversible actions are
    principle 6, a judgment in the prompt, not a gate. A sub-agent's prompt
    is its step's, without the section. Another agent (through the gateway)
    gets the principles without dun's mode line and dunctl verbs
    (`GatewaySection`).
  - **Its modes**: research, thesis, grilling, execute, a hint in the
    session's state (`harness/mode.go`, kept in `<session>.mode`). The
    model switches with `dunctl mode <name>`, the person with ACP
    `session/set_mode` (docs/acp.md "Modes"). Nothing is hidden or refused
    by the mode, and the system prompt does not change with it.
  - **Its nudges**: `probe-handoff`, `just-do-it` and `offer-track`
    (docs/nudges.md "Task-driver's nudges"), one line each, never a
    refusal.
  - **Its check**: `dun transcripts check` has a cheap model read finished
    task-driver sessions and flag turns that break a principle; each is a
    local case file (transcript text: it stays on this machine), and
    `dun transcripts replay` runs the cases under today's section
    (docs/transcripts.md).

Resolution, first that is set wins: `--profile <name>`, `DUN_PROFILE`, the
person's default (`profile` in `$DUN_HOME/config.json`), then `vanilla`
(`harness.ProfileWanted`). An unknown name is an error (dund refuses it
before the engine). The same for interactive and non-interactive runs;
`dun nudges` checks `DUN_PROFILE` the same way.

Other agents: dun-acp's gateway applies a session's profile to any agent
(`internal/acpgw/workstyle.go`). A desk's `session/new` names it in
`_meta.dun.profile`; dun's ACP bridge passes it on as `--profile`; for every
other agent the gateway puts the profile's section first in the session's
instructions (by the agent's system-prompt route: param, meta, arg, env or
prompt) and after the built-in MCP server's instructions. The session's log
header keeps it (`profile`), so a restore or a rebuild has the same one. The
desk's new-session flow offers the choice (the host's default, vanilla,
task-driver); the last one picked is the person's default on that desk
(`desk/src/profile.ts`).

The profile is kept in the session's meta (`<id>.meta.json`, `profile`).
`harness.ProfileFor` decides at start:

- a new session (no history) takes the profile asked for, or the person's
  default, or `vanilla`;
- a resumed one keeps its own; asking for another (by flag or env) prints
  `dun: this session runs under profile X, fixed when it started; Y is not
  applied` on stderr;
- a meta that says `default`, or names none (before 2026-12-09), is
  `vanilla`, and is rewritten so;
- a meta whose profile has since been removed resumes under `vanilla`, said
  on stderr.

The TUI passes `--profile` to its engine only when the flag or the env var
asked for one (the engine reads the person's default itself).

Dropped 2026-12-17 (checked first: every session meta under `~/.dun` said
`profile: default`, none was legacy, none waited on `from_legacy`; dun-acp's
home had none): the `lean` name, `--lean`, `DUN_LEAN`, `dun nudges --lean`
and `--legacy`, the legacy-refusal spellings (now plain unknown names), the
meta's `lean: true` (no longer written; ignored when read) and the resume of
a session started under the legacy profile (removed the same day,
decisions.md "Compatibility shims removed"; a session with no meta resumes
as vanilla, its history as it is). agentkit still sends
calls to tools the request does not declare unchanged
(`TestLegacyHistory_WireEveryDialect`), so an old history loads and renders.

Harbor: `examples/harbor/dun_agent.py` names no profile; runs are vanilla,
with only dunctl's dir on the model's PATH (`old_mode`). A baseline arm in
the old mode is a pinned old binary (`DUN_HARBOR_BIN`) with
`DUN_PROFILE=legacy` (or `DUN_LEAN=0`, the old binary's own spelling)
passed through.

That old binary needs mcpshell beside it (`make -C examples/harbor bin
MCPSHELL_VERSION=v0.17.0`): this tree's dun runs no mcpshell and has no
`eval` (`decisions.md`, "mcpshell and eval removed"). An old session's
`eval` calls still load and render.

## The outbox

The outbox is a toggle beside the profile, combinable with either (Carl
2026-12-17; `docs/modes-plan.md` "What the harness enforces"; dun-acp's
side in `docs/dun-acp.md` "Outbox"). It covers only what is published as
the person: a message, a mail, a PR, a page, a comment. On:

the system prompt carries the outbox section (`plansvc.OutboxSection`):
what publishes as the person is proposed first (`dunctl propose`,
docs/plan-format.md "Proposals"), the use naming where and in reply to
what; before using an approval the agent checks `dunctl propose --status
<id>`, and it publishes exactly what was approved, once. An owner gets one
line more; a sub-agent gets one line: its proposal goes to its parent,
which forwards it to the person (docs/asks.md "Owner first"). Off, no
section.

Nothing refuses a call (Carl 2026-12-17: no hard publish gate). What is
protected is the approval: only the person gives it, and dund keeps it
(below, "Plan asks").

Resolution, first that is set wins: `--outbox on|off`, `DUN_OUTBOX`, the
person's setting (`outbox` in `$DUN_HOME/config.json`, true or false),
then off (a new install). A session dun-acp starts is given the gateway's
setting (`_meta.dun.outbox`, the desk's pick or the gateway's default),
which the bridge passes as `--outbox`; dund accepts the flag
(`allowedFlags`), and a spawned owner gets it from its grant: on when the
spawner's is on or it asked on, never off over an on (`internal/grant`).
The meta keeps it (`outbox`), fixed for the session as the profile is
(`harness.OutboxFor`); asking for another on a resume says it is not
applied. The TUI passes `--outbox` only when the flag or the env var
asked.

## Tools

`bash`, `read`, `write`, and the built-in interactivity tool `signal_state`;
nothing else (`internal/harness/tools.go`, `internal/harness/signal.go`).

- **signal_state** is how the model declares the state its turn ends in:
  `{state: done | waiting_on_other, note?}`. The turn state records it
  (`TurnState.Signaled`), and the idle decision keys on it: a turn that ends
  on a bare stop with `waiting_on_other` signaled reports the phase
  `waiting_other`, not idle (`proto/turnstate.go`).

  A second `signal_state` with the same state, no other tool call between,
  ends the turn (`internal/harness/loopguard.go` `signalRepeat`): the state is
  recorded, and no model call follows. The session stays open; the next
  message starts a normal turn. The note and title are not compared.
  One call is the signal; session 20261218-070728 made 41 in 86 s, each with
  a reworded note.

  dund keeps `waiting_other` apart from a turn (internal/dund/session.go
  `waitingOther`): no turn runs, so the session is not busy — `dun sessions`
  and dund's model say idle, a peer message wakes it rather than waiting for
  a turn that is not there, an upgrade or a stop does not wait on it or
  interrupt it. It still holds its engine as a turn would (occupied: not
  stopped for idleness, not moved, its plan slot kept; no idle loop fires)
  until the next turn begins. Until 2026-12-24 dund keyed `inTurn` on
  `phase != idle`, and a `waiting_other` session said busy for as long as it
  waited (the owner sims waited ten minutes on it). A message is not
  stranded by the phase either: one sent while a turn runs is queued and
  delivered inside that turn (the mid-turn queue does not read the phase —
  cmd/dun/signal_test.go's waiting-other test), and one sent after the
  turn ended starts a turn of its own (the gate refuses when no turn
  runs). The ACP bridge answers a turn's prompts at its done, phase-blind;
  the idle-keyed settle and gap paths are the fallback for turns that
  never end, and a `waiting_other` turn does end.

- **bash** is exec: the same job hand-off, cap and spill, `cd` nudge.
  Parameters `command`, `timeout` (default 30 s, at most 300), `stdin`.
- **read** is file_read, with its access checks and whole-file rule.
  `outline: true` returns the file's structure (a directory's tree) as ids,
  `node: <id>` one part's lines, and `write {path, node, content}` replaces
  that part (docs/outline.md; rules in `.dun/read_tree_rules.json`).
  `outline` with `grep` filters the outline: a directory's tree is the files
  with matches, each with its count (`glob` narrows); a file's (or `node`'s)
  is the parts holding matches, the matching lines under them (`context`,
  at most 10). Matching as grep alone (`internal/harness/outlinegrep.go`).
- **write** has three forms in one schema: `{path, content}` creates or
  replaces (file_write, overwrite); `{path, old, new}` replaces one exact
  string (file_edit: an absent or repeated `old` is an error naming the
  count); `{path, section, content}` replaces a Markdown section by its
  heading id: a plan step's id (`## 3 [ ] …` is `3`), else the heading's
  GitHub-style slug. Content that starts with a heading replaces the heading
  too; otherwise the heading stays and content is the body. The section runs
  to the next heading of its level or above.

Clients (TUI, web, ACP) are sent the names of the tools that run the calls:
exec, file_read, and file_write or file_edit by write's form (a plan-file
write is file_edit), live and in history; the session file keeps bash, read
and write (`docs/session-events.md` "Tool calls").

Each server has a mode, per scope (the `via` switch):

- **scripted** (default; `via` shell — the value kept from when mcpshell
  hosted scripted servers, so existing files load — or unset at every scope): the server's
  tools are not in the list. bash reaches them through mcpx
  (`docs/mcpx-protocol.md`): `dunctl mcp`, Python
  `from dun_mcp.servers import <server>`, JS
  `@iodesystems/dun-mcp/servers/<server>` (`internal/harness/mcpctl.go`).
  `default_via` is not read (`/mcp default` was removed).
- **direct** (`via` direct, set at a scope): its tools are also in the
  model's list, after bash, read and write, and bash still reaches them
  through mcpx. Names as in the default profile: a built-in's bare, any
  other server's `<id>__<tool>`. Built-ins may be direct. A server that is
  off adds nothing. With no server direct the list is bash, read and write,
  byte for byte. (`internal/harness/direct.go`.)

A mode change reconnects nothing: the server stays up and only the list
changes, at the next rebuild (after the turn ends). Prompt cache resets. The
model gets one notice naming each server and the tools that joined or left,
merged with the `MCP servers changed:` lines:

```
Your tools changed: vay is direct: its tools joined your list: vay__ping; jira is scripted: its tools left your list (`dunctl mcp jira` still reaches them): jira__search.
```

Also `X is off: its tools left your list`, `X gained:` / `X lost:`; nothing
when nothing changed, and not on the first build. A call to a name that is
not in the list is refused, naming the tools there are. Children: a
sub-agent's list follows its parent's direct servers at the spawn; the call
goes through the parent's connection, or the child's own with instance
`agent`. Gone: eval, jobs, recap (`dunctl recap` instead), file_edit, the
plan_* tools, agent, ask_user, asks, memory, skill. A call to one of dun's
own names (`exec`, `file_edit`) is refused.

### Ending one tool call

The person may end one running tool call (the desk's End call, ACP
`_dun/tool/end`, docs/acp.md): that call alone finishes with the error
result `The user ended this call: <reason>`, and the turn goes on, the
model reading it as any failed call. A bash command is killed with
everything it started (a background job it already became is not this
call: `/jobs kill`); a `dunctl ask` or a file-access question is withdrawn;
an MCP request is cancelled; a sub-agent the call started is stopped. An
ended call is not replayed after a restart. A call that already ended is
refused, harmlessly. An orphan, a call the conversation holds with no
result that this engine does not run (the last engine ran it, and a
restart neither asked it again nor healed it yet), is ended too while no
turn runs (2026-12-18): its result is the same text, read at the model's
next turn, a question kept for a replay is dropped, and the clients are
told it ended (`endOrphan`). While a turn runs it is refused: that round
may yet dispatch it.

## MCP servers

The prompt ends with one line per server on for the session, as it was when
the session started (the session waits up to 5 s for its servers first):

```
MCP servers: `dunctl mcp <server> --help` lists a server's tools; Python `from dun_mcp.servers import <server>`; JS `@iodesystems/dun-mcp/servers/<server>`.
- playwright (25 tools): browser automation
- jira (needs login): issues and sprints
```

A direct server's line ends ` (direct: tools in your list)`.

The count is the tools on (switches apply); "(needs login)", "(starting)",
"(not available: <why>)" replace it. The why is a few stable words (timed
out, auth failed, could not run its command, not installed, kept exiting,
unreachable, exited, start failed), never the raw error: a line that
changes is a notice. The blurb, at most 60 characters: the
server's `description` in mcp.json, else its extension manifest's line,
else the first sentence of its initialize instructions, else its serverInfo
title or name; a longer one is cut at a word with "…", and brackets it
leaves open are closed after it ("(air-plugin:idea…)": a line ending in an
open parenthesis read as cut off mid-thought, i_1m99g3s3m9qw91121yv5f0,
2026-12-07). Never a tool's name or schema. A server that starts, stops,
or changes its tools later (`tools/list_changed`: dun restarts it to list
them again, at most once per 10 s, since agentkit does not re-list) is a
notice in the same form (`MCP servers changed:`); `dunctl mcp` prints the
same lines, off servers too. The notice is an aside: it rides the next tool
result or the next turn that runs anyway, and never wakes an idle session
(i_1m99g3s3m9qw91121yv5f0, 2026-12-07: a gdrive start that timed out after
the answer was given cost a model turn of its own, to say so). A start
that fails stops counting as starting before the notice reads its line,
so the notice says why it is not available; one read with the start still
marked said "(starting)", the prompt's line, and nothing was told
(i_1mb28jj8600yncv4m90w95). A rebuild asked for while a turn, a fork or
Start holds the session runs when that holder lets go.

The runtimes are written into `<isoTmp>/lib` (a child's `lib.<n>`), and
each running server's generated module is linked there
(`internal/mcpx/gencache`); bash has `PYTHONPATH=<lib>/python`,
`NODE_PATH=<lib>/node`, `NODE_OPTIONS=--import …/register.mjs` (left out on
a host whose node is older than 18.19 / 20.6: it would refuse to start)
and `DUN_MCP_JS`. Under `--docker` the isolation tmp's read-only mount
carries them. mcp.call writes images and long text into `<isoTmp>/mcp-out`.

## Plan file

### The session directory

Every session's editable files are in its own directory,
`~/.dun/acp/<agent>-<session>/` (`plansvc.SessionDir`; the root is
`$DUN_ACP_DIR`, else `acp` under dun's home): dun's engine sessions are
`dun-<id>`, an ACP agent's session `<agent>-<sessionId>` (Carl,
2026-12-17: "Perhaps in ~/.dun/acp/$sessionId and these files are allowed
to be edited."). It holds `plan.md`, `overview.md` (the gateway's: the open
plans, their tracked steps and the asks, read-only, written again at each
change; `tasks.md` before) and `.store`, the path of
the plan's store, for a tool that checks an edit against it
(DocValidator). dun writes nothing into a repository: the gateway's old
in-folder `plan.md` mirror is gone, and a plan that was there is written
from its store into the session's directory when the gateway starts. The
store stays the record (`<session>.plan.json` for dun's engine, the
gateway's `tasks/` for an ACP agent's); `<session>.plan/` beside a dun
session's file still holds its preamble and its children's reports.

`$DUN_PLAN` is the file's path, in bash's environment and in the prompt;
read and write take `$DUN_PLAN` as a path too. Docker isolation mounts the
directory at its own path. The gateway lets an ACP agent's permission
requests for edits in its own session's directory through with no question
to the desks (the path checked after symlinks are resolved: a link out of
the directory is not its own), and its fs/* calls may read and write there
as well as in its folder; anything else is asked as before. Codex is
started with no sandbox flags, so it needs no writable root added.

### The file is the interface

(Carl, 2026-12-17: "What about just getting the markdown file, editing it
and having it apply or error?" and "plan read and write are also bad. It
should be a watched file.") The plan is edited by saving the file, with
the agent's own tools; each save applies whole or not at all. The checks
are one implementation, `plansvc.CheckText` (docs/plan-format.md "What a
save may do"), and every host runs it: the gateway's watcher on each save,
dun's engine in its write tool and on a bash edit, the structure server's
DocValidator, and dunctl. A close (`[x]` with `account:`) runs the step's
done-when check; a failing one leaves the step open with the output as a
note while the rest of the save applies. A save that is refused applies
nothing and leaves the last valid plan; its errors are in the contents
block at the top of the file at once (docs/plan-format.md "The contents
block"), and an agent whose turn ends with errors still there is woken with
them (the gateway: one notice, once for the same errors; dun's engine
refuses its own write tool's edit at once, with the lines, and puts back a
bad bash edit with the problems in the call's result).

The gateway's watcher sees a save by its fsnotify event. On a box out of
inotify instances (`max_user_instances`, 128 by default) it reads each
plan file every 5 s instead, and tries for the watch again each time
(`internal/fswatch`, dund's config watch's way too).

Editing the file is the one way to change a plan's content (Carl,
2026-12-17, docs/decisions.md "One way to change a plan"): the model adds,
changes, starts (`[ ]` to `[>]`), blocks (`[!]`), closes (`[x]`), drops
(`[-]`), reopens (`[x]` to `[ ]` with `reason:`), sets needs and asks the
person (`ask:` on a step blocked by you) by editing it. There is no
`dunctl plan add|start|close|block|drop|needs|reopen|ask`, no `/plan
edit|drop`, and no tool that changes a step. dun's engine makes a close,
drop or reopen through plansvc's verbs once the rest of the edit is kept
(`runMoves`), so their checks and records are the verbs' own: a close runs
its done-when check (up to `DUN_CHECK_TIMEOUT`, default 5m, killed when the
call that made the edit ends) and a failing one leaves the step open, said
in the call's result; an owned plan's root waits on the root rule; a closed step's
child is released; a reopen goes back to a sub-agent with its previous
report. A start is the model's own step (`startByModel`: a step dun gave it
goes back to todo); under conduct a start of a todo step is refused
(`EditOpts.NoStart`). An ask's material (its options, document, images) is
checked before the save is kept, and dund keeps the ask after. What is left
of `dunctl plan` does what an edit cannot: show, import, spawn, result,
go, set-agent-max, and an ask's discussion's answer. Sub-agents start only
with `dunctl plan go` or `dunctl agent run --step N`. `owner:` is dun's (a
file edit may not write `owner: child N`), and `effort:` picks a child's
tier when a child starts: writing either starts nothing.

```
## <id> [<box>] <title>
effort: 1.0-3.9|low|medium|high|… · owner: child 2 · needs: 1,2
done when: <a check>
account: <for done> / reason: <for block or drop>

<free Markdown body>
```

Box: `[ ]` todo, `[>]` doing, `[x]` done, `[!]` blocked, `[-]` dropped. Field
lines run to the first blank line; ` · ` joins fields on one line. Fields:
effort, owner, needs, done when, account, reason, replaces, rules (`rules:
workspace`: a child on the step reads the workspace's rules), report (what a
child's report on it must contain), result (where the received report is),
and the step contract: risks, files, provides (docs/plan-format.md, kept in
`Node.Meta` like rules). Only `## <id>
[<box>] <title>` starts a step; another `##` line (`## Notes`) is body.
Free Markdown between `# Plan: <goal>` and the first step is the preamble
(Carl, 2026-11-27): not a step and not a problem; dun keeps it in
`<session>.plan/preamble.md` (the store has no place for it) and
writes it back after the goal line.

Validation (`internal/planfile`), every problem at once with its line and the
form expected (`line 9: step 3 is [x] without "account:" — add "account:
<what was done>"`): ids unique, needs exist, no cycle, done when on every
step, account on done, reason on blocked and dropped, a step never deleted
(dropped instead), replaces names another step, effort one of the three, a
heading or a field in the format.

Every write through `write` is checked against the last valid
plan before it is saved (CheckText); a refused one leaves the file as it was. A change
made around them (bash, a job, a child) is checked after each tool call and
as each turn begins: one that validates is the plan; one that does not is put
back to the last valid plan, and the call's result (or the turn's aside) says
so with the problems.

A text's status changes are held to the verbs' moves
(`planfile.Transitions`): taskgraph's `Validate` checks a text's shape only,
so dun replays each changed step through `SetStatus` on a copy of the plan.
A `[>]` or `[x]` on a step whose needs are open is refused with the CLI's
words ("step 2 cannot start: needs 1 (todo)"); todo to `[x]` starts the step
first; done to `[>]` has no edge. The order of
the steps in the text does not matter.

The form, the parser, the canonical text and the rules are agentkit's
taskgraph (v0.44.2: `ParseMarkdown`, `Graph.Markdown`, `Validate`, and the
status rules: a start needs its needs done, done needs an account).
`internal/planfile` is the thin dun layer for what taskgraph does not do: the
header comment, the `rules` field (`Node.Meta`, behind `planfile.Rules`;
`report` and `result` are taskgraph's `Node.Report`/`Node.Result`), the merge into the
store, and the wording ("step", the form expected, `dunctl plan show`).

### Refused edits

A save of the plan file is refused whole, and nothing of it applies (dun's
engine puts the file back from the store; the gateway keeps the file and
lists the errors in its contents block), when `plansvc.CheckText` finds:

- a close (`[x]`) with no `account:`, a block or drop with no `reason:`;
- a step deleted rather than dropped, a dropped step brought back (add a
  new step), a reopen past the cap (`MaxReopens`: block it for a decision);
- a cycle, in the plan or through other plans' steps (the host's Refs);
- a step blocked by you (`blocked by: you`) with no `ask:`, an ask's fields
  on a step that is not, or options that make no choice;
- an answer (`Answer from you …`) written by anyone but the person;
- an ask whose material is wrong (one option, a `recommend:` naming none,
  `picks:` of one image or a non-image, a `doc:` that is not text or is
  outside the folder and plan dir), checked before the save is kept;
- under conductor mode, the main session's `[>]` on a todo step
  (`EditOpts.NoStart`; a blocked one it may start);
- a change of the status or the `owner:` line of a `[>]` step a sub-agent
  works (`owner: child N`), but for the main session's close, drop or
  send-back (`[ ]` with `reason:`), which the verbs then make; an
  `owner: child N` line dun did not set, or a
  change of a `[>]` step's agent, effort or isolation (close or drop it
  first);
- a sub-agent's edit of anything but the details (the text under the
  fields) of its own step: another step, the goal, the preamble, the set or
  order of steps, or its own step's fields. A sub-agent reads the whole file;
- a change of one of dun's fields (below): a `result:` line, or the account
  of a done step.

A step that leaves `[!]` in a save drops its `blocked by:`, `ready when:`
and ask fields (the editor need not delete them), and the file is written
from the plan.

### Dun's fields

Some values in the file are dun's: `result:` (the path of a sub-agent's
report, set when it is saved), the `account:` of a done step (its close), `owner: child N` (the conductor, `dunctl agent`), and the notes a
join puts in a dependent step's body (a paragraph starting "Note from step
N"). ClosedAt and ClosedBy are not in the file and are kept from the store.
A text that leaves one of them out keeps it (`planfile.Keep`, before the
text is validated, so a done step whose account line was dropped is not a
problem), and the file is then written from the plan so it shows them. A
text that changes the result or a done step's account is refused (owner:
"Refused edits" above). A note is append-only, not refused: the text may
add to the body, and a note it removed or reworded is put back word for
word at the end of the body.

The file is read under the session's lock when it is checked, so a check
cannot save an older text over a newer store.

### Revisions

Each step has a rev in the store (`Node.Meta["rev"]`, not in the file): the
plan's rev at which its section last changed, by any writer (write, bash,
dun's own edits, a join's note, a report's result line). The plan's rev is the
largest step rev; the file shows it in one comment line after the header,
`<!-- rev 7: … -->` (one line for the plan, not one per step: less noise in
a file the model reads whole). dun sets that line on every save, so a text
it keeps always names the rev it is.

A whole text (write with content alone, or a bash edit) whose rev line is
older than the plan's is checked against each step changed since: one the
text does not hold as it is now (it would undo or contradict the change) is
refused, with a short diff per step (`-` the text's line, `+` the plan's)
and the plan's rev. A text that holds every such step as it is now is kept.
write with `old`/`new` or `section` (and a `node` that is a step) is put
into the file as it is under the session's lock, so it goes on while its
own step did not change. A text with no rev line (a seed plan, or a model
that dropped the line) is not checked so; the goal and the preamble have no
rev.


## Commands (through bash)

```
dunctl plan show [N] | import [<file>] [--replace] | result [--path <file>]
dunctl plan go [--dry]                  (every step that can go, to a sub-agent; --dry: the list only)
dunctl plan set-agent-max [n]           (agents.max for this session, as /limits agents; no n: show it)
dunctl agent run --step N [--tier low|medium|high] [--model <id>] [--effort 1.0-3.9|low|medium|high|…] [--skill <name>[,<name>]] | stop N | ls
dunctl bash ls | kill N [--signal TERM] | monitor N [--every 60s] [--every-bytes N] [--mute on|off] [--match RE] [--ignore RE] [--heartbeat 5m]
dunctl skill ls [--all] | show <name> | use <name> | drop <name>   (the skills the session can use: ~/.claude/skills, Claude Code plugins, ~/.dun/skills, MCP, project; /skill off hides one; --all: every skill's state and every SKILL.md skipped, with why)
dunctl loop [ls] | next <interval> [--reason "…"] | stop [--reason "…"]   (this session's /loop; next and stop: the loop that fired last; docs/scheduling.md)
dunctl session [show] | parent   (this session's facts; a spawned child's parent and step)
dunctl sessions                  (the user's other live root sessions under dund; read only)
dunctl msg <address> "<words>"   (a message to any agent: a session, a child, your parent; Messages below)
dunctl q '<address>' [--json]    (what an address reaches: its chain up first; ?depth=N|all containment, children with their facts; &depsDepth=N|all needs; read only)
dunctl memory search "<query>" | add "<note>" [--question "…"] [--kind memory|strategy|constraint] [--name …] [--tags a,b] [--scope session|project|global] | rm <id> --why "…" --source user|code
dunctl search "<query>" [--in code,docs,memory,sessions] [--limit N] [--path <glob>]   (root and child; ranked hits: file:lines, symbol, score, 3 snippet lines)
dunctl ask "<question>" --option A [--detail "<tradeoff>"] --option B [--detail …] --recommend A [--multi] [--closed] [--timeout 5m]   (root: the user; a child, or a plan owner a session spawned: its parent)
dunctl answer <pa7> --approve | --reject --note "…" | --choice "<option>" | --note "…" | --forward "<why>"   (an ask that waits on this session: owner first)
dunctl recap [--summary "…"] [--from "<phrase>"] [--keep a,b] [--drop c] [< summary.md]
```

A close is a `[x]` with `account:` in the plan file ("The file is the
interface" above); a check runs under the call that made the edit, and a
second close of a step whose check is running waits on that one (single
flight). `[!]` works from todo as from doing. A model that runs a removed
verb (`dunctl plan add`) gets `dunctl plan --help`, which starts with the
file's forms (`ctl.PlanFileNote`).

`dunctl` is dun's binary run by that name (argv[0]'s base name): then it
is these commands only, and the root `dun` command has none of them.
`dunctl --help` lists every command (its usage and first sentence);
`--help` on every group and verb. All of it, and the parser, is made from
one table (`internal/ctl/cli.go`): each method's params are a JSON Schema
(names, types, required, descriptions; `Verb.Params`), so a later MCP
front end (mcpx) can serve the same table as tools. A body comes from stdin when stdin is a file or a
pipe. The session: `--session` > `DUN_SESSION` > `DUN_SESSION_ID`. Exit 0
done, 1 refused or failed (the reason on stderr), 2 a usage error.

### Skills

dun has no skill tool. `dunctl skill ls` prints `name: description` per skill that is on and
not user-only; `dunctl skill show <name>` prints the skill's text and the paths of its other files.
Same sources, `/skill` switches and loader as the skill tool (`skills.go`). The system prompt
names the two commands in one line. The person's `/skill <name> [text]` (the TUI, an ACP
editor's `/<name>`) sends `harness.SkillUse`, and a skill the skills index surfaces is a cue
to run `dunctl skill show <name>`; both named the removed skill tool until 2026-12-08. The
`/skill` modes (listed, surfaced) chose whether the skill tool listed the skills; with the
tool gone they change nothing, and are kept so a settings file naming one still loads.

**Where skills come from** (`skills.go`, `skillplugins.go`), lowest first, a later one winning
on a name: `~/.claude/skills` (and its claude.ai `synced/` buckets), Claude Code's installed
plugins, `$DUN_HOME/skills`, extensions', MCP servers, then the project's `skills/` (only
when its root AGENTS.md or CLAUDE.md names that directory, as llama.cpp's does),
`.claude/skills` and `.dun/skills`. A plugin is installed when
`~/.claude/plugins/installed_plugins.json` lists it (a project or local install only in its
project) and enabled unless an `enabledPlugins` entry says false (`~/.claude/settings.json`,
then the project's `.claude/settings.json` and `settings.local.json`); its skills are
`<installPath>/skills/*/SKILL.md` and the paths its `.claude-plugin/plugin.json` `skills`
names, each named `<plugin>:<skill>`, source `plugin <name>`, as Claude Code names them.
`~/.claude/plugins/marketplaces` is a catalogue, not installs, and is not read. All of it is
read only. A SKILL.md that is not a skill says why (`SkippedSkills`): bad frontmatter (no
block, no name, no description), unreadable, a name a later root has too, a disabled plugin;
the marketplaces count as one entry. `/skill` shows them (the switch list's status pane, the
engine's text) and `dunctl skill ls --all` lists them all. The frontmatter reader takes a
description wrapped onto the lines below its key, quoted or plain (a plugin's math-olympiad
skill had one and was dropped as having none).

**The person's `/<name>`**: in the TUI, as in an ACP editor, each skill that is on is a
command, `/<name> [what for]`, the turn `harness.SkillUse` sends; a name one of dun's
commands has keeps the command, and the skill is `/skill <name>`. A skill command runs by its
whole name only (a prefix of one is never taken for it, so `/re` stays `/resume`), the
palette lists them once a letter is typed (a plugin's also by the part after its colon), and
`/help` counts them. `/skill` keeps the list, the switches, the modes and the drafts.

**Wearing a skill** (`skillwear.go`, Carl 2026-12-15): `dunctl skill use <name>` (alias
`wear`) prints the skill's text and puts it into the session's system prompt, under "Skills
you wear", from the next turn until `dunctl skill drop <name>`. A compaction folds the
conversation, never the system prompt, and the names are kept beside the log
(`<session>.skills-worn.json`), so a resumed session wears them again. The text is read
when the prompt is built and kept until a skill on disk changes. Refused: a skill that is
off, the user's own (`disable-model-invocation`), and more than 128 KB of worn text in all.
The person sees a dim line per change (`◆ wearing the skill …`; the engine's
`notification` kind `skill`), the worn ones in `/skill` and the catalog (`proto.Skill.worn`).
`dunctl agent run --skill a,b` starts a sub-agent wearing them (`Config.WearSkills`); a
child does not inherit its parent's. The person's `/<name>` keeps its meaning: one turn.

**The person takes one off**: `/skill drop <name>` (the TUI, an ACP editor; the engine's
`skill` control, `cmd/dun/skillcmd.go`, `harness.DropSkill`) removes it from the record and
the system prompt from the agent's next turn on, and the agent is told with that turn (an
aside, `[skill] The user took off the skill …`), so it does not put it back on its reading
of the old `use` result. The answer is the person's one line; no `◆` line beside it. The
catalog is sent again, so the worn marks follow. What is worn: `/skill`'s list (`· worn`
per row and a `worn:` line in the engine's text), the TUI's `/skill drop ` completion
(the worn skills only), an editor's command list.

**A plan step's skills** (`skills: a, b`, docs/plan-format.md): `dunctl plan go`, conduct
and `dunctl agent run --step N` start the step's sub-agent wearing them, the step's first,
then the run's `--skill`; `plan go --dry` names them. A name that is not a skill in
reach, off, or the user's own, written into the file (an edit, `plan import`), is not
refused but warned in the Plan check, and a dispatch of that step is refused with the same reason until it is fixed or
the skill is on. The main agent working the step wears nothing for it.

#### Skill extraction

Code: `internal/harness/skillextract.go` (episodes, gate, the call, the
checks), `skilldrafts.go` (the drafts and their review),
`internal/memory/lesson.go` (`SkillSpecific`: the lesson checks, reused).
Carl 2026-11-30: "configurable - either it's post churn, or post task - we
need stats on how much tokens/spend is on skill extraction, and how often
it happens." Off by default; churn is the recommended setting.

- **Setting.** `skills.extract: off|churn|task` in the `skills` section of
  dun.json (`$DUN_HOME/mcp.json` < the repo's `dun.json` <
  `dun.local.json`, later wins); `DUN_SKILL_EXTRACT` over all of them.
- **Episodes** (recorded at every tool result, root and sub-agents,
  `withWatch`):
  - churn: 3+ failed results in a row from one agent, ended by a result
    that worked on the target of one of the failed calls. A target is the
    tool and its path, or for a command its first word and, when that is a
    word, its second (`exec go test`). The last 6 failed calls and the fix.
  - task: a plan step closed done (`saveAs`) after 4+ calls made for
    it; its title, done-when, account and last 6 calls.
- **Gate.** Held in memory (12 at most, the oldest go) until a root turn
  ends without an error with the plan verified: a step done and none open.
  Then, in the background, one `learn` side call per episode (low tier by
  default: `side_calls.learn`), at most 3 a session; the rest are dropped.
  No tools, no history, 900 tokens out; the task's own text is not in the
  prompt. The answer is `{name, description, when, steps}` or skip.
- **Checks**, deterministic: shape (description 200 bytes, when 300, 2-8
  steps of 240, a name of 6 words); then the lesson checks over the whole
  draft (`docs/strategies.md` "Genericity filter": paths, file names, URLs,
  hashes, the task's marked words, the episode's identifiers, the
  workspace's file names; a path of only dots and globs, `./...`, `./*`,
  is a generic command argument and passes); then duplicates: a loaded skill, a draft, or a
  rejected draft of the same name or 70% of the words of name and
  description. dund does not index skills, so the check runs over the
  loaded list, not `dunctl search`.
- **Drafts** are `<name>/SKILL.md` under `$DUN_HOME/projects/<id>/skill-drafts`
  (no project: `$DUN_HOME/skill-drafts`), never in the repo, and are not
  loaded. Frontmatter `extracted: <trigger> <date>` and `extracted-from:
  <session>`; body "When to use" and numbered "Steps".
- **Review** is the person's act (Carl 2026-12-01): `/skill drafts`,
  `/skill show|approve|reject <name> [--global]`, in the TUI and through the
  engine's slash router (ACP and other clients). The model has only
  `dunctl skill drafts` (main session, read-only) to tell the person drafts
  exist; there is no dunctl approve or reject. Approve moves the
  draft to the project's `.dun/skills` (the person's command creates it)
  or with `--global` to `$DUN_HOME/skills`; `skills.go` lists it from the
  next request. Reject moves it under `skill-drafts/.rejected/`, where the
  duplicate check finds it. A move is `fsutil.Move`: a rename, or, when the
  repo and `$DUN_HOME` are on different filesystems (EXDEV), a copy into
  place, then the draft removed.
- **Stats.** The usage event's `skills` (harness `SkillStats`): episodes,
  dropped, fired, drafted, rejected, duplicate, skipped, failed, tokens,
  reported cost, approved, declined (both the person's).
  `/usage` shows them, the `learn` side-call row (with its reported cost),
  and the month's: each extraction is a `skill_extract` stats-ledger line
  (trigger, outcome, name, tokens, cost), each review a `skill_review`
  line (`repairs.Report.Skills`, `dun usage --repairs`).
- **From a review.** `/session-review extract <n>|all` (below) hands a
  review's `[skill]` items to the same call, checks and drafts, with
  trigger `review` (`extracted: review <date>`). The person's act: the
  setting, the gate and the cap of 3 do not apply.

#### Session review

Code: `internal/harness/sessionreview.go`; routed by `cmd/dun/commands.go`
(`session-review`) to the engine's `sessionreview` control
(`cmd/dun/engine.go`, `sessionreview.go`). Carl 2026-12-09: "a
/session-review that ends with the breakdown that I commonly need to write
to improve the thrash and churn."

`/session-review [session id]` reviews this session, or another of the
project's by id or a prefix only one id has (looked up beside this
session's file). In the TUI, the web client and an ACP editor, from the
engine's command list.

- **Facts first, no model** (`reviewFacts`). The log is the session file
  and its recap archives (`<session>.recapN.jsonl`), by time, each entry
  once; the person's commands are left out. A turn starts at a person's
  message (not one typed mid-turn); calls are numbered `#1…` in log order.
  Episodes:
  - loop cut: dun's loop-guard refusal in a result, agentkit's `tool_loop`
    and `repetition` notices;
  - fail streak: skill extraction's churn, 3+ failed results in a row,
    resolved or not on a failed call's target (`skillTarget`);
  - repeated failure: one target failing 3+ times with the same error line
    (numbers ignored), test and build runs aside;
  - failing runs: a test (`testCmdRe`, the fold's) or build command
    failing 2+ times, with its last error;
  - edit undone: an edit whose old and new swap an earlier one's, a write
    of a content the file had before, `git checkout --`/`restore`/`stash`/
    `reset --hard`; file redone: one file changed 5+ times;
  - retry: agentkit's repair notices (`repairNoticeTags`), a turn error;
    timeout: a turn error or a failed result that says it timed out;
  - no file change: 20+ calls in a row with no edit or write through the
    file tools and no `git commit` (a command's own writes are not seen).
  Per turn: the ask, calls, failed calls, rounds, prompt and output tokens
  (the entries' `Usage`), wall time. A fold's span is a summary in the log,
  so its calls are not counted; the facts say how many folds there were.
  Sub-agents' logs are not read.
- **Then one side call** (kind `review`, the session's model by default:
  the person asked, and it judges a whole session). The prompt is the
  instruction, the facts, and excerpts: every person's message and each
  episode's entries with one entry either side, 600 runes an entry (1200 a
  message), gaps counted, bounded with `boundLines` (start and end, as
  `/journal now`) at half the window by the measured chars per token, at
  most 60k runes. The answer has three sections: Thrash and churn (each
  episode, its turns and calls, the root cause: missing tool, wrong
  assumption, unclear instructions, harness bug, model habit), What would
  prevent it (each item `[skill]`, `[rule]`, `[harness]` or `[prompt]`),
  Keep.
- **Output.** The review, then the facts, is the command's reply (kept in
  the session as the person's command, replayed on resume, never the
  model's) and is saved as `<session>.reviewN.md` beside the session file;
  the reply says where. `/close` removes the reviews with the session. A
  session with no file is reviewed but not saved.
- **Skills.** The reply lists the `[skill]` items, numbered;
  `/session-review extract <n>|all` (`2`, `1,3`) drafts them (above).
  Nothing is drafted until the person asks. The last review is held in
  memory, so extract follows a review in the same engine.

### Memory

Decision (aw4 i_1m8qf95g0f3arfwb6kwye5): memory is kept; the
learning phase (strategy candidates, learn.go) is not. With a RagLink (dund,
or with dund down the notes on disk) dun opens the same stores as the
default set (`memoryctl.go`), so `/memories` lists and `/remember` saves.
What the model gets:

- `dunctl search` (`search.go`; root and child) is the one search verb.
  `code` and `docs` are a rag_search of dund's indexes under the workspace
  (codeLink; poly-lsp segments give the symbol; in a linked worktree the
  worktree's branch); `memory` the notes and strategies (as `memory
  search`); `sessions` this session's folded history, then the project's other
  sessions' (closed ones kept 30 days; marked `(past session)`; a hit is the
  span file to `read`). `code` and `docs` hits of files the session read or
  wrote rank higher (written x1.5, read x1.3, halving every 10 turns;
  `ragboost.go`, rag.md "search priority"). Each source gives at most 6 hits
  (`--limit`, 20 at most), each at most 3 snippet lines of 110 characters,
  the reply at most 7000 bytes; a hit's `read` takes the rest. `--path` is a
  glob over the workspace-relative path (`**`, `*`, `?`; with no `/` it
  matches the name in any directory). dund down: code, docs and sessions say
  "use grep"; notes are searched on disk. `DUN_CODE_SEARCH=0` (Harbor)
  removes code and docs from the verb (said when asked with `--in`) and
  from the prompt line; with no source left (also `DUN_MEMORY=0`) the verb
  line is not in the prompt.
- `dunctl memory add|search|rm` (a child may add and search, at any
  `--scope` as the root; its session scope is the root's, and add a memory or a strategy; rm is the
  parent's: a child's rm is refused, and it tells its parent in its
  report. A child's `--kind constraint` is refused: constraints come from
  the user, and the child names the rule in its report). add is the memory tool's add; rm is its void, with the
  same required evidence (`--why`, `--source user|code`), and takes the id
  search prints (`memory:<name>`) or a note's file path (what recall shows).
  To correct a note: rm, then add.
- `read memory:<name>` (and `strategy:`, `constraint:`) reads an item.
- Recall: the default set's proactive search over the notes only (no docs
  server, no code index), its notices worded for read and dunctl.
- The standing list of important items, at the root's prompt end, and one
  line naming the commands (the root's; a child's is shorter: add and
  search, "you cannot remove notes", ~75 tokens). A child gets no standing
  list: it costs ~64 tokens plus ~10 per item (up to 12) on every child,
  children are short and scoped, and with nothing listed recall surfaces
  the important items by relevance (it skips only the ones a list shows).
- A note a child adds carries `by: child <session> step <N>` in its
  frontmatter and the tag `from-child`, so the parent reviews them
  (`dunctl memory search from-child`) and rm's the wrong ones. Notes are
  added one at a time per process: two children adding the same `--name`
  at once both save, the second under `<name>-<hash of its text>` (a
  strategy or constraint name taken is refused, as for the root).
- `/remember` forks forced to bash (the turn's own tool set, so the prefix
  stays cached) and runs only a plain `dunctl memory add` from it. A
  `dunctl memory add` through bash counts as a memory call for the memory
  triggers.

Cost (len/4): the command line is 288 bytes (~72 tokens); the standing
list is 255 bytes (~64 tokens) with one item, ~10 tokens per further item
(up to `memory.ImportantCap`). Without a RagLink, nothing is added.

### Session info

Carl (2026-11-30): "dunctl should be able to find details about other root
sessions, owned backgrounded bash, parent session. root sessions are
different than agents here". Read only (`sessionctl.go`):

- `dunctl session` (`show`): id; root, a step's child ("works step
  <S>#<N>"), or a spawned child ("child of <up> (dunctl session
  parent)"); dund's name, busy/idle, last activity and task; workspace and
  branch; profile, model, effort; how many background jobs run (`dunctl
  bash ls` lists them) and how many children it spawned (dund's rows whose
  `spawned_by` it is; `dunctl agent ls`).
- `dunctl session parent`: for a spawned child, its spawner's dund row
  (`parent <id> · root · <name> · <state> · <task>`) and what this session
  is to it: `you: its child on step <S>#<N>`, `… on <key>` (a subject), or
  `… on a brief`. A root says it has none.
- `dunctl agent ls`: this session's children: a step's children it waits
  on, then each dund row whose `spawned_by` is this session (6f),
  `child <name> (<id>) · <state> · <task> · dunctl msg <id> reaches it`.
- `dunctl sessions`: dund's peer list (the one dun_list used; `Peers`, live
  sessions only), without the asker's own row, listeners (`dun msg`) and
  sessions another principal owns and shared (`PeerSession.Shared`, new):
  name, id, idle/busy, last activity (`PeerSession.LastActive`, new: the
  transcript's mtime, else dund's last touch), workspace, task. A message
  goes with `dunctl msg` (Messages). A spawned child (a row with a
  session in `spawned_by`) is not a root session and is not in it: `agent
  ls` and `q <root>?depth=all` list children.
- `dunctl q '<address>'`: what the address reaches (docs/notes/
  coordinators-and-asks.md "The address"; peer op `query`,
  `plansvc.Query`). dund scans the person's plans (`PlansOf`) and asks.
  A session's address (a step's: its plan's session) prints its chain
  first, always: `up: <parent> › … › <root> › you`, from each session's
  `spawned_by` (increment 6a). `?depth=N` follows containment N levels
  (`all`: every level, to the bound, 16): an ask's steps, a session's
  plan's steps and its children (sessions whose `spawned_by` it is), a
  delegated step's owner's plan's steps. A session with no plan is a node
  too. `&depsDepth=N` follows needs N levels from each node reached. One
  line per node (address · state · title), then one per edge; `--json`
  gives `{address, chain, nodes, edges}`. Any session, a child's too.
- **The root's whole-system summary** (Carl: "We frequently want to talk
  to a root session about what's going on in the whole system"; 6f):
  `dunctl q <root>?depth=all`. Each session node carries its facts
  (`proto.SessionFacts`, dund `sessionFacts`), read from dund's session as
  it is now:

  ```
  <id> · <plan title> · <run> · <work> · $<spent>
    asks ask:<id> <question>
    report: <first line of its last report>
  ```

  run: `queued` (waiting for a slot), `busy`, `asking`, `idle` (no turn:
  its engine is up, or has none and its next message starts it), `done` (a
  child whose work ended, or that reported and gave its slot back),
  `stopped` (the person's Stop or Stop all stopped it; until 2026-12-29 any
  session with no engine read `stopped`).
  work: `step <S>#<N>`, `subject <key>`, `brief`; none for a root. asks:
  the open asks it raised. spent: what its engine last reported. report:
  its last settle report to its spawner, first line, 200 runes; dund keeps
  it in memory only, so a dund restart clears it. A step's own state
  (todo, doing, done) is its step node's.

Without dund there is no name, state or session list. None of it is in
the system prompt; `dunctl --help` lists it.

### Stopping, restarting, archiving and deleting sessions

Carl (2026-12-17): a session was wedged on a lost `dunctl ask`, and the
way out was grep, ps and kill; then "So many idle": some thirty engines
nobody followed, and "why can't we control them with dun sessions?". One
grammar: select sessions, then act (`cmd/dun/sessionsact.go`). Engines are
stopped through dund, never by pid.

A selection is session ids, unique id prefixes or "title words" (every
word in its title or last request; several matches list the candidates
and exit 2), `--here` (this folder's), `--all`, `--idle`, `--older D`.

- `dun session <sel> restart`: dund stops the engine with the engine's
  own `stop` (`proto.RestartEngine`), kills it if it has not exited after
  `stopGrace` (10s), and starts it again at once on the same flags and
  conversation, whatever it was doing. A question open in a replayable
  call (ask_user, an in-process `dunctl ask`) is suspended by the stop
  and asked again by the new engine with the same ask id (`replay.go`);
  its answer is the call's result. Clients stay attached: the log is the
  session's, and the new engine's history comes as `HistoryRestart`. A
  sub-agent's session runs in its parent's engine and is refused.
  A killed engine whose output stays open (a process it started outside
  its group holds it) has its output closed by dund after another
  `stopGrace`; the stop waits for the session's reader to end. A killed
  process that does not exit (stuck in the kernel: a hung NFS or FUSE
  mount) gets one more `stopGrace`; then the stop goes on. dund closing,
  the reader drops its exit writes when the process does exit, so nothing
  of the engine writes after Close. Otherwise they run then: the session
  ends and an owner's plan slot is given back, late.
  Gap: a reader stuck inside an event's handler (not in Wait) past that
  bound can still write after Close.
- **dund's writes to an engine go through one writer** per engine
  (`internal/dund/enginewriter.go`). A send puts the command on its
  queue, under the session's mu, and returns; only the writer writes
  the engine's input. So an engine that does not read (a full pipe)
  blocks no sender and no stop: the stop puts its `stop` line, then
  kills after `stopGrace`, and the kill breaks the pipe. Once
  `engWriterCap` (256) lines wait, a send is refused ("the engine is
  not reading its input"), logged once until one goes again. Lines go in
  the order put.
  A send that succeeded means the line is queued, as a write into the
  pipe meant before: neither says the engine read it. An engine that
  ends with lines queued is the same as one that ends with them in its
  pipe: they are lost, and the engine's end (`EngineState`) resets the
  session's activity. A line the writer cannot write is logged with its
  kind and undoes its marks (the idle rule's), under mu and only while
  its engine is still the session's: a late failure of the last engine
  leaves the next one's marks alone. A queued command pushed to an
  engine without CapPull (flushQueued) that the writer fails, at once or
  late, goes back to the head of the queue, once, for the next engine.
  Once a stop has put its `stop` line, a message, an answer, a loop
  firing, a peer's message or dund's notice would go after it and be
  lost. It is saved instead (`enqueue`): an item in the queue, in the
  registry before the send returns, the person's ahead. The engine's
  exit kicks the plans loop to start the next one for it (exited), which pulls it,
  or is pushed it at its Ready; an answer goes to the question it asks
  again. A control is the running engine's alone and is not saved. An
  AgentCmd tell is refused ("tell is gone"): no engine runs an
  in-process child since 6e.
  An upgrade's Detach first closes every adoptable session's input: a
  send from then on is refused ("dund is restarting: the command was not
  sent"), never shown sent and lost with the engine handed on (the next
  dund replays nothing of this one's memory). Each detach then waits for
  what was put before to be written, at most `stopGrace`; a line still
  queued then was already answered sent, and is logged with its kind as
  it fails.
  Gap: on the engine link, the acks dund sends from its reader
  (`linkEngine.writeJSON`) still write on the reader's goroutine: an
  engine not reading its socket stalls dund's reading of it, though not
  the stop (Kill closes the socket).
- `dun session <sel> stop` (`proto.StopEngine`): the same stop; the
  conversation is kept and the question is asked when it next starts. It
  does not cascade: the sessions it spawned go on.
- **Stop all** (the desk's second layer of Stop, Carl 2026-12-17;
  docs/dun-acp.md "Stop all"): the engine's `stop-all` control
  (`harness.StopAll`, `internal/harness/stopall.go`) interrupts the turn,
  then kills every job still running (the ones the interrupt handed off
  and those still in their grace, each process group waited for), and
  ends the calls left (`EndCall`). A spawned child is its own engine:
  dund stops them (`stop-tree`, below), asked by the gateway's Stop all
  after this (docs/dun-acp.md "Stop all"). `stop-all`
  with `agent N` is refused: no child runs in this engine (6e). The
  engine stays up and the conversation goes on. The ends it causes are
  said as they always are (a killed job's notice), but as asides
  (`stopQuiet`): they ride the next turn and start none, so the model
  does not run again behind the person's Stop all.
- `dun session <sel> stop-tree [--json]` (`proto.StopTree`,
  `internal/dund/stoptree.go`): Stop all's sessions, every session under
  sel by SpawnedBy, every level. First each is marked stopped, as the
  budget's Stop marks a plan (`plan_paused: stopped`, kept in the
  registry): its queued commands dropped. Once all are marked they
  leave the queue together: a slot one gives back starts no sibling not
  yet marked. Marked, the
  queue starts none (StartOwner looks again under the session's lock), an
  engine's exit queues none again, a delivery waits in its queued
  commands, and a spawn under it is refused. The marking repeats until no
  unmarked session is under sel: a spawn registered before its spawner's
  mark is found, one after it is refused; sel itself refuses spawns while
  the stop runs. Then, deepest level first, each level at once: a running
  one's engine gets `stop-all` (its turn, commands, calls; dund waits for
  the answer, at most 1 min) and its engine is stopped. Answered with
  `proto.StopAllResult`: `agents` the ids of those that ran or waited,
  `jobs` and `calls` what their engines ended, `failed` what did not end.
  sel's own engine is not touched. The person's own message to a stopped
  session reaches it (its engine starts); for the queue and its spawns it
  stays stopped, as after the budget's Stop.
- `dun sessions stop <sel>`: those engines. `--idle`: every engine nothing
  needs (`session.needs`: a client following it, a turn, question, job or
  sub-agent, an /until run, a scheduled message, persist), every folder
  unless `--here`; dund decides, looking again at each
  (`proto.PruneEngines`). A spawned session idle counts: owning its plan
  keeps its engine for the queue, not for the person's `--idle`; its next
  message (a report, a tell) starts it again. `--here` or `--all` alone: every engine there,
  busy and asking ones kept unless named. With no selection it refuses:
  it never stops the machine by accident. `--prune` or `--archive` then
  takes the same sessions.
- **The cascade** (6c). A prune, an archive (here or the desk's Close…)
  and dund's forget take the sessions under the selected one by SpawnedBy,
  every level, each before its parent; the y/N and the desk's Close…
  list them (`[started by <id>]`; "Close “A” and the 2 sessions it started
  (B, C) because…"). An engine running in a named tree is stopped after
  the y/N: dund's `stop-tree` on the named session, then its own engine;
  the y/N says how many it stops. A child kept (its engine runs and it is
  not named, or work is open in it and it is not named) keeps its parent. An interrupt does not cascade:
  the parent's turn stops, its children's do not; nor does `dun session
  <id> stop`. Stop all does (`stop-tree`, above). A step's child is
  dismissed when its step is closed or dropped (Held children). An engine
  that exits is no event: dund continues the session at its next start, as
  any session.
- `dun sessions prune <sel>`: deletes saved sessions (no engine): every
  file named `<id>.*` beside the transcript, its saved output, its plan
  directory (`harness.SessionPaths`), and dund's record (`forget`).
  Without ids, `--older 30d` unless given. It cannot be undone.
- `dun sessions archive <sel>`: moves the same files to
  `~/.dun/sessions-archive/<date>/<project>/<id>/` with a `manifest.json`
  of where each came from; dund forgets it. `dun sessions restore <id>`
  puts them back (refused if a path exists again). `dun prune` lists the
  archive by day (sessions, size, their dates), asks, deletes it; it never
  touches anything outside the archive.
- A session with a question waiting or plan steps open is pruned or
  archived only when named, and the list says what is open. A session's
  own worktree goes with it only when clean and its branch merged
  (`WorktreeInfo.HoldsWork`); else it is kept and said.
- A terminal gets y/N ("deletes N sessions; this cannot be undone");
  `--yes` answers it and is needed off a terminal; `--dry-run` lists.

`dun sessions` shows busy, asking, running (an engine, idle) and saved (no
engine: dund's "stopped" and a file only are one to a person; `--json`
keeps them apart), and ends with a count of this folder's and every
folder's sessions and engines: "here: 3 (1 engine: 1 idle) · everywhere:
145 sessions, 31 engines running (1 busy, 30 idle) — dun sessions --all".

Why so many idle engines: an upgrade's restart leaves engines on the link
running and the next dund adopts them; one of the old build was moved to a
new engine at its next idle (`checkStale`), followed or not, so each update
started a fresh engine for every idle session the old dund had and gave it
a new idle clock (`idleStop`, 30 minutes). Now an adopted engine of
another build that nothing needs is stopped instead; its next client
starts it on the new build. A move a person asked for (`/upgrade now`, a
model move) still moves.

### Asking the user

`dunctl ask` (`internal/harness/askctl.go`) is ask_user's question from
bash: the root's goes to `Config.Ask`, the same `proto.Ask` (TUI ask panel,
web AskPanel, MCP `dun_answer`, ACP `session/request_permission` or an
elicitation form, text otherwise). One question per call: the next is
asked after this one's answer (docs/decisions.md "One choice list"). The
bash call waits and prints the answer: the picked option as written, one
line per pick with `--multi` (the clients join picks with ", "; dun splits
them back by the options, longest first), and words that match no option
marked `the person's own words (none of your options): …`. A skip, or an
empty answer, prints `the person skipped: decide yourself and say what you
decided` (exit 0). The checks are ask_user's (USER 2026-10-21): at least
two `--option`s and the one `--recommend`ed (with `--multi`, none or one;
two or more is refused, Carl 2026-12-12), each as written; a failed check
is exit 1 and the user sees nothing. `--option`, `--detail` and
`--recommend` repeat, each value whole (commas kept); a `--detail` is the
tradeoff of the `--option` right before it (`ctl.Param.Follows`).
`--closed` offers no row for the person's own words (a closed set: yes or
no). `--timeout <dur>` ends the wait: exit 0, "no answer in <dur>: the
person skipped: …", and an `answered` event (by `timeout`, value "(no
answer: the question timed out)") closes the question in every client.
With no `--timeout` the client waits a week (`ctl.AskWait`). A
non-interactive session has no one to ask: exit 1, decide yourself. A
round dun added (`autoRound`) refuses it, as it refused ask_user.

A plan owner a session spawned asks that session first (docs/asks.md
"Owner first"): dund keeps the ask (`plan_ask`) addressed to the spawner,
which is told `ask:<id>` and answers with `dunctl answer <id>` or
forwards it; the call prints at once, saying so, and the owner blocks the
steps that need the answer. A sub-agent's goes to its parent as a notice
(`dunctl msg <its address>` answers). The person spawned it, or no one did: it
asks the person, as above.

A message the person sends while the turn waits on their question
answers it (Carl 2026-12-18): the call prints "the person replied in the
chat: <their words>" (`harness.AskReplied`), whole, never split into
picks; the engine echoes the message and closes the question for every
client (`answered`, by `chat`). Before, it was queued for the turn's next
tool result, which the question held back, until `--timeout` or a week.
The first message only, text only, not a command; not dun's own questions
nor a form (cmd/dun `replyAsk`; docs/asks.md "Answering from the chat").

An ask is a briefing (Carl 2026-12-17, docs/asks.md "As built"): `--tldr`,
each option's `--pros`, `--cons` and `--risks` (after its `--option`; a
`--detail "pros: …; cons: …; risks: …"` maps onto them), `--why` and at
least one `--link` or `--file`; the refusal names what is missing. More
than 5 options, more than 3 picks, or options that are numbered items are
refused with the one-item form ("here is what I would do with each"). The
main agent of a session with a plan is refused outright, with the ask
step to add instead (`## N [!] … ask: … delegate: spawn`, done when "the
person decided"): the step's owner, a spawned session, researches, asks
with the briefing (its own turn waits), and closes its root with the
decision; the parent's step is then done with it, and the parent told.
`propose` is the same at the root. A session with no plan asks directly.
The briefing rides on the ask (`proto.Ask.Brief`, and `Owner`: the asking
session, its plan and step, the parent's session and step) and is kept
beside the owner's plan (`brief.json`).

In the desk an open question is also a live ask (docs/dun-acp.md "Plans
and asks in the desk"): a card in its session's chat and a row in the
Asks, answered from either, the first answer the one.

Two paths, one behaviour while dun runs:

- A bash command that is only `dunctl ask …` (no pipe, list, redirect,
  expansion, glob or second line: `askWords`) is answered in the
  engine (`withAsk`), no subprocess: bash's timeout and job hand-off do
  not apply, and the call is replayable (`replay.go`). A stop of the engine
  while it waits (dund's restart or upgrade, a model switch, `/exit`)
  suspends it; the next engine asks the same question again (same ask id
  and call id) and the answer is that bash call's result. dund treats it as
  any held question (`QuestionPending`): it does not hold the upgrade. An
  interrupt cancels it (the call's result says the user interrupted it).
  Clients are told the call as `ask_user` (`askClient`, events and
  history), so no bash row shows beside the question; a refused ask stays bash,
  live as in history: one with no one to ask, a main agent's in a session
  with a plan (the root rule), and one whose briefing is short (2026-12-18:
  these were told live as an ask_user that ended at once with the refusal).
  When the next engine does not ask it again (a message came first, or the
  question was not kept), the heal that answers it ("cut off by a
  restart") is told to the clients as the call's end, failed
  (`tellOrphanEnd`, any healed call): before 2026-12-18 it was not, and
  the desk showed the ask running for good with no question open (Carl).
- Any other form (`dunctl ask … && x`, inside a script) runs the binary,
  which calls the socket's `ask`: the same question, but not replayable.
  A stop while it waits ends it: dunctl exits 1 with "the ask was lost …
  ask again". bash's timeout applies (a long wait becomes a background job).

The prompt says to run it as the whole bash command. A sub-agent's
`dunctl ask` is a question to its parent (`step N: child K asks: …`, with
the options and the recommendation when given), as ask_parent was: the
child ends its turn and `dunctl msg <its address>` is the answer.

### Recap

`dunctl recap` is the recap tool's fold (Carl 2026-11-27: "Recap cues should
be handlable by a dun recap command similar to the agent and plan"): this
turn's work since the latest message, replaced by the summary (stdin, else
`--summary`), with each removed call left as a one-line stub. `--from`,
`--keep`, `--drop` are the tool's `from`, `keep`, `drop` (keep and drop are
comma lists). It acts on the caller's own context: a parent's token and a
child's both may use it (method `recap`, internal/harness/recapctl.go).

The fold is applied when the bash call that ran it returns, before that
call's result is stored (Carl: "The apply should happen at the bash call
result such that the result is in the compacted session"). The socket
call only checks and queues it. The session then reads [before the span]
[summary] [bash call] [bash result]; the result ends with the recap's
account (`[recap] Done — …`), and the next request is the folded one. The
UI gets the recap event, as for the tool. The recap cues
(docs/nudges.md: recap-repeat, recap-large, recap-window, whole-read) name
`dunctl recap` in place of the tool.

The prompt names it in the clipped-output line (2026-12-07,
i_1m99g3s3m9qw91121yv5f0 improvement 1): a session saw `dunctl recap` only
in the reactive recap-window note, after the window had filled, and asked for
it up front. The clause says when (output no longer needed verbatim fills the
context), what it does (this turn's calls become the summary and one-line
stubs) and the 8000-character cap, so the summary is not refused.

The socket refuses a summary over 8000 characters and a `--keep`/`--drop`
term over 200, saying to keep it short and put code and long notes in files
(2026-12-07, aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3). The summary is paid twice,
in the bash call that carries it and as the entry that replaces the span: a
Terminal-Bench recap whose stdin was 90k characters of notes and C sources
grew the window by twice that and kept every fold over budget. 8000 is the
after-fold note's cap on the ask, some 2-3k tokens, about what a fold writes
for a whole 96k window. Refused rather than clipped, so the model knows to
rewrite it; a term is a phrase matched against a call's arguments, and a
longer one is a note in the wrong place.

## Control socket

Each dun process opens one socket (`internal/ctl`), the root harness's:
`<socket root>/<session>/ctl.sock` (`ctl.SockDir`: `$XDG_RUNTIME_DIR/dun`,
else `$TMPDIR/dun-<uid>`, where it is the isolation tmp), else
`$DUN_HOME/run/<session>.sock` (dir 0700) when the first path is over 104
bytes or cannot be bound. Mode 0600. The isolation tmp is always
`$TMPDIR/dun-<uid>/<session>/` (`ctl.SessionDir`; docs/security.md
"Session sockets and saved output are this user's alone"): only the socket goes in
`$XDG_RUNTIME_DIR`. Under `--docker` a socket dir that is not the
isolation tmp is mounted read-only at its own path too.
A temp dir of up to 55 bytes (`ctl.MaxRunBase`) keeps the socket under
104 with the longest id; macOS's is 46. A reader that finds a socket by
session id (`dunctl`, `dun mcp`, mcpx's lookup: `ctl.SockPaths`) tries
each socket root, then the pre-v0.27 `$TMPDIR/dun-<session>/ctl.sock` (an
engine started before the upgrade; remove after v0.27.x), then
`$DUN_HOME/run`. Listen never removes a live socket (one a connect
reaches), nor a file that is not this user's socket. It works with no dund, with the engine
on stdio, and in the Harbor container. The engine link (`--listen`) is not
reused: it is one connection with a replay ring.

One JSON line request, one JSON line reply, one call per connection:

```
{"id": 1, "method": "plan.add", "token": "<hex>", "session": "<id>", "params": {…}}
{"id": 1, "result": {"text": "Added step 1 [ ] build."}}
{"id": 1, "error": {"message": "…"}}
```

Methods are namespaced: `plan.add`, `plan.start`, `plan.close`,
`plan.block`, `plan.drop`, `plan.show`, `plan.import`, `plan.result`,
`plan.reopen`, `agent.run`, `agent.tell`,
`agent.stop`, `ask`; `mcp.servers`, `mcp.tools`, `mcp.bindings` and
`mcp.call` are mcpx's (`mcpx-protocol.md`). A result for a reader is
`{"text": …}`. `internal/ctl` imports nothing of dun's, so another
binary can be its client.

A token (32 random bytes, hex) names a caller: a harness and its role. Every
harness of a process has one, given at its start and revoked at its
close; the root's is role `parent` (plan and agent operations), a child's is
`child` (`ask` only: no plan changes, no grandchildren). A request whose
`session` is not the token's is refused, as is an unknown or missing token.

bash's environment (`withExecEnv`): `DUN_SESSION`, `DUN_SESSION_ID`,
`DUN_CTL=<socket>`, `DUN_SESSION_TOKEN=<token>`, `DUN_PLAN=<plan file>`, and
mcpx's import paths ("MCP servers" above); on the host `PATH` begins
with `<isoTmp>/bin`, which holds only `dunctl`, a link to the running
binary (dun itself is not on the model's PATH). Under `--docker` the binary
(static) is mounted read-only as `/usr/local/bin/dunctl`
and the jobs dir and the plan dir read-write at their own paths (bash in
the container edits `$DUN_PLAN`); the isolation tmp is already mounted (read-only
is enough to connect), and the container runs as the host's uid:gid, so the
0600 socket is reachable (`Test_CLIThroughBash_Docker`). dund's own
sockets (`dund.sock`, `mcp.sock`, `$DUN_MCP_SOCK`) are not: a mount
whose source contains one's directory (a workspace of `$HOME`) gets a
tmpfs on that directory in the container
(`TestDockerExecMountsNoDundSocket`). A workspace that is such a
directory is shadowed whole.

## Jobs

A command still running after its timeout hands off as by default; the
notice gives its pid (process group) and `<temp>/dun-<uid>/jobs/<session>/N.out`
(stdout and stderr together, as the backends capture them) and, with
`stdin:true`, `N.in` (a FIFO: `echo … > N.in`). The model uses tail, kill and
echo, or `dunctl bash` (the notice names it). The job's end arrives as a notice.
The jobs dir is `jobs/<session>` in this user's private temp root
(`<temp>/dun-<uid>`, `/var/folders/…/T` on macOS; `ctl.TmpDir`), and read,
grep and list open it with no question, as they do the isolation tmp and
the plan dir; a sub-agent's open its ancestors' too (2026-12-07: a session
was asked for its own job's output). The pre-v0.27 `<temp>/dun-jobs/<session>`
is read too when it is this user's (`ctl.OwnLegacyDir`), until v0.27.x is
past.

`dunctl bash` (Carl, 2026-11-27; internal/harness/ls.go) works on the
caller's own jobs, from either token: a child sees its jobs, not its
parent's.

- `ls`: one line per job; the state is running, `exited N`, killed or
  `error (…)`:

      1 · pid 4321 · running · 12s · `make test` · out …/1.out · in …/1.in · monitor: end notice
- `kill N`: the jobs tool's kill (SIGTERM to the process group, SIGKILL
  after the grace). `--signal INT|HUP|KILL|QUIT|USR1|USR2|STOP|CONT` sends
  that one to the group instead (host jobs only). The end notice comes as
  usual, in the same result: the bash running `dunctl bash kill` is not handed
  off because the job ended.
- `monitor N`: the jobs tool's settings and nothing more: `--every`
  (every_secs: a report of new output at most this often, at least 60s, 0
  off), `--every-bytes` (every_bytes), `--mute on|off` (mute: no reports, no
  end notice, no heartbeat), `--match RE` (a notice when a complete output
  line matches the Go regex, carrying the line and the 2 lines before it;
  at most 30 an hour, apart from the reports' cap, until the person's next
  message), `--ignore RE` (lines it matches are noise: never a match, not
  context in a match notice, not in a report's +bytes/+lines, not the
  job's last line, and not output for how long the job has been quiet, so
  a server's health-check lines neither wake the model nor keep `dun run`
  waiting on a job that is otherwise quiet; the log and its totals keep
  them; a line not yet ended counts as output unless what there is of it
  already matches), `--heartbeat 10m` (the still-running reminder
  after this much silence, 1m to 60m, default `jobs.heartbeat` 5m; outside,
  clamped with a note; from the next reminder). Answers with the job's `ls`
  line, which shows the heartbeat. bash's `heartbeat: "10m"` sets it when the
  command becomes a job.

There is no `N.err`: see docs/decisions.md.

At most `jobs.max` (default 8; `DUN_JOBS_MAX`, `/limits jobs N`) background
jobs run per session (each sub-agent counts its own). A command that
outlives its wait while that many run is not handed off: it stays in the
foreground until it ends, a job ends (then it is handed off), or the turn
is interrupted, and its result ends with a `[jobs] it stayed in the
foreground …` line. Held, not refused: the command has already run, and a
refusal would kill its work.

## Notices

A child's report, a child's question, a job's end, a person's message: queued
and lifted into the next tool result (`liftQueued`), once each, in order;
never in the system prompt. When the turn has ended, the wake that a finish
always made starts the next turn with them.

### The inbox

(Carl 2026-12-17; `internal/harness/inbox.go`, docs/decisions.md "One
inbox a session".) Each session has one inbox, and everything told to it
from outside its own rounds goes there:

| Sender | Enters as | Form |
|---|---|---|
| A plan's change (Who is told, below), a running child's step changed under it | `Tell` (`TurnGate.Notice` for a child) | `[dun] <plan> step N: <event> by <who>` and the diff |
| Another agent's `dunctl msg`, a plan owner's report, `dun msg` from a shell | `PeerMessage`, from dund (a sub-agent: `AgentPeerMessage`) | `[dun] <who> says:`, the text, that it is not the user's, `Reply: dunctl msg <its address>` |
| dund on the service (an upgrade) or its plans | `ServiceNotice`, quiet or not | `[dun] <text>` |
| The person, typing or steering (`_session/steering`) while a turn runs | the turn gate (`SayAs`) | their words, a user message |
| A `/schedule` firing (`--to` included) | dund sends the person's message | `[scheduled …] <text>`, a user message |

The session reads it at its boundaries only: after the next tool result of
a running turn (dun's notices inside that result; the person's words as a
user message right after it, docs/acp.md "When dun delivers"), and at the
start of its next turn. A tool that waits (exec's grace, an agent wait)
returns early when a notice arrives or the person's message waits. exec
first gives its command 250 ms more (`handoverWait`): a command that ends
in it answers inline, so one whose own plan edit raised the notice (the
conductor's "every step is closed") does not become a background job.

dun's notices that the model has not read are one message: a new one joins
it, one identical to the last is left out. It wakes an idle session only
if one of them needs action (`Notice.Wake`); otherwise it waits for the
next turn that runs anyway and starts none. The session log has it once:
in the tool result that carried it, or as one notification entry at a
turn's start or end (the TUI shows a peer's message in it as a message
box). Background jobs' ends and dun's asides share the inbox and its
boundaries but keep their own labels (`[background]`, `[session]`, `[plan]`
…): they are the session's own machinery, not a sender's word.

Who may message whom is dund's (Messages, below); the inbox only
receives. On pull, each of dun's notices is an item when it is posted,
saved in the registry: a waking one starts the engine, a quiet one rides
the next work and starts nothing. On push (an engine without CapPull), a
session whose engine is not running has dun's notices stored in dund's
memory until it runs (`plansvc.Inbox`, one service notice then); a message starts it. A session the gateway runs for another ACP agent has them on
its next prompt.

### Messages

(Carl 2026-12-28: "we can send messages anywhere in the tree";
docs/notes/coordinators-and-asks.md increment 5; decisions.md "One
message verb".) A message is not a change: the receiver decides what to
do, and changes only what the one-dot rule lets it.

- **One verb**: `dunctl msg <address> "<words>"`, from any agent: a root,
  a plan owner, a sub-agent. The address is increment 2's grammar, a
  session's id, or its name (`dunctl sessions`); a child is a session
  (6f: no in-process `<session>.<n>`). Its parent, its children, its siblings, their children
  and another coordinator are all addresses.
- **One route**: the engine sends it to dund (peer op `msg`), and dund's `PeerSend` resolves the
  address as a scheduled message's target is resolved (`resolveSession`)
  and delivers it as the scheduler does (`session.send`): an engine not
  running is started for it; a plan owner waiting for a slot gets it with
  its slot. A legacy `S.n` child is refused (read-only).
  A plan owner's report to its spawner (`plan_report`) and `dun msg` from
  a shell deliver the same way.
- **Refused, with what it names**: an unknown address (the grammar is in
  the refusal), a step (`S#2`: message its plan's session), an ask (`ask:pa7`
  is answered with `dunctl answer`, or a message whose words name it),
  another host's (the gateway routes it), oneself. Without dund no message
  goes.
- **The receiver's words**: `[dun] <who> says:`, the text, that it is not
  the user's and cannot answer the user's question or grant a permission,
  and `Reply: dunctl msg <the sender's address> "…"`. A parent names its
  own child by what it does (`Step 3: child <id>`, a discussion of an
  ask); a child names its parent `Your parent (S)`.
- **Bounds**: 6 a minute per pair; 20 wakes an hour per pair; a reply to
  the message that woke its sender does not wake the sender while no
  person wrote in either (it rides the sender's next turn), unless it goes
  to the sender's own parent: a child's word to its parent always may wake
  it.

A spawned child's report is a message (its settle report, by dund's
PeerSend), not folded: `agents.notice_chars` and its fold of an
in-process child's reports went in 6g (a config.json that still names it
loads; `dun nudges` lists it as an unknown knob). The reports stay saved
(the step's `result:` file).

## Sub-agents

`dunctl agent run --step N` starts a spawned session on step N (increment
6d; docs/notes/coordinators-and-asks.md; harness stepchild.go). Its brief
is step N's section (title, fields, body) and what to report. It marks a
todo step `[>]` (its needs must be done). The engine sends dund the one
spawn request, as a brief's (below), with `step: <session>#N`; dund starts
the child in its queue (The queue) with `--step-of <session>#N`. The
child has the user's and the workspace's rules off unless the step says
`rules: workspace`, and the step's effort (its tier: Which model a step's
child runs on). With its rules off, a child whose workspace has rules
files (AGENTS.md, CLAUDE.md at its root; in a worktree, the worktree's) is
told so after its brief, with their paths, and to read them unless its
brief says otherwise (`rulesNotice`, Carl 2026-12-10). A step with
`isolation: worktree` asks dund for `--worktree`. One child per step. The
step shows `owner: child <id>` (its session id) while it works; `stop N`
clears it, and close, drop and reopen end it. dund stops the child when its
step is closed, dropped or gone, or its owner line names it no more, read
from the spawner's plan event (dund briefchild.go `stepChildSync`). Without
dund `--step` is refused in words, as `--brief` is (`dun -p` runs without
dund; starting it is proposed, not built: docs/notes/coordinators-and-asks.md
"6g"). Reached by `dunctl msg <id>`. Its report is its settle report
(below) with its run: tokens, rounds, reads, rereads, the files it read and
wrote, cost (`proto.StepReport`); the parent checks, records and joins it
(Plan hand-off and conductor).

`dunctl agent run --brief "…"` (or a brief on stdin) starts a spawned
session (increment 6c; docs/notes/coordinators-and-asks.md): dund starts
it, with an opaque id (as a plan owner's) and SpawnedBy the asking
session, in the asker's folder. The engine sends dund the one spawn
request (`plan_spawn`, `proto.PlanSpawnReq`): the brief, the model and
provider (`--tier`, `--model`), `--effort`, `--skill`, `--sandbox`,
`--budget` (its cost; none given, it has none of its own, not
`plans.budget`: its spend counts against its spawner's tree) and the rules. dund keeps the start settings on the
child's registry record (`child`) and passes them as flags at each start
(`--effort`, `--skill`, `--workspace-rules=off`), not in its args: an
older dund resumes it without them. The brief is its first message, with
the rules off and the rules notice (`rulesNotice`). `--step` and `--brief`
together, or neither, is refused; with no dund, `--brief` is refused in
words. Its report: when its turn ends, dund sends its spawner its last
reply as a message, by the one message verb (PeerSend): `<child> finished:
<its last reply>`, which wakes the spawner. An interrupted turn sends
none. A failed turn (an error ends it) sends `<child> ended its turn
without a report: its turn failed: <error>`; a step's child's goes as its
report with no reply (docs/plan-format.md "A turn that ends without a
report"). It is reached by `dunctl msg <id>`, listed by `dunctl q <session>?depth=1`,
`dunctl agent ls` and the session rows; `agent stop --child` is refused
(no child runs in the engine). No child runs in its parent's engine since
6e: an artifact chat and a discussion are spawned sessions too
(Discussions and artifact chats, below). `dunctl agent ls`: a line per step's child, `step 1 · child site:120000
(20261228-120000) · running · 42s · (no report yet) · dunctl msg …
reaches it` (`reported` after its report, with its first line), then a
line per other child from dund's rows (Session info). A step's
child's cost and rounds are not live: they arrive with its report.

### Discussions and artifact chats

(6e, 2026-12-29; dund `internal/dund/subject.go`, harness
`internal/harness/subject.go`; docs/decisions.md "Discussions and
artifact chats are spawned sessions".) Each is a session dund spawns:
an opaque id, SpawnedBy its spawner, its grant clamped (6b). The spawner
keys it by what it is of, its subject: a step id, `yours:<ya>`,
`item:<ref>`, `review:<hex>` (a discussion), or `artifact:<path>` (an
artifact chat).

- **One per key.** dund keeps one open child per (spawner, subject). A
  spawn with an open child's subject answers with that child (Started
  false); dund finds and spawns under one lock. `find` looks up only.
- **Its subject at start.** dund starts it with `--subject
  <spawner>#<key>`; the engine reads its key from it, not from a parent.
- **A discussion's brief** is its system prompt (`--brief-file`, a file
  beside its transcript). The person's first words (`say`) are its first
  message; with none (`dunctl discuss`, a review), dun's line `[dun] The
  person opened this chat.` It runs at its spawner's model and grant, its
  workspace's rules on, with `--no-exec` when its spawner has none (a
  review's host). It reads its spawner's session-scope paths after its
  own (a review keeps its host's read-only workspace).
- **Who owns what.** The discussion's session owns its transcript. Its
  turns are the person's and its own, in its chat; nobody else takes one.
  The spawner's engine owns the item (its plan step, proposal or ask):
  the discussion's revise, withdraw, interpret and a changed item file
  go to dund (peer op `subject_edit`), which sends the spawner's engine
  the control `subject-edit` and returns its answer (2 min at most). The
  spawner's engine makes the change on its plan and tells its own model
  (`<chat> revised your proposal, step 3, …`).
- **Its end.** The person's answer to the item ends it: the spawner sends
  `subject_end` with the end message, by the one message verb; the reply
  to it is its one report to the spawner (`<chat> finished: <reply>`);
  then dund stops its engine. Its other turns report nothing. A your ask
  archived or a review decided ends it with no message and no report.
  Its row and transcript stay; the key's next spawn starts a new one.
- **Its cap.** A discussion is in no queue: the person waits on it. It
  counts against `agents.discussions` (default 4, `DUN_AGENTS_DISCUSSIONS`,
  `nudges.agents.discussions`), not agents.max or plans.running. A fifth
  open one is refused: `this session has 4 discussions open
  (agents.discussions 4): one ends when the person answers or closes its
  item`.
- **An artifact chat** is a brief's child with a subject: its brief binds
  it to the file and carries the message. It is in the queue, against
  agents.max; at agents.max it is refused (it would not start now). Its
  turn's end reports to its spawner, as a brief's child's does. A second
  chat with the file is the first, told the message.
- **The cascade.** Archive and forget take discussions and artifact
  chats with their spawner, by SpawnedBy (The cascade rule, 6c).

**Report back** (Carl, 2026-11-27): the brief ends with `Report back: <the
step's report>`, or by default "what you changed (files), how you checked
done when (the command and its result), what is left or uncertain". The
child's last reply at its turn's end is its report: dun saves it to
`<session>.plan/<N>.report.md`, sets the step's `result:` to that (absolute) path,
and the parent gets `step N: child <name> (<id>) done after …: <the first 6
lines, at most 600 characters>`, `The whole report: <path>`, the step's done
when and how to close it. The parent checks and closes the step; dun never
closes a step from a report. Before a report goes to the model, dun runs
the step's done-when command (a shared tree only; a worktree's check is
the join's): on a failure it sends the child back by message with the
output, at most twice; then the report goes with the failure in it. A
child that asked this turn (`dunctl ask`) is not checked: its report is the
question. A report from a child its step no longer names is a plain
message.

### Sub-agents are sessions

(Carl 2026-12-17: "every sub-agent is a full, chattable session"; since
6e and 6f, docs/notes/coordinators-and-asks.md "Increment 6, in steps".)
A child is a session dund spawns: a step's (6d), a brief's (6c), a
discussion or an artifact chat (6e). No child runs in its parent's
engine.

- **Its parent is its row's `spawned_by`** (increment 6a): one parent
  field. `dunctl q <id>` prints the chain up from it.
- **A row plus attach** (6f). The TUI's /who, the desk and ACP list a
  child as any session's row and attach to it as to any session.
  `dunctl agent ls`, `session show` and `session parent` read dund's rows
  (`proto.PeerSession.SpawnedBy`).
- **Its brief only.** It gets the step's section, the plan's goal and the
  named needs, never its parent's memory or conversation (a memory with
  too much detail once poisoned sub-agents' tasks).
- **Budget.** `dunctl agent run --budget $X` is its budget in dund (The
  queue, Budgets): its subtree's spend against X.
- **Legacy `S.n`.** An older engine's in-process child is the session
  `S.n`, its transcript `S.sub<n>.jsonl` (`proto.ParseChildSession` reads
  the id's shape, the desk's `address.ts subOf`). dund opens it
  read-only: a message, an interrupt or a start is refused (dund
  legacychild.go `errLegacyChild`). An older engine's events tagged with a
  child's id are dropped. An older engine's agents event's busy list
  still holds an upgrade or a move until its children end (goes after
  v0.27.x). `dun sessions --json` writes `parent` only on an older
  engine's in-process child's row (`S.n`), for dun-acp v0.26.x (goes
  after v0.27.x); dund's rows carry no `parent` since 6g.

### Children that stop working

(USER 2026-12-01; `internal/harness/childmon.go`, docs/decisions.md
"Monitors, not a held prompt".) The parent's turn, and an ACP prompt, may
end while children work; these keep that honest.

- **A child's jobs are its own engine's** (6f): a job's end or its
  heartbeat starts the child's turn, as any session's.
- **A step's child reports at each turn's end** (6d): its report wakes
  the parent, which closes the step, sends it more, or stops it. There is
  no idle-with-its-step-open monitor (`agents.idle_open` is gone): the
  report is the wake. Its quiet reminder is no longer the parent's (it
  is a session of its own).
- **The plan says it.** In ACP a doing step a spawned child works reads
  `build (a child session works it)`, its entry's `_meta.dun.session` the
  child's id (the desk opens it from there). An older engine's
  in-process owner `child 2` reads `build (child 2)`.

### Plan go

(Carl, 2026-12-01; `internal/harness/go.go`.) Outside conduct nothing
starts a sub-agent but `dunctl agent run --step N` and `dunctl plan go`.
`go` takes the eligible steps, in plan order: a step with an effort (the
delegate signal), no child working or queued on it, and either todo with
its needs done, or the `[>]` step auto-advance gave the parent (`owner:
parent`) that the parent has not worked yet (dun chose it, not the model,
and at most one root round has passed since: the one that reads the notice,
which may be the one that calls go). A step the model started, or one dun
gave it longer ago, stays the parent's. Overlapping `files:` do not hold a
step back (Carl, 2026-12-01): go starts it and prints `Note: steps 3 and 5
both touch internal/x.go` per collision with a busy step or an earlier pick
(a step with no `files:` is no information, not a collision). The conductor
keeps its own rule (a step whose files overlap a busy step's waits); it does
not share this code. If no open step has `needs:` or `files:`, the plan says
nothing on what may run together: go keeps one child running, starts one,
and prints `started 1 sub-agent: the plan has no needs:/files: to order or
separate steps; raise with `dunctl plan set-agent-max <n>``. It starts at
most the free agents.max slots (it never queues) through the agent run path, then the plan settles
once (the parent's step handed off: the next ready step is its). Each line:
`step 4 · <title> · 2.5 → medium: <model>, effort high` (the step's effort,
the tier, its model and the level it asks for: the tier table below, with no
call choices), then the agent run answer; the steps left are
listed with why (`agents.max 2 reached`). `--dry`
prints the same list and starts nothing. Under conduct, go says conduct is
on and does nothing.

After every plan change outside conduct (a write, a bash edit, a verb), when
a todo step can go that the last such notice did not name, the next tool
result says ``[plan] steps 3, 5 can go to sub-agents; none runs them until
`dunctl plan go` (--dry: the list).`` A set that only shrank, or the same
set, says nothing; the parent's own step is named by the advance notice
instead. Off with `DUN_PLAN_HANDOFF=0`.

### One level, and limits

(Carl, 2026-11-28; `internal/harness/agentlimits.go`, docs/decisions.md
"One level of sub-agents; limits with defaults".)

- **May-spawn is a grant.** A session started by another (a plan owner,
  a delegated step's) may start sessions unless its spawner's grant
  withholds it: dund starts it with `--no-spawn` and refuses its
  `plan_spawn` (docs/security.md "Who enforces a grant"); its engine
  refuses `agent run`, discussions, artifact chats, loop fires, delegate
  and plan spawn in words.
- **One level.** An in-process child (an engine before 6e) did not start children or add steps. Its
  `dunctl agent run` and every parent verb are refused, and its plan file
  edit may change only its own step's details:
  "sub-agents are one level: … Propose the split as plan steps in your result
  (a title, effort and done when for each); your parent adds them to its
  plan file and runs them." Checked on the socket, in the default-profile run and in every
  spawn (`spawnAgentFor`, the legacy agent call), not only by the child's
  tool set. A child edits only the details of its own step (Refused edits).
- **agents.max** (default 4, Carl 2026-12-28; `DUN_AGENTS_MAX`, config
  `nudges.agents.max`, `/limits agents N`): a session's spawned children
  running at once (a step's, a brief's), in dund's queue (The queue): one
  past it waits there, its row `queued`. The engine queues nothing (6d):
  plan go, a loop's firing and the conductor start no step child past it
  (a step's child counts until its report), and an artifact chat past it
  is refused ("open the chat again when one finishes"). Discussions do
  not count against it: they have agents.discussions (Discussions and
  artifact chats). A tell that gives an idle child more work is not a
  spawn.
- **agents.budget** (default 0: none; `DUN_AGENTS_BUDGET`, `/limits budget
  N`): sub-agent tokens a session spends (the steps' children's reports);
  at it a spawn is refused with the count. Running children go on.
- `/limits` shows each limit in force and its source (default, file, env,
  session); `/limits <agents|jobs|budget|box> N` sets one for this
  session, `… default` reverts. `dun nudges set agents.max 4` / `dun nudges
  reset agents.max` save to config.json.

### Who is told

(Carl, 2026-12-17: "the subagent should be notified of the diff -- if the
session agents plan is modified it gets notified".) One rule routes every
change of a plan, in `plansvc.Route`, which both hosts call: every change
to a step goes to whoever works it, except the writer. A save's changes
are one notice for each one told. Every notice dun sends an agent has one
envelope, `[dun] <plan> step N: <event> by <who>`, then the diff (`- before`,
`+ now`) or the account; the desk shows it as dun's quiet line, not the
person's (a message that starts with a bracketed tag).

| Event | Who is told | How |
|---|---|---|
| A step a child works `[>]` changes, by anyone else; a need of it is reopened | the child | a step's spawned child: by the one message verb, until it reports; an in-process child: its inbox, while it runs; wakes: its contract changed |
| A step of the plan changes, by anyone but the session's own agent and dun (the person, a peer, a child's edit of its own step) | the plan's session agent | one notice a save; wakes for an open step it works, waits for its next turn for one a child works or one done or dropped |
| A delegated step's title, done when or body changes (`delegate: <owner>`) | the step's owner | the diff on its step 1, its contract; wakes |
| A plan owner reports, or its budget stops it | the originator | `plansvc.Report`; wakes |
| A step another plan needs closes, is dropped or reopened after use, by anyone (its own agent's file save included) | the dependent plan's session | XNeeds: the control that records it on the step, then one notice; wakes |
| A save leaves errors in the plan file at the turn's end | the session's agent | one notice with the errors, once for the same errors; wakes |
| An answer, a done-when result, another plan's word on a step | — | they arrive as their own messages, not as a change |

Notices that need action wake an idle agent: an answer, a need met or lost,
a contract change of a step it works, a budget event (`Notice.Wake`).
Informational ones, such as an edit of a step it is done with, wait for its
next turn and never start one. While a session is busy or asleep, its
notices are kept and are one message when they go, at its turn's end or
its wake: the gateway holds them (`plansvc.Inbox`) and sends one prompt
(an informational one rides the session's next prompt as one block);
dund sends them as one service notice, which wakes the engine only when one
needs action, and keeps a sleeping session's informational ones for its
next message; dun's engine puts them in the session's inbox (The inbox,
above), and a child's go into the child's. The writer is never told its own change: a child is not
told its own edit of its details, nor the `result:` line dun sets as its run
ends; the session's agent is not told its own save.

`/plan tell <step> <text>` (the person) reaches the child that works a plan
step (`owner: child <id>`), as it does an `agent:N` node's owner; with no
child it goes to the main session.


### Which model a step's child runs on

(USER 2026-12-01; `internal/harness/tier.go`, `effortscale.go`,
`internal/planfile/effort.go`.) Effort is one scale, N.F from 1.0 to 3.9:
N is the tier the child runs on (1 low, 2 medium, 3 high), F the thinking
level on that tier's model: `.0` thinking off (Carl 2026-12-09), `.1` its
lowest level and `.9` its highest. A model that cannot turn thinking off
takes `.0` as its lowest level, and `/effort`'s rows say so (`.0: low on m
(it cannot turn thinking off: .0 is its lowest level)`). It is the only
effort language of a step's `effort:`, `dunctl agent run --effort`, plan go and conduct. Words are named
points on it:

| word | point | word | point |
|---|---|---|---|
| `lowest` | 1.0 (off) | `highest` | 3.9 |
| `low` | 1.5 | `low-low`, `low-medium`, `low-high` | 1.1, 1.5, 1.9 |
| `medium` | 2.5 | `medium-low`, `medium-medium`, `medium-high` | 2.1, 2.5, 2.9 |
| `high` | 3.5 | `high-low`, `high-medium`, `high-high` | 3.1, 3.5, 3.9 |

`lowest` is off on the cheapest tier, as the role intent `lowest` (fold,
rescue, a tier's built-in) always was: none where the model can, else its
lowest level. `<tier>-low` is the tier's lowest thinking, `.1`.

A bare `1`, `2` or `3`, or no effort (the default tier: `default_tier`, else
medium), names no level: the child runs at the tier's default effort
(`tiers.<t>.effort`, else the child default's effort if set, else the
built-in: low the model's lowest, high `high`, medium the saved `/effort`
value's decimal). Anything else (`4`, `0.5`, `2.55`, `huge`) is refused, in the plan
file and by `dunctl`, with the scale's words. A provider level word
(`xhigh`, `minimal`, `none`) is no effort here: it is refused, pointing to
the scale. Provider levels stay internal: the ladder below, the clamp, logs,
`dun doctor`.

`.0` is off where the model can turn thinking off: agentkit's clamp keeps
none (a model the record knows nothing of can; one that refuses is learned
from its 400 and resent at its lowest level). `.1` to `.9` are spread over
the levels the tier's model takes: the ten decimals cut into one run per
level, the runs at the ends no shorter than the inner ones, `.0` then
taken by off. So a decimal above `.0` asks what it did before `.0` was
off; on a model that cannot turn thinking off, `.0` asks what `.1` does.

| levels the model takes | .0 | .1 | .2 | .3 | .4 | .5 | .6 | .7 | .8 | .9 |
|---|---|---|---|---|---|---|---|---|---|---|
| low medium high xhigh | off | low | low | medium | medium | high | high | xhigh | xhigh | xhigh |
| minimal … max (6) | off | minimal | low | low | medium | high | xhigh | xhigh | max | max |
| low medium high | off | low | low | low | medium | medium | high | high | high | high |

Off is agentkit's `llm.EffortNone`, written per dialect (agentkit
v0.49.0 `llm/reasoning.go`): OpenAI and a Messages-API shim
`reasoning_effort: "none"`; OpenRouter `reasoning: {enabled: false}`;
llama.cpp `chat_template_kwargs.enable_thinking: false` and
`reasoning_budget_tokens: 0`; Anthropic-compatible no `thinking` block. A
model whose record says it cannot (`reasoning.thinking_only`, OpenRouter's
`reasoning.mandatory`, a model list's `thinking_modes` with no off, a
learned 400 to none) is clamped to its lowest level.

The levels are agentkit's clamp over the model's capability record (minimal
… max, less the ones its dialect does not express). Until the record knows
a refused level, only low, medium, high, xhigh and the levels the record
has seen served count, so a guess never asks for max; after a refusal, the
levels the record says it takes. A model with no client that clamps uses
low, medium, high, xhigh. A level the endpoint refuses is learned from its
400 and resent one lower (agentkit). `dun doctor` prints each configured
tier's runs (`high scale 3.x: .0 off · .1-.2 low · …`); `dunctl plan go` prints a
step's point as tier, model and level (`2.5 → medium: m on gw, effort
high`).

A tier's default effort is the decimal alone, a string in config.json
(`"effort": ".5"`; `"0.5"` is read as it), set in `/model` with `e` on the
tier's row (`.0`, `.1`, `.3`, `.5`, `.7`, `.9`, then unset), which shows
the level it is on the model (`.7 (xhigh)`, `.0 (off)`). A provider word
there (the form before) is read as legacy and written as its decimal on the
next save (none, off, lowest `.0`; minimal, low `.1`; medium `.3`; high
`.5`; xhigh `.7`; max `.9`).

The tier's model comes from `config.json`'s `tiers` (`/model` edits them);
with none configured, a tier has no model and the child runs on the child
default (`facets.child`, `--child-model`, else the session's model), as
before tiers; a decimal is then on that model's ladder. Per field, the call
beats the step beats the config:

| field | call | step | config |
|---|---|---|---|
| tier | `--tier`, else `--effort`'s N | its effort's N | default tier |
| model | `--model` (`[provider/]model`) | the tier's | child default |
| effort | `--effort`'s F | its F | the tier's effort |

The parent's own `[>]` step sets its own level as a child's does: its
decimal on the session model's ladder (`high` 3.5 is `.5`; USER 2026-12-01,
the 2026-11-28 rule that kept `low`, `medium`, `high` as the model's lowest,
middle and highest is gone). The session's model is fixed for the session,
so the step's integer picks no model. A bare integer leaves the session's
level. The session's own `/effort` is the scale too (below). The step-up on a fail streak (nudge `effort-step-up`) raises the thinking
budget only, not the level; the tier is fixed at spawn. A tier that cannot run (provider logged
out, no tool support) falls back to the child default, said in the result.

### The main session's effort

(USER 2026-12-01, option b; `internal/harness/effort.go`, `effortscale.go`,
`cmd/dun/tiers.go`.) `/effort`, `facets.main.effort` and the ACP thinking
option take the same scale as a step: a value (`/effort 2.7`), a named point
(`/effort high` is 3.5), a bare integer, or `default` (nothing sent: the
server decides). It is kept as a number (`"level": "3.5"` in
`$DUN_HOME/effort.json`), so a stored word is never read as the provider
level of the same name. A provider level word (`xhigh`, `none`, `off`,
`minimal`, `max`) is refused with the scale's words, as for a child;
thinking off is `.0` (`/effort 1.0`, `lowest`; Carl 2026-12-09).

Main's effort picks a tier and a thinking level, as a child's does:

| field | rule |
|---|---|
| model | main's own model wins, from any layer: `--model`, `DUN_MODEL`, `facets.main` (what `/model main` saves), a `/model` or ACP Model switch (they restart the engine with `--model`). With none, the integer's tier's model (`tiers.<t>`, its provider's URL and key; a tier with no model or an unsaved provider: none, as before). |
| level | the decimal on main's model's ladder, as a child's (2.5 is `.5`). A bare integer is the tier's default effort on main's model (`tiers.<t>.effort`, else the built-in: low `lowest`, medium nothing sent, high `high`). `default` sends nothing. |
| value | `/effort` in this session > the saved `/effort` value > `facets.main.effort` > default |

The model is chosen when the engine starts. When main's model came from a
tier and `/effort` (or ACP Thinking) names another tier, the session
switches to that tier's model at its next idle: the engine asks dund
(`move_request`) to restart it on the same flags and conversation, so the
model, its window, caps, URL and key are resolved as at any start, and a
running turn, question, job or sub-agent ends first. The reply says
`now on <tier>: <model>, effort <level>`; ACP's Model and Thinking options
update from the new engine's settings. A tier with no model, or whose
provider is off, keeps the current model and the reply says so. A main with
a model of its own takes only the decimal. A child with no effort of its own takes the saved value's decimal
on its own model.

The `/effort` picker and the ACP thinking option list `default` and ten
points, each with its tier and the level it sends on the session's model:
`lowest` 1.0 (off), `low-low` 1.1, `low` 1.5, `low-high` 1.9, `medium-low`
2.1, `medium` 2.5, `medium-high` 2.9, `high-low` 3.1, `high` 3.5, `highest`
3.9 (high-high is highest). Another tier's off is typed: `/effort 2.0`. ACP's value is the point, its name the
word (`medium (2.5)`). `/status` shows the value, its word, and what it
sends (`2.5 (medium) · tier medium, .5: high on m`).

A value saved at `.0` before 2026-12-09 (effort.json, `facets.main.effort`,
`tiers.<t>.effort`) asked for the lowest thinking level; it is kept and now
turns thinking off. The first engine start after names each such value
once on stderr (`dun: effort .0 is thinking off now …: /effort 1.0,
tiers.low.effort .0`) and marks effort.json (`"scale": 2`), so it is said
once. Set `.1` for the lowest thinking.

A provider level saved before (effort.json, `facets.main.effort`) is
migrated: the integer is the session's tier (the tier whose model is main's,
else `default_tier`, else medium), the decimal the word's place on the
ladder, as a tier's legacy effort. effort.json is rewritten once at start
(said on stderr); config.json's `facets.main.effort` on load, written on the
next save. On the medium tier:

| saved | point |
|---|---|
| `none`, `off`, `lowest` | 2.0 (off) |
| `minimal`, `low` | 2.1 |
| `medium` | 2.3 |
| `high` | 2.5 |
| `xhigh` | 2.7 |
| `max` | 2.9 |
| `default` | default (kept) |

The tiers were named fast, work and think before 2026-12-01; the old names
were read as aliases until 2026-12-17 and are not now.

Carl's setup:

```json
"tiers": {
  "high":   {"provider": "neon",     "model": "<model>", "effort": ".5"},
  "medium": {"provider": "deepseek", "model": "<model>", "effort": ".5"},
  "low":    {"provider": "deepseek", "model": "<model>", "effort": ".0"}
}
```

A local Swift-27B behind corrallm is a bulk option: point `low` at its
provider and model instead.

## Auto-advance

(Carl, 2026-11-27; `internal/harness/advance.go`.) After every plan
change (an add, a status change, a hand-off, a stop, a kept write or bash
edit of the file), when the parent has no `[>]` step of its own, dun gives it
the next ready step: the first in plan order that is todo, has its needs
done and is not a child's (`planfile.Next`). It is marked `[>]` with `owner:
parent` through the same validated path as a `[>]` written in the file, and the model
hears it once, with its next tool result:

```
[plan] step 3 is now yours: <title> · effort: low
done when: <check>
Self-contained (clear done when, few files)? Hand it off: dunctl agent run --step 3. Otherwise work on it here.
```

A low or medium step with a done when leads with the hand-off; otherwise
(high, no effort) the last line is "Work on it here; hand off sub-steps if
they are self-contained." The first add of a plan is the first assignment.
Nothing ready while children work: `[plan] waiting on step N (child K);
nothing else is ready.` (said once per change). Child reports stay notices
and the parent closes their steps; dun never closes a step.

Stuck steps (`planfile.StuckSteps`), said once per change after every plan
change: a step whose need is dropped or blocked can never be ready —
`[plan] step N waits on dropped step M: change step N's needs: or drop it.`; a `[>]` step whose need was reopened (done to todo,
which taskgraph allows) — `[plan] child K works step N, but its need M was
reopened (todo): …`. With nothing ready and no child working, the notice is
`[plan] nothing is ready.` followed by those lines.

The model's choice wins: a `[>]` on M in the file takes M, and a step dun
gave goes back to todo; a step the model started is never moved off. The
step dun gave is the model's to work as it is. A hand-off (`dunctl agent run --step N` of the parent's step) frees
the parent, which then advances to the next ready step that does not need
the child's.

`DUN_PLAN_ADVANCE=0` (`false`, `off`, `no`) turns it off; Harbor passes it
through. The `handoff` knob of the `plan-advance` entry (`DUN_PLAN_HANDOFF`,
default 1) is the hand-off sentence: with `DUN_PLAN_HANDOFF=0` the notice for
a low or medium step omits "Hand it off: dunctl agent run --step N" and
recommends `here` (a control arm in which the main session executes every
step). Conduct is unaffected.

The plan check (planfile.Lint, docs/plan-format.md "Warnings") warns, never
refuses, at plan file writes and import: no done when, prose only,
vague, existence-only, marker or self-attested checks; each once per unchanged
step.

Done when is a `command` in backticks (single-quoted in bash, else the shell
runs it): the examples in the plan file's header show it,
and one prompt line says "a command in backticks that fails until the step is
done; test behaviour, not that a file exists". Self-written plans had none
(0 of 52 done-whens), so no close was ever checked.

When the main session closes a step (`[x]` in the file) and its done when
has a `command`, dun runs it as a conductor join does, records it (the step's
`check`, a `plan_step` `join` event with exit, ok and output tail), and a
failing check refuses the close: the step stays open and the answer says why
and to fix and close again, or block it. (Refused, not just warned: the
close is the model's claim that done when holds. A block (`[!]`) is the
way out of a check that cannot pass.) A step with no command, or with conduct
on (its join ran), is not checked again. Events: `plan_advance {step, recommend: handoff|here, text}` on
every assignment.

## Plan hand-off and conductor

(Carl, 2026-11-28; docs/plan-format.md has the format, the settings, the
result file and the events; `internal/harness/import.go`,
`conduct.go`.) A plan written outside the session is imported (`dun
--plan`, `dunctl plan import`, the control command `plan-import`), and its
result is written as JSON when the session ends. Every step a child works
is recorded: model, provider, tier, effort, tokens, the cost the gateway
reported (unknown when it reported none, never priced by dun), rounds, reads,
rereads, report, files changed, deviations; a `plan_step` event says each dispatch, run end, join, reopen
and block. The child's brief follows `DUN_SUB_CONTEXT` and asks for a
closing JSON block (`files_changed`, `deviations`).

A step's child is a spawned session (6d; the conductor moves with it,
not frozen). Its engine counts its own run (`--step-of`)
and its turn's end carries it (`proto.Done.Step`); dund sends it to the
parent with the child's last reply (`proto.StepReport`). The stats are the
report's: tokens, rounds, reads and rereads, files changed (the files it
wrote with `write`, the plan's `files:` it changed through bash, and its
JSON block's), cost. The bash ones: the child is given every step's
`files:` (`--step-files`) and stamps those files (size, mtime, sha256)
before and after each bash call; one whose content differs after the call
is a file it changed. Around each call, not from its start to its report:
in a shared tree a sibling child writes its own files meanwhile, and a
whole-run window would put those writes on this child. A long bash call
that overlaps a sibling's write of its own file still names that file.
Not seen: a background job's writes after its handoff, and a bash write
outside every step's `files:`. A brief's told file read while still
at its hash is a reread, counted at the report. Lost against the
in-process child: the live mid-run figures (a running child's reread
count, cost and rounds in `agent ls` and the result file); they arrive
with its report.

Conductor (`--conduct`, `DUN_CONDUCT=1`; the `conduct` entry of the nudge
registry, its knob `max` = `DUN_CONDUCT_MAX`): auto-advance gives no step to
the parent; every ready step goes to a spawned child (the `agent run --step`
path), whatever its `agent:` line (a delegated step is its owner's), and a `[>]` written on a todo step is refused (`EditOpts.NoStart`;
a blocked one is the parent's to decide). A child's report is joined in
stages (merge, conformance: done when's command and the files within
`files:`, deviations), and the report reaches the parent with the join;
the parent closes or reopens (a reopen ends the child and spawns a new one
with the reason). A close runs done when's check as it does without
conduct, unless the step's child's last report passed it (the check at
the report, which the join reuses): the check runs once per close, and a
close of a step no child reported on is checked. A child that has not reported, and a join in flight,
count as a child working for a driver with no person (`ChildrenRunning`).
The prompt has one more line, fixed for the session. The conductor reads
only the plan and the reports: it watches no tool call.

How many at once: `conduct.max` (`DUN_CONDUCT_MAX`, `--conduct` with a
count; default 1), clamped to `agents.max` (so `conduct.max` 5 with
`agents.max` 4 runs 4). The conductor dispatches only while fewer step
children than that have not reported, and children started by hand count
against the same limit; dund's queue bounds them again.

Parallel steps in one shared tree (Carl, 2026-11-28: "a project with two
modules, API and client: as soon as the stubs exist, both can be worked
on"): with `conduct.max` above 1 the conductor runs ready steps at once when
their `files:` do not overlap, and runs overlapping ones one after the other
(serialized, not refused). `files:` is the step's WRITE set: reads are free
("out of file reads are ok"), so a read outside it is never a deviation or a
conflict. Two entries overlap when one is the other or a directory above it
(`api/` and `api/x.go`); a glob is compared by its part before the first
wildcard, and a bare `*.go` overlaps everything. A step with no `files:`
writes anywhere, so it runs alone. A busy step is one with a child until
it is closed, dropped or stopped (a joined step waiting for the main
session's close still holds its files). The order comes from the plan, not
from watching the children. At a report, a write outside the step's
`files:` is a problem as before (conformance); one that lands in another
busy step's `files:` is a deviation for both: the report's notice names
the other step, the other step's run records it in its deviations, and
its child is sent, by the one message verb, `[conduct] re-read <file>:
step <N> wrote it, and it is in your step's files. …`. The write is seen
at the report, not as it happens. `dunctl agent run --step N` by hand is
warned, not refused, when its files overlap a busy step's ("Note: its
files overlap step 1's, worked now in the same tree").

Phase 2 (not built): `worktree` and `copy` isolation per dispatch (the
hook: `stepDispatch.iso`, `conductSpawnMode`, `joinMerge`), so overlapping
steps can run at once too; a merge conflict handed back as a reopen.

### A step's critic

(Carl 2026-12-29, docs/product.md F21; `internal/harness/critic.go`; the
field: docs/plan-format.md "Review by a critic".) A step with `review:
critic` adds one stage before the join: at its child's report, after
`checkBeforeDone` passed, `criticStart` holds the report and spawns a
critic (`PlanSpawnRequest` with no Step). The critic is in `kidsRunning`
until it answers, so it takes a slot of `agents.max` and keeps
`ChildrenRunning` up. Its settle message (`<critic> finished: …`) is taken
in `PeerMessageAs` by `criticReported`; the model does not read it as a
message. Its verdict, `criticDone`:

- pass, or no verdict: `stepJoin`, the report's rest (stats, the saved
  report, `crossWrite`, the join under conduct, the notice), with the
  verdict line;
- findings, rounds 1 and 2: the child is sent them by the one message
  verb (`criticBack`) and marked working; its next report goes through
  the check and a new critic;
- findings, round 3: `stepJoin` with the findings and "Decide: close the
  step, send it back, or drop it".

Each verdict is written on the step as `critic:` (dun's), which the
listing carries (`OpenPlanStep.Critic`) and the desk's step row shows
under the title. A verdict that comes after the step moved on (closed,
dropped, a new child) is dropped, with an aside. A critic that never
answers holds its slot, as a child that never reports does.

## A complete ask

(Carl 2026-12-29, docs/product.md F22; `internal/harness/completeask.go`;
docs/notes/complete-ask-and-critic.md.) One side call, kind `complete`,
on the session's side runner (`sideRunner`: `side_calls.complete`'s tier,
medium by default, else the session's model): `rewriteOnce`, the one rewrite call /rephrase uses too,
with `completeInstruction` and the workspace's flows (`docs/product.md`'s
`| F2 | … |` rows, when it has them). Its reply is `COMPLETE`, or
`MISSING: <parts>` and the rewrite under Goal, Flow, Constraints, Done
when, Out of scope, Ruled out, Open questions. A failed call or a reply in
neither form passes the words through. Off: nudge `complete-ask`
(`DUN_COMPLETE_ASK=0`).

- **The person's first ask** (cmd/dun `turn` calls `CompleteAsk` before
  the turn): a root session (dund's row has no spawner), interactive, not
  a step's child, a discussion or an owner, with dund, no plan steps and
  no person message yet, more than 2 words and no slash. COMPLETE: the
  turn runs on their words. MISSING: dun writes the rewrite and their
  words to `<plan dir>/ask-rewrite.md` and sets the plan's goal to the
  rewrite's Goal.
- **Work starts at once on the rewrite** (product.md's Goal: "The person is
  brought in only for judgment, with the context and a recommendation").
  The turn runs on the rewrite, and the person sees one line, a
  notification: "Working from a completed brief: <parts> filled in. Reply
  to change it. (<the file>)". It is a decision made for them; no record of
  those exists yet (F13), so the line and the file are its record.
- **A reply changes the brief.** Their next message that starts a turn
  (not a `[…]` notice) is appended to the file under "Changed by the
  person", and the turn reads it as the brief's change. Later messages run
  as typed. A message sent while the first turn runs reaches the agent
  mid-turn (the turn gate), as any message does, and is not written to the
  file.
- **Only a blocking question holds.** The check marks at most one open
  question `BLOCKING: <question> | <option> | <option> | recommend:
  <option>`, where a wrong guess wastes the work. Then no model turn runs:
  the main agent's own ask node (`askNode`) asks that one question, its
  options and recommendation (fewer than 2 options: a question in their
  words, the recommendation in `why:`), `see:` the file. The answer closes
  the node (a call node: `AnswerCommands`); `PlanAnswered` records it
  (`askRewriteAnswered`), and the wake's turn runs on the rewrite with
  "The person's answer: …". dund's plan-answer runs off the input reader,
  so the wake can come first: then its own words are the answer, and the
  record that lands after is ignored. A message typed while the question
  waits answers it, and its ask step is dropped.
- **The record** is `<plan dir>/ask-rewrite.json` (asked, accepted,
  running, started), so a restarted engine goes on; once started, no
  message is checked again.
- **A brief to a child** (`agent run --brief`): `briefGaps` runs the call
  before the spawn. MISSING refuses it: `agent run --brief: the brief is
  missing: done-when, files. …`, to the parent, never the person. The same
  brief sent again spawns (the hash of the last refused brief). A step's
  child gets no call: its brief is built from a validated step, whose title
  and done when are required.
- **Cost:** one side call per first ask and per new brief; none per step,
  per later message, or per brief sent again. The added latency is the
  side model's one round-trip plus dun's own work: on a canned runner (no
  network; load 16 on a 24-thread box) 10 ms for a COMPLETE ask, 35 ms for
  a MISSING one (the goal edit, two files), 61 ms for a blocking one (and
  the ask to dund)
  (docs/notes/complete-ask-and-critic.md "Latency").

## Intake

(Carl 2026-12-29, docs/product.md F19; `internal/harness/intake.go`;
docs/notes/intake.md.) A message to a root session (the gate of "A complete
ask", but any message, not only the first) whose first word is `intake` is
a meeting's notes. The rest of its first line names the meeting.

- **The list call**, kind `intake` (`side_calls.intake`, tier medium):
  `rewriteOnce` with `intakeInstruction`, the person's open asks
  (`dunctl asks ls --all`), the folders of their sessions, and the notes.
  One line an obligation: `<kind> <target> | <title> | done when: <check>`;
  kinds `extend`, `refine` (an open ask's id), `new`, `investigate` (a
  folder). dun sets each owner (an ask's root session; this session for
  a folder) and marks a line that cannot start `fix: <why>`. No model turn
  runs; the person sees "Intake: N obligations from <meeting>, listed for
  you to fix and approve (<file>)". A failed call runs the turn on the
  notes as typed.
- **The list** is `<session dir>/intake-<n>.md` and a step, `Intake:
  <meeting>`, `[!]` blocked by you: an approve ask (`doc:` the file) and
  the step's raw artifact (`artifact:`). dund's ask roots include the
  session directory. A Your asks `meeting` record is made with it.
- **An edit** of the file in the desk (Live's raw edit) reaches the engine
  as dund's notice "artifact intake-<n>.md edited by you": dun reads the
  file, sets each owner again, writes it back and asks again on the step.
  No model turn.
- **The approval** is the plan-answer control, never the wake (the wake
  runs no turn). An approve ask's answer from inside a session is refused,
  as a proposal's is. dund makes each line's act from the text the person
  approved (docs/notes/intake.md "On approval, dund makes the acts"):
  new and investigate lines become Your asks records `from` the meeting
  and children spawned in their folders, each with the brief under its
  line (the F22 check run before the ask); extend and refine become the
  target ask's refinement and a notice to its root. The step is done; the
  person sees one line: started, sent, not started and why. An approval
  dund made no acts of (an older dund) names it: update dund, then
  approve again.
- **Reject** drops the step; nothing starts.
- **Restart:** dund's, at its start: an act `recorded` with a child of
  its key is `started`; one with none starts then.
- **Cost:** one side call per list, one F22 call per new or investigate
  line, at the list.

## Spawned plan owners

(Carl 2026-12-16, aw4 i_1ma0rwrba00jpkcfb2j31h: many plans, each owned by
a session and driven to completion. The rules are `internal/plansvc`'s, the
owner layer both hosts run (decisions.md "Tasks: one package, two hosts",
then "One plan package, no tasks");
dund's host code is `internal/dund/planowners.go` and `planslots.go`, the
engine's `internal/harness/planspawn.go` and `cmd/dun/planspawn.go`.) One
plan per session stays the rule; what is new is starting a session for a
plan.

```
dunctl plan spawn <plan.md|-> [--folder DIR] [--model M] [--sandbox S] [--budget $] [--worktree]   the model's
/plan spawn <plan.md> [--folder DIR] [--model M] [--sandbox S] [--budget $] [--worktree]          the person's (any client: TUI, desk)
```

- **The spawn.** The engine checks the plan as `plan import` does (every
  problem at once, nothing spawned) and asks dund (peer op `plan_spawn`).
  dund registers the session on a transcript of its own in `--folder`
  (default: the spawner's workspace), with no engine yet, and queues for
  it what a person would send (`plansvc.StartCommands`): the control
  `plan-owner` (who spawned it, and its root for a delegated step; the owner
  keeps its root, not the spawner, in `<session>.owner.json`: dund's
  registry is the one spawner record), `plan-import` (the plan), `until`
  (`plan turns N`, N = 4 a step, 20 to 200) and a one-line kickoff
  (`[plan owner] Your plan is this session's ($DUN_PLAN): carry it out to
  completion.`). They go when it has a running slot (The queue, below).
  Spawning 16 at once is 16 registrations. No `--plan` flag: it stays in
  the registry's args, and a restart would import it again.
- **Its purpose is in its system prompt**, not only in the kickoff (Carl:
  compaction must not drop it). `plan-owner` gives the session a fixed
  section, set once at the spawn so the prompt's prefix stays
  cache-stable: `# You own this session's plan ($DUN_PLAN)` (or the step handed
  to it), then `plansvc.OwnerInstructions` (the strategies and
  the owner's part, the MCP server's instructions) in dunctl's words.
- **The originator** is recorded in dund's registry (`spawned_by`,
  `SessionSummary.SpawnedBy`): the spawning session's id, or `you` when
  the person typed `/plan spawn`. dund decides it, not the engine: the
  engine's `plan_spawn` says `person` for `/plan spawn`, and dund believes
  it only when a client outside any session sent that engine the control
  `plan spawn …` (one spawn per command; a client run from a session's
  shell does not count). Else the originator is the asking session.
- **It runs to completion.** `/until plan` keeps it starting turns until
  no step is ready or under way; the stall stop and the turn cap still
  apply. The owner closes its own steps (`[x]` in its plan file) when
  their checks pass, as any session does (Carl 2026-12-16, decisions.md
  "Plan owners close their own plans"): no originator confirms.
- **It tells the originator** (`plan_report`, `plansvc.Report` through the
  host's Waker), once each (keyed and kept in the sidecar, so a resumed
  engine does not repeat it): the plan done (every step done or dropped);
  a step blocked on someone (`blocked by` you, a name, anything not `step
  N` or `child N`; none given waits on the person unless a child owns the
  step); and its `/until` run stopped short (stall, turn cap, a failed
  turn; an interrupt is the person's, who is there). The delivery is
  dund's scheduler, an entry due now `--to` the originator: the message
  `[scheduled 14:02 from session <owner> for 14:02] [plan] done: <goal> ·
  5 of 5 steps closed` wakes an originator the idle reaper stopped, as
  `/schedule --to` would. No new channel. For the person nothing is sent:
  the owner's session shows the line, and the desk's Plans list shows it.
- **Its grant.** dund sets the owner's grant at the spawn: the sandbox
  asked (`--sandbox`), clamped to the spawner's grant (`grant.Clamp`;
  docs/security.md "Who enforces a grant"). A looser sandbox gets the
  spawner's, and the answer says so: `Its sandbox is balanced. Clamped to
  the spawner's grant: sandbox open would widen balanced: balanced.` The
  owner keeps the spawner's `--docker`, `--docker-network`, data policy
  and outbox, MCP servers and spawn right, never looser. It runs the
  spawner's `--model` and `--url` unless `--model` is given; another model
  runs at zero retention (the person's "use it without ZDR" was for the
  spawner's model). At each start dund clamps the grant again against the
  spawner's then, so narrowing a spawner narrows its owners at their next
  start. A sub-agent does not spawn owners; nor does a session whose
  grant withholds the spawn right (`--no-spawn`).
- **No cap on open plans.** An owner asleep is its files, not a process;
  what is capped is the owners running at once (the queue) and their
  spend (budgets). The old `agents.owners` (2 open owners per originator)
  is gone (decisions.md "Tasks: one package, two hosts").

## Delegated steps and tracked steps

(aw4 i_1ma11v0ca0qw7j866cyq3x; Carl 2026-12-17, decisions.md "One plan
package, no tasks". `internal/plansvc/root.go` and `track.go`,
`internal/harness/planspawn.go` delegateSpawn.) There is no task: `dunctl
task` and `/task` are gone, and `plan spawn` and a step's `delegate:`
cover them.

- **A delegated step** (`delegate: spawn` on step N in the plan file, with
  `agent:`, `budget:` and `folder:`): a new session owns the step, as a
  plan of its own (`plansvc.DelegatedPlan`): `# Plan: <title>`, one step
  `1` with the title, the done-when (default: the person approves the
  account of what was done) and the body. The owner may break it into
  steps (new sections in its plan file) and give step 1 their ids as
  its needs, so it closes last. The line then names the owner (`delegate: <owner>`), and
  step N needs the owner's step 1 ("Plans that need other plans" below).
  The step is checked first (it exists, it is open, the session has dund);
  an owner made whose need could not be added says so. A change of the
  step's title, done when or body then reaches the owner as its contract
  ("Who is told"). `delegate: task`, the word before, reads the same.
- **The root rule** (it was the task ratchet; docs/plan-format.md "The
  root rule"). In a plan someone handed over, a done-when that names no
  command closes on the person's approval only at the plan's root: the
  delegated step, or for a plan spawned whole the one step no other step
  needs. The close is refused (`plansvc.RootRule`, in the engine's
  `engineHost.Refuse`, and `plansvc.Service.Guard` for a gateway's plans)
  until the step's body holds the person's approval, an approve ask's
  answer (`Answer from you (asked …): you approved …`). The owner writes
  its account to a file and asks on step 1: `[!]`, `blocked by: you`, `ask: Is this done?`,
  `doc: account.md`. Deeper steps close on the owner's account.
- **Tracked steps.** A step with `track: <title>`, or a delegated one, is
  listed on its own: `plan_list`'s `OpenPlan.Tracked`, the desk's
  `tracked` rows on `/plans`, the gateway's `overview.md`. Each has its
  track title, status, whose move it is (you, someone, checking,
  scheduled, agent), its worker (the owner session, or the engine child
  that works it) and the tracked step it nests under, a delegated step's
  owner's under the delegated step (docs/plan-format.md "Tracked steps").
  The desk's "Tasks" heading is these.
- **No tools.** The plan MCP tools are gone (the file is the interface):
  an ACP agent reads `overview.md` in its session directory for the open
  plans, their tracked steps and the asks (`plansvc.OverviewMarkdown`),
  delegates a step with `delegate: spawn` in its plan file, and the person
  answers in the desk.

## Plans that need other plans

(aw4 i_1ma15cywx7m1s1tf57ae5z. Carl 2026-12-17: "We also need to make sure
that plans can depend on external plan nodes." `internal/planfile/xneeds.go`,
`internal/plansvc/xneeds.go`, `internal/harness/xneeds.go`, dund's
`planneeds.go`; the syntax in docs/plan-format.md "Needs on other plans".)

- **One host, one principal.** A need names a plan of the same dund and
  the same principal; it is resolved when it is added and refused when it
  names nothing there.
- **Met when the other step is done.** Until then the step waits on
  `"<plan title>" step 3`: not ready, never shown as waiting on the
  person; its siblings go on (auto-advance, conduct and `/until plan` pass
  it over, and a start of it is refused). A plan with nothing else to do
  waits on it as on a blocked step: its owner's run stops with "none
  ready", and it is not a plan that stopped short.
- **No watch, no turns while it waits.** The close is a plan event: when
  any session's plan changes, dund compares every need of that
  principal's plans with the step it names (`plansvc.XNeeds.Sync`), and a
  need whose state moved is told to its plan's engine, a control
  `plan-xneed` (the engine records the state; met adds the other step's
  account as a note, the way a join's "Note from step N" does), then a
  word through the scheduler, so the running queue admits the owner as
  for any delivery. Each move is delivered once (`plan-xneeds.json` in
  dund's dir). dund checks them all at start, for a move while it was
  down.
- **The ratchet.** The other step dropped, or its plan closed or deleted
  without it: the need is lost and the dependent step is blocked for a
  decision (`blocked by` the need, with the reason), its owner told: change
  its `needs:` or drop it. The other step
  reopened after the dependent used it: the need waits again, the owner is
  told, its own done steps stay done, and it decides. A met need stays met
  when its plan is deleted after.
- **Cycles** are checked on the union of the plans' graphs, when a need is
  written in a plan file, imported or spawned, and refused with
  the cycle named.
- **Where it is resolved.** The engine has no view of other plans; it asks
  dund (the peer op `plan_refs`, `harness.PlanRefsLink`). dun's own edit
  (`task create --for`) asks before it takes the plan's lock, so its
  answer refuses a bad need. A
  need written in the file, by bash, or in an imported plan is kept as
  written and resolved after, off the lock (the command reader that runs
  an import also reads dund's answers): a bad one is taken out with a
  word. dund resolves a spawned plan's needs before it makes the owner.
- **The other host.** The resolver is plansvc's, over small interfaces
  (`Plans`, and the Writer, Waker and State it already had); `plansvc.Refs`
  is what a plansvc.Service asks, so dun-acp's gateway hosts the same code
  over its MapStore (`plansvc.StorePlans`).
- **The desk.** The plan view shows such a need as a link to that plan
  (`waiting on "Write the parser" step 3`, or `lost …`); the Plans list
  says `waiting on <plan>`. Plain text only.

## The queue

(Carl 2026-12-16: "collect my obligations on slack, and end up with 16
tasks that need resolving". `plansvc.Queue`, dund's `planslots.go`.)

- **A slot is a running engine.** `plans.running` (4, docs/nudges.md)
  owners run at once, over every originator. A delivery to an owner with
  no running engine (its first commands, an answered ask, a scheduled or a
  peer's message) is kept in the session's queued commands, in the
  registry, and the owner waits; when a slot frees the waiting owners
  start oldest first, and each one's queued commands go in order. On
  push, the person's own word to an owner (a client's message) is never
  queued, nor is a session that is not an owner.
- **On pull, a slot is a turn** (`proto.CapPull` in the engine's hello or
  Ready; dund turns any engine it runs, a root's too, to pull with the
  control `next on`, never a flag; a client's engine stays on push;
  docs/notes/work-queue-pull.md). The
  engine asks for work (`proto.Next`); dund answers with one queued item,
  the grant for a turn of the engine's own (`own_wake`: a job's end), or
  not yet. The queue's held mark is the slot: decide sets it (the
  person's item at the head past the cap, OwnerNow.Person), and an engine adopted mid-turn after a restart
  holds it; the engine's next Next ends it. An idle engine
  in Next holds no slot and is not stopped for one; the yield rule is for
  push engines only. A Next names the last item the engine committed
  (`last`): dund drops that item then, not at the write, so a crash before
  the commit hands it again, and one after hands it never. An engine
  without the cap is pushed, as before, through a push cursor: an item
  stays queued until its line is written to the engine's pipe, then
  leaves it. Across a dund crash this is at-least-once: an item written
  in the window between the write and the registry save of its removal
  (one coalesced save, saveRegistrySoon) is pushed again by the next
  dund. Before, such an item was lost. A line written but not read
  before the engine exits is lost, as before. Push goes after v0.27.x. A session paused (its budget,
  Stop all), a discussion too, gets no answer until the person starts it
  again. Who waits for a slot is derived at each kick (OwnerNow.Owed: no
  engine and work queued, or a pull Next waiting with work; not paused,
  its last start not failed), so a pause lifted or a restart needs no
  resync. No turn waits on a session's answer: an ask addressed to a
  session returns at once (askNode), the asker's Next gives its slot
  back, and the asked session waits for a slot as any owner. Only an ask
  step's owner blocks, and it asks the person. Past the cap (the person's item), the latest come
  of the holders give their slots back at their next Next.
- **On pull, the person's message is an item** (a `p` work id), saved in
  the registry before the send returns, ahead of every item but the
  person's own earlier ones. It is handed at the next Next past the cap
  (the plans loop gives it a slot: OwnerNow.Person) and past a pause, as their word written straight in was; mid-turn
  it rides the turn (`next-due`). A failed save is the person's error,
  nothing kept; a failed start is not: the item stays queued, and the log
  shows the start's error (`start_failed`; the plans loop starts it). A root with no engine
  is started for the send, as before; a root paused (Stop all) is started only by the
  person's message. One rule decides whether the head item may go now
  (`owedNow`): the person's own, or any with no pause. The engine's end,
  its start, its Next and the push to an engine without CapPull
  (flushQueued) each ask it, so a message sent while Stop all's stop line
  is read starts the next engine when that one exits.
- **A send is saved; a failed start does not fail it** (decided
  2026-12-30, docs/product.md "A send is saved"; built in
  docs/notes/work-queue-pull.md "One start owner, write first",
  increment 1, built). The item stays queued, and the session's log
  shows the start error (an EngineState with its reason). Only a session
  that is gone (forgotten, deleted) refuses a send, and its sender is
  told. A control is no send to save: one to a session with no engine
  whose start fails is its sender's error (a deadline's switch then
  escalates). A client's engine that ended is no engine dund can start:
  a send to it is refused, as before.
- **One sender per queue after a restart.** resumeFlagged sends no copy
  of a session's queue: on pull its Next takes it; an engine without
  CapPull is pushed by flushQueued, which its Ready runs too. Two senders
  sent a loop's firing twice.
- **On pull, the person's answer is an item** for an engine that says
  CapAnswerItems: saved before the send returns, ahead of every item but
  the person's own, past the cap and a pause. The engine's turn waits on
  the question, so dund's next-due asks for it (a Mid Next). The call's
  result commits it; an answer to no open question commits by a mark
  line, and the session's log says it was not used ("already answered"
  for one that engine closed). An engine whose stop line is out is handed
  nothing: when it ends, what waits starts the next engine (a root now,
  an owner by the queue), which asks the question again and reads the
  answer. A stop that gives up on an engine still running says once in
  the log that the person's message waits until it ends. An engine with
  CapPull alone is pushed the answer, as before; one whose write fails
  goes back to the queue.
- **On pull, a notice is an item when it is posted.** A quiet one (a
  quiet ServiceNotice, a peer message with no wake) starts no engine and
  makes no owner owed a slot. An engine in its Next (not Mid) is handed it
  at once with no slot, an owner's too, and commits it with no turn; a
  paused one waits. Quiet items count in no idle rule: not the tree's
  settle (pullSettled, settleIdle), not the queue's idle. dund's own
  quiet note after a restart (a cut turn not continued, a restored
  question dismissed) starts a root to read it; an owner goes by the
  queue's wait, so one owed nothing else reads it with its next work; a
  paused session is not started (wakeToRead, mayStart).
- **A notice not sent goes back.** sendNotices puts the notices it took
  back in the inbox, ahead of any posted since, when the send fails (its
  engine did not start): they go with the next.
- **A session with items waiting is not dropped.** An engine's stop does
  not remove it (dropIfEmpty), and DeleteEmpty refuses. A forget, or a
  `dun -p` run's end, goes on: each peer message's sender outside the
  tree gets a waking notice that it was not read, or, for the item its
  engine was handed and had not committed (`handed`), that it was being
  read when the session was forgotten; the session's own items are
  dropped with it, in dund's log.
- **The folder lock counts work, not waits.** An owner holds its folder
  while it has a slot or a job or sub-agent of its own running; a turn
  ended waiting on another session holds none.
- **A discussion opens no discussion.** Discussions are outside the queue;
  one under another would have no bound.
- **agents.max per spawner** (default 4; Sub-agents, One level, and
  limits): a session's spawned sessions running at once (a step's
  children, a brief's). One over it waits:
  `It is queued: its spawner has 4 children running (agents.max 4); it
  starts when one finishes.` A spawn by the person counts against
  `plans.running` only. dund reads agents.max from config.json at each
  spawn and each slot freed.
- **The folder lock.** One working owner per folder: an owner whose folder
  has another owner running waits, unless one of the two works in a git
  worktree of its own (`--worktree`). A brief's child (a step's too) is
  exempt both ways: it works in its spawner's folder by design, and the
  spawner directs it; a step's child that dund stopped (its step left it)
  leaves the queue.
- **Events only.** A waiting session starts on an event: a slot given
  back (an engine stopped or exited, an owner idle under the yield rule), a
  spawn, a session forgotten. No timer starts anyone. A waiting session's
  row says `queued` (`proto.StateQueued`; the desk's "· queued").
- **The idle rule** (`plansvc.Activity.Idle`): an owner has nothing left
  to do by itself when no turn, question, job or sub-agent is under way,
  no message written to it is unread, nothing waits to reach it, and no
  `/until` run is under way (it is blocked, done, or its run stopped).
- **The yield rule.** An idle owner gives its slot back 3 s after its
  turn ends when another waits (`plansvc.DefaultYieldIdle`; dund stops its
  engine; the next delivery starts it again). The 3 s is the gap between a
  turn's end and the next one its `/until` run or a pending message
  starts: an owner mid-run is not stopped between two of its turns; with nobody waiting it runs on until the idle reaper, as any
  session. A paused owner always gives it back once idle.
- A restart finds the owners that were waiting (work queued, or a run
  owed its next turn) and queues them again, oldest session first.
- **dund.log** says each, one line, ids and caps only (no message text):
  `queue: <id> queued: <why>` (the cap or the folder; again when the why
  changes), `queue: <id> started from the queue`, `report: <from> -> <to>
  delivered`, `message: <from> -> <to> not woken: <why>`, `stop all:
  <root>: <n> stopped, <m> not ended`.

## Budgets

One budget (`internal/budget`; decisions.md "One budget"): **turns, wall
time and cost**, the same three for a session and for a plan. When one is
reached the run stops and reports back. A zero is no limit.

**A session's** is `/budget turns 20 time 45m cost $2` (any of them; `cost
off` clears one, `off` all; bare, each against what is used), kept in
`<session>.budget.json` (`harness/sessionbudget.go`). Each limit stops
the run through the path that did before, so each keeps what it did:

- **turns** caps a run dun drives itself: an `/until` run. `/until … turns
  N` is the same limit (an alias: `/budget turns` changes it, `turns off`
  drops it); an `/until` with no turns is capped by the budget's, else 20.
  Reached, the run stops with the turns as its reason.
- **time** is the session's deadline: `/limits deadline`, `--deadline` and
  `DUN_DEADLINE` are aliases. The model is told it, warned at 50/75/90%,
  and at it writes a status while calls stop running. Kept as a time, so a
  restarted engine (a plan owner dund starts again with the same
  `--deadline`) does not count it from zero.
- **cost** is the session's spend in USD as the gateway reports it, every
  model's: its side calls too (reported and estimated USD count together),
  and the sessions it spawned through dund (A tree's, below). A cost that crosses it stops the run, the budget the
  reason, said once per budget (a new budget re-arms it); every turn checks
  it before its first request. A resumed session's meter is seeded from
  the ledger, so its spend so far counts. `/context config --budget`, the
  per-model budget it folds in, is the cost of a session that sets none
  (saved with the model, as before).

**A plan's** is its spawn's `--budget` (or a delegated step's `budget:`):
a bare amount is the cost, as before (`$2`, `2.50`, `0` none), or `turns
40 time 2h cost $3`, any of them. Its cost is dund's plan budget (below);
its turns the owner's run's cap (`plan turns N`, else 4 a step, 20 to
200); its time the owner's `--deadline`.

**A tree's.** Every session's cost budget counts its tree, a root's
too: dund sums the reported spend of the session and every session under
it by SpawnedBy, from the sessions it has now (computed at each check,
never stored; `subtreeSpent`). At a spend it checks its tree's budgets up
the chain, the nearest first; the first one reached pauses that session
(as the plan's budget below) and refuses a new spawn under it:
`plan_spawn: the budget is spent by its tree …`. A brief's `--budget` is
its child's cost budget, the same check.

- **One owner per check.** dund checks a tree's spend; the engine checks
  only its own requests (its meter, above). Until 2026-12-29 a root's
  `/budget cost` was the engine's alone: its children's spend never
  reached it, and it kept spawning past it.
- **A root's budget** is its engine's cost budget (`/budget cost`, else
  the model's saved one), sent with each spend event
  (`proto.Spend.cost_budget`; a change sends one at once). A new one
  re-arms it: a root paused at its budget goes on when the new one is
  above its tree's spend. Its Add $X sets the engine's `/budget cost` to
  the new budget too.
- **`/budget`** says the tree's spend against the cost: its own, plus
  the sessions under it (dund's `tree_spend`), whose part it names.

**A sub-agent's** comes from its spawn: `dunctl agent run N --budget "time
20m cost $1"` (a bare amount is the cost). At its cost it is stopped; its
time is the sooner of its own and its parent's left less 10%. What it
spends counts toward its parent session's cost, and so its plan's. A
sub-agent has no turns budget: it runs until its step is done.

The plan's cost (`plansvc.Budget`, dund's `planslots.go` budgetTrip and
budgetAnswer):

- **The cost** is `--budget` or `plans.budget` ($2). The spend is the cost
  the gateway reports (`proto.Spend`); dun prices nothing itself.
- **It trips only on reported spend.** At the budget the plan pauses: its
  `/until` run is turned off (the turn in flight ends as usual), its
  deliveries wait, its engine gives its slot back once idle, and an ask
  goes to the person. A model that reports no cost cannot trip it: the
  plan's row says "spend unknown".
- **The ask** (dund's own, not a step's: `Budget`, step `budget`; no
  discussion) has three options: **Add $X** (the budget it was spawned
  with: the budget grows by it and the plan goes on), **Stop the plan** (it
  does no more work, its run ends, its steps stay as they are, and its
  originator is told), **Keep going this once** (it goes on until it next
  gives its slot back; past the budget, its next start asks again). Said
  after its slot went back for the pause (its engine paused at a Next, or
  stopped by the queue's yield, which may end after the answer), it is
  the next slot's.
- **The desk** shows a plan row's run in plain words after its progress:
  "queued", "paused" (or "stopped"), "spend unknown"; the spend against
  the budget in its tooltip.

## Asks on plan steps

(aw4 i_1ma0rwrba00jpkcfb2j31h item 3, i_1ma0ssd3ea1nmnc05gctdc items 1
and 3. The store and the answer's flow are `internal/plansvc/asks.go`;
`internal/harness/planask.go`, `internal/dund/planasks.go`,
`cmd/dun/planask.go`, `proto/planasks.go`.) A session that needs the
person on a plan step asks on the step, in the plan file, and keeps
working; it does not hold its turn as `dunctl ask` does. There is no
`dunctl plan ask` (docs/decisions.md "One way to change a plan"):

```
## 5 [!] Landing hero
reason: which hero
blocked by: you · ask: Landing hero: pick one · picks: hero-a.png, hero-b.png · why: …
```

- **Kinds**: the one ask's four (docs/decisions.md "One ask"), inferred
  when `kind:` is not given: `choose` (`options:`, `recommend:` one of
  them, and the person may also answer in their own words; or `picks:`,
  2 to 8 images, each one a real image; not both), `approve` (`doc:`,
  markdown or plain text, at most 256 KiB, read at the ask: the person
  approves or rejects it), else `clarify` (the person's words). A proposal
  is an approve with artifacts, made by `dunctl propose`, never written in
  the file. The words of before 2026-12-17
  still read: `answer` is a choose, `text` a plain clarify
  (`proto.AskKind`), in a plan's `kind:` field, from an older engine, and
  in a stored ask, which loads and answers as it did. `why:` is what the
  model weighed and what it recommends, shown with the ask so the person
  can judge it without the chat. The files must be under the session's
  workspace, its plan dir or its session directory (an intake list's
  file); dund checks again against what it knows of
  the session.
- **The save** is checked first: an ask whose material is wrong (one
  option, a recommend: that names none, a picks: of one image or a
  non-image, a doc: that is not text or is outside the folder) refuses
  the whole save, with the line, as the gateway's does. Once kept, dund
  keeps the ask (`planFileAsk`); when dund cannot keep it, the write's
  result says so and the step stays as written (saving it again retries).
- **dund keeps it** (`<dund dir>/plan-asks.json`, one ask per session and
  step, a new one replacing the old), with a copy of the session's
  transcript as it was at the ask (`asks/<id>.transcript.jsonl`, for a
  discussion, below). It lives while its step waits on it: the listing
  drops an ask whose session is gone or whose step is no longer `[!]`
  (closed, dropped, started again); forgetting the session drops its asks.
  It is the session's that asked: a card in that session's chat, and in
  the desk's Asks and on the phone, one ask on all three.
- **The answer** (the desk: `plan_answer`) is the person's, once, from
  whichever surface: they all post the same answer, the first takes the
  ask, and a second finds it gone (404), so it clears everywhere. dund
  sends the owner the control `plan-answer` (the engine appends `Answer
  from you (asked "…"): you chose "B".` to the step's notes, kept as dun's
  own paragraph, and sets the step back to `[ ]` when it is still `[!]`),
  then the message (one shape for every resolution, docs/asks.md "One
  wake for every resolution") `[dun] step N ("…") answered by you`, `you
  chose "B".`, `Step N is unblocked ([ ] todo): carry on with it.`
  (approved or rejected by you for an approval) through `session.send`, which
  starts an engine that is asleep. When either cannot be sent the ask is
  kept to answer again. Reject, on every kind, takes an optional reason:
  with one the owner revises and asks again; with none it drops the step's
  ask or finds another way (`you rejected …, with no reason`).
- **A proposal** (docs/plan-format.md "Proposals"): `dunctl propose`
  writes its step and dund keeps it as an approve ask with its artifacts,
  shown in the desk's Waiting on you among the asks. dund keeps the person's
  answer (`plan-asks.json` `decided`, 30 days) and answers the peer op
  `proposal_status` for the session that proposed it only; the approval
  binds the artifacts as proposed (a link's version, a text's hash). dund
  refuses an answer to a proposal or an approve ask (an approval is the
  person's: an intake list's, docs/notes/intake.md) from a client whose process, or an
  ancestor of it, has `DUN_SESSION_TOKEN` or `DUN_CTL` in its environment
  (SO_PEERCRED's pid, then `/proc`; on another OS it cannot tell). No
  engine answers an ask: there is no peer op for it.
- **Clarify** asks (`kind: clarify`) are answered with a reading, the
  person's own words, or a route: asking the requester or someone named
  keeps the step blocked by them (`blocked by`, `ready when` their reply)
  and tells the owner to ask them where they will read it.
- **A sub-agent writes no ask**: it edits only its own step's details, and
  the step and the person are its parent's. It asks its parent
  (`dunctl ask`) or reports the question in its result.

### Discussing an ask

(Carl 2026-12-17, the simplification pass: one ask, docs/decisions.md
"One ask".) Discussing an ask is talking to the session that asked, in
its own chat: the desk's Discuss opens it (the full view shows it beside
the document; the phone's Chat tab is it). The owner revises in its own
folder and asks again, which replaces the ask on that step: a new
version is a new ask, answered on what it shows.

There was a fork for this until 2026-12-17 (`plan_fork`: a session
forked from the owner's transcript at the ask, in a working copy, with
its own confinement and its own `dunctl plan answer`). It went with the
simplification: the owner's chat already is the conversation about the
ask, and the fork was a second session to keep, confine and answer
through. Its files under `<dund dir>/asks/` are left where they are (each
was a session's folder); dund no longer reads them, and a stored ask's
fork fields are ignored.

## Watches and artifacts

(aw4 i_1ma185xtk7tts6v1s18sft. `internal/planfile/living.go` for the
fields, `internal/plansvc/live.go` for the host's part, which dund
(`internal/dund/live.go`) and the gateway (`internal/acpgw/living.go`)
both run with no copy; docs/plan-format.md "Watches and artifacts" for
the syntax.) A watch and a living artifact are the same thing: a command,
a trigger, and its output kept. Each is an entry of the one trigger
engine (`internal/trigger`, docs/scheduling.md "One engine"), dund's and
the gateway's loops' own: a watch is a loop whose gate is its command and
whose action tells its worker; an artifact is a watch whose action
writes its file.

- **A watch** (`watch: <command>`, `every:`, `on change:`) is a detector
  for something outside the plan: CI, a reply, a deploy. The host runs it
  every interval (10m unless given; 10s at the least). Its output (stdout
  of a run that exits 0) is compared with the last; when it differs, the
  step's worker is told and woken: `[dun] <plan> step N: watch changed by
  dun`, then the on-change text, the command, and the output's tail. Its
  first run is the baseline and tells no one; a changed command is a new
  baseline. A watch on a step is the step's worker's (the plan's session
  agent, or the delegated step's owner while the step is open); a plan's
  own watch is the session agent's. Each run writes the watch's status
  line to its state.json: the output's first non-empty line (120 runes at
  most), or `check failed: <why>`. No model turn writes it; Your asks
  shows it on the ask whose step it is (`Live.StepWatch`).
- **A deadline** (`deadline:`, `warn:`, `on deadline:`, `fallback:`;
  docs/plan-format.md "Deadlines") is an entry of the same engine with no
  command: its instant is the warning, then the deadline. What ran is kept
  under `.runs/deadline-<step>/`, with the deadline it fired for, so a
  restart does not run it again. `escalate` is dund's own ask
  (`StepAsk.Deadline`, as a budget ask is): open while its step is, its
  answer dund's to apply (the switch, or the deadline moved by
  `plan-field`) and told to the owner. `alternate` is the control
  `plan-deadline` to the engine (`plansvc.SwitchToFallback`); the engine
  answers ok or refused with the reason, and dund reads it on the
  session's log, the request named by its rid. Refused or unanswered (the
  send or its start failed; no engine runs after the send; its
  EngineState says stopped, gave up or restarting; dund closed) escalates with the reason in the
  ask's why, whatever `on deadline` says. On the
  gateway neither hook is set: the owner is woken to do it.
- **An artifact** (`artifact: <file>`) is a file in the session
  directory. **Scripted** with `render: <command>`: the host reruns the
  command on its triggers (`on: plan change`, `every 10m`, `watch`, joined
  with commas) and writes its stdout to the file; the desk says the file
  is the script's and not edited by hand. **Raw** without render: the
  owner and the person both edit it. An edit by the person is a notice to
  the owner with the diff (a wake when the step is open); an edit by the
  owner is kept in the history as the owner's.
- **plan.mmd** is dun's own scripted artifact on every plan: a mermaid
  flowchart of the steps and their needs, cross-plan needs included,
  coloured by whom each waits on, drawn again at each plan change.
- **Runs** (`plansvc.ShellRunner`): `bash -c` in the plan's folder (the
  session's workspace), 60 s, then the process group is killed; output
  capped at 256 KiB (marked cut). Runs start no model turn; only a watch's
  change wakes its owner. The last 20 runs and edits are kept under
  `.runs/<key>/` in the session directory (`<n>.json`: when, how long, the
  exit, the error, stderr's tail, by whom and why; `<n>.out`: the output
  or the script then), with `state.json` (paused, failures, the last
  hash). Two failures in a row back the automatic triggers off (1m, 2m,
  4m … at most 6h; an interval never runs sooner than it is set); a
  success resets it. Pause stops the triggers; Poke runs it anyway. The
  clock, the backoff, pause and one run at a time (a trigger during a run
  makes one more after it; a run lasts from its gate's start to its
  action's end, so a Poke after the gate passed gets a run of its own,
  never the output from before it) are the engine's. A waited Poke always
  returns: with the run (ran, failed, or held back by its gate), or with
  why it did not run (its session in a turn: it runs at the turn's end;
  the item removed; dun stopping); the runner is
  `trigger.Shell`, the loops' gates' own.
- **They run unconfined, for now.** A watch or render runs as the
  session's user in its folder, with no approval asked, like a done-when
  check. The person's approval would come at every interval and teach
  them to click through it; the commands are read-only by intent and are
  written by the plan's owner, which can already run what it likes in its
  turn. Sandboxes (i_1ma0752xe41bskdabrzvcm) will confine them
  once enforced; until then, a watch is as trusted as its owner.
- **The person's edit of a script** (the desk's Edit script) writes the
  script's file when the command runs one in the folder (`./x.sh`, `bash
  tools/a.py`); else it edits the field in the plan. Either is recorded as
  the person's in the history and is a notice to the owner. In dund, the
  plan's edit reaches the engine as the control `plan-field`.

## Effort per request

The main role's effort is the parent's own `[>]` step's (the step it was
given or started; else its first doing step that no child works). A
step's point is its decimal on the model's own ladder (USER 2026-12-01; the
Carl 2026-11-28 rule, low the lowest level, medium the middle, high the
highest, is replaced by the scale's: `high` 3.5 is `.5`, `high-high` 3.9
the highest), from the capability record (the levels the model takes as
asked, once the record knows a refused level). The session's level (a
saved `/effort` value, facets.main) is its decimal the same way; the level
is then agentkit's clamp: a refused level goes to the nearest lower level
taken. agentkit (v0.44.3) learns a
refusal that lists the levels taken (llama.cpp's "supported levels: low,
medium, xhigh") and resends once, clamped; the next request maps the
step's word on the learned ladder. No such step (planning before the first add, waiting on
children): the session's level (a saved `/effort` value, facets.main, the
default); that is deliberate, planning is where thinking pays, and which
level is an eval arm's setting. A level set with `/effort` in this session
wins over all of it; a saved one from before is only the session's level
(before 2026-11-27 a saved level also turned step effort off, so Harbor's
effort.json made it inert). Step-up: after 2 failed tool results in a row,
the thinking budget one rung up (below), at most 4 rungs; back to none when
the step changes. It does not move the effort level (USER 2026-12-07:
raise the thinking, not the model's effort). Until then it climbed the
ladder of levels the model takes, and a fail streak sent max on every
request after it, while the level barely changes how long the model thinks
and the budget does. A child's base is its step's effort, set at spawn.

### Thinking budget

The effort word alone barely changes how long Qwen3.8 thinks (eval arm L3,
2026-11-27: a low step spent 9.4k output tokens in 2 requests), so a step
that is doing also sends a thinking budget (`reasoning_budget_tokens`, with
`reasoning_budget_message`): low 2048, medium 6144, high the request's
whole reserve (max_tokens less 4096, the answer's room after the cut).
Every budget is also at most a quarter of the context left (the window
less this request's prompt; USER 2026-12-07): with a 131k window, about
25k at a 30k prompt and 13k at an 80k one. A step-up's doubling stops
there, as high's reserve does.
`DUN_THINK_BUDGET="low=2048,medium=6144"` overrides (high too, by number).
A step-up raises the budget one word per rung. Outside a step
mode, the time is budgeted too (70% of reasoning tokens fell there): planning
(no step started yet) 6144, between steps (none doing, one started or done
before) 4096; `DUN_THINK_BUDGET="plan=6144,between=4096"`, 0 sends nothing.
A step doing with no effort word (the model's own steps, the current-ask
step, a child's decimal) is budgeted as planning is: plan's number, doubled
per step-up rung, at most the reserve. It used to go out with none, on the
reading that the endpoint caps it (corrallm injected at most 8192). basalt
injects none: in the v8 held-out run (2026-12-07) 610 of 2539 requests went
out unbudgeted, 37 of the 48 over 8k tokens were among them, and three
thought to the 32768 output cap and were cut with no answer.
Every budget is clamped to max_tokens less 4096. Probed
against corrallm 2026-11-27: a budget of 400 stopped thinking at 409
tokens, mid-word, the message appended, the think block closed and the full
answer after it. `internal/harness/thinkbudget.go`; every `request` event
carries the `thinkBudget` sent and its `thinkPhase` (step, plan, between).

#### Thinking outside a step

A step-up outside a step (no plan, or between steps) doubles the phase's
budget per rung, at most the reserve, which is what high gets in a step,
and at most a quarter of the context left: plan 6144, then 12288, 24576,
and the ceiling after that. Before 2026-12-05
it moved only the effort word, which the measurement above says barely
moves the thinking. The case that showed it was polyglot-c-py (
Qwen4-35B-A3B, saved medium, no plan, 2026-12-05). Failed results stepped
the word up to max, and every request still went out with 6144. The one
long think in its stuck stretch (round 247, right after a fold) was cut at
the budget mid-analysis. The model wrote "I need to stop this loop" and
then started a new one.

What the budget did NOT do there: it did not stop the thinking. Of 323
rounds, 7 thought at all. The other 316 sent 0 reasoning tokens against
a cap of 6144, alternating replies of 187 and 189 tokens. The stale
(legacy-profile) build on the same task sent `reasoning_effort=medium` with no
budget (corrallm's own cap, about 8.2k at most then), thought in 16 of 43
rounds, and failed the task too. A budget is a ceiling, and a model in a
rhythm of quick tool calls never gets near it. Replayed against the same
endpoint, the stuck context at effort max and budget 6144 gave a
0-reasoning, 189-token pgBA.c. With the near-loop note on the last result
(docs/nudges.md `near-loop`), it gave 993 tokens: "I'm stuck in a loop
testing the same file. Let me break out and think clearly." The reasoning
was in the reply's text, still not in its think block, and a different
experiment followed. So the medium mapping costs thinking on the rare long
thinks of hard tasks (6144 against the stale ~8.2k, and against the 24k
corrallm's backend allows). It is not why the run looped. The step-up
lifting the phase budget fixes the first. `near-loop` is what answers the
second.

One cause, now addressed and not yet measured: dun did not replay
reasoning (agentkit `ShaperPolicy.ReplayReasoning` was left at none).
Qwen-style chat templates render the turn's earlier assistant messages with
an empty think block, so inside one long tool loop the model's own history
showed it never thinking. On the same tasks Qwen4-35B-A3B on basalt thought
in 13% of dun's rounds and 74% of pi's, and pi sends each thinking block
back (2026-12-07). Since 2026-12-07 the turn's reasoning goes back within
its tool loop when the model's capability says so, and never across user
turns (docs/providers-and-cost.md "Reasoning replay within the turn").
`DUN_REPLAY_REASONING=turn|none` forces either arm for an A/B run. The
startup line `dun: reasoning replay within the turn: …` names the arm and
its source.

#### Deliberation in the reply

The same skipped think block has a second cost. Held-out runs v2, v7 and v8
(2026-12-07, 209 trials, 22.5k rounds; aw4 i_1m947a0bxegaphw0pbj789 item 3)
had 22 rounds whose reply text ran 8k to 96k chars before the call
("...Let me write it."), in 8 trials of write-compressor, polyglot-rust-c
and polyglot-c-py. None of the 22 streamed any reasoning. It was not a
budget cut: the 116 rounds that thought to their budget wrote 143 chars of
reply on average, and no round that thought wrote more than 4.3k. A bigger
budget does nothing for it. The working-out is not waste either:
write-compressor passed in all 6 trials that had it and in 5 of the 10
that did not. The waste is a reply that reaches the output cap before its
call: one reply ran to 32768 tokens and its write was cut off (5 minutes
lost), another used 28126 of 32768 (7 minutes). Each then sat in history
as one message of 94-97k chars, and a fold followed.

So dun stops a round whose reply has streamed half its output cap (by
content deltas, one token each on basalt) with no reasoning and no tool
call. The request is cancelled, so the server stops generating. The text is
kept as the reply, and the round runs again with a note: the working-out
is in context, do not repeat it, make the call it leads to. On
2026-12-07's runs the guard would have stopped 3 rounds, not the 19
shorter ones. It is the `reply-deliberation` cue (docs/nudges.md;
`DUN_REPLY_DELIBERATION_PCT`, 0 off). `internal/harness/deliberation.go`.

Effort follows the assignment (Carl: "when a task is assigned, thinking is
assumed, and when a handoff happens, the previous thinking is restored"):
assign (auto or start) saves the parent's level and takes the step's; a
hand-off runs the child at the step's level and restores the parent's; a
close, block or drop restores it; then an advance takes the next step's.
Every change is an engine event `effort {level, asked, source: step|restore|stepup|user,
step}` (level as sent, after the clamp; asked as asked: `{level:
"xhigh", asked: "high"}`), and every `request` event carries the
`effort` it was sent with.

## Rules switch

`DUN_WORKSPACE_RULES=0` leaves the workspace's rules files (AGENTS.md,
CLAUDE.md, their imports, project and session `/rules add`s) out, beside
`DUN_USER_RULES=0`. A sub-agent has both off unless its step says `rules:
workspace`. The root keeps the rules as configured.

## System prompt

The system prompt is its own (profiles.go `systemHead` +
`requests` + `systemTail`; the interactive root's `flowAsk` adds
the ask rule to `requests`; a spawned child's is a session's), adding
only the conductor line when conducting, the bash start-dir rule, the
clipped-output and recap line (`systemClip`), the memory and search
lines when on, the deadline line when set, the MCP servers, the
non-interactive line, `SystemNote` (`dun -p`'s answer delimiter) and the
rules block, then the standing notes (profiles.go `system`). 1877 bytes
for a non-interactive root at `/app` with no rules, memory, search,
deadline or tool servers (v8 text, 2026-12-08; 1223 when first measured,
against the default prompt's 2024 of the same config; tool definitions
then about 3830 bytes against 13055, with no tool servers on either
side); the plan rule
(2026-12-01: edit the file, close/drop/reopen by verb, `dunctl plan go`,
owner is dun's; 2026-12-17: the verbs went, the file is the one way) added 132; the recap clause (below) 240. It and write's
description say that output is capped per reply, so a large file is a
skeleton then `{old, new}` fills (Carl, 2026-11-27: a pilot write was cut
at the cap after 312 s).

The request line (Carl, 2026-12-05) replaced the standing research, plan,
execute order: the model judges each request itself. A question is
answered; a clarification or change of direction changes the work in
progress (the affected steps, whose agents are told); a task is done whole,
or, when it splits into parts that can each be checked on their own, written
as steps first. A step with an effort goes to an agent on `dunctl plan go`;
one with none is the root's. The order had every task planned (74 TB2
trials: 41 plans, mostly a 1-4 step restatement of the task; 3 used
`plan go`) and "Do small steps yourself" undoing it for small ones. The
plan's format, done-when rule and verbs moved to the plan file's header
(planfile.Header), read when planning. The standing skeleton-then-fill line
went too: the length-cut note gives it when a write is cut, naming the call
(overflow.go). The finish line keeps "remove builds, probes and scratch
files you made" and drops "build and test outside the directories the
result goes in" (with it: 5.1 /tmp writes a trial against pi's 0.9).

Built-in core v8 (2026-12-08, Carl: "we like the latest prompt"): the
request line cut to one sentence plus the plan rule; "your messages are your
memory between steps: when thinking settles something, state it in one
line"; read a file whole, once; batch related commands; a script refined and
rerun over steps repeated by hand; check each requirement the way it will be
used; leave the deliverable holding only what was asked for, keeping reusable
tooling out of its way. On the held set (14 tasks x 3, Qwen4-35B-A3B) it
scored 24-26/42 against v8b's 20/42 on the same tree, and 31/42 with
reasoning replay on (providers-and-cost.md). It was run as an override file
first.

Override without a build (prompt.go): a file replaces the fixed core
(persona, request line, finish line), first of `$DUN_PROMPT`, the
workspace's `.dun/prompt.md`, `$DUN_HOME/prompt.md`. What dun adds at run
time is still added after it. Harbor uploads the host file named by
`DUN_PROMPT`. The names before 2026-12-10 (`lean-prompt.md`,
`$DUN_LEAN_PROMPT`) are still read, after the new ones. The in-process
child's own core (`child-prompt.md`, `$DUN_CHILD_PROMPT`) went in 6g: a
spawned child reads the session's; a file left under that name is not
read.

An interactive root has the same request line plus one rule:
ask the user only before actions with external effects or when no option is
clearly better; otherwise start. When it asks, it recommends one option and
gives each option its tradeoff (pros, cons, risks) in a `--detail` (Carl
2026-12-12, the one choice list), one question per call, with `dunctl ask`
as the whole bash command ("Asking the user").
There is no confirm-the-approach step.

Wall-time budget (docs/nudges.md `deadline`): with `--deadline`,
`DUN_DEADLINE` or `/limits deadline` set, the prompt ends with a line that
names the budget <D> (a child's prompt too, with its own share). Unset: no
line.

## Harbor

`examples/harbor/dun_agent.py` passes `DUN_LEAN` and `DUN_WORKSPACE_RULES`
through, and `DUN_REPLAY_REASONING` for an A/B of reasoning replay, and the conduct and sub-agent settings. With `DUN_SEED_PLAN_DIR`
set it uploads `<dir>/<task>.md` and runs `--plan` with it; the result file
lands in the trial's agent logs (`plan.result.json`). Rebuild the bins (`make -C examples/harbor bin`) for a run.

## Not yet

- `N.err`: stderr is not split from stdout (`N.out` has both); the backends
  run every command on one combined pipe.
- A child's `step` is not in its saved record: a resumed child reports in
  the default form.
