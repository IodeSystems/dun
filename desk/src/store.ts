// The desk's state: the hosts and their agents, a connection per agent per
// host, the sessions, the windows and their tiling. One store; React reads
// it with useSyncExternalStore.

import { useSyncExternalStore } from "react";
import { AcpConn, AcpError, agentURL, type ConnState } from "./acp";
import { connKey, cwdKey, migrateWins, sessionKey, type AgentInfo, type HostInfo } from "./hosts";
import { focusedOf, phoneNow, syncMru } from "./phone/model";
import { onBrowserNote } from "./browser/open";
import { addNote, applyInfo, applyUpdate, endTurn, newSession, type Session } from "./session";
import { dropLogged, noteLocation } from "./recent";
import { keptOf, reopened, type Kept } from "./sessions";
import * as wm from "./wm";

export type { AgentInfo, HostInfo } from "./hosts";

// Every window but the hosts list is on a host (hosts.ts). A session has
// two: host, where its agent runs (its ACP connection), and workspace,
// where its files (and later terminals and browser) are: where it started.
// They are equal today; a session moved to another agent or host keeps its
// workspace, so anything about its files uses workspace, never host.
export type Win =
  | { id: string; kind: "hosts" }
  | { id: string; kind: "session"; host: string; workspace: string; agent: string; sessionId: string; cwd: string }
  | { id: string; kind: "editor"; host: string; path: string } // editor/
  | { id: string; kind: "files"; host: string; root: string; path: string } // tiles/FilesTile.tsx
  | { id: string; kind: "terminal"; host: string; cwd: string; shell?: string; title?: string } // term/: shell is the gateway's id once started; title, what the shell names itself (OSC 0/2)
  | { id: string; kind: "browser"; host: string; browser: string; agent?: string; sessionId?: string }; // browser/

export type Mode = null | "window" | "resize";

// AuthInfo is the gateway's /auth/info: whether sign-in with the identity
// provider is on, and whether this browser is signed in by a session.
export interface AuthInfo {
  oidc: boolean;
  issuer?: string;
  session: boolean;
  email?: string;
}

export interface State {
  authed: boolean | null; // null: not known yet
  auth: AuthInfo;
  error?: string;
  host: string; // the desk's gateway's own host name
  hosts: HostInfo[]; // /hosts: this host first
  conns: Record<string, ConnState>; // by connKey(host, agent)
  sessions: Record<string, Session>; // by sessionKey(host, agent, id)
  wins: Record<string, Win>;
  layout: wm.Layout;
  mode: Mode;
  hints: boolean; // the bottom hint bar (App.tsx), toggled by Shift Shift H
  switcher: boolean;
  desk: string;
  toast?: string;
  phone: boolean; // the phone view (phone/), not the tiles
  mru: string[]; // the windows, most recently used first (phone/model.ts)
}

let state: State = {
  authed: null,
  auth: { oidc: false, session: false },
  host: location.host,
  hosts: [],
  conns: {},
  sessions: {},
  wins: {},
  layout: wm.empty,
  mode: null,
  hints: true,
  switcher: false,
  desk: "Main",
  phone: phoneNow(),
  mru: [],
};

const subs = new Set<() => void>();

export function get(): State {
  return state;
}

export function set(patch: Partial<State> | ((s: State) => Partial<State>)) {
  const p = typeof patch === "function" ? patch(state) : patch;
  state = { ...state, ...p };
  if ("layout" in p || "wins" in p) state.mru = syncMru(state.mru, Object.keys(state.wins), focusedOf(state.layout));
  for (const f of subs) f();
  if ("layout" in p || "wins" in p || "mru" in p || "hints" in p) saveSoon();
}

/** Calls f after every change; returns the unsubscribe. */
export function subscribe(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

export function useStore<T>(sel: (s: State) => T): T {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => sel(state),
  );
}

function setSession(key: string, f: (s: Session) => Session) {
  set((st) => (st.sessions[key] ? { sessions: { ...st.sessions, [key]: f(st.sessions[key]) } } : {}));
}

let toastTimer: ReturnType<typeof setTimeout> | undefined;
export function toast(text: string) {
  set({ toast: text });
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => set({ toast: undefined }), 3000);
}

// ---- hosts

/** host's row of /hosts, if the gateway knows it. */
export function hostInfo(host: string, st = state): HostInfo | undefined {
  return st.hosts.find((h) => h.name === host);
}

/** This gateway's own host's agents. */
export function selfAgents(st = state): AgentInfo[] {
  return hostInfo(st.host, st)?.agents ?? [];
}

/** A host's home directory: where a new session starts by default. */
export function homeOf(host: string, st = state): string {
  return hostInfo(host, st)?.home ?? "";
}

