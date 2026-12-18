// The files window: one session directory's files, a folder at a time.
// Tap a folder to go in, a file to open it in an editor; the path above is
// the way back up. New file opens an editor on a name that does not exist
// yet (its first save creates it). The gateway confines all of it to its
// sessions' directories (internal/acpgw/files.go).
//
// Search (Carl 2026-12-10: "file browser should have a search "/"?"): "/"
// (or the Search button) filters this folder as you type; Tab, or the
// "Everywhere" scope, searches the whole tree under the window's root
// (/fs/find, bounded by the gateway). The arrows move the selection, Enter
// opens it (a folder is entered), Esc ends the search.
//
// Git (Carl: "git details for a repo directory (branch, blame, changed
// files, diff viewer)"): in a repository the bar names the branch, with
// ↑/↓ for the commits ahead of and behind its upstream as last fetched,
// and "N changed" opens the files changed against HEAD; a changed entry
// carries its status letter. A changed file opens on its diff; a file's
// context menu (right-click, a long press) opens its diff or blame. All of
// it is read when the folder is (the gateway's git=1, read-only), again on
// each change the open files hear of.

import { useEffect, useMemo, useRef, useState } from "react";
import { blame, browse, diff, find, listing, openFile, type BlameLine, type DirEntry, type DirGit, type FilesWin } from "../editor/open";
import { useFileChanges } from "../editor/state";
import { fileKey } from "../hosts";
import { focusedOf } from "../phone/model";
import * as store from "../store";
import { blameRuns, branchLine, branchTitle, crumbs, diffRows, filterEntries, gitMarks, gitSignal, searchTree, sortEntries, treeEntries, uncommitted, type GitSignal } from "./files";

const join = (dir: string, name: string) => (dir.endsWith("/") ? dir : dir + "/") + name;

