// What may be updated on a host (internal/acpgw/updates.go; docs/relay.md
// "Updating"): dun-acp itself and every dun found on it, each by the way it
// was installed. The words the desk says for them are here, pure, so they
// can be tested; the window is tiles/Updates.tsx.

import { gwFetch } from "./net";
import { gql, orOld, routeError, routeShape } from "./gql/client";
import { CheckUpdatesDocument, RollbackSelfDocument, RunUpdateDocument, SetUpdateAutoDocument, SetUpdateChannelDocument, UpdateSelfDocument, UpdatesDocument, type TypedDocumentString } from "./gql/graphql";
import { hostPath } from "./hosts";
import { unstableOf, releaseLabel } from "./version";

export interface UpdateRun {
  at?: string;
  state: "running" | "done" | "current" | "failed" | string;
  from?: string;
  to?: string;
  error?: string;
  note?: string;
  auto?: boolean;
  done?: number;
  total?: number;
  /** where a release install kept the build it replaced (<path>.prev) */
  prev?: string;
  /** the channel it looked at: "current" is that channel's newest */
  channel?: string;
}

export interface SelfStatus {
  current: string;
  latest?: string;
  state: string; // current, available, newer, unknown
  release: boolean;
  /** The channel dun-acp update follows: release, beta or unstable (docs/relay.md "Channels"). */
  channel?: string;
  /** POST /updates/channel {"id": "self"} switches it */
  canChannel?: boolean;
  auto: boolean;
  every?: string;
  lastCheck?: string;
  lastError?: string;
  lastLog?: string;
  lastLogAt?: string;
  canRun?: boolean;
  command?: string;
  note?: string;
  /** The last check of the build at dun-acp's path (docs/relay.md "Checking an update"). */
  check?: SelfCheck | null;
  /** POST /updates/rollback puts dun-acp.prev back and restarts it; else rollbackWhy says why not here. */
  canRollback?: boolean | null;
  rollbackWhy?: string | null;
}

/** One check of an installed dun-acp: checking, proved, failed. */
export interface SelfCheck {
  at: string;
  state: "checking" | "proved" | "failed" | string;
  version?: string | null;
  reason?: string | null;
}

/** How long "checked: works" stays on dun-acp's line. */
export const CHECKED_SHOWN_MS = 10 * 60_000;

/** The check's line; "" when there is nothing to say. A failure stays while that build is at dun-acp's path. */
export function checkWords(c: SelfCheck | null | undefined, now = Date.now()): string {
  if (!c) return "";
  const v = c.version ? `dun-acp ${c.version}` : "dun-acp";
  switch (c.state) {
    case "checking":
      return `Checking ${v}…`;
    case "proved":
      return now - Date.parse(c.at) < CHECKED_SHOWN_MS ? `${v} checked: works` : "";
    case "failed":
      return `${v} failed its check${c.reason ? `: ${c.reason}` : ""}`;
  }
  return "";
}

export interface InstallUpdate {
  id: string;
  label: string;
  path?: string;
  origin: "managed" | "release" | "go install" | "source" | "homebrew" | "launcher" | "unknown" | string;
  revision?: string;
  modified?: boolean;
  srcDir?: string;
  current?: string;
  latest?: string;
  state: "current" | "available" | "newer" | "unknown" | "source" | string;
  /** The channel it follows, which state is against: release, beta or unstable (the managed dun follows dun-acp's). */
  channel?: string;
  /** POST /updates/channel switches it (a release dun; the managed dun follows dun-acp's) */
  canChannel?: boolean;
  /** install: the managed dun; self-update: its dun update; release-install: dun-acp installs the release over it (a release from before dun update) */
  action?: "install" | "self-update" | "release-install" | string;
  command?: string;
  note?: string;
  autoEligible?: boolean;
  auto?: boolean;
  run?: UpdateRun;
}

