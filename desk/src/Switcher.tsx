import { useEffect, useMemo, useRef, useState } from "react";
import { browserRows } from "./browser/open";
import { basename, editorWins, openFile, openFiles } from "./editor/open";
import * as editor from "./editor/state";
import { defaultAgentOf, matchHost, winSessionKey } from "./hosts";
import { WinIdentIcon } from "./Ident";
import * as keys from "./keys";
import * as prefs from "./keymap/prefs";
import { modeKeys, paletteKeys } from "./keymap/table";
import * as kui from "./keymap/ui";
import { pickFolder } from "./FolderPicker";
import { closeOnPhone } from "./phone/actions";
import { type Status } from "./session";
import { ago, previousOf, sourceText, useLogged } from "./recent";
import { openPrevious } from "./SessionList";
import { sessionRows } from "./sessions";
import * as store from "./store";
import { terminalRows } from "./term/open";
import * as wm from "./wm";
import { runAction } from "./debug/actions";
import * as relayApp from "./relay/app";
import { openHost } from "./relay/hoststatus";

interface Row {
  kind: "session" | "new" | "window" | "command" | "file";
  id?: string; // a window's id, when the row is one (labels repeat)
  host?: string; // what @host filters on
  label: string;
  detail: string;
  status?: Status;
  rank: number;
  run: (how: "tab" | "right" | "down") => void;
}

const statusRank: Record<Status, number> = { waiting: 0, working: 1, idle: 2, detached: 3, disconnected: 4, ended: 5 };

/** A fuzzy subsequence match. */
export function fuzzy(q: string, text: string): boolean {
  let i = 0;
  for (const c of text) if (c === q[i]) i++;
  return i === q.length;
}

