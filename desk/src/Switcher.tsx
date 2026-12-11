import { useEffect, useMemo, useRef, useState } from "react";
import { basename, editorWins, openFile, openFiles } from "./editor/open";
import * as editor from "./editor/state";
import * as keys from "./keys";
import { closeOnPhone } from "./phone/actions";
import { status, type Status } from "./session";
import * as store from "./store";
import * as wm from "./wm";

interface Row {
  kind: "session" | "new" | "window" | "command" | "file";
  label: string;
  detail: string;
  status?: Status;
  rank: number;
  run: (how: "tab" | "right" | "down") => void;
}

const statusRank: Record<Status, number> = { waiting: 0, working: 1, idle: 2, disconnected: 3, ended: 4 };

/** A fuzzy subsequence match. */
export function fuzzy(q: string, text: string): boolean {
  let i = 0;
  for (const c of text) if (c === q[i]) i++;
  return i === q.length;
}

export function Switcher() {
  const st = store.useStore((s) => s);
  const [q, setQ] = useState("");
  const [sel, setSel] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);

  const all = useMemo<Row[]>(() => {
    const rows: Row[] = [];
    for (const w of Object.values(st.wins)) {
      if (w.kind !== "session") continue;
      const s = st.sessions[w.sessionId];
      const stt = s ? status(s) : "disconnected";
      rows.push({
        kind: "session",
        label: `${w.agent} @ ${st.host}`,
        detail: `${w.cwd}${s?.title ? " · " + s.title : ""}`,
        status: stt,
        rank: statusRank[stt],
        run: () => store.focusWin(w.id),
      });
    }
    for (const w of editorWins(st)) {
      rows.push({ kind: "file", label: `${basename(w.path)} @ ${w.host}`, detail: w.path, rank: 4.5, run: (how) => openFile(w.path, { how: how === "tab" ? undefined : how }) });
    }
    rows.push({ kind: "window", label: "Hosts & agents", detail: st.host, rank: 5, run: (how) => store.openHosts(how) });
    const dirs = new Set<string>();
    for (const w of Object.values(st.wins)) if (w.kind === "session") dirs.add(w.cwd);
    for (const d of dirs) rows.push({ kind: "window", label: `Files: ${basename(d) || d} @ ${st.host}`, detail: d, rank: 5.5, run: () => openFiles(d) });
    for (const a of st.agents) {
      rows.push({
        kind: "new",
        label: `New session: ${a.name} @ ${st.host}`,
        detail: lastCwd(a.name) || st.home,
        rank: 6,
        run: (how) => void store.startSession(a.name, lastCwd(a.name) || st.home, how),
      });
    }
    const cmd = (label: string, run: () => void) => rows.push({ kind: "command", label: "> " + label, detail: "", rank: 7, run });
    cmd(`Find a file (${navigator.platform.startsWith("Mac") ? "⌘P" : "Ctrl P"})`, () => editor.setFinder(true));
    cmd(editor.vimOn() ? "Vim keys in editors: turn off" : "Vim keys in editors: turn on", () => editor.setVim(!editor.vimOn()));
    if (!st.phone) {
      // The phone shows one window at a time: no tiling (phone/).
      cmd("Zoom the focused tile", () => store.layout(wm.toggleZoom));
      cmd("Window mode (Shift Shift)", () => store.set({ mode: "window" }));
      cmd("Resize the focused tile", () => store.set({ mode: "resize" }));
    }
    cmd("Close the focused window", () => {
      const w = keys.focusedWin();
      if (w) (st.phone ? closeOnPhone : store.closeWin)(w);
    });
    if (!st.phone) {
      for (const [d, name] of [["h", "left"], ["j", "down"], ["k", "up"], ["l", "right"]] as const) {
        cmd(`Focus ${name}`, () => store.layout((l) => wm.focusDir(l, d)));
        cmd(`Move tile ${name}`, () => store.layout((l) => wm.move(l, d)));
      }
    }
    return rows;
  }, [st]);

  let query = q.trim().toLowerCase();
  let rows = all;
  if (query.startsWith(">")) {
    rows = rows.filter((r) => r.kind === "command");
    query = query.slice(1).trim();
  } else rows = rows.filter((r) => r.kind !== "command");
  const at = query.match(/@(\S*)/);
  if (at) {
    rows = rows.filter((r) => r.label.toLowerCase().includes("@ " + at[1]));
    query = query.replace(at[0], "").trim();
  }
  rows = rows.filter((r) => fuzzy(query, (r.label + " " + r.detail).toLowerCase())).sort((a, b) => a.rank - b.rank);
  const cur = Math.min(sel, Math.max(0, rows.length - 1));

  const run = (r: Row | undefined, how: "tab" | "right" | "down") => {
    store.set({ switcher: false });
    if (r) r.run(keys.takeSplit(how));
    else if (q.trim() && st.agents[0]) {
      // Nothing matches: a new session with the text as its first prompt.
      const a = st.agents[0].name;
      void store.startSession(a, lastCwd(a) || st.home, keys.takeSplit(how)).then(() => {
        const w = keys.focusedWin();
        const win = w ? store.get().wins[w] : undefined;
        if (win?.kind === "session") void store.prompt(win.sessionId, q.trim());
      });
    }
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSel(Math.min(cur + 1, rows.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setSel(Math.max(cur - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      run(rows[cur], e.ctrlKey || e.metaKey ? "right" : e.shiftKey ? "down" : "tab");
    } else if (e.key === "Escape") {
      store.set({ switcher: false });
    }
  };

  return (
    <div className="scrim" onMouseDown={() => store.set({ switcher: false })}>
      <div className="switcher" role="dialog" aria-label="Switcher" onMouseDown={(e) => e.stopPropagation()}>
        <input
          ref={input}
          aria-label="Switch to"
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setSel(0);
          }}
          onKeyDown={onKey}
          placeholder={st.phone ? "Sessions, agents, windows; > commands" : "Sessions, agents, windows; > for commands, @host to filter"}
        />
        <div role="listbox" className="rows">
          {rows.map((r, i) => (
            <button key={r.kind + r.label + r.detail} role="option" aria-selected={i === cur} className={i === cur ? "srow on" : "srow"} onClick={() => run(r, "tab")}>
              <span className={"dot " + (r.status ?? "none")} />
              <span className="label">{r.label}</span>
              <span className="detail mono">{r.detail}</span>
              <span className="kind">{r.kind}</span>
            </button>
          ))}
          {rows.length === 0 && <div className="empty">Nothing matches. Enter starts a new session with this as its prompt.</div>}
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

export function lastCwd(agent: string): string {
  return localStorage.getItem("dun-acp.cwd." + agent) ?? "";
}

export function rememberCwd(agent: string, cwd: string) {
  localStorage.setItem("dun-acp.cwd." + agent, cwd);
}
