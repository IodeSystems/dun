// The split key's ceremony, the device's half (agentkit trust/keypart's
// protocol, docs/trust.md; docs/dun-acp.md "Split-key signing"): the key
// is FROST-ED25519-SHA512-v1, 2-of-3, part 1 on the system's primary host,
// part 2 this device's, part 3 the backup. A host begins a ceremony and
// shows what it signs; the device recomputes the challenge (it binds the
// message, the comment, dun's ref and the host's commitment), taps the
// passkey over it once, and signs its FROST round. The ceremony's calls go
// through the device's tunnel to the primary (/_sys/keypart/…, hostlink).
//
// No crypto is invented here: FROST is @noble/curves' (RFC 9591), the
// hashes WebCrypto's.

import { ed25519, ed25519_FROST as F } from "@noble/curves/ed25519.js";
import { b64, b64url, concat, equal, fromB64, fromB64url, hkdf, own, random, sha256, utf8, type Bytes } from "./bytes";

/** The challenge's domain (keypart's ceremony.go). */
const DOMAIN = "agentkit keypart v1\x00";

/** The three parts' FROST identifiers: 1 the host, 2 the device, 3 the backup. */
export const IDS = [1, 2, 3].map((n) => F.Identifier.fromNumber(n));

/** keypart.Commitment: a signer's round-one commitment (base64 points). */
export interface Commitment {
  id: number;
  hiding: string;
  binding: string;
}

/** keypart.Public, as JSON. */
export interface PublicJSON {
  commitments: string[];
  verifying: Record<string, string>;
  minisign_id: string;
}

/** keypart.BeginOut: a ceremony begun (bytes base64). */
export interface BeginOut {
  ceremony: string;
  kind: "run" | "proposal" | "sign" | "keys" | "draft" | "proof";
  request?: string;
  key_id: string;
  minisign_id: string;
  public: PublicJSON;
  domain?: string;
  canon?: string;
  message: string;
  comment?: string;
  ref?: string;
  rounds: number;
  commitment: Commitment;
  assertion: { publicKey: Record<string, any> };
  challenge_nonce: string;
  expires: string;
}

/** keypart.RoundOut */
export interface RoundOut {
  state: "next" | "approved" | "signed" | "published" | "tested" | "drafted";
  signature?: string;
  commitment?: Commitment;
  notice?: string;
}

/** A part of the split key: its number and its 32-byte share. */
export interface Part {
  n: 2 | 3;
  share: Uint8Array;
}

/**
 * The WebAuthn challenge a ceremony's tap signs (keypart's Challenge):
 * SHA-256(domain ‖ ceremony ‖ 0 ‖ kind ‖ 0 ‖ SHA-256(message) ‖
 * SHA-256(comment) ‖ SHA-256(ref) ‖ hiding ‖ binding ‖ challenge_nonce),
 * an empty comment or ref hashing as SHA-256("").
 */
export async function challengePreimage(out: BeginOut): Promise<Bytes> {
  return concat(
    utf8(DOMAIN),
    utf8(out.ceremony),
    new Uint8Array([0]),
    utf8(out.kind),
    new Uint8Array([0]),
    await sha256(fromB64(out.message)),
    await sha256(utf8(out.comment ?? "")),
    await sha256(utf8(out.ref ?? "")),
    fromB64(out.commitment.hiding),
    fromB64(out.commitment.binding),
    fromB64(out.challenge_nonce),
  );
}

export async function challengeOf(out: BeginOut): Promise<Bytes> {
  return sha256(await challengePreimage(out));
}

/** The PRF salt a sealed part opens with: SHA-256("trust part 2 v1"). */
export const prfSalt = () => sha256(utf8("trust part 2 v1"));

/** keypart's FrostPublic from its JSON. */
export function publicOf(j: PublicJSON) {
  const verifyingShares: Record<string, Uint8Array<ArrayBuffer>> = {};
  for (const [k, v] of Object.entries(j.verifying)) verifyingShares[IDS[Number(k) - 1]] = fromB64(v);
  return { signers: { min: 2, max: 3 }, commitments: j.commitments.map(fromB64), verifyingShares };
}

