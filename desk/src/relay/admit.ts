// An invite-only relay's admission (docs/relay.md "Invite-only relays";
// the relay's side is internal/relay/admit.go). A device redeems an invite
// for its system, signing with its own key; it then vouches for each host
// and device it adds, so they need no invite of their own; and it proves
// it is a member (by signing the relay's nonce) to open a pairing code.
// The relay learns the system's relay id and its members' keys; never a
// name or the list. It also keeps the system's user (docs/relay.md
// "Users"): the one the invite names, or the email and name the person
// gives when it names none, and tells it only to a member who signs.

import { b64, concat, u32, u64, utf8, type Bytes } from "./bytes";
import type { SignKey } from "./devkey";

/** internal/relay.authBytes: a label, then each field as a 4-byte length and its bytes. */
export function authBytes(label: string, ...fields: Uint8Array[]): Bytes {
  const parts: Uint8Array[] = [utf8(label)];
  for (const f of fields) parts.push(u32(f.length), f);
  return concat(...parts);
}

/** An invite as typed, without case, spaces or dashes (internal/relay.NormalizeCode). */
export function normalizeInvite(s: string): string {
  return s.toUpperCase().replace(/[^A-Z2-7]/g, "");
}

export const redeemBytes = (invite: string, sys: string, key: Uint8Array, at: number, members: Uint8Array[]) =>
  authBytes("dun-relay-redeem-v1\n", utf8(normalizeInvite(invite)), utf8(sys), key, u64(at), ...members);

export const vouchBytes = (sys: string, by: Uint8Array, at: number, members: Uint8Array[]) => authBytes("dun-relay-vouch-v1\n", utf8(sys), by, u64(at), ...members);

export const pairAuthBytes = (nonce: Uint8Array, key: Uint8Array) => authBytes("dun-relay-pair-v1\n", nonce, key);

/** redeemBytes when the redeemer gives its email and name (an invite that names no user). */
export const redeemUserBytes = (invite: string, sys: string, key: Uint8Array, at: number, email: string, name: string, members: Uint8Array[]) =>
  authBytes("dun-relay-redeem-user-v1\n", utf8(normalizeInvite(invite)), utf8(sys), key, u64(at), utf8(email), utf8(name), ...members);

export const admittedBytes = (sys: string, key: Uint8Array, at: number) => authBytes("dun-relay-admitted-v1\n", utf8(sys), key, u64(at));

export const verifyBytes = (sys: string, key: Uint8Array, at: number, op: string, email: string, name: string, code: string) =>
  authBytes("dun-relay-verify-v1\n", utf8(sys), key, u64(at), utf8(op), utf8(email), utf8(name), utf8(code));

/** A system's user, as the relay's operator stated it or its owner gave it. */
export interface RelayUser {
  id: string;
  email?: string;
  name?: string;
  /** The operator signed the email, or its owner confirmed a code mailed to it. */
  emailVerified: boolean;
}

/** What the relay says of a system; user, pending and mail only to a member that signed. */
export interface Admission {
  invite: boolean;
  admitted: boolean;
  revoked?: boolean;
  member?: boolean;
  user?: RelayUser;
  /** An email waiting for its code (expires: ms since the epoch). */
  pending?: { email: string; expires: number };
  /** The relay can mail a confirmation code. */
  mail?: boolean;
}

/** The redeemer's own details, for an invite that names no user. */
export interface Who {
  email: string;
  name: string;
}

/** The relay's refusal, with its reason (expired, used_up, not_member, …). */
export class RelayRefused extends Error {
  constructor(
    message: string,
    readonly reason: string,
  ) {
    super(message);
  }
}

async function post(relay: string, path: string, body: unknown): Promise<any> {
  const r = await fetch(new URL(path, relay), { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), cache: "no-store" });
  let j: any = null;
  try {
    j = await r.json();
  } catch {
    /* not JSON */
  }
  if (!r.ok || !j?.ok) throw new RelayRefused(j?.error || `the relay answered ${r.status}`, j?.reason || "http_" + r.status);
  return j;
}

/** Checks an invite without spending it (and who's email and name, when given). user: the invite names its user; mail: the relay can mail a code. */
export async function checkInvite(relay: string, invite: string, who?: Who): Promise<{ user: boolean; mail: boolean }> {
  const j = await post(relay, "/relay/redeem", { invite, check: true, ...(who ?? {}) });
  return { user: j.user === true, mail: j.mail === true };
}

/** Redeems invite for the system sys (its relay id), as this device; members are the system's other keys (an existing system's hosts and devices); who, the person's details when the invite names no user. */
export async function redeem(relay: string, invite: string, sys: string, key: SignKey, members: Uint8Array[] = [], who?: Who): Promise<{ user?: RelayUser; codeSent?: boolean }> {
  const at = Date.now();
  const email = who?.email.trim() ?? "";
  const name = who?.name.trim() ?? "";
  const msg = email || name ? redeemUserBytes(invite, sys, key.pub, at, email, name, members) : redeemBytes(invite, sys, key.pub, at, members);
  const sig = await key.sign(msg);
  const j = await post(relay, "/relay/redeem", { invite: normalizeInvite(invite).toLowerCase(), sys, key: b64(key.pub), members: members.map(b64), at, sig: b64(sig), ...(email || name ? { email, name } : {}) });
  return { user: j.user, codeSent: j.code_sent };
}

