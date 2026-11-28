# generated — do not edit · tools-hash 40cd15ed994cb7ceafcce8fca04eb149465b31cbb74e977959e6e986854a1af9 · generator test-1
"""MCP server raglit: generated bindings, one function per tool."""
from __future__ import annotations

from typing import Any, Dict, List, Literal, Optional, TypedDict, Union, cast

from dun_mcp._runtime import McpError, Result, call_tool  # noqa: F401

SERVER = "raglit"
TOOLS_HASH = "40cd15ed994cb7ceafcce8fca04eb149465b31cbb74e977959e6e986854a1af9"


def branch_diff(*, branch: str, **extra: Any) -> Result:
    """What a branch index changed against its parent (read-only; changes nothing). Returns {name, parent, changes:[{path, change, title}]} where change is \"added\" (new on the branch), \"changed\" (a different copy), \"same\" (a byte-identical copy) or \"deleted\" (removed in the branch). `branch` names the branch index.
    
    Args:
        branch: branch index name
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"branch": branch}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "branch_diff", _args, "c12ff4a8f0fba2c9d47ec07a53f94820b19e2de8d70143a311448af5a89944e2", typed=False))


def branch_list(*, index: Optional[str] = None, **extra: Any) -> Result:
    """List the BRANCH indexes (read-only; changes nothing). Each entry is {name, parent, created_at, last_accessed_at, documents} where documents is the branch's OWN local diff count, not the overlaid total. `index` restricts the list to the branches of that parent index; omit it for all readable branches. An index with no branches returns an empty list, not an error.
    
    Args:
        index: parent index whose branches to list; empty = all readable branches (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if index is not None:
        _args["index"] = index
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "branch_list", _args, "fb4d95417a563a363181834641c202ede66526a7943c7f038d1c4546390cb27d", typed=False))


def forget(*, paths: List[str], index: Optional[str] = None, **extra: Any) -> Result:
    """Drop documents from an index, with their page images. Files on the user's disk are untouched; an uploaded file is deleted with its document. Paths are file paths or file:// URLs; either spelling drops the document however it was ingested. Nothing stops a later ingest from adding a path back. Returns {index, forgotten, paths}.
    
    Args:
        index: index (default: the default index) (optional)
        paths: documents to drop
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"paths": paths}
    if index is not None:
        _args["index"] = index
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "forget", _args, "d5ab26fe5f4cefac11489dad0d68a7afe6b5375133dc0895cbd57734a5bb1360", typed=False))


def get_document(*, path: str, from_: Optional[float] = None, index: Optional[str] = None, max_chars: Optional[float] = None, offset: Optional[float] = None, page: Optional[float] = None, query: Optional[str] = None, to: Optional[float] = None, **extra: Any) -> Result:
    """Get a document's indexed TEXT (reassembled from fragments in page order) as JSON {index,path,title,pages:[{page,text}],text,truncated}. `path` is a document path (the doc_id from a search hit) OR a unique filename substring — ambiguous matches return an error listing the candidates. Optional `page` (single) or `from`/`to` (inclusive page range); `max_chars` caps the WHOLE response — `text` and the `pages` array are cut at the same offset, so it bounds what you take back. `offset` starts `text` at a character offset into the page-range text, to page into a long single-page document without re-fetching the head. `query` returns only the fragments of this document whose text contains it, in document order — where a term appears, without the full text. `index` restricts the lookup; omit to resolve across all indexes. Omit `offset` and `query` for the plain read.
    
    Args:
        from_ (wire name \"from\"): first page of an inclusive range (optional)
        index: restrict lookup to this index (or comma-separated set); empty = all (optional)
        max_chars: cap on the returned text, pages included (0 = uncapped) (optional)
        offset: start `text` at this character offset into the page-range text (0 = from the start) (optional)
        page: single page to return (overrides from/to) (optional)
        path: document path or a unique filename substring
        query: return only this document's fragments whose text contains this (case-insensitive), in document order; empty = no filter (optional)
        to: last page of an inclusive range (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"path": path}
    if from_ is not None:
        _args["from"] = from_
    if index is not None:
        _args["index"] = index
    if max_chars is not None:
        _args["max_chars"] = max_chars
    if offset is not None:
        _args["offset"] = offset
    if page is not None:
        _args["page"] = page
    if query is not None:
        _args["query"] = query
    if to is not None:
        _args["to"] = to
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "get_document", _args, "7ea53fee7a7583677130fdf9c78d5f268073db78836eb1052ba8a0ea91964582", typed=False))