export interface UpdatesAnswer {
  checked?: string;
  next?: string;
  error?: string;
  release?: string;
  /** the beta channel's newest (an rc, or a final newer than every rc), when something on the host is on beta */
  beta?: string;
  /** the newest unstable build's version */
  unstable?: string;
  /** why Beta cannot be chosen on this host (it is built wherever a release is: rarely) */
  noBeta?: string;
  /** why Unstable cannot be chosen on this host ("no unstable build for linux/arm64") */
  noUnstable?: string;
  summary?: string;
  self: SelfStatus;
  installs: InstallUpdate[];
  available: number;
}

/** /agents' summary, for the side bar's badge. */
export interface UpdatesSummary {
  available: number;
  release?: string;
}

/** How an install came to be, in a few words. */
export function originWords(origin: string): string {
  switch (origin) {
    case "managed":
      return "installed by dun-acp";
    case "release":
      return "release install";
    case "go install":
      return "go install";
    case "source":
      return "built from source";
    case "homebrew":
      return "Homebrew";
    case "launcher":
      return "the launcher";
  }
  return "installed some other way";
}

/** The channels, most stable first, and their names in the desk. */
export const CHANNELS = [
  ["release", "Release"],
  ["beta", "Beta"],
  ["unstable", "Unstable"],
] as const;

/** A channel's newest build, in words: "release", "beta", "unstable build". */
export function newestWord(channel?: string): string {
  return channel === "beta" ? "beta" : channel === "unstable" ? "unstable build" : "release";
}

/** Where it stands against its channel's newest. */
export function stateWords(state: string, current?: string, latest?: string, channel?: string): string {
  const of = `the ${newestWord(channel)}`;
  switch (state) {
    case "current":
      return "up to date";
    case "available":
      return latest ? `update available: ${latest}` : "update available";
    case "newer":
      return latest ? `newer than ${of} (${latest})` : `newer than ${of}`;
    case "source":
      return "can't tell (a source build)";
  }
  return current ? "can't tell" : "version not known";
}

/** A run's result in one line. */
export function runWords(r: UpdateRun | undefined): string {
  if (!r) return "";
  const how = r.auto ? " (automatically)" : "";
  switch (r.state) {
    case "running":
      return r.total ? `Updating… ${Math.round(((r.done ?? 0) * 100) / r.total)}%` : "Updating…";
    case "done":
      if (r.prev) return `Updated to ${r.to ?? "the newest release"} (the old one kept as ${r.prev.slice(r.prev.lastIndexOf("/") + 1)})${how}.`;
      return `Updated${r.from ? ` from ${r.from}` : ""} to ${r.to ?? "the newest release"}${how}.`;
    case "current":
      return `Already the newest ${newestWord(r.channel)}${how}.`;
    case "failed":
      return `Update failed${how}: ${r.error ?? "no reason given"}`;
  }
  return "";
}

/** How long a run's result stays on its row after it ends. */
export const RUN_SHOWN_MS = 10 * 60_000;

/** A run that ended (updated, or nothing newer) within RUN_SHOWN_MS of now: its row says so. */
export function freshResult(r: UpdateRun | undefined, now = Date.now()): boolean {
  if (!r || (r.state !== "current" && r.state !== "done") || !r.at) return false;
  const t = Date.parse(r.at);
  return !Number.isNaN(t) && now - t < RUN_SHOWN_MS;
}

const CHANNEL_WORDS: Record<string, string> = {
  release: "the newest signed release",
  beta: "signed release candidates",
  unstable: "unsigned builds of dev that passed CI",
};

/**
 * What a switch of channel means, said once before it is made; moving to a
 * more stable channel installs its newest even when that is lower.
 */
export function channelAsk(to: string, what: string, from = "release"): string {
  const rank = (c: string) => CHANNELS.findIndex(([k]) => k === c);
  const name = CHANNELS.find(([k]) => k === to)?.[1] ?? to;
  const lower = rank(to) < rank(from) ? " It installs now, even if its version is lower than this one." : "";
  return `${what} on ${name}: ${CHANNEL_WORDS[to] ?? to}.${lower}`;
}

/** Why a channel cannot be chosen on a host, "" when it can: Unstable only where it has a build; Beta wherever a release is. */
export function channelBlocked(a: UpdatesAnswer | null, channel: string): string {
  if (channel === "unstable") {
    if (!a) return "no unstable info";
    return a.noUnstable || (a.unstable ? "" : "no unstable info");
  }
  if (channel === "beta") return a?.noBeta ?? "";
  return "";
}

