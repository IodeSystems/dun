// A host's security, as data (docs/dun-acp.md "Trust: the one elevation"):
// which user its dun-acp runs as and how isolated that is, trust's state
// (the one elevation's link, the shipped scripts, the runs the person
// approved), the folders the separate user can reach, its service's
// sandbox, and what that user holds (its MCP logins, dun's provider
// keys). GET /h/<host>/host/trust; a run is asked (POST ask), approved in
// the system (a set change of the host's trust subject: History has it),
// signed by this device (the grant trust exec checks) and sent (POST
// approve). Pure but the calls, so the window's words are tested.

import type { KPRecord } from "../relay/keypart";
import { approveWithSplit, type FlowDeps } from "../relay/keypartflow";
import { gwFetch } from "../net";
import { hostPath } from "../hosts";
import { gql, orOld, routeShape } from "../gql/client";
import { ApproveTrustDocument, AskTrustDocument, DenyTrustDocument } from "../gql/graphql";
import { b64, fromB64, utf8 } from "../relay/bytes";
import type { Ask } from "../relay/log";
import type { HostFacts } from "./hostwin";
import { toSandboxes, type Sandboxes } from "../sandbox";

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
  /** The key is the system's split key (its ceremony signs it, at the primary host). */
  split?: boolean;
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
  /** Where it ran: the host, and the user root ran it as. */
  host?: string;
  runAs?: string;
  args: string[];
  summary: string;
  /** trust's six characters for the request, shown beside it and sent back with the approve. */
  fingerprint?: string;
  /** What an approval needs (trust's View.Fresh): "code+fingerprint", "code", or none. */
  fresh?: string;
  created: string;
  decided?: string;
  ended?: string;
  draft?: TrustDraft;
  result?: { exit_code?: number; error?: string; stdout?: string; stderr?: string };
}

/** A signed item: a product or release signature (kind "sign"), or a profile grant ("grant"). */
export interface TrustSigned {
  id: string;
  kind: string;
  state: string; // pending, approved, rejected, …
  /** The sign's: the product, its version (a release), the artifact's name, its BLAKE2b-512 prehash, the key, the signature (base64, once approved). */
  product?: string;
  version?: string;
  file?: string;
  prehash?: string;
  keyId?: string;
  signature?: string;
  /** The grant's: what was asked, what was approved, and how long it lasts (ns). */
  diff?: { dimension: string; kind: string; ask: string; approved?: string }[];
  granted?: { dimension: string; kind: string; ask: string; approved?: string }[];
  expiry?: number;
  created: string;
  decided?: string;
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
  /** The split key's id when root runs here are pinned to it (signed by its ceremony at the primary host). */
  split?: string;
  steps: string[];
  scripts: { name: string; sha256: string; run: boolean }[];
  machine: { folders: string[]; hardening: string[]; installed: boolean };
  runs: TrustRun[];
  /** The host's signed items: product and release signatures, and profile grants. */
  signed: TrustSigned[];
  /** The sessions' sandboxes (sandbox.ts): the minimum, and the sessions looser than it. */
  sandboxes: Sandboxes;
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
    split: typeof j?.split === "string" && j.split ? j.split : undefined,
    steps: arr(j?.steps).filter((s: unknown) => typeof s === "string"),
    scripts: arr(j?.scripts).filter((s: any) => s && typeof s.name === "string"),
    machine: { folders: arr(j?.machine?.folders), hardening: arr(j?.machine?.hardening), installed: !!j?.machine?.installed },
    runs: arr(j?.runs).filter((r: any) => r && typeof r.id === "string"),
    signed: arr(j?.signed).filter((s: any) => s && typeof s.id === "string"),
    sandboxes: toSandboxes(j?.sandboxes ?? j?.profiles), // profiles: a host from before 2026-12-17
  };
}

