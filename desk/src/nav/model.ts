// The side navigation's model (nav/SideNav.tsx, docs/dun-acp.md "The side
// navigation"): the desk's sessions, its other windows and the hosts with
// their agents, as the desktop's rail and the phone's drawer list them.
// Pure, built from the store's state, so it is tested.

import { agentsOf, connKey, defaultAgentOf, sessionKey, sessionName, splitLabel, winSessionKey, winTitle, type HostInfo } from "../hosts";
import { focusedOf } from "../phone/model";
import { status, type Session, type Status } from "../session";
import type { State, Win } from "../store";
import { costText } from "../forms/settings";
import * as wm from "../wm";
import { previousOf, type Logged } from "../recent";
import { sessionSnippet } from "../sessions";

export interface NavSession {
  key: string;
  s: Session;
  status: Status;
  title: string; // its name: its title, else its folder's name (hosts.ts sessionName)
  snippet: string; // what it asks, else its last message (sessions.ts sessionSnippet); "" when unknown
  win?: string; // its window, if it has one on the desk; none: closed, still running
  current: boolean; // its window is the focused one
  at?: number; // its last activity (ms), from its host's log; unknown: never folded
}

export type NavWinKind = Exclude<Win["kind"], "session">;

export interface NavWin {
  id: string;
  kind: NavWinKind;
  win: Win;
  title: string;
  detail: string;
  current: boolean; // the focused window
  shown: boolean; // its tile's active tab
}

export interface NavAgent {
  name: string;
  state: string; // its connection's state, else whether its host runs it
  what: string; // "dun v0.20.0" (its label's first half), else its name
  where: string; // "managed", "~/.local/bin (source build)"
  default: boolean;
}

export interface NavHost {
  name: string;
  self: boolean;
  reachable: boolean;
  error?: string;
  home: string;
  agents: NavAgent[]; // those that may start a session, the default first
  info: HostInfo; // for "No ACP agents here" and Install dun
}

export interface NavModel {
  sessions: NavSession[]; // all of them, in the nav's order
  listed: NavSession[]; // those listed one by one
  older: NavSession[]; // those folded under "N older" (olderOf)
  clearable: string[]; // the keys "Remove N" removes from the list: ended, or closed and idle
  windows: NavWin[];
  hosts: NavHost[];
  waiting: number; // sessions waiting on the person
  working: number;
}

type NavState = Pick<State, "wins" | "layout" | "sessions" | "hosts" | "conns" | "host">;

/** A closed idle session folds under "N older" after this long without activity. */
export const OLDER_IDLE_MS = 3 * 86400_000;
/** An ended one (with no window) after this long. */
export const OLDER_ENDED_MS = 86400_000;

/**
 * Whether a session row folds under "N older" (docs/dun-acp.md "Removing
 * sessions from the side bar"): only one with no window, idle for three
 * days or ended for one, by its host's log. One working, waiting,
 * reconnecting, shown or of unknown age is always listed.
 */
export function isOlder(n: NavSession, now: number): boolean {
  if (n.win || n.at === undefined) return false;
  if (n.status === "idle" || n.status === "detached") return now - n.at > OLDER_IDLE_MS; // detached: closed, not attached since the reconnect (store.ts)
  if (n.status === "ended") return now - n.at > OLDER_ENDED_MS;
  return false;
}

/** Whether "Remove N" takes a session: ended, or closed and idle; never a window's, a working or a waiting one. */
export function isClearable(n: NavSession): boolean {
  return !n.win && (n.status === "ended" || n.status === "idle" || n.status === "detached");
}

/** Each held session's last activity (ms) by key, from its host's logged sessions (recent.ts). */
export function activityOf(logged: Record<string, Logged[]>): Map<string, number> {
  const m = new Map<string, number>();
  for (const ls of Object.values(logged)) {
    for (const l of ls) {
      const t = Date.parse(l.updated);
      if (!Number.isNaN(t)) m.set(sessionKey(l.host, l.agent, l.sessionId), t);
    }
  }
  return m;
}

/** The hosts' logged sessions by key. */
export function loggedByKey(logged: Record<string, Logged[]>): Map<string, Logged> {
  const m = new Map<string, Logged>();
  for (const ls of Object.values(logged)) for (const l of ls) m.set(sessionKey(l.host, l.agent, l.sessionId), l);
  return m;
}

/**
 * The nav's sections. Sessions keep the order the desk took them in (a
 * list that reorders itself as agents start and stop working is hard to
 * click), with the ended ones last; the other windows are those on the
 * tiles, in the order they opened.
 */
