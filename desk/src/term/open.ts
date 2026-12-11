// Terminal windows: a login shell on a host's gateway (internal/acpgw/
// shell.go), in a session's directory or the host's home. This module has
// no xterm in it, so the desk's first page does not carry it: the tile
// (TerminalTile.tsx) loads with the first terminal window.

import { hostPath } from "../hosts";
import * as store from "../store";
import * as wm from "../wm";
import { gwFetch } from "../net";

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

/**
 * A terminal window's tab title from what its shell calls itself (OSC 0
 * or 2): "user@host: ~/src/dun", as many shells' prompts set it, is the
 * folder's name; anything else (a program's own title) is kept, cut short.
 */
export function shortTitle(t: string): string {
  const s = t.trim();
  const m = /^[^@\s]+@[^:\s]+:\s*(.+)$/.exec(s);
  const v = m ? m[1].replace(/\/+$/, "").slice(m[1].replace(/\/+$/, "").lastIndexOf("/") + 1) || m[1] : s;
  return v.length > 32 ? v.slice(0, 31) + "…" : v;
}

/** Records what a terminal window's shell calls itself (its tab title). */
export function setTitle(id: string, title: string) {
  const w = store.get().wins[id];
  const t = shortTitle(title) || undefined;
  if (w?.kind === "terminal" && w.title !== t) store.set((s) => ({ wins: { ...s.wins, [id]: { ...w, title: t } } }));
}

/**
 * Another terminal as a tab beside window id (Carl 2026-12-10: "terminal
 * windows should be able to have multiple tabs"): the same host, in the
 * same directory, in the same tile.
 */
export function newTab(id: string) {
  const st = store.get();
  const w = st.wins[id];
  const leaf = wm.leafOf(st.layout, id);
  if (w?.kind !== "terminal" || !leaf) return;
  store.layout((l) => wm.focus(l, leaf.id));
  openTerminal(w.host, w.cwd, "tab");
}

/** The next or previous tab of the tile holding window id. */
export function stepTab(id: string, step: 1 | -1) {
  const leaf = wm.leafOf(store.get().layout, id);
  if (leaf) store.layout((l) => wm.cycleTab(wm.focus(l, leaf.id), step));
}

/**
 * A terminal's tab keys, taken before xterm sends them to the shell:
 * Ctrl+Shift+T a new tab, Ctrl+Shift+W closes this one (its shell ends),
 * Ctrl+PageUp/PageDown or Cmd+Shift+[ / ] the previous or next tab.
 * Returns whether the key was one (and is used up).
 */
export function tabKey(e: KeyboardEvent, id: string, mac = navigator.platform.startsWith("Mac")): boolean {
  if (e.type !== "keydown" || e.altKey) return false;
  const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  let act: (() => void) | null = null;
  if (e.ctrlKey && e.shiftKey && !e.metaKey && k === "t") act = () => newTab(id);
  else if (e.ctrlKey && e.shiftKey && !e.metaKey && k === "w") act = () => store.closeWin(id);
  else if (e.ctrlKey && !e.shiftKey && !e.metaKey && (k === "PageUp" || k === "PageDown")) act = () => stepTab(id, k === "PageUp" ? -1 : 1);
  else if (mac && e.metaKey && e.shiftKey && !e.ctrlKey && (e.code === "BracketLeft" || e.code === "BracketRight")) act = () => stepTab(id, e.code === "BracketLeft" ? -1 : 1);
  if (!act) return false;
  e.preventDefault();
  e.stopPropagation();
  act();
  return true;
}

/** Ends a shell on its host. */
export function endShell(host: string, shell: string) {
  void gwFetch(termPath(host, "shell?id=" + encodeURIComponent(shell)), { method: "DELETE", credentials: "same-origin", keepalive: true }).catch(() => {});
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
