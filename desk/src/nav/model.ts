// The side navigation's model (nav/SideNav.tsx, docs/dun-acp.md "The side
// navigation"): the desk's sessions, its other windows and the hosts with
// their agents, as the desktop's rail and the phone's drawer list them.
// Pure, built from the store's state, so it is tested.

import { agentsOf, connKey, defaultAgentOf, folderName, ownTitle, sessionKey, sessionName, splitLabel, winSessionKey, winTitle, type HostInfo } from "../hosts";
import { focusedOf } from "../phone/model";
import { newSession, sessionState, status, subagents, type SessState, type Session, type Status } from "../session";
import type { State, Win } from "../store";
import { costText } from "../forms/settings";
import * as wm from "../wm";
import { upOf, type Activity, type HostLoop, type Logged, type SideCost, type SideNext } from "../recent";
import type { Job } from "../session";
import { oneLine, sessionSnippet } from "../sessions";
import { plainCall, plainTitle } from "../tools/plain";
import { favKey, type Favorite } from "./favorites";
import { subParent } from "./tree";
import { ACTIVE_DEFAULT, Tiers, type Sort } from "./tiers";

export interface NavSession {
  key: string;
  s: Session;
  status: Status;
  title: string; // its own title (hosts.ts ownTitle: the desk's, else its host's row's), else its folder's name (sessionName); a row's name is navName
  snippet: string; // what it asks, else its last message (sessions.ts sessionSnippet); "" when unknown
  win?: string; // its window, if it has one on the desk; none: closed, still running
  current: boolean; // its window is the focused one
  at?: number; // its last activity (ms), from its host's log
  state: SessState; // where it stands for the person (session.ts sessionState): its group
  subagents: number; // subagents running in its turn, when the agent says (session.ts subagents)
  held: boolean; // the desk holds it (State.sessions); else only its host's log, or a favorite, knows it (s is a stand-in)
  running: boolean; // held and not ended, or its host says it runs; a favorite that does not is dimmed
  fav: boolean; // one of the person's favorites (favorites.ts): Pinned
  l?: Logged; // its host's log row, when one lists it
  // The side bar's row (docs/mockups/sidebar.html "Proposed"; recent.ts's side fields):
  activity: Activity; // its status icon, and Waiting on you
  folder: string; // the name's first word: its folder's name
  short: string; // its title's first three words ("" when the title is its folder's name), else what it was asked (askedOf) in three words; "" when it has neither
  titled: boolean; // it has its own title (ownTitle), even one equal to its folder's name: the ask layer's title does not replace it
  asked?: string; // what it was asked (askedOf), when short is taken from it: a line that only says it again is not shown (echoesAsked)
  cost?: SideCost; // its spend so far
  line: string; // under the name: its last tool call's title_for_user, else the call in plain words (tools/plain.ts); "" when unknown
  next?: SideNext; // its next scheduled firing
  parent?: string; // a sub-agent's: its parent session's dund id (its host's row's, else its id "<parent>.<n>")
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

/** One of the Scheduled section's rows: a host's loop or scheduled message. */
export interface NavLoop {
  key: string; // host, agent, session id, and which entry
  host: string;
  loop: HostLoop;
  n?: NavSession; // its session, when the desk knows it (a click opens it)
  name: string; // its session's name, else dund's, else what it sends
}

/** One of the Background jobs section's rows: a running job of a session the desk holds. */
export interface NavJob {
  key: string; // the session's key, the job's owner and id (a child numbers its jobs from 1)
  n: NavSession;
  job: Job;
}

export interface NavModel {
  sessions: NavSession[]; // the desk's, in its order (ended last)
  favorites: NavSession[]; // the person's, in their order, whatever their state (archived ones left out)
  waiting: NavSession[]; // Waiting on you: a question waits on the person; shown only here until answered
  pinned: NavSession[]; // Pinned: the favorites not waiting, in the person's order (a closed one is in Recent)
  rest: NavSession[]; // the rest, Active's and Recent's (tiered), newest first: neither waiting nor pinned nor nested, the closed ones among them
  every: NavSession[]; // every session the sections hold, and the sub-agents nested in them: a host's window lists its host's
  subsOf: Record<string, NavSession[]>; // by a row's key: the sub-agent sessions nested under it (tree.ts), not in a section of their own
  all: number; // every session known (the desk's, the hosts' logs, the favorites): none, "No sessions yet" and no Recent (N) lines
  spent: string; // today's spend, the last line's ("$6.05"); "" when nothing is known (todaySpend)
  scheduled: NavLoop[]; // the hosts' loops, as each host sent them (soonest first)
  jobs: NavJob[]; // running background jobs
  windows: NavWin[];
  hosts: NavHost[];
  busy: number; // sessions working
}

type NavState = Pick<State, "wins" | "layout" | "sessions" | "hosts" | "conns" | "host">;


/**
 * A row's name (hosts.ts sessionName's order): its own title whole, else
 * what it was asked (the ask layer's title, askName, then its first
 * message's telling words), else its folder's name. Every surface that
 * names a row calls this: the side bar, its trees, the host window, the
 * loops.
 */
export function navName(n: Pick<NavSession, "titled" | "title" | "short" | "s">, askName?: string): string {
  return sessionName({ title: n.titled ? n.title : undefined, cwd: n.s.cwd }, askName || n.short);
}

/** A name's title part: its first three words (the mockup's "fix e2e nightly"). */
export function shortTitle(title: string | undefined, folder: string): string {
  const t = (title ?? "").trim();
  if (!t || t === folder) return "";
  return t.split(/\s+/).slice(0, 3).join(" ");
}

/** What starts the session's instructions when they ride in a prompt (internal/acpgw/procenv.go instrBlock), and dun's tag on its own messages (names.go). */
const NOT_ASKED = ["[Instructions for this session", "[dun-acp]"];
const notAsked = (t: string) => NOT_ASKED.some((h) => t.includes(h)) || /^\[dun\] /.test(t.trim()); // and dund's notices ("[dun] your plan …", a stream's step)

/**
 * What a session was asked, for a row with no title of its own: the
 * person's first message (held, its first user item; else its host's log
 * row's first prompt), not dun's or dund's notices, the rename nudge, a
 * project's instructions or another session's message. "" when none.
 */
export function askedOf(s: Pick<Session, "items"> | undefined, l?: Pick<Logged, "prompt">): string {
  for (const it of s?.items ?? []) {
    if (it.kind !== "user" || it.instr || it.from || it.auto || !it.text.trim()) continue;
    if (notAsked(it.text)) continue;
    return oneLine(it.text);
  }
  const p = (l?.prompt ?? "").trim();
  return p && !notAsked(p) ? oneLine(p) : "";
}

/** Words that say little in a name taken from what was asked: question words, auxiliaries, articles, pronouns, prepositions, "please". */
export const FILLER = new Set(
  ("what which who whom whose when where why how " +
    "is are was were be been am do does did can could would should will shall may might must has have had " +
    "a an the " +
    "i me my we us our you your it its they them their this that these those there " +
    "in on at of to for from with by about into over and or " +
    "please let lets let's").split(" "),
);

const trail = /[,.;:!?…]+$/;

/**
 * A name's words from what it was asked: its three most telling, in their
 * order, filler (FILLER) dropped ("What are the three oldest notes?" →
 * "three oldest notes"); its first three when all of it is filler. A
 * trailing comma, stop or question mark is dropped.
 */
export function askedShort(asked: string, folder: string): string {
  const t = asked.trim();
  if (!t || t === folder) return "";
  const words = t.split(/\s+/);
  const kept = words.filter((w) => {
    const k = w.toLowerCase().replace(/^[^\p{L}\p{N}]+|[^\p{L}\p{N}']+$/gu, "");
    return k !== "" && !FILLER.has(k);
  });
  return (kept.length ? kept : words).slice(0, 3).map((w) => w.replace(trail, "")).filter(Boolean).join(" ");
}

/**
 * A line that only says again what the session was asked: the ask itself,
 * or a reply that opens by quoting it ("You said “What are the three
 * oldest notes…”"). Either may be cut short with "…".
 */
export function echoesAsked(line: string, asked: string): boolean {
  if (!line || !asked) return false;
  const same = (a: string, b: string) => {
    const x = a.replace(/…$/, "");
    const y = b.replace(/…$/, "");
    if (x === y) return true;
    return (a.endsWith("…") && y.startsWith(x)) || (b.endsWith("…") && x.startsWith(y));
  };
  if (same(line, asked)) return true;
  const m = /^You said “([^”]*)”/.exec(line);
  return !!m && same(m[1], asked);
}

/** What a row says under its name (snippet.ts says whether): what it asks
 *  while it waits; its next run while scheduled; else its last tool call's
 *  title_for_user, else its last message. A row named by what it was asked
 *  (asked) says nothing of a line that only says that again (echoesAsked). */
export function rowLine(n: NavSession, now: number, asked = n.titled ? "" : (n.asked ?? "")): string {
  const said = (t: string) => (echoesAsked(t, asked) ? "" : t);
  const line = said(n.line);
  const snippet = said(n.snippet);
  if (n.activity === "waiting") return snippet || line;
  const base = line || snippet;
  if (n.activity === "scheduled" && n.next) {
    const w = whenText(n.next, now);
    return [w && (n.next.at ? "next run " + w : w), base].filter(Boolean).join(" · ");
  }
  return base;
}

/** The last tool call that a held session's turn made, on one line: its title_for_user, else the call in plain words (tools/plain.ts plainCall). */
export function lastToolLine(s: Pick<Session, "tools">): string {
  const ts = Object.values(s.tools);
  for (let i = ts.length - 1; i >= 0; i--) {
    const t = ts[i];
    const v = typeof t.rawInput?.title_for_user === "string" && t.rawInput.title_for_user.trim() ? t.rawInput.title_for_user : t.title?.trim() ? plainCall(t) : "";
    if (v?.trim()) return oneLine(v);
  }
  return "";
}

const live = new Set<Activity>(["waiting", "working", "plan-working"]);

/** A held session said something after its last tool call: what it said
 *  is what it last did, so its row's line is that (rowLine's snippet), not
 *  the call's title. The rename nudge's turn and dun's notices are skipped. */
export function saidSinceLastTool(s: Pick<Session, "items">): boolean {
  for (let i = s.items.length - 1; i >= 0; i--) {
    const it = s.items[i];
    if ("nudge" in it && it.nudge) continue;
    if (it.kind === "tool") return false;
    if (it.kind === "agent" && it.text.trim()) return true;
  }
  return false;
}

/**
 * Where a session stands, for its icon (recent.ts Activity): a held,
 * connected one's own turn and questions first (they arrive before its
 * host's push), else its host's word, else what the desk has.
 */
export function activityOf(n: Pick<NavSession, "held" | "state" | "s" | "l">): Activity {
  const own: Activity | undefined = n.state === "interaction" ? "waiting" : n.state === "plan-working" ? "plan-working" : n.state === "working" ? "working" : undefined;
  if (n.held && n.s.connected) {
    if (own) return own;
    if (n.l?.activity && !live.has(n.l.activity)) return n.l.activity; // stopped, scheduled, done: the host's
  } else if (n.l?.activity) return n.l.activity;
  if (own) return own;
  if (n.s.loop || n.l?.next) return "scheduled";
  return n.state === "plan-finished" ? "done" : "your-turn";
}

const two = (n: number) => String(n).padStart(2, "0");

/**
 * When a loop fires next, in a few characters: "09:00" today (or within the
 * next day), "Fri" within the week, else "Dec 20"; a self-paced one waiting
 * for its turn to end is "idle", and a gate says what must pass: "idle, if
 * gh run fails" (the mockup's), here the command itself.
 */
export function whenText(n: Pick<SideNext, "at" | "idle" | "gate">, now: number): string {
  const gate = n.gate ? `, if ${n.gate}` : "";
  if (!n.at) return n.idle ? "idle" + gate : "";
  const t = Date.parse(n.at);
  if (Number.isNaN(t)) return "";
  const d = new Date(t);
  let w: string;
  if (t - now < 20 * 3600_000) w = `${two(d.getHours())}:${two(d.getMinutes())}`;
  else if (t - now < 6 * 86400_000) w = d.toLocaleDateString("en-US", { weekday: "short" });
  else w = d.toLocaleDateString("en-US", { month: "short", day: "numeric" });
  return w + gate;
}

/**
 * A loop's pace in words, for its tip: "every 5m" for an interval,
 * "self-paced", the pace itself for one that is not an interval
 * ("cron 0 2 * * *", "idle 10m"), "once" for a message scheduled once.
 */
export function paceText(every: string | undefined): string {
  if (!every) return "once";
  if (every === "self") return "self-paced";
  return /^\d/.test(every) ? `every ${every}` : every;
}

/** Local midnight before now (ms): where today starts (today's spend). */
export function todayStart(now: number): number {
  const d = new Date(now);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}

/** Whether n was active today: its last activity since midnight; one the desk holds with no log yet has just started. */
export const isToday = (n: Pick<NavSession, "at" | "held">, start: number) => (n.at === undefined ? n.held : n.at >= start);

/** A cost in the row's few characters: "$1.84" (the estimate's ≈ is in the tooltip). */
export function costShort(c: Pick<SideCost, "amount" | "currency">): string {
  const cur = c.currency || "USD";
  try {
    return new Intl.NumberFormat("en-US", { style: "currency", currency: cur, minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(c.amount);
  } catch {
    return `${c.amount.toFixed(2)} ${cur}`;
  }
}

/**
 * Today's spend, the last line's: the cost so far of every session active
 * today (any section's, but a closed one), summed per currency ("" is USD), each as
 * costShort, joined with " + ". "" when none says a cost. A session's cost
 * is its whole spend, so one started yesterday and used today counts in full
 * (docs/decisions.md "Today's spend is the cost of today's sessions").
 */
export function todaySpend(ns: Pick<NavSession, "cost" | "at" | "held" | "key">[], now: number): string {
  const start = todayStart(now);
  const sum = new Map<string, number>();
  const seen = new Set<string>();
  for (const n of ns) {
    if (!n.cost || seen.has(n.key) || !isToday(n, start)) continue;
    seen.add(n.key);
    const cur = n.cost.currency || "USD";
    sum.set(cur, (sum.get(cur) ?? 0) + n.cost.amount);
  }
  return [...sum].map(([currency, amount]) => costShort({ amount, currency })).join(" + ");
}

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
export function lastActive(logged: Record<string, Logged[]>): Map<string, number> {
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
export function navModel(st: NavState, logged: Record<string, Logged[]> = {}, favs: Favorite[] = [], loops: Record<string, HostLoop[]> = {}, now = Date.now()): NavModel {
  const at = lastActive(logged);
  const logs = loggedByKey(logged);
  const favKeys = new Set(favs.map(favKey));
  const focused = focusedOf(st.layout);
  const shownIds = new Set(wm.leaves(st.layout.root).map((l) => l.tabs[l.active]));
  const winOf = new Map<string, string>();
  for (const w of Object.values(st.wins)) if (w.kind === "session" && wm.leafOf(st.layout, w.id)) winOf.set(winSessionKey(w), w.id);

  // The side bar's fields, from what the desk holds and its host's row.
  const side = (n: Omit<NavSession, "activity" | "folder" | "short" | "titled" | "asked" | "cost" | "line" | "next" | "parent">): NavSession => {
    const folder = folderName(n.s.cwd) || n.title;
    // Its own title: the desk's (its socket's latest) when it has one, else its host's row's (titles.json, the log's).
    const own = ownTitle(n.s) || ownTitle({ title: n.l?.title, cwd: n.s.cwd, id: n.s.id });
    const titled = shortTitle(own, folder);
    const asked = own ? "" : askedOf(n.held ? n.s : undefined, n.l);
    const connected = n.held && n.s.connected;
    const parent = n.l?.parent || subParent(n.s.id) || upOf(n.l);
    return {
      ...n,
      ...(parent ? { parent } : {}),
      title: sessionName({ title: own, cwd: n.s.cwd }),
      activity: activityOf(n),
      folder,
      short: own ? titled : askedShort(asked, folder),
      titled: !!own,
      ...(!own && asked ? { asked } : {}),
      cost: (connected ? n.s.usage?.cost : undefined) ?? n.l?.cost ?? n.s.usage?.cost,
      line: n.held && n.s.items.length > 0 && saidSinceLastTool(n.s) && !live.has(activityOf(n)) ? "" : (connected ? lastToolLine(n.s) : "") || (n.l?.line ? plainTitle(oneLine(n.l.line)) : "") || (n.held ? lastToolLine(n.s) : ""),
      next: n.l?.next ?? (n.s.loop?.next ? { from: "gateway", at: n.s.loop.next, every: n.s.loop.every, prompt: n.s.loop.prompt } : undefined),
    };
  };

  const sessions: NavSession[] = Object.entries(st.sessions).map(([key, s]) => {
    const win = winOf.get(key);
    const stt = status(s);
    return side({ key, s, status: stt, state: sessionState(s), subagents: subagents(s), title: sessionName(s), snippet: sessionSnippet(s, logs.get(key)), win, current: !!win && win === focused, at: at.get(key), held: true, running: stt !== "ended", fav: favKeys.has(key), l: logs.get(key) });
  });
  sessions.sort((a, b) => Number(a.status === "ended") - Number(b.status === "ended"));
  const byKey = new Map(sessions.map((n) => [n.key, n]));
  const fromLog = (l: Logged): NavSession => {
    const key = sessionKey(l.host, l.agent, l.sessionId);
    const stt = loggedStatus(l);
    const s = standIn(l.host, l.agent, l.sessionId, l.cwd, l.title);
    return side({ key, s, status: stt, state: loggedState(l), subagents: 0, title: sessionName(l), snippet: oneLine(l.last || l.prompt || ""), current: false, at: at.get(key), held: false, running: loggedRuns(l), fav: favKeys.has(key), l });
  };

  // The sections (docs/dun-acp.md "The side bar (as built)"; docs/product.md
  // principle 12, "Pinned, active, recent"): each session once. Waiting on
  // you: a question waits on the person, whatever else it is (a pinned one
  // too: it shows only there until answered). Pinned: the person's
  // favorites, in their order, whatever their state but closed. The rest
  // are Active's and Recent's (tiered, below), newest first here: a closed
  // one (Close…, archived) among them, a favorite too, as cleared. An
  // ended one (deleted: its log is gone) is listed only as a favorite. Only
  // the person's Remove or Delete takes a row off the bar.
  const favAll: NavSession[] = favs.map((f) => {
    const k = favKey(f);
    const l = logs.get(k);
    return byKey.get(k) ?? (l ? fromLog(l) : side({ key: k, s: standIn(f.host, f.agent, f.sessionId, f.cwd ?? "", f.title), status: "idle" as const, state: "your-turn" as const, subagents: 0, title: sessionName({ title: f.title, cwd: f.cwd ?? "" }), snippet: "", current: false, held: false, running: false, fav: true }));
  });
  const favorites = favAll.filter((n) => n.state !== "archived");
  const closedFavs = favAll.filter((n) => n.state === "archived");
  const others = [...logs.values()].filter((l) => !byKey.has(sessionKey(l.host, l.agent, l.sessionId))).map(fromLog);
  const pool = [...sessions.filter((n) => n.status !== "ended"), ...others].filter((n) => !n.fav);
  const isWaiting = (n: NavSession) => n.activity === "waiting";
  const waiting = [...favorites, ...pool].filter(isWaiting);
  const pinned = favorites.filter((n) => !isWaiting(n));
  const newest = (a: NavSession, b: NavSession) => (b.at ?? Infinity) - (a.at ?? Infinity); // no log yet: just started
  // A sub-agent's row nests under its parent's (aw4 i_1ma1psp5d814fnx3xvv34e),
  // when the side bar rows its parent; one waiting on the person stays in
  // Waiting on you, and a pinned one in Pinned.
  const byDund = new Map<string, NavSession>();
  for (const n of [...pool, ...favorites]) {
    if (n.parent) continue;
    byDund.set(n.s.host + "\n" + n.s.id, n);
    if (n.l?.agentSessionId) byDund.set(n.s.host + "\n" + n.l.agentSessionId, n);
  }
  const subsOf: Record<string, NavSession[]> = {};
  const nested = new Set<string>();
  for (const n of pool) {
    const up = n.parent && !isWaiting(n) ? byDund.get(n.s.host + "\n" + n.parent) : undefined;
    if (!up) continue;
    (subsOf[up.key] ??= []).push(n);
    nested.add(n.key);
  }
  const rest = [...pool.filter((n) => !isWaiting(n) && !nested.has(n.key)), ...closedFavs].sort(newest);
  const known = new Set([...byKey.keys(), ...logs.keys(), ...favKeys]);
  const every = new Map<string, NavSession>();
  for (const n of [...others, ...favorites, ...sessions]) every.set(n.key, n);
  const scheduled: NavLoop[] = [];
  for (const [host, ls] of Object.entries(loops)) {
    ls.forEach((loop, i) => {
      const k = sessionKey(host, loop.agent, loop.sessionId);
      const n = every.get(k);
      scheduled.push({ key: `${k}#${loop.from}:${loop.id ?? i}`, host, loop, n, name: n ? navName(n) : loop.name || oneLine(loop.prompt ?? "") || loop.sessionId });
    });
  }
  const jobs: NavJob[] = [];
  for (const n of sessions) for (const job of n.s.jobs ?? []) if (job.state === "running") jobs.push({ key: `${n.key}#${job.owner}:${job.id}`, n, job });

  const windows: NavWin[] = [];
  for (const w of Object.values(st.wins)) {
    if (w.kind === "session" || w.kind === "host" || w.kind === "newhost" || !wm.leafOf(st.layout, w.id)) continue; // a host's window: its row under Hosts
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
    waiting,
    pinned,
    rest,
    every: [...waiting, ...pinned, ...rest, ...Object.values(subsOf).flat()],
    subsOf,
    all: known.size,
    spent: todaySpend([...waiting, ...pinned, ...rest.filter((n) => n.state !== "archived"), ...Object.values(subsOf).flat()], now), // a nested sub-agent's spend still counts
    scheduled,
    jobs,
    windows,
    hosts,
    busy: sessions.filter((x) => x.status === "working").length,
  };
}

/** A row cleared for the side bar's tiers: done, or closed (Close…). The ask layer adds its own (an ask done). */
export const isCleared = (n: Pick<NavSession, "state" | "activity">) => n.state === "archived" || n.activity === "done";

export interface TierOpts {
  needs?: ReadonlySet<string>; // the ask layer's: rows that need the person beyond a session waiting on it
  cleared?: ReadonlySet<string>; // the ask layer's: rows cleared beyond isCleared (an ask done)
  count?: number; // Active's count beyond what needs the person (tiers.ts activeCount)
  tiers?: Tiers; // where each row was (tiers.ts tiers); none: placed afresh
  inUse?: boolean; // the side bar is in use: nothing moves but by need or use
  sort?: Sort; // Active's: last seen (the default) or last activity (tiers.ts activeSort)
  seen?: (key: string) => number | undefined; // when the person last looked at a row (seen.ts seenAt)
  now?: number;
}

/**
 * m's Active and Recent (docs/product.md principle 12, "Pinned, active,
 * recent"; tiers.ts): Active, every row that needs the person (a session
 * waiting on the person, unpinned, is one) plus the latest count others
 * not cleared, in their held order; Recent, the rest, newest first.
 */
export function tiered(m: Pick<NavModel, "waiting" | "rest">, o: TierOpts = {}): { active: NavSession[]; recent: NavSession[] } {
  const rows = [...m.waiting.filter((n) => !n.fav), ...m.rest].map((n) => ({ n, key: n.key, needs: n.activity === "waiting" || !!o.needs?.has(n.key), cleared: isCleared(n) || !!o.cleared?.has(n.key), time: n.at ?? (n.held ? Infinity : 0) }));
  const p = (o.tiers ?? new Tiers()).place(rows, o.count ?? ACTIVE_DEFAULT, !!o.inUse, o.now, { sort: o.sort, seen: o.seen });
  return { active: p.active.map((r) => r.n), recent: p.recent.map((r) => r.n) };
}

/**
 * Whether a Recent window's search q finds row n (RecentWin.tsx, a search
 * over that section's Recent): in its title or its line (shown, the ask layer's when it
 * has one), case aside, and with folders in its folder (name or path) too;
 * grouped (folders false) the folder is its group's header, so a title that
 * is only the folder's name is not searched. An empty q finds every row.
 */
export function barMatch(n: Pick<NavSession, "title" | "folder" | "short" | "line" | "snippet" | "s">, q: string, shown = "", folders = true): boolean {
  const w = q.trim().toLowerCase();
  if (!w) return true;
  const title = folders || n.title.trim() !== n.folder ? n.title : "";
  return [title, n.short, n.line, n.snippet, shown, ...(folders ? [n.folder, n.s.cwd] : [])].some((t) => !!t && t.toLowerCase().includes(w));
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
