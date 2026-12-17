// What may be updated on a host (internal/acpgw/updates.go; docs/relay.md
// "Updating"): dun-acp itself and every dun found on it, each by the way it
// was installed. The words the desk says for them are here, pure, so they
// can be tested; the window is tiles/Updates.tsx.

import { gwFetch } from "./net";
import { hostPath } from "./hosts";
import { betaOf, releaseLabel } from "./version";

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
  /** the channel it looked at: "current" is the newest release, or the newest beta */
  channel?: string;
}

export interface SelfStatus {
  current: string;
  latest?: string;
  state: string; // current, available, newer, unknown
  release: boolean;
  /** The channel dun-acp update follows: release, or beta (docs/relay.md "The beta channel"). */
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
  /** The channel it follows, which state is against: release, or beta (a beta build; the managed dun follows dun-acp's). */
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
  /** the newest beta's version, when something on the host is on beta */
  beta?: string;
  /** why Beta cannot be chosen on this host ("no beta build for darwin/arm64") */
  noBeta?: string;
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

/** Where it stands against the release. */
export function stateWords(state: string, current?: string, latest?: string, channel?: string): string {
  const of = channel === "beta" ? "the beta" : "the release";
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
      return `Already the newest ${r.channel === "beta" ? "beta" : "release"}${how}.`;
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

/** What a switch of channel means, said once before it is made. */
export function channelAsk(to: string, what: string): string {
  return to === "beta"
    ? `${what} on Beta: unsigned builds of dev that passed CI.`
    : `${what} back on Release: the newest signed release installs, even if its version is lower than this beta.`;
}

/** Why Beta cannot be chosen on a host, "" when it can. */
export function betaBlocked(a: UpdatesAnswer | null): string {
  if (!a) return "no beta info";
  return a.noBeta || (a.beta ? "" : "no beta info");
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
  if (!s.release && betaOf(s.current)) return `${releaseLabel(s.current, false)} · channel ${s.channel || "beta"}`;
  if (!s.release) return `dun-acp ${s.current || "(version not known)"} · development build`;
  if (s.channel === "beta") return `dun-acp ${s.current} · channel beta`;
  return `dun-acp ${s.current} · ${stateWords(s.state, s.current, s.latest)}`;
}

/** host's /updates; action posts (check, run, auto, self). */
export async function updatesCall(host: string, action?: string, body?: unknown): Promise<UpdatesAnswer> {
  const init: RequestInit = action
    ? { method: "POST", body: JSON.stringify(body ?? {}), headers: { "Content-Type": "application/json" }, credentials: "same-origin" }
    : { credentials: "same-origin" };
  const r = await gwFetch(hostPath(host, action ? `updates/${action}` : "updates"), init);
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  return r.json();
}