/** Has the relay mail a code to email (a new one for this system's user; "" sends the waiting one again); name makes the user when the system has none. */
export async function sendCode(relay: string, sys: string, key: SignKey, email = "", name = ""): Promise<void> {
  const at = Date.now();
  const sig = await key.sign(verifyBytes(sys, key.pub, at, "send", email, name, ""));
  await post(relay, "/relay/verify", { sys, key: b64(key.pub), at, sig: b64(sig), op: "send", email, name });
}

/** Confirms the mailed code: the user's email is verified. */
export async function confirmCode(relay: string, sys: string, key: SignKey, code: string): Promise<RelayUser> {
  const at = Date.now();
  const c = code.trim();
  const sig = await key.sign(verifyBytes(sys, key.pub, at, "confirm", "", "", c));
  return (await post(relay, "/relay/verify", { sys, key: b64(key.pub), at, sig: b64(sig), op: "confirm", code: c })).user;
}

/** Admits new members of this device's system (a host or device it is adding). */
export async function vouch(relay: string, sys: string, key: SignKey, members: Uint8Array[]): Promise<void> {
  const at = Date.now();
  const sig = await key.sign(vouchBytes(sys, key.pub, at, members));
  await post(relay, "/relay/vouch", { sys, by: b64(key.pub), members: members.map(b64), at, sig: b64(sig) });
}

/** Whether the relay admits sys: {invite: false} on an open relay. With a member's key, signed, the system's user too. */
export async function admission(relay: string, sys: string, key?: SignKey): Promise<Admission> {
  if (key) {
    const at = Date.now();
    const sig = await key.sign(admittedBytes(sys, key.pub, at));
    const r = await fetch(new URL("/relay/admitted", relay), { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ sys, key: b64(key.pub), at, sig: b64(sig) }), cache: "no-store" });
    if (r.ok) return r.json();
    // A relay from before users answers only the GET.
  }
  const r = await fetch(new URL("/relay/admitted?sys=" + sys, relay), { cache: "no-store" });
  if (r.status === 404) return { invite: false, admitted: true }; // a relay from before invites
  if (!r.ok) throw new Error(`the relay answered ${r.status}`);
  return r.json();
}

/** A member's answer to the relay's pairing nonce. */
export async function pairAuth(key: SignKey, nonce: Bytes): Promise<{ key: string; sig: string }> {
  return { key: b64(key.pub), sig: b64(await key.sign(pairAuthBytes(nonce, key.pub))) };
}

// ---- removing a member, and when hosts were last seen (docs/relay.md
// "Removing a host or a device"; internal/relay/remove.go)

export const dropBytes = (sys: string, by: Uint8Array, at: number, members: Uint8Array[]) => authBytes("dun-relay-drop-v1\n", utf8(sys), by, u64(at), ...members);

export const seenBytes = (sys: string, key: Uint8Array, at: number, mailboxes: string[]) => authBytes("dun-relay-seen-v1\n", utf8(sys), key, u64(at), ...mailboxes.map((m) => utf8(m)));

/**
 * Tells the relay the system removed members (their Ed25519 keys): on an
 * invite-only relay they leave the system's admission and a removed host's
 * link closes now; an open relay keeps no systems ({open: true}).
 */
export async function drop(relay: string, sys: string, key: SignKey, members: Uint8Array[]): Promise<{ open: boolean; dropped: number }> {
  const at = Date.now();
  const sig = await key.sign(dropBytes(sys, key.pub, at, members));
  const j = await post(relay, "/relay/drop", { sys, by: b64(key.pub), members: members.map(b64), at, sig: b64(sig) });
  return { open: j.open === true, dropped: Number(j.dropped) || 0 };
}

/** A host's mailbox as the relay saw it (times in ms since the epoch). */
export interface SeenHost {
  online: boolean;
  /** Online: connected since. */
  since?: number;
  /** Offline: last seen; absent when not since the relay started. */
  seen?: number;
  /** Its system dropped it at the relay then. */
  removed?: number;
}

/** When the relay last saw each mailbox's host; signed on an invite-only relay (key: a member's). */
export async function seen(relay: string, sys: string, mailboxes: string[], key?: SignKey): Promise<{ started: number; hosts: Record<string, SeenHost> }> {
  const body: Record<string, unknown> = { mailboxes };
  if (key) {
    const at = Date.now();
    Object.assign(body, { sys, key: b64(key.pub), at, sig: b64(await key.sign(seenBytes(sys, key.pub, at, mailboxes))) });
  }
  const j = await post(relay, "/relay/seen", body);
  return { started: Number(j.started) || 0, hosts: j.hosts ?? {} };
}
