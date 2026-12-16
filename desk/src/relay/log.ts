// The membership log's bytes and shapes, the desk's side (docs/relay.md
// "A system's membership: the signed log", "The bytes", "The desk's
// calls"). internal/acpsys is the hosts' side; vectors.json (made by Go)
// checks the encoding. The desk does not fold the log: the hosts it
// reaches (over a tunnel to a key it knows) say what the system is
// (GET /_sys/state). It signs what it asked for, after checking the bytes
// say so, and carries copies of the log between hosts (/_sys/gossip).

import { b64, concat, equal, fromB64, sha256, u32, u64, utf8, type Bytes } from "./bytes";
import type { SignKey } from "./devkey";

/** acpsys.Change as JSON carries it: bytes in standard base64. */
export interface Change {
  system: string;
  parents?: string[];
  op: "create" | "add" | "remove" | "rename" | "set" | "offer" | "withdraw" | "ack";
  kind?: "device" | "host";
  key?: string;
  dh?: string;
  name?: string;
  sysname?: string;
  subject?: string;
  value?: string;
  at: number;
  by: string;
  sig: string;
  approvals?: { method: string; proof?: string; host: string; sig: string }[];
}

/** acpsys.LogCopy: a checkpoint (opaque to the desk) and the entries after it. */
export interface LogCopy {
  checkpoint?: { heads?: string[]; seq?: number; [k: string]: unknown };
  entries?: Change[];
}

const CHANGE_LABEL = "dun-system-change-v2\n";

const field = (p: Uint8Array) => concat(u32(p.length), p);
const b = (s: string | undefined) => (s ? fromB64(s) : new Uint8Array(0));

function cmp(x: Uint8Array, y: Uint8Array): number {
  for (let i = 0; i < Math.min(x.length, y.length); i++) if (x[i] !== y[i]) return x[i] - y[i];
  return x.length - y.length;
}

/** The parents sorted and unique, as acpsys.sortedUnique. */
export function sortParents(ps: string[] = []): string[] {
  const bs = ps.map(fromB64).sort(cmp);
  return bs.filter((x, i) => i === 0 || !equal(x, bs[i - 1])).map(b64);
}

/** What a change's signer signs (acpsys Change.SignedBytes): parents sorted. */
export function changeSignedBytes(c: Omit<Change, "sig" | "approvals">): Bytes {
  const ps = sortParents(c.parents);
  return concat(
    utf8(CHANGE_LABEL),
    field(b(c.system)),
    field(u64(ps.length)),
    ...ps.map((p) => field(fromB64(p))),
    field(utf8(c.op)),
    field(utf8(c.kind ?? "")),
    field(b(c.key)),
    field(b(c.dh)),
    field(utf8(c.name ?? "")),
    field(utf8(c.sysname ?? "")),
    field(utf8(c.subject ?? "")),
    field(b(c.value)),
    field(u64(c.at)),
    field(b(c.by)),
  );
}

/** A change's hash: SHA-256 of its signed bytes and its signature. */
export async function changeHash(c: Change): Promise<Bytes> {
  return sha256(changeSignedBytes(c), b(c.sig));
}

/** Signs c as k (by is k's key; parents sorted). */
export async function signChange(c: Omit<Change, "sig" | "by" | "approvals">, k: SignKey): Promise<Change> {
  const full = { ...c, parents: c.parents?.length ? sortParents(c.parents) : undefined, by: b64(k.pub) };
  if (!full.parents) delete full.parents;
  return { ...full, sig: b64(await k.sign(changeSignedBytes(full))) };
}

/** The first entry of a new system: its id and name, and this device as its first. */
export async function createChange(system: Bytes, sysName: string, deviceName: string, k: SignKey, dh: Uint8Array, at = Date.now()): Promise<Change> {
  return signChange({ system: b64(system), op: "create", kind: "device", key: b64(k.pub), dh: b64(dh), name: deviceName, sysname: sysName, at }, k);
}

/** The heads of a copy: its entries no other entry of it follows, else its checkpoint's heads. */
export async function headsOf(log: LogCopy): Promise<string[]> {
  const es = log.entries ?? [];
  const followed = new Set<string>();
  for (const e of es) for (const p of e.parents ?? []) followed.add(p);
  const out: string[] = [];
  for (const e of es) {
    const h = b64(await changeHash(e));
    if (!followed.has(h)) out.push(h);
  }
  if (!out.length) return [...(log.checkpoint?.heads ?? [])];
  return sortParents(out);
}

/** A member's change after the copy's heads, signed by k (a system's first host, added at pairing). */
export async function nextChange(log: LogCopy, c: Omit<Change, "sig" | "by" | "approvals" | "parents" | "system">, k: SignKey): Promise<Change> {
  const sys = log.entries?.[0]?.system ?? (log.checkpoint as { state?: { ID?: string } } | undefined)?.state?.ID; // LogState has no JSON tags
  if (!sys) throw new Error("the log names no system");
  return signChange({ ...c, system: sys, parents: await headsOf(log) }, k);
}

/** What the desk asked a host to draft (POST /_sys/draft), bytes as base64. */
export interface Ask {
  op: "add" | "remove" | "rename" | "set" | "offer" | "withdraw";
  kind?: "device" | "host";
  key?: string;
  dh?: string;
  name?: string;
  subject?: string;
  value?: string;
}

/**
 * Whether a host's draft says what the desk asked, and is this device's
 * to sign: its signed bytes are the change's, the change is the asked op
 * on the asked member or subject, of this system, by this device. A host
 * fills in the parents, the clock and (for a removal or a rename) the
 * member's kind and name; everything the desk gave must come back as given.
 */
export function draftSays(d: { change: Change; signed_bytes: string }, ask: Ask, system: string, me: Uint8Array): string | null {
  const c = d.change;
  if (!equal(fromB64(d.signed_bytes), changeSignedBytes(c))) return "its signed bytes are not the change it shows";
  if (c.system !== system) return "it is for another system";
  if (!equal(b(c.by), me)) return "it is not signed by this device";
  if (c.op !== ask.op) return `it is a ${c.op}, not a ${ask.op}`;
  for (const k of ["kind", "key", "dh", "name", "subject", "value"] as const) {
    const want = ask[k];
    if (want !== undefined && (c[k] ?? "") !== want) return `its ${k} is not the one asked for`;
  }
  if (ask.key === undefined && c.key) return "it names a member the desk did not";
  if (ask.subject === undefined && c.subject) return "it names a subject the desk did not";
  if (!c.parents?.length) return "it follows nothing";
  if (Math.abs(c.at - Date.now()) > 24 * 3600_000) return "its clock is a day away from this device's";
  return null;
}

/** The value of a setting as text ("" when not set). */
export function settingText(v: string | undefined): string {
  if (!v) return "";
  try {
    return new TextDecoder().decode(fromB64(v));
  } catch {
    return "";
  }
}

/** A setting's value for a draft: text as base64. */
export const textValue = (s: string) => b64(utf8(s));
