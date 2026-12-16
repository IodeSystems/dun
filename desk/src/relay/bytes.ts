// Bytes and the WebCrypto primitives the relay's protocols are built from
// (docs/relay.md): SHA-256, HMAC, AES-256-GCM, X25519, Ed25519. No crypto
// is invented here; these only call WebCrypto (or @noble/curves where a
// browser's WebCrypto lacks a curve: devkey.ts says when).

export type Bytes = Uint8Array<ArrayBuffer>;

export const enc = new TextEncoder();
export const dec = new TextDecoder();
export const subtle = globalThis.crypto.subtle;

export function bytes(n: number): Bytes {
  return new Uint8Array(new ArrayBuffer(n));
}

/** A copy of b on its own ArrayBuffer (WebCrypto wants plain buffers). */
export function own(b: Uint8Array): Bytes {
  const out = bytes(b.length);
  out.set(b);
  return out;
}

export function utf8(s: string): Bytes {
  return own(enc.encode(s));
}

export function concat(...parts: Uint8Array[]): Bytes {
  const out = bytes(parts.reduce((n, p) => n + p.length, 0));
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.length;
  }
  return out;
}

export function hex(b: Uint8Array): string {
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

export function fromHex(s: string): Bytes {
  if (s.length % 2) throw new Error("odd hex");
  const out = bytes(s.length / 2);
  for (let i = 0; i < out.length; i++) {
    const v = parseInt(s.slice(i * 2, i * 2 + 2), 16);
    if (Number.isNaN(v)) throw new Error("bad hex");
    out[i] = v;
  }
  return out;
}

/** Standard base64, as Go's encoding/json writes []byte. */
export function b64(b: Uint8Array): string {
  let s = "";
  for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000));
  return btoa(s);
}

export function fromB64(s: string): Bytes {
  const bin = atob(s);
  const out = bytes(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export function b64url(b: Uint8Array): string {
  return b64(b).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function fromB64url(s: string): Bytes {
  return fromB64(s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4));
}

export function u32(n: number): Bytes {
  const b = bytes(4);
  new DataView(b.buffer).setUint32(0, n);
  return b;
}

export function u64(n: number | bigint): Bytes {
  const b = bytes(8);
  new DataView(b.buffer).setBigUint64(0, BigInt(n));
  return b;
}

export function readU32(b: Uint8Array, off: number): number {
  return new DataView(b.buffer, b.byteOffset, b.byteLength).getUint32(off);
}

export function readU64(b: Uint8Array, off: number): number {
  const v = new DataView(b.buffer, b.byteOffset, b.byteLength).getBigUint64(off);
  if (v > BigInt(Number.MAX_SAFE_INTEGER)) throw new Error("a counter past 2^53");
  return Number(v);
}

/** Constant-time equality of two byte strings (by length first). */
export function equal(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  let d = 0;
  for (let i = 0; i < a.length; i++) d |= a[i] ^ b[i];
  return d === 0;
}

export function random(n: number): Bytes {
  const b = bytes(n);
  crypto.getRandomValues(b);
  return b;
}

export async function sha256(...parts: Uint8Array[]): Promise<Bytes> {
  return new Uint8Array(await subtle.digest("SHA-256", concat(...parts)));
}

export async function hmac(key: Uint8Array, ...parts: Uint8Array[]): Promise<Bytes> {
  const k = await subtle.importKey("raw", own(key), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return new Uint8Array(await subtle.sign("HMAC", k, concat(...parts)));
}

/** HKDF-Expand (RFC 5869) for up to 32 bytes: T(1) = HMAC(prk, info || 1). */
export async function hkdfExpand32(prk: Uint8Array, info: string): Promise<Bytes> {
  return hmac(prk, utf8(info), Uint8Array.of(1));
}

/** HKDF (extract and expand) with SHA-256, n bytes. */
export async function hkdf(ikm: Uint8Array, salt: Uint8Array, info: Uint8Array, n: number): Promise<Bytes> {
  const k = await subtle.importKey("raw", own(ikm), "HKDF", false, ["deriveBits"]);
  return new Uint8Array(await subtle.deriveBits({ name: "HKDF", hash: "SHA-256", salt: own(salt), info: own(info) }, k, n * 8));
}

export async function aesKey(raw: Uint8Array): Promise<CryptoKey> {
  return subtle.importKey("raw", own(raw), { name: "AES-GCM" }, false, ["encrypt", "decrypt"]);
}

export async function seal(key: CryptoKey, iv: Uint8Array, ad: Uint8Array, p: Uint8Array): Promise<Bytes> {
  return new Uint8Array(await subtle.encrypt({ name: "AES-GCM", iv: own(iv), additionalData: own(ad), tagLength: 128 }, key, own(p)));
}

/** Decrypts, or throws. */
export async function open(key: CryptoKey, iv: Uint8Array, ad: Uint8Array, c: Uint8Array): Promise<Bytes> {
  return new Uint8Array(await subtle.decrypt({ name: "AES-GCM", iv: own(iv), additionalData: own(ad), tagLength: 128 }, key, own(c)));
}

/** A 12-byte nonce: 4 zero bytes and n big-endian (Noise's AESGCM, and the pairing channel). */
export function nonce(n: number | bigint): Bytes {
  return concat(bytes(4), u64(n));
}
