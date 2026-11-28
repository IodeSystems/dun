# Outlines: read and write by structure

Lean mode's `read` and `write` address a file by its parts (Carl,
2026-11-27: "read outline … summarizes large items (34 direct children),
collapses single child items and has some pretuned that can be overridden in
.dun/read_tree_rules.json"). The parser is `internal/outline` (no dun
imports); the wiring is `internal/harness/leanoutline.go` and
`leanoutlinewrite.go`. Default mode's `file_read` does not have it.

## Calls

| call | returns |
|---|---|
| `read {path: <dir>}` | the directory as ls: one level, dirs first (ending in /, with file count and size), then files (size); the tree's ignore rules and summary (`… N more: X dirs, Y files`). With grep or glob, file_read's search and listing |
| `read {path, outline: true}` | the file's outline; a directory's tree |
| `read {path, outline: true, offset, limit}` | the top-level parts that overlap those lines |
| `read {path, outline: true, node}` | the outline of that part |
| `read {path, node}` | that part's lines: the ranged read of them, same header and numbers |
| `write {path, node, content}` | that part replaced by content, the file written whole |

An unknown id is an error naming the 5 closest ids. A node that is a unique
suffix of an id at a `/` (`### Linux` for `## Install/### Linux`), a node's
own segment, or a data id without its `$` (`deps[3]`) finds that node; an
ambiguous one lists the full ids.

