# Plan format (for planners outside dun)

A plan written by another agent (a Claude Code session, a script, a seed
plan of an eval) that a dun session executes (Carl, 2026-11-28). It is the
format of the session's plan file (docs/sessions.md "Plan file"), parsed by
`internal/planfile` over agentkit's taskgraph. Extended for this hand-off
with three optional one-line fields, the step contract: `risks`, `files`,
`provides`; and one convention: a `backticked` command in `done when` is
the check dun runs.

## Hand it to dun

- `dun --plan plan.md` starts a session with it (TUI). `dun -p --plan
  plan.md` runs it headless; with no task the task is to carry out the
  plan. `dun --engine --plan plan.md` (dund, Harbor) the same.
- `dunctl plan import plan.md [--replace]` gives it to the running session
  (from its bash, or anywhere with `DUN_CTL` and `DUN_SESSION_TOKEN`).
  `-` or no file reads stdin.
- A dund client: `POST /api/v1/sessions/{id}/control` with `{"target":
  "plan-import", "action": "{\"text\": \"<plan>\", \"path\": \"<file>\",
  \"replace\": false}"}` (or `"action": "<a path the engine reads>"`).

Every problem is reported at once, each with its line, and nothing is
imported. A session whose plan has steps keeps it unless `--replace`
(`"replace": true`); a replace is refused while a sub-agent works a step.

## Syntax

```
# Plan: <goal, one line>

<optional notes: free Markdown before the first step (the preamble).
Research, constraints, links. A step's sub-agent gets them in the
step+notes context modes.>

## <id> [<box>] <title>
<field>: <value> · <field>: <value>
<field>: <value>

<optional body: free Markdown, the step's context>
```

