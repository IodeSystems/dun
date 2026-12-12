// The desk's sessions, with or without a window (docs/dun-acp.md "Closing
// a session's window"). Closing a session's window hides it: the session
// keeps running on its host, the desk keeps it (and saves it with the
// desk, as kept), and the switcher, the top bar's session list, the empty
// desk and the phone's overview offer it again; one with nothing in it
// (no message, no draft, nothing running) goes when its last window
// closes (emptyclose.ts). Only End, which asks
// first, ends it (store.endSession).

import { winSessionKey } from "./hosts";
import { status, type Session, type Status } from "./session";
import type { State, Win } from "./store";
import * as wm from "./wm";

export type SessionWin = Extract<Win, { kind: "session" }>;

/** A session the desk keeps with no window, as the saved desk holds it. */
export interface Kept {
  host: string;
  agent: string;
  sessionId: string;
  cwd: string;
  workspace: string;
}

export interface SessionRow {
  key: string;
  s: Session;
  status: Status;
  win?: string; // the window showing it, if it has one on the desk
}

const statusRank: Record<Status, number> = { waiting: 0, working: 1, idle: 2, disconnected: 3, ended: 4 };

/** The window showing session key, if one is on the desk. */
export function sessionWin(st: Pick<State, "wins" | "layout">, key: string): SessionWin | undefined {
  return Object.values(st.wins).find((w): w is SessionWin => w.kind === "session" && winSessionKey(w) === key && !!wm.leafOf(st.layout, w.id));
}

/**
 * Every session the desk holds, each with its window if it has one: those
 * waiting on the person first, then working, idle, disconnected, ended;
 * among equals, those with a window first, then by agent, host and directory.
 */
export function sessionRows(st: Pick<State, "wins" | "layout" | "sessions">): SessionRow[] {
  const shown = new Map<string, string>();
  for (const w of Object.values(st.wins)) if (w.kind === "session" && wm.leafOf(st.layout, w.id)) shown.set(winSessionKey(w), w.id);
  return Object.entries(st.sessions)
    .map(([key, s]) => ({ key, s, status: status(s), win: shown.get(key) }))
    .sort((a, b) => statusRank[a.status] - statusRank[b.status] || Number(!a.win) - Number(!b.win) || a.key.localeCompare(b.key));
}

/** The sessions with no window: closed, still running. */
export function closedRows(st: Pick<State, "wins" | "layout" | "sessions">): SessionRow[] {
  return sessionRows(st).filter((r) => !r.win);
}

/**
 * The sessions the saved desk keeps besides its windows: those with no
 * window that have not ended, so a reload reattaches them too.
 */
export function keptOf(st: Pick<State, "wins" | "layout" | "sessions">): Kept[] {
  return closedRows(st)
    .filter((r) => r.status !== "ended")
    .map(({ s }) => ({ host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, workspace: s.workspace }));
}

/**
 * The desk after opening session key: its window shown if it has one,
 * else a new window for it, as a tab of the focused tile or split as how
 * says (always a tab on the phone). Unchanged when the desk does not hold
 * the session.
 */
export function reopened(st: State, key: string, how: "tab" | "right" | "down", newId = () => wm.newId("w")): Pick<State, "wins" | "layout"> {
  const w = sessionWin(st, key);
  if (w) return { wins: st.wins, layout: wm.activate(st.layout, w.id) };
  const s = st.sessions[key];
  if (!s) return { wins: st.wins, layout: st.layout };
  // A window the desk still has but the tiles do not (none today) is reused.
  const stale = Object.values(st.wins).find((x): x is SessionWin => x.kind === "session" && winSessionKey(x) === key);
  const win: SessionWin = stale ?? { id: newId(), kind: "session", host: s.host, workspace: s.workspace, agent: s.agent, sessionId: s.id, cwd: s.cwd };
  return { wins: { ...st.wins, [win.id]: win }, layout: wm.open(st.layout, win.id, st.phone ? "tab" : how) };
}

/** A session's one-line description: its title, else its directory. */
export function sessionDetail(s: Session): string {
  return s.title ? `${s.title} · ${s.cwd}` : s.cwd;
}

export const statusWord: Record<Status, string> = { waiting: "waiting on you", working: "working", idle: "idle", disconnected: "reconnecting", ended: "ended" };