`write` with node replaces the node's byte range. A range that ended in a
newline keeps one. The write goes through `write {path, content}`, so the
plan file is validated as any write of it is. In a Markdown file a node that
is not an outline id is tried as a `section` id (a plan step's id, a
heading's slug), with section's rule (the heading stays unless content starts
with one). `section` works as before.

Read's outline, node and a directory's ls work wherever a plain read does,
with its access check: the workspace, a path the person added (/file add,
Harbor's top-level dirs), the session's tmp dir; an added file's neighbour
is refused, as read refuses it. write's node is the workspace's only. At
most 16 MB, not binary.

## Output

```
internal/harness/recap.go: go, 949 lines, 37K
import  3-22 300B
const kindRecap  64-67 280B
type recapSpan  69-90 1.0K
  type recapSpan/Subsumes  field 71 24B
  type recapSpan/Kept  field 72 80B
func planRecap  92-199 4.0K
func (recapSpan) report  356-379 1.3K
func (*Harness) applyRecap  389-394 298B
```

Some lines of the real output are left out here.

A header (path, format, lines, size, a note), then one line per node,
indented two spaces a level: full id, kind (left out where the id says it:
`func X`, `## Title`, `div#main`), lines, size, a note (a scalar's value, an
array's `[n]`, a cell's first line, a directory's file count), and `(+N)`
when N children are below the depth shown. Lines in the summary are the
lines the hidden siblings span.

- **Summary**: a node with more than maxChildren children shows
  showChildren of them and then `… 34 more: 28 func, 6 type (lines 210-940)`.
- **Collapse**: a node with exactly one child is not printed; its child's
  line stands for it (the id is the full path, so `html/body/div#main` on
  one line), up to collapseMax links.
- **Depth and budget**: maxDepth levels; when the outline is over maxLines,
  one level fewer, until it fits (the header then says `2 of 4 levels`). One
  level still over the budget is cut with a last line saying how many.

## Formats and ids

Format by extension; a rules glob can name one (`"format": "html"` for
`*.tmpl`). A file the format's parser refuses is outlined as text with the
parser's error in the header note.

| format | extensions | nodes | id |
|---|---|---|---|
| markdown | md markdown mdx mkd | ATX headings, to the next of their level or above; fences skipped | `## Install/### Linux`; a plan step `## 3` (not its box or title) |
| go | go | import, func, method, type (struct fields, interface methods), const, var; a grouped declaration with a child per spec; from the doc comment | `func New`, `func (*Box) Len`, `type Box/Items`, `const (A…)/B` |
| python | py pyi pyw | def, class (async def is def), nested by indent, from the first decorator; strings and brackets skipped | `class Greeter/def greet` |
| js | js mjs cjs jsx ts tsx mts cts | top-level function, class, interface, type, enum, const/let/var, namespace, export default, module.exports; class and interface members. Heuristic, by bracket depth (strings, templates, comments, regex literals skipped); comments and decorators above are the node's | `class Store/add`, `function helper` |
| json | json jsonc geojson webmanifest | every member and item; JSONC comments allowed; a member's bytes are `"key": value`, no comma | `$.deps[3].name`, `$["a key"]` |
| notebook | ipynb | cells; the note is the first source line; bytes are the cell's JSON | `cell 3` |
| yaml | yaml yml | members and items (go.yaml.in/yaml/v3), each from its key's line to the line before its sibling; a flow collection is one node; several documents are `$[0]`, `$[1]` | `$.services.web.image` |
| toml | toml | tables, array tables, keys (values may span lines) | `$.server.host`, `$.products[1].name` |
| html | html htm xhtml vue svelte | elements (x/net/html tokenizer): void elements are leaves, li/p/td/… close an open sibling | `html/body/div#main/ul/li.x` |
| xml | xml svg xsd plist csproj pom … | elements (encoding/xml, strict, case kept) | `Project/PropertyGroup~2/Nullable` |
| csv, tsv | csv, tsv tab | none; the header note is the columns and the row count | — |
| text | everything else | blocks: a line after a blank one, or an unindented line after indented ones, starts one; one block is "no structure found" | `block 3` |
| dir | a directory | directories and files, as `git ls-files --cached --others --exclude-standard` lists them, else a walk honoring .gitignore; other agents' worktree copies left out | `internal/harness/`, `internal/harness/lean.go` (a path read takes) |

A segment is the element's name with `#id`, else `.first-class`. A segment
repeated among siblings gets `~2`, `~3`, … from the second on. Ids are stable
while the named thing keeps its name and its place among same-named
siblings; an edit elsewhere does not change them.

## Skipped directories

A directory read (ls or tree) does not enter a directory on the skip list;
it shows as one line with what it holds, counted up to 10,000 entries
(`+` past that):

```
node_modules/  skipped (dependencies): 1204 dirs, 18k files, 38M — read it by path to list
```

Built in: `.git`, `node_modules`, `bower_components`, `vendor`, `.venv`,
`venv`, `env` (only with a `pyvenv.cfg`), `__pycache__`, `.mypy_cache`,
`.pytest_cache`, `.tox`, `.nox`, `site-packages`, `*.egg-info`, `target`
(only beside a `Cargo.toml` or `pom.xml`), `dist`, `build`, `out`, `.next`,
`.nuxt`, `.cache`, `.gradle`, `.idea`, `.terraform`, `coverage`; and any
directory holding a `CACHEDIR.TAG`. Names match the base name (a glob is
allowed). The rules file changes the list per layer:
`"skipDirs": {"add": ["gen"], "remove": ["dist"]}`.

The list applies below the directory read: `read {path: "node_modules"}`
lists it, and its outline is one level deep. In a git repo the files are
git's list (a .gitignored node_modules is not there at all), and a tracked
skipped directory is counted from that list; outside git the walk honors
.gitignore files and does not enter a skipped directory beyond the count.

The line budget is breadth first: when the tree is over maxLines, the
deepest level goes first, so every top-level entry shows before anything
below it. A level with more than maxChildren entries (400 generated .js) is
summarized at any depth.

## Rules file

Built-in defaults, then `$DUN_HOME/read_tree_rules.json`, then the
workspace's `.dun/read_tree_rules.json`: a later layer applies over an
earlier one (workspace > home > built-in). Within a layer: `default`, then the
file's format, then each matching glob in order. A field left out is not
changed; `include` and `exclude` replace, not merge.

dun reads these files and never writes them (README: dun writes nothing into
the repos it works on). A file that does not load (syntax, an unknown field,
an unknown format, a glob entry without a glob) is left out; the first
outline that meets that file with that error says so, with the file and line,
and the other layers apply.

```json
{
  "default": {"maxLines": 150},
  "formats": {
    "go": {"maxChildren": 50, "showChildren": 40, "exclude": ["import"]},
    "markdown": {"maxDepth": 3}
  },
  "globs": [
    {"glob": "gen/**", "maxDepth": 1},
    {"glob": "*.tmpl", "format": "html"},
    {"glob": "api/*.json", "collapseSingle": false, "include": ["object", "array"]}
  ]
}
```

| field | meaning |
|---|---|
| maxChildren | more direct children than this: summarized |
| showChildren | how many a summarized node shows |
| collapseSingle | a single child stands for its parent (true/false) |
| collapseMax | links a collapsed chain takes at most |
| maxDepth | levels shown |
| maxLines | the outline's line budget |
| include | only nodes of these kinds (and their ancestors) |
| exclude | not nodes of these kinds (nor what is under them) |
| format (glob only) | parse matching files as this format |
| skipDirs (top level, not per format) | `{"add": [...], "remove": [...]}` on the skip list |

A glob without a `/` matches the base name; `*` is within a segment, `**`
across, `?` one character. Paths are relative to the workspace (an added
path's or the tmp dir's: relative to that root).

## Defaults

| | maxChildren | showChildren | collapseSingle | maxDepth |
|---|---|---|---|---|
| all (default) | 30 | 20 | true, collapseMax 4 | 4 |
| go, js | | | false | 2 |
| python | | | false | 3 |
| markdown | | | | 6 |
| json, yaml | | 8 | | 4 |
| toml | | | | 3 |
| html | | 10 | collapseMax 6 | 6 |
| xml | | 10 | collapseMax 6 | 5 |
| notebook, text | | | | 1 |
| dir | | | collapseMax 6 | 3 |

maxLines is 200 everywhere. Why: 30 lets a typical Go or Python file's top
level show whole and summarizes Carl's 34. Code does not collapse: a class
with one method keeps its own line and range. Data shows 8 of a long array:
records are alike, and the summary counts the rest. Markup collapses deep:
`html/body/div` chains are the common case.
