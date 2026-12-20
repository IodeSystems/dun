// The Background section's data (docs/desk-sections.md "Background";
// docs/dun-acp.md "The Background section"): what runs on every host the
// desk reaches, as each host's gateway lists it (GET /h/<host>/background,
// internal/acpgw/background.go): dund's engines and the sub-agents it
// hosts, the background jobs and long tool calls of the sessions the
// gateway holds, the gateway's task owners. Read again every POLL_MS while
// the page shows, and soon after the desk's sessions change (a job or a
// call starting or ending is a session update); the running times are the
// desk's own clock. A host whose gateway has no /background (older) adds
// the jobs of the sessions this desk holds, as the side bar listed them
// before.

import { useEffect, useSyncExternalStore } from "react";
import { hostPath, sessionKey } from "../hosts";
import { gwFetch } from "../net";
import type { Session } from "../session";

export type BgKind = "engine" | "agent" | "job" | "call" | "task" | "review";

export interface BgItem {
  host: string;
  kind: BgKind;
  /** Stable across reads: the pin's key, with host (pinned.ts). */
  key: string;
  agent: string;
  sessionId: string; // its owner session, as the desk opens it
  cwd?: string;
  title: string; // what runs
  owner?: string; // the owner session's name
  parent?: string;
  step?: string;
  state?: string; // an engine's: busy, asking, idle
  started?: string;
  dund?: boolean; // dund's session, one its host's gateway does not hold
  job?: { id: number; owner: string };
  call?: { id: string; name?: string; kind?: string; args?: string };
}

const KINDS: BgKind[] = ["engine", "agent", "job", "call", "task", "review"];
const POLL_MS = 10_000;
const KICK_MS = 1_500;

let byHost: Record<string, BgItem[] | null> = {}; // null: the host's gateway has no /background
const subs = new Set<() => void>();
const emit = () => subs.forEach((f) => f());

/** One /background row as the desk keeps it; null when it is not one. */
export function toItem(host: string, x: any): BgItem | null {
  if (!x || typeof x !== "object" || !KINDS.includes(x.kind) || typeof x.key !== "string" || typeof x.agent !== "string" || typeof x.sessionId !== "string") return null;
  const str = (v: unknown) => (typeof v === "string" && v ? v : undefined);
  const it: BgItem = { host, kind: x.kind, key: x.key, agent: x.agent, sessionId: x.sessionId, title: typeof x.title === "string" ? x.title : "" };
  for (const k of ["cwd", "owner", "parent", "step", "state", "started"] as const) {
    const v = str(x[k]);
    if (v) it[k] = v;
  }
  if (x.dund === true) it.dund = true;
  if (x.job && typeof x.job.id === "number") it.job = { id: x.job.id, owner: str(x.job.owner) ?? "main" };
  if (x.call && typeof x.call.id === "string") it.call = { id: x.call.id, name: str(x.call.name), kind: str(x.call.kind), args: str(x.call.args) };
  return it;
}

/** Reads host's list. */
export async function refreshBackground(host: string): Promise<void> {
  try {
    const r = await gwFetch(hostPath(host, "background"), { credentials: "same-origin" });
    if (r.status === 404) {
      if (byHost[host] !== null) {
        byHost = { ...byHost, [host]: null };
        emit();
      }
      return;
    }
    if (!r.ok) return;
    const j = await r.json();
    const items = (Array.isArray(j?.items) ? j.items : []).map((x: unknown) => toItem(host, x)).filter((x: BgItem | null): x is BgItem => !!x);
    if (JSON.stringify(items) === JSON.stringify(byHost[host])) return;
    byHost = { ...byHost, [host]: items };
    emit();
  } catch {
    /* unreachable: as it was */
  }
}

/** The jobs of the desk's held sessions on a host whose gateway lists none (an older one). */
export function heldJobs(host: string, sessions: Record<string, Session>): BgItem[] {
  const out: BgItem[] = [];
  for (const s of Object.values(sessions)) {
    if (s.host !== host) continue;
    for (const j of s.jobs ?? []) {
      if (j.state !== "running") continue;
      out.push({ host, kind: "job", key: `job:${s.agent}:${s.id}:${j.owner}:${j.id}`, agent: s.agent, sessionId: s.id, cwd: s.cwd, title: j.cmd, owner: s.title || s.cwd.split("/").filter(Boolean).pop(), step: j.step, started: j.started, job: { id: j.id, owner: j.owner } });
    }
  }
  return out;
}

/** Every host's items, the oldest first. */
export function allItems(hosts: string[], sessions: Record<string, Session>, by = byHost): BgItem[] {
  const out: BgItem[] = [];
  for (const h of hosts) {
    const l = by[h];
    if (l === null) out.push(...heldJobs(h, sessions));
    else if (l) out.push(...l);
  }
  const t = (x: BgItem) => startMs(x, Date.now());
  return out.sort((a, b) => t(a) - t(b));
}