/** A split dealt on this device (Split, mode generate): the public package, part 1 for the host, parts 2 and 3. */
export function deal(): { public: PublicJSON; part1: Bytes; parts: [Part, Part] } {
  const d = F.trustedDealer({ min: 2, max: 3 }, IDS);
  const verifying: Record<string, string> = {};
  IDS.forEach((id, i) => (verifying[String(i + 1)] = b64(d.public.verifyingShares[id])));
  const mid = Array.from(random(8), (x) => x.toString(16).padStart(2, "0"))
    .join("")
    .toUpperCase();
  const sh = (i: number) => own(d.secretShares[IDS[i - 1]].signingShare);
  return {
    public: { commitments: d.public.commitments.map(b64), verifying, minisign_id: mid },
    part1: sh(1),
    parts: [
      { n: 2, share: sh(2) },
      { n: 3, share: sh(3) },
    ],
  };
}

/** Checks part against the public package (its verifying share). */
export function checkPart(part: Part, pub: PublicJSON): void {
  F.validateSecret({ identifier: IDS[part.n - 1], signingShare: own(part.share) }, publicOf(pub));
}

/**
 * The device's share of one FROST round over msg, with the host's
 * commitment: fresh nonces (nonces given: a test's vectors), the list the
 * host's and ours.
 */
export function signRound(part: Part, pub: PublicJSON, host: Commitment, msg: Uint8Array, nonces?: { hiding: Uint8Array; binding: Uint8Array }) {
  const secret = { identifier: IDS[part.n - 1], signingShare: own(part.share) };
  const p = publicOf(pub);
  let mine: { nonces: { hiding: Uint8Array<ArrayBuffer>; binding: Uint8Array<ArrayBuffer> }; commitments: { identifier: string; hiding: Uint8Array<ArrayBuffer>; binding: Uint8Array<ArrayBuffer> } };
  if (nonces) {
    const P = (k: Uint8Array) => own(ed25519.Point.BASE.multiply(F.utils.Fn.fromBytes(k)).toBytes());
    mine = { nonces: { hiding: own(nonces.hiding), binding: own(nonces.binding) }, commitments: { identifier: secret.identifier, hiding: P(nonces.hiding), binding: P(nonces.binding) } };
  } else {
    mine = F.commit(secret);
  }
  const list = [{ identifier: IDS[host.id - 1], hiding: fromB64(host.hiding), binding: fromB64(host.binding) }, mine.commitments].sort((a, b) => IDS.indexOf(a.identifier) - IDS.indexOf(b.identifier));
  const share = F.signShare(secret, p, mine.nonces, list, own(msg));
  secret.signingShare.fill(0);
  return { commitment: { id: part.n, hiding: b64(mine.commitments.hiding), binding: b64(mine.commitments.binding) } as Commitment, share: own(share) };
}

/**
 * The assertion as Unlock takes it: WebAuthn's JSON form (base64url), with
 * the PRF results REMOVED (the PRF output never leaves the device). The
 * userHandle goes as the passkey gave it: the device's key, which the host
 * registered it with (keypart's Passkey.UserID).
 */
export function forUnlock(c: { id: string; rawId: string; type: string; response: Record<string, string> }): any {
  const response: Record<string, string> = {};
  for (const k of ["clientDataJSON", "authenticatorData", "signature", "userHandle"]) if (c.response[k]) response[k] = c.response[k];
  return { id: c.id, rawId: c.rawId, type: c.type, response, clientExtensionResults: {} };
}

/** The tap: navigator.credentials.get over the ceremony's options, checked to bind what is shown. With prf, the sealed part's PRF output too. */
export async function tap(out: BeginOut, prf = false): Promise<{ assertion: any; prf?: Bytes }> {
  const o = out.assertion.publicKey;
  const want = await challengeOf(out);
  if (!equal(fromB64url(o.challenge), want)) throw new Error("the host asked for a tap over other bytes than it showed: not tapped");
  const pk: PublicKeyCredentialRequestOptions = {
    challenge: own(want),
    rpId: o.rpId,
    allowCredentials: (o.allowCredentials ?? []).map((c: any) => ({ type: "public-key", id: own(fromB64url(c.id)) })),
    userVerification: "required",
    timeout: o.timeout ?? 120_000,
  };
  if (prf) pk.extensions = { prf: { eval: { first: own(await prfSalt()) } } } as any;
  const c = (await navigator.credentials.get({ publicKey: pk })) as PublicKeyCredential | null;
  if (!c) throw new Error("no passkey answered");
  const r = c.response as AuthenticatorAssertionResponse;
  const ext = (c.getClientExtensionResults?.() ?? {}) as any;
  const first = ext.prf?.results?.first;
  return {
    assertion: forUnlock({
      id: c.id,
      rawId: b64url(new Uint8Array(c.rawId)),
      type: c.type,
      response: {
        clientDataJSON: b64url(new Uint8Array(r.clientDataJSON)),
        authenticatorData: b64url(new Uint8Array(r.authenticatorData)),
        signature: b64url(new Uint8Array(r.signature)),
        userHandle: r.userHandle ? b64url(new Uint8Array(r.userHandle)) : "",
      },
    }),
    prf: first ? own(new Uint8Array(first)) : undefined,
  };
}

