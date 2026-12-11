// Terminal windows: a login shell on a host's gateway (internal/acpgw/
// shell.go), in a session's directory or the host's home. This module has
// no xterm in it, so the desk's first page does not carry it: the tile
// (TerminalTile.tsx) loads with the first terminal window.

import { hostPath } from "../hosts";
import * as store from "../store";
import * as wm from "../wm";

export type TermWin = Extract<store.Win, { kind: "terminal" }>;

/** The shell API's route on host: /h/<host>/term/<route>. */
export const termPath = (host: string, route: string) => hostPath(host, "term/" + route);

/**
 * Opens a terminal on host in cwd: a new window, as a tab of the focused
 * tile on the phone, else split as how says. With reuse, a terminal
 * window already on host and cwd is shown instead.
 */
export function openTerminal(host: string, cwd: string, how: "tab" | "right" | "down" = "right", reuse = false) {
  const st = store.get();
  if (reuse) {
    const w = Object.values(st.wins).find((w): w is TermWin => w.kind === "terminal" && w.host === host && w.cwd === cwd);
    if (w && wm.leafOf(st.layout, w.id)) {
      store.focusWin(w.id);
      return;
    }
  }
  const win: TermWin = { id: wm.newId("t"), kind: "terminal", host, cwd };
  store.set((s) => ({ wins: { ...s.wins, [win.id]: win }, layout: wm.open(s.layout, win.id, s.phone ? "tab" : how) }));
}

/** Records the gateway's id for a terminal window's shell (undefined: none yet). */
export function setShell(id: string, shell: string | undefined) {
  const w = store.get().wins[id];
  if (w?.kind === "terminal" && w.shell !== shell) store.set((s) => ({ wins: { ...s.wins, [id]: { ...w, shell } } }));
}

/** Ends a shell on its host. */
export function endShell(host: string, shell: string) {
  void fetch(termPath(host, "shell?id=" + encodeURIComponent(shell)), { method: "DELETE", credentials: "same-origin", keepalive: true }).catch(() => {});
}

/** The tile's hook: a window closed, so its client goes (TerminalTile.tsx). */
export const hooks: { closed?: (id: string) => void } = {};

// Closing a terminal window ends its shell, as closing a terminal's tab
// does; hiding it (another tab, the phone showing another window) does not.
let known = new Map<string, TermWin>();
store.subscribe(() => {
  const wins = store.get().wins;
  if (known.size === 0 && !Object.values(wins).some((w) => w.kind === "terminal")) return;
  const now = new Map<string, TermWin>();
  for (const w of Object.values(wins)) if (w.kind === "terminal") now.set(w.id, w);
  for (const [id, w] of known) {
    if (now.has(id)) continue;
    if (w.shell) endShell(w.host, w.shell);
    hooks.closed?.(id);
  }
  known = now;
});

export interface TermRow {
  id?: string;
  host: string;
  label: string;
  detail: string;
  run: (how: "tab" | "right" | "down") => void;
}

const base = (p: string) => p.replace(/\/+$/, "").slice(p.replace(/\/+$/, "").lastIndexOf("/") + 1) || "/";

/**
 * The switcher's terminal rows: the open terminals, a terminal in each
 * session directory (on its workspace host), and one in each reachable
 * host's home.
 */
export function terminalRows(st: store.State): { open: TermRow[]; dirs: TermRow[]; hosts: TermRow[] } {
  const open: TermRow[] = [];
  for (const w of Object.values(st.wins)) {
    if (w.kind !== "terminal") continue;
    open.push({ id: w.id, host: w.host, label: `Terminal: ${base(w.cwd)} @ ${w.host}`, detail: w.cwd, run: () => store.focusWin(w.id) });
  }
  const seen = new Set<string>();
  const dirs: TermRow[] = [];
  for (const w of Object.values(st.wins)) {
    if (w.kind !== "session" || seen.has(w.workspace + "\n" + w.cwd)) continue;
    seen.add(w.workspace + "\n" + w.cwd);
    const { workspace: host, cwd } = w;
    dirs.push({ host, label: `Terminal in ${base(cwd)} @ ${host}`, detail: cwd, run: (how) => openTerminal(host, cwd, how) });
  }
  const hosts: TermRow[] = [];
  for (const h of st.hosts) {
    if (!h.reachable || !h.home) continue;
    const home = h.home;
    hosts.push({ host: h.name, label: `Terminal @ ${h.name}`, detail: home, run: (how) => openTerminal(h.name, home, how) });
  }
  return { open, dirs, hosts };
}