def get_fields(*, path: str, index: Optional[str] = None, **extra: Any) -> Result:
    """Get a document's EXTRACTED FIELDS as JSON {index,path,type,fields,source,model}. An index may register document TYPES — receipts, work orders, lab reports, whatever that corpus is made of — each with a schema; a document that resolves as one has that schema filled out from its text. `fields` is the filled-out record. It is a model's READING of the document, not the document's own words: cite the document, not this. A document that is not one of the index's types returns type=\"\" and no fields, which is the normal case rather than an error. `path` is a document path (the doc_id from a search hit) or a unique filename substring.
    
    Args:
        index: index name; empty = the default index (optional)
        path: document path, or a unique filename substring
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"path": path}
    if index is not None:
        _args["index"] = index
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "get_fields", _args, "c9028d37407d916d28615c598fbfad695919a883b83a96d0912e3eebc726c137", typed=False))


def index_status(*, index: Optional[str] = None, **extra: Any) -> Result:
    """Report index + ingest-queue status as JSON: documents/fragments, done/running/pending/failed job counts, a recent rate (jobs/min), and pending items each with an ETA. `index` selects one; omit to aggregate all.
    
    Args:
        index: index name; empty = aggregate all (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if index is not None:
        _args["index"] = index
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "index_status", _args, "a12455b13025d5170bd2ec2d1c9c9d48d893262a5f037fec5639a2fc3b42a747", typed=False))


def ingest(*, analyze: Optional[bool] = None, explain: Optional[bool] = None, index: Optional[str] = None, paths: Optional[List[str]] = None, title: Optional[str] = None, url: Optional[str] = None, **extra: Any) -> Result:
    """Queue a URL for LAZY ingestion into an index (returns a job id; a background worker fetches + segments + indexes it). file://<path> or http(s)://... ; PDFs are OCR'd when a vision model is configured. `index` names the target index (default \"default\", created if new). Poll index_status.
    
    Args:
        analyze: post-hoc: dump what is already STORED for the target — fragments as stored (text, ord, page, page_spans, origin) plus the identity caption/summary and the origin='identity' fragment. The target must be in the index. Mutually exclusive with explain (optional)
        explain: pre-flight: report what the ingest WOULD do (kind, lane, fragmenter, embedder, identity, index, doc identity, hash short-circuit) without writing anything (optional)
        index: target index (default \"default\") (optional)
        paths: many at once: file paths, directories (walked) or file:// URLs. Returns {index, queued, job_ids, ignored, missing} instead of one job (optional)
        title: optional document title (optional)
        url: file://<path> or http(s)://<url>; give url or paths (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if analyze is not None:
        _args["analyze"] = analyze
    if explain is not None:
        _args["explain"] = explain
    if index is not None:
        _args["index"] = index
    if paths is not None:
        _args["paths"] = paths
    if title is not None:
        _args["title"] = title
    if url is not None:
        _args["url"] = url
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "ingest", _args, "5e35916af3285e96b5f8a6376e5436df1c21fa31790d74941fe4220b578729b0", typed=False))


def list_documents(*, index: Optional[str] = None, name: Optional[str] = None, **extra: Any) -> Result:
    """List indexed documents (filenames/paths) with their fragment/page counts as JSON {documents:[{index,path,title,fragments,pages,vision,frag_mode}]}. `name` filters to documents whose path or title contains that substring (case-insensitive). `index` selects one index or a comma-separated set; omit to list across ALL. Use this to find a document, then get_document to read its text.
    
    Args:
        index: index name, or comma-separated names; empty = all (optional)
        name: case-insensitive substring filter over path/title; empty = all (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if index is not None:
        _args["index"] = index
    if name is not None:
        _args["name"] = name
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "list_documents", _args, "498b6b2f1cfc7ed3e158547df16f05c2f51a02772051ef04a2e8b45c29a47ca1", typed=False))


