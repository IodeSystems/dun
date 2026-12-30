# Retrieval in dund (ragcore)

Status: slices 2 to 5 are built (below, "Built: slice 2", "Built: slice
3", "Built: slice 5"; slice 4's filters are `RagFilter`), and the strategies
index (`strategies.md`) and the sessions index (below, "Built: sessions
index"). Slice 1 is raglit's; slice 6, "Open" and "Design: auto-load,
caps and priority" are not built.
dund's index is the project index and raglit an add-on (USER 2026-11-17,
`decisions.md`, "Retrieval: dund default, raglit add-on").
Status note: raglit is at v0.11.0; RagHit carries start_line, end_line, symbol,
content_id. The code and docs indexes are built by `rag_index` (below, "Built:
code and docs indexes"), with poly-lsp-mcp's segmenter, pure Go, and sessions
search them (below, "Built: session code and doc search"). A git worktree's
code and docs are a raglit branch of the main checkout's (below, "Built:
worktree branches").
Memory notes are indexed and recalled through dund (slice 5), with or
without `/rag on`; so are the workspace's code and docs. `/rag on` (raglit, a
separate server and a bundled extension) is only for raglitd's own corpora:
attached indexes, include and add-document, the raglit UI. This file is
why retrieval moved into dund, and what it needs from raglit.
Related: `memory.md` (write side, attestation), `surfacing.md` (the retrieval
rule), `sessions-and-dund.md` (dund).

## Why

(USER 2026-11-08.) "raglit is great, but it's big, it's a separate server,
it's more infrastructure." dund already runs as the one long-lived process per
user (`sessions-and-dund.md`), so it can host the index and its jobs with no UI
and no second daemon. raglit keeps its server, UI and auth for those who want
them, on the same engine.

## The split

**ragcore is raglit's root package, imported, not extracted** (raglit-a4,
2026-11-08, on raglit b008935). `github.com/iodesystems/raglit` is already the
library: store, branches, queue, worker, pipeline, extract, OCR, embed, identity
and search, about 33k lines with no HTTP server. HTTP/huma, OIDC, the MCP server
and the UI are in `cmd/raglit` (about 23k lines). Go links only the packages
imported, so dund would not carry them. What raglit changes first: split
`raglit/attest` into data types (no huma) and its HTTP service, because huma
reaches the root package only through attest; then semver tags, with
Store/Hit/the Job API as a public surface. **Not a nested module**: aw4 already
builds against `../raglit` through a replace and breaks on each dependency bump,
and a second module doubles that.

What ragcore means here:

- **Ingest pipeline**: fetch → extract (PDF and image to text, kept: USER) →
  OCR → fragment → embed → commit. Each stage records the engine that ran it
  (raglit does this now).
- **Jobs**: the queue and workers, resumable, each stage's result recorded.
- **Search**: FTS (bm25) + vector + RRF hybrid; field filters applied before
  ranking (below).
- **Branches**: copy-on-write overlay (below).
- **Storage**: SQLite, concrete. No storage interface until a second backend
  exists (raglit-a4: an interface now is guessing). Queries are sqlc-generated
  into raglit `internal/db`; a Postgres backend is a second sqlc engine plus
  rewrites of FTS5, the cosine scan and the overlay.
- **Model roles**: configuration and probing (below).

**Present but unused by dund**: the root package also holds `acl.go`,
`keys.go` and `Registry` (many indexes, ACL, admin). Store does not depend on
them (`Open(path)` and `OpenIndex(home, name)` work without a Registry), so dund
uses Store and the queue directly. Not checked: whether `worker.go`/`internal/harness/queue.go`
assume a Registry for multi-index scheduling; one index may need a small
single-store adapter. The `attestations` table stays in the schema, unused.

**Not used from ragcore** (USER: "doesn't really need attestation"): attestation,
HTTP API, auth, UI, MCP server. Attestation is a judgment layer above
retrieval. dun's memory already keeps its own log (`internal/memory/attest.go` writes
`<note>.md.attest.jsonl` in raglit's `attest.Entry` shape), and the raglit
server keeps its own over ragcore. What attestation needs from the core is a
stable content id per fragment and "does this id still exist", which any
store needs anyway for dedup and re-embedding.

**Hosts.** dund embeds ragcore, owns every index and runs the jobs; sessions
query over dund's existing socket. The raglit server is ragcore plus its UI,
OIDC, MCP and attestation.

## Storage: what raglit has (read 2026-11-08)

One SQLite file per index (`modernc.org/sqlite`, pure Go, no cgo); schema in
raglit `sql/schema.sql`, applied by `store.go`.

| role | tables |
|---|---|
| content | `documents`, `fragments` |
| full text | `fragments_fts` (FTS5, bm25) |
| vectors | `fragment_vectors` (BLOB per fragment, brute-force cosine scan in Go); `media_vectors` (image space, not comparable with text) |
| jobs | `ingest_jobs`, `job_stages`, `identity_jobs` |
| OCR and pages | `page_readings`, `ocr_pages`, `ocr_page_cache`, `media` |
| near-duplicates | `shingle_pages`, `shingle_index` |
| typed fields | `doc_types`, `doc_fields` |
| meta | `index_meta` |
| attestation | `attestations` (leaves ragcore) |

FTS5 and the cosine scan are raw SQL; the rest is sqlc.

**Branches** (raglit `branch.go`): an overlay over a parent at document grain.
A branch stores only its diffs (changed or added documents, and tombstones), so
forking is cheap; FTS, vector and hybrid search, figures and page images read
through the overlay. Session branches (`code@ID`) exist from their first write.
Merge is not built (raglit `docs/design/daemon-stack.md` P6); a diff is. For dun,
a worktree or a sub-agent gets its own branch of the code index without a
re-index.

## Pluggable storage: considerations

1. **What is SQLite-specific**: FTS5/bm25, the cosine scan, and the branch
   overlay, which is written into those queries. A Postgres backend is
   `tsvector` + `pgvector` and the overlay rewritten. "Pluggable" means an
   interface implemented per backend, not a driver swap.
2. **One store per index if possible**, so a fragment and its vectors commit in
   one transaction. Separate FTS and vector stores are only eventually
   consistent and need repair jobs.
3. **The brute-force scan has a ceiling** (fine to roughly tens of thousands of
   fragments; an estimate, not measured). An ANN index (sqlite-vec, HNSW) is the
   likelier first storage change, before a second backend.
4. **The vector dimension belongs to the embedding model.** Record the model id
   and dimension per index, refuse a write that does not match, and re-embed as
   a job when the model changes. Never mix spaces. Built in slice 3 (below).
5. **Originals outside the database**: source PDFs and images on the
   filesystem or an object store, by content hash. The DB keeps text and
   metadata, and dedup comes free.
6. **Schema versions**: a migration per backend, and an export/import format,
   so SQLite → Postgres is supported.
7. **Deletion**: garbage-collect orphaned fragments and vectors as a job.
8. **One writer**: dund serializes writes, sessions read; SQLite in WAL mode.
9. **Field filters before ranking** (raglit-a4: the structure supports it). The
   path filter already does this: `pathPredicate` (raglit store.go:788) is a SQL
   predicate in the WHERE of both the FTS and the cosine query, and RRF fuses
   after. A field filter is a second predicate, e.g. `EXISTS (SELECT 1 FROM
   doc_fields f WHERE f.doc_id = d.id AND json_extract(f.fields,'$.k') = ?)`.
   `doc_fields` is one JSON row per document, indexed only on type, so
   `json_extract` runs per row: fine for a memory index; a large index wants
   expression indexes or a `doc_tags(doc_id, tag)` table. Branches: correct only
   if a field edit in a branch also writes the document into the branch layer
   (not checked). An ANN index loses free pre-filtering (filtered HNSW or
   over-fetch then filter), so fix filter semantics before an ANN swap.
   Earlier text of this item:: tags and frontmatter as filters before
   ranking. The memory design needs them (tags filter, embeddings rank: an
   embedding alone blurs scope; the first measurements found noise was the
   problem, 11 of 21 surfaced notes wrong). `doc_fields` already holds typed
   fields, so this is applying them before ranking, not a new table. Both
   backends must support it.

## Model roles

Each is configured, probed, and recorded in agentkit's capability record (the
same record as `/model probe`). raglit already configures roles (`modelchan.go`,
`ocrengine.go`, `captionprofile.go`): start from that format so dun and raglit
do not keep two. An index records which models built it; a
change re-queues the affected stages.

| role | for | absent |
|---|---|---|
| agentic (chat) | identity, summaries, fact extraction, the note fork | no summaries; plain text |
| embedding | vector search (text; optionally image) | FTS only (10 of 11 right on notes alone, `memory.md`) |
| OCR (vision model or tesseract) | scans, images → text | indexed by filename and caption, and said so |
| fragmenter | semantic segmentation of unstructured documents | rule-based: headings, code symbols, paragraphs |

**Probes** (extending `/model probe`; built, "Built: slice 3"):

