// The desk's state: the gateway's agents, a connection per agent, the
// sessions, the windows and their tiling. One store; React reads it with
// useSyncExternalStore.

import { useSyncExternalStore } from "react";
import { AcpConn, AcpError, type ConnState } from "./acp";
import { focusedOf, phoneNow, syncMru } from "./phone/model";
import { applyInfo, applyUpdate, newSession, type Session } from "./session";
import * as wm from "./wm";

export interface AgentInfo {
  name: string;
  running: boolean;
  initialize?: any;
}

export type Win =
  | { id: string; kind: "hosts" }
  | { id: string; kind: "session"; agent: string; sessionId: string; cwd: string }
  | { id: string; kind: "editor"; host: string; path: string } // editor/
  | { id: string; kind: "files"; host: string; root: string; path: string }; // tiles/FilesTile.tsx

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
  home: string;
  host: string;
  rfd?: string;
  agents: AgentInfo[];
  conns: Record<string, ConnState>;
  sessions: Record<string, Session>;
  wins: Record<string, Win>;
  layout: wm.Layout;
  mode: Mode;
  switcher: boolean;
  desk: string;
  toast?: string;
  phone: boolean; // the phone view (phone/), not the tiles
  mru: string[]; // the windows, most recently used first (phone/model.ts)
}