/** A keypart call at the primary host: route (/unlock, /round, …), keypart's body. */
export type KPCall = (route: string, body?: unknown, method?: "GET" | "POST") => Promise<any>;

/**
 * keypart's routes at a host, through the device's tunnel: POST
 * /_sys/keypart/<route> {method, origin, in}. The origin is this page's,
 * the desk's word: keypart binds it to the tap's own (hostlink).
 */
export function kpCall(h: { name: string; call(path: string, body?: unknown): Promise<{ status: number; body: any }> }): KPCall {
  return async (route, body, method = "POST") => {
    const r = await h.call("/_sys/keypart" + route, { method, origin: location.origin, in: body });
    if (r.status >= 200 && r.status < 300) return r.body;
    throw new Error(r.body?.error || `${h.name} answered ${r.status}`);
  };
}

/** trustkp.Record: an event of the split key, as the host kept it. */
export interface KPRecord {
  at: string;
  kind: string;
  ceremony?: string;
  name?: string;
  key_id?: string;
  request?: string;
  detail?: string;
}

/**
 * Finishes ceremony out: tap (checked), Unlock, then each round with part
 * (from getPart, after the tap: the wrap the tap released opens a sealed
 * copy), verifying round 1's signature before round 2 of a sign. The part
 * is zeroed when done.
 */
export async function finish(
  call: KPCall,
  out: BeginOut,
  getPart: (u: { wrap?: Bytes; wrapNew?: boolean; prf?: Bytes; cred: string }) => Promise<Part>,
  opts: { prf?: boolean; tap?: typeof tap } = {},
): Promise<RoundOut> {
  const t = await (opts.tap ?? tap)(out, opts.prf);
  const u = await call("/unlock", { ceremony: out.ceremony, assertion: t.assertion });
  const part = await getPart({ wrap: u.wrap ? fromB64(u.wrap) : undefined, wrapNew: !!u.wrap_new, prf: t.prf, cred: t.assertion.rawId });
  try {
    checkPart(part, out.public);
    let msg = fromB64(out.message);
    let host = out.commitment;
    for (let round = 1; ; round++) {
      const r = signRound(part, out.public, host, msg);
      const res = (await call("/round", { ceremony: out.ceremony, commitment: r.commitment, share: b64(r.share) })) as RoundOut;
      if (res.state !== "next") return res;
      const sig = fromB64(res.signature ?? "");
      if (!F.verify(sig, msg, fromB64(out.public.commitments[0]))) throw new Error("the host's combined signature does not verify");
      msg = concat(sig, utf8(out.comment ?? ""));
      host = res.commitment!;
      if (round >= 2) throw new Error("a ceremony of more than two rounds");
    }
  } finally {
    part.share.fill(0);
  }
}

// ── part 2 kept on this device, sealed (keypart's device.go = trust's
// device.mjs v1, mode "prf"): key = HKDF-SHA256(PRF output ‖ the host's
// wrap), AES-256-GCM, binding v, mode, key, part and credential in the
// HKDF info and the AAD. The copy alone, the passkey alone or the host
// alone opens nothing. Mode "device" (no PRF) is not offered: a passkey
// without PRF keeps part 2 in the person's password manager instead.

const SEAL = "trust part 2 v1";

/** keypart.DeviceRecord */
export interface DeviceRecord {
  v: 1;
  mode: "prf" | "device";
  key: string; // the minisign key ID
  part: number;
  cred: string; // the passkey's credential id, base64url
  product: string;
  created: string;
  iv: string;
  iv2?: string;
  ct: string;
}

