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

export interface Logged {
  host: string;
  agent: string;
  sessionId: string;
  cwd: string;
  title?: string;
  prompt?: string;
  updated: string; // RFC 3339
  size: number;
  live: boolean;
}

// ---- the hosts' logged sessions, kept for the page

let logged: Record<string, Logged[]> = {}; // by host
let fetched: Record<string, number> = {};
const subs = new Set<() => void>();
const FRESH_MS = 20_000;

function emit() {
  for (const f of subs) f();
}

/** Asks host's gateway for its logged sessions (again, once they are a while old). */
export async function refreshLogged(host: string, force = false): Promise<void> {
  if (!force && Date.now() - (fetched[host] ?? 0) < FRESH_MS) return;
  fetched = { ...fetched, [host]: Date.now() };
  try {
    const r = await gwFetch(hostPath(host, "sessions"), { credentials: "same-origin" });
    if (!r.ok) return; // an older gateway has no /sessions
    const j = await r.json();
    logged = { ...logged, [host]: (j.sessions ?? []).map((s: Omit<Logged, "host">) => ({ ...s, host })) };
    emit();
  } catch {
    /* unreachable: nothing to offer */
  }
}

/** The logged sessions of the reachable hosts, fetched as needed. */
export function useLogged(st: Pick<State, "hosts">): Record<string, Logged[]> {
  const v = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => logged,
  );
  const names = st.hosts.filter((h) => h.reachable).map((h) => h.name).join("\n");
  useEffect(() => {
    for (const h of names.split("\n")) if (h) void refreshLogged(h);
  }, [names]);
  return v;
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
