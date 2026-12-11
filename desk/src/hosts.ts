// Hosts in the desk. Everything that lives on a host (an agent's ACP
// connection, a session, an editor's file, a files window) names its host,
// and reaches it through the desk's gateway at /h/<host>/<route>; the
// gateway relays another host's (internal/acpgw/hosts.go). Pure, so the
// addressing and the saved desk's migration can be tested.

import type { Win } from "./store";

export interface AgentInfo {
  name: string;
  running: boolean;
  initialize?: any;
  /** A dun agent's model state (gateway internal/acpgw/dunmodel.go). Never
   * carries the key — only keySet, whether one is saved. */
  dun?: DunModelStatus;
}

/** One host's dun model state, as /agents reports it for a dun agent. */
export interface DunModelStatus {
  configured: boolean;
  /** True exactly when the agent is dun's and has no model: the desk's cue
   * to offer a runnable "Set up a model" action. */
  setup: boolean;
  provider?: string;
  model?: string;
  keySet?: boolean;
}

/**
 * The "Set up a model" action for an agent, if the desk offers one: only a
 * dun agent on a host with no model saved. Null for a configured dun agent
 * and for every other agent — the desk never offers it where `dun --setup`
 * on the host would be the only way, or no way at all, needed. The desk
 * trusts the gateway's setup flag but re-checks it against configured, so a
 * contradictory row never offers the action.
 */
export function modelSetupAction(a: AgentInfo): DunModelStatus | null {
  return a.dun && a.dun.setup && !a.dun.configured ? a.dun : null;
}

/** One row of the gateway's /hosts: this host first, then the others. */
export interface HostInfo {
  name: string;
  url?: string;
  self?: boolean;
  reachable: boolean;
  error?: string;
  rfdRevision?: string;
  home?: string;
  agents: AgentInfo[];
}

/** The desk gateway's path to route on host: /h/<host>/<route>. */
export function hostPath(host: string, route: string): string {
  return `/h/${encodeURIComponent(host)}/${route.replace(/^\/+/, "")}`;
}

/** A WebSocket URL for a path on the desk's gateway. */
export function wsURL(path: string, base = location.href): string {
  const u = new URL(path, base);
  u.protocol = u.protocol === "https:" ? "wss:" : "ws:";
  return u.toString();
}

// Keys: names are letters, digits, '.', '_' and '-' (the gateway refuses
// others), so "/" and ":" cannot appear in them.

/** An ACP connection's key: one per agent per host. */
export const connKey = (host: string, agent: string) => `${host}/${agent}`;

/** A session's key: its id is its agent's, so two hosts (or agents) may share one. */
export const sessionKey = (host: string, agent: string, sessionId: string) => `${host}/${agent}/${sessionId}`;

/** An open file's key. */
export const fileKey = (host: string, path: string) => `${host}:${path}`;

/** The session a session window shows. */
export function winSessionKey(w: Extract<Win, { kind: "session" }>): string {
  return sessionKey(w.host, w.agent, w.sessionId);
}

/**
 * The host a window's files are on: a session's workspace (not its
 * agent's host, which may differ once sessions move), an editor's or a
 * files window's host; the hosts window has none (null).
 */
export function filesHostOf(w: Win | undefined): string | null {
  if (!w || w.kind === "hosts") return null;
  return w.kind === "session" ? w.workspace : w.host;
}

const base = (p: string) => p.slice(p.lastIndexOf("/") + 1) || p;

/**
 * A window's title. A session always names its host ("agent @ host"); a
 * file or a files window names it when it is not self, the desk's own.
 */
export function winTitle(w: Win | undefined, self: string): string {
  if (!w) return "…";
  if (w.kind === "hosts") return "Hosts & agents";
  if (w.kind === "session") return `${w.agent} @ ${w.host}`;
  const at = w.host && w.host !== self ? ` @ ${w.host}` : "";
  if (w.kind === "editor") return base(w.path) + at;
  if (w.kind === "terminal") return "Terminal: " + (base(w.cwd) || "/") + at;
  if (w.kind === "browser") return (w.agent ? `Browser: ${w.agent}` : "Browser") + at;
  return "Files: " + (base(w.path) || "/") + at;
}

/**
 * A saved desk's windows as this desk keeps them: a window saved before
 * windows named their host (a session window, or any without one) is on
 * this gateway's host, self; a session with no workspace host has its
 * files where its agent is.
 */
export function migrateWins(wins: Record<string, any>, self: string): Record<string, Win> {
  const out: Record<string, Win> = {};
  for (const [id, w] of Object.entries(wins ?? {})) {
    if (!w || typeof w !== "object") continue;
    let v = w;
    if (v.kind !== "hosts" && (typeof v.host !== "string" || !v.host)) v = { ...v, host: self };
    if (v.kind === "session" && (typeof v.workspace !== "string" || !v.workspace)) v = { ...v, workspace: v.host };
    out[id] = v as Win;
  }
  return out;
}

/** The working directory a new session with agent on host starts in, last time. */
export function cwdKey(host: string, agent: string): string {
  return `dun-acp.cwd.${host}/${agent}`;
}

/** Hosts whose name starts with or contains q, for the switcher's @host. */
export function matchHost(q: string, host: string): boolean {
  return host.toLowerCase().includes(q.toLowerCase());
}
