// A host's window, as data (docs/dun-acp.md "A window per host"; Carl's
// mockup, docs/mockups/hosts.html): what the gateway's /host says of the
// host (internal/acpgw/hostinfo.go), and the window's sections built from
// the side bar's model (nav/model.ts), so they are tested without a page.

import { gwFetch } from "../net";
import { gql, orOld, routeError, routeShape } from "../gql/client";
import { readFailed, readWorked } from "../readfail";
import { HideAgentDocument, ModelCheckDocument, UpgradeHostDocument } from "../gql/graphql";
import { everyAgentOf, hostPath, shortBuild, splitLabel, type AgentInfo, type HostInfo } from "../hosts";
import { unstableOf } from "../version";
import { costShort, todaySpend, todayStart, type NavJob, type NavModel, type NavSession } from "../nav/model";
import type { Activity } from "../recent";
import type { HostProvider } from "./shares";
import { toIsolation, type Isolation } from "./hostsec";

/** One of the host's MCP servers (the global scope's), as /host says. */
export interface HostMCP {
  id: string;
  transport: "stdio" | "http" | "podman" | "dun" | "host" | string;
  /** A host-provided server's host: it runs there, shared with this one. */
  from?: string;
  via: "inline" | "mcpx" | string;
  on: boolean;
  /** mcpx's state; "" not known here (an inline one runs in each session). */
  state: "running" | "stopped" | "starting" | "failed" | "missing" | "off" | "";
  auth?: string;
  error?: string;
  tools?: number;
  description?: string;
}

/** A pending Upgrade: waiting for the turns in flight, started, or failed. */
export interface HostUpgrade {
  state: "waiting" | "started" | "failed" | string;
  since: string;
  error?: string;
}

/** GET /h/<host>/host. */
export interface HostFacts {
  host: string;
  started?: string;
  hidden: string[];
  mcp: HostMCP[];
  mcpError?: string;
  turns: number;
  upgrade?: HostUpgrade;
  /** dun's providers on the host (no URL, no key); undefined from a dun-acp before them. */
  providers?: HostProvider[];
  /** Which user its dun-acp runs as (tiles/hostsec.ts); undefined from a dun-acp before it. */
  isolation?: Isolation;
}

export function toFacts(j: any): HostFacts {
  return {
    host: typeof j?.host === "string" ? j.host : "",
    started: typeof j?.started === "string" ? j.started : undefined,
    hidden: Array.isArray(j?.hidden) ? j.hidden.filter((x: unknown) => typeof x === "string") : [],
    mcp: Array.isArray(j?.mcp) ? j.mcp.filter((m: any) => m && typeof m.id === "string") : [],
    mcpError: typeof j?.mcpError === "string" && j.mcpError ? j.mcpError : undefined,
    turns: Number(j?.turns) || 0,
    upgrade: j?.upgrade && typeof j.upgrade.state === "string" ? j.upgrade : undefined,
    providers: Array.isArray(j?.providers) ? j.providers.filter((p: any) => p && typeof p.name === "string") : undefined,
    isolation: toIsolation(j?.isolation),
  };
}

