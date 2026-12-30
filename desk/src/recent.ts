// Previous sessions and recent locations, per host. A host's gateway
// lists the sessions it has logs of (GET /h/<host>/sessions,
// internal/acpgw/sessions.go): live ones, and earlier ones a session/load
// brings back (reloaded by the agent, or rebuilt from the log). Their
// folders, with the folders this browser started sessions in, are the
// recent locations a new session offers (FolderPicker.tsx).

import { useEffect, useSyncExternalStore } from "react";
import { hostPath, sessionKey } from "./hosts";
import type { State } from "./store";
import { gwFetch } from "./net";
import { GqlError, gql, long, orOld } from "./gql/client";
import { CleanupSessionsDocument, RenameSessionDocument } from "./gql/graphql";
import { track } from "./model/changes";
import { followModel, modelOf, onModelChange, type HostModel } from "./model/store";
import { staleReads } from "./stale";
import type { Archived } from "./close/close";

export interface Logged {
  host: string;
  agent: string;
  sessionId: string;
  cwd: string;
  title?: string;
  prompt?: string;
  /** Its last message's start (internal/acpgw/sessions.go lastMessage), and whose. */
  last?: string;
  lastWho?: "agent" | "user";
  updated: string; // RFC 3339
  size: number;
  live: boolean;
  /** One of dund's sessions the gateway does not hold (an editor's, the TUI's...). */
  dund?: boolean;
  /** Who started it: "IntelliJ IDEA", "terminal", "web", "dun-acp", "dun" (unknown). */
  source?: string;
  /** dund's: live (an engine, a client on it), idle (an engine, no client), saved; an agent's listed one: live (another process holds it), recent (changed just now), saved. */
  status?: "live" | "idle" | "saved" | "recent";
  /** The engine's state while it runs: busy, asking, idle. */
  state?: string;
  /** The clients attached now ("IntelliJ IDEA", "terminal"). */
  clients?: string[];
  /** One of an agent's own sessions (its session/list: Claude Code's), not the gateway's. */
  listed?: boolean;
  /** It looks open in another client: opening offers a fork (internal/acpgw/listed.go). */
  inUse?: boolean;
  /** Closed with a reason (Close…; internal/acpgw/archive.go): the switcher lists it last, dimmed. */
  archived?: Archived;
  /** A session review: the id of the session it reviews (internal/acpgw/review.go). */
  reviewOf?: string;
  /** Its parent, the one link (proto.SessionSummary.SpawnedBy): the session that started it, by dund's id, a sub-agent's or a plan owner's ("you": the person). */
  spawnedBy?: string;
  /** A stream another session started (dun_subproject): that session, "<agent>:<session>", as its gateway recorded it (internal/acpgw logHeader.SpawnedBy). */
  startedBy?: string;
  /** The agent's id when a rebuilt log gave it another: a dun session's dund id. */
  agentSessionId?: string;
  // The side bar's (internal/acpgw/sidebar.go; docs/dun-acp.md "The side
  // bar's data"): kept current by the host's model, on a host whose model
  // answer says sidebar (its attached chats' facts, withModel), else by its
  // _dunacp/sessions pushes.
  /** Its spend so far: the last usage_update's cost. None for one of dund's. */
  cost?: SideCost;
  /** The last tool call's title_for_user (else its title), on one line. */
  line?: string;
  /** Where it stands. Not `state`, which is dund's engine's (busy, asking, idle). */
  activity?: Activity;
  /** Its next scheduled firing, when a loop or a scheduled message is set. */
  next?: SideNext;
}

/** Where a session stands, for the side bar (Carl 2026-12-15's legend). */
export type Activity = "waiting" | "working" | "plan-working" | "scheduled" | "done" | "your-turn" | "stopped";
export const ACTIVITIES: readonly Activity[] = ["waiting", "working", "plan-working", "scheduled", "done", "your-turn", "stopped"];

export interface SideCost {
  amount: number;
  currency: string;
  /** The agent priced it itself (dun's estimate). */
  estimate: boolean;
}

/**
 * A next firing, or one of a host's loops: at (RFC 3339), or idle (a
 * self-paced loop that fires when the session's turn ends, no time yet);
 * every, its pace ("5m"; "self" for one the model paces; none for a
 * message scheduled once); gate, the command that must exit 0 first; from,
 * whose: "gateway" (dun_loop) or "dund" (/loop, /schedule).
 */