- A step starts at a line `## <id> [<box>] <title>`: `##`, one space, an id
  with no spaces (dun's are 1, 2, 3…), one space, a box, one space, the
  title. Any other `##` line (`## Notes`) is part of a body.
- Box: `[ ]` todo, `[>]` doing, `[x]` done, `[!]` blocked, `[-]` dropped. A
  plan to execute has every step `[ ]`; a done one needs `account:`.
- Field lines follow the heading, up to the first blank line. ` · ` (space,
  U+00B7, space) joins several on one line. Keys are case-insensitive.
- The body runs to the next step heading. A fenced block in a body may hold
  `## ` lines.
- An HTML comment before the first step is ignored. In a session's plan
  file dun keeps one, `<!-- rev N: … -->`: the plan's revision; a whole
  text with an older one is refused where it would undo a step changed
  since (docs/sessions.md "Revisions"). A plan written outside dun has none.

## Fields

| field | required | value |
|---|---|---|
| `done when` | yes | the check that says the step is done. A `` `command` `` in it (the first backticked span) is what dun runs to check it: exit 0 passes. Prose only: the checker judges. |
| `effort` | no | `low`, `medium` or `high`: how hard the requests on it think (mapped onto the model's own levels: docs/sessions.md "Effort per request") |
| `time` | no | the owner's estimate, a duration (`20m`, `1h30m`; whole minutes read too): the step's time box. With none it gets box.default (30m). The box runs while the step does (`[>]`, or `[!]` with a watch) and is a check-in, not a kill: past it the owner reports to its parent, which gives more time (`dunctl plan box N 20m`), narrows the step or stops it (docs/nudges.md `box`). The clock (when it started, when its box ends) is dun's, in the store, not the file |
| `needs` | no | comma list of what it waits on: step ids of this plan, and `<session>#<step>`, another plan's step (below). It starts only when each is done |
| `risks` | no | one line: what could go wrong. A sub-agent on a step that needs this one gets it (step+notes) |
| `files` | no | comma list: the paths it may touch. `dir/` or `dir/**` is everything below dir; `*.md` any base name; `cmd/*/main.go` a glob (Go's `filepath.Match`). A child's changed file outside it is a deviation and the step does not conform |
| `provides` | no | comma list: what other steps rely on it for. An item that looks like a path (a `.` or `/`, no spaces) must exist when the step's work is joined; others are recorded |
| `report` | no | what the sub-agent's report must contain (default: files changed, how done when was checked, what is left) |
| `rules` | no | `workspace`: a sub-agent on it reads the workspace's rules files |
| `replaces` | no | the id of a step this one replaces |
| `account` | for `[x]` | how it was done |
| `reason` | for `[!]`, `[-]` | why |
| `blocked by` | no, for `[!]` | who or what it waits on: `you` (the person), a person's name, `step N`, `child N`. Only `you` shows it as waiting on the person. Also written `blocked_by` |
| `ready when` | no, for `[!]` | what unblocks it, one line. Also written `ready_when` |
| `agent` | no | `main` (the default: the main agent works it) or `sub` (a sub-agent: `dunctl plan go` hands it off). Under conductor mode it is not read: every ready step goes to a sub-agent. On a delegated step it names the owner's agent, not who works the step here (below) |
| `ask` | for `[!]` blocked by `you` | the question for the person: dun keeps it as an ask and shows it in the desk; their answer is written into the step's body by dun (`Answer from you …`), never by an agent. With `options` (comma list: a choice; `recommend` names one), `doc` (a file in the workspace to approve), `picks` (2 to 6 images to choose from) and `why` (one line). `blocked by: you` with no `ask` is refused |
| `delegate` | no | `spawn`: dun hands the step to a new session that owns it, as a plan of its own whose root is the step (its title, done when and body), and the step needs that root; the line then names the owner (`delegate: <session id>`, or `owner-N` on a gateway). A change of the step's title, done when or body reaches the owner as its contract. With `agent` (the owner's agent — on a gateway only: dun's owners are dun, so its own route refuses a delegated step naming any agent but dun's), `budget` (`$N`) and `folder`. A delegated step is tracked under its title (below). `task`, the word before tasks went, reads as `spawn` |
| `track` | no | a short title (40 characters at most, one line): the step is listed on its own in the overview, by whose move it is. Below, "Tracked steps" |
| `propose` | dun's | the step is a proposal (below, "Proposals"): its artifacts, `link <url> <version>` or `text [name]` items apart by `;`, each text a fenced block of the body in order. With `use` and `why`. Written by `dunctl propose` only: a file edit that makes, changes, closes or answers a proposal's step is refused |
| `kind` | no, with `ask` | `clarify`: the ask is an ambiguity in what was asked (below, "Clarify"). With `readings`, `recommend` and `decides` |
| `skills` | no | comma list of skill names (`dunctl skill ls`): a sub-agent on the step starts wearing them, their text in its instructions for the run (`dunctl plan go`, conduct, `dunctl agent run --step N`, as `--skill`); one that is unknown, off or the user's own is warned of, and a dispatch of the step is refused. Ignored when the main agent works it |
| `watch` | no | a command whose output changes when what it watches does; with `every` (an interval, `10m` by default, at least `10s`) and `on change` (what to do then: the owner is woken with it and the new output). Its first output line is the step's status line. Below, "Watches and artifacts" |
| `deadline` | no | when the step must be done: a time (`2026-12-30 17:00`, local; RFC3339 reads too) or a duration from when dun first saw the field (`4h`). With `warn` (a duration before it: the owner is woken), `on deadline` (`tell`, the default; `escalate`; `alternate`; a comma list) and `fallback` (the step `alternate` opens, `[!]` or `[-]` until then). Also written `on_deadline`. Below, "Deadlines" |
| `review` | no | `critic`, the one value: once the step's child reports and done when's check passed, a critic reads the change before the report reaches the parent (below, "Review by a critic") |
| `critic` | dun's | the latest critic verdict line (`pass (round 1)`, `2 findings, sent back (round 1)`), which the desk's step row shows. A model's edit of it is not refused; dun writes it again at the next verdict |
| `artifact` | no | a file in the session directory the step keeps: with `render` (a command whose output is the file) and `on` (`plan change`, `every <interval>`, `watch`, a comma list; `plan change` by default) it is scripted, else raw. Below |

`owner` and `result` are dun's (who works it; the report's path): leave them
out. `owner: parent` is a step dun gave the main agent (auto-advance), and
`owner: child <id>` one step's child works, a session dund spawned
(`<id>` opaque; a legacy `child N` reads as before). Neither says who a blocked step
waits on: `blocked by` does, and a blocked step with none waits on the
person unless dun gave it to the parent or a child owns it (Carl
2026-12-15: a parent's blocked step whose reason named someone else read
as waiting on you). A step dun gave the parent may still change its
`agent` line, to hand it to a sub-agent; one the model started keeps its
agent, effort and isolation until it ends. In a session's plan file a text that leaves out a dun value (result, a
done step's account, a child's owner line, a join's "Note from step N" in a
body) keeps it, and one that changes the result or a done step's account
is refused (docs/sessions.md "Dun's fields").

## Watches and artifacts

A watch and a living artifact are one piece: a command, a trigger, and
its output kept (Carl, 2026-12-17: living artifacts, "a visible mermaid
diagram" kept up to date as things change; "We just defined a scripted
one, but a raw one is editable"). `internal/planfile/living.go` reads and
checks them; the host runs them (`plansvc.Live`; docs/sessions.md
"Watches and artifacts").

```
## 3 [!] Wait for the release build
blocked by: CI · ready when: the build is green
watch: gh run list --workflow release --limit 1 · every: 5m
on change: when it is green, unblock this step and go on
artifact: build.md · render: ./scripts/build-status.sh · on: watch, every 1h
```

- `watch: <command>` runs in the plan's folder every `every:` (default
  10m). Its first run is the baseline; after that, when its output
  (stdout, exit 0) differs from the last, the plan's owner is woken with
  a notice holding `on change:` and the new output. A failing run is not a
  change.