const sealAAD = (r: DeviceRecord) => utf8(JSON.stringify(["trust part 2", { v: r.v, mode: r.mode, key: r.key, part: r.part, cred: r.cred }]));
const sealInfo = (r: DeviceRecord) => utf8(`${SEAL} ${r.mode} key=${r.key} part=${r.part} cred=${r.cred}`);

async function sealKey(r: DeviceRecord, prf: Uint8Array, wrap: Uint8Array): Promise<CryptoKey> {
  if (prf.length < 32) throw new Error("the passkey gave no PRF output");
  if (wrap.length < 32) throw new Error("the host released no wrap");
  const ikm = concat(prf, wrap);
  try {
    const raw = await hkdf(ikm, utf8(SEAL), sealInfo(r), 32);
    const k = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, ["encrypt", "decrypt"]);
    raw.fill(0);
    return k;
  } finally {
    ikm.fill(0);
  }
}

/** Seals part (its key's minisign ID) under the passkey's PRF output and the host's wrap. */
export async function sealPart(part: Part, minisign: string, cred: string, prf: Uint8Array, wrap: Uint8Array, product = "", now = new Date(), iv: Uint8Array = random(12)): Promise<DeviceRecord> {
  const r: DeviceRecord = { v: 1, mode: "prf", key: minisign, part: part.n, cred, product, created: now.toISOString(), iv: "", ct: "" };
  const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv: own(iv), additionalData: sealAAD(r) }, await sealKey(r, prf, wrap), own(part.share));
  r.iv = b64(iv);
  r.ct = b64(new Uint8Array(ct));
  return r;
}

/** Opens a sealed record (mode prf): the part, for one round. */
export async function openPart(r: DeviceRecord, prf: Uint8Array, wrap: Uint8Array): Promise<Part> {
  if (r.v !== 1 || r.mode !== "prf" || (r.part !== 2 && r.part !== 3)) throw new Error("this device's copy of the part is in a form the desk does not open: forget it and keep it again");
  try {
    const pt = await crypto.subtle.decrypt({ name: "AES-GCM", iv: fromB64(r.iv), additionalData: sealAAD(r) }, await sealKey(r, prf, wrap), fromB64(r.ct));
    return { n: r.part, share: new Uint8Array(pt) };
  } catch (e) {
    if (/no PRF|no wrap/.test((e as Error).message)) throw e;
    throw new Error(`this device's copy of part ${r.part} (key ${r.key}) does not open: another passkey, or the host forgot its wrap. Forget it here and fill the part from your backup`);
  }
}

const KEPT = "dun.keypart.part.";

/** This device's sealed copy for key minisign (null: none). */
export function keptPart(minisign: string): DeviceRecord | null {
  try {
    return JSON.parse(localStorage.getItem(KEPT + minisign) ?? "null");
  } catch {
    return null;
  }
}

export const keepPart = (r: DeviceRecord) => localStorage.setItem(KEPT + r.key, JSON.stringify(r));
export const forgetPart = (minisign: string) => localStorage.removeItem(KEPT + minisign);

// ── a part as text (keypart's WritePart = trust's trust-part-v1.): what
// the person keeps part 3 as, in a password manager, a file, or on paper.

const PART_PREFIX = "trust-part-v1.";

export function partText(minisign: string, part: Part): string {
  return PART_PREFIX + b64url(utf8(JSON.stringify({ v: 1, key: minisign, part: part.n, share: b64(part.share) })));
}

export function parsePart(text: string): { key: string; part: Part } {
  const t = text.trim();
  if (!t.startsWith(PART_PREFIX)) throw new Error("this is not a part of a split key (it starts trust-part-v1.)");
  let j: any;
  try {
    j = JSON.parse(new TextDecoder().decode(fromB64url(t.slice(PART_PREFIX.length))));
  } catch {
    throw new Error("this part's text is damaged");
  }
  if (j?.v !== 1 || (j.part !== 2 && j.part !== 3) || typeof j.key !== "string" || typeof j.share !== "string") throw new Error("this part's text is damaged");
  return { key: j.key, part: { n: j.part, share: fromB64(j.share) } };
}

/** The trust key ID of a split key's public package: "ed25519:" + hex(SHA-256(group)[:8]). */
export async function keyIdOf(pub: PublicJSON): Promise<string> {
  const h = await sha256(fromB64(pub.commitments[0]));
  return "ed25519:" + Array.from(h.slice(0, 8), (x) => x.toString(16).padStart(2, "0")).join("");
}
