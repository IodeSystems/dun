# The structure server: documents by address

`dun mcp structure [--root DIR] [--plan FILE]` is an MCP server on stdio that
outlines, reads and edits Markdown, JSON, YAML and TOML files one node at a
time, by address. It is a light poly-lsp-mcp for structured documents (Carl,
2026-12-17: "a structure mCP (sort of a light weight polylsp thing)"),
with no daemon and no index: each call reads the file. The code is
`internal/structdoc`; `cmd/dun/mcpstructure.go` is its stdio host. aw4
i_1ma1798pv03ve20tzbw9c2.

## Tools

| Tool | Does |
|---|---|
| `doc_outline` | Outline a file, or one node of it: each node's address, kind, lines and a one-line summary (the heading, a scalar's value, a child count), `depth` levels down (default 2, 0 all). The first line gives the file's `base`. |
| `doc_read` | Read one node whole: a section with its subsections, a key with its value, a code block. |
| `doc_edit` | Edit one node: `op` replace (default: `text`, or `old_text` matching once in the node becomes `new_text`), delete, before / after (`text` as its sibling), append (`text` as its last child). `base` refuses an edit of a file changed since. |

The instructions tell the client: outline first, then read or edit by the
address it gives, passing its base.

## Addresses

`<file>#<path>`, the shape of poly-lsp-mcp's `<file>#<sym>`. The file is
relative to `--root` (or absolute inside it); the path is segments joined
by dots. A segment is a name, bare or quoted (`'…'` with `''` for a quote,
or `"…"`), then any `[n]`.

| Address | Names |
|---|---|
| `plan.md#Steps.'4 Draft the reply'` | a heading chain |
| `plan.md#'4 Draft the reply'` | a heading that is unique in the file, alone |
| `plan.md#Notes[2]` | the second of the sibling sections named Notes (1-based) |
| `plan.md#Steps.:code[1]` | a section's first fenced code block (`:code` when it has one) |
| `plan.md#:front-matter.title` | a key of the YAML front matter |
| `a.json#items[2].name` | a key path; `[n]` is an array index, 0-based (`[-1]` the last) |
| `a.json#[0]` | a root array's first element |
| `s.yaml#[1].kind` | a key of a stream's second document |
| `plan.md` | the whole document |

Heading names are normalized as poly-lsp-mcp's segment makes them: a dot
is a space and a run of space one, so `'4. Draft the reply'` and
`'4 Draft the reply'` are the same heading. poly-lsp-mcp's form, one quoted
segment holding the chain (`README.md#'MCP mode.Selector language'`), is
read too. A duplicate JSON or YAML key has no address of its own (the
error names its lines).

## What a node is

- **Markdown**: the heading sections are poly-lsp-mcp's `segment.Sections`
  (its tree-sitter walk, so a `#` inside a code block is not a heading),
  nested by range; a section covers its heading, its body and its
  subsections. Fenced code blocks are children of the section that holds
  them. YAML front matter (a first line `---`, to the next `---` or `...`)
  is the document's first child, its keys YAML nodes. A fence never closed
  is a problem of the file, shown in the outline; an edit may not add one.
- **JSON**: a member's text is its key and its value; an element's, its
  value. encoding/json says whether a file is valid; a small scanner over
  the valid text gives the ranges and each container's brackets.
- **YAML** (yaml.v3 nodes): a block entry is whole lines, from its key (or
  its `- `) to the comment lines directly above the next entry. Comments
  above a key and after the last are outside every node, so they stay
  where they are on any edit. A flow collection (`{a: 1}`, `[1, 2]`) is
  one node: its members are listed but read and edited with it.