export interface SideNext {
  from: "gateway" | "dund" | string;
  at?: string;
  idle?: boolean;
  every?: string;
  gate?: string;
  prompt?: string;
}

/** One of a host's loops, for the Scheduled section: its session as the rows name it. */
export interface HostLoop extends SideNext {
  agent: string;
  sessionId: string;
  /** dund's entry id and its session's name. */
  id?: number;
  name?: string;
  runs?: number;
  /** a gateway loop's firings left (none: until stopped) */
  left?: number;
}

const str = (v: unknown): string | undefined => (typeof v === "string" && v ? v : undefined);

export function toSideCost(c: any): SideCost | undefined {
  const amount = Number(c?.amount);
  if (!c || typeof c !== "object" || c.amount === null || !Number.isFinite(amount)) return undefined;
  return { amount, currency: typeof c.currency === "string" ? c.currency : "", estimate: c.estimate === true };
}

export function toSideNext(n: any): SideNext | undefined {
  if (!n || typeof n !== "object") return undefined;
  const out: SideNext = { from: typeof n.from === "string" ? n.from : "" };
  const at = str(n.at);
  if (at && !Number.isNaN(Date.parse(at))) out.at = at;
  if (n.idle === true) out.idle = true;
  if (!out.at && !out.idle) return undefined; // neither when nor idle: nothing to show
  for (const k of ["every", "gate", "prompt"] as const) {
    const v = str(n[k]);
    if (v) out[k] = v;
  }
  return out;
}

export function toActivity(a: unknown): Activity | undefined {
  return ACTIVITIES.includes(a as Activity) ? (a as Activity) : undefined;
}

export function toLoops(l: unknown): HostLoop[] {
  if (!Array.isArray(l)) return [];
  const out: HostLoop[] = [];
  for (const x of l) {
    const n = toSideNext(x);
    if (!n || typeof x.agent !== "string" || typeof x.sessionId !== "string" || !x.sessionId) continue;
    const h: HostLoop = { ...n, agent: x.agent, sessionId: x.sessionId };
    if (typeof x.id === "number") h.id = x.id;
    if (str(x.name)) h.name = x.name;
    if (typeof x.runs === "number" && x.runs > 0) h.runs = x.runs;
    if (typeof x.left === "number" && x.left > 0) h.left = x.left;
    out.push(h);
  }
  return out;
}

/** The side bar's fields of a row as the gateway sent them, checked; absent ones absent. */
export function sideOf(r: any): Pick<Logged, "cost" | "line" | "activity" | "next"> {
  const out: Pick<Logged, "cost" | "line" | "activity" | "next"> = {};
  const cost = toSideCost(r?.cost);
  if (cost) out.cost = cost;
  const line = str(r?.line);
  if (line) out.line = line;
  const activity = toActivity(r?.activity);
  if (activity) out.activity = activity;
  const next = toSideNext(r?.next);
  if (next) out.next = next;
  return out;
}

/** A /sessions row of host's, its side bar fields checked. */
export function toLogged(host: string, r: any): Logged {
  const { cost: _c, line: _l, activity: _a, next: _n, ...rest } = r ?? {};
  return { ...rest, host, ...sideOf(r) };
}

/**
 * The rows after a _dunacp/sessions push (internal/acpgw/sidebar.go): each
 * pushed row's side bar fields replace those of the row it names (agent,
 * sessionId), with its live and updated; a row the list does not have yet
 * is left for the next /sessions (missing: true says to ask for it).
 */
export function patchRows(rows: Logged[], patches: unknown): { rows: Logged[]; missing: boolean } {
  if (!Array.isArray(patches) || patches.length === 0) return { rows, missing: false };
  const by = new Map<string, any>();
  for (const p of patches) if (p && typeof p.agent === "string" && typeof p.sessionId === "string") by.set(p.agent + "\n" + p.sessionId, p);
  let missing = false;
  const seen = new Set<string>();
  const out = rows.map((r) => {
    const k = r.agent + "\n" + r.sessionId;
    const p = by.get(k);
    if (!p) return r;
    seen.add(k);
    const { cost: _c, line: _l, activity: _a, next: _n, ...rest } = r;
    const n: Logged = { ...rest, ...sideOf(p) };
    if (typeof p.live === "boolean") n.live = p.live;
    if (typeof p.updated === "string" && Date.parse(p.updated) > Date.parse(r.updated)) n.updated = p.updated;
    return n;
  });
  for (const k of by.keys()) if (!seen.has(k)) missing = true;
  return { rows: out, missing };
}

