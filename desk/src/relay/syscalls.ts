// The system's calls on a host, typed (docs/relay.md "The desk's calls"),
// and the change flow every system change takes: draft at a host, check
// the draft says what was asked, sign it with this device's key, propose,
// approve with a passkey or the authenticator's code. Each call is a
// stream of the device's tunnel to that host (app.ts hostCall); the host
// knows the caller by the tunnel.
//
// Everything here takes the system (Sys<S>) and its hosts (Scoped<S, …>),
// so one system's host or proposal cannot be handed to another's call
// (sysscope.ts).

import { b64, equal, fromB64, type Bytes } from "./bytes";
import type { SignKey } from "./devkey";
import { changeHash, draftSays, type Ask, type Change, type LogCopy } from "./log";
import { own, scope, type Scoped, type Sys } from "./sysscope";

/** A host's answer: its status and its JSON. */
export interface Answer {
  status: number;
  body: any;
}

/** A host of the system the desk can call: its name and how to reach it. */
export interface HostLink {
  name: string;
  mailbox: string;
  call(path: string, body?: unknown): Promise<Answer>;
}

/** A refused call: the host's status and its words. */
export class SysError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

async function ok<S, T = any>(sys: Sys<S>, h: Scoped<S, HostLink>, path: string, body?: unknown): Promise<T> {
  const r = await own(sys, h).call(path, body);
  if (r.status >= 200 && r.status < 300 && !r.body?.error) return r.body as T;
  throw new SysError(r.status, r.body?.error || `${h.name} answered ${r.status}`);
}

/** acpsys.MemberView */
export interface MemberView {
  kind: "device" | "host";
  name: string;
  key: string;
  dh: string;
  id: string;
  last_seen?: number;
  passkey?: boolean;
  you?: boolean;
  this?: boolean;
}

/** acpsys.SystemView: GET /_sys/state. */
export interface SystemView {
  id: string;
  label: string;
  name: string;
  members: MemberView[];
  heads: string[];
  checkpoint: number;
  entries: number;
  pending: number;
  settings: Record<string, string>;
  offers: Record<string, string>;
  lock: { enforced: boolean; unlocked: boolean; until?: number };
  legacy: boolean;
}

/** acpsys.Fate */
export interface Fate {
  status: "applied" | "superseded" | "void" | "pending" | string;
  reason?: string;
  by?: string;
}

/** acpsys.HistoryEntry: GET /_sys/history. */
export interface HistoryItem {
  hash: string;
  op: string;
  summary: string;
  by: string;
  by_name?: string;
  at: number;
  method: string;
  /** Where the approval came from, as the approving host classed it
   * (acpsys.FromOwn…): a record, enforced nowhere. */
  from?: "own" | "hosted" | "shell" | "unknown" | string;
  /** The page origin a passkey approval was made at. */
  origin?: string;
  fate: Fate;
}

/** How a History row was approved, in words: "approved by passkey from
 * app.dun". The origin's first label is the system's, so only the app's
 * host after it is said. "the start" for the create. */
export function approvedHow(i: Pick<HistoryItem, "method" | "from" | "origin">): string {
  if (!i.method) return "the start";
  const how = `approved by ${i.method === "totp" ? "the code" : "passkey"}`;
  switch (i.from) {
    case "own":
      return `${how} at a host's own desk`;
    case "shell":
      return `${how} at a host's shell`;
    case "hosted": {
      let host = "";
      try {
        host = new URL(i.origin ?? "").hostname.split(".").slice(1).join(".");
      } catch {
        // no origin: say only that it was hosted
      }
      return `${how} from ${host || "a hosted desk"}`;
    }
  }
  return how;
}

/** A WebAuthn assertion as the host reads it (webauthn.Assertion). */
export interface Assertion {
  credential_id: string;
  client_data_json: string;
  authenticator_data: string;
  signature: string;
}

/** An approval: the authenticator's code, or a passkey's assertion over the proposal's challenge. */
export type Approval = { totp: string } | { passkey: Assertion };

/** acpsys.Proposal, for this system. */
export interface Proposal {
  hash: string;
  summary: string;
  fate: Fate;
  needs: string[];
  challenge?: string;
  credential?: string;
  expires?: number;
  /** The host it waits at: an approval goes there. */
  at: string;
}

/** acpsys.Approved */
export interface Approved {
  hash: string;
  summary: string;
  method: string;
  fate: Fate;
  /** The system's TOTP secret, when the change adds a host: for its pairing only. */
  totp_secret?: string;
}

export const state = <S>(sys: Sys<S>, h: Scoped<S, HostLink>) => ok<S, SystemView>(sys, h, "/_sys/state");
export const history = async <S>(sys: Sys<S>, h: Scoped<S, HostLink>) => (await ok<S, { history: HistoryItem[] }>(sys, h, "/_sys/history")).history ?? [];

/**
 * Drafts ask at host h (a revoke or a rename by their own calls, which
 * fill in the member's kind and name), checks the draft is what was asked
 * and this device's, signs it, and proposes it. A change the log has
 * already answers its fate with needs empty.
 */