- **embedding**: dimension, batch limit, latency, the same vector for the same input;
- **OCR**: a fixture image with known text, scored by character error rate;
- **fragmenter**: schema compliance on a fixture document;
- **agentic**: the existing chat probes.

**Defaults**: the gateway's embedding model when present (corrallm serves
`local-nomic-embed-text`); none otherwise, which degrades to FTS.

## Jobs and cost

- **Priority**: an interactive query outranks background ingest.
- **Gateway limits**: respect corrallm's per-model slots (8 running + 8 queued
  for the Fireworks model, measured 2026-11-08) and send its 429 ticket back as
  `X-Corrallm-Request-Id`; agentkit's client already does.
- **Budgets**: a per-day token and dollar budget per role, and idle-time
  scheduling for ingest. OCR and model fragmenting are the expensive stages.

## Built: slice 2

dund hosts raglit v0.11.0 (`internal/ragd`). Sessions use it for memory
notes (slice 5); `dun dund rag` is the manual client.

**Layout**, under `$DUN_HOME/dund/rag/`:

```
global/{memories,strategies}/
<project-slug>/{code,docs,memories,strategies}/
```

Each index is its own raglit Home (`raglit.OpenHome`). The project slug is
the caller's: dun's `RaglitProject` (internal/mcpserver/defs.go), which
dund cannot import, so dund only checks it (`[a-z0-9._-]`, not `global`).
An index is made on its first ingest. At start, dund opens the indexes on
disk, so jobs queued before a restart run. A search or job list of an index
that does not exist answers empty and makes nothing.

**Jobs**: two `raglit.Runner`s over one `Channels`: one over the
memories and strategies indexes of every scope (2 jobs at once), one over
code and docs (2 jobs at once, `codeRunners`). A bulk code ingest then holds
no runner a memory note waits for; the shared `Channels` still limit each
model across both. Each runner's `StoreSet` is the open indexes of its kinds;
`Existing` never opens one. Each store gets `SetEmbedder` and
`SetIdentifier` when it opens. On stop and on re-exec: `Drain(10s)` of both
runners, then `CutOff` of both (the caption loop, which Drain leaves
running), then wait for both `Done` (raglit v0.6: Done covers the caption
loop) before the stores are closed. A runner not done 10s after the
cut-off leaves the stores open. A cut-off job goes back on the queue.

**Embed paths** (`embedroute.go`): every index has one embedder, whose
client routes by the call's context. A job's fragments, a backfill and a
reembed go through `Models.Embedder()`: the embed model's admission channel
in the shared `Channels` (width 1 at start, learned up to 8), the ingest
retry policy and the 429 hook. A search's query embedding (`Search` marks
its ctx) goes on a plain client that takes no slot, so it never waits
behind ingest (`TestSearchDoesNotWaitForIngestAdmission`: every ingest
embed call held open by the model, a hybrid search answers). Before
2026-11-09 dund's embedder was ungated: ingest and queries shared one
`llm.Client` and no admission at all. A query can still wait at the model
server itself; dund cannot order that.

