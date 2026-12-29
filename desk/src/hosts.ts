// Hosts in the desk. Everything that lives on a host (an agent's ACP
// connection, a session, an editor's file, a files window) names its host,
// and reaches it through the desk's gateway at /h/<host>/<route>; the
// gateway relays another host's (internal/acpgw/hosts.go). Pure, so the
// addressing and the saved desk's migration can be tested.

import type { Win } from "./store";
import { RECENT_SECTIONS, sectionName } from "./nav/tiers";

export interface AgentInfo {
  name: string; // its id on the host: /a/<name>/acp
  running: boolean;
  initialize?: any;
  // With the host's agent detection (internal/acpgw/agents.go): what it is
  // and where it came from.
  kind?: string; // dun, claude, codex, gemini
  title?: string;
  version?: string;
  path?: string;
  source?: "agents.json" | "PATH" | "managed" | string;
  label?: string; // "dun v0.19.0-27 · ~/.local/bin (source build)"
  build?: string;
  default?: boolean; // New session's on its host
  error?: string; // an agents.json agent that did not answer
  setup?: string; // what it needs first ("dun needs a model: …")
  docs?: string;
  /** A dun agent's model state (gateway internal/acpgw/dunmodel.go). Never
   * carries the key — only keySet, whether one is saved. */
  dun?: DunModelStatus;
  /** The person hid it from New session and the switcher (its host's window;
   * internal/acpgw/hostinfo.go). Still served: its sessions stay. */
  hidden?: boolean;
  /** An agent other than dun (Claude Code, Codex): "no ZDR", or "no ZDR ·
   * blessed" (blessed: it starts unasked). Its start is a pick without zero
   * data retention (internal/acpgw/externalagent.go; agents/zdr.ts). warn
   * is what the question says. */
  noZdr?: string;
  blessed?: boolean;
  warn?: string;
  /** Its sessions' dun acp processes that run an older build than the one
   * installed, being moved to it (internal/acpgw/bridges.go): how many, the
   * version one runs, and how many wait for their turn to end. */
  bridges?: { older: number; running?: string; waiting?: number };
}

/** A program found on a host that did not answer as an ACP agent. */
export interface DetectFailure {
  id: string;
  kind?: string;
  source: string;
  path?: string;
  label: string;
  error: string;
  docs?: string;
}

/** What a host with no agent may do: install dun, or set up an adapter. */
export interface AgentSetup {
  install?: string[];
  docs?: { kind: string; title: string; url: string }[];
}

/** The managed dun's install, as the host's /agents says. */
export interface InstallStatus {
  kind?: string;
  state?: "running" | "done" | "failed";
  version?: string;
  done?: number;
  total?: number;
  error?: string;
}

/**
 * The host's dund (internal/acpgw/setup.go). Not up, the host is in setup
 * mode: its gateway serves no agent, and the desk draws one row, what is
 * wrong and its one action (docs/product.md "Phase 0, step by step" step 9).
 */
export interface DundStatus {
  up: boolean;
  host: string;
  /** missing, failed, old, unreachable or stopped. */
  problem?: string;
  say?: string;
  detail?: string;
  error?: string;
  /** "setup" or "restart" when the host can fix it; absent when the person must act on the host. */
  action?: string;
  /** installing, starting or restarting while the action runs. */
  state?: string;
  install?: InstallStatus;
  key?: string;
}

/** The host is in setup mode: its gateway needs dund and has none it can use. */
export const inSetup = (h: { dund?: DundStatus } | undefined): boolean => !!h?.dund && !h.dund.up;

/** What a host's /agents adds with detection (and /hosts carries). */
export interface Detection {
  defaultAgent?: string;
  failed?: DetectFailure[];
  agentSetup?: AgentSetup;
  install?: InstallStatus;
  detected?: string;
  /** What may be updated on the host (internal/acpgw/updates.go), for the badge. */
  updates?: { available: number; release?: string };
  /** The host's dund; not up is setup mode (setup.go). Absent from a gateway that does not need dund. */
  dund?: DundStatus;
}