export async function propose<S>(sys: Sys<S>, h: Scoped<S, HostLink>, ask: Ask, system: string, key: SignKey): Promise<Scoped<S, Proposal>> {
  const d = await ok<S, { change: Change; signed_bytes: string; summary: string }>(
    sys,
    h,
    ask.op === "remove" && ask.key ? "/_sys/revoke" : ask.op === "rename" ? "/_sys/rename" : "/_sys/draft",
    ask.op === "remove" && ask.key ? { key: ask.key } : ask.op === "rename" ? { key: ask.key, name: ask.name } : ask,
  );
  const why = draftSays(d, ask, system, key.pub);
  if (why) throw new Error(`${h.name}'s draft was refused here: ${why}`);
  const signed: Change = { ...d.change, sig: b64(await key.sign(fromB64(d.signed_bytes))) };
  const p = await ok<S, Omit<Proposal, "at">>(sys, h, "/_sys/propose", { change: signed });
  const why2 = proposalSays(p, await changeHash(signed));
  if (why2) throw new Error(`${h.name}'s proposal was refused here: ${why2}`);
  return scope(sys, { ...p, at: h.mailbox });
}

/**
 * Whether a host's proposal is the change this device signed (hash its
 * hash): the hash it names, and a passkey challenge that begins with it
 * (the hash, then 16 random bytes), so the tap approves exactly this
 * change. A challenge of 32 bytes is an older host's, all random: taken,
 * bound at the host only (docs/relay.md "Joining a device: who sends
 * what"). null when it is; else why not.
 */
export function proposalSays(p: { hash: string; challenge?: string; needs: string[] }, hash: Uint8Array): string | null {
  if (!equal(fromB64(p.hash), hash)) return "it names another change than the one signed here";
  if (!p.needs.length || !p.challenge) return null;
  const c = fromB64(p.challenge);
  if (c.length === 32) return null;
  if (c.length !== hash.length + 16 || !equal(c.subarray(0, hash.length), hash)) return "its passkey challenge is not for this change";
  return null;
}

/** Approves p at the host it waits at. */
export async function approve<S>(sys: Sys<S>, h: Scoped<S, HostLink>, p: Scoped<S, Proposal>, a: Approval): Promise<Approved> {
  if (own(sys, p).at !== h.mailbox) throw new Error(`the change waits at another host than ${h.name}`);
  return ok<S, Approved>(sys, h, "/_sys/approve", { hash: p.hash, ...a });
}

/** A WebAuthn challenge from h for purpose, and the relying party ids this system's passkeys may have. */
export const challenge = <S>(sys: Sys<S>, h: Scoped<S, HostLink>, purpose: "unlock" | "register") => ok<S, { challenge: string; rp: string[] }>(sys, h, "/_sys/challenge", { purpose });

/** A new passkey's registration, checked by h: the setting that makes it this device's (to draft, sign and approve with the code). */
export const registerPasskey = <S>(sys: Sys<S>, h: Scoped<S, HostLink>, client_data_json: string, attestation_object: string) => ok<S, { subject: string; value: string }>(sys, h, "/_sys/passkey/register", { client_data_json, attestation_object });

/** acpsys.Ticket */
export interface Ticket {
  system: string;
  device: string;
  issued: number;
  expires: number;
  host: string;
  sig: string;
}

/** acpsys.Unlocked */
export interface Unlocked {
  ticket: Ticket;
  wrap: string;
  method: string;
  expires: number;
}

export const unlock = <S>(sys: Sys<S>, h: Scoped<S, HostLink>, how: { totp: string } | { passkey: Assertion } | { ticket: Ticket }) => ok<S, Unlocked>(sys, h, "/_sys/unlock", how);
export const lock = <S>(sys: Sys<S>, h: Scoped<S, HostLink>) => ok<S, { locked: boolean }>(sys, h, "/_sys/lock", {});

/** acpsys.Gossip */
export interface Gossip {
  system: string;
  heads: string[];
  seq: number;
  checkpoint?: LogCopy["checkpoint"];
  entries?: Change[];
  seen?: Record<string, number>;
}

/** Exchanges entries with h: what this device carries out, what h has back. */
export const gossip = <S>(sys: Sys<S>, h: Scoped<S, HostLink>, g: Gossip) => ok<S, Gossip>(sys, h, "/_sys/gossip", g);

/** h's whole log (a gossip from nothing). */
export async function logOf<S>(sys: Sys<S>, h: Scoped<S, HostLink>, system: string): Promise<LogCopy> {
  const g = await gossip(sys, h, { system, heads: [], seq: 0 });
  return { checkpoint: g.checkpoint, entries: g.entries ?? [] };
}

/** "Prove isolation" at a host: plant a canary there, or look for some. */
export const plant = async <S>(sys: Sys<S>, h: Scoped<S, HostLink>) => (await ok<S, { canary: string }>(sys, h, "/_sys/isolation/plant", {})).canary;

export interface IsolationReport {
  host: string;
  system: string;
  report: { files: number; bytes: number; lines: number; records: number; found: { canary: string; where: string }[] | null; skipped?: unknown };
}
export const lookFor = <S>(sys: Sys<S>, h: Scoped<S, HostLink>, canaries: string[]) => ok<S, IsolationReport>(sys, h, "/_sys/isolation", { canaries });

/** A canary's shape (isolation.Valid): dun-canary- and 32 hex. */
export const CANARY = /^dun-canary-[0-9a-f]{32}$/;

/** Bytes of a base64 setting value, or none. */
export const valueBytes = (v: string | undefined): Bytes | null => (v ? fromB64(v) : null);