/**
 * The rows and loops as host's model says them (docs/dun-acp.md "The side
 * bar's data"), on a host whose model answer says sidebar: a row whose
 * chat is attached (the chat's agent, and its open_id or else its id, name
 * the row's agent and sessionId) takes the chat's cost, line, activity
 * and next (absent: none), is live, and is as new as the chat; another row
 * is as /sessions said it. The loops are every chat's, each naming its
 * chat's row, soonest first, the idle ones last. Another host's are rows
 * and loops as they are.
 */
export function withModel(rows: Logged[], hostLoops: HostLoop[], m: HostModel | undefined): { rows: Logged[]; loops: HostLoop[] } {
  if (!m?.sidebar) return { rows, loops: hostLoops };
  const attached = new Map<string, any>();
  const all: any[] = [];
  for (const r of m.recs.values()) {
    const c = r.type === "chat" ? r.body : undefined;
    if (!c || typeof c !== "object" || typeof c.agent !== "string") continue;
    const sessionId = typeof c.open_id === "string" && c.open_id ? c.open_id : r.id;
    if (c.attached === true) attached.set(c.agent + "\n" + sessionId, c);
    if (Array.isArray(c.loops)) for (const l of c.loops) all.push({ ...l, agent: c.agent, sessionId });
  }
  const out = rows.map((r) => {
    const c = attached.get(r.agent + "\n" + r.sessionId);
    if (!c) return r;
    const { cost: _c, line: _l, activity: _a, next: _n, ...rest } = r;
    const n: Logged = { ...rest, ...sideOf(c), live: true };
    if (typeof c.updated === "string" && Date.parse(c.updated) > Date.parse(r.updated)) n.updated = c.updated;
    return n;
  });
  const at = (l: HostLoop) => (l.at ? Date.parse(l.at) : Infinity);
  return { rows: out, loops: toLoops(all).sort((x, y) => (at(x) === at(y) ? 0 : at(x) < at(y) ? -1 : 1)) };
}

/** What a host's gateway says of an agent's own list. */
export interface ListedInfo {
  shown: number;
  asked: number;
  more: boolean;
  error?: string;
}

/** What a host's gateway says about dund's list (internal/acpgw/dundsessions.go). */
export interface DundInfo {
  up: boolean;
  agent?: string;
  total: number;
  shown: number;
  asked: number;
  error?: string;
}

// ---- the hosts' logged sessions, kept for the page

let logged: Record<string, Logged[]> = {}; // by host
let loops: Record<string, HostLoop[]> = {}; // by host: its Scheduled section
let dundInfo: Record<string, DundInfo | undefined> = {}; // by host
let listedInfo: Record<string, Record<string, ListedInfo> | undefined> = {}; // by host, then agent
let dundAsk: Record<string, number> = {}; // how many of dund's sessions to ask each host for
let emptyLogs: Record<string, number> = {}; // by host: logs of sessions nothing was asked in, not listed (internal/acpgw/sessions.go)
let fetched: Record<string, number> = {};
let reading: Record<string, Promise<void> | undefined> = {};
let again: Record<string, boolean> = {};
const DUND_PAGE = 30;
const subs = new Set<() => void>();
const FRESH_MS = 20_000;

function emit() {
  for (const f of subs) f();
}

// The rows and loops as the views read them: each host's withModel,
// made again only when its rows, its loops or its model changed, so a
// read with nothing changed gives the same object.
let shown: { logged: Record<string, Logged[]>; loops: Record<string, HostLoop[]> } = { logged: {}, loops: {} };
let shownFrom: Record<string, { rows?: Logged[]; loops?: HostLoop[]; model?: HostModel }> = {};