async function hostCall(host: string, route: string, body?: unknown, optional = body === undefined): Promise<any> {
  const init: RequestInit = body === undefined ? { credentials: "same-origin" } : { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  const r = await gwFetch(hostPath(host, route), init);
  if (r.status === 404 && optional) return null; // a dun-acp from before /host
  if (!r.ok) throw await routeError(r, `${route}: ${r.status}`);
  return r.json();
}

/** The host's facts; null from a dun-acp older than /host. A failure is the host window's line (readfail.ts). */
export async function hostFacts(host: string): Promise<HostFacts | null> {
  let j: any;
  try {
    j = await hostCall(host, "host");
  } catch (e) {
    readFailed(host, "details", e);
    throw e;
  }
  readWorked(host, "details");
  return j ? toFacts(j) : null;
}

/** Hides agent id on host from New session and the switcher (or shows it again). */
export async function hideAgent(host: string, id: string, hidden: boolean): Promise<HostFacts> {
  return toFacts(
    await orOld(
      host,
      () => gql(host, HideAgentDocument, { body: { id, hidden } }).then((d) => routeShape(d.dun.v1.hideAgent, HOST_LONGS)),
      () => hostCall(host, "host/hide", { id, hidden }),
    ),
  );
}

/** The Longs in GET /host's answer, as numbers (gql/client.ts routeShape). */
const HOST_LONGS = ["folders", "tools", "turns"] as const;

/** Upgrade <host>: dun-acp's update once no turn is in flight there. */
export async function upgradeHost(host: string): Promise<HostFacts> {
  return toFacts(
    await orOld(
      host,
      () => gql(host, UpgradeHostDocument, {}).then((d) => routeShape(d.dun.v1.upgradeHost, HOST_LONGS)),
      () => hostCall(host, "host/upgrade", {}),
    ),
  );
}

/** What a provider said to a key (POST /host/model-check): refused, the models it lists, or why it did not answer. */
export interface ModelCheck {
  ok: boolean;
  refused?: boolean;
  models?: string[];
  error?: string;
}

/** null: the host's dun-acp cannot check (older than /host): the setup saves unchecked. */
export async function checkModel(host: string, url: string, key: string): Promise<ModelCheck | null> {
  return orOld(
    host,
    // Alone: the provider may take up to 10 s.
    () => gql(host, ModelCheckDocument, { url, key }, { alone: true }).then((d) => routeShape<ModelCheck>(d.dun.v1.modelCheck, [])),
    async () => (await hostCall(host, "host/model-check", { url, key }, true)) as ModelCheck | null,
  );
}

/** A model server listening on the host's loopback (GET /host/local-models). */
export interface LocalModel {
  name: string;
  url: string;
  models: string[];
}

export async function localModels(host: string): Promise<LocalModel[]> {
  const j = await hostCall(host, "host/local-models");
  return Array.isArray(j?.servers) ? j.servers : [];
}

// ---- words

/** A host's dun-acp said short: "dun-acp v0.24.2", "dun-acp unstable v0.24.2-dev.393 · 8704fd2", "dun-acp v0.24.0-3-gabc dev". */
export function hostBuild(version: string | undefined, release: boolean | undefined): string {
  if (!version) return "";
  if (release) return `dun-acp ${version}`;
  const b = unstableOf(version);
  if (b) return `dun-acp ${shortBuild(version)}`;
  return `dun-acp ${version} dev`;
}

/** "up 3 d", "up 5 h", "up 12 min": how long the host's gateway has run. */
export function uptimeText(started: string | undefined, now: number): string {
  const t = started ? Date.parse(started) : NaN;
  if (!Number.isFinite(t)) return "";
  const s = Math.max(0, (now - t) / 1000);
  if (s < 3600) return `up ${Math.max(1, Math.floor(s / 60))} min`;
  if (s < 86400) return `up ${Math.floor(s / 3600)} h`;
  return `up ${Math.floor(s / 86400)} d`;
}

/** A short age: "12m", "3h", "2d". */
export function shortAge(at: number | undefined, now: number): string {
  if (at === undefined || !Number.isFinite(at)) return "";
  const s = Math.max(0, (now - at) / 1000);
  if (s < 3600) return `${Math.max(1, Math.floor(s / 60))}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

const ACT_WORDS: Record<Activity, string> = {
  waiting: "waiting on you",
  working: "working",
  "plan-working": "plan",
  scheduled: "scheduled",
  done: "done",
  "your-turn": "your turn",
  stopped: "stopped",
};

/** A plan's progress, "3/5", when the session holds one. */
function planProgress(n: NavSession): string {
  const p = n.s.plan ?? [];
  if (!p.length) return "";
  return `${p.filter((e) => e.status === "completed").length}/${p.length}`;
}

/**
 * A session row's right side: a running one says where it stands
 * ("waiting on you · $1.84", "working · 12m · $0.31", "plan 3/5 · $0.18");
 * one of the rest says it when it was today ("done · 3h · $0.44"), else
 * only its age and cost ("2d · $0.12").
 */
export function sessionMeta(n: NavSession, now: number): string {
  const live = isRunning(n);
  const today = n.at === undefined ? n.held : n.at >= todayStart(now);
  let word = live || today ? ACT_WORDS[n.activity] : "";
  if (n.activity === "plan-working") word = ["plan", planProgress(n)].filter(Boolean).join(" ");
  const age = n.activity === "waiting" ? "" : shortAge(n.at, now);
  return [word, age, n.cost ? costShort(n.cost) : ""].filter(Boolean).join(" · ");
}


const RUNNING = new Set<Activity>(["waiting", "working", "plan-working"]);
export const isRunning = (n: NavSession) => RUNNING.has(n.activity);

/** One of the host's agents, as the dun versions section lists it. */
export interface AgentRow {
  a: AgentInfo;
  what: string; // "dun v0.24.3 unstable"
  where: string; // "managed", "~/.local/bin (source build)"
  default: boolean; // the star: New session starts with it
  hidden: boolean; // the switch is off: New session and the switcher leave it out
  sessions: number; // the host's sessions with it
  needsModel: boolean; // dun with no model: the model step
}

/**
 * Two versions as told apart: each from where they differ, from the start
 * of the segment before ("…dev.487", "…dev.519"); whole when they differ early.
 */
export function versionPair(a: string, b: string): [string, string] {
  let n = 0;
  while (n < a.length && n < b.length && a[n] === b[n]) n++;
  const sep = (s: string, before: number) => Math.max(s.lastIndexOf(".", before), s.lastIndexOf("-", before));
  const last = sep(a, n - 1);
  const cut = last > 0 ? sep(a, last - 1) : -1;
  if (cut < 0) return [a, b];
  return ["…" + a.slice(cut + 1), "…" + b.slice(cut + 1)];
}

/** An agent's line when its sessions run an older dun than the one installed: "running dun …dev.487; dun …dev.519 is installed" ("" none). */
export function bridgeLine(a: AgentInfo): string {
  const b = a.bridges;
  if (!b || b.older <= 0 || !b.running || !a.version) return "";
  const [run, inst] = versionPair(b.running, a.version);
  return `running dun ${run}; dun ${inst} is installed`;
}

/** The window's sections for host h. */
export interface HostSections {
  running: NavSession[]; // working or waiting: waiting first, then newest
  jobs: NavJob[]; // background jobs of the host's sessions
  rest: NavSession[]; // the others, newest first
  agents: AgentRow[];
  /** Every agent is dun: the section is "dun versions", else "Agents". */
  allDun: boolean;
  spend: string; // today's, on this host ("" none known)
}

export function hostSections(h: HostInfo, m: Pick<NavModel, "every" | "jobs" | "sessions">, now: number): HostSections {
  const seen = new Set<string>();
  const mine: NavSession[] = [];
  for (const n of [...m.every, ...m.sessions]) {
    if (n.s.host !== h.name || seen.has(n.key) || n.state === "archived" || n.status === "ended") continue;
    seen.add(n.key);
    mine.push(n);
  }
  const newest = (a: NavSession, b: NavSession) => (b.at ?? Infinity) - (a.at ?? Infinity);
  const running = mine.filter(isRunning).sort((a, b) => Number(b.activity === "waiting") - Number(a.activity === "waiting") || newest(a, b));
  const rest = mine.filter((n) => !isRunning(n)).sort(newest);
  const count = new Map<string, number>();
  for (const n of mine) count.set(n.s.agent, (count.get(n.s.agent) ?? 0) + 1);
  const agents = everyAgentOf(h).map((a): AgentRow => {
    const [what, where] = splitLabel(a);
    return { a, what, where, default: !!a.default || a.name === h.defaultAgent, hidden: !!a.hidden, sessions: count.get(a.name) ?? 0, needsModel: !!(a.dun?.setup && !a.dun.configured) };
  });
  return {
    running,
    jobs: m.jobs.filter((j) => j.n.s.host === h.name),
    rest,
    agents,
    allDun: agents.every((r) => r.a.kind === "dun" || !r.a.kind),
    spend: todaySpend(mine, now),
  };
}

/** An MCP server's state in a word or two, and whether it is a problem (amber) with its fix. */
export function mcpWords(m: HostMCP): { word: string; problem: boolean; fix?: string } {
  if (!m.on || m.state === "off") return { word: "off", problem: false };
  if (m.auth === "needs_login") return { word: "token expired", problem: true, fix: "sign in again" };
  switch (m.state) {
    case "running":
      return { word: "on", problem: false };
    case "stopped":
      return { word: "on", problem: false }; // starts on its first call
    case "starting":
      return { word: "starting", problem: false };
    case "missing":
      return { word: "not installed", problem: true, fix: m.transport === "podman" ? "install podman" : "install its command" };
    case "failed":
      return { word: "did not start", problem: true, fix: "check its settings" };
  }
  return { word: m.transport === "dun" ? "dun's" : m.transport === "host" ? "on" : "in each session", problem: false };
}

/** The MCP row's second words: "stdio · every dun here", "http · inline". */
export function mcpWhere(m: HostMCP): string {
  const t = m.transport === "dun" ? "dun's own" : m.transport === "host" ? `from ${m.from ?? "another host"}` : m.transport;
  return [t, m.via === "inline" ? "in the model's list" : ""].filter(Boolean).join(" · ");
}

/** How the desk reaches a host, in a few words: "this gateway", "by the relay", "direct", "through desktop". */
export function reachWords(h: HostInfo, self: string, path?: string): string {
  if (h.self || h.name === self) return "this gateway";
  if (path === "relay") return "by the relay";
  if (path === "direct") return "direct, this machine";
  if (path === "rtc") return "peer to peer";
  return `through ${self}`;
}

/** The host's address as the header says it: its URL's host, else this page's for this gateway. */
export function addressOf(h: HostInfo, self: string, here = typeof location !== "undefined" ? location.hostname : ""): string {
  if (h.url) {
    try {
      return new URL(h.url).hostname;
    } catch {
      return "";
    }
  }
  return h.self || h.name === self ? here : "";
}

/**
 * The upgrade line's words for running work: none working, it upgrades now;
 * else they finish their turns first (POST /host/upgrade waits for them).
 */
export function upgradeWorkLine(turns: number, latest: string): string {
  const to = latest ? ` to ${latest}` : "";
  if (turns <= 0) return `Upgrades dun-acp${to} and restarts it; nothing is working, so nothing waits.`;
  const n = turns === 1 ? "1 session is working: it finishes its turn" : `${turns} sessions are working: each finishes its turn`;
  return `Upgrades dun-acp${to}. ${n} first, then dun-acp restarts into it (the sessions come back from their logs).`;
}

// ---- the last known state, for an offline host

interface Snapshot {
  at: number;
  h: HostInfo;
  facts: HostFacts | null;
}

const last = new Map<string, Snapshot>();

/** Keeps host's state while it is up, for when it is not. */
export function remember(h: HostInfo, facts: HostFacts | null, at = Date.now()) {
  if (h.reachable) last.set(h.name, { at, h, facts: facts ?? last.get(h.name)?.facts ?? null });
}

/** The last state seen of a host, and when; undefined never seen up here. */
export function lastKnown(name: string): Snapshot | undefined {
  return last.get(name);
}

/** For tests. */
export function forgetKnown() {
  last.clear();
}
