// A device's keys (docs/relay.md "Parts"): an Ed25519 key that signs the
// system's entries, and an X25519 key that is the device's Noise static
// key. Both are made in WebCrypto as non-extractable, so the page's own
// script cannot read the private halves, and kept in IndexedDB as
// CryptoKey objects.
//
// Where a browser's WebCrypto lacks Ed25519 or X25519 (Chrome before 137
// and 133, Firefox before 129 and 130, Safari before 17), the keys are made
// with @noble/curves instead and kept as raw bytes: extractable, readable
// by the page. The app says so (DeviceKeys.extractable).

import { ed25519, x25519 } from "@noble/curves/ed25519.js";
import { concat, fromHex, own, random, subtle, type Bytes } from "./bytes";

export interface DHKey {
  pub: Bytes;
  /** X25519 with peer's public key; throws on an all-zero result. */
  dh(peer: Uint8Array): Promise<Bytes>;
}

export interface SignKey {
  pub: Bytes;
  sign(msg: Uint8Array): Promise<Bytes>;
}

/** What IndexedDB keeps: CryptoKeys, or raw bytes where WebCrypto could not. */
export interface StoredKeys {
  sign: { priv: CryptoKey | Bytes; pub: Bytes };
  dh: { priv: CryptoKey | Bytes; pub: Bytes };
}

export interface DeviceKeys {
  sign: SignKey;
  dh: DHKey;
  /** The private keys are readable by the page (no WebCrypto support). */
  extractable: boolean;
}

function zero(b: Uint8Array): boolean {
  let d = 0;
  for (const x of b) d |= x;
  return d === 0;
}

async function rawPub(k: CryptoKey): Promise<Bytes> {
  return new Uint8Array(await subtle.exportKey("raw", k));
}

function webDH(priv: CryptoKey, pub: Bytes): DHKey {
  return {
    pub,
    async dh(peer) {
      const p = await subtle.importKey("raw", own(peer), { name: "X25519" }, false, []);
      const out = new Uint8Array(await subtle.deriveBits({ name: "X25519", public: p } as any, priv, 256));
      if (zero(out)) throw new Error("x25519: a low-order key");
      return out;
    },
  };
}

function nobleDH(priv: Bytes): DHKey {
  return {
    pub: own(x25519.getPublicKey(priv)),
    async dh(peer) {
      const out = own(x25519.getSharedSecret(priv, peer));
      if (zero(out)) throw new Error("x25519: a low-order key");
      return out;
    },
  };
}

function webSign(priv: CryptoKey, pub: Bytes): SignKey {
  return { pub, sign: async (m) => new Uint8Array(await subtle.sign("Ed25519", priv, own(m))) };
}

function nobleSign(seed: Bytes): SignKey {
  return { pub: own(ed25519.getPublicKey(seed)), sign: async (m) => own(ed25519.sign(m, seed)) };
}

/** Makes a device's keys: non-extractable in WebCrypto where it can. */
export async function generate(): Promise<{ keys: DeviceKeys; stored: StoredKeys }> {
  let sign: StoredKeys["sign"];
  let dh: StoredKeys["dh"];
  try {
    const kp = (await subtle.generateKey({ name: "Ed25519" }, false, ["sign", "verify"])) as CryptoKeyPair;
    sign = { priv: kp.privateKey, pub: await rawPub(kp.publicKey) };
  } catch {
    const seed = random(32);
    sign = { priv: seed, pub: own(ed25519.getPublicKey(seed)) };
  }
  try {
    const kp = (await subtle.generateKey({ name: "X25519" }, false, ["deriveBits"])) as CryptoKeyPair;
    dh = { priv: kp.privateKey, pub: await rawPub(kp.publicKey) };
  } catch {
    const priv = random(32);
    dh = { priv, pub: own(x25519.getPublicKey(priv)) };
  }
  const stored = { sign, dh };
  return { keys: fromStored(stored), stored };
}

/** The keys from what IndexedDB kept. */
export function fromStored(s: StoredKeys): DeviceKeys {
  const sk = s.sign.priv instanceof Uint8Array ? nobleSign(own(s.sign.priv)) : webSign(s.sign.priv, s.sign.pub);
  const dk = s.dh.priv instanceof Uint8Array ? nobleDH(own(s.dh.priv)) : webDH(s.dh.priv, s.dh.pub);
  return { sign: sk, dh: dk, extractable: s.sign.priv instanceof Uint8Array || s.dh.priv instanceof Uint8Array };
}

/** An ephemeral X25519 key (Noise's e): WebCrypto where it can. */
export async function ephemeral(): Promise<DHKey> {
  try {
    const kp = (await subtle.generateKey({ name: "X25519" }, false, ["deriveBits"])) as CryptoKeyPair;
    return webDH(kp.privateKey, await rawPub(kp.publicKey));
  } catch {
    return nobleDH(random(32));
  }
}

const X25519_PKCS8 = fromHex("302e020100300506032b656e04220420");
const ED25519_PKCS8 = fromHex("302e020100300506032b657004220420");

/** An X25519 key from its private bytes (the test vectors). */
export async function dhFromPrivate(priv: Uint8Array, viaWebCrypto = true): Promise<DHKey> {
  if (!viaWebCrypto) return nobleDH(own(priv));
  const k = await subtle.importKey("pkcs8", concat(X25519_PKCS8, priv), { name: "X25519" }, false, ["deriveBits"]);
  return webDH(k, own(x25519.getPublicKey(priv)));
}

/** An Ed25519 key from its seed (the test vectors). */
export async function signFromSeed(seed: Uint8Array, viaWebCrypto = true): Promise<SignKey> {
  if (!viaWebCrypto) return nobleSign(own(seed));
  const k = await subtle.importKey("pkcs8", concat(ED25519_PKCS8, seed), { name: "Ed25519" }, false, ["sign"]);
  return webSign(k, own(ed25519.getPublicKey(seed)));
}

/** Verifies an Ed25519 signature (WebCrypto, else @noble/curves). */
export async function verify(pub: Uint8Array, msg: Uint8Array, sig: Uint8Array): Promise<boolean> {
  if (pub.length !== 32 || sig.length !== 64) return false;
  try {
    const k = await subtle.importKey("raw", own(pub), { name: "Ed25519" }, false, ["verify"]);
    return await subtle.verify("Ed25519", k, own(sig), own(msg));
  } catch {
    try {
      return ed25519.verify(sig, msg, pub);
    } catch {
      return false;
    }
  }
}

// ---- IndexedDB: one store, a few keys.

const DB = "dun-relay";
const STORE = "kv";

function db(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open(DB, 1);
    r.onupgradeneeded = () => r.result.createObjectStore(STORE);
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

export async function idbGet<T>(key: string): Promise<T | undefined> {
  const d = await db();
  return new Promise((resolve, reject) => {
    const r = d.transaction(STORE).objectStore(STORE).get(key);
    r.onsuccess = () => resolve(r.result as T | undefined);
    r.onerror = () => reject(r.error);
  });
}

export async function idbPut(key: string, v: unknown): Promise<void> {
  const d = await db();
  return new Promise((resolve, reject) => {
    const t = d.transaction(STORE, "readwrite");
    t.objectStore(STORE).put(v, key);
    t.oncomplete = () => resolve();
    t.onerror = () => reject(t.error);
  });
}

export async function idbDelete(key: string): Promise<void> {
  const d = await db();
  return new Promise((resolve, reject) => {
    const t = d.transaction(STORE, "readwrite");
    t.objectStore(STORE).delete(key);
    t.oncomplete = () => resolve();
    t.onerror = () => reject(t.error);
  });
}