/** A pin's key for item: its host and its key (pinned.ts, section "background"). */
export const pinKey = (it: Pick<BgItem, "host" | "key">) => it.host + "|" + it.key;

/** The session key of the item's owner session. */
export const ownerKey = (it: BgItem) => sessionKey(it.host, it.agent, it.sessionId);

// When the desk first saw each item (ms, by pinKey): a running item whose
// gateway lists no start (a just-started engine with no activity yet, a
// task's empty Created) counts from here, so a running row always shows a
// time (the intermittency: the time was there only once the gateway had one).
let firstSeen: Record<string, number> = {};

/** The start elapsed counts from: the item's own when it has one, else the
 *  moment the desk first saw it — recorded on the first call without one. */
export function startMs(it: BgItem, now: number): number {
  const a = it.started ? Date.parse(it.started) : NaN;
  if (Number.isFinite(a)) return a;
  const k = pinKey(it);
  let s = firstSeen[k];
  if (s === undefined) {
    s = now;
    firstSeen[k] = s;
  }
  return s;
}

/** How long it has run at now, "4m": the item's start, or the desk's first
 *  sight of it when the gateway lists none. */
export function runningFor(it: BgItem, now: number): string {
  const s = Math.max(0, Math.round((now - startMs(it, now)) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h}h ${m % 60}m`;
  return `${Math.floor(h / 24)}d`;
}

/** The groups the section shows, in order (by kind: the kind says how it ends and how long is long). */
export const GROUPS: { id: string; name: string; kinds: BgKind[] }[] = [
  { id: "agents", name: "Agents", kinds: ["engine", "agent", "task", "review"] },
  { id: "jobs", name: "Commands", kinds: ["job"] },
  { id: "calls", name: "Tool calls", kinds: ["call"] },
];

let lastKick = 0;
let kickTimer: ReturnType<typeof setTimeout> | null = null;
let againTimer: ReturnType<typeof setTimeout> | null = null;
/** How long after a kick's read it reads once more. */
export const AGAIN_MS = 3_000;
/** Reads every host again soon (at most once a KICK_MS): something changed.
 *  And once more AGAIN_MS later: a sub-agent's row ends just after its
 *  parent's turn does (its report wakes the parent), and the walks saw
 *  it busy for a whole POLL_MS after the parent said it had finished. */
export function kickBackground(hosts: string[]) {
  if (kickTimer) return;
  const wait = Math.max(0, lastKick + KICK_MS - Date.now());
  kickTimer = setTimeout(() => {
    kickTimer = null;
    lastKick = Date.now();
    for (const h of hosts) void refreshBackground(h);
    if (againTimer) clearTimeout(againTimer);
    againTimer = setTimeout(() => {
      againTimer = null;
      for (const h of hosts) void refreshBackground(h);
    }, AGAIN_MS);
  }, wait);
}

/**
 * Every reachable host's items, read at once and every POLL_MS while the
 * page shows, and again (kicked) when sig changes: a signature of the
 * desk's sessions' running state.
 */
export function useBackground(hosts: string[], sessions: Record<string, Session>, sig: string): BgItem[] {
  const by = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => byHost,
  );
  const names = hosts.join("\n");
  useEffect(() => {
    const all = () => {
      for (const h of names.split("\n")) if (h) void refreshBackground(h);
    };
    all();
    const t = setInterval(() => document.visibilityState === "visible" && all(), POLL_MS);
    return () => clearInterval(t);
  }, [names]);
  useEffect(() => {
    if (sig) kickBackground(names.split("\n").filter(Boolean));
  }, [sig, names]);
  return allItems(hosts, sessions, by);
}

const none: BgItem[] = [];

/** Host's items as its gateway last gave them (none yet, or none to give: an empty list); the same list until a read changes it. */
export const hostItems = (host: string): BgItem[] => byHost[host] ?? none;

/** Calls f each time a host's items change; its end. */
export function subscribeBackground(f: () => void): () => void {
  subs.add(f);
  return () => void subs.delete(f);
}

/** For tests: host's items as its gateway gave them (null: it has no /background). */
export function setBackgroundForTest(host: string, items: BgItem[] | null) {
  byHost = { ...byHost, [host]: items };
  emit();
}

export function resetBackgroundForTest() {
  if (kickTimer) clearTimeout(kickTimer);
  if (againTimer) clearTimeout(againTimer);
  kickTimer = againTimer = null;
  lastKick = 0;
  byHost = {};
  firstSeen = {};
  emit();
}