/** The button an install's row offers, if any: its label. */
export function actionLabel(u: InstallUpdate): string {
  if (u.action === "install") return u.state === "available" ? "Update now" : "";
  if (u.action === "self-update" || u.action === "release-install") return u.state === "available" ? "Update" : "";
  return "";
}

/** Whether a host has something to update (the side bar's badge). */
export function hasUpdate(s: UpdatesSummary | undefined): boolean {
  return !!s && s.available > 0;
}

/** dun-acp's own line. */
export function selfWords(s: SelfStatus): string {
  if (!s.release && unstableOf(s.current)) return `${releaseLabel(s.current, false)} · channel ${s.channel || "unstable"}`;
  if (!s.release) return `dun-acp ${s.current || "(version not known)"} · development build`;
  if (s.channel === "beta" || s.channel === "unstable") return `dun-acp ${s.current} · channel ${s.channel}`;
  return `dun-acp ${s.current} · ${stateWords(s.state, s.current, s.latest)}`;
}

/** How long a call to a host's /updates may take before the desk stops waiting (a gateway restarting mid-call, a tunnel that dropped it). */
export const CALL_MS = 45_000;

/** NO_ANSWER is what a call that got no answer says. */
export const NO_ANSWER = "no answer from the host: check again";

/** Each POST /updates/<act>'s mutation (internal/acpgw/apiops.go). */
const actOps = { check: CheckUpdatesDocument, run: RunUpdateDocument, channel: SetUpdateChannelDocument, auto: SetUpdateAutoDocument, self: UpdateSelfDocument, rollback: RollbackSelfDocument };

/** UpdatesAnswer's Long fields (gat's decimal strings). */
const updatesLongs = ["available", "done", "total"] as const;

/** One read or act: its op where the path serves /api/ (gql/client.ts orOld), else the route. */
async function updatesOnce(host: string, action: string | undefined, body: unknown): Promise<UpdatesAnswer> {
  const doc: TypedDocumentString<any, any> | undefined = action ? actOps[action as keyof typeof actOps] : UpdatesDocument;
  const route = async () => {
    const init: RequestInit = action
      ? { method: "POST", body: JSON.stringify(body ?? {}), headers: { "Content-Type": "application/json" }, credentials: "same-origin" }
      : { credentials: "same-origin" };
    const r = await gwFetch(hostPath(host, action ? `updates/${action}` : "updates"), init);
    if (!r.ok) throw await routeError(r, `${r.status}`);
    return (await r.json()) as UpdatesAnswer;
  };
  if (!doc) return route();
  const b = (body ?? {}) as { id?: string; on?: boolean; channel?: string };
  return orOld(
    host,
    async () => {
      // Alone: a check fetches the release, a run installs.
      const vars = action ? { body: { id: b.id, on: b.on, channel: b.channel } } : {};
      const d = (await gql(host, doc, vars, { alone: !!action })).dun.v1;
      return routeShape<UpdatesAnswer>(Object.values(d)[0], updatesLongs);
    },
    route,
  );
}

/** host's /updates; action posts (check, run, auto, self, channel). A call with no answer within CALL_MS fails (NO_ANSWER), so no press waits for ever. */
export async function updatesCall(host: string, action?: string, body?: unknown, ms = CALL_MS): Promise<UpdatesAnswer> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(NO_ANSWER)), ms);
  });
  try {
    return await Promise.race([updatesOnce(host, action, body), late]);
  } finally {
    clearTimeout(timer);
  }
}

/** How long a run may say running before the desk stops believing it: the gateway gives one 15 minutes, and a gateway that restarted forgets it. */
export const RUN_STALE_MS = 16 * 60_000;

/** A run that says running, but for longer than any run lasts: its gateway lost it (a restart). */
export function staleRun(r: UpdateRun | undefined, now = Date.now()): boolean {
  if (!r || r.state !== "running" || !r.at) return false;
  const t = Date.parse(r.at);
  return !Number.isNaN(t) && now - t > RUN_STALE_MS;
}