- `artifact: <file>`: a path relative to the session directory
  (`~/.dun/acp/<agent>-<session>/`), no `..`, no part starting with a dot,
  not `plan.md`, `overview.md` or `plan.mmd`. One file, one artifact.
  - **scripted** (`render: <command>`): the host runs the command on its
    triggers and keeps its stdout in the file. `on: plan change` (any kept
    change of the plan; the default), `every <interval>`, `watch` (the
    output of the watch on the same step, or the plan's own watch, changed);
    combinable: `on: plan change, every 1h`. Not hand-editable: an edit of
    the file is overwritten by the next render, and the desk says so. Edit
    the script instead: a command naming a file in the plan's folder
    (`./render.sh`, `bash tools/x.sh`) is that file; one written inline is
    the field.
  - **raw** (no `render`): a plain file the owner and the person both edit.
    An edit the person makes in the desk is recorded and the owner is told.
- **The plan's own**: a line before the first step that starts with
  `artifact:` or `watch:` is an item of the plan, its fields joined on the
  line with ` · `: `artifact: status.md · render: ./status.sh · on: every
  15m`. A plan-level watch's runs are kept as `watch-1`, `watch-2`, in the
  order of the lines.
- **dun's own**: `plan.mmd`, the plan as a mermaid flowchart, is kept in
  every session directory with no field (below).

## Deadlines

A deadline is a step's, beside its watch (docs/notes/watch-and-deadline.md;
`internal/planfile/deadline.go`; the host's part is plansvc's
`deadline.go`).

```
## 3 [>] Wait for the release build
watch: gh run list --workflow release --limit 1 · every: 5m
deadline: 2026-12-30 17:00 · warn: 30m
on deadline: escalate, alternate · fallback: 4

## 4 [!] Build it by hand
blocked by: step 3 · reason: the fallback if step 3 misses its deadline
```

- `warn:` wakes the owner once, with the status and the time left.
- At the deadline, unasked: `tell` wakes the owner with the status;
  `escalate` is dund's ask for the person on the step (the status, the
  choices, a recommendation: switch to a named fallback, else give it 1h
  more); `alternate` drops the step (its reason says why), opens the
  fallback `[ ]` and moves what needed the step onto it. Both: the switch,
  then the ask, which says so.
- A step done or dropped first has no deadline: nothing runs. A changed
  deadline is a new one.
- Refused: a deadline on the plan's own line; `alternate` with no
  `fallback`; a fallback that is this step, is not in the plan, is done, or
  is `[ ]`/`[>]` while this step is open (it would start on its own).