/** The directory the last new session with agent on host started in. */
export function lastCwd(host: string, agent: string): string {
  const v = localStorage.getItem(cwdKey(host, agent));
  if (v) return v;
  // Before hosts, the desk kept one per agent, on its own host.
  return host === state.host ? (localStorage.getItem("dun-acp.cwd." + agent) ?? "") : "";
}

export function rememberCwd(host: string, agent: string, cwd: string) {
  localStorage.setItem(cwdKey(host, agent), cwd);
}

// ---- the gateway

async function api(path: string, init?: RequestInit): Promise<Response> {
  const r = await fetch(path, { credentials: "same-origin", ...init });
  if (r.status === 401) {
    set({ authed: false });
    throw new Error("not logged in");
  }
  return r;
}

export async function loadAuthInfo() {
  try {
    const r = await fetch("/auth/info", { credentials: "same-origin" });
    if (r.ok) set({ auth: { oidc: false, session: false, ...(await r.json()) } });
  } catch {
    // an older gateway, or none: the token form is enough
  }
}

/** Asks the gateway for its hosts again (each with its agents, or why it is unreachable). */
export async function refreshHosts(): Promise<void> {
  const r = await api("/hosts");
  if (!r.ok) throw new Error(`/hosts: ${r.status}`);
  const j = await r.json();
  set({ authed: true, hosts: j.hosts ?? [], host: j.self || location.host });
}

export async function boot() {
  await loadAuthInfo();
  try {
    await refreshHosts();
  } catch (e) {
    if (state.authed !== false) set({ error: String(e) });
    return;
  }
  await loadDesk();
}

export async function login(token: string): Promise<string | null> {
  const r = await fetch("/login", { method: "POST", body: token, credentials: "same-origin" });
  if (!r.ok) return (await r.text()) || `login: ${r.status}`;
  set({ authed: null });
  await boot();
  return null;
}

// signIn goes to the identity provider, which comes back to the desk.
export function signIn() {
  location.assign("/auth/login?return=" + encodeURIComponent(location.pathname + location.search));
}

// logOut ends the signed-in session and shows the login page.
export async function logOut() {
  await fetch("/auth/logout", { method: "POST", credentials: "same-origin" });
  location.assign("/");
}

// ---- desks

interface Saved {
  v: 1;
  layout: wm.Layout;
  wins: Record<string, Win>;
  mru?: string[];
  hints?: boolean;
  kept?: Kept[]; // sessions with no window, still running (sessions.ts)
}

let saveTimer: ReturnType<typeof setTimeout> | undefined;
let loaded = false;
function saveNow(keepalive = false) {
  clearTimeout(saveTimer);
  saveTimer = undefined;
  const body: Saved = { v: 1, layout: { ...state.layout, zoom: null }, wins: state.wins, mru: state.mru, hints: state.hints, kept: keptOf(state) };
  void api(`/desks/${encodeURIComponent(state.desk)}`, { method: "PUT", body: JSON.stringify(body), keepalive }).catch(() => {});
}
function saveSoon() {
  if (!loaded) return;
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => saveNow(), 400);
}
// A change still waiting is saved as the page goes: a reload, a closed
// tab, or a phone switching to another app.
if (typeof addEventListener === "function") {
  const flush = () => saveTimer !== undefined && saveNow(true);
  addEventListener("pagehide", flush);
  addEventListener("visibilitychange", () => document.visibilityState === "hidden" && flush());
}

async function loadDesk() {
  let saved: Saved | null = null;
  try {
    const r = await api(`/desks/${encodeURIComponent(state.desk)}`);
    if (r.ok) saved = await r.json();
  } catch {
    /* a new desk */
  }
  // A desk saved with every window closed stays empty (App.tsx's empty
  // desk); its closed sessions are kept.
  if (saved?.v === 1 && saved.layout) {
    // Windows saved before they named a host are on this one.
    const wins = migrateWins(saved.wins, state.host);
    set({ wins, layout: saved.layout, mru: saved.mru ?? [], hints: saved.hints ?? true });
    for (const w of Object.values(wins)) if (w.kind === "session") reattach(w);
    for (const k of saved.kept ?? []) void load(k.host, k.agent, k.sessionId, k.cwd, false, k.workspace || k.host);
  } else {
    const hosts: Win = { id: "hosts", kind: "hosts" };
    set({ wins: { hosts }, layout: wm.open(wm.empty, hosts.id) });
  }
  loaded = true;
}

// ---- agents and sessions

const conns = new Map<string, AcpConn>();

