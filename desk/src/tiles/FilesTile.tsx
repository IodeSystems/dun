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

import { useEffect, useMemo, useRef, useState } from "react";
import { browse, find, list, openFile, type DirEntry, type FilesWin } from "../editor/open";
import { fileKey } from "../hosts";
import { focusedOf } from "../phone/model";
import * as store from "../store";
import { crumbs, filterEntries, searchTree, sortEntries, treeEntries } from "./files";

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
    list(win.host, win.path)
      .then((es) => live && setEntries(sortEntries(es)))
      .catch((e) => {
        if (!live) return;
        setEntries([]);
        setError((e as Error).message);
      });
    return () => {
      live = false;
    };
  }, [win.host, win.path, tick]);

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
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setSel(Math.max(0, Math.min(count - 1, cur + (e.key === "ArrowDown" ? 1 : -1))));
    } else if (e.key === "Enter" && (inSearch || e.target === pane.current) && count > 0) {
      e.preventDefault();
      choose(cur);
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
              <button className={i === steps.length - 1 ? "crumb on" : "crumb"} onClick={() => browse(win.id, c.path)} aria-current={i === steps.length - 1 ? "location" : undefined}>
                {c.name}
              </button>
            </span>
          ))}
        </nav>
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
            onMouseMove={() => search && sel !== i && setSel(i)}
          >
            <span className="ficon">{r.dir ? "▸" : ""}</span>
            <span className="fname">
              {r.name}
              {r.dir ? "/" : ""}
              {r.entry?.link ? <span className="muted"> ↗</span> : null}
              {r.sub ? <span className="fsub mono"> {r.sub}</span> : null}
            </span>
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
