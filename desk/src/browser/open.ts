// Browser windows in the desk: opening one on a host (a person's own) or a
// session's (the window its agent's browser tools act on), and the
// gateway's note when an agent first uses its browser or asks the person
// something in it. A browser is on a host (/h/<host>/browser/…,
// internal/acpgw/browserhttp.go); a session's is on its workspace host.

import { hostPath } from "../hosts";
import * as store from "../store";
import * as wm from "../wm";
import { refresh as refreshOwners } from "./owners";
import { gwFetch } from "../net";

export type BrowserWin = Extract<store.Win, { kind: "browser" }>;

/** A browser window as the gateway describes it. */
export interface BrowserInfo {
  id: string;
  url: string;
  title: string;
  loading: boolean;
  canGoBack: boolean;
  canGoForward: boolean;
  driver: "agent" | "person";
  agent?: string;
  sessionId?: string;
  asks: { id: string; kind: "script" | "post" | "claim" | "profile"; origin: string; detail: string; agent?: string; sessionId?: string }[];
  acts: number; // the owner's tool calls so far (browserowner.go)
  acting: boolean; // one is running now
  width: number;
  height: number;
  gone?: string;
  profile?: string; // the profile it is in; none: throwaway
  engine?: string;
  video?: boolean; // it can be shown as video
  pageScale?: number; // the page's zoom, to map points on its video
}

/** The page each shown browser window is at, for the switcher's rows. */
export const pageTitles = new Map<string, string>();

export function browserWins(st = store.get()): BrowserWin[] {
  return Object.values(st.wins).filter((w): w is BrowserWin => w.kind === "browser");
}

async function create(host: string, body: object): Promise<BrowserInfo | null> {
  try {
    const r = await gwFetch(hostPath(host, "browser/windows"), { method: "POST", credentials: "same-origin", body: JSON.stringify(body) });
    if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
    return await r.json();
  } catch (e) {
    store.toast(`Browser @ ${host}: ${(e as Error).message}`);
    return null;
  }
}

function show(win: BrowserWin, how: "tab" | "right" | "down") {
  const st = store.get();
  if (st.wins[win.id] && wm.leafOf(st.layout, win.id)) {
    store.focusWin(win.id);
    return;
  }
  store.set((s) => ({ wins: { ...s.wins, [win.id]: win }, layout: wm.open(s.layout, win.id, s.phone ? "tab" : how) }));
}

/**
 * A new browser window of the person's own on host. It opens on the
 * choice of where (BrowserChooser): throwaway, or a profile.
 */
export function openBrowser(host: string, how: "tab" | "right" | "down" = "right") {
  show({ id: wm.newId("b"), kind: "browser", host, browser: "" }, how);
}

/** A new throwaway browser window on host at url: a localhost link seen
 *  live in the host's own browser (refs/, "Links resolve to previews"). */
export async function openBrowserAt(host: string, url: string, how: "tab" | "right" | "down" = "right") {
  const info = await create(host, { url });
  if (info) show({ id: wm.newId("b"), kind: "browser", host, browser: info.id, profile: info.profile, engine: info.engine }, how);
}

/** Opens win (one not opened yet) throwaway or in a profile, as the person chose. */
export async function openIn(win: BrowserWin, spec: { profile?: string; engine?: string }) {
  const info = await create(win.host, spec);
  if (info) store.set((s) => (s.wins[win.id] ? { wins: { ...s.wins, [win.id]: { ...win, browser: info.id, profile: info.profile, engine: info.engine } } } : {}));
}

/**
 * The session's browser window, on its workspace host: the one its agent's
 * tools act on, made now if the agent has not used it yet. (The agent is
 * on the workspace host today; a session moved to another host would name
 * its agent's gateway here.)
 */
export async function openSessionBrowser(workspace: string, agent: string, sessionId: string, how: "tab" | "right" | "down" = "right") {
  const info = await create(workspace, { agent, sessionId });
  if (!info) return;
  const existing = browserWins().find((w) => w.host === workspace && w.browser === info.id);
  show(existing ?? { id: wm.newId("b"), kind: "browser", host: workspace, browser: info.id, agent, sessionId }, how);
}