export function navModel(st: NavState, logged: Record<string, Logged[]> = {}, now = Date.now()): NavModel {
  const at = activityOf(logged);
  const logs = loggedByKey(logged);
  const focused = focusedOf(st.layout);
  const shownIds = new Set(wm.leaves(st.layout.root).map((l) => l.tabs[l.active]));
  const winOf = new Map<string, string>();
  for (const w of Object.values(st.wins)) if (w.kind === "session" && wm.leafOf(st.layout, w.id)) winOf.set(winSessionKey(w), w.id);

  // An archived session is not the side bar's (Close…; the switcher lists it, dimmed).
  const sessions: NavSession[] = Object.entries(st.sessions).filter(([, s]) => !s.archived).map(([key, s]) => {
    const win = winOf.get(key);
    return { key, s, status: status(s), title: sessionName(s), snippet: sessionSnippet(s, logs.get(key)), win, current: !!win && win === focused, at: at.get(key) };
  });
  sessions.sort((a, b) => Number(a.status === "ended") - Number(b.status === "ended"));

  const windows: NavWin[] = [];
  for (const w of Object.values(st.wins)) {
    if (w.kind === "session" || !wm.leafOf(st.layout, w.id)) continue;
    const detail = w.kind === "terminal" ? w.cwd : w.kind === "files" || w.kind === "editor" ? w.path : w.kind === "browser" ? w.host : w.kind === "preview" ? (w.port ? `localhost:${w.port}${w.urlPath ?? "/"}` : (w.path ?? "")) : "";
    windows.push({ id: w.id, kind: w.kind, win: w, title: winTitle(w, st.host), detail, current: w.id === focused, shown: shownIds.has(w.id) });
  }

  const hosts: NavHost[] = st.hosts.map((h) => ({
    name: h.name,
    self: !!h.self || h.name === st.host,
    reachable: h.reachable,
    error: h.error,
    home: h.home ?? "",
    agents: agentsOf(h).map((a) => {
      const [what, where] = splitLabel(a);
      return { name: a.name, state: st.conns[connKey(h.name, a.name)] ?? (a.running ? "running" : "not started"), what, where, default: !!a.default };
    }),
    info: h,
  }));

  return {
    sessions,
    listed: sessions.filter((n) => !isOlder(n, now)),
    older: sessions.filter((n) => isOlder(n, now)),
    clearable: sessions.filter(isClearable).map((n) => n.key),
    windows,
    hosts,
    waiting: sessions.filter((x) => x.status === "waiting").length,
    working: sessions.filter((x) => x.status === "working").length,
  };
}

export interface NewTarget {
  host: string;
  agent: string;
  cwd: string;
}

/**
 * What the rail's + starts: a session like the focused one (its agent,
 * host and folder), else with the default agent of the first reachable host
 * with one (this gateway's first), in the folder it last started in, else the
 * host's home. Null when no agent answers.
 */
export function newSessionTarget(st: NavState, lastCwd: (host: string, agent: string) => string = () => ""): NewTarget | null {
  const w = st.wins[focusedOf(st.layout) ?? ""];
  if (w?.kind === "session") return { host: w.host, agent: w.agent, cwd: w.cwd };
  const hosts = [...st.hosts].sort((a, b) => Number(b.name === st.host) - Number(a.name === st.host));
  for (const h of hosts) {
    const agent = h.reachable ? defaultAgentOf(h)?.name : undefined;
    if (!agent) continue;
    return { host: h.name, agent, cwd: lastCwd(h.name, agent) || h.home || "" };
  }
  return null;
}

/**
 * Where the phone's drawer settles when a finger lets go of it (Drawer.tsx):
 * dx is how far it moved (px, + to the right), v how fast at the end (px per
 * ms). Swiping in from the edge (from "closed") opens it past a third of its
 * width, or on a flick; swiping it back (from "open") closes it the same way.
 */
export function drawerSettle(dx: number, v: number, width: number, from: "open" | "closed"): "open" | "closed" {
  const FLICK = 0.5;
  if (from === "closed") return dx > width / 3 || (v > FLICK && dx > 24) ? "open" : "closed";
  return dx < -width / 3 || (v < -FLICK && dx < -24) ? "closed" : "open";
}

/** A session's line in a tooltip or a label: "title · agent @ host · state". */
export function sessionTip(n: NavSession, word: string): string {
  const cost = n.s.usage?.cost ? ` · ${costText(n.s.usage.cost)}` : "";
  return `${n.title} · ${n.s.agent} @ ${n.s.host} · ${n.win ? word : "closed, " + word}${cost}`;
}

/**
 * dund's sessions running now that the desk does not hold (an editor's,
 * a terminal's), and agents' own sessions another process holds (an
 * editor's Claude): the nav lists them under the desk's, newest first, a few.
 */
export function runningElsewhere(logged: Record<string, Logged[]>, sessions: State["sessions"], limit = 6): Logged[] {
  return Object.values(logged)
    .flatMap((ls) => previousOf(ls, sessions))
    .filter((l) => (l.dund || l.listed) && !l.archived && (l.status === "live" || l.status === "idle"))
    .sort((a, b) => Date.parse(b.updated) - Date.parse(a.updated))
    .slice(0, limit);
}