function shownNow() {
  const hosts = new Set([...Object.keys(logged), ...Object.keys(loops)]);
  let changed = hosts.size !== Object.keys(shownFrom).length;
  const from: typeof shownFrom = {};
  const next: typeof shown = { logged: {}, loops: {} };
  for (const h of hosts) {
    const m = modelOf(h);
    const f = { rows: logged[h], loops: loops[h], model: m?.sidebar ? m : undefined };
    from[h] = f;
    const was = shownFrom[h];
    if (was && was.rows === f.rows && was.loops === f.loops && was.model === f.model) {
      if (h in shown.logged) next.logged[h] = shown.logged[h];
      if (h in shown.loops) next.loops[h] = shown.loops[h];
      continue;
    }
    changed = true;
    const v = withModel(f.rows ?? [], f.loops ?? [], f.model);
    if (f.rows) next.logged[h] = v.rows;
    if (f.loops || f.model) next.loops[h] = v.loops;
  }
  if (!changed) return shown;
  shownFrom = from;
  shown = next;
  return shown;
}

/** Asks host's gateway for its logged sessions (again, once they are a while old; forced, always: after the read under way, when one is, so an older answer never lands last). */
export function refreshLogged(host: string, force = false): Promise<void> {
  const busy = reading[host];
  if (busy) {
    if (force) again[host] = true;
    return busy;
  }
  if (!force && Date.now() - (fetched[host] ?? 0) < FRESH_MS) return Promise.resolve();
  const p = (async () => {
    try {
      await readLogged(host);
    } finally {
      reading[host] = undefined;
    }
    if (again[host]) {
      delete again[host];
      await refreshLogged(host, true);
    }
  })();
  reading[host] = p;
  return p;
}

async function readLogged(host: string): Promise<void> {
  fetched = { ...fetched, [host]: Date.now() };
  try {
    const r = await gwFetch(hostPath(host, `sessions?dund=${dundAsk[host] ?? DUND_PAGE}&agents=${dundAsk[host] ?? DUND_PAGE}`), { credentials: "same-origin" });
    if (!r.ok) return; // an older gateway has no /sessions
    const j = await r.json();
    logged = { ...logged, [host]: (Array.isArray(j.sessions) ? j.sessions : []).map((s: unknown) => toLogged(host, s)) };
    loops = { ...loops, [host]: toLoops(j.loops) };
    dundInfo = { ...dundInfo, [host]: j.dund };
    listedInfo = { ...listedInfo, [host]: j.listed };
    emptyLogs = { ...emptyLogs, [host]: Number(j.empty) || 0 };
    emit();
  } catch {
    /* unreachable: nothing to offer */
  }
}

// A host whose sessions were read reads them again when its model changes
// (model/store.ts: a push, an event; nothing on a clock): a session made,
// its turn, its title, its close are changes of its chat record.
const stale = staleReads({ started: (h) => fetched[h] ?? 0, busy: (h) => reading[h], read: (h) => refreshLogged(h, true) });
onModelChange((h) => {
  emit(); // the side bar's facts, where the host's model has them (withModel)
  if (fetched[h]) stale.mark(h); // a busy model pushes many times a second: one read per gap (stale.ts)
});

/**
 * The logged sessions of the reachable hosts (with dund's), fetched as
 * needed: at once with fresh (a list just opened), else when a while old,
 * and again when the host's model changes (the gateway reuses a listing
 * for 5 s).
 */
export function useLogged(st: Pick<State, "hosts">, fresh = false): Record<string, Logged[]> {
  const v = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => shownNow().logged,
  );
  const names = st.hosts.filter((h) => h.reachable).map((h) => h.name).join("\n");
  useEffect(() => {
    const all = (force: boolean) => {
      for (const h of names.split("\n")) if (h) void refreshLogged(h, force);
    };
    all(fresh);
    for (const h of names.split("\n")) if (h) followModel(h);
  }, [names, fresh]);
  return v;
}

/**
 * A host's _dunacp/sessions push ({host, rows, loops?}; it comes on every
 * agent connection the desk has there, so twice is the same as once): the
 * rows it names are patched, and loops, when sent, replace the host's.
 * A row the desk has not listed yet has it read the list again. Not
 * applied on a host whose model answer says sidebar: its model has the
 * same facts (withModel).
 */
