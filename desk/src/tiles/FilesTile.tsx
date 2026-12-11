// The files window: one session directory's files, a folder at a time.
// Tap a folder to go in, a file to open it in an editor; the path above is
// the way back up. New file opens an editor on a name that does not exist
// yet (its first save creates it). The gateway confines all of it to its
// sessions' directories (internal/acpgw/files.go).

import { useEffect, useRef, useState } from "react";
import { browse, list, openFile, type DirEntry, type FilesWin } from "../editor/open";
import { setFinder } from "../editor/state";
import { crumbs, sortEntries } from "./files";

const join = (dir: string, name: string) => (dir.endsWith("/") ? dir : dir + "/") + name;

function size(n?: number): string {
  if (n === undefined) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1 << 20) return `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
  return `${(n / (1 << 20)).toFixed(1)} MB`;
}

export function FilesTile({ win }: { win: FilesWin }) {
  const [entries, setEntries] = useState<DirEntry[] | null>(null);
  const [error, setError] = useState("");
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState("");
  const [tick, setTick] = useState(0);
  const nameInput = useRef<HTMLInputElement>(null);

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

  const steps = crumbs(win.root, win.path);
  const create = () => {
    const n = name.trim().replace(/^\/+/, "");
    if (!n || n.split("/").includes("..")) return;
    setNaming(false);
    setName("");
    openFile(win.host, join(win.path, n));
  };

  return (
    <div className="pane files">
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
        <button className="tbtn" onClick={() => setFinder(true, win.host)} title="Find a file by name (Ctrl/⌘ P)">
          Find
        </button>
        <button className="tbtn" onClick={() => setNaming((v) => !v)} aria-pressed={naming}>
          New file
        </button>
        <button className="tbtn" aria-label="Reload" title="Reload" onClick={() => setTick((t) => t + 1)}>
          ↻
        </button>
      </div>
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
      <div className="fileList" role="list">
        {steps.length > 1 && (
          <button role="listitem" className="frow dir" onClick={() => browse(win.id, steps[steps.length - 2].path)}>
            <span className="ficon">↰</span>
            <span className="fname">..</span>
          </button>
        )}
        {entries === null && <p className="muted pad">Reading…</p>}
        {error && <p className="muted pad">{error}</p>}
        {entries && !error && entries.length === 0 && <p className="muted pad">This folder is empty.</p>}
        {entries?.map((e) => (
          <button
            key={e.name}
            role="listitem"
            className={"frow" + (e.dir ? " dir" : "") + (e.name.startsWith(".") ? " hidden" : "")}
            onClick={() => (e.dir ? browse(win.id, join(win.path, e.name)) : openFile(win.host, join(win.path, e.name)))}
          >
            <span className="ficon">{e.dir ? "▸" : ""}</span>
            <span className="fname">
              {e.name}
              {e.dir ? "/" : ""}
              {e.link ? <span className="muted"> ↗</span> : null}
            </span>
            <span className="fsize muted">{e.dir ? "" : size(e.size)}</span>
          </button>
        ))}
      </div>
    </div>
  );
}
