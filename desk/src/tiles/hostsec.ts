// A host's security, as data (docs/dun-acp.md "Trust: the one elevation"):
// which user its dun-acp runs as and how isolated that is, trust's state
// (the one elevation's link, the shipped scripts, the runs the person
// approved), the folders the separate user can reach, its service's
// sandbox, and what that user holds (its MCP logins, dun's provider
// keys). GET /h/<host>/host/trust; a run is asked (POST ask), approved in
// the system (a set change of the host's trust subject: History has it),
// signed by this device (the grant trust exec checks) and sent (POST
// approve). Pure but the calls, so the window's words are tested.

import { gwFetch } from "../net";
import { hostPath } from "../hosts";
import { b64, fromB64, utf8 } from "../relay/bytes";
import type { Ask } from "../relay/log";
import type { HostFacts } from "./hostwin";
import { toProfiles, type Profiles } from "../profiles";

/** /host's isolation: which user the gateway runs as. */
export interface Isolation {
  user: string;
  /** A user of its own, set up with trust; false: the person's own. */
  separate: boolean;
  person?: string;
  folders: number;
}

export interface TrustDraft {
  /** base64: the device whose key signs it (the draft names that key). */
  device?: string;
  key: string;
  domain: string;
  /** base64: the grant's canonical bytes the device signs (after domain). */
  canon: string;
  sha256: string;
}

export interface TrustRun {
  id: string;
  state: string; // pending, approved, ok, failed, rejected, expired, …
  script: string;
  sha256: string;
  args: string[];
  summary: string;
  created: string;
  decided?: string;
  ended?: string;
  draft?: TrustDraft;
  result?: { exit_code?: number; error?: string; stdout?: string; stderr?: string };
}

export interface TrustAnswer {
  isolation: Isolation;
  linked: boolean;
  hostKey: boolean;
  host?: string;
  unit?: string;
  subject?: string;
  /** base64: the devices root runs are pinned to (any of them approves). */
  devices: string[];
  steps: string[];
  scripts: { name: string; sha256: string; run: boolean }[];
  machine: { folders: string[]; hardening: string[]; installed: boolean };
  runs: TrustRun[];
  /** The sessions' isolation profiles (profiles.ts): the minimum, and the sessions looser than it. */
  profiles: Profiles;
}

export function toIsolation(j: any): Isolation | undefined {
  if (!j || typeof j.user !== "string") return undefined;
  return { user: j.user, separate: !!j.separate, person: typeof j.person === "string" ? j.person : undefined, folders: Number(j.folders) || 0 };
}

export function toTrust(j: any): TrustAnswer {
  const arr = (x: any) => (Array.isArray(x) ? x : []);
  return {
    isolation: toIsolation(j?.isolation) ?? { user: "", separate: false, folders: 0 },
    linked: !!j?.linked,
    hostKey: !!j?.hostKey,
    host: j?.host || undefined,
    unit: j?.unit || undefined,
    subject: j?.subject || undefined,
    devices: arr(j?.devices).filter((d: unknown) => typeof d === "string"),
    steps: arr(j?.steps).filter((s: unknown) => typeof s === "string"),
    scripts: arr(j?.scripts).filter((s: any) => s && typeof s.name === "string"),
    machine: { folders: arr(j?.machine?.folders), hardening: arr(j?.machine?.hardening), installed: !!j?.machine?.installed },
    runs: arr(j?.runs).filter((r: any) => r && typeof r.id === "string"),
    profiles: toProfiles(j?.profiles),
  };
}

