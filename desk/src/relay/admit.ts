// An invite-only relay's admission (docs/relay.md "Invite-only relays";
// the relay's side is internal/relay/admit.go). A device redeems an invite
// for its system, signing with its own key; it then vouches for each host
// and device it adds, so they need no invite of their own; and it proves
// it is a member (by signing the relay's nonce) to open a pairing code.
// The relay learns the system's relay id and its members' keys; never a
// name or the list.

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

/** Checks an invite without spending it. */
export async function checkInvite(relay: string, invite: string): Promise<void> {
  await post(relay, "/relay/redeem", { invite, check: true });
}

/** Redeems invite for the system sys (its relay id), as this device; members are the system's other keys (an existing system's hosts and devices). */
export async function redeem(relay: string, invite: string, sys: string, key: SignKey, members: Uint8Array[] = []): Promise<void> {
  const at = Date.now();
  const sig = await key.sign(redeemBytes(invite, sys, key.pub, at, members));
  await post(relay, "/relay/redeem", { invite: normalizeInvite(invite).toLowerCase(), sys, key: b64(key.pub), members: members.map(b64), at, sig: b64(sig) });
}

/** Admits new members of this device's system (a host or device it is adding). */
export async function vouch(relay: string, sys: string, key: SignKey, members: Uint8Array[]): Promise<void> {
  const at = Date.now();
  const sig = await key.sign(vouchBytes(sys, key.pub, at, members));
  await post(relay, "/relay/vouch", { sys, by: b64(key.pub), members: members.map(b64), at, sig: b64(sig) });
}

/** Whether the relay admits sys: {invite: false} on an open relay. */
export async function admission(relay: string, sys: string): Promise<{ invite: boolean; admitted: boolean; revoked?: boolean }> {
  const r = await fetch(new URL("/relay/admitted?sys=" + sys, relay), { cache: "no-store" });
  if (r.status === 404) return { invite: false, admitted: true }; // a relay from before invites
  if (!r.ok) throw new Error(`the relay answered ${r.status}`);
  return r.json();
}

/** A member's answer to the relay's pairing nonce. */
export async function pairAuth(key: SignKey, nonce: Bytes): Promise<{ key: string; sig: string }> {
  return { key: b64(key.pub), sig: b64(await key.sign(pairAuthBytes(nonce, key.pub))) };
}