function conn(host: string, agent: string): AcpConn {
  const key = connKey(host, agent);
  let c = conns.get(key);
  if (c) return c;
  c = new AcpConn(`${agent} @ ${host}`, {
    notify: (method, p) => onNotify(host, agent, method, p),
    request: (method, p) => onRequest(host, agent, method, p),
    state: (s) => onConnState(host, agent, s),
  }, agentURL(host, agent));
  conns.set(key, c);
  c.start();
  return c;
}

function whenOpen(c: AcpConn): Promise<void> {
  if (c.state === "open") return Promise.resolve();
  return new Promise((resolve) => {
    const f = () => {
      if (c.state === "open") {
        subs.delete(f);
        resolve();
      }
    };
    subs.add(f);
  });
}

function onConnState(host: string, agent: string, s: ConnState) {
  set((st) => ({ conns: { ...st.conns, [connKey(host, agent)]: s } }));
  const mine = Object.values(state.sessions).filter((x) => x.host === host && x.agent === agent && !x.ended);
  if (s === "closed") {
    for (const x of mine) setSession(x.key, (v) => ({ ...v, connected: false, ask: undefined }));
  }
  if (s === "open") {
    // Reattach: the gateway replays what we missed and re-asks open questions.
    for (const x of mine) if (!x.connected) void load(host, agent, x.id, x.cwd, true, x.workspace);
  }
}

function onNotify(host: string, agent: string, method: string, p: any) {
  if (!p?.sessionId) return;
  if (method === "_dunacp/browser") return onBrowserNote(host, agent, p); // the agent used its browser
  const key = sessionKey(host, agent, p.sessionId);
  if (!state.sessions[key]) return;
  switch (method) {
    case "session/update":
      setSession(key, (s) => applyUpdate(s, p.update));
      break;
    case "_dunacp/prompt_started":
      setSession(key, (s) => ({ ...s, working: true }));
      break;
    case "_dunacp/prompt_done":
      setSession(key, endTurn);
      break;
    case "_dunacp/session_restored": // brought back from the gateway's log after a restart
      setSession(key, (s) => addNote(s, String(p.message ?? "Restored from the gateway's log.")));
      break;
    case "_dunacp/agent_exited":
      setSession(key, (s) => ({ ...s, working: false, ask: undefined, ended: "the agent exited" }));
      break;
  }
}

function onRequest(host: string, agent: string, method: string, p: any): Promise<unknown> {
  const key = p?.sessionId ? sessionKey(host, agent, p.sessionId) : "";
  if (method === "session/request_permission" && key && state.sessions[key]) {
    return new Promise((resolve) => {
      setSession(key, (s) => ({
        ...s,
        ask: {
          method,
          params: p,
          answer: (result) => {
            setSession(key, (v) => ({ ...v, ask: undefined }));
            resolve(result);
          },
        },
      }));
    });
  }
  return Promise.reject(new AcpError({ code: -32601, message: `the desk does not handle ${method}` }));
}

// Sessions with a session/load on the way, so a reconnect does not ask twice.
const loading = new Set<string>();

async function load(host: string, agent: string, sessionId: string, cwd: string, again = false, workspace = host) {
  const key = sessionKey(host, agent, sessionId);
  if (loading.has(key)) return;
  loading.add(key);
  try {
    const c = conn(host, agent);
    if (!again) {
      // Shown at once, as disconnected until its host answers (a host
      // that is down may take a while).
      set((st) => ({ sessions: { ...st.sessions, [key]: { ...newSession(sessionId, agent, cwd, host, workspace), connected: false } } }));
    }
    await whenOpen(c);
    // The replay rebuilds it from the start.
    setSession(key, () => ({ ...newSession(sessionId, agent, cwd, host, workspace), connected: false }));
    try {
      const info = await c.request("session/load", { sessionId, cwd, mcpServers: [] });
      setSession(key, (s) => ({ ...applyInfo(s, info), connected: true }));
    } catch (e) {
      setSession(key, (s) => ({ ...s, connected: true, ended: `could not reattach: ${(e as Error).message}` }));
    }
  } finally {
    loading.delete(key);
  }
}

function reattach(w: Extract<Win, { kind: "session" }>) {
  void load(w.host, w.agent, w.sessionId, w.cwd, false, w.workspace);
}

export async function startSession(host: string, agent: string, cwd: string, how: "tab" | "right" | "down" = "right") {
  const c = conn(host, agent);
  await whenOpen(c);
  let res: any;
  try {
    res = await c.request("session/new", { cwd, mcpServers: [] });
  } catch (e) {
    toast(`${agent} @ ${host}: ${(e as Error).message}`);
    return;
  }
  const sid: string = res.sessionId;
  const key = sessionKey(host, agent, sid);
  noteLocation(host, cwd); // recent.ts
  const win: Win = { id: wm.newId("w"), kind: "session", host, workspace: host, agent, sessionId: sid, cwd };
  set((st) => ({
    sessions: { ...st.sessions, [key]: applyInfo(newSession(sid, agent, cwd, host), res) },
    wins: { ...st.wins, [win.id]: win },
    layout: wm.open(st.layout, win.id, st.phone ? "tab" : how),
  }));
}