export function applySessionsNote(host: string, p: any) {
  if (modelOf(host)?.sidebar) return;
  const { rows, missing } = patchRows(logged[host] ?? [], p?.rows);
  let changed = rows !== logged[host];
  if (changed) logged = { ...logged, [host]: rows };
  if (Array.isArray(p?.loops)) {
    loops = { ...loops, [host]: toLoops(p.loops) };
    changed = true;
  }
  if (changed) emit();
  if (missing) void refreshLogged(host);
}

/** Each host's loops and scheduled messages (the side bar's Scheduled section), as its gateway last said. */
export function useHostLoops(): Record<string, HostLoop[]> {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => shownNow().loops,
  );
}

export function loopsNow(): Record<string, HostLoop[]> {
  return shownNow().loops;
}

/** What host's gateway said of dund's list. */
export function useDundInfo(): Record<string, DundInfo | undefined> {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => dundInfo,
  );
}

/** Whether host's dund has more sessions than were asked for. */
export function hasMoreDund(info: DundInfo | undefined, listed?: Record<string, ListedInfo>): boolean {
  return (!!info && info.total > info.asked) || Object.values(listed ?? {}).some((l) => l.more);
}

/** What host's gateway said of its agents' own lists. */
export function listedInfoOf(host: string): Record<string, ListedInfo> | undefined {
  return listedInfo[host];
}

/** How many empty sessions' logs host leaves out of its list (nothing was asked in them). */
export function useEmptyLogs(): Record<string, number> {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => emptyLogs,
  );
}

/** The list's "Clean up N empty sessions": host's gateway removes those logs (the mutation cleanupSessions where the path serves /api/, else POST /sessions/cleanup). */
export async function cleanUpEmpty(host: string): Promise<number> {
  const n = await orOld(
    host,
    () => gql(host, CleanupSessionsDocument, {}).then((d) => long(d.dun.v1.cleanupSessions?.removed) ?? 0, statusFirst),
    async () => {
      const r = await gwFetch(hostPath(host, "sessions/cleanup"), { method: "POST", credentials: "same-origin" });
      if (!r.ok) throw new Error(`${r.status} ${await r.text()}`);
      return Number((await r.json()).removed) || 0;
    },
  );
  console.info(`dun-acp: removed ${n} empty sessions' logs on ${host}`);
  await refreshLogged(host, true);
  return n;
}

/** A mutation's refusal in the route's words: "<status> <why>". */
function statusFirst(e: unknown): never {
  if (e instanceof GqlError && e.status) throw new Error(`${e.status} ${e.message}`);
  throw e;
}

/**
 * The person's rename of a session (the mutation renameSession where the
 * path serves /api/, else POST /sessions/rename): an open one's
 * title comes back on its socket, as an agent's own; the list is read again
 * for one only in the logs.
 */
export function renameSession(host: string, agent: string, sessionId: string, title: string): Promise<void> {
  return track({ host, id: sessionId, kind: "rename", what: title }, () => sendRename(host, agent, sessionId, title));
}

async function sendRename(host: string, agent: string, sessionId: string, title: string): Promise<void> {
  await orOld(
    host,
    () => gql(host, RenameSessionDocument, { body: { agent, sessionId, title } }).then(() => undefined, statusFirst),
    async () => {
      const r = await gwFetch(hostPath(host, "sessions/rename"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent, sessionId, title }),
      });
      if (!r.ok) throw new Error(`${r.status} ${(await r.text()).trim()}`);
    },
  );
  await refreshLogged(host, true);
}

/** Asks host for the next page of dund's sessions ("More…"). */
export async function moreDund(host: string): Promise<void> {
  dundAsk = { ...dundAsk, [host]: (dundAsk[host] ?? DUND_PAGE) + DUND_PAGE };
  await refreshLogged(host, true);
}

/** A previous session's mark: who started it, and dund's state of it ("IntelliJ IDEA · live"); a spawned session dund's queue holds for a slot is "queued". */
export function sourceText(l: Logged): string {
  if (l.listed) return `${l.source || l.agent} · ${l.status === "live" ? "in use" : l.status === "recent" ? "active just now" : "saved"}`;
  if (!l.dund) {
    const other = (l.clients ?? []).filter((c) => c !== "dun-acp");
    return other.length ? `also open in ${other.join(", ")}` : "";
  }
  const st =
    l.state === "queued" ? "queued" : l.status === "live" ? (l.state === "busy" ? "working" : l.state === "asking" ? "asking" : "live") : l.status === "idle" ? "idle" : "saved";
  return `${l.source || "dun"} · ${st}`;
}