- **TOML** (go-toml v2: its decoder for validity and the line of an error,
  its `unstable` parser for each expression's bytes): a key is its line or
  lines; a `[table]` is its header and its own keys, up to the next
  header's head comment, so its subtables are its children but not in its
  text. A table only implied (by a dotted key or a subtable's header) and
  an array of tables are spread over the file: listed, with no text of
  their own; their keys and elements have.

## Edits

An edit is a splice of the node's bytes: everything outside it is kept
byte for byte. Text put in takes its place's form: a YAML entry is
re-indented to its siblings' indentation (as `doc_read` shows a node, or
from column 0), a line-based node (a section, a YAML or TOML entry) gets
its own lines, and a JSON value the commas its place needs (taken away
again on delete). A YAML key right after `- ` is handled as the item's
first key: deleting it moves the next key up beside the dash.

Then, before anything is written:

1. The result is parsed again. One that does not parse is refused with the
   parser's error, its line in the edited text and that line.
2. Each validator registered for the file (`Docs.Register(match,
   Validator)`) sees the old and new bytes; any problem refuses the edit.
3. The write is atomic (a temp file beside it, synced, renamed over it,
   with the file's mode; a symlink is written through to its target). The
   file is read again just before the rename: when it changed since the
   edit read it, or since the caller's `base`, the edit is refused with the
   outline as it is now.

## Root confinement

Every path is resolved inside `--root` after symlinks: `..`, an absolute
path elsewhere, and a symlink pointing out are refused. The one exception
is the plan file (below), allowed by its path and by the name `$DUN_PLAN`.

## The plan file

With `--plan FILE` (default `$DUN_PLAN`), edits of the session's plan file
must pass `plansvc.DocValidator`, which is `plansvc.CheckText` plus the
half of a plan check that needs no store (the root rule, the done-when
check): the plan file's one ratchet, the same one the gateway's watcher
runs on a save and dun's engine runs in its write tool and on a bash edit
(docs/plan-format.md "What a save may do"). It checks against the stored
plan (the store the session directory's `.store` names, else
`<session>.plan.json` beside a
`<session>.plan/`, else the plan the old text holds): the format, a
deleted step, a close with no account, a done account edited, a reopen
past the cap, a step blocked by you with no ask, an answer written by an
agent, dun's own fields, and every status change one the verbs would make.
It knows no writer, so it checks as an agent's edit.

A step the text marks done has its done-when command run here, in
`--root`: when it fails the edit is refused, so the file keeps the step
open and names the command's exit (the engine's own apply path reopens
such a step with the output as a note, because it keeps the save; this
server refuses instead). The root rule runs on each move too: the plan's
root step does not close on an agent's account alone.

The command runs on `plansvc.ShellRunner`, the one runner every host uses
for done-when checks, so it is not confined to the root: sandboxes are not
enforced on these commands yet (i_1ma0752xe41bskdabrzvcm, docs/sessions.md
"Watches and artifacts"). A plan file an agent can write therefore causes
a command to execute on an edit — as it already does wherever dun applies
a save. Confining it is that issue's work, for every host at once.

What still needs the host runs when the host applies the save, not here: a
cycle through other plans (Refs), an ask's files, a sub-agent's own-step
rule. The gateway's watcher (or dun's engine, on its next plan check)
applies the save, and the contents block reports what was refused.

A host with no engine keeps its store itself: after the write, `MountDocs`
calls `plansvc.MergeStore`, which merges the new text into the store
`SidecarOf` names and writes it, re-running the ratchet on the store as it
now stands (so a file another writer changed in between is merged as it
stands, or not at all, and its problems are named in the answer — the file
is written by then). The store then holds what the file holds, whether or
not a watcher will ever see it. `TestMCPStructure_PlanMergesStore` is that
test: the close lands in the file and in the store, and a plan file naming
no store gets none.

## Built in

The server is one of dun's built-in MCP servers (`internal/mcpserver/builtin.go`,
id `structure`): `dun mcp structure --root {{workspace}}` from dun's own
binary, with `--plan` from the session (`StartHost.PlanFile`), one per
session (its instance is fixed: it checks that session's plan file). Like
the others it is off until switched on (`/mcp on structure`, with
`--project` for every session of the project). The ACP gateway mounts the same
`structdoc.Tools` and `Docs.Call` for every session of an agent that is not
dun (`internal/acpgw/sysstructure.go`, `structure` at `/sys/structure/mcp`,
the session's secret): root the session's folder, its plan file allowed and
checked by the same `plansvc.MountDocs` wiring.
