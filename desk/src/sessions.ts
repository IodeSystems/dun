// The desk's sessions, with or without a window (docs/dun-acp.md "Closing
// a session's window"). Closing a session's window hides it: the session
// keeps running on its host, the desk keeps it (and saves it with the
// desk, as kept), and the switcher, the top bar's session list, the empty
// desk and the phone's overview offer it again; one with nothing in it
// (no message, no draft, nothing running) goes when its last window
// closes (emptyclose.ts). Only Close… (a reason; store.closeSession) and
// Delete… (store.deleteSession) finish it.

import { sessionName, winSessionKey } from "./hosts";
import { upOf, type Logged } from "./recent";
import { askTitle, status, type Session, type Status } from "./session";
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
  title?: string; // shown until it is attached (a reload attaches only what a window shows)
  busy?: boolean; // working or waiting on the person when saved: attached at once on a reload
}

export interface SessionRow {
  key: string;
  s: Session;
  status: Status;
  win?: string; // the window showing it, if it has one on the desk
}

const statusRank: Record<Status, number> = { waiting: 0, working: 1, idle: 2, detached: 3, disconnected: 4, ended: 5 };

/** The window showing session key, if one is on the desk. */
export function sessionWin(st: Pick<State, "wins" | "layout">, key: string): SessionWin | undefined {
  return Object.values(st.wins).find((w): w is SessionWin => w.kind === "session" && winSessionKey(w) === key && !!wm.leafOf(st.layout, w.id));
}

/**
 * Every session the desk holds, each with its window if it has one: those
 * waiting on the person first, then working, idle, disconnected, ended;
 * among equals, the most recently active first (at: each one's last
 * activity, ms, by key), then those with a window, then by key.
 */
export function sessionRows(st: Pick<State, "wins" | "layout" | "sessions">, at?: Map<string, number>): SessionRow[] {
  const shown = new Map<string, string>();
  for (const w of Object.values(st.wins)) if (w.kind === "session" && wm.leafOf(st.layout, w.id)) shown.set(winSessionKey(w), w.id);
  const t = (k: string) => at?.get(k) ?? 0;
  return Object.entries(st.sessions)
    .map(([key, s]) => ({ key, s, status: status(s), win: shown.get(key) }))
    .sort((a, b) => statusRank[a.status] - statusRank[b.status] || t(b.key) - t(a.key) || Number(!a.win) - Number(!b.win) || a.key.localeCompare(b.key));
}

/** The sessions with no window: closed, still running. */
export function closedRows(st: Pick<State, "wins" | "layout" | "sessions">): SessionRow[] {
  return sessionRows(st).filter((r) => !r.win);
}

/**
 * The sessions the saved desk keeps besides its windows: those with no
 * window that have not ended. A reload holds them as not attached, and
 * attaches at once only the busy ones (store.ts "Attaching").
 */
export function keptOf(st: Pick<State, "wins" | "layout" | "sessions">): Kept[] {
  return closedRows(st)
    .filter((r) => r.status !== "ended")
    .map(({ s }) => {
      const k: Kept = { host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, workspace: s.workspace };
      if (s.title) k.title = s.title;
      if (s.working || s.ask) k.busy = true;
      return k;
    });
}

/**
 * Of the sessions keys, those the desk attaches at once (session/load)
 * when the page loads or a connection comes back (docs/dun-acp.md
 * "Attaching on a reconnect"), in the order they go: the focused window's
 * first, then the others a window on the desk shows (a tile or a tab),
 * then those working or waiting on the person (busy). The rest wait until
 * a window shows them: a desk that holds sixty sessions does not wake
 * sixty agents.
 */
export function attachFirst(st: Pick<State, "wins" | "layout" | "sessions">, keys: Iterable<string>, busy: (s: Session) => boolean): string[] {
  const want = new Set(keys);
  const out: string[] = [];
  const add = (k: string) => {
    if (want.delete(k)) out.push(k);
  };
  const tab = wm.focusedTab(st.layout);
  const focused = tab ? st.wins[tab] : undefined;
  if (focused?.kind === "session") add(winSessionKey(focused));
  for (const w of Object.values(st.wins)) if (w.kind === "session" && wm.leafOf(st.layout, w.id)) add(winSessionKey(w));
  for (const k of [...want]) if (st.sessions[k] && busy(st.sessions[k])) add(k);
  return out;
}

/**
 * The desk after opening session key: its window shown if it has one,
 * else a new window for it, placed as how says (store.placed: "new" in
 * a new leftmost column; always a tab on the phone). Unchanged when the desk does not hold
 * the session.
 */
