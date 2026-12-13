// The side navigation's model (nav/SideNav.tsx, docs/dun-acp.md "The side
// navigation"): the desk's sessions, its other windows and the hosts with
// their agents, as the desktop's rail and the phone's drawer list them.
// Pure, built from the store's state, so it is tested.

import { agentsOf, connKey, defaultAgentOf, sessionKey, sessionName, splitLabel, winSessionKey, winTitle, type HostInfo } from "../hosts";
import { focusedOf } from "../phone/model";
import { newSession, sessionState, status, subagents, type SessState, type Session, type Status } from "../session";
import type { State, Win } from "../store";
import { costText } from "../forms/settings";
import * as wm from "../wm";
import type { Logged } from "../recent";
import { oneLine, sessionSnippet } from "../sessions";
import { favKey, type Favorite } from "./favorites";

export interface NavSession {
  key: string;
  s: Session;
  status: Status;
  title: string; // its name: its title, else its folder's name (hosts.ts sessionName)
  snippet: string; // what it asks, else its last message (sessions.ts sessionSnippet); "" when unknown
  win?: string; // its window, if it has one on the desk; none: closed, still running
  current: boolean; // its window is the focused one
  at?: number; // its last activity (ms), from its host's log
  state: SessState; // where it stands for the person (session.ts sessionState): its group
  subagents: number; // subagents running in its turn, when the agent says (session.ts subagents)
  held: boolean; // the desk holds it (State.sessions); else only its host's log, or a favorite, knows it (s is a stand-in)
  running: boolean; // held and not ended, or its host says it runs; a favorite that does not is dimmed
  fav: boolean; // one of the person's favorites (favorites.ts)
  l?: Logged; // its host's log row, when one lists it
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
  sessions: NavSession[]; // the desk's, in its order (ended last)
  favorites: NavSession[]; // the person's, in their order, whatever their state
  needsYou: NavSession[]; // a permission or question waits on them, then a plan finished
  working: NavSession[]; // a turn runs (on a plan or not)
  recent: NavSession[]; // the desk's whose turn ended with nothing asked, newest first, RECENT_MAX at most
  rail: NavSession[]; // the collapsed rail's: favorites, needs you, working
  rest: number; // the sessions known (the desk's, the hosts' logs, the favorites) not listed: "All sessions (N)…"
  windows: NavWin[];
  hosts: NavHost[];
  waiting: number; // sessions waiting on the person
  busy: number; // sessions working
}

type NavState = Pick<State, "wins" | "layout" | "sessions" | "hosts" | "conns" | "host">;

/** How many sessions Recent lists (Carl 2026-12-12: "10 total recent"). */
export const RECENT_MAX = 10;

const needsRank = (n: NavSession) => (n.state === "interaction" ? 0 : n.state === "plan-finished" ? 1 : -1);
const isWorking = (n: NavSession) => n.state === "working" || n.state === "plan-working";

/** A stand-in Session for a row the desk does not hold (a host's log row, a favorite): what a row and its tooltip read. */
function standIn(host: string, agent: string, id: string, cwd: string, title?: string): Session {
  return { ...newSession(id, agent, cwd, host), title, connected: false, detached: true };
}

/** A host's log row's status: working or waiting when its engine says so (dund's, an agent's own), else idle. */
function loggedStatus(l: Logged): Status {
  return l.state === "busy" ? "working" : l.state === "asking" ? "waiting" : "idle";
}

/** A host's log row's state: what its status says; a log carries no plan or asks to say more. */
function loggedState(l: Logged): SessState {
  if (l.archived) return "archived"; // closed with a reason (Close…)
  return l.state === "busy" ? "working" : l.state === "asking" ? "interaction" : "your-turn";
}

