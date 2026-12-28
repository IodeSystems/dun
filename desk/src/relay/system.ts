// The system (docs/relay.md "The app, hostless, and adding hosts"): a
// hash-chained list of entries naming a person's devices and hosts, each
// signed (Ed25519) by a device already in it, the first by itself; hosts
// attest the changes whose TOTP code they checked. internal/acpsys is the
// host's side; the signed bytes are the same fixed encoding (vectors.json).
// Also TOTP (RFC 6238) for the app's own setup, and pairing codes.

import { b64, bytes, concat, equal, fromB64, hex, random, sha256, subtle, u32, u64, utf8, type Bytes } from "./bytes";
import { verify, type SignKey } from "./devkey";
import { WORDS } from "./words";

export interface Attestation {
  host: string; // base64, the host's Ed25519 key
  sig: string;
}

/** An entry as JSON carries it (internal/acpsys.Entry): bytes in standard base64. */
export interface Entry {
  system: string;
  seq: number;
  prev?: string;
  op: "create" | "add" | "remove";
  kind: "device" | "host";
  key: string;
  dh: string;
  name: string;
  sysname?: string;
  at: number;
  by: string;
  sig: string;
  att?: Attestation[];
}

export interface Member {
  kind: "device" | "host";
  key: Bytes;
  dh: Bytes;
  name: string;
}

export interface SystemState {
  id: Bytes;
  name: string;
  members: Member[];
  head: Bytes;
  len: number;
}

const ENTRY_LABEL = "dun-system-entry-v1\n";
const ATTEST_LABEL = "dun-system-attest-v1\n";

const b = (s: string | undefined) => (s ? fromB64(s) : bytes(0));

/** What an entry's signature signs (internal/acpsys signedBytes). */
export function signedBytes(e: Omit<Entry, "sig" | "att">): Bytes {
  const field = (p: Uint8Array) => concat(u32(p.length), p);
  return concat(
    utf8(ENTRY_LABEL),
    field(b(e.system)),
    field(u64(e.seq)),
    field(b(e.prev)),
    field(utf8(e.op)),
    field(utf8(e.kind)),
    field(b(e.key)),
    field(b(e.dh)),
    field(utf8(e.name)),
    field(utf8(e.sysname ?? "")),
    field(u64(e.at)),
    field(b(e.by)),
  );
}

export async function entryHash(e: Entry): Promise<Bytes> {
  return sha256(signedBytes(e), b(e.sig));
}

/** Signs a new entry as the device whose key is k. */
export async function signEntry(e: Omit<Entry, "sig" | "by">, k: SignKey): Promise<Entry> {
  const full = { ...e, by: b64(k.pub) };
  return { ...full, sig: b64(await k.sign(signedBytes(full))) };
}

const NAME = /^[^\x00-\x1f\x7f]{1,64}$/u;

function nameOK(s: string): boolean {
  return NAME.test(s);
}

async function attested(e: Entry, before: SystemState | null, after: SystemState): Promise<boolean> {
  const h = await entryHash(e);
  for (const a of e.att ?? []) {
    const k = fromB64(a.host);
    const isHost = (s: SystemState | null) => s?.members.some((m) => m.kind === "host" && equal(m.key, k));
    if (!isHost(after) && !isHost(before)) continue;
    if (await verify(k, concat(utf8(ATTEST_LABEL), h), fromB64(a.sig))) return true;
  }
  return false;
}

/** Applies e after s (null: e is the first), checking its signature and change. */
export async function apply(s: SystemState | null, e: Entry): Promise<SystemState> {
  const key = b(e.key), dh = b(e.dh), by = b(e.by), sig = b(e.sig);
  if (key.length !== 32 || dh.length !== 32 || by.length !== 32 || sig.length !== 64) throw new Error(`entry ${e.seq}: a key or signature has the wrong length`);
  if (!nameOK(e.name)) throw new Error(`entry ${e.seq}: a name is 1 to 64 printable characters`);
  if (!(await verify(by, signedBytes(e), sig))) throw new Error(`entry ${e.seq}: a signature does not verify`);
  const hash = await entryHash(e);
  if (!s) {
    if (e.seq !== 0 || b(e.prev).length || e.op !== "create" || e.kind !== "device" || !equal(by, key) || b(e.system).length !== 16 || !nameOK(e.sysname ?? ""))
      throw new Error("entry 0: the first entry creates the system with its first device, self-signed");
    return { id: b(e.system), name: e.sysname!, members: [{ kind: "device", key, dh, name: e.name }], head: hash, len: 1 };
  }
  if (e.seq !== s.len || !equal(b(e.prev), s.head) || !equal(b(e.system), s.id) || e.sysname) throw new Error(`entry ${e.seq}: does not follow the one before it`);
  if (!s.members.some((m) => m.kind === "device" && equal(m.key, by))) throw new Error(`entry ${e.seq}: not signed by a device of the system`);
  let members = [...s.members];
  if (e.op === "add") {
    if (members.some((m) => equal(m.key, key) || equal(m.dh, dh))) throw new Error(`entry ${e.seq}: a member already`);
    members.push({ kind: e.kind, key, dh, name: e.name });
  } else if (e.op === "remove") {
    if (!members.some((m) => equal(m.key, key) && m.kind === e.kind && equal(m.dh, dh))) throw new Error(`entry ${e.seq}: no such member`);
    members = members.filter((m) => !equal(m.key, key));
    if (!members.some((m) => m.kind === "device")) throw new Error(`entry ${e.seq}: a system keeps at least one device`);
  } else throw new Error(`entry ${e.seq}: op ${e.op}`);
  return { ...s, members, head: hash, len: s.len + 1 };
}