export function reopened(
  st: State,
  key: string,
  how: wm.How,
  newId = () => wm.newId("w"),
  place = (st: State, id: string, how: wm.How) => wm.place(st.layout, id, st.phone ? "tab" : how).layout,
): Pick<State, "wins" | "layout"> {
  const w = sessionWin(st, key);
  if (w) return { wins: st.wins, layout: wm.activate(st.layout, w.id) };
  const s = st.sessions[key];
  if (!s) return { wins: st.wins, layout: st.layout };
  // A window the desk still has but the tiles do not (none today) is reused.
  const stale = Object.values(st.wins).find((x): x is SessionWin => x.kind === "session" && winSessionKey(x) === key);
  const win: SessionWin = stale ?? { id: newId(), kind: "session", host: s.host, workspace: s.workspace, agent: s.agent, sessionId: s.id, cwd: s.cwd };
  return { wins: { ...st.wins, [win.id]: win }, layout: place(st, win.id, how) };
}

export { sessionName };

/** Text on one line, at most n characters, an ellipsis when cut. */
export function oneLine(t: string, n = 200): string {
  const l = t.replace(/\s+/g, " ").trim();
  return l.length > n ? l.slice(0, n).trimEnd() + "…" : l;
}

/** What starts the session's instructions when they ride in a prompt (internal/acpgw/procenv.go instrBlock). */
const INSTR_HEADER = "[Instructions for this session";

/**
 * A session's last message on one line: its newest agent reply or the
 * person's prompt, whichever came last, from what the desk holds of it.
 * Only what the person or the agent said: not a project's instructions,
 * another session's message or the session's instructions (the gateway's,
 * as internal/acpgw/sessions.go lastMessage skips them). Undefined when it
 * holds none (a session not attached since a reload).
 */
export function lastMessage(s: Pick<Session, "items">): { who: "agent" | "user"; text: string } | undefined {
  for (let i = s.items.length - 1; i >= 0; i--) {
    const it = s.items[i];
    if (it.kind === "user" && (it.instr || it.from || it.auto)) continue; // dun's or dund's notice to the model is not what the session said
    if ((it.kind === "agent" || it.kind === "note") && it.nudge) continue; // the rename nudge's turn (session.ts)
    if ((it.kind === "agent" || it.kind === "user") && it.text.trim() && !it.text.trimStart().startsWith(INSTR_HEADER)) return { who: it.kind, text: oneLine(it.text) };
  }
  return undefined;
}

/**
 * The line under a session's name in the side bar and the switcher: what
 * it asks while it waits on the person, else its last message (the desk's,
 * else its host's log's, l), else nothing.
 */
export function sessionSnippet(s: Pick<Session, "items" | "ask"> | undefined, l?: Pick<Logged, "last" | "prompt">): string {
  if (s?.ask) return oneLine(askTitle(s.ask));
  const m = s && lastMessage(s);
  if (m) return m.text;
  return oneLine(l?.last || l?.prompt || "");
}

export const statusWord: Record<Status, string> = { waiting: "waiting on you", working: "working", idle: "idle", disconnected: "reconnecting", detached: "not attached", ended: "ended" };

/**
 * A host's logged sessions with each sub-agent's row ("<parent>.<n>",
 * Logged.parent) moved under its parent's, marked sub; one whose parent
 * the list does not have stays where it was (aw4 i_1ma1psp5d814fnx3xvv34e).
 */
export function nestSubs(rows: Logged[]): { l: Logged; sub: boolean }[] {
  const id = (l: Logged) => l.host + "\n" + l.sessionId;
  const up = (l: Logged) => l.parent || upOf(l); // a sub-agent's parent, else who started it (a plan owner's spawner, a stream's starter)
  const ids = new Set<string>();
  for (const l of rows) {
    if (up(l)) continue;
    ids.add(id(l));
    if (l.agentSessionId) ids.add(l.host + "\n" + l.agentSessionId);
  }
  const under = new Map<string, Logged[]>();
  const nested = (l: Logged) => !!up(l) && ids.has(l.host + "\n" + up(l));
  for (const l of rows) if (nested(l)) under.set(l.host + "\n" + up(l), [...(under.get(l.host + "\n" + up(l)) ?? []), l]);
  const out: { l: Logged; sub: boolean }[] = [];
  for (const l of rows) {
    if (nested(l)) continue;
    out.push({ l, sub: false });
    const kids = [...(under.get(id(l)) ?? []), ...(l.agentSessionId ? (under.get(l.host + "\n" + l.agentSessionId) ?? []) : [])];
    for (const k of kids) out.push({ l: k, sub: true });
  }
  return out;
}