def list_indexes(**extra: Any) -> Result:
    """List the available indexes with their document/fragment counts and what each one HOLDS: {name, documents, fragments, about, kinds, content, roles}. `kinds`, `content` and `roles` are counted from the documents themselves — [{tag,count}], most common first. `about` is a model's paragraph written from the documents' generated captions, so it is a paraphrase of a paraphrase: use it to CHOOSE an index, never to state what the corpus contains. `about_stale` marks one written when the index held materially fewer documents.
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "list_indexes", _args, "cd68b664475857ecfaf3ceac5b501fd99ab191748c1fe950d2ed9081487e7f5c", typed=False))


def manage_index(*, action: Literal["status", "pause", "resume", "ignore", "unignore", "allow", "disallow", "purge", "prune"], confirm: Optional[bool] = None, index: Optional[str] = None, pattern: Optional[str] = None, **extra: Any) -> Result:
    """Operate an index: pause/resume its work, edit the patterns refused at enqueue, or purge indexed documents by pattern. action: status | pause | resume | ignore | unignore | allow | disallow | purge | prune. A paused index runs no imports, captions or embeds; jobs still queue. `ignore PATTERN` refuses matching paths at enqueue on this index. Every index also refuses the builtin list (node_modules, mobile build output); `allow PATTERN` exempts matching paths from the builtin list on this index. Patterns are globs matched against the absolute path: **/dir/** is a directory anywhere, a glob with no / matches the file name. `purge PATTERN` reports what would be removed; pass confirm=true to remove it (cannot be undone; files on the user's disk stay, uploaded files go). `prune` (no pattern) reports the documents whose local file is gone — a deleted directory or worktree — grouped by deleted directory: {documents, dirs:[{dir, documents}], removed, orphan_pages, dangling_originals}. They are already out of search; confirm=true removes them and the orphan page images. Dangling originals are removed only by the CLI's --delete-orphan-originals. list_indexes reports `prunable` per index. Every other action returns the index's resulting state.
    
    Args:
        action:
        confirm: purge and prune: true removes; false or omitted reports what would go (optional)
        index: index name (default \"default\") (optional)
        pattern: glob for ignore, unignore, allow, disallow and purge (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"action": action}
    if confirm is not None:
        _args["confirm"] = confirm
    if index is not None:
        _args["index"] = index
    if pattern is not None:
        _args["pattern"] = pattern
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "manage_index", _args, "7bd074e66a7327df255e9aafba35217bae10797d895943e0c83bc28526b91837", typed=False))


def ocr(*, data: Optional[str] = None, mime: Optional[str] = None, path: Optional[str] = None, **extra: Any) -> Result:
    """Extract a document to paged text. Give `path` (file://… or a local path) OR base64 `data` (+ optional `mime`). Handles PDF (text layer where present, OCR the scanned pages), office/markup (docx, odt, epub, html, pptx via pandoc), images (OCR), and plain text. Returns JSON {pages:[{page,text,engine}], engines:{<engine>:count}} where engine is \"text\" (text layer / pandoc / plain), the cheap OCR engine's name, or \"vision\". Owns format detection + extraction — the caller just sends bytes.
    
    Args:
        data: base64-encoded document bytes (alternative to path) (optional)
        mime: content type hint, e.g. application/pdf, image/png, or a docx type (optional)
        path: file://<path> or a local path to a document (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if data is not None:
        _args["data"] = data
    if mime is not None:
        _args["mime"] = mime
    if path is not None:
        _args["path"] = path
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "ocr", _args, "44c6a9de1c01bce4190353599c93c6109073887af3b7068d62c4129407999f02", typed=False))


def search(*, query: str, index: Optional[str] = None, limit: Optional[float] = None, mode: Optional[Literal["bm25", "vec", "hybrid"]] = None, path: Optional[str] = None, siblings: Optional[bool] = None, **extra: Any) -> Result:
    """Search the document index(es). Returns ranked fragments as JSON {hits:[{index,doc_id,title,page,score,snippet,origin,similarity,matched_terms,query_terms}]}, best first. `score` is per mode (bm25, cosine, or a hybrid rank fusion) and not comparable across modes; `similarity` is the raw cosine when the vector side ranked the hit (use it for a fixed cut-off); `matched_terms` of `query_terms` is how many of the query's words (stopwords out) the fragment contains. A hit with origin=\"identity\" is the document's GENERATED caption/summary, and one with origin=\"fields\" is its document type's schema filled out FROM it — both are a model's reading, so use them to find the document and cite the document, never them (get_fields returns the whole record). When hits are empty, the response carries a \"covers\" digest per index — {index, path, documents, kinds, content, roles}, counted from the documents themselves and scoped to the same `path` as the search — so you can tell the topic is ABSENT from this corpus rather than re-querying. `index` selects one index or a comma-separated set; omit it to search ALL (results merged with reciprocal-rank fusion, each hit tagged by index). Searching a BRANCH also searches its sibling branches you can read; pass siblings=false to search it alone.
    
    Args:
        index: index name, or comma-separated names; empty = all (optional)
        limit: max results (default 8) (optional)
        mode: bm25 = exact words; vec = by meaning (embedding cosine); hybrid = both, rank-fused. Default: hybrid on an index with embeddings (list_indexes `meaning`), else bm25. vec/hybrid on a server with no embedding model is an error. (optional)
        path: constrain to documents whose path starts with this prefix (a subtree; use a trailing / for a clean directory) (optional)
        query: natural-language or keyword query
        siblings: also search a branch's readable sibling branches (default true) (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"query": query}
    if index is not None:
        _args["index"] = index
    if limit is not None:
        _args["limit"] = limit
    if mode is not None:
        _args["mode"] = mode
    if path is not None:
        _args["path"] = path
    if siblings is not None:
        _args["siblings"] = siblings
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "search", _args, "331a103963e2b7f650358e0cdd012b8fbec4addb3fe966e750c7f4873a889165", typed=False))


def search_figures(*, query: str, index: Optional[str] = None, limit: Optional[float] = None, path: Optional[str] = None, **extra: Any) -> Result:
    """Semantic search over FIGURES (diagrams/charts/tables the VLM described while OCR'ing). Returns ranked figures as JSON {figures:[{index,media_id,path,title,page,description,image_path,fragment_id,score}]}, best first. Each figure is embedded by its description (or its image, when an image embedder is configured). Needs an --embed'd index. `index` selects one/comma-separated set; omit = all.
    
    Args:
        index: index name, or comma-separated names; empty = all (optional)
        limit: max results (default 8) (optional)
        path: constrain to documents whose path starts with this prefix (a subtree) (optional)
        query: natural-language query about a figure's content
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"query": query}
    if index is not None:
        _args["index"] = index
    if limit is not None:
        _args["limit"] = limit
    if path is not None:
        _args["path"] = path
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "search_figures", _args, "2cb56f3792fb5f6385e4bd28f94c0e6e0311a39cf4d6d6ec49e4c1dc41575077", typed=False))