/** Checks a whole list (every entry but the first and the last `unattested` attested by a host). */
export async function verifyList(entries: Entry[], unattested = 0): Promise<SystemState> {
  if (!entries.length) throw new Error("an empty list");
  let s: SystemState | null = null;
  for (let i = 0; i < entries.length; i++) {
    const n: SystemState = await apply(s, entries[i]);
    if (i > 0 && i < entries.length - unattested && !(await attested(entries[i], s, n))) throw new Error(`entry ${i}: not attested by a host of the system`);
    s = n;
  }
  return s!;
}

/** The first entry: a new system and this device. */
export async function genesis(sysName: string, deviceName: string, k: SignKey, dh: Uint8Array): Promise<Entry> {
  return signEntry({ system: b64(random(16)), seq: 0, op: "create", kind: "device", key: b64(k.pub), dh: b64(dh), name: deviceName, sysname: sysName, at: Date.now() }, k);
}

/** The next entry after entries (unsigned fields). */
export async function nextEntry(entries: Entry[], op: "add" | "remove", m: { kind: "device" | "host"; key: Uint8Array; dh: Uint8Array; name: string }, k: SignKey): Promise<Entry> {
  const last = entries[entries.length - 1];
  return signEntry({ system: last.system, seq: entries.length, prev: b64(await entryHash(last)), op, kind: m.kind, key: b64(m.key), dh: b64(m.dh), name: m.name, at: Date.now() }, k);
}

/** A host's mailbox on the relay (internal/acpsys.MailboxID). */
export async function mailboxID(signPub: Uint8Array): Promise<string> {
  return hex((await sha256(utf8("dun-mailbox-v1\n"), signPub)).subarray(0, 16));
}

/**
 * A member's key as the person compares it on two screens: its id's
 * (mailboxID, acpsys.HostID) first 16 hex, in fours. A joining device
 * shows its own; the device approving it shows the arrival's
 * (docs/relay.md "Joining a device: who sends what").
 */
export async function keyPrint(signPub: Uint8Array): Promise<string> {
  return (await mailboxID(signPub)).slice(0, 16).replace(/(.{4})(?!$)/g, "$1 ");
}

/** The id an invite-only relay knows a system by (internal/acpsys.RelaySystemID); `system` is the entries' base64 system id. */
export async function relaySystemID(system: string): Promise<string> {
  return hex((await sha256(utf8("dun-relay-system-v1\n"), fromB64(system))).subarray(0, 16));
}

// ---- TOTP (RFC 6238: HMAC-SHA1, 6 digits, 30 seconds)

const B32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

export function base32(b: Uint8Array): string {
  let bits = 0, v = 0, out = "";
  for (const x of b) {
    v = (v << 8) | x;
    bits += 8;
    while (bits >= 5) {
      out += B32[(v >>> (bits - 5)) & 31];
      bits -= 5;
    }
  }
  if (bits > 0) out += B32[(v << (5 - bits)) & 31];
  return out;
}

export function fromBase32(s: string): Bytes {
  const clean = s.toUpperCase().replace(/[\s=]/g, "");
  const out: number[] = [];
  let bits = 0, v = 0;
  for (const c of clean) {
    const i = B32.indexOf(c);
    if (i < 0) throw new Error("not base32");
    v = (v << 5) | i;
    bits += 5;
    if (bits >= 8) {
      out.push((v >>> (bits - 8)) & 255);
      bits -= 8;
    }
  }
  return Uint8Array.from(out) as Bytes;
}

export function newTOTPSecret(): Bytes {
  return random(20);
}

export async function hotp(secret: Uint8Array, counter: number): Promise<string> {
  const k = await subtle.importKey("raw", new Uint8Array(secret), { name: "HMAC", hash: "SHA-1" }, false, ["sign"]);
  const sum = new Uint8Array(await subtle.sign("HMAC", k, u64(counter)));
  const off = sum[sum.length - 1] & 15;
  const v = ((sum[off] & 0x7f) << 24) | (sum[off + 1] << 16) | (sum[off + 2] << 8) | sum[off + 3];
  return String(v % 1_000_000).padStart(6, "0");
}

export const totpCounter = (unixSeconds: number) => Math.floor(unixSeconds / 30);

/** Whether code is right now (one step either side), for the app's setup check only: hosts are the ones that enforce. */
export async function checkTOTP(secret: Uint8Array, code: string, now = Date.now()): Promise<boolean> {
  const c = totpCounter(now / 1000);
  const want = code.replace(/\s/g, "");
  let ok = false;
  for (const d of [-1, 0, 1]) if ((await hotp(secret, c + d)) === want) ok = true;
  return ok;
}

export function otpauthURI(system: string, secret: Uint8Array): string {
  return `otpauth://totp/${encodeURIComponent("dun:" + system)}?secret=${base32(secret)}&issuer=dun&algorithm=SHA1&digits=6&period=30`;
}

// ---- pairing codes: a nameplate and three words

export function newWords(): string[] {
  const r = random(3);
  return Array.from(r, (x) => WORDS[x]); // 256 words: one byte each, uniform
}

export function formatCode(nameplate: number, words: string[]): string {
  return [String(nameplate), ...words].join("-");
}

/** A typed code, normalised, or null. */
export function parseCode(s: string): { nameplate: number; words: string[]; code: string } | null {
  const parts = s.trim().toLowerCase().split(/[\s-]+/).filter(Boolean);
  if (parts.length !== 4 || !/^[0-9]+$/.test(parts[0])) return null;
  const n = Number(parts[0]);
  if (n < 1 || n > 1 << 20) return null;
  const words = parts.slice(1);
  if (!words.every((w) => WORDS.includes(w))) return null;
  return { nameplate: n, words, code: formatCode(n, words) };
}