let state: State = {
  authed: null,
  auth: { oidc: false, session: false },
  home: "",
  host: location.host,
  agents: [],
  conns: {},
  sessions: {},
  wins: {},
  layout: wm.empty,
  mode: null,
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
  if ("layout" in p || "wins" in p || "mru" in p) saveSoon();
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

function setSession(id: string, f: (s: Session) => Session) {
  set((st) => (st.sessions[id] ? { sessions: { ...st.sessions, [id]: f(st.sessions[id]) } } : {}));
}

let toastTimer: ReturnType<typeof setTimeout> | undefined;
export function toast(text: string) {
  set({ toast: text });
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => set({ toast: undefined }), 3000);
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

export async function boot() {
  await loadAuthInfo();
  try {
    const r = await api("/agents");
    if (!r.ok) throw new Error(`/agents: ${r.status}`);
    const j = await r.json();
    set({ authed: true, agents: j.agents ?? [], rfd: j.rfdRevision, home: j.home ?? "", host: j.host || location.host });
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
}

let saveTimer: ReturnType<typeof setTimeout> | undefined;
let loaded = false;
function saveNow(keepalive = false) {
  clearTimeout(saveTimer);
  saveTimer = undefined;
  const body: Saved = { v: 1, layout: { ...state.layout, zoom: null }, wins: state.wins, mru: state.mru };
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
  if (saved?.v === 1 && saved.layout?.root) {
    set({ wins: saved.wins, layout: saved.layout, mru: saved.mru ?? [] });
    for (const w of Object.values(saved.wins)) if (w.kind === "session") reattach(w);
  } else {
    const hosts: Win = { id: "hosts", kind: "hosts" };
    set({ wins: { hosts }, layout: wm.open(wm.empty, hosts.id) });
  }
  loaded = true;
}

// ---- agents and sessions

const conns = new Map<string, AcpConn>();

function conn(agent: string): AcpConn {
  let c = conns.get(agent);
  if (c) return c;
  c = new AcpConn(agent, {
    notify: (method, p) => onNotify(method, p),
    request: (method, p) => onRequest(method, p),
    state: (s) => onConnState(agent, s),
  });
  conns.set(agent, c);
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

function onConnState(agent: string, s: ConnState) {
  set((st) => ({ conns: { ...st.conns, [agent]: s } }));
  const mine = Object.values(state.sessions).filter((x) => x.agent === agent && !x.ended);
  if (s === "closed") {
    for (const x of mine) setSession(x.id, (v) => ({ ...v, connected: false, ask: undefined }));
  }
  if (s === "open") {
    // Reattach: the gateway replays what we missed and re-asks open questions.
    for (const x of mine) if (!x.connected) void load(agent, x.id, x.cwd, true);
  }
}

function onNotify(method: string, p: any) {
  const sid = p?.sessionId;
  if (!sid || !state.sessions[sid]) return;
  switch (method) {
    case "session/update":
      setSession(sid, (s) => applyUpdate(s, p.update));
      break;
    case "_dunacp/prompt_started":
      setSession(sid, (s) => ({ ...s, working: true }));
      break;
    case "_dunacp/prompt_done":
      setSession(sid, (s) => ({ ...s, working: false }));
      break;
    case "_dunacp/agent_exited":
      setSession(sid, (s) => ({ ...s, working: false, ask: undefined, ended: "the agent exited" }));
      break;
  }
}

function onRequest(method: string, p: any): Promise<unknown> {
  const sid = p?.sessionId;
  if (method === "session/request_permission" && sid && state.sessions[sid]) {
    return new Promise((resolve) => {
      setSession(sid, (s) => ({
        ...s,
        ask: {
          method,
          params: p,
          answer: (result) => {
            setSession(sid, (v) => ({ ...v, ask: undefined }));
            resolve(result);
          },
        },
      }));
    });
  }
  return Promise.reject(new AcpError({ code: -32601, message: `the desk does not handle ${method}` }));
}

async function load(agent: string, sessionId: string, cwd: string, again = false) {
  const c = conn(agent);
  await whenOpen(c);
  if (!again) {
    set((st) => ({ sessions: { ...st.sessions, [sessionId]: newSession(sessionId, agent, cwd) } }));
  } else {
    // The replay rebuilds it from the start.
    setSession(sessionId, () => ({ ...newSession(sessionId, agent, cwd), connected: false }));
  }
  try {
    const info = await c.request("session/load", { sessionId, cwd, mcpServers: [] });
    setSession(sessionId, (s) => ({ ...applyInfo(s, info), connected: true }));
  } catch (e) {
    setSession(sessionId, (s) => ({ ...s, connected: true, ended: `could not reattach: ${(e as Error).message}` }));
  }
}

function reattach(w: Extract<Win, { kind: "session" }>) {
  void load(w.agent, w.sessionId, w.cwd);
}

export async function startSession(agent: string, cwd: string, how: "tab" | "right" | "down" = "right") {
  const c = conn(agent);
  await whenOpen(c);
  let res: any;
  try {
    res = await c.request("session/new", { cwd, mcpServers: [] });
  } catch (e) {
    toast(`${agent}: ${(e as Error).message}`);
    return;
  }
  const sid: string = res.sessionId;
  const win: Win = { id: wm.newId("w"), kind: "session", agent, sessionId: sid, cwd };
  set((st) => ({
    sessions: { ...st.sessions, [sid]: applyInfo(newSession(sid, agent, cwd), res) },
    wins: { ...st.wins, [win.id]: win },
    layout: wm.open(st.layout, win.id, st.phone ? "tab" : how),
  }));
}

/** What an agent takes in a prompt besides text (its initialize answer). */
export function promptCaps(agent: string): { image?: boolean; embeddedContext?: boolean } {
  return conn(agent).init?.agentCapabilities?.promptCapabilities ?? {};
}

export async function prompt(sessionId: string, text: string, attached: any[] = []) {
  const s = state.sessions[sessionId];
  if (!s || (!text.trim() && attached.length === 0)) return;
  const c = conn(s.agent);
  const blocks = [...(text.trim() ? [{ type: "text", text }] : []), ...attached];
  setSession(sessionId, (v) => ({ ...blocks.reduce((w, b) => applyUpdate(w, { sessionUpdate: "user_message_chunk", content: b }), v), working: true }));
  try {
    await c.request("session/prompt", { sessionId, prompt: blocks });
  } catch (e) {
    setSession(sessionId, (v) => ({ ...v, items: [...v.items, { kind: "note", text: `The prompt failed: ${(e as Error).message}` }] }));
  } finally {
    setSession(sessionId, (v) => ({ ...v, working: false }));
  }
}

export function cancel(sessionId: string) {
  const s = state.sessions[sessionId];
  if (s) conn(s.agent).notify("session/cancel", { sessionId });
}

export async function setMode(sessionId: string, modeId: string) {
  const s = state.sessions[sessionId];
  if (!s) return;
  try {
    await conn(s.agent).request("session/set_mode", { sessionId, modeId });
    setSession(sessionId, (v) => ({ ...v, mode: modeId }));
  } catch (e) {
    toast(`mode: ${(e as Error).message}`);
  }
}

// ---- windows

export function layout(f: (l: wm.Layout) => wm.Layout) {
  set((st) => ({ layout: f(st.layout) }));
}

export function closeWin(id: string) {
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