/** For tests: a host's rows, and all of them. */
export function setLoggedForTest(host: string, rows: Logged[]) {
  logged = { ...logged, [host]: rows };
  stale.reset(); // no owed read from an earlier test
}
export function loggedNow(): Record<string, Logged[]> {
  return shownNow().logged;
}

/** Calls f after every change of the logged rows; returns the unsubscribe. */
export function onLogged(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

/** Marks a host's row of a session at once (Close…: archived), ahead of the host's next list. */
export function patchLogged(host: string, agent: string, sessionId: string, patch: Partial<Logged>) {
  const l = logged[host];
  if (!l?.some((x) => x.agent === agent && x.sessionId === sessionId)) return;
  logged = { ...logged, [host]: l.map((x) => (x.agent === agent && x.sessionId === sessionId ? { ...x, ...patch, live: false } : x)) };
  emit();
}

/** Forgets a session the desk ended, so it is not offered again. */
export function dropLogged(host: string, agent: string, sessionId: string) {
  const l = logged[host];
  if (!l) return;
  logged = { ...logged, [host]: l.filter((x) => !(x.agent === agent && x.sessionId === sessionId)) };
  emit();
}

/** The logged sessions the desk does not hold: previous ones, newest first. */
export function previousOf(all: Logged[], sessions: State["sessions"]): Logged[] {
  return all.filter((l) => !sessions[sessionKey(l.host, l.agent, l.sessionId)]);
}

// ---- recent locations

const RECENT = 12;
const recentKey = (host: string) => `dun-acp.recent.${host}`;

function readLocal(host: string): { cwd: string; at: number }[] {
  try {
    const v = JSON.parse(localStorage.getItem(recentKey(host)) ?? "[]");
    return Array.isArray(v) ? v.filter((x) => typeof x?.cwd === "string" && typeof x?.at === "number") : [];
  } catch {
    return [];
  }
}

/** Notes that a session started in cwd on host, for its recent locations. */
export function noteLocation(host: string, cwd: string, now = Date.now()) {
  const l = [{ cwd, at: now }, ...readLocal(host).filter((x) => x.cwd !== cwd)].slice(0, RECENT * 2);
  localStorage.setItem(recentKey(host), JSON.stringify(l));
}

/**
 * Recent locations on host, most recent first: the folders of its logged
 * sessions and those this browser started sessions in, each once.
 */
export function recentLocations(logs: Logged[], local: { cwd: string; at: number }[], limit = RECENT): { cwd: string; at: number }[] {
  const best = new Map<string, number>();
  for (const l of logs) if (l.cwd) best.set(l.cwd, Math.max(best.get(l.cwd) ?? 0, Date.parse(l.updated) || 0));
  for (const x of local) best.set(x.cwd, Math.max(best.get(x.cwd) ?? 0, x.at));
  return [...best]
    .map(([cwd, at]) => ({ cwd, at }))
    .sort((a, b) => b.at - a.at || a.cwd.localeCompare(b.cwd))
    .slice(0, limit);
}

export function localLocations(host: string) {
  return readLocal(host);
}

/** "3 min ago", "yesterday", or a date: when something last happened. */
export function ago(at: number, now = Date.now()): string {
  const s = Math.max(0, (now - at) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 2 * 86400) return "yesterday";
  if (s < 7 * 86400) return `${Math.floor(s / 86400)} days ago`;
  return new Date(at).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

/**
 * A row's parent: its SpawnedBy (dund's id; "you" is the person, no
 * parent), else the session whose dun_subproject started it (its gateway's
 * "<agent>:<session>"; docs/notes/stream-children.md, phase b). A row
 * from an older host names neither: a root, as before.
 */
export function upOf(l: Pick<Logged, "spawnedBy" | "startedBy"> | undefined): string {
  if (l?.spawnedBy && l.spawnedBy !== "you") return l.spawnedBy;
  const by = l?.startedBy ?? "";
  const i = by.indexOf(":");
  return i > 0 ? by.slice(i + 1) : "";
}