**Ingest load** (measured 2026-11-09, this repo, 827 files, FTS only, temp
DUN_HOME, 24 cores, machine load average 30 to 48 from other work; 2 runs
each): first index, call to last job done, 78 and 80 s at 8 code jobs, 83
and 82 s at 2. dund's CPU, sampled each 0.5 s: peak 2.2 and 1.6 cores at 8,
1.7 and 1.5 at 2; mean while indexing 0.4 to 0.5 at both. `rag search`
(fts, the CLI's own start included) during the index: p50 51 and 54 ms, p95
67 and 118 ms at 8; p50 50 and 73 ms, p95 86 and 133 ms at 2; idle 33 to 55
ms. CPU is not what the first index is bound by; the cap bounds concurrent
model calls, which these runs do not exercise.

**Priority: not lowered.** Go cannot set a goroutine's priority: goroutines
move between OS threads, and raglit's runner starts its own, so a per-thread
nice (Linux `setpriority` on a thread id; macOS has none) would not stay on
ingest work. A whole-process nice at serve start is inherited by what dund
starts (session engines, MCP servers) and lowers its socket replies too.
Measured at nice 10, same load: index 84 s, peak 1.3 cores, idle `rag
search` p50 62 ms (33 to 55 at nice 0). No gain to buy, so dund stays at
nice 0.

**Facets** (model roles), in `~/.dun/config.json`:

```json
"facets": {"embed": {"provider": "corrallm", "model": "local-nomic-embed-text"},
           "vision": {...}, "segment": {...}, "identity": {...}}
```

`provider` is a saved provider's name (its URL and key are used); empty is
the active provider. With no `embed` facet, embed is `local-nomic-embed-text`
on the active provider. A role not set, or on a provider that is not saved,
is off: no embed → FTS only; no vision → tesseract if installed, else no
OCR; no identity → no captions. dund logs each role once at start. The chat
roles (main, child) are in the same map, and vision is one role for chat
images and OCR; one resolver serves all of them (`dunconfig.Resolve`,
`providers-and-cost.md`, Model facets).

**Stages are explicit.** The four retrieval stages (embed, segment, identity,
vision) are on only where a facet names a model; there is no automatic
fallback to a tier or to the chat model (Carl, 2026-12-01). They are made
visible instead: `dun ps --json` `rag.stages` (`proto.RagStage`: name, on,
model, provider, why, effect, stand, key) holds what dund resolved at its
start; `/rag projects` (TUI and text clients) shows

```
embed: local-nomic-embed-text · segment: off (rule-based) · identity: off (no summaries) · vision: tesseract
```

with one line per stage that is off (what it costs, `set facets.<name> in
<config.json>`, or `/model use <name> <provider>/<model>`); `dun doctor` gives
the same hint lines under area `rag`. A vision stage that is off shows
`tesseract` when it is installed, else `off (no OCR)`. A default embed model the
provider does not serve shows `off (text search only)`. When dund does not
answer, `/rag projects` shows what a dund started now would resolve
(`ragd.Stages`). Code: `internal/ragd/facets.go` (`Stages`),
`internal/ragtable` (`StageLine`, `StageHints`), `cmd/dun/doctor.go`.

**Socket commands** (no session id; `proto/rag.go`):

| command → reply | fields |
|---|---|
| `rag_search` → `rag_hits` | project (empty = global), index, query, filter {path_prefix, tags, fields}, limit, mode (hybrid, default; fts) → mode, note, hits [path, title, page, text, score, similarity, matched, terms] |
| `rag_ingest` → `rag_ingested` | project, index, path (absolute) or url (http, https, file), title, tags → job, url |
| `rag_jobs` → `rag_jobs` | project, index, state, limit → jobs [id, url, title, state, error, fragments] |
| `rag_forget` → `rag_forgotten` | project, index, path or url → url, removed (slice 5) |
| `rag_sync` → `rag_synced` | project, index, files [path, title, tags], gone [path] → queued, current, removed (slice 5) |
| `rag_tag` → `rag_tagged` | project, index, path or url, tags → url |
| `rag_index` → `rag_indexed` | project (empty: root's slug), root → project, queued, current, removed, failed, code {…}, docs {…}, summary |

An index the project does not keep is refused. A hit's path is its source
URL (`file:///abs/path`). Hybrid with no embed model, or with one that
fails, runs as FTS and says so in `note`. Tags are raglit's caller-owned
tags (`Store.SetTags`, the `documents.tags` column): filter data, not text,
so no fragment. Normalized on write and on read; a tag filter is whole-tag
AND, and `kind:strategy` matches exactly. Tags given on ingest are set
before the job is queued: on a path not yet committed raglit holds them
for the job's commit; a re-ingest leaves them alone. `rag_tag` replaces a
document's tags with no ingest (no tags clears them). `rag_sync` sets the
tags of every file it is given, current or not.

**raglit calls** (raglit v0.11.0): every function and method dund calls is
pinned in raglit's `api_test.go`, except `Models.Embedder` and the
`Embedder` fields `Client` and `Model` (the embed paths above), and the file
name `branch.json` (read through `ReadBranch`, which is pinned). A file is ingested as a
queued job; text (memory notes) by `Store.Ingest` at once.

## Built: slice 3

**Probes**: `dun dund rag probe [embed|vision|segment|identity]` (no role:
all four), or `/model probe <role>` in a session. Each spends a few
requests on the role's model and writes facts with source `probed` into
agentkit's capability record for that (endpoint, model), the file
`/model probe` writes (`$DUN_HOME/capabilities`). The record is an open
keyed map, so these are new keys, not a new format:

| role | key | measures |
|---|---|---|
| embed | `embed.dimension` | length of one vector |
| | `embed.batch_max` | largest of 1, 8, 32, 64 inputs per request accepted; stops at the first failure (evidence names it) |
| | `embed.latency` | wall time per request, by batch size (`1:40ms 8:55ms …`) |
| | `embed.deterministic` | the same input twice gives cosine >= 0.9999 |
| vision | `ocr.cer` | character error rate reading a generated PNG (basicfont, 4x; no binary in the tree) of two known lines |
| segment | `segment.schema` | raglit's own `Segmenter` (its `emit_fragments` schema and fix loop) on a two-topic fixture: true when it validated without the fallback and the fragments hold >= 80% of the words; false says why |
| identity | the chat keys | agentkit's `ProbeCapabilities`, as `/model probe` |

The probe runs in the CLI, not in dund: roles are a pure function of
`config.json` (`Resolve`), and a probe should not need dund running. A
failure of one embed input stops the embed probe with nothing recorded.

Measured 2026-11-08, `local-nomic-embed-text` on the gateway: dimension
768, batch 64 accepted, latency 1:1552ms (first call, model load) 8:41ms
32:139ms 64:243ms, deterministic (cosine 1.000000).

**Index model record**: each index records the embed model its vectors came
from and their dimension (raglit's `index_meta` `embed_model` and
`embed_dim`, both written by `SyncEmbedModel(model, dim)`; dund only reads
them). The dimension is the probed `embed.dimension`; never probed, dim 0
is passed (unknown) and only the model id is compared. Before raglit v0.6
dund wrote `embed_dim` itself, with the same key and meaning, so an index
from then needs no migration: raglit reads it as its own. On open:

- no record: the index adopts the embed role (raglit's rule);
- record matches: `SyncEmbedModel` records a dimension not yet recorded
  (and drops stored vectors of another length, which no query can match);
  the embedder is attached; fragments with no vector (ingested while embed
  was off, or a cut-off re-embed) are embedded in the background;
- record differs (model id, or a known dimension): no embedder. No vector is
  written to it and a hybrid search runs as FTS with a note naming both
  models. dund logs it once.

`dun dund rag reembed --index …` (socket `rag_reembed` → `rag_reembedding`)
drops every vector (`DropVectors`), records the role's model and dimension
(`SyncEmbedModel`), attaches the embedder and embeds every fragment in the
background (`BackfillVectors`, 64 at a time). A dimension change under the
same model id is re-embedded the same way. Not a raglit queue job: the
pinned API has none. It resumes across restarts because open backfills
whatever has no vector. It runs while an ingest job runs on the index:
raglit's `SetEmbedder` is atomic (v0.6), and a vector made with a
replaced embedder is not written (`TestReembedWhileAJobRuns`, `-race`).

## Built: slice 5

The memory tool and memory recall use dund; `/rag on` is not needed for
them. Code and doc search are unchanged (raglit, `/rag on`). Code:
`internal/harness/raglink.go` (the socket client), `internal/memory/recall.go` (search, degraded mode,
sync), `internal/memory/memory.go` (the tool).

- **Link.** A session dials dund's socket (`Socket(DUN_HOME)`) for each
  call, under dund or as a standalone `dun --engine`. `DUN_MEMORY=0`: no memory
  tool and no memory recall.
- **Write.** A note stays a file (`memory/<project>/`, or
  `memory/@global/` for `scope: global`) with its attestation log. The
  tool now takes `scope` and `tags`; tags go in the frontmatter and to
  `rag_ingest`. Index: `memories` of the project, or of the global set.
  A void sends `rag_forget`.
- **Recall.** The proactive search asks both memories indexes beside the
  docs server's, when that runs. A hit carries `similarity`, `matched` and
  `terms`, so the surfacing rule and thresholds are unchanged
  (`surfacing.md`). No tag or path filter is sent: the surfacing search
  used none before. Project and global notes are separate groups, each
  ranked in its own index; the project note comes first (USER 2026-11-08).
- **One hit.** Before raglit v0.6, a tagged note was found up to three
  times in one search: its frontmatter, its text, and the caption its tags
  were written as (measured live, FTS, 2026-11-08). A note is now indexed
  as text, not as its file: `rag_ingest` and `rag_sync` carry `text`, a
  memory's question and answer or an item's name and detail, and dund
  calls `Store.Ingest` with that one fragment, at once, with no job. The
  frontmatter is no fragment and the tags are `SetTags`, so a word in the
  name and the detail is one hit (`TestTaggedNoteIsOneHit`). Frontmatter
  words (`public`, the date) are not searchable. dun still keeps one hit
  per note path.
- **Tags.** A note is filed under its own tags, `kind:<kind>`
  (`kind:memory`, `kind:strategy`, `kind:constraint`) and `important` when
  the user marked it. A change that leaves the text as it was
  (`/memories important`, `unimportant`, a refine of the tags alone) sends
  `rag_tag` and no ingest.
- **Sync of text.** raglit records a source hash only for what it reads
  itself, so dund records the sha256 of the text it ingested, in the
  index's `index_meta` (key `dund_text_sha256 <url>`; cleared on forget).
  `rag_sync` re-ingests a note when that hash differs from its text now. A
  frontmatter change alone (important) is current.
- **dund down** (no socket, or a dund with no retrieval): the note is
  written and the tool result says it is not indexed yet; a void goes
  ahead and says the same. Recall is a word search of the note files
  (question, tags, text; stop words left out), under the coverage rule.
  The session says once that it is degraded.
- **dund slow** (a memory call past its 10s bound, or any rag call past
  its read deadline: the first call on an index waits for its open, and a
  starved disk took over 20s in CI): the same as down, but the result
  says "dund did not answer within 10s: the note is on disk, and it is
  indexed when dund answers". "not reachable" is said only when the dial
  fails or dund runs no retrieval. The RagLink returns a timeout as
  `context.DeadlineExceeded`, never as ErrRagDown.
- **Sync.** The first call that reaches dund (at start, and after any
  failure) sends `rag_sync` with every note and every voided note. dund
  queues a note it lacks, or holds with another source hash (or, without
  a hash, from before the file's mtime), and removes the voided ones.

Built since: the strategies index, holding strategies and constraints
(one file shape with memories: a short name, optional detail, global or
project, important). See `strategies.md`.

## Built: code and docs indexes

`rag_index {project, root}` → `rag_indexed`, and `dun dund rag index [ROOT]`.
Code: `internal/ragd/index.go`, `internal/ragd/codeseg.go`,
`internal/dund/ragindex.go`.

- **Pure Go (USER 2026-11-09).** dund imports
  `github.com/iodesystems/poly-lsp-mcp/segment` v0.5.0 without
  `-tags treesitter_cgo`: the parser is gotreesitter, and the release build is
  unchanged (`CGO_ENABLED=0`). `codeSeg` is a copy of raglit's
  `cmd/raglit/codesegment.go`; its `Runtime()` is
  `poly-lsp-mcp/segment@v0.5.0 gotreesitter@…`. It is `Models.Code` of the
  code+docs runner only; the memories+strategies runner has none. Binary:
  55.5 MB → 65.9 MB (stripped, linux/amd64, +10.4 MB).
- **Files.** The workspace ingest rules (`internal/harness/rag_ingest.go`: git's file list or
  a walk that honors `.gitignore`, dependency and build directories, the
  directory and file size limits, binary files, the `rag` section of
  dun.json). dund calls `dun.IndexFiles(root)`; ragd does not import package
  `dun`.
- **Code or docs: by extension.** `.md .markdown .mdx .txt .rst .adoc .pdf`
  go to docs; every other chosen file goes to code (`.gitignore`, `Makefile`
  and `.json` too). A file never moves between the two. raglit cuts a file
  the segmenter knows at its declarations (symbol, line span, doc comment
  in) and Markdown at its headings (symbol is the heading path, `A.B`); text,
  rst and the rest are read into windows.
- **Incremental.** A file is queued when the index does not hold it or holds
  other bytes (`DocSummary.ContentHash` against the file's sha256). A
  document under `root` whose file is no longer chosen is removed. A file
  whose newest job failed (raglit refuses minified files) after it last
  changed is not queued; `failed` counts it. The index records the
  segmenter's runtime (`index_meta` `dund_code_segmenter`); when it differs
  (the first index with the segmenter, or a new poly-lsp-mcp), every held
  file is queued Fresh, because raglit skips bytes it already holds. The
  reply counts `queued, current, removed, failed`, per index and summed;
  `project` empty is root's slug (`raglitProject`).
- **Jobs.** Every file is a job on the code+docs runner; the reply comes
  when the jobs are queued, not done (`rag jobs`). One walk queues each
  index's files in one transaction (`Store.EnqueueMany`, raglit v0.8.0),
  not one commit per file.
- **Trigger.** `dun dund rag index`, and a session's (below): at session
  start and at each turn end. A file watcher is raglit's to build (USER
  2026-11-09: tree watching, worktree branches and fragment reuse belong in
  raglit core), and replaces the turn-end call when it exists.
- **Measured** (this repo, FTS only, no embed, 24 cores, 2026-11-09): 826
  files (778 code, 48 docs), 19,971 fragments (19,377 code, 594 docs); 705
  code files cut at declarations, 71 in windows; 36 Markdown files at
  sections. First index 66 s from the call to the last job done; the call
  itself 5 to 12 s (one queue insert per file, while the runner already
  commits). A no-change re-run: 63 ms, nothing queued, 2 failed
  (`xterm.js`, a test JSON: minified).
  With `EnqueueMany` (2026-11-09, temp DUN_HOME, FTS only, first index of an
  empty index, the call only): before, 830 files of this worktree, 7.1, 10.3
  and 7.2 s (3 runs); after, 805 files of the main checkout, 1.28, 1.18 and
  1.18 s (3 runs).
- **Search.** `rag_search` on code or docs returns `start_line`, `end_line`
  (half-open) and `symbol`; `dun dund rag search` prints
  `path:start-last symbol`, the last line inclusive.

## Built: session code and doc search

Code: `internal/harness/codesearch.go`, `internal/harness/raglink.go` (`Index`), `internal/harness/servers_runtime.go` (the
wiring), `internal/harness/notify.go` (the groups' kind and pointer).

- **Index.** A root session sends `rag_index {project, root: workspace}`
  when it starts and again when each turn ends (`turnThenTriggers`, with or
  without an error), in the background. Calls that come while one runs fold
  into one more run. A child sends none: its edits are in its parent's
  next turn end. No index is sent with `--no-dir`, nor for a workspace that
  is the home directory or `/`. This is the interim trigger;
  `codeLink.reindex` is the one seam raglit's watcher replaces.
- **Search.** `rag_search` of both indexes at once, with `root: workspace`
  and filtered to `file://<workspace>/`: in a worktree, dund reads the
  worktree's branch of each index (below, "Built: worktree branches"). Hits sort
  by similarity where there is one, then score. Each hit is shown as
  `path:start-end symbol` (the last line inclusive; raglit's span is
  half-open), the path relative to the workspace.
- **Tools.** `search` (query, path, limit), over the code and docs
  indexes, whenever the code link is up; it reads nothing whole,
  `file_read` does. With the docs server (`/rag on`), raglit's search is
  `docs_search` and reads only raglit's indexes (USER 2026-11-17; before,
  raglit's tool was `search` and dund's hits were appended to it). One tool
  named `search` either way.
- **Proactive search.** `codeFinder` beside the memory finders and the docs
  server's. Groups `code` and `workspace-docs`, each ranked on its own
  (`surfacing.md`). A DocID is `path:start-end`; a fragment of at most 1500
  characters is inlined from the file's lines, a longer one is a pointer to
  `file_read`.
- **`/rag on`.** The docs server no longer ingests the workspace
  (`workspace.open` is skipped while code search is on): the workspace is
  dund's. `/rag workspace` matters only with code search off.
- **`dunctl search`.** The search over code, docs, notes
  and the session's folds (`internal/harness/search.go`, docs/sessions.md):
  one rag_search per index with the workspace as `Root`, `--path` as a
  `PathPrefix` of its literal directory head plus a glob filter, hits shown
  as `path:start-(end-1) symbol [score] snippet`. `DUN_CODE_SEARCH=0` takes
  code and docs out of it.
- **Off.** `DUN_CODE_SEARCH=0` (`Config.NoCodeSearch`), and `DUN_MEMORY=0`
  (no RagLink). The Harbor adapter sets `DUN_CODE_SEARCH=0` by default.
- **dund down.** Once per outage the session says search is degraded
  (`OnNotify`); the tool says to use grep (exec) and file reads. Nothing
  starts raglit's server.
- **Measured** (this worktree, temp DUN_HOME, FTS only, 2026-11-09): first
  index 827 files, the call 7.8 s, every job done 52 s after. Edit to hit
  through `rag_index`: the call 0.11 to 0.12 s, the hit in `rag_search`
  0.52 to 0.62 s after the edit (3 runs). Through a session, add the rest
  of the turn: the call goes when the turn ends.

## Built: sessions index

USER 2026-11-17. Code: `internal/harness/sessionindex_dund.go`, `internal/ragd/ragd.go`
(`projectIndexes`), `internal/harness/servers_runtime.go` (the tool).

- **Index.** `<project>/sessions`, a project's only (global refuses it), on
  the memory runner (prose, small; a bulk code ingest does not hold it up).
- **Put.** agentkit's `SessionIndex.Put`, after a fold (the Shaper) or a
  recap (`internal/harness/recap.go`): the span is written to `<session>.folds/<key>.md`
  beside the root session's log (a sub-agent's go under its root's), then
  `rag_sync` of every span file in the directory, each tagged
  `session:<id>` and `kind:<fold|recap>`, titled by the span's first
  request. Current files cost a hash; a file written while dund was down is
  queued at the next Put. A failure is a notice, once until a success.
- **Search.** `session_search` (agentkit `SessionSearchTool`): `rag_search`
  of the sessions index filtered to `session:<id>`. Offered with a dund link
  (`Config.Rag`) and a session log; one system prompt line names it.
- **Other sessions.** `dunctl search --in sessions` also searches the
  project's other sessions (the index without the `session:<id>` filter),
  listed after this session's own hits and marked `(past session)`; a
  proactive search keeps them below code and docs.
- **Retention.** Decided (USER 2026-11-30, rag-autoload-design). `/discard`
  keeps the session's span files and documents: `CloseSession` removes the
  transcript and the rest, stamps `<session>.folds/.closed` with the unix
  time (the sync's `*.md` glob skips it) and sends the spans to dund
  (`KeepSessionFolds`). `PruneClosedFolds` removes those closed more than 30
  days (`SessionKeepDays`): documents (`rag_sync` gone, queued to retry when
  dund is down) and files. It runs at each start of dun, with the other
  housekeeping (`cmd/dun/main.go`), not in dund: dund does not know the
  session directories, so a project not started again for 30 days keeps its
  closed spans until it is. `/discard --forget` removes documents and files
  at once (`ForgetSessionFolds`, `ForgetSession`). A prune by rule removes
  the documents only (`decisions.md`). The 30 days is a constant, not yet a
  `rag` key.

## Built: search priority (session set)

Decided (USER 2026-11-30); `internal/harness/ragboost.go`. The root and every
child note the files they read or write (`withTrack`) in one set on the
root. `dunctl search` (code and docs) asks raglit for 3x the hits, multiplies
a touched file's hits by 1.5 (written) or 1.3 (read), the excess over 1
halving every 10 turns, sorts (stable) and cuts: no raglit change. Not yet:
the proactive search does not boost; the set is not in the session log (a
resume starts empty); the factors are constants, not `rag` keys.
`Harness.BoostStats` counts searches, those with a touched set, those where
a touched hit moved into the shown ones, and, with `DUN_RAG_BOOST_PROBE=1`,
touched files that match the query yet were outside the 3x pool (one probe
search each, at most 3); the root logs the counts at close. Decision rule:
ask raglit's owner for a query-time boost only if outside is over 10% of
probed searches.
### Ingest order and the not-yet-indexed window (2026-12-01)

The boost is query-time only; a file written this turn is queued at turn end
and raglit's runner (FIFO by job id, code and docs together; no priority in
v0.11.0) reaches it later. Two parts:

- **Touched files first.** `rag_index` takes `paths` (`proto.RagIndex.Paths`):
  a small job that checks and queues only those files (the ones the
  workspace ingest rules choose), in the order given, and removes nothing.
  At each turn end, and at start, the session sends one such call (written
  files, latest turn first, then read; at most 64; `touchedFirst`) and then
  the full walk, so the touched jobs get lower ids than the walk's. They still
  wait behind a backlog queued earlier.
- **Not-yet-indexed window.** A touched file is "pending" until a `rag_index`
  that looked at it queued nothing (so dund holds its current bytes; recorded
  by mtime, `touchSet.settle`) or it changes again. `dunctl search` reads
  pending files from disk (at most 24 files, 256 KiB each), matches the
  query's words (a line with at least half of them), and lists one hit per
  file, ahead of the index's hits, as `path:12-14 [0.67] (not yet indexed)`.
  The index's own hits of those files are dropped (stale lines). Output
  stays under the same hit limit and byte cap.
- **Raglit request** (raglit-7f, not required): an enqueue priority (a
  `Priority` on `EnqueueItem`, `claim` ordering by it before id), so a paths
  job overtakes a backlog.

- **Not done.** No removal of documents a session left when dund was down at
  its `/close`; `/clear` does not split the history (same id).

## /rag

The first row is dund's project index: `project index (dund) · up | dund
down | off (DUN_MEMORY=0) · code, docs, memories, strategies, sessions`. It
has no switch. Below it, raglit's provider row (`rag add-on (docs_search) ·
running | starting… | stopped | off · N indexes`, `ServerStateWord`) and
raglit's indexes. With the code link up, the status line says "dund reads
this workspace (always)", and `/rag workspace` says its switch has no
effect.

## /rag projects

Built 2026-11-30 (B6). `/rag projects` is one screen over dund's project sets;
bare `/rag` keeps the index list (attach, `/rag setup` is the model roles) and
its dund row points here. Code: `cmd/dun/ragprojects.go` (the engine side, for
every client), `internal/ragtable` (the columns and the text),
`internal/tui/ragview.go` (the panel), `ragd.Host.projectsLocked` (the rows,
in `dun ps --json` `rag.sets.projects`). Tests: `cmd/dun/ragprojects_test.go`,
`internal/tui/ragview_test.go`, `internal/ragtable`, `internal/ragd/caps_test.go`.

```
/rag projects · dund up · 1 of 4 sets open · dund uses 410 MB of its 3,900 MB budget
caps, read-only - set in ~/.dun/mcp.json under "rag": max_open 4 · idle_close_min 10 · ...
closed sessions' history is kept 30 days, then pruned (the default)
─ projects ──────────────────────────────────────────────────────────────────────────
   project  pin     state   files    size  last index
 > dun      pinned  open    3,120   48 MB  2m ago        ← this session
   aw4      –       closed      –    7 MB  never
─ keys ──────────────────────────────────────────────────────────────────────────────
enter  index dun now: scans its files and queues the changed ones; ...
p      unpin: dund stops indexing it on a schedule; its index stays on disk ...
d      closed sessions' history: 30 → 60 days for every project; ...
```

- **Columns.** project (slug), pin, state, files, size, last index. State:
  `open` (a job, search or backfill runs in the set), `idle` (open, nothing
  running), `closed` (on disk only). `files` is the documents of the main
  checkout's code and docs indexes, counted while the set is open (at most
  every 30 s); a closed set shows `–`: it is not opened to count. `size` is
  the set's bytes on disk. `last index` is the last `rag_index` call since
  dund started, else the newest index file's change time. Order: this
  session's project, then open and idle, then closed. This session's project
  is listed even when it has no index (enter indexes it). Not built: `hits
  read` (the meter of "Metrics" does not exist yet).
- **A project's directory** is known from the pinned list, a running session
  or this workspace. A row with none can be neither pinned nor indexed from
  here; the panel says so on the row's keys.
- **Keys.** `enter` index now (a `rag_index` of the directory through dund:
  the walk is immediate, the jobs run after it); `p` pin or unpin (writes
  `rag.pinned` in the user file `$DUN_HOME/mcp.json`; dund reads it within 30
  s); `d` and `D` cycle closed-session history 7, 14, 30, 60, 90 days for
  every project (user file) or the selected project (its `dun.local.json`);
  `r` reads dund again. The pane under the table states each key's effect for
  the selected row (LEN-9).
- **Read-only.** The caps (`max_open`, `idle_close_min`, `rss_budget_pct`,
  `autoload_every_min`, `autoload_max_mb`) are shown with the file that sets
  them: the user `mcp.json` (the decision above; "config.json" was a slip).
  The search boost factors are shown as read-only: they are not config keys.
- **Sources** (built 2026-12-01, "Sources: on and off" below). `1`-`4` flip
  code, docs, sessions, memory for the selected project (written to its
  `dun.local.json`; the key is removed again when the new value is what every
  project has), `!` `@` `#` `$` flip them for every project (user file), `x`
  drops the indexes of the sources that are off. A row with off sources ends
  with `off: docs 3 MB`; the pane under the table states each key's effect.
  Text clients: `/rag projects source <code|docs|sessions|memory> <on|off|unset>
  [--global | --project <project>]` and `drop <project> [source]`.
- **Model stages** are shown in the status pane (see "Stages are explicit").
- **Retention.** Decided (USER 2026-11-30, rag-autoload-design). `/discard`
  keeps the session's span files and documents: `CloseSession` removes the
  transcript and the rest, stamps `<session>.folds/.closed` with the unix
  time (the sync's `*.md` glob skips it) and sends the spans to dund
  (`KeepSessionFolds`). `PruneClosedFolds` removes those closed more than 30
  days (`SessionKeepDays`): documents (`rag_sync` gone, queued to retry when
  dund is down) and files. It runs at each start of dun, with the other
  housekeeping (`cmd/dun/main.go`), not in dund: dund does not know the
  session directories, so a project not started again for 30 days keeps its
  closed spans until it is. `/discard --forget` removes documents and files
  at once (`ForgetSessionFolds`, `ForgetSession`). A prune by rule removes
  the documents only (`decisions.md`). The 30 days is a constant, not yet a
  `rag` key.

## Built: search priority (session set)

Decided (USER 2026-11-30); `internal/harness/ragboost.go`. The root and every
child note the files they read or write (`withTrack`) in one set on the
root. `dunctl search` (code and docs) asks raglit for 3x the hits, multiplies
a touched file's hits by 1.5 (written) or 1.3 (read), the excess over 1
halving every 10 turns, sorts (stable) and cuts: no raglit change. Not yet:
the proactive search does not boost; the set is not in the session log (a
resume starts empty); the factors are constants, not `rag` keys.
`Harness.BoostStats` counts searches, those with a touched set, those where
a touched hit moved into the shown ones, and, with `DUN_RAG_BOOST_PROBE=1`,
touched files that match the query yet were outside the 3x pool (one probe
search each, at most 3); the root logs the counts at close. Decision rule:
ask raglit's owner for a query-time boost only if outside is over 10% of
probed searches.
- **Not done.** No removal of documents a session left when dund was down at
  its `/close`; `/clear` does not split the history (same id).

## /rag

The first row is dund's project index: `project index (dund) · up | dund
down | off (DUN_MEMORY=0) · code, docs, memories, strategies, sessions`. It
has no switch. Below it, raglit's provider row (`rag add-on (docs_search) ·
running | starting… | stopped | off · N indexes`, `ServerStateWord`) and
raglit's indexes. With the code link up, the status line says "dund reads
this workspace (always)", and `/rag workspace` says its switch has no
effect.

## /rag projects

Built 2026-11-30 (B6). `/rag projects` is one screen over dund's project sets;
bare `/rag` keeps the index list (attach, `/rag setup` is the model roles) and
its dund row points here. Code: `cmd/dun/ragprojects.go` (the engine side, for
every client), `internal/ragtable` (the columns and the text),
`internal/tui/ragview.go` (the panel), `ragd.Host.projectsLocked` (the rows,
in `dun ps --json` `rag.sets.projects`). Tests: `cmd/dun/ragprojects_test.go`,
`internal/tui/ragview_test.go`, `internal/ragtable`, `internal/ragd/caps_test.go`.

```
/rag projects · dund up · 1 of 4 sets open · dund uses 410 MB of its 3,900 MB budget
caps, read-only - set in ~/.dun/mcp.json under "rag": max_open 4 · idle_close_min 10 · ...
closed sessions' history is kept 30 days, then pruned (the default)
─ projects ──────────────────────────────────────────────────────────────────────────
   project  pin     state   files    size  last index
 > dun      pinned  open    3,120   48 MB  2m ago        ← this session
   aw4      –       closed      –    7 MB  never
─ keys ──────────────────────────────────────────────────────────────────────────────
enter  index dun now: scans its files and queues the changed ones; ...
p      unpin: dund stops indexing it on a schedule; its index stays on disk ...
d      closed sessions' history: 30 → 60 days for every project; ...
```

- **Columns.** project (slug), pin, state, files, size, last index. State:
  `open` (a job, search or backfill runs in the set), `idle` (open, nothing
  running), `closed` (on disk only). `files` is the documents of the main
  checkout's code and docs indexes, counted while the set is open (at most
  every 30 s); a closed set shows `–`: it is not opened to count. `size` is
  the set's bytes on disk. `last index` is the last `rag_index` call since
  dund started, else the newest index file's change time. Order: this
  session's project, then open and idle, then closed. This session's project
  is listed even when it has no index (enter indexes it). Not built: `hits
  read` (the meter of "Metrics" does not exist yet).
- **A project's directory** is known from the pinned list, a running session
  or this workspace. A row with none can be neither pinned nor indexed from
  here; the panel says so on the row's keys.
- **Keys.** `enter` index now (a `rag_index` of the directory through dund:
  the walk is immediate, the jobs run after it); `p` pin or unpin (writes
  `rag.pinned` in the user file `$DUN_HOME/mcp.json`; dund reads it within 30
  s); `d` and `D` cycle closed-session history 7, 14, 30, 60, 90 days for
  every project (user file) or the selected project (its `dun.local.json`);
  `r` reads dund again. The pane under the table states each key's effect for
  the selected row (LEN-9).
- **Read-only.** The caps (`max_open`, `idle_close_min`, `rss_budget_pct`,
  `autoload_every_min`, `autoload_max_mb`) are shown with the file that sets
  them: the user `mcp.json` (the decision above; "config.json" was a slip).
  Sources (code, docs, sessions, memory) and the search boost factors are
  shown as read-only: neither is a config key. Making a source switchable
  needs a decision on what off means (stop updating, stop searching, or drop
  the index) and gates in the ingest, search and memory paths.
- **Retention.** New key `rag.session_keep_days` (default 30), global with a
  project override (`mcpserver.SessionKeepDays`); dun prunes with it at its
  start (`PruneClosedFolds`).
- **Text.** Every other client (ACP, `dun` one-shots) gets the same table as
  text from `/rag projects` (ACP puts it in a code block), and the operations
  as words: `/rag projects pin|unpin|index <project>`, `keep <days|unset>
  [--global | --project <project>]`.

## Built: worktree branches

USER 2026-11-09: worktrees are raglit branches. Code: `internal/ragd/branch.go`,
`internal/ragd/index.go`, `internal/dund/ragindex.go`, `internal/fsutil`
(`Canon`). Tests: `internal/ragd/branch_test.go`.

- **Path spelling.** Every root and path dund stores or filters by is
  `fsutil.Canon`: `filepath.EvalSymlinks`, then `Clean`; a path that does not
  exist keeps its missing tail on its nearest existing ancestor, resolved. A
  document path is the canonical root joined with the file's path below the
  root as walked (a symlink inside the tree is not resolved). Applied to the
  `rag_index` root (`ragIndex` walks the canonical root), the files given to
  `Host.Index` (`canonFiles`), the search `root` and `path_prefix`
  (`canonPrefix`), and the session's root (`internal/harness/codesearch.go`). Why: raglit
  translates worktree paths by string prefix and resolves no symlinks, and
  `WorktreeOf` returns git's resolved path; `/tmp` is a symlink on macOS.
  Documents an index got before this rule under another spelling are not
  removed by a walk (it removes only under the canonical root).
- **Branch.** `rag_index` on a linked worktree (`raglit.WorktreeOf`, cached
  per root) opens the project's code and docs indexes as branches of the
  main checkout's (`raglit.OpenBranch(parent, branch, worktree, main)`), at
  `<rag>/<project>/branches/<base>-<8 hex of sha256(root)>/{code,docs}/`.
  The walk writes to the branch only: a changed or new file is queued in the
  branch, a file identical to the main checkout's is current through the
  overlay (raglit translates its path, so it is not copied), and a deleted
  file is removed, which tombstones it in the branch. The main checkout's
  index is never written by a worktree's walk.
- **Main checkout first.** When the project has no code or docs index yet,
  `ragIndex` indexes the main checkout first (`Host.Index` refuses a worktree
  whose main checkout is not indexed). A file the main checkout's index has
  a pending or running job for is not queued in the branch (`deferred`): its
  job would read it before the parent holds it, and the branch would keep a
  copy of an unchanged file. The next `rag_index` decides it.
- **Segmenter.** Under a new segmenter runtime a branch re-reads only the
  files it holds itself (`BranchDiff`); the main checkout's `rag_index`
  re-reads the rest.
- **ErrParentOnly.** The walk's writes are enqueue, `SetMeta` and
  `RemoveDocument` (a tombstone on a branch); none writes a parent's
  document. An `ErrParentOnly` from it is returned as an error naming the
  branch, never skipped.
- **One handle per index file.** A branch opens with `OpenBranchOn` over
  dund's cached parent store (`Host.stores`), not `OpenBranch`, which opens
  a second handle on the parent. The branch's `Close` leaves the parent
  open; `closeStores` closes branches first, then parents. GC and start-up
  read a branch's `BranchMeta` with `ReadBranch`.
- **SQLITE_BUSY.** Fixed in raglit v0.8.1 (`_txlock=immediate` in the DSN:
  an FTS5 config read inside a deferred BEGIN on a fresh pooled connection
  returned SQLITE_BUSY at once). dund keeps no retry around removes.
- **Search.** `rag_search` with a `root` that is a worktree, on code or docs,
  searches the branch (raglit overlays the parent at worktree paths; a main
  checkout path does not resolve through it). A worktree with no branch yet
  answers no hits and a note. Without `root`, or for the main checkout, the
  project's index as before.
- **GC.** `raglit.GCBranches` over every branch home,
  `<rag>/*/branches/*/{code,docs}` (the directories that exist); alive is
  "the branch.json root is a directory". At dund start (`ragd.Open`, before
  any index opens) and by `dun dund rag gc` (`rag_gc` → `rag_gced
  {branches, removed}`), which first closes an open branch whose root is
  gone.
- **Start.** `ragd.Open` opens every branch on disk whose parent index is
  there, with the roots from its `branch.json`, so jobs queued before a
  restart run again.
- **Includes do not survive removal.** `/rag include` (the raglit extension's
  `include` command, `examples/extensions/raglit/extension.json`) targets
  `{{index}}`, the membership set for this directory on this branch
  (`RaglitIndex`, `internal/mcpserver/defs.go`): in a worktree that is the
  worktree's index, `<dir>-<branch>`. An include is a watch root (or one read)
  in that index's raglit config, so it belongs to the worktree's index. When
  the worktree is removed — `PruneWorktrees` (a stale one with no work) or
  `RemoveWorktree` (`/close`) — `dropIndexFor` (`internal/harness/prune.go`)
  drops that index, and the includes stop applying: the included files are no
  longer indexed on any of the project's remaining indexes. They are not
  re-indexed. The main checkout's index holds the main checkout's files, and
  the pool — the shared cache of extract/OCR/segment/embed, which the drop
  deliberately does not touch — is a cache, not an index: nothing is
  searchable from it, and a later include of the same files replays it with no
  model calls. To keep included files indexed, include them in the main
  checkout's index (or re-include them after the removal), not in the
  worktree's. The raglit config of the dropped index is gone with it; there is
  no list of its former include roots to replay.
- **Old copies.** dund before branches indexed a worktree as a second copy
  in the project's index, filtered by path. The first `rag_index` of the
  main checkout removes them, once per index (`dropOutside`, meta key
  `dund_outside_root_dropped`): every `file://` document whose path, by
  `fsutil.Canon`, is not under the root. Only when the root is a checkout's
  top (`<root>/.git` a directory); a subdirectory root skips it. Not at
  start: dund does not know a project's root until a `rag_index` names it.
  A project slug two repos share (the same base name) loses the other
  repo's documents once; its next `rag_index` queues them again.
- **Measured** (2026-11-09, temp DUN_HOME, FTS only, the main checkout
  `~/local/src/iodesystems/dun` at d01114e, then this worktree, branch
  `ragcore-dund`, 61 tracked files changed and 4 untracked new ones): parent
  code 756 and docs 47 documents (29.5 MB and 5.4 MB on disk); the branch's
  own code 60 (28 added, 32 changed) and 1 tombstone, docs 5 (1 added, 4
  changed) (7.1 MB and 1.7 MB on disk). The worktree's `rag_index` call 0.75 s
  (62 code and 5 docs files queued, 766 current, 1 removed); its jobs done
  5.6 s after; 6.4 s in all. The main checkout's jobs took 70 s.

## Built: rag in dun ps

USER 2026-11-17: `dun ps` must cover rag activity. Ingest and embedding run
in the dund process, so the process table shows them as dund's CPU only.
Code: `internal/ragd/meter.go`, `proto/procs.go` (`ProcRag`),
`internal/procps/rag.go`, `internal/psview`. Tests: `internal/ragd/meter_test.go`,
`internal/procps/rag_test.go`, `internal/psview/rag_test.go`,
`internal/dund/procs_rag_test.go`.

- **Meters.** One per open index (a branch its own), counted at dund's seams
  into raglit, not inside it: the job's fetch (`Worker.Fetcher` set in
  `NewWorker`: one file per job taken), the index's embed client (a
  `meteredVector` over the Host's `embedRoute`, one `Embedder` per index and
  kept, as raglit compares an index's embedder by identity: one embed
  request, its inputs the chunks, tokens estimated as characters/4, as
  raglit's usage hook does), and `ingestText` (a file of one chunk). A
  search's query embedding is counted in flight only. Totals are atomics;
  the last minute is 12 buckets of 5 s under the meter's mutex, one add per
  event, no allocation. A call cut off by a stop is not an error.
- **Queue.** Read from the index's job table when dun ps asks (`poll`): the
  pending jobs (a page of 1000; more reads as `1000+`), the running ones,
  and the newest failed job. At most every 2 s, and every 60 s for an index
  idle 10 minutes with nothing queued.
- **State.** backed-off (work, and the embed model's admission channel cools
  down after a 429: raglit `Channels.Stats`), embedding (a request in
  flight), ingesting (jobs queued or running, or an event in the last 5 s),
  error (the last error is newer than the last success and under 10 minutes
  old), else idle.
- **Answer.** `procs` gains `rag {embed, indexes}` (dund's Server adds it to
  `Service.Procs`) and each session its `project` (`harness.ProjectSlug`,
  cached per workspace). Every index is listed: the indexes are dund's, not
  a principal's.
- **Table.** Under dund's row: the embed backend, one line per index active
  in the last 10 minutes, in the SESSION column the session(s) whose
  project it is (`+N` more; `(global)`, `(none)`), then `N idle indexes`.
  `--json` has every index (`rag`, `rag_idle`). In `--watch`, an index's
  line is selectable and enter shows its counters.
- **raglit daemon.** `procps.RaglitIndexes` is the hook for the indexes
  under the raglit daemon's row, from `raglit status --json --all`, which
  raglit does not have yet. nil: not read.

## Built: caps and pinned auto-load

USER 2026-11-30 (roadmap item 4): do not overload the machine with open
indexes. Design from poly-lsp-mcp's fleet caps (`docs/rag.md` at d9123d4f,
"Design: auto-load, caps and priority"); Carl accepted: a pinned list, no
recent-project auto-index, caps read-only in `/rag`, set in dun.json,
global only. Code: `internal/ragd/caps.go`, `internal/dund/ragauto.go`,
`mcpserver.RagConfig`. Tests: `internal/ragd/caps_test.go`,
`internal/dund/ragauto_test.go`, `internal/mcpserver/raglobal_test.go`.

The unit is the **project set**: a project's `code` and `docs` Stores and
their worktree branches. Memories, strategies and sessions are not capped.
A close frees memory only; the next search or `rag_index` reopens the set
from disk (`store`), with no re-index. At dund start every set on disk opens
(its queued jobs resume), then the caps apply with each set's last use set
to its index file's mtime.

| Key (user `mcp.json`, `rag` section) | Default | Effect |
|---|---|---|
| `max_open` | 4 | sets open at once; over it the least recently used closes (`lru`) |
| `idle_close_min` | 10 | a set with no search and no job this long closes (`idle`) |
| `rss_budget_pct` | 25 | over this share of RAM for dund's RSS, the largest set (index bytes on disk) closes, one per sweep (`memory`); Linux only |
| `pinned` | [] | project roots indexed at start and every `autoload_every_min` |
| `autoload_every_min` | 60 | |
| `autoload_max_mb` | 1024 | a pinned project whose index on disk is larger is skipped, logged |

A project's dun.json that sets one of these has it ignored and logged once
(`LoadRag`). The dund re-reads the user file every 30 s (`ragAutoTick`), so
a change applies without a restart.

**Busy is never closed.** A set is busy while a search, ingest, tag, forget,
sync, jobs or index call holds it (`Host.hold`), while a vector backfill
runs, or while a job is pending or running in any of its Stores. Over
`max_open` with every other set busy, the set stays open and the sweep logs
it (`skipped`). One race remains: the runner may take a Store pointer in the
instant before a close of an idle set; its claim then fails and the job is
retried on the next open.

**Pinned schedule.** One pinned project per tick, in list order, when it is
due and no job is queued or running in any open code or docs index (a
session's job, or the previous pinned project's). A pinned project is a set
like any other: it idles out 10 minutes after its jobs finish and reopens at
its next due time.

**Metrics** (`dun ps --json`, `rag.sets`): open and max sets, `rss_mb`,
`ram_mb`, `budget_mb`, closes by reason, skipped sweeps, and per project the
last `rag_index` call's duration (walk and queue; the jobs run after it).
The `/rag projects` panel shows the caps (read-only there per the decision;
"/rag projects" below). Not built: sources as config.

### Measured: dund RSS by open sets

2026-11-30, a test dund (own temp rag root, FTS only: no embed model, so no
vectors), Linux, `VmRSS` after a GC and `FreeOSMemory`, each row a fresh
process opening k of eight real repos under `~/local/src/iodesystems` (raglit,
corrallm, gwag, zdx-go, homelab-horizon, emuni, zest, autowork3; read-only
sources) and running 10 searches in each set's code and docs:

| Open sets | Index bytes on disk | dund RSS | Over empty |
|---|---|---|---|
| 0 | 0 | 23 MB | 0 |
| 1 | 25 MB | 38 MB | +15 MB |
| 4 | 144 MB | 69 MB | +46 MB |
| 8 | 247 MB | 99 MB | +76 MB |

About 10 MB per set, 30-45% of the set's index bytes on disk. Closing
back to one set freed 29 MB of 99 (RSS after `FreeOSMemory`, same process).
The defaults stand: 4 sets cost about 50 MB, so `rss_budget_pct` 25 binds
only on a small machine (it is 1 GB at 4 GB RAM). Not measured: vectors
(an index with an embed model holds more per set) and a set mid-ingest.
Re-measure with an embed model before lowering `max_open` for memory.

## Design: auto-load, caps and priority

Partly built: the caps and pinned auto-load (above), the search boost and
session retention ("Search priority", sessions) and `/rag projects` are in;
sources are not config keys yet. The design as agreed: USER 2026-11-30 (roadmap item 4): "configure project auto load
(consider poly-lsp for strategies of not overloading), we[b] and files read
get bumped priority for ragging, yeah, symbols, docs, and even past sessions
would be great (configurable of course within a /rag tui)". Decisions for
Carl are marked **D1..D5**, each with a recommendation.

**Today.** Only a root session's workspace is indexed unprompted, at start
and turn end (above). `Host.open` keeps every Store it opens until
dund stops (`closeStores`): no cap, no idle close. The open itself (sqlite
schema, fsync) runs off `h.mu`, one per index name (`openOnce`): a slow
one blocks no call for another index, and Close waits for it off the lock.
The embed record's write at an open (`embedSync`) and a re-embed's drop and
record run off it too, one re-embed per index. Search ranks
by raglit's score only; the session's reads and writes do not count.
`/close` removes the session's folds (`ForgetSessionFolds`). `fetch` and
`web` results are not indexed.

### Model: poly-lsp-mcp's fleet caps, adapted

poly-lsp-mcp (`docs/design.md`, "Child LSP fleet caps", root lifetime,
`--proactive-open`) bounds a daemon that serves many roots. dund's unit is
the **project set**: a project's code and docs Stores and their worktree
branches. Memories, strategies and sessions are not capped (one Store each
per project, prose; not measured).

| poly-lsp-mcp | dund |
|---|---|
| `--lsp-max-children` 4, LRU stop | `max_open` 4 project sets; over it, close the least recently used set's Stores |
| `--lsp-idle-stop` 10m | `idle_close_min` 10: close a set with no search and no job for 10 minutes |
| `--lsp-rss-budget-pct` 25, largest first | `rss_budget_pct` 25 of RAM for dund's RSS: close the largest open set |
| `--idle-roots-mb` 1024 | `autoload_max_mb` 1024: no auto-load of a project whose index on disk is larger |
| never stop a busy child | never close a set with a job running or a search in flight; open over the cap and log it |
| `--proactive-open` off | auto-load beyond session workspaces is off by default |

A close frees memory only; the next search or `rag_index` reopens the set
(`OpenHome`, not a re-index). Not measured: an open set's memory. Measure
dund's RSS with 1, 4 and 8 open sets before the defaults ship.

### Which projects are indexed without being asked

- **Session workspaces**: as today.
- **Pinned**: `rag.pinned`, a global list of roots. dund queues an
  incremental `rag_index` of each at start and every `autoload_every_min`
  (60), only while the code+docs runner has no session job queued.
- **Recent**: workspaces of sessions active in the last `recent_days`.
  Same queueing as pinned.

**D1. Recent auto-load: on or off by default?** Recommendation: off
(`recent_days` 0). Pinned covers the wanted projects; recent indexes
projects nobody asked for, the cost poly-lsp-mcp removed with
`--proactive-open` off. An auto-loaded set counts against `max_open` and is
closed first (it has no session).

### Priority: what the session touched

The harness keeps a **session set** per root session: paths read
(`file_read`) or written (edit tools), each with its turn, and URLs
fetched. In the session log, so a resume keeps it.

- **Rerank in dun.** `codeFinder` and the `search` tool ask raglit for
  `limit × 3`, then multiply a hit's score by `boost_written` (1.5),
  `boost_read` (1.3), and decay the boost by half every `boost_halflife`
  turns (10); then cut to `limit`. No raglit change.
- **Query-time boost in raglit** (a `RagSearch.Boost {paths, weight}` that
  ranks before the cut): better when the boosted file is outside the top
  `limit × 3`. raglit is held at v0.11.0; a change goes to its owner.

**D2. Rerank in dun now, or ask raglit for a query-time boost?**
Recommendation: rerank in dun; measure how often a session-set file is
outside the pool (metric below), and ask raglit's owner only if that is
over 10% of searches.

### Sources

| Source | Index | Change |
|---|---|---|
| code | `<project>/code` | none; the session set boosts it |
| docs | `<project>/docs` | none |
| symbols | `<project>/code` (fragments carry `symbol`) | a hit whose `symbol` holds a query term gets `boost_symbol` (1.2); no new index |
| web | `<project>/sessions`, tagged `session:<id>` `kind:web` | a `fetch`/`web` page, as text, at fetch; in the session set |
| sessions | `<project>/sessions` | `session_search` may drop the `session:<id>` filter: `scope: project` |

**D3. Web pages: keep with the session, or index into docs?**
Recommendation: with the session (`kind:web`), so retention below applies
and a page does not crowd the project's docs. Size cap per page: the
existing `max_file_kb`.

**D4. Past sessions: search other sessions of the project by default?**
Recommendation: yes, as a second group in proactive search ranked below
code and docs (`surfacing.md`), and `session_search scope: project`.

### Sources: on and off

Built 2026-12-01 (Carl's decision B). "Off" means "do not index these
things": for a project, a source (code, docs, sessions, memory) set to false
under `rag.sources` (`mcpserver.RagConfig.Sources`, global in the user file,
a project overrides per source in its `dun.json` or `dun.local.json`; absent
is on).

| Where | Effect when off |
|---|---|
| dund `rag_index` (`ragd.Host.Index`) | the source's files are not walked or queued, and what is already indexed is not pruned |
| dund `rag_ingest`, `rag_sync` | ingest is refused (error); sync is a no-op (nothing queued, nothing removed) |
| dund `rag_search` | no hits, a note says the source is off |
| `dunctl search`, the prompt line naming it | the source is not in `--in`'s list and is not asked; `--in <source>` says it is off |
| proactive recall | code and docs come through dund search (above); sessions: no session index in the session; memory: no memory link |
| `/rag projects` | shows per source on/off, where it is set (`project`, `global`, `default`) and the size an off index keeps |

dund asks the config, so a switch takes effect at once for dund (a 3 s
cache, `dund.SourceGate`); a running session's own links (memory, session
index, code link) follow at its next start. dund finds a project's
directory from the last `rag_index` call or a running session's workspace;
with neither, only the user file's value applies.

The existing index stays on disk and is shown with its size. `/rag projects
drop <project> [source]` (key `x`) deletes the indexes of the sources that
are off (`rag_drop`, `ragd.Host.Drop`: refused while a job runs in the
index); turning the source on after a drop builds the index from scratch,
and after no drop resumes from the kept index (stale until the next index).
A source that is on is not dropped (switch it off first), so dund does not
rebuild it at once.

**Memory off and `DUN_MEMORY=0`.** The same effect for the memory source, in
a smaller scope. `DUN_MEMORY=0` is one session's env: no dund link, so no
memory tool, no recall, no code or session search either. `rag.sources.memory
= false` is persistent config for one project (or all): `memLink` and
`stratLink` return nil, which is what the missing link does, so the memory
tool and recall are absent in sessions of that project; dund does not ingest
or search the notes and strategies indexes. Code, docs and sessions are
unaffected. Notes already written stay on disk; `memory` off does not delete
them (drop deletes only dund's index of them, which re-enabling rebuilds from
the files).

### Retention of session documents

Decided (USER 2026-12-01, roadmap decision 3): "past-session index kept 30
days, then pruned (not deleted at /close)". `/close` tags the session's
documents `closed:<unix>` (`rag_tag`) and keeps them; dund removes those
older than `session_keep_days` (30) at start and daily. `/close --forget`
removes them now (today's behavior). A prune keeps its rule.

### Config keys and scope

The `rag` section of dun.json (`mcpserver.RagConfig`, layered by
`LoadRag`: user file, then the project's). dun's config is JSON
(`decisions.md`, "Two config files"), not CFG-1 properties: an existing
divergence, not new here. `pinned` holds machine paths: user file only.

| Key | Scope | Default |
|---|---|---|
| `max_open`, `idle_close_min`, `rss_budget_pct` | global (dund-wide; a project value is ignored, logged) | 4, 10, 25 |
| `pinned`, `recent_days`, `autoload_every_min`, `autoload_max_mb` | global | [], 0, 60, 1024 |
| `sources` {code, docs, sessions, memory} (built; `symbols` and `web` are not sources, "Sources" above) | global, project overrides per source | all true |
| `boost_read`, `boost_written`, `boost_symbol`, `boost_halflife` | global, project overrides | 1.3, 1.5, 1.2, 10 |
| `session_keep_days` | global, project overrides | 30 (decided) |

Env overrides the same keys (`DUN_RAG_MAX_OPEN`, ...), CFG-3. The caps are
global because one dund serves every project; a project cannot raise them.

### /rag

Built as `/rag projects` ("/rag projects" above), with differences recorded
there. One screen. Under dund's row (unchanged), a table of project sets, the
current project first, then open, then closed:

`project · pin · state · files · size · last index · hits read`

state is one word (`indexing`, `open`, `closed`), the same word and color
in `dun ps` (DES-5); numbers right-aligned with units and separators
(DES-7); empty state "no project indexed yet" (DES-8). Then the sources row
as five toggles, and the boost values. The primary action is enter on
the selected row (DES-1): index now. `p` pins or unpins; the consequence
is in the pin column ("indexed at start, hourly"), not behind the key
(LEN-9, LEN-11). Caps and retention are advanced (GEO-6): one `settings`
row opens them. No help paragraph (LEN-12).

**D5. Edit in /rag, or show only and edit dun.json?** Recommendation:
edit sources, boosts and pinned in /rag (written to the project or user
file the row names); caps are read-only in /rag and set in dun.json.

### Metrics

Per project set, kept by the meter (`internal/ragd/meter.go`), in `dun ps
--json`, `/rag` and a new `dun dund rag stats --json`:

- index time (first, last incremental; call to last job done); dund RSS,
  open sets, closes by reason (`cap`, `idle`, `budget`);
- searches, hits shown, **hits read** (a hit whose path the session then
  read within 2 turns), hits from the session set, and searches where a
  session-set file was outside the `limit × 3` pool (D2's measure);
- session documents kept and removed by retention.

dund has no `/metrics` endpoint (METRICS-1: out of scope here).

## A rag interface, two backends (2026-12-16)

aw4 i_1m9zsz14f2en8y9cd72xqg asked for RAG as a system service: indexes
on the system's hosts, queried over its links. Carl (2026-12-16): port a
smaller subset of raglit, "perhaps just the spaces, queue, and
processing, definitely under a separate package", and "a simple interface
here that we can responsibly implement, or delegate it to raglit".

Built, as a library that nothing calls yet (`internal/ragd`,
`internal/raglit` and dund's rag are unchanged):

- `internal/rag`: `Backend` (Spaces, Enqueue, Process, Jobs, Search,
  Forget, Close) and its types. A `Space` is `{Owner, Name}`, the host
  that keeps it and the index's name there, written `<owner>__<name>` as
  raglit's namespaced index names are; it lives in
  `<root>/<owner>/<name>`. A source is a local file by absolute path.
- `internal/rag/port`: the port, from raglit 715238e. The queue
  (`ingest_jobs`, insert-unless-pending in one statement, a batch in one
  transaction, the one-statement claim), the worker (claim, run, done or
  error; a stop puts the job back), and the stages read → extract →
  fragment → embed → commit, with the commit and the job's end in one
  transaction. Plain text and Markdown only; any other bytes fail at
  extract. One SQLite file per space with FTS5; fragments are raglit's
  `OverlapFragments`; an optional `Embedder` (which `*raglit.Embedder`
  satisfies) adds vectors, and search fuses bm25 with a cosine scan.
- `internal/rag/delegate`: the same interface handed to raglit's engine,
  one `raglit.Home` per space, the library `internal/ragd` already pins.
- `internal/rag/ragtest`: the contract. Both backends run it in their own
  tests. The delegate links raglit in, so it needs no built fixture and
  is never skipped.

Not ported: OCR, PDFs, figures, email, audio, tagging, ACLs,
attestations, the pool, lanes, LLM segmentation, model plumbing. Not
built: a background runner (Process drains on the caller's goroutine),
the link transport, and any wiring into dund or the desk.

## Slices

1. raglit: split attest into types and service; semver tags (raglit's call).
2. dund hosts ragcore: the socket API for search, the job runner, config.
   Built (above); branch commands are not.
3. Model-role configuration and the four probes. Built (above).
4. Field filters before ranking (needed by memory).
5. dun memory and surfacing move to dund; `/rag on` stops being needed for memory.
   Built (above).
6. ANN vector index, when an index outgrows the scan.

## Open

- **Trust domain: decided (USER 2026-11-07, relayed by raglit-a4).** dund is
  its own trust domain, so embedding raglit's engine is approved in principle.
  raglit's rule (2026-10-30: always through the daemon, no embedded mode) keeps
  holding for raglitd and raglit web, with ACL, keys, Registry and OIDC; none of
  that goes into dund. dund opens its Stores directly (`raglit.OpenHome`, one
  Home per index) and is the single writer; a dund index is not reachable by raglit
  clients.
- **Scope: decided.** dund keeps exactly four indexes: **code, documentation,
  memories, strategies**; a fifth, **sessions** (folded history), was added
  USER 2026-11-17. Strategies is new: the learned, reusable approaches
  from the learning-phase design (churn → resolved candidate → lesson), kept
  apart from memories so a lesson's retrieval is not crowded by project facts.
  The user's constraints share it, marked by `kind` (`strategies.md`). The
  learning phase's first slice is built (`strategies.md`, "Learning phase").
- **Organization: dund's own** (USER, relayed by raglit-a4). dund uses none of
  raglit's organization: no Registry, no Home layout, no `project:<ns>`
  namespaces, no `/mcp/{project}` keys. dund decides which Stores exist (for
  example per project, plus a global set of code, docs, memory and strategy)
  and where their files live, and opens each with `raglit.OpenHome` (a bare
  `Open` has no Home: no originals or page images). What
  dund needs from raglit: Store, Hit and the job API, stable and tagged.
- The four indexes are **for dund itself** (USER, relayed by raglit-a4): they
  serve dun's own work. The user's document corpora stay on raglitd. OCR and
  PDF/image extraction are in dund's first slice anyway (USER, relayed by
  raglit-a4).

- The tree watcher: raglit's to build (USER 2026-11-09). Worktree branches
  are built (above).
- ragcore API stability and versioning between raglit and dun.
- Merge for branches (raglit P6): needed when a sub-agent's index changes should
  land in the parent.