function size(n?: number): string {
  if (n === undefined) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1 << 20) return `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
  return `${(n / (1 << 20)).toFixed(1)} MB`;
}

// A root's tree is kept for a while, as the finder keeps it: walking a big
// tree on every search is slow.
const trees = new Map<string, { at: number; entries: string[]; files: number; truncated: boolean }>();
const FRESH_MS = 30_000;

interface Row {
  key: string;
  name: string;
  dir: boolean;
  path: string; // absolute
  sub?: string; // searching everywhere: the folder it is in
  entry?: DirEntry;
}

const editable = (t: EventTarget | null) => t instanceof HTMLElement && (t.isContentEditable || t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT");

export function FilesTile({ win }: { win: FilesWin }) {
  const [entries, setEntries] = useState<DirEntry[] | null>(null);
  const [git, setGit] = useState<DirGit | null>(null);
  // The git views over the listing: the changed files, or one file's diff
  // or blame (back goes to where it was opened from).
  const [changes, setChanges] = useState(false);
  const [gitFile, setGitFile] = useState<{ path: string; mode: "diff" | "blame" } | null>(null);
  const fileChanges = useFileChanges();
  const [error, setError] = useState("");
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState("");
  const [tick, setTick] = useState(0);
  const [search, setSearch] = useState<{ q: string; deep: boolean } | null>(null);
  const [sel, setSel] = useState(0);
  const [tree, setTree] = useState<{ entries: string[]; files: number; truncated: boolean } | "loading" | string | null>(null);
  const nameInput = useRef<HTMLInputElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let live = true;
    setError("");
    listing(win.host, win.path, true)
      .then((l) => {
        if (!live) return;
        setEntries(sortEntries(l.entries));
        setGit(l.git ?? null);
      })
      .catch((e) => {
        if (!live) return;
        setEntries([]);
        setGit(null);
        setError((e as Error).message);
      });
    return () => {
      live = false;
    };
  }, [win.host, win.path, tick, fileChanges]);

  // Another folder is the listing again.
  useEffect(() => {
    setChanges(false);
    setGitFile(null);
  }, [win.host, win.path]);

  // A folder seen again is read again: files change under it.
  useEffect(() => {
    const again = () => document.visibilityState === "visible" && setTick((t) => t + 1);
    document.addEventListener("visibilitychange", again);
    return () => document.removeEventListener("visibilitychange", again);
  }, []);

  useEffect(() => {
    if (naming) nameInput.current?.focus();
  }, [naming]);

  // Searching everywhere reads the root's tree once (or again after a while).
  const deep = !!search?.deep;
  useEffect(() => {
    if (!deep) return;
    const k = fileKey(win.host, win.root);
    const c = trees.get(k);
    if (c && Date.now() - c.at < FRESH_MS) {
      setTree(c);
      return;
    }
    let live = true;
    setTree("loading");
    find(win.host, win.root).then(
      (f) => {
        const t = { at: Date.now(), entries: treeEntries(f.files), files: f.files.length, truncated: f.truncated };
        trees.set(k, t);
        if (live) setTree(t);
      },
      (e) => live && setTree(String((e as Error).message ?? e)),
    );
    return () => {
      live = false;
    };
  }, [deep, win.host, win.root]);

  const startSearch = (deepToo = false) => {
    setNaming(false);
    setSearch((s) => ({ q: s?.q ?? "", deep: deepToo || !!s?.deep }));
    setSel(0);
    setTimeout(() => searchInput.current?.focus(), 0);
  };
  const endSearch = () => {
    setSearch(null);
    setSel(0);
    pane.current?.focus();
  };

  // "/" starts the search when this window has the keys: focus is in it,
  // or on nothing while it is the focused window (the desk's or the phone's).
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || editable(e.target)) return;
      const t = e.target as Node | null;
      const mine = !!t && !!pane.current?.contains(t);
      const idle = t === document.body || t === document.documentElement;
      const st = store.get();
      if (!mine && !(idle && focusedOf(st.layout) === win.id && !st.switcher && !st.mode)) return;
      e.preventDefault();
      startSearch();
    };
    addEventListener("keydown", h);
    return () => removeEventListener("keydown", h);
  }, [win.id]);

  const steps = crumbs(win.root, win.path);
  const marks = useMemo(() => (git ? gitMarks(git) : new Map<string, GitSignal>()), [git]);
  const changedAt = (path: string) => git?.changed.find((c) => git.root.replace(/\/+$/, "") + "/" + c.path === path);
  // A file's git view: its diff when it is changed, else its blame.
  const gitView = (path: string, mode?: "diff" | "blame") => {
    if (!git) return;
    setSearch(null);
    setNaming(false);
    setGitFile({ path, mode: mode ?? (changedAt(path) ? "diff" : "blame") });
  };
  const create = () => {
    const n = name.trim().replace(/^\/+/, "");
    if (!n || n.split("/").includes("..")) return;
    setNaming(false);
    setName("");
    openFile(win.host, join(win.path, n));
  };

  const q = search?.q ?? "";
  const rows = useMemo<Row[]>(() => {
    if (search?.deep) {
      if (!tree || typeof tree === "string") return [];
      return searchTree(q, tree.entries).map((rel) => {
        const dir = rel.endsWith("/");
        const bare = dir ? rel.slice(0, -1) : rel;
        const cut = bare.lastIndexOf("/");
        return { key: rel, name: bare.slice(cut + 1), dir, path: join(win.root, bare), sub: cut > 0 ? bare.slice(0, cut) : "" };
      });
    }
    return filterEntries(q, entries ?? []).map((e) => ({ key: e.name, name: e.name, dir: e.dir, path: join(win.path, e.name), entry: e }));
  }, [search?.deep, q, tree, entries, win.root, win.path]);
  // Filtering this folder offers the whole tree as its last row.
  const offerDeep = !!search && !search.deep && !!q.trim();
  const count = rows.length + (offerDeep ? 1 : 0);
  const cur = Math.min(sel, Math.max(0, count - 1));

  useEffect(() => {
    listRef.current?.querySelector(".frow.on")?.scrollIntoView({ block: "nearest" });
  }, [cur, search?.deep, q]);

  const openRow = (r: Row) => {
    if (r.dir) {
      browse(win.id, r.path);
      if (search) endSearch();
    } else openFile(win.host, r.path);
  };
  const choose = (i: number) => {
    if (i < rows.length) openRow(rows[i]);
    else if (offerDeep) {
      setSearch({ q, deep: true });
      setSel(0);
      searchInput.current?.focus();
    }
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (naming || e.ctrlKey || e.metaKey || e.altKey) return;
    const inSearch = e.target === searchInput.current;
    if (!inSearch && editable(e.target)) return;
    if ((gitFile || changes) && !search && e.key !== "Escape") return; // the listing's keys are the listing's
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setSel(Math.max(0, Math.min(count - 1, cur + (e.key === "ArrowDown" ? 1 : -1))));
    } else if (e.key === "Enter" && (inSearch || e.target === pane.current) && count > 0) {
      e.preventDefault();
      choose(cur);
    } else if (e.key === "Escape" && (gitFile || changes) && !search) {
      e.preventDefault();
      e.stopPropagation();
      if (gitFile) setGitFile(null);
      else setChanges(false);
    } else if (e.key === "Escape" && search) {
      e.preventDefault();
      e.stopPropagation();
      endSearch();
    } else if (e.key === "Tab" && inSearch && !e.shiftKey) {
      e.preventDefault();
      setSearch({ q, deep: !search?.deep });
      setSel(0);
    }
  };

  return (
    <div className="pane files" ref={pane} tabIndex={-1} onKeyDown={onKeyDown}>
      <div className="filesBar">
        <nav className="crumbs mono" aria-label="Folder">
          {steps.map((c, i) => (
            <span key={c.path}>
              {i > 0 && <span className="sep">/</span>}
              <button
                className={i === steps.length - 1 ? "crumb on" : "crumb"}
                onClick={() => {
                  setChanges(false);
                  setGitFile(null);
                  browse(win.id, c.path);
                }}
                aria-current={i === steps.length - 1 ? "location" : undefined}
              >
                {c.name}
              </button>
            </span>
          ))}
        </nav>
        {git && (
          <span className="fbranch mono" title={branchTitle(git) + ". A file's context menu (right-click, a long press) shows its diff or blame."}>
            {branchLine(git)}
          </span>
        )}
        {git && git.changed.length > 0 && (
          <button
            className={"fchanged" + (changes ? " on" : "")}
            aria-pressed={changes}
            onClick={() => {
              setGitFile(null);
              setSearch(null);
              setChanges((v) => !v);
            }}
            title={`The files ${git.root} differs from HEAD in`}
          >
            {git.changed.length.toLocaleString()}
            {git.truncated ? "+" : ""} changed
          </button>
        )}
        <span className="grow" />
        <button className="tbtn fSearchBtn" onClick={() => (search ? endSearch() : startSearch())} aria-pressed={!!search} title="Search: filter this folder (/); Tab searches everywhere under it">
          <IconSearch /> Search <kbd>/</kbd>
        </button>
        <button
          className="tbtn"
          onClick={() => {
            setSearch(null);
            setNaming((v) => !v);
          }}
          aria-pressed={naming}
        >
          New file
        </button>
        <button className="tbtn" aria-label="Reload" title="Reload" onClick={() => setTick((t) => t + 1)}>
          ↻
        </button>
      </div>
      {search && (
        <div className="fSearch" role="search">
          <IconSearch />
          <input
            ref={searchInput}
            value={q}
            onChange={(e) => {
              setSearch({ q: e.target.value, deep: search.deep });
              setSel(0);
            }}
            placeholder={search.deep ? `Search everywhere in ${steps[0].name}` : `Filter ${steps[steps.length - 1].name}`}
            aria-label={search.deep ? "Search everywhere under the root" : "Filter this folder"}
            aria-controls="fileList"
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
          />
          <div className="fScope" role="radiogroup" aria-label="Where to search">
            <button role="radio" aria-checked={!search.deep} className={search.deep ? "" : "on"} onClick={() => setSearch({ q, deep: false })} title="This folder">
              Here
            </button>
            <button role="radio" aria-checked={search.deep} className={search.deep ? "on" : ""} onClick={() => setSearch({ q, deep: true })} title={`Everything under ${win.root} (Tab)`}>
              Everywhere
            </button>
          </div>
          <button className="fClear" aria-label="End the search (Esc)" onClick={endSearch}>
            ×
          </button>
        </div>
      )}
      {naming && (
        <form
          className="newFile"
          onSubmit={(e) => {
            e.preventDefault();
            create();
          }}
        >
          <span className="mono muted">{win.path.replace(/\/+$/, "")}/</span>
          <input ref={nameInput} className="mono" value={name} placeholder="name.go or dir/name.md" onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Escape" && setNaming(false)} aria-label="New file name" />
          <button type="submit" className="primary" disabled={!name.trim()}>
            Open
          </button>
        </form>
      )}
      {gitFile ? (
        <GitFileView host={win.host} path={gitFile.path} mode={gitFile.mode} changed={!!changedAt(gitFile.path)} fileChanges={fileChanges} onMode={(mode) => setGitFile({ ...gitFile, mode })} onBack={() => setGitFile(null)} />
      ) : changes && git ? (
        <div className="fileList" role="list" ref={listRef}>
          {git.changed.map((c) => {
            const path = git.root.replace(/\/+$/, "") + "/" + c.path;
            const sig = gitSignal(c.status);
            return (
              <button key={c.path} role="listitem" className="frow" onClick={() => gitView(path, "diff")}>
                <span className={"fgit " + sig.kind} title={sig.title}>
                  {sig.mark}
                </span>
                <span className="fname mono">{c.path}</span>
              </button>
            );
          })}
          {git.truncated && <p className="muted pad">The first {git.changed.length.toLocaleString()}: more files changed than one listing carries.</p>}
        </div>
      ) : (
      <div className="fileList" role="list" id="fileList" ref={listRef}>
        {!search && steps.length > 1 && (
          <button role="listitem" className="frow dir" onClick={() => browse(win.id, steps[steps.length - 2].path)}>
            <span className="ficon">↰</span>
            <span className="fname">..</span>
          </button>
        )}
        {search?.deep && tree === "loading" && <p className="muted pad">Reading everything under {win.root}…</p>}
        {search?.deep && typeof tree === "string" && tree !== "loading" && <p className="muted pad">{tree}</p>}
        {search?.deep && tree && typeof tree === "object" && !q.trim() && (
          <p className="muted pad">
            Type to search {tree.files.toLocaleString()} files{tree.truncated ? " (the first ones: the tree is large)" : ""} under {win.root}.
          </p>
        )}
        {!search?.deep && entries === null && <p className="muted pad">Reading…</p>}
        {!search?.deep && error && <p className="muted pad">{error}</p>}
        {!search && entries && !error && entries.length === 0 && <p className="muted pad">This folder is empty.</p>}
        {search && q.trim() && rows.length === 0 && (search.deep ? tree && typeof tree === "object" : true) && <p className="muted pad">Nothing here matches “{q.trim()}”.</p>}
        {rows.map((r, i) => (
          <button
            key={r.key}
            role="listitem"
            className={"frow" + (r.dir ? " dir" : "") + (r.name.startsWith(".") ? " hidden" : "") + (search && i === cur ? " on" : "")}
            onClick={() => openRow(r)}
            onContextMenu={(e) => {
              if (!git || r.dir) return;
              e.preventDefault();
              gitView(r.path);
            }}
            onMouseMove={() => search && sel !== i && setSel(i)}
          >
            <span className="ficon">{r.dir ? "▸" : ""}</span>
            <span className="fname">
              {r.name}
              {r.dir ? "/" : ""}
              {r.entry?.link ? <span className="muted"> ↗</span> : null}
              {r.sub ? <span className="fsub mono"> {r.sub}</span> : null}
            </span>
            {r.entry && marks.get(r.name) && (
              <span className={"fgit " + marks.get(r.name)!.kind} title={marks.get(r.name)!.title}>
                {marks.get(r.name)!.mark}
              </span>
            )}
            <span className="fsize muted">{r.dir || !r.entry ? "" : size(r.entry.size)}</span>
          </button>
        ))}
        {offerDeep && (
          <button role="listitem" className={"frow fdeep" + (cur === rows.length ? " on" : "")} onClick={() => choose(rows.length)} onMouseMove={() => sel !== rows.length && setSel(rows.length)}>
            <span className="ficon">
              <IconSearch />
            </span>
            <span className="fname">
              Search everywhere in {steps[0].name} for “{q.trim()}”
            </span>
            <kbd>Tab</kbd>
          </button>
        )}
      </div>
      )}
    </div>
  );
}

/**
 * One file's diff against HEAD (the working tree's copy the changed side)
 * or its blame (each line's last commit, author and summary, shown once
 * per run of lines from the same commit). Back on the left, the file
 * opened in an editor on the right.
 */
function GitFileView(p: { host: string; path: string; mode: "diff" | "blame"; changed: boolean; fileChanges: number; onMode: (m: "diff" | "blame") => void; onBack: () => void }) {
  const [got, setGot] = useState<{ diff?: string; blame?: BlameLine[]; error?: string } | null>(null);
  useEffect(() => {
    let live = true;
    setGot(null);
    const read = p.mode === "diff" ? diff(p.host, p.path).then((d) => ({ diff: d })) : blame(p.host, p.path).then((b) => ({ blame: b }));
    read.then(
      (g) => live && setGot(g),
      (e) => live && setGot({ error: String((e as Error).message ?? e) }),
    );
    return () => {
      live = false;
    };
  }, [p.host, p.path, p.mode, p.fileChanges]);
  const rows = useMemo(() => (got?.diff ? diffRows(got.diff) : []), [got?.diff]);
  const runs = useMemo(() => (got?.blame ? blameRuns(got.blame) : []), [got?.blame]);
  const name = p.path.slice(p.path.lastIndexOf("/") + 1);
  return (
    <div className="fgitFile">
      <div className="fgitBar">
        <button className="tbtn" onClick={p.onBack} aria-label="Back" title="Back (Esc)">
          ←
        </button>
        <span className="fname mono" title={p.path}>
          {name}
        </span>
        <span className="grow" />
        <button className="tbtn" onClick={() => p.onMode(p.mode === "diff" ? "blame" : "diff")} title={p.mode === "diff" ? "The last change to each line" : "Its changes against HEAD"}>
          {p.mode === "diff" ? "Blame" : "Diff"}
        </button>
        <button className="primary" onClick={() => openFile(p.host, p.path)}>
          Open
        </button>
      </div>
      <div className="fgitBody mono" role="table" aria-label={p.mode === "diff" ? `${name}: diff against HEAD` : `${name}: blame`}>
        {got === null && <p className="muted pad">Reading…</p>}
        {got?.error && <p className="muted pad">{got.error}</p>}
        {got?.diff !== undefined && !got.diff && <p className="muted pad">{p.changed ? "No change against HEAD now." : "The same as HEAD."}</p>}
        {got?.diff && rows.length === 0 && <p className="muted pad">{got.diff.trim().split("\n").pop()}</p>}
        {rows.map((r, i) =>
          r.kind === "gap" ? (
            <div key={i} className="drow gap" role="row">
              <span className="dtext">⋯ {r.text}</span>
            </div>
          ) : (
            <div key={i} className={"drow " + (r.kind === "+" ? "add" : r.kind === "-" ? "del" : "ctx")} role="row">
              <span className="dno">{r.oldNo ?? ""}</span>
              <span className="dno">{r.newNo ?? ""}</span>
              <span className="dmark">{r.kind === " " ? "" : r.kind === "-" ? "−" : "+"}</span>
              <span className="dtext">{r.text}</span>
            </div>
          ),
        )}
        {got?.blame && runs.length === 0 && <p className="muted pad">The file is empty.</p>}
        {runs.map((l) => (
          <div key={l.line} className={"brow" + (l.first ? " first" : "")} role="row">
            <span className="bwho" title={l.first ? (uncommitted(l.commit) ? "Not committed yet" : `${l.commit}\n${l.author}: ${l.summary}`) : undefined}>
              {l.first ? (uncommitted(l.commit) ? "not committed" : `${l.commit.slice(0, 8)} ${l.author} · ${l.summary}`) : ""}
            </span>
            <span className="dno">{l.line}</span>
            <span className="dtext">{l.text}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

function IconSearch() {
  return (
    <svg className="fIcon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden>
      <circle cx="10.5" cy="10.5" r="6.5" />
      <path d="m15.5 15.5 5 5" />
    </svg>
  );
}