async function call(host: string, route: string, body?: unknown): Promise<any> {
  const init: RequestInit = body === undefined ? { credentials: "same-origin" } : { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  const r = await gwFetch(hostPath(host, route), init);
  if (r.status === 404 && body === undefined) return null; // a dun-acp before trust
  if (!r.ok) throw new Error((await r.text()).trim() || `${route}: ${r.status}`);
  return r.json();
}

/** GET /host/trust, each pending run's draft for device (base64: this device's key); null from a dun-acp before it. */
export async function trustState(host: string, device?: string): Promise<TrustAnswer | null> {
  const j = await call(host, device ? `host/trust?device=${encodeURIComponent(device)}` : "host/trust");
  return j ? toTrust(j) : null;
}

/** Asks for a step's run (grant, revoke, restart, remove-service, remove-user): pending, with the draft the device signs. */
export async function askRun(host: string, step: string, arg = ""): Promise<TrustRun> {
  return (await call(host, "host/trust/ask", { step, arg })) as TrustRun;
}

export async function denyRun(host: string, id: string, reason: string): Promise<TrustRun> {
  return (await call(host, "host/trust/deny", { id, reason })) as TrustRun;
}

/**
 * The system's half of a run's approval: a set of the host's trust
 * subject naming the request and the grant's sha256, approved with the
 * passkey or the authenticator's code (relay/Approve.tsx, at that host).
 */
export function approvalAsk(subject: string, run: TrustRun): Ask {
  const v = { request: run.id, grant: run.draft?.sha256 ?? "", step: run.script, summary: run.summary };
  return { op: "set", subject, value: b64(utf8(JSON.stringify(v))) };
}

/** The bytes the device signs: the draft's domain, then its canonical bytes. */
export function signedBytes(d: TrustDraft): Uint8Array {
  const dom = utf8(d.domain);
  const canon = fromB64(d.canon);
  const out = new Uint8Array(dom.length + canon.length);
  out.set(dom);
  out.set(canon, dom.length);
  return out;
}

/** The device's half: its signature over the draft, sent with its key (the one the draft names); the run goes to root. */
export async function approveRun(host: string, run: TrustRun, sign: (msg: Uint8Array) => Promise<{ pub: string; sig: Uint8Array }>): Promise<TrustRun> {
  if (!run.draft) throw new Error("this run has no draft to sign");
  const { pub, sig } = await sign(signedBytes(run.draft));
  const body: Record<string, string> = { id: run.id, canon: run.draft.canon, sig: b64(sig) };
  if (pub) body.device = pub;
  return (await call(host, "host/trust/approve", body)) as TrustRun;
}

/** The host window's one line: "runs as dun · 3 folders" or "runs as carl, your user". */
export function isolationLine(i: Isolation | undefined): string {
  if (!i || !i.user) return "";
  if (!i.separate) return `runs as ${i.user}, your user`;
  return `runs as ${i.user} · ${i.folders === 1 ? "1 folder" : `${i.folders} folders`}`;
}

/** What each install exposes, in the person's words. */
export function isolationWords(i: Isolation): string {
  if (i.separate)
    return `A separate user: its agents reach only the folders granted to ${i.user}, and nothing else of ${i.person || "yours"}: not your git credentials, SSH keys, browser or other logins. Each privileged step is a run you approve.`;
  return `Your own user, less isolated: its agents can reach everything ${i.user} can, your git credentials, SSH keys and logins included. Set it up as a separate user to confine it.`;
}

/** A run's state in words, with its time. */
export function runWords(r: TrustRun, now: number): string {
  const t = r.ended || r.decided || r.created;
  const ago = t ? agoWords(now - Date.parse(t)) : "";
  const s =
    r.state === "ok"
      ? "done"
      : r.state === "failed" || r.state === "error"
        ? `failed${r.result?.error ? ": " + r.result.error : r.result?.exit_code ? ` (exit ${r.result.exit_code})` : ""}`
        : r.state === "pending"
          ? "waiting for your approval"
          : r.state === "approved" || r.state === "running"
            ? "approved: root runs it"
            : r.state === "rejected"
              ? "refused"
              : r.state;
  return [s, ago].filter(Boolean).join(" · ");
}

function agoWords(ms: number): string {
  if (!(ms >= 0)) return "";
  const m = Math.floor(ms / 60_000);
  if (m < 1) return "just now";
  if (m < 60) return `${m} min ago`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h} h ago`;
  return `${Math.floor(h / 24)} days ago`;
}

/** The sandbox lines worth naming, in the order the unit has them. */
export function hardeningLines(h: string[]): string[] {
  return h.filter((l) => !/^(User|Group)=/.test(l));
}

/** What the host's user holds: its MCP servers that log in, dun's providers with a key. */
export function heldBy(f: HostFacts | null | undefined): { mcp: string[]; providers: string[] } {
  if (!f) return { mcp: [], providers: [] };
  return {
    mcp: f.mcp.filter((m: any) => m.auth || m.transport === "http").map((m) => m.id),
    providers: (f.providers ?? []).map((p) => p.name),
  };
}

/** The command that removes the helper (shown, not run: it is root's). */
export function removeHelperCommand(unit = "dun-acp"): string {
  return `sudo sh -c 'systemctl disable --now ${unit}-trust.path; rm -f /etc/sudoers.d/trust-exec /etc/trust/exec-link.json /usr/local/bin/trust /usr/local/libexec/dun-acp-trust-drain'`;
}