async function call(host: string, route: string, body?: unknown): Promise<any> {
  const init: RequestInit = body === undefined ? { credentials: "same-origin" } : { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  const r = await gwFetch(hostPath(host, route), init);
  if (r.status === 404 && body === undefined) return null; // a dun-acp before trust
  if (!r.ok) throw new Error((await r.text()).trim() || `${route}: ${r.status}`);
  return r.json();
}

/**
 * POST /host/trust/<act>: the mutation askTrust, approveTrust or denyTrust
 * where the path serves /api/, else the route. The same body: canon, sig
 * and device are base64 strings either way.
 */
function trustCall(host: string, act: "ask" | "approve" | "deny", body: Record<string, string>): Promise<TrustRun> {
  const shape = (r: unknown) => routeShape<TrustRun>(r, ["exitCode"]);
  const typed = (): Promise<TrustRun> => {
    switch (act) {
      case "ask":
        return gql(host, AskTrustDocument, { body: { step: body.step, arg: body.arg, device: body.device } }).then((d) => shape(d.dun.v1.askTrust));
      case "approve":
        return gql(host, ApproveTrustDocument, { body: { id: body.id, canon: body.canon, sig: body.sig, device: body.device, fingerprint: body.fingerprint } }).then((d) => shape(d.dun.v1.approveTrust));
      default:
        return gql(host, DenyTrustDocument, { body: { id: body.id, reason: body.reason } }).then((d) => shape(d.dun.v1.denyTrust));
    }
  };
  return orOld(host, typed, async () => (await call(host, "host/trust/" + act, body)) as TrustRun);
}

/** GET /host/trust, each pending run's draft for device (base64: this device's key); null from a dun-acp before it. */
export async function trustState(host: string, device?: string): Promise<TrustAnswer | null> {
  const j = await call(host, device ? `host/trust?device=${encodeURIComponent(device)}` : "host/trust");
  return j ? toTrust(j) : null;
}

/** Asks for a step's run (grant, revoke, restart, remove-service, remove-user): pending, with the draft the device signs. */
export async function askRun(host: string, step: string, arg = ""): Promise<TrustRun> {
  return trustCall(host, "ask", { step, arg });
}

export async function denyRun(host: string, id: string, reason: string): Promise<TrustRun> {
  return trustCall(host, "deny", { id, reason });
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

/** The fingerprint shown beside the run: "request code K7Q2AB"; "" when it has none. */
export function fingerprintWords(r: TrustRun): string {
  return r.fingerprint ? `request code ${r.fingerprint}` : "";
}

/**
 * The approve's body, for the device's and the split key's approvals
 * alike: the draft, the signature, the approving device, and the run's
 * fingerprint as this window showed it, when its fresh says an approval
 * needs it. The gateway never fills it in.
 */
function approveBody(run: TrustRun, sig: string, device?: string): Record<string, string> {
  if (!run.draft) throw new Error("this run has no draft to sign");
  const body: Record<string, string> = { id: run.id, canon: run.draft.canon, sig };
  if (device) body.device = device;
  if (run.fresh === "code+fingerprint" && run.fingerprint) body.fingerprint = run.fingerprint;
  return body;
}

/** The device's half (a split key's draft is approveSplitRun's instead): its signature over the draft, sent with its key (the one the draft names) and the run's fingerprint; the run goes to root. */
export async function approveRun(host: string, run: TrustRun, sign: (msg: Uint8Array) => Promise<{ pub: string; sig: Uint8Array }>): Promise<TrustRun> {
  if (!run.draft) throw new Error("this run has no draft to sign");
  const { pub, sig } = await sign(signedBytes(run.draft));
  return trustCall(host, "approve", approveBody(run, b64(sig), pub));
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

/** The run's row detail: where it ran (host, as whom), its script's sha (short), and its exit code when it finished. */
export function runDetail(r: TrustRun): string {
  const out: string[] = [];
  if (r.host) out.push(r.runAs ? `${r.host} as ${r.runAs}` : r.host);
  if (r.sha256) out.push(r.sha256.slice(0, 8));
  if (r.state === "ok" && r.result?.exit_code != null) out.push(`exit ${r.result.exit_code}`);
  return out.join(" · ");
}

/** A signed item in words: what it is, its state, its time. */
export function signedWords(s: TrustSigned, now: number): string {
  const t = s.decided || s.created;
  const ago = t ? agoWords(now - Date.parse(t)) : "";
  const state = s.state === "approved" ? "signed" : s.state === "pending" ? "waiting for your approval" : s.state === "rejected" ? "refused" : s.state;
  const what =
    s.kind === "grant"
      ? [s.diff?.map((c) => c.dimension).join(", ") || "grant", s.expiry ? durWords(s.expiry) : ""].filter(Boolean).join(" · ")
      : s.product
        ? s.version
          ? `${s.product} ${s.version}`
          : [s.product, s.file, s.prehash ? s.prehash.slice(0, 8) : ""].filter(Boolean).join(" ")
        : s.id;
  return [what, state, ago].filter(Boolean).join(" · ");
}

function durWords(ns: number): string {
  if (!(ns > 0)) return "";
  const h = Math.round(ns / 3.6e12);
  if (h >= 1) return `${h} h`;
  const m = Math.round(ns / 6e10);
  return m >= 1 ? `${m} min` : `${Math.round(ns / 1e9)} s`;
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

/** The split key's History, newest first, in words: one line per ceremony
 *  (a tap whose round never signed says "approved, not signed": the
 *  system logged the approval at the tap, nothing was signed; one refused
 *  before the tap, "not approved"), and the key's own events. */
export function keypartLines(rs: KPRecord[]): { at: string; words: string; ceremony?: string }[] {
  const done = new Set(rs.filter((r) => ["draft.signed", "request.approved", "product.signed", "keys.published", "key.split"].includes(r.kind)).map((r) => r.ceremony));
  const failed = new Map(rs.filter((r) => r.kind === "ceremony.failed").map((r) => [r.ceremony, r.detail ?? "failed"]));
  const tapped = new Set(rs.filter((r) => r.kind === "ceremony.unlocked").map((r) => r.ceremony));
  const by = (r: KPRecord) => (r.name ? ` by ${r.name}` : "");
  const out: { at: string; words: string; ceremony?: string }[] = [];
  for (const r of rs) {
    let w = "";
    switch (r.kind) {
      case "draft.signed":
      case "request.approved":
        w = `signed${r.request ? " run " + r.request.slice(0, 12) : ""}${by(r)}`;
        break;
      case "key.split":
        w = `split key ${r.key_id ?? ""} made${by(r)}: part 1 on this host, part 2 on the device, part 3 the backup`;
        break;
      case "key.pending":
        w = `split key ${r.key_id ?? ""} waits for its proof`;
        break;
      case "key.reload_failed":
        w = `trust did not take the split key: ${r.detail ?? ""}`;
        break;
      case "ceremony.failed": // refused before the approval: nothing logged
        if (!tapped.has(r.ceremony)) w = `not approved: ${r.detail ?? "failed"}`;
        break;
      case "ceremony.unlocked": // the system logged the approval at the tap
        if (!done.has(r.ceremony)) w = `approved, not signed${by(r)}${failed.has(r.ceremony) ? ": " + failed.get(r.ceremony) : ""}`;
        break;
    }
    if (w) out.push({ at: r.at, words: w, ceremony: r.ceremony });
  }
  return out;
}

/** Delivers the split key's signature over run's draft to its host, with the approving device and the run's fingerprint; waits out the gossip that brings the primary's approval (409, a few tries). */
export async function deliverSigned(host: string, run: TrustRun, sig: string, device: string, wait = (ms: number) => new Promise((r) => setTimeout(r, ms))): Promise<TrustRun> {
  const body = approveBody(run, sig, device);
  for (let i = 0; ; i++) {
    try {
      return await trustCall(host, "approve", body);
    } catch (e) {
      if (i >= 4 || !/no approval/.test((e as Error).message)) throw e;
      await wait(1000 * (i + 1));
    }
  }
}

/**
 * Approves a split-key run: its approval (approvalAsk) proposed at the
 * primary, the draft's ceremony there with the proposal as its ref, one
 * tap, the round, and the signature delivered to host (keypartflow.ts).
 */
export async function approveSplitRun(host: string, subject: string, run: TrustRun, deps: FlowDeps, device: string, askPart?: (minisign: string) => Promise<string>): Promise<TrustRun> {
  if (!run.draft?.split) throw new Error("this run is not the split key's");
  return approveWithSplit(deps, run.id, run.draft, approvalAsk(subject, run), (sig) => deliverSigned(host, run, sig, device), askPart);
}

/** The command that moves root runs here to the split key: root links again (shown, not run). */
export function relinkCommand(person: string, user: string): string {
  return `dun-acp trust scripts /tmp/dun-trust && sudo sh /tmp/dun-trust/trust-setup.sh --link-only --person ${person} --user ${user}`;
}
