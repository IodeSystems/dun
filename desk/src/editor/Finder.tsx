// The file finder, Ctrl+P (Cmd+P on a Mac): the files under the session
// roots of the focused tile's host, fuzzy-matched. "path:12" opens at line
// 12. Enter opens it in the focused tile, Ctrl+Enter splits right, Shift+
// Enter splits down.

import { useEffect, useMemo, useRef, useState } from "react";
import { fileKey, filesHostOf } from "../hosts";
import * as keys from "../keys";
import * as store from "../store";
import { rank, splitLine } from "./fuzzy";
import { find, openFile, roots } from "./open";
import { finderHost, setFinder, useFinder } from "./state";
import "./editor.css";

interface Listing {
  root: string;
  files: string[];
  truncated: boolean;
}

// A root's listing is kept for a while: walking a big tree on every Ctrl+P
// is slow, and a file made since is a refresh away (reopen the finder later).
const cache = new Map<string, { at: number; l: Listing }>();
const FRESH_MS = 30_000;

async function listings(host: string): Promise<Listing[]> {
  const rs = await roots(host);
  return Promise.all(
    rs.map(async (root) => {
      const k = fileKey(host, root);
      const c = cache.get(k);
      if (c && Date.now() - c.at < FRESH_MS) return c.l;
      const f = await find(host, root);
      const l = { root, ...f };
      cache.set(k, { at: Date.now(), l });
      return l;
    }),
  );
}

export function Finder() {
  const open = useFinder();
  if (!open) return null;
  // The host it was opened for, else the focused window's, else this one.
  const st = store.get();
  const w = keys.focusedWin();
  const host = finderHost() ?? filesHostOf(w ? st.wins[w] : undefined) ?? st.host;
  return <FinderDialog key={host} host={host} />;
}

function FinderDialog({ host }: { host: string }) {
  const [q, setQ] = useState("");
  const [sel, setSel] = useState(0);
  const [data, setData] = useState<Listing[] | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    input.current?.focus();
    listings(host).then(setData, (e) => setErr(String(e.message ?? e)));
  }, [host]);

  const multi = (data?.length ?? 0) > 1;
  const all = useMemo(() => (data ?? []).flatMap((l) => l.files.map((f) => (multi ? `${l.root}/${f}` : f))), [data, multi]);
  const { query, line } = splitLine(q.trim());
  const rows = useMemo(() => rank(query, all, 80), [query, all]);
  const cur = Math.min(sel, Math.max(0, rows.length - 1));
  const full = (r: string) => (multi || !data?.[0] ? r : `${data[0].root.replace(/\/+$/, "")}/${r}`);

  const close = () => setFinder(false);
  const run = (r: string | undefined, how: "tab" | "right" | "down") => {
    close();
    if (r) openFile(host, full(r), { line, how: keys.takeSplit(how) });
  };
  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown" || (e.ctrlKey && e.key === "n")) {
      e.preventDefault();
      setSel(Math.min(cur + 1, rows.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setSel(Math.max(cur - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      run(rows[cur], e.ctrlKey || e.metaKey ? "right" : e.shiftKey ? "down" : "tab");
    } else if (e.key === "Escape") {
      e.preventDefault();
      close();
    }
  };

  return (
    <div className="scrim" onMouseDown={close}>
      <div className="switcher finder" role="dialog" aria-label="Find a file" onMouseDown={(e) => e.stopPropagation()}>
        <input
          ref={input}
          aria-label="Find a file"
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setSel(0);
          }}
          onKeyDown={onKey}
          placeholder={`Files @ ${host}; path:line goes to a line`}
        />
        <div role="listbox" className="rows">
          {rows.map((r, i) => {
            const cut = r.lastIndexOf("/") + 1;
            return (
              <button key={r} role="option" aria-selected={i === cur} className={i === cur ? "srow on" : "srow"} onClick={() => run(r, "tab")}>
                <span className="label">{r.slice(cut)}</span>
                <span className="detail mono">{r.slice(0, cut)}</span>
              </button>
            );
          })}
          {err && <div className="empty err">{err}</div>}
          {!err && !data && <div className="empty">Listing files…</div>}
          {data && data.length === 0 && <div className="empty">No session roots on {host} yet: files are found in the working directories of its sessions.</div>}
          {data && data.length > 0 && rows.length === 0 && <div className="empty">No file matches.</div>}
          {data?.some((l) => l.truncated) && <div className="empty small">Some roots have more files than are listed.</div>}
        </div>
        <div className="hints">
          <span>↑↓ choose</span>
          <span>Enter open here</span>
          <span>Ctrl Enter split right</span>
          <span>Shift Enter split down</span>
          <span>Esc close</span>
        </div>
      </div>
    </div>
  );
}