export function Switcher() {
  const st = store.useStore((s) => s);
  const logged = useLogged(st);
  const [q, setQ] = useState("");
  const [sel, setSel] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  useEffect(() => keys.setPaletteQuery(q), [q]);
  useEffect(() => () => keys.setPaletteQuery(""), []);
  prefs.usePrefs();

  const all = useMemo<Row[]>(() => {
    const rows: Row[] = [];
    // Every session the desk holds, its window closed or not (sessions.ts).
    for (const r of sessionRows(st)) {
      const s = r.s;
      rows.push({
        kind: "session",
        id: r.key,
        host: s.host,
        label: `${s.agent} @ ${s.host}`,
        detail: `${s.cwd}${s.title ? " · " + s.title : ""}${r.win ? "" : " · closed, still running"}`,
        status: r.status,
        rank: statusRank[r.status] + (r.win ? 0 : 0.5),
        run: (how) => store.reopenSession(r.key, how),
      });
    }
    // Earlier sessions the hosts have logs of (recent.ts): session/load brings one back.
    for (const ls of Object.values(logged))
      for (const l of previousOf(ls, st.sessions).slice(0, 30)) {
        rows.push({
          kind: "session",
          id: `${l.host}/${l.agent}/${l.sessionId}`,
          host: l.host,
          label: l.title || l.prompt || "(no prompt)",
          detail: `${l.dund || l.listed ? sourceText(l) + " · " : ""}${l.agent} @ ${l.host} · ${l.cwd} · ${l.live ? "running" : "previous"}, ${ago(Date.parse(l.updated))}`,
          rank: 4.2,
          run: (how) => openPrevious(l, how), // SessionList.tsx: asks first for one open elsewhere
        });
      }
    for (const w of editorWins(st)) {
      rows.push({ kind: "file", id: w.id, host: w.host, label: `${basename(w.path)} @ ${w.host}`, detail: w.path, rank: 4.5, run: (how) => openFile(w.host, w.path, { how: how === "tab" ? undefined : how }) });
    }
    rows.push({ kind: "window", label: "Hosts & agents", detail: st.hosts.map((h) => h.name).join(", "), rank: 5, run: (how) => store.openHosts(how) });
    // The hostless app's system, and the way in on an invite-only relay
    // (Carl 2026-12-11: "I cannot get to the invite"): found by name.
    const hl = relayApp.get();
    if (hl.on && hl.sys) {
      rows.push({ kind: "window", label: "System…", detail: `${hl.sys.name}: its devices and hosts, the relay, this device`, rank: 5.1, run: () => relayApp.openDialog({ kind: "system" }) });
      if (hl.invite || hl.admission?.invite) {
        const why = hl.admission ? (hl.admission.admitted ? "this system is admitted" : hl.admission.revoked ? "withdrawn by the relay's operator" : "this relay does not admit this system yet") : hl.admissionError ? "the relay's admission check failed" : "an invite-only relay";
        rows.push({ kind: "window", label: "Redeem an invite", detail: why, rank: hl.admission?.admitted ? 7.5 : 4.5, run: () => relayApp.openDialog({ kind: "system", redeem: true }) });
      }
      rows.push({ kind: "window", label: "Add a host", detail: "a pairing code and the line to run on it", rank: 7.2, run: () => relayApp.openDialog({ kind: "addHost" }) });
      rows.push({ kind: "window", label: "Add a device", detail: "a pairing code for another browser", rank: 7.3, run: () => relayApp.openDialog({ kind: "addDevice" }) });
    }
    // Every other host's details: why it is down, its fixes, Remove.
    for (const h of st.hosts) if (!h.self) rows.push({ kind: "window", host: h.name, label: `Host ${h.name}: details`, detail: h.reachable ? "connected" : h.error || "not reachable", rank: h.reachable ? 7.6 : 4.7, run: () => openHost(h.name) });
    // A files row per session directory, on its workspace host.
    const dirs = new Map<string, { host: string; dir: string }>();
    for (const w of Object.values(st.wins)) if (w.kind === "session") dirs.set(w.workspace + "\n" + w.cwd, { host: w.workspace, dir: w.cwd });
    for (const { host, dir } of dirs.values()) {
      rows.push({ kind: "window", host, label: `Files: ${basename(dir) || dir} @ ${host}`, detail: dir, rank: 5.5, run: () => openFiles(host, dir) });
    }
    // Terminals: the open ones, one per session directory, one per host (term/open.ts).
    const terms = terminalRows(st);
    for (const r of terms.open) rows.push({ kind: "window", ...r, rank: 4.6 });
    for (const r of [...terms.dirs, ...terms.hosts]) rows.push({ kind: "new", ...r, rank: 6.5 });
    rows.push(...browserRows(st));
    // A new-session row per agent on every host that answered.
    for (const h of st.hosts) {
      if (!h.reachable) continue;
      for (const a of h.agents) {
        const cwd = () => store.lastCwd(h.name, a.name) || h.home || "";
        rows.push({
          kind: "new",
          host: h.name,
          label: `New session: ${a.name} @ ${h.name}`,
          detail: cwd(),
          rank: 6,
          run: (how) => pickFolder({ host: h.name, agent: a.name, cwd: cwd(), how }),
        });
      }
    }
    const cmd = (label: string, run: () => void) => rows.push({ kind: "command", label: "> " + label, detail: "", rank: 7, run });
    const mac = prefs.mac;
    cmd(`Find a file (${mac ? "⌘P" : "Ctrl P"})`, () => editor.setFinder(true));
    if (!st.phone) cmd(`Side bar: ${st.sidenav ? "collapse" : "expand"} (${mac ? "⌘B" : "Ctrl B"})`, () => store.set({ sidenav: !st.sidenav }));
    cmd("Keyboard shortcuts", () => kui.openHelp());
    cmd("Keyboard intro", () => kui.showIntro());
    cmd(prefs.emacsOn() ? "Emacs keys in text boxes: turn off" : "Emacs keys in text boxes: turn on", () => prefs.setEmacs(!prefs.emacsOn()));
    cmd(editor.vimOn() ? "Vim keys in editors: turn off" : "Vim keys in editors: turn on", () => editor.setVim(!editor.vimOn()));
    if (!st.phone) {
      // The phone shows one window at a time: no tiling (phone/).
      cmd("Zoom the focused tile", () => store.layout(wm.toggleZoom));
      cmd(`Keyboard mode (${paletteKeys(mac, prefs.altIsMeta())[0]} twice)`, () => store.set({ mode: "window" }));
      cmd("Resize the focused tile", () => store.set({ mode: "resize" }));
      cmd(st.hints ? "Key hints bar: hide" : "Key hints bar: show", () => store.set({ hints: !st.hints }));
    }
    // The debug panel and a bug report (debug/): found by name, no > needed.
    rows.push({ kind: "window", id: "debug", label: "Debug panel", detail: "network, rendering, timings, errors", rank: 8, run: () => runAction("debug.open") });
    rows.push({ kind: "window", label: "Report a bug", detail: "what happened, with the debug report", rank: 8.1, run: () => runAction("debug.report") });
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
  }, [st, logged]);

  let query = q.trim().toLowerCase();
  let rows = all;
  if (query.startsWith(">")) {
    rows = rows.filter((r) => r.kind === "command");
    query = query.slice(1).trim();
  } else rows = rows.filter((r) => r.kind !== "command");
  const at = query.match(/@(\S*)/);
  if (at) {
    rows = rows.filter((r) => r.host !== undefined && matchHost(at[1], r.host));
    query = query.replace(at[0], "").trim();
  }
  rows = rows.filter((r) => fuzzy(query, (r.label + " " + r.detail).toLowerCase())).sort((a, b) => a.rank - b.rank);
  const cur = Math.min(sel, Math.max(0, rows.length - 1));

  const run = (r: Row | undefined, how: "tab" | "right" | "down") => {
    store.set({ switcher: false });
    if (r) {
      r.run(keys.takeSplit(how));
      return;
    }
    // Nothing matches: a new session with the text as its first prompt,
    // on the host @host names, else this one, with its default agent.
    const text = (at ? q.replace(new RegExp("@" + at[1].replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "i"), "") : q).trim();
    const h = (at && st.hosts.find((x) => x.reachable && !!defaultAgentOf(x) && matchHost(at[1], x.name))) || store.hostInfo(st.host, st);
    const a = defaultAgentOf(h)?.name;
    if (!text || !h || !a) return;
    void store.startSession(h.name, a, store.lastCwd(h.name, a) || h.home || "", keys.takeSplit(how)).then(() => {
      const w = keys.focusedWin();
      const win = w ? store.get().wins[w] : undefined;
      if (win?.kind === "session") store.send(winSessionKey(win), text);
    });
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
      e.preventDefault(); // the palette's Esc: not the intro's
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
        {!st.phone && <ModeStrip />}
        <div role="listbox" className="rows">
          {rows.map((r, i) => (
            <button key={r.id ?? r.kind + r.label + r.detail} role="option" aria-selected={i === cur} className={i === cur ? "srow on" : "srow"} onClick={() => run(r, "tab")}>
              <span className={"dot " + (r.status ?? "none")} />
              {r.id && <WinIdentIcon win={st.wins[r.id]} />}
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

/** The palette's strip: its key again is keyboard mode, and that mode's keys. */
function ModeStrip() {
  const k = paletteKeys(prefs.mac, prefs.altIsMeta())[0];
  return (
    <div className="modeStrip" aria-label="Keyboard mode's keys">
      <span>
        <kbd>{k}</kbd> again: <strong>keyboard mode</strong>
      </span>
      {modeKeys().map(([key, what]) => (
        <span key={key}>
          <kbd>{key}</kbd> {what}
        </span>
      ))}
    </div>
  );
}