/** Whether a host's log row runs now: the gateway holds it, or dund's engine or another process does. */
function loggedRuns(l: Logged): boolean {
  return l.live || l.status === "live" || l.status === "idle" || l.status === "recent";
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
export function navModel(st: NavState, logged: Record<string, Logged[]> = {}, favs: Favorite[] = []): NavModel {
  const at = activityOf(logged);
  const logs = loggedByKey(logged);
  const favKeys = new Set(favs.map(favKey));
  const focused = focusedOf(st.layout);
  const shownIds = new Set(wm.leaves(st.layout.root).map((l) => l.tabs[l.active]));
  const winOf = new Map<string, string>();
  for (const w of Object.values(st.wins)) if (w.kind === "session" && wm.leafOf(st.layout, w.id)) winOf.set(winSessionKey(w), w.id);

  const sessions: NavSession[] = Object.entries(st.sessions).map(([key, s]) => {
    const win = winOf.get(key);
    const stt = status(s);
    return { key, s, status: stt, state: sessionState(s), subagents: subagents(s), title: sessionName(s), snippet: sessionSnippet(s, logs.get(key)), win, current: !!win && win === focused, at: at.get(key), held: true, running: stt !== "ended", fav: favKeys.has(key), l: logs.get(key) };
  });
  sessions.sort((a, b) => Number(a.status === "ended") - Number(b.status === "ended"));
  const byKey = new Map(sessions.map((n) => [n.key, n]));
  const fromLog = (l: Logged): NavSession => {
    const key = sessionKey(l.host, l.agent, l.sessionId);
    const stt = loggedStatus(l);
    const s = standIn(l.host, l.agent, l.sessionId, l.cwd, l.title);
    return { key, s, status: stt, state: loggedState(l), subagents: 0, title: sessionName(l), snippet: oneLine(l.last || l.prompt || ""), current: false, at: at.get(key), held: false, running: loggedRuns(l), fav: favKeys.has(key), l };
  };

  // The groups (docs/dun-acp.md "The side navigation"; Carl 2026-12-12):
  // each session once, in the first it belongs to, by its state
  // (sessionState). Favorites, whatever their state, in the person's
  // order; Needs you: a permission or question waits, then a plan
  // finished; Working: a turn runs; Recent: the desk's whose turn ended
  // with nothing asked, newest first, RECENT_MAX at most. Those another
  // client runs (dund's, an agent's own) join Needs you and Working. An
  // ended one (deleted: its log is gone) is never listed but as a
  // favorite; an archived one (Close…) is in no group, not even Favorites
  // (it is kept there, and comes back when opened again); the rest are in
  // the switcher (All sessions…), the archived ones last, dimmed.
  const favorites: NavSession[] = favs
    .map((f) => {
      const k = favKey(f);
      const l = logs.get(k);
      return byKey.get(k) ?? (l ? fromLog(l) : { key: k, s: standIn(f.host, f.agent, f.sessionId, f.cwd ?? "", f.title), status: "idle" as const, state: "your-turn" as const, subagents: 0, title: sessionName({ title: f.title, cwd: f.cwd ?? "" }), snippet: "", current: false, held: false, running: false, fav: true });
    })
    .filter((n) => n.state !== "archived");
  const others = [...logs.values()].filter((l) => !byKey.has(sessionKey(l.host, l.agent, l.sessionId))).map(fromLog);
  const pool = [...sessions.filter((n) => n.status !== "ended"), ...others].filter((n) => !n.fav && n.state !== "archived");
  const needsYou = pool.filter((n) => needsRank(n) >= 0).sort((a, b) => needsRank(a) - needsRank(b)); // stable: the desk's order within
  const working = pool.filter(isWorking);
  const recent = pool
    .filter((n) => n.held && n.state === "your-turn")
    .sort((a, b) => (b.at ?? Infinity) - (a.at ?? Infinity)) // no log yet: just started
    .slice(0, RECENT_MAX);
  const known = new Set([...byKey.keys(), ...logs.keys(), ...favKeys]);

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
    favorites,
    needsYou,
    working,
    recent,
    rail: [...favorites, ...needsYou, ...working],
    rest: known.size - favorites.length - needsYou.length - working.length - recent.length,
    windows,
    hosts,
    waiting: sessions.filter((x) => x.status === "waiting").length,
    busy: sessions.filter((x) => x.status === "working").length,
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
  const state = n.win ? word : !n.running ? "not running" : "closed, " + word;
  return `${n.title} · ${n.s.agent} @ ${n.s.host} · ${state}${cost}`;
}