/** One host's dun model state, as /agents reports it for a dun agent. */
export interface DunModelStatus {
  configured: boolean;
  /** True exactly when the agent is dun's and has no model: the desk's cue
   * to offer a runnable "Set up a model" action. */
  setup: boolean;
  provider?: string;
  /** The active provider's URL (never its key). */
  url?: string;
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
export interface HostInfo extends Detection {
  name: string;
  url?: string;
  self?: boolean;
  reachable: boolean;
  error?: string;
  rfdRevision?: string;
  home?: string;
  agents: AgentInfo[];
  /** The host's dun-acp version, and whether it is a signed release's build. */
  version?: string;
  release?: boolean;
  /** The host's OS (runtime.GOOS), when its gateway says. */
  os?: string;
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
 * agent's host, which may differ once sessions move), an editor's, a
 * files window's or a host window's host; New host and Debug have none (null).
 */
export function filesHostOf(w: Win | undefined): string | null {
  if (!w || w.kind === "newhost" || w.kind === "debug" || w.kind === "devices" || w.kind === "plans" || w.kind === "overview" || w.kind === "recent") return null;
  return w.kind === "session" ? w.workspace : w.host;
}

const base = (p: string) => p.slice(p.lastIndexOf("/") + 1) || p;

/** A folder's name: its path's last element ("dun" for ~/src/dun/), "/" for the root. */
export function folderName(cwd: string): string {
  const p = cwd.replace(/\/+$/, "");
  return p.slice(p.lastIndexOf("/") + 1) || (cwd ? "/" : "");
}

/**
 * A title that names nothing: dund's stamp ("greet:034445", its folder and
 * a time), the session's id or a prefix of it, dun's tag ("[dun] …").
 */
export function stampTitle(t: string, s: { cwd: string; id?: string }): boolean {
  const f = folderName(s.cwd);
  if (/^[^:\s]*:\d{4,}$/.test(t) && t.startsWith(f + ":")) return true;
  if (s.id && t.length >= 4 && s.id.startsWith(t)) return true;
  return /^\[dun(-acp)?\]/.test(t);
}

/**
 * A session's own title: the name the person set (Rename) or dun_rename
 * set, else the agent's own; "" when it has none or only a stamp
 * (stampTitle). A title equal to its folder's name counts: the person may
 * name it so (Carl 2026-12-28). The gateway keeps a set name over an
 * agent's later title (internal/acpgw names.go noteTitle).
 */
export function ownTitle(s: { title?: string; cwd: string; id?: string }): string {
  const t = s.title?.trim() ?? "";
  return t && !stampTitle(t, s) ? t : "";
}

/**
 * A session's name, on every surface (docs/decisions.md "A session's name,
 * one order everywhere"): its own title (ownTitle: the set name, else the
 * agent's), else what it was asked (the ask layer's title, else its first
 * message's words: asked), else its folder's name (Carl 2026-12-12: "They
 * should be the same name as their dir"). Not its agent or host; never a
 * stamp.
 */
export function sessionName(s: { title?: string; cwd: string; id?: string }, asked?: string): string {
  return ownTitle(s) || asked?.trim() || folderName(s.cwd) || "session";
}

/** How the Plans window names a plan (plans/plans.ts sets it: it knows the plans; hosts.ts does not import it). */
let planTitle: (host: string, session: string) => string | undefined = () => undefined;
let askTitle: (host: string, ask: string) => string | undefined = () => undefined;
export function setPlanTitle(f: typeof planTitle, g?: typeof askTitle) {
  planTitle = f;
  if (g) askTitle = g;
}

/** The Plans window's title: "Waiting on you" (the queue), or the plan's name (its folder, then its goal's first words). */
export function plansWinTitle(view: Extract<Win, { kind: "plans" }>["view"]): string {
  if ("queue" in view) return "Waiting on you";
  if ("yours" in view) return "Your asks";
  if ("yourAsk" in view) return "Your ask";
  if ("ask" in view) return askTitle(view.host, view.ask) || "Ask";
  return planTitle(view.host, view.session) || "Plan";
}

/** How a tool window is named (tools/ToolWin.tsx sets it: it knows the calls; hosts.ts does not import the store). */
let toolTitle: (w: Extract<Win, { kind: "tool" }>) => string | undefined = () => undefined;
export function setToolTitle(f: typeof toolTitle) {
  toolTitle = f;
}

/** A tool window's title: the call's title, else "Tool call", then its session's folder. */
export function toolWinTitle(w: Extract<Win, { kind: "tool" }>): string {
  return (toolTitle(w) || "Tool call") + " · " + (folderName(w.cwd) || "session");
}

/**
 * A window's title. A session's is its name (sessionName: its title from
 * sessions, else its folder's name); another the person renamed is its
 * label; a file or a files window names its host when it is not self, the
 * desk's own.
 */
export function winTitle(w: Win | undefined, self: string, sessions?: Record<string, { title?: string }>): string {
  if (!w) return "…";
  if (w.label && w.kind !== "session") return w.label; // the person's name for it (its tab's Rename…)
  if (w.kind === "host") return w.host;
  if (w.kind === "newhost") return "New host";
  if (w.kind === "hostsec") return `Security: ${w.host}`;
  if (w.kind === "devices") return "Devices";
  if (w.kind === "plans") return plansWinTitle(w.view);
  if (w.kind === "overview") return "Overview";
  if (w.kind === "recent") return sectionName[w.section] + " · Recent";
  if (w.kind === "usage") return "Usage & Cost" + (w.host && w.host !== self ? ` @ ${w.host}` : "");
  if (w.kind === "artifact") return w.name || "Artifact";
  if (w.kind === "debug") return "Debug";
  if (w.kind === "session") return sessionName({ title: sessions?.[winSessionKey(w)]?.title, cwd: w.cwd, id: w.sessionId });
  if (w.kind === "tool") return toolWinTitle(w);
  const at = w.host && w.host !== self ? ` @ ${w.host}` : "";
  if (w.kind === "editor") return base(w.path) + at;
  if (w.kind === "terminal") return "Terminal: " + (w.title || base(w.cwd) || "/") + at;
  if (w.kind === "browser") return (w.agent ? `Browser: ${w.agent}` : "Browser") + at;
  if (w.kind === "preview") return (w.port ? `localhost:${w.port}` : base(w.path ?? "")) + at;
  return "Files: " + (base(w.path) || "/") + at;
}

/**
 * A saved desk's windows as this desk keeps them: a window saved before
 * windows named their host (a session window, or any without one) is on
 * this gateway's host, self; a session with no workspace host has its
 * files where its agent is. The stacked Hosts & agents window, gone, is
 * this gateway's host's window (a window per host).
 */
export function migrateWins(wins: Record<string, any>, self: string): Record<string, Win> {
  const out: Record<string, Win> = {};
  for (const [id, w] of Object.entries(wins ?? {})) {
    if (!w || typeof w !== "object") continue;
    let v = w;
    if (v.kind === "hosts") v = { id: v.id, kind: "host", host: self };
    // An in-process sub-agent's window (the engine's child N, before 6f) is its own session's, "<owner>.<N>": the window it opens as since 6a.
    if (v.kind === "agent") v = { id: v.id, kind: "session", host: v.host, agent: v.agent, sessionId: `${v.sessionId}.${v.child}`, cwd: v.cwd };
    // A Recent window of a section this desk does not know is Working's (nav/RecentWin.tsx).
    if (v.kind === "recent" && !RECENT_SECTIONS.includes(v.section)) v = { ...v, section: "working" };
    // The Plans window's list ("asks", "proposals") and Tasks ("tasks") went (docs/notes/desk-asks.md phase h): one kept, or one this desk cannot read, is the queue.
    if (v.kind === "plans" && typeof v.view?.queue !== "string" && (typeof v.view?.host !== "string" || (typeof v.view?.session !== "string" && typeof v.view?.ask !== "string" && typeof v.view?.yourAsk !== "string")) && typeof v.view?.yours !== "string") v = { ...v, view: { queue: "" } };
    if (v.kind !== "newhost" && v.kind !== "debug" && v.kind !== "devices" && v.kind !== "plans" && (typeof v.host !== "string" || !v.host)) v = { ...v, host: self };
    if (v.kind === "session" && (typeof v.workspace !== "string" || !v.workspace)) v = { ...v, workspace: v.host };
    out[id] = v as Win;
  }
  return out;
}

/** The working directory a new session with agent on host starts in, last time. */
export function cwdKey(host: string, agent: string): string {
  return `dun-acp.cwd.${host}/${agent}`;
}

/** path with home written as ~, as a shell prompt shows it. */
export function tilde(path: string, home?: string): string {
  const h = (home ?? "").replace(/\/+$/, "");
  if (!h) return path;
  return path === h ? "~" : path.startsWith(h + "/") ? "~" + path.slice(h.length) : path;
}

// ---- a host's agents (docs/dun-acp.md "Agents on a host (as built)")

/** A host's agents that may start a session, the default first; those the person hid left out. */
export function agentsOf(h: HostInfo | undefined): AgentInfo[] {
  return everyAgentOf(h).filter((a) => !a.hidden);
}

/** A host's agents that answer, hidden ones too (its window lists them), the default first. */
export function everyAgentOf(h: HostInfo | undefined): AgentInfo[] {
  const ok = (h?.agents ?? []).filter((a) => !a.error);
  return [...ok].sort((a, b) => Number(!!b.default || b.name === h?.defaultAgent) - Number(!!a.default || a.name === h?.defaultAgent));
}

/** The agent New session on h starts with: its default, else its first. */
export function defaultAgentOf(h: HostInfo | undefined): AgentInfo | undefined {
  return agentsOf(h)[0];
}

/** How the desk names an agent: its label, else its name. */
export function agentLabel(a: AgentInfo | undefined, fallback = ""): string {
  return a?.label || a?.name || fallback;
}

/** An agent's short name, no version or install ("dun", "Claude Code"): its title, else its id. */
export function agentTitle(a: AgentInfo | undefined, fallback = ""): string {
  return a?.title || a?.name || fallback;
}

/**
 * A label in two: what it is ("dun v0.19.0-27") and where it is ("~/.local/bin
 * (source build)", "managed").
 */
export function splitLabel(a: AgentInfo): [string, string] {
  const l = agentLabel(a);
  const i = l.indexOf(" · ");
  return i < 0 ? [shortBuild(l), ""] : [shortBuild(l.slice(0, i)), l.slice(i + 3)];
}

/**
 * An unstable build's version, said as the dun-acp line says its own
 * (version.ts releaseLabel): "dun v0.24.3-dev.394.ga723f97" (or the old
 * -beta.394) is "dun unstable v0.24.3-dev.394 · a723f97", and one after an
 * rc, "dun v0.26.0-rc.2.dev.394.ga723f97", is "dun unstable
 * v0.26.0-rc.2.dev.394 · a723f97": the build is always readable (Carl
 * 2026-12-18: "why can't we see the version of dun here?").
 */
export function shortBuild(what: string): string {
  return what.replace(
    /(\S+ )?\b(v\d+\.\d+\.\d+(?:-rc\.\d+\.dev|-dev|-beta)\.\d+)(?:\.g([0-9a-f]{4,40}))?\b/,
    (_m, name: string | undefined, v: string, sha: string | undefined) => `${name ?? ""}unstable ${v}${sha ? ` · ${sha}` : ""}`,
  );
}

/** The agent called name on h, if h offers it. */
export function agentOn(h: HostInfo | undefined, name: string): AgentInfo | undefined {
  return h?.agents.find((a) => a.name === name);
}

/** "12.4 of 40.0 MB" for an install's download. */
export function progressText(i: InstallStatus | undefined): string {
  if (!i?.total) return "";
  const mb = (n: number) => (n / (1 << 20)).toFixed(1);
  return `${mb(i.done ?? 0)} of ${mb(i.total)} MB`;
}

/** Hosts whose name starts with or contains q, for the switcher's @host. */
export function matchHost(q: string, host: string): boolean {
  return host.toLowerCase().includes(q.toLowerCase());
}