**A watch follows the outcome** (docs/decisions.md "A watch follows the
outcome"). The step names what is wanted; its `watch:` is only the current
way of checking it. When the thing watched is replaced for the same outcome
(a rebased, split or reopened PR), the owner changes the command, notes why
in the step's body and tells the person in one line; a replacement that
changes the outcome is an ask (track the new one, or stop); one abandoned
with no successor is dropped with an account. Each change of a step's
watch command a save makes is kept beside the plan, not in it:
`.runs/step-<id>/retargets.json` in the session directory, the last 10
(from, to, when, and the step body's last paragraph then as the note).
The listing shows the latest (`retargeted`, below).

Problems are reported with the other fields' (`line 7: step 3 every
"soon" is not an interval …`): `every` or `on change` without `watch`,
`render` or `on` without `artifact`, `on` on a raw artifact, a trigger not
known, `on: watch` with no watch beside it, a file outside the directory or
dun's own.

### plan.mmd

The host writes `plan.mmd` after each change of the plan: `flowchart TD`,
a node per step (`3 · Wait for the release build`), an edge per need, a
node per other plan's step it needs (its plan's title and step), each
coloured by what it waits on:

| class | the step |
|---|---|
| `done` | done (dropped: `dropped`, dashed) |
| `you` | blocked on the person (`blocked by: you`, an ask) |
| `someone` | blocked by a person named: one word, not all capitals (`blocked by: alice`, `Bob`) |
| `something` | waiting on something: its needs not done, another plan's step, a blocker that is a thing (`blocked by: CI`, `step 2`) |
| `agent` | the agent's to move: ready, or being worked |

## Proposals

(Carl 2026-12-17: "propose an artifact for a use".) A proposal asks the
person to approve one or more artifacts for a use, in one call that does
not wait: `dunctl propose` (dun's engine) or the `propose` tool of
dun-acp's built-in server (an ACP agent). Each artifact is a real draft
(its link and its version there: a PR's head sha, a page's version, a hash
of a mail draft's text) or a text; the use says what will be done with
them, where and in reply to what; why is one line. It answers at once with
`{"id", "status": "pending"}`, and the texts together are at most 256 KiB.

The proposal is a step of its own, which dun writes:

```
## 4 [!] reply to Dana in #eng
reason: the person approves it
blocked by: you
ready when: the person answers the proposal
propose: link https://github.com/o/r/pull/12 3f2a9c1; text reply
use: reply to Dana in #eng, in the thread of "when does the beta open?"
why: she asked; Friday is in the launch plan
done when: the person answers the proposal

````text
Friday at noon, with the sign-ups the same day.
````
```

A text has an optional MIME type: `--mime` (the tools' `mime`), one
token, no parameters kept (`text/markdown`, `text/html`, `text/plain`).
With none given, dun takes it once from the name's extension (`.md`,
`.markdown` text/markdown; `.html`, `.htm` text/html; `.svg`
image/svg+xml; `.txt` text/plain; any other, none). It is the text
block's info string (`` ```text/markdown ``; `text` is none) and rides
with the text to the desk; a revise can change it. A link has none.
Give it when the text is not plain and its name does not end in its
extension: a PR description or a reply in Markdown is
`--mime text/markdown`.

A text shows in the desk by its type (`desk/src/artifact/kind.ts`): its
MIME type, else its name's extension, else sniffed. text/html is drawn
as a page in a sandboxed frame with no network, text/markdown is
rendered, image/svg+xml is an image; each has Source, the text as it is.
Any other type shows the text as it is. A text with neither a MIME type
nor an extension (an engine before mime) is drawn as Markdown when it
has Markdown structure: a heading line (`# x`), 2+ list lines in a row
(`- `, `* `, `1. `), a fenced block, a link `[x](y)` or `**bold**`; a
script (`#!`) is not. An HTML view of a proposal is `text page.html` or
`--mime text/html`, no server or browser (Carl 2026-12-27, 2026-12-28;
docs/decisions.md "Proposals show a text by its type", "A proposed text
carries its MIME type").

A plan with no steps gets the goal "Proposals". The person answers in the
desk (Waiting on you, or the session's chat):

- **Approve.** The step is done, and the owner is told the id and the
  artifacts, the texts word for word, to use exactly them, once.
- **Reject**, with a reason or none: the step is dropped; with a reason
  the owner revises and proposes again.
- **Discuss**: the session that asked, its chat, as for any ask.

Only the person approves. dun keeps their answer (dund, or dun-acp for an
ACP agent's session), and `dunctl propose --status <id>` (the
`proposal_status` tool) tells the session that proposed it: pending,
approved, rejected, or changed, when an artifact given with the query (the
draft's version now, the text now) is not the one approved. The message
that says approved can be imitated (a peer's message, a tool's output);
the status cannot. A file edit cannot make or move a proposal; a
sub-agent's `propose` goes to its parent, which forwards it with its own
`propose`; a plan owner's that a session spawned waits on that session
(docs/asks.md "Owner first"), which forwards it (`dunctl answer <id>
--forward`, the record staying the owner's) or rejects it, and never
approves it;
dund refuses an answer to a proposal from a process run inside a
session (one with `DUN_SESSION_TOKEN` in its environment, or descended
from one).

There was an `outbox:` field before (an outbox item, its own ask kind).
It is gone, and nothing reads it: plans have no migration.

## Ask steps

(Carl 2026-12-17, docs/asks.md.) A decision for the person, made by a
session with a plan, is a step its owner briefs them on, not a question
its main agent asks in its turn:

```
## 5 [!] Which parser
reason: the person decides; its owner briefs them
ask: Hand-written parser, or generated from the grammar?
delegate: spawn
done when: the person decided (the decision and why are in the step)
```

The steps that need the answer `needs: 5`. dun spawns its owner (the step's
body starts "The person must decide: …"); the owner researches, asks the
person with a briefing, talks it through with them, and closes its root
with the decision and why. Its root cannot close before the person has
answered (an `Answer from you` paragraph, dun's). Step 5 is then done with
"decided: <why>", the steps that need it are ready, and the main agent is
told. `dunctl ask` and `propose` by the main agent of a session with a
plan are refused with this form.

A kept ask the agent writes itself (`ask:` with no `delegate:`) may carry
its briefing: `tldr:` (the decision in a line or two) and `see:` (links
and files, apart by `,`), beside `options`, `recommend` and `why`. A
proposal's step has `tldr:` and `risks:`, from `propose`'s own (both
required there).

## Clarify

(Carl 2026-12-17: "Clarify can mean different things - is it the users
purview? Do they need to delegate it to someone external?") An ambiguity
in what was asked is first findable or not. Findable (in the code, the
docs, the history) means do not ask: find it. Otherwise it is an ask
with `kind: clarify`:

```
## 2 [!] Which flag
reason: "the flag" could be either
blocked by: you
ask: Rename --json, or add a second flag?
kind: clarify
readings: rename: --json becomes --format=json; add: --format beside --json
recommend: rename
decides: requester: Dana asked for it and owns the CLI
done when: the flag is settled
```

`readings` is `label: what it would do` items apart by `;` (two at least);
`recommend` names one; `decides` is whose call it is, `you`,
`requester` or a name, then one line of why. `decides: findable` is
refused. The desk offers every route whoever's call it is: decide it
yourself (a reading, or your own words), ask the requester, or ask
someone else (a name). Asking keeps the step blocked by them, with
`ready when` their reply, and the owner asks them where they will read
it. Deciding yourself a question that was the requester's is recorded
in the answer the owner gets ("the call was Dana's, you judged: you
decided it yourself").

## Validation

All of these are reported together, with lines (`line 9: step 3 is [x]
without "account:" — …`):

- ids unique and not empty; at least one step;
- every step has a title and `done when`;
- `needs` name other steps and form no cycle; a `<session>#<step>` item is
  well formed (the host checks the rest, below);
- `effort` is low, medium or high; `rules` is `workspace`;
- `skills` are not checked here (the parser does not know the session's
  skills): a Plan check warns of a bad one in the file, and a dispatch of
  its step is refused;
- done has an account, blocked and dropped a reason; `replaces` names a step;
- a heading or a field line not in this form.

## What a save may do

In a session's plan file every save is checked by one implementation,
`plansvc.CheckText` (`plansvc.CheckEdit(old, new []byte) []Problem` for a
tool with no session), the same one wherever the save comes from: the
gateway's watcher, dun's engine (its write tool, a bash edit), the
structure server (`plansvc.DocValidator`). Editing the file is the one way
to change a plan's content: there is no verb, slash form or tool that adds,
starts, closes, blocks, drops, reopens, re-needs or asks on a step
(docs/decisions.md "One way to change a plan"). A save applies whole
or not at all. Beyond the validation above it refuses: a close with no
account, an edit of a done step's account, a step deleted rather than
dropped, a dropped step brought back, a reopen past the cap, a cycle
(through other plans too), a step blocked by you with no `ask`, an answer
written by anyone but the person, an ask whose material is wrong (its
options, its document, its images), under conductor mode a start of a todo
step by the main session, and the changes that are dun's or a
sub-agent's to make (docs/sessions.md "Refused edits"). A close (`[x]`
with `account:`) runs the step's done-when check when the save applies,
under conductor mode too: a failing one leaves the step open, with the
output as a note in its body, while the rest of the save applies. A step
whose sub-agent's last report passed the check is not checked again.

## The contents block

dun keeps a block at the top of a session's plan file, between
`<!-- dun: contents … -->` and `<!-- /dun -->` (Carl, 2026-12-17: "So that
we could use a tool like structure to print out a table of contents."),
written again after each change it applies and each save it refuses. Edits
in it are ignored. It is the file's index: a table of the steps (id,
status, title, what it waits on, its lines in the file), then the ready
steps, the error count and the plan's revision, then each error with its
line. Read it first, then the sections you need by their lines; read it
again after a save.

```
<!-- dun: contents: dun keeps this block, and edits in it are ignored. Read it first, then each step you need by its lines. -->
| step | status | title | waiting on | lines |
|---|---|---|---|---|
| 1 | done | Add the JSON renderer |  | 18-23 |
| 2 | todo | Wire the flag | 1 | 24-28 |
| 3 | blocked | Pick the name | you (ask) | 29-36 |

ready: 2 · errors: 1 · rev 4
- line 30: step 3 is blocked by you with no ask: add ask: <the question> (options: …)
<!-- /dun -->
```

## Tracked steps

(Carl 2026-12-17, docs/notes/modes-plan-response.md: a conversation keeps
one plan; independent work is tracked steps, not new plans.
`internal/plansvc/track.go`.)

```
## 3 [ ] Fix the login redirect
track: Login
done when: `go test ./auth` passes
```

`track: <title>` lifts the step out: the overview lists it on its own,
under that title, by whose move it is. A delegated step (`delegate:`) is
tracked under its step title unless its `track:` names it. Agent work is
orthogonal: `delegate:` gives the step an owner session, `track:` only
lists it. The title is short (40 characters at most) and one line;
spaces in it fold to one.

Each tracked step's listing (dund's `plan_list`, the gateway's `/plans`,
`overview.md` beside an ACP agent's plan file) carries:

- its step, its track title and its status;
- **whose move it is** (`move`), as the overview groups them:
  - `you`: an ask is open on it, it is blocked on you, or it is blocked
    with no one named and no child works it;
  - `checking`: it has a `watch:`, which dun runs and wakes the owner on;
  - `someone`: blocked by someone named, or (not delegated) waiting on
    another plan's step;
  - `scheduled`: open, and its worker is idle with a message or a loop
    scheduled into it;
  - `agent`: the rest; the plan's session, a child or the owner works it.
  
  None once it is done or dropped.
- **its worker**: the session that works it (a delegated step's owner,
  else the plan's own session), and the engine child in it (`child 2`)
  when one works it;
- **its parent**, for nesting, as `<session>#<step>`: in its plan, the
  nearest tracked step that needs it (directly or through steps not
  tracked); a top tracked step of a delegated step's owner's plan nests
  under that delegated step. None: the top of its session's tree;
- **its watch** (`watch`), the command now, and **its retarget**
  (`retargeted: {from, to, at, note}`), that watch's latest change of
  command, when it made the watch it is now. overview.md says
  "retargeted from `<old command, cut to 40>`"; the desk shows the same as
  a quiet line under the step's row.

A delegated step's owner may retarget its own plan's watch and rename its
root, but never edits the delegating plan, so its row follows the owner
(`plansvc.NestTracked`): when the owner's root (step 1) is titled otherwise
than the delegated step, `title` is the root's and `was` the title the row
was tracked by; `watch` and `retargeted` are the root's watch, or with none
there the first open step's that has one.

## Who may change a plan (one dot)

A plan's steps are its owner's: the session whose plan it is (its id is
the owner's address). docs/product.md "One dot"; `plansvc.MayChange`.

- The owner changes them, and so does the session that launched the
  owner (its parent: dund's `SpawnedBy`, a gateway owner's `by`). Never a
  sibling, a grandparent or another coordinator.
- The person changes any plan.
- A need is a change of the waiter's own step: any step anywhere may be
  needed (`needs: <session>#<step>`), asking no one. The needed plan is
  read, not changed. That plan raises its low-priority step by its own
  rule (priority), not by the waiter's edit.
- Reading is never checked.
- A refused change keeps nothing. A plan file's save names each step it
  changed, at its line: `kid#1 is kid's, not sib's: you change only your
  own plan and your direct children's. Message kid with the change you
  need; your own step may wait on it (needs: kid#1)`.
- Every write of a gateway plan goes through `Service.Update`; dund's
  parent withdrawal of a child's proposal through `MayChange`. An engine
  changes only its own plan: its file, its socket's verbs, and the
  controls dund sends it (the person's answers and edits, a need's
  state, the spawner's first plan).
- A save of a plan file names no writer: it applies as the owner's. An
  in-process sub-agent's save changes only the step it works (Refused
  edits, docs/sessions.md), until increment 6 of
  docs/notes/coordinators-and-asks.md makes it a session of its own.

## The root rule

A plan someone handed over (`plan spawn`, or a step's `delegate:`) closes
its root on the person's word: a done-when that names no command closes
only once the person approved the owner's account (an approve ask's
answer in the step's body), and only at the plan's root. The root is the
step that was delegated, or for a plan spawned whole the one step no
other step needs (a plan with several such steps has no one goal step,
and none is held). Deeper steps close on their owner's account; a
backticked command is the close's check at any depth. A session's own
plan, which nobody handed it, has no root rule. (`plansvc.RootRule`; it
was the task ratchet.)

A session-spawned owner's ask goes to its spawner first (docs/asks.md
"Owner first"). A step whose ask waits on a session cannot close until it
answers, root or not; the ask store's record says so, not the step's
body (`plansvc.CloseRule`). Its `blocked by:` names who has the ask (the
spawner's name, `you` once forwarded to the person); dun rewrites it when
the ask moves. A root closes on its account's approval in
that record: the spawner's `dunctl answer <id> --approve`, or the
person's.

## Needs on other plans

`needs: 2, <session>#3` makes the step wait on step 3 of another plan as
well as on its own step 2 (aw4 i_1ma15cywx7m1s1tf57ae5z;
`internal/planfile/xneeds.go`, docs/sessions.md "Plans that need other
plans").

- `<session>#<step>` is the step's address (`proto.ParseAddress`;
  docs/notes/coordinators-and-asks.md "The address"): the plan's session
  id (the gateway's: `<agent>:<sid>`), then its step:
  `needs: 2, 20261217-150405#3`. No name, title slug
  or id tail (taken out 2026-12-28): `dunctl sessions` and `dunctl q`
  give ids. When the need is added the host checks it and writes it as
  its address (the old `dun#` prefix dropped). An id that names no plan,
  a step it does not have, a dropped step, the plan itself, an `@host`
  or a query, or a cycle through the plans is refused, the cycle named.
- `needs:` in the file takes both kinds; `dunctl task create --for N`
  adds the task's step to step N's.
- Its state is dun's, hidden from the text (`xneeds state` in the
  sidecar): waiting, met (the other step is done: its account comes as a
  `Note from step <session>#<step> ("<title>", done): …` in the body) or
  lost (the step was dropped, or its plan closed or deleted without it).
  `plan show` prints the other side's title and status.
- A plan whose host does not know other plans (a session with no dund)
  refuses the need.

## Example

```
# Plan: add a --json flag to `tally`

tally prints a table today (cmd/tally/main.go, render.go). JSON goes to
stdout, the table stays the default. No new dependencies.

## 1 [ ] Add the JSON renderer
effort: low · files: cmd/tally/render.go, cmd/tally/render_test.go
provides: cmd/tally/render.go
risks: the table's column order is relied on by a script
done when: `go test ./cmd/tally -run TestRenderJSON` exits 0

A function renderJSON(rows []Row) ([]byte, error), keys in snake_case.

## 2 [ ] Wire the flag
effort: low · needs: 1 · files: cmd/tally/main.go
done when: `go run ./cmd/tally --json testdata/in.csv | jq -e .` exits 0

## 3 [ ] Document it
effort: low · needs: 2 · files: README.md
done when: README.md shows a --json example
```

## Warnings

A write to the plan file and `plan import` end with a
"Plan check" list of warnings, one line per problem, for each open step. Never
a refusal. Each line is said once: a step whose done when did not change is
not warned about again.

- no `done when`;
- prose only, no backticked command, so dun runs nothing (a command-like string
  such as `go test ./parser passes` is named, to put in backticks);
- vague words (works, correct, equivalent) with no command;
- an existence-only check (`test -f`, `ls`, `[ -e`);
- a marker check (`grep PASS file`);
- a self-attested check (`cat`/`grep` of a file the step writes itself).
- a `skills` name a sub-agent could not wear (not a skill here, off, the
  user's own).

## Conductor mode

`--conduct` or `DUN_CONDUCT=1` (docs/sessions.md "Conductor"): dun gives every
ready step (todo, each need done), whatever its `agent` line, to a sub-agent, at most `DUN_CONDUCT_MAX`
(default 1) at once. The main session does not work steps; it reads each
report with dun's join of it and closes the step (`[x]` with `account:` in
the plan file) or sends it back (`[ ]` with `reason:`: a new sub-agent with
the reason and the previous report). After 2 reopens a reopen blocks the
step, and the main session decides (`dunctl agent run --step N`, `[>]` on
it, or `[-]` with `reason:`). A `[>]` it writes on a todo step is refused. When every step is
closed it verifies the goal.

The join, in order: **merge** (nothing in a shared tree), **conformance**
(done when's command exits 0; the files changed are within `files`; each
path in `provides` exists), **deviations** (recorded; each dependent open
step's body gets a note, so its sub-agent reads it; a sub-agent working a
dependent is told, as it is of any change of its step: docs/sessions.md "A
changed step"), then the main session's close or reopen.

Settings:

| env | values | default |
|---|---|---|
| `DUN_CONDUCT` | `1` on | off |
| `DUN_CONDUCT_MAX` | sub-agents at once | 1; clamped to `agents.max` (2); with `shared`, only steps whose `files:` do not overlap run at once (docs/sessions.md "Plan hand-off and conductor") |
| `DUN_CONDUCT_ISOLATION` | `shared` (the session's tree), `worktree`, `copy` | `shared`; the other two are refused until their merge is built |
| `DUN_SUB_CONTEXT` | `step` (the step's section), `step+notes` (and the plan's notes and the risks of the steps it needs), `step+notes+files` (and each file earlier steps changed, with its sha256 now: one unchanged needs no reread) | `step+notes` |
| `DUN_PLAN_RESULT` | the result file's path | beside the plan |

`DUN_SUB_CONTEXT` applies to every step sub-agent (`dunctl agent run --step
N` too), conduct or not. `dun nudges` lists `conduct` and its `max`.

## Review by a critic

(Carl 2026-12-29, docs/product.md F21; docs/notes/complete-ask-and-critic.md.)
`review: critic` on a step that a child works. At the child's report, once
done when's check passed (or the step has none) and the child asked nothing,
dun holds the report and spawns a critic: a session of its own by the one
spawn request, SpawnedBy this session, counted against `agents.max` like
any child. Under conduct and without.

- **The critic gets** the step's title, done when, `files:`, the files the
  run changed and their diff (git's against HEAD; an untracked file whole;
  48 KiB at most), and a checklist: correctness against done when; can it
  hang or deadlock; can work escape a stop, a cap or a grant; data lost or
  duplicated; what the person sees changed; the tests that prove it. Never
  the child's report or account.
- **It answers** `VERDICT: pass`, or `VERDICT: findings` and one line per
  finding: `- <location> | <failing sequence> | <fix>`.
- **pass:** the report goes on (the join under conduct) with `critic: pass
  (round N)` in its notice.
- **findings:** the step's child gets them as its next brief and works
  again; its next report is checked and reviewed again. After 2 reopens,
  the third findings go to the parent with the report and the findings,
  to close, send back or drop.
- **No verdict**, or no critic started (no dund, the spawn right withheld,
  a refused spawn): the report goes to the parent with why.

## Sub-agent report

A step's sub-agent ends its turn with its report. Its first line is its
resolution: what was done, and whether done when passed (its command and
the result), or what is not done and why. The result file's `summary` is
that line. A report is never only the block. It ends with:

    ```json
    {"files_changed": ["<path>"], "deviations": ["<what differs from the step>"]}
    ```

A deviation is what differs from the step's contract: a file changed
outside `files`, an interface changed, done when changed or not met. dun
adds the files the sub-agent wrote with `write` to `files_changed`, and
each file in a step's `files` that a bash call changed (stamped before and
after the call); another bash edit it knows only from the block.

### A turn that ends without a report

A turn ends without a report when it failed (an error: max rounds, the
endpoint's retries spent, the run's time limit), its reply is empty, or
its reply has no closing block. A turn that asked its parent
(`dunctl ask`) or was interrupted is not one.

- **First time, per child:** dun sends the child back, before its
  parent sees anything: `[dun] Your turn ended without a report (<how>).`
  and to end its turn with its report on step N, or say in it what blocks
  it. Once per child: a new child (a reopen) gets its own once.
- **Again:** the parent gets a notice that wakes it: `step N: child <name>
  (<id>) ended its turn without a report (<how>)`, with done when and how
  to close it, send it back (`[ ]` with `reason:`) or ask the child
  (`dunctl msg <id>`). The step stays `[>]`, its child's; its outcome's
  `summary` is `<name> ended its turn without a report: <how>`, so the desk
  leads with "Not done: …". Under conduct the join runs as for a report.
- **A parent restarted** since it started the child reads the child's
  report as its step's while the step's owner line names that child.

dund sends a failed turn's end to the spawner as it sends a report
(`proto.StepReport` with `ended: "its turn failed: <error>"`, no reply);
a brief's child's failed turn reaches its spawner as `<child> ended its
turn without a report: its turn failed: <error>`. A dund before this
sends nothing on a failed turn.

In the plan's folder, beside the reports, `<step>.outcome.json` keeps a
step's outcome (`proto.StepOutcome`): `summary`, the report's first line,
written with the report; `check` (`command`, `exit`, `ok`), done when's
last check, at the join and at a close's check, `command` "" when done
when names no command ("no check"). A new report starts it over. A step
the main session closes with no report gets the close's account's first
line, and its close's check. The plan listing carries both on the step
(`OpenPlanStep` `summary`, `check`), never the report's text.

The desk never shows the block raw. A report leads with one line from
them: "Done: <summary>. Check `<command>` passed.", "Done: <summary>.
Check `<command>` failed (exit N).", or "Not done: <why>" for a step not
done (its reason, else the summary); "Done: <summary>. No check." when
done when names no command; no check known, no check clause
(desk/src/plans/reportlead.ts). The side bar's tree tip says it too.
Under it, with the report's text, "Changed: N files", folded to the
list, and "Deviations:", one per line (desk/src/plans/ReportView.tsx). A
child's last message in its chat draws its closing block as those two
lists.

## Result file

Written when the session ends, when conduct sees every step closed, and on
`dunctl plan result [--path <file>]`. Path: `DUN_PLAN_RESULT`, else beside the
imported plan with its extension replaced (`seed.md` → `seed.result.json`),
else `<session>.plan/plan.result.json` in `$DUN_HOME`.

```jsonc
{
  "version": 1,
  "reason": "end",                // end | finish (every step closed) | command
  "written_at": "2026-11-28T10:00:00Z",
  "session": "<id>",
  "plan": "/abs/seed.md",
  "goal": "…",
  "conduct": true, "conduct_max": 1, "isolation": "shared",
  "sub_context": "step+notes",
  "steps": [{
    "id": "1", "title": "…", "status": "done", "effort": "low",
    "done_when": "…", "account": "…", "reason": "",
    "by": "sub-agent",            // sub-agent | main | "" (nobody worked it)
    "summary": "<the last report's first line>",
    "report": "/…/<session>.plan/1.report.md",
    "check": {"command": "go test ./x", "exit": 0, "output": "<tail>", "ok": true, "problems": [], "at": "…"},
    "tokens": {"in": 1200, "cached": 30000, "out": 900},
    "rounds": 7,
    "since_prev": {"in": 800, "cached": 9000, "out": 400}, "since_prev_rounds": 3,
    "reopens": 1, "reopen_reasons": ["…"],
    "files_changed": ["cmd/x.go"], "deviations": ["…"],
    "runs": [{"session": "<child id>", "attempt": 1, "context": "step+notes", "isolation": "shared",
              "tokens": {…}, "rounds": 4, "reads": 6, "rereads": 1,
              "model": "m", "provider": "gw", "tier": "low", "effort": "low",
              "cost": 0.0123, "cost_currency": "USD", "cost_rounds": 4,
              "report": "…", "summary": "…", "files_changed": […], "deviations": […],
              "check_exit": 0, "check_ok": true,
              "started": "…", "ended": "…"}]
  }],
  "totals": {"steps": 3, "done": 3, "open": 0, "blocked": 0, "dropped": 0,
             "reopens": 1, "rounds": 19,
             "main_tokens": {…}, "sub_tokens": {…}, "tokens": {…},
             "cost": 0.05, "cost_currency": "USD", "cost_unknown_runs": 0,
             "by_model": [{"model": "gw/m", "runs": 3, "tokens": {…}, "cost": 0.05}]}
}
```

- tokens: `in` the prompt tokens the provider processed (not cached),
  `cached` those served from its cache, `out` those generated; a run's are
  its child session's whole life, as its last report said (6d: a running
  child's figures are its last report's, not live). A step's include the main session's while the
  step was its own. `main_tokens` is the main session's whole run.
- A run's `model`, `provider`, `tier` and `effort` are what its child ran on
  (a model or provider the spawn did not name is the session's). `cost` is
  the sum of the costs the gateway reported for the child's responses
  (`cost_currency` "USD", or "USD estimate" for a price the gateway computed),
  `cost_rounds` how many responses had one against `rounds`. No `cost` means
  none reported one: unknown, never 0, and dun prices nothing itself (it has
  no per-model price table). The child's own rounds only: its side calls
  (fold, recap) are in the session's spend, not the run's. A step's and the
  totals' `cost` sum the runs that have one; `cost_unknown_runs` counts those
  that do not, so their tokens are in `sub_tokens` and not in the cost.
  `by_model` splits the children's runs by model.
- `by` is `main` for a step the main session worked or closed itself, even
  one closed straight from todo.
- `since_prev` (with `since_prev_rounds`) is set when the main session closed
  the step: the main session's tokens and rounds since the previous close,
  or since the import. A step closed from todo has `tokens` and `rounds` 0
  (it was never doing); `since_prev` holds the work done before the close.
  `tokens` and `rounds` count only while the step was doing.
- `check` is the last check of done when's command: a conductor join's, or the
  run when the main session closed the step (`[x]` in the file); absent when
  done when names no command. A run's `check_exit` and `check_ok` are its
  join's (absent: no command, or no join).
- `reads` and `rereads` (a run's): read calls, and those of a path it had
  read already or that its brief listed at the hash it still has (that
  hash read at its report).
- The records live in the process: a resumed session's result has the plan
  but not the runs from before.

## Events

Engine mode (`--engine`) emits `plan_step` beside `plan_advance`:

| kind | when | fields |
|---|---|---|
| `dispatch` | a step's child is spawned | step, child_session (the child's id; `child`, a number, before 6d), attempt, context, isolation, model, provider, tier, effort |
| `done` | its report arrives | the above, tokens_in/cached/out, rounds, reads, rereads, cost, cost_currency, cost_rounds, files_changed, deviations |
| `join` | dun's join of the run (conduct) | command, exit, output, ok, problems, files_changed, deviations |
| `reopen` | a step sent back (its new dispatch) | reason, attempt |
| `block` | a reopen past the limit | reason |
| `finish` | every step closed (conduct) | |

`conduct` is set on each while conduct is on.