/**
 * The gateway's _dunacp/browser: the agent of a session this desk shows
 * used its browser for the first time ("opened") or asks the person
 * something in it ("ask"). A desk not showing the window opens it beside
 * the session's tile, keeping the focus where it was (focus moves only by
 * a key or a click); on the phone it becomes a window in the recents and
 * a toast says so.
 */
export function onBrowserNote(host: string, agent: string, p: { sessionId: string; browserId: string; reason?: string }) {
  void refreshOwners(host); // who owns which window may have changed
  if (p.reason === "lost" || p.reason === "given") return; // the person did it, in the window
  const st = store.get();
  const shown = browserWins(st).find((w) => w.host === host && w.browser === p.browserId);
  const asking = p.reason === "ask";
  if (shown && wm.leafOf(st.layout, shown.id)) {
    if (asking) {
      const leaf = wm.leafOf(st.layout, shown.id);
      if (leaf && leaf.tabs[leaf.active] !== shown.id) store.layout((l) => wm.focus(wm.activate(l, shown.id), l.focus));
      if (st.phone) store.toast(`${agent}'s browser asks you something`);
    }
    return;
  }
  const session = Object.values(st.wins).find((w) => w.kind === "session" && w.host === host && w.agent === agent && w.sessionId === p.sessionId);
  const win: BrowserWin = shown ?? { id: wm.newId("b"), kind: "browser", host, browser: p.browserId, agent, sessionId: p.sessionId };
  store.set((s) => {
    const before = s.layout.focus;
    const beside = session ? wm.leafOf(s.layout, session.id) : undefined;
    let l = beside ? wm.focus(s.layout, beside.id) : s.layout;
    const activeBefore = s.phone ? wm.findLeaf(l, l.focus)?.tabs[wm.findLeaf(l, l.focus)!.active] : undefined;
    l = wm.open(l, win.id, s.phone ? "tab" : "right");
    if (activeBefore) l = wm.activate(l, activeBefore); // the phone keeps showing what it showed
    return { wins: { ...s.wins, [win.id]: win }, layout: wm.focus(l, before) };
  });
  if (st.phone) store.toast(asking ? `${agent}'s browser asks you something` : `${agent} opened a browser`);
}

/**
 * A window whose browser closed (or whose gateway restarted) gets a new
 * one in its place: the session's again, or a new one of the person's.
 */
export async function reopen(win: BrowserWin) {
  // In the profile (or engine) it was in, the session's if it was one's.
  const spec = { profile: win.profile, engine: win.engine };
  const info = await create(win.host, win.agent && win.sessionId ? { agent: win.agent, sessionId: win.sessionId, ...spec } : spec);
  if (info) store.set((s) => (s.wins[win.id] ? { wins: { ...s.wins, [win.id]: { ...win, browser: info.id } } } : {}));
}

/** The switcher's rows: a new browser per host, each session's, and the open ones. */
export function browserRows(st: store.State) {
  type Row = { kind: "window"; id?: string; host: string; label: string; detail: string; rank: number; run: (how: "tab" | "right" | "down") => void };
  const rows: Row[] = [];
  for (const w of browserWins(st)) {
    const page = pageTitles.get(w.id) || "";
    rows.push({ kind: "window", id: w.id, host: w.host, label: `Browser: ${w.agent ?? (page || "blank")} @ ${w.host}`, detail: w.agent ? page : "", rank: 5.4, run: () => store.focusWin(w.id) });
  }
  for (const w of Object.values(st.wins)) {
    if (w.kind !== "session") continue;
    if (browserWins(st).some((b) => b.host === w.workspace && b.sessionId === w.sessionId && b.agent === w.agent)) continue;
    rows.push({
      kind: "window",
      host: w.workspace,
      label: `Browser: ${w.agent} @ ${w.workspace}`,
      detail: `the session's · ${w.cwd}`,
      rank: 5.6,
      run: (how) => void openSessionBrowser(w.workspace, w.agent, w.sessionId, how),
    });
  }
  for (const h of st.hosts) {
    if (h.reachable) rows.push({ kind: "window", host: h.name, label: `Browser @ ${h.name}`, detail: "a new browser window", rank: 5.7, run: (how) => void openBrowser(h.name, how) });
  }
  return rows;
}