/** What an agent takes in a prompt besides text (its initialize answer). */
export function promptCaps(host: string, agent: string): { image?: boolean; embeddedContext?: boolean } {
  return conn(host, agent).init?.agentCapabilities?.promptCapabilities ?? {};
}

export async function prompt(key: string, text: string, attached: any[] = []) {
  const s = state.sessions[key];
  if (!s || (!text.trim() && attached.length === 0)) return;
  const c = conn(s.host, s.agent);
  const blocks = [...(text.trim() ? [{ type: "text", text }] : []), ...attached];
  setSession(key, (v) => ({ ...blocks.reduce((w, b) => applyUpdate(w, { sessionUpdate: "user_message_chunk", content: b }), v), working: true }));
  try {
    await c.request("session/prompt", { sessionId: s.id, prompt: blocks });
  } catch (e) {
    setSession(key, (v) => ({ ...v, items: [...v.items, { kind: "note", text: `The prompt failed: ${(e as Error).message}` }] }));
  } finally {
    setSession(key, endTurn);
  }
}

export function cancel(key: string) {
  const s = state.sessions[key];
  if (s) conn(s.host, s.agent).notify("session/cancel", { sessionId: s.id });
}

export async function setMode(key: string, modeId: string) {
  const s = state.sessions[key];
  if (!s) return;
  try {
    await conn(s.host, s.agent).request("session/set_mode", { sessionId: s.id, modeId });
    setSession(key, (v) => ({ ...v, mode: modeId }));
  } catch (e) {
    toast(`mode: ${(e as Error).message}`);
  }
}

// ---- windows

export function layout(f: (l: wm.Layout) => wm.Layout) {
  set((st) => ({ layout: f(st.layout) }));
}

/**
 * Closes window id. A session's window is hidden, not ended: the session
 * keeps running and stays in the switcher and the session list (sessions.ts).
 */
export function closeWin(id: string) {
  if (state.wins[id]?.kind === "session" && !state.phone) toast("Closed the window; the session keeps running. Sessions, at the top, or Ctrl/⌘ K opens it again.");
  set((st) => {
    const wins = { ...st.wins };
    delete wins[id];
    return { wins, layout: wm.close(st.layout, id) };
  });
}

export function openHosts(how: "tab" | "right" | "down" = "right") {
  const existing = state.wins.hosts;
  if (existing && wm.leafOf(state.layout, "hosts")) {
    layout((l) => wm.activate(l, "hosts"));
    return;
  }
  const hosts: Win = { id: "hosts", kind: "hosts" };
  set((st) => ({ wins: { ...st.wins, hosts }, layout: wm.open(st.layout, "hosts", st.phone ? "tab" : how) }));
}

export function focusWin(id: string) {
  layout((l) => wm.activate(l, id));
}

/** Shows session key: its window, else a new one (sessions.ts). */
export function reopenSession(key: string, how: "tab" | "right" | "down" = "right") {
  set((st) => reopened(st, key, how));
}

/**
 * Opens a session the desk does not hold, from its host's logs (recent.ts):
 * session/load reattaches a live one, and brings back an earlier one
 * (reloaded by its agent, or rebuilt from the log by the gateway).
 */
export function resumeSession(host: string, agent: string, sessionId: string, cwd: string, how: "tab" | "right" | "down" = "right") {
  const key = sessionKey(host, agent, sessionId);
  if (!state.sessions[key]) void load(host, agent, sessionId, cwd, false, host);
  reopenSession(key, how);
}

/**
 * Ends session key for real: session/close, so its host forgets it and
 * removes its log; then the desk drops it and its windows. A session whose
 * agent is gone is dropped even when its host cannot be told.
 */
export async function endSession(key: string): Promise<boolean> {
  const s = state.sessions[key];
  if (!s) return true;
  try {
    await conn(s.host, s.agent).request("session/close", { sessionId: s.id });
  } catch (e) {
    if (!s.ended) {
      toast(`Could not end the session: ${(e as Error).message}`);
      return false;
    }
  }
  dropLogged(s.host, s.agent, s.id);
  set((st) => {
    const sessions = { ...st.sessions };
    delete sessions[key];
    const wins = { ...st.wins };
    let layout = st.layout;
    for (const w of Object.values(st.wins)) {
      if (w.kind !== "session" || sessionKey(w.host, w.agent, w.sessionId) !== key) continue;
      delete wins[w.id];
      layout = wm.close(layout, w.id);
    }
    return { sessions, wins, layout };
  });
  return true;
}
