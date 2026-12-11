// Noise_IK_25519_AESGCM_SHA256, the initiator's side (the device), as the
// Noise Protocol Framework (revision 34) specifies it, over WebCrypto; the
// host's side is github.com/flynn/noise (internal/tunnel/noise.go). The two
// are checked against each other with desk/src/relay/vectors.json and a live
// handshake (interop.test.ts).
//
//   IK:  <- s
//        ...
//        -> e, es, s, ss
//        <- e, ee, se

import { aesKey, bytes, concat, hmac, nonce, open, own, seal, sha256, utf8, type Bytes } from "./bytes";
import { ephemeral, type DHKey } from "./devkey";

export const PROTOCOL = "Noise_IK_25519_AESGCM_SHA256";
export const PROLOGUE = "dun-tunnel-v1";
/** The largest Noise message. */
export const MAX_MESSAGE = 65535;
/** Each direction's key is replaced (REKEY) after this many messages; internal/tunnel's RekeyEvery. */
export const REKEY_EVERY = 65536;

const MAX_NONCE = (1n << 64n) - 1n;

/** A CipherState: a key and a nonce counter. */
export class CipherState {
  private key: CryptoKey | null = null;
  private raw: Bytes | null = null;
  n = 0;

  static async of(raw: Uint8Array): Promise<CipherState> {
    const c = new CipherState();
    await c.init(raw);
    return c;
  }

  async init(raw: Uint8Array) {
    this.raw = own(raw);
    this.key = await aesKey(this.raw);
    this.n = 0;
  }

  get hasKey() {
    return this.key !== null;
  }

  /** ENCRYPT with the next nonce. The nonce is taken before awaiting, so calls keep their order. */
  encrypt(ad: Uint8Array, p: Uint8Array): Promise<Bytes> {
    if (!this.key) return Promise.resolve(own(p));
    const n = this.n++;
    return seal(this.key, nonce(n), ad, p);
  }

  decrypt(ad: Uint8Array, c: Uint8Array): Promise<Bytes> {
    if (!this.key) return Promise.resolve(own(c));
    const n = this.n++;
    return open(this.key, nonce(n), ad, c);
  }

  /** REKEY(k): the first 32 bytes of ENCRYPT(k, 2^64-1, empty, 32 zeros). */
  async rekey() {
    if (!this.key) return;
    const out = await seal(this.key, nonce(MAX_NONCE), bytes(0), bytes(32));
    const n = this.n;
    await this.init(out.subarray(0, 32));
    this.n = n;
  }

  /** The key's bytes (the rekey vector). */
  rawKey(): Bytes | null {
    return this.raw;
  }
}

async function hkdf2(ck: Uint8Array, ikm: Uint8Array): Promise<[Bytes, Bytes]> {
  const temp = await hmac(ck, ikm);
  const o1 = await hmac(temp, Uint8Array.of(1));
  const o2 = await hmac(temp, o1, Uint8Array.of(2));
  return [o1, o2];
}

class SymmetricState {
  cs = new CipherState();
  ck: Bytes = bytes(32);
  h: Bytes = bytes(32);

  async init(name: string) {
    const n = utf8(name);
    if (n.length <= 32) {
      this.h = bytes(32);
      this.h.set(n);
    } else this.h = await sha256(n);
    this.ck = own(this.h);
  }

  async mixKey(ikm: Uint8Array) {
    const [ck, k] = await hkdf2(this.ck, ikm);
    this.ck = ck;
    await this.cs.init(k);
  }

  async mixHash(data: Uint8Array) {
    this.h = await sha256(this.h, data);
  }

  async encryptAndHash(p: Uint8Array): Promise<Bytes> {
    const c = await this.cs.encrypt(this.h, p);
    await this.mixHash(c);
    return c;
  }

  async decryptAndHash(c: Uint8Array): Promise<Bytes> {
    const p = await this.cs.decrypt(this.h, c);
    await this.mixHash(c);
    return p;
  }

  async split(): Promise<[CipherState, CipherState]> {
    const [k1, k2] = await hkdf2(this.ck, bytes(0));
    return [await CipherState.of(k1), await CipherState.of(k2)];
  }
}

/** The initiator's handshake, in two steps: write the first message, read the answer. */
export class Initiator {
  private ss = new SymmetricState();
  private e: DHKey | null = null;

  constructor(
    private s: DHKey,
    private rs: Uint8Array,
    private eph?: DHKey, // fixed (the vectors); else made fresh
  ) {}

  /** -> e, es, s, ss, with payload. */
  async writeMessage(payload: Uint8Array): Promise<Bytes> {
    if (payload.length > MAX_MESSAGE - 32 - 48 - 16) throw new Error("noise: payload too large");
    const ss = this.ss;
    await ss.init(PROTOCOL);
    await ss.mixHash(utf8(PROLOGUE));
    await ss.mixHash(this.rs);
    this.e = this.eph ?? (await ephemeral());
    await ss.mixHash(this.e.pub);
    await ss.mixKey(await this.e.dh(this.rs));
    const s = await ss.encryptAndHash(this.s.pub);
    await ss.mixKey(await this.s.dh(this.rs));
    const p = await ss.encryptAndHash(payload);
    return concat(this.e.pub, s, p);
  }

  /** <- e, ee, se: the responder's payload and the two directions' ciphers (send, receive). */
  async readMessage(m: Uint8Array): Promise<{ payload: Bytes; send: CipherState; recv: CipherState }> {
    if (!this.e) throw new Error("noise: write the first message first");
    if (m.length < 32 + 16 || m.length > MAX_MESSAGE) throw new Error("noise: a bad handshake message");
    const ss = this.ss;
    const re = m.subarray(0, 32);
    await ss.mixHash(re);
    await ss.mixKey(await this.e.dh(re));
    await ss.mixKey(await this.s.dh(re));
    const payload = await ss.decryptAndHash(m.subarray(32));
    const [c1, c2] = await ss.split();
    return { payload, send: c1, recv: c2 };
  }
}

/**
 * An established transport's two ciphers, keeping the order of messages
 * through WebCrypto's promises and rekeying every REKEY_EVERY messages.
 */
export class Transport {
  private sent = 0;
  private recvd = 0;
  private sendChain: Promise<unknown> = Promise.resolve();
  private recvChain: Promise<unknown> = Promise.resolve();

  constructor(
    private send: CipherState,
    private recv: CipherState,
    readonly rekeyEvery = REKEY_EVERY,
  ) {}

  /** Encrypts p; the promises resolve in call order. */
  encrypt(p: Uint8Array): Promise<Bytes> {
    if (p.length > MAX_MESSAGE - 16) return Promise.reject(new Error("noise: message too large"));
    const r = this.sendChain.then(async () => {
      const c = await this.send.encrypt(bytes(0), p);
      if (++this.sent % this.rekeyEvery === 0) await this.send.rekey();
      return c;
    });
    this.sendChain = r.catch(() => {});
    return r;
  }

  /** Decrypts c, or rejects (the caller drops the transport). */
  decrypt(c: Uint8Array): Promise<Bytes> {
    if (c.length > MAX_MESSAGE) return Promise.reject(new Error("noise: message too large"));
    const r = this.recvChain.then(async () => {
      const p = await this.recv.decrypt(bytes(0), c);
      if (++this.recvd % this.rekeyEvery === 0) await this.recv.rekey();
      return p;
    });
    this.recvChain = r.catch(() => {});
    return r;
  }
}

