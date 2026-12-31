// Pairing by a short code through the relay (docs/relay.md "Pairing"; the
// host's side is internal/pairing). The side that shows the code allocates
// a nameplate; the side that types it claims it (single use); the two run
// CPace keyed by the code and then talk under AES-256-GCM, one key each way
// from CPace's key (HKDF-Expand), counter nonces. A wrong code: the first
// message does not decrypt, and the code is spent.

import { pairAuth } from "./admit";
import { aesKey, concat, dec, enc, fromB64, hkdf, hkdfExpand32, nonce, open, own, readU32, seal, utf8, type Bytes } from "./bytes";
import { PairSocket, pairURL, sealSlot, slotID, type SlotDrop } from "../shell/slot";
import type { SignKey } from "./devkey";
import { contextInfo, exchange, start } from "./cpace";
import { formatCode, newWords } from "./system";

export const ID_ISSUER = "dun-pair-issuer";
export const ID_CLAIMER = "dun-pair-claimer";
const LABEL = "dun-pair-v1";

export function pairContext(nameplate: number): Bytes {
  return contextInfo(ID_ISSUER, ID_CLAIMER, utf8(`${LABEL} nameplate ${nameplate}`));
}

export class WrongCodeError extends Error {
  constructor() {
    super("someone tried a wrong code; this code is now spent");
  }
}

/** The pairing's encrypted channel. */
export class PairChannel {
  private sn = 0;
  private rn = 0;
  private constructor(
    private sock: PairSocket,
    private sendKey: CryptoKey,
    private recvKey: CryptoKey,
    private numberKey: Bytes,
    /** The nameplate N this pairing claimed. */
    readonly nameplate: number,
  ) {}

  static async of(sock: PairSocket, key: Bytes, issuer: boolean, nameplate: number): Promise<PairChannel> {
    const toC = await aesKey(await hkdfExpand32(key, `${LABEL} issuer to claimer`));
    const toI = await aesKey(await hkdfExpand32(key, `${LABEL} claimer to issuer`));
    const nk = own(key); // for the join number only (joinNumber)
    key.fill(0);
    return issuer ? new PairChannel(sock, toC, toI, nk, nameplate) : new PairChannel(sock, toI, toC, nk, nameplate);
  }

  /** The 2-digit join number of this pairing (joinNumber): d1 the issuer's Ed25519 key, d2 the claimer's. */
  number(d1: Uint8Array, d2: Uint8Array): Promise<string> {
    return joinNumber(this.numberKey, d1, d2, this.nameplate);
  }

  async send(v: unknown) {
    const c = await seal(this.sendKey, nonce(this.sn++), utf8(LABEL), utf8(JSON.stringify(v)));
    this.sock.sendBinary(c);
  }

  async recv<T = any>(): Promise<T> {
    const c = await this.sock.binary();
    let p: Bytes;
    try {
      p = await open(this.recvKey, nonce(this.rn), utf8(LABEL), c);
    } catch {
      throw this.rn === 0 ? new WrongCodeError() : new Error("a pairing message does not decrypt");
    }
    this.rn++;
    return JSON.parse(dec.decode(p));
  }

  close() {
    this.numberKey.fill(0);
    this.sock.close();
  }
}

/**
 * The join number (docs/relay.md "Either side shows the code", the forward
 * diff): HKDF-SHA256(the CPace key, no salt, info "dun-join-number-v1\n" ‖
 * D1's Ed25519 key ‖ D2's ‖ N in decimal), its first 4 bytes big-endian,
 * mod 100, two digits.
 */
export async function joinNumber(key: Uint8Array, d1: Uint8Array, d2: Uint8Array, nameplate: number): Promise<string> {
  const out = await hkdf(key, new Uint8Array(0), concat(utf8("dun-join-number-v1\n"), d1, d2, utf8(String(nameplate))), 4);
  return String(readU32(out, 0) % 100).padStart(2, "0");
}

export interface Issued {
  code: string;
  nameplate: number;
  expires: number;
  /** Waits for the other side and runs CPace. */
  accept(): Promise<PairChannel>;
  cancel(): void;
}

/** Shows a code: allocates a nameplate at relay. On an invite-only relay, member is this device's key, proving it is in an admitted system (admit.ts). */
export async function issue(relay: string, WS?: typeof WebSocket, member?: SignKey): Promise<Issued> {
  const sock = new PairSocket(pairURL(relay), WS);
  await sock.opened();
  if (member) {
    sock.sendJSON({ t: "challenge" });
    const c = await sock.control();
    if (c.t !== "challenge" || typeof c.nonce !== "string") throw new Error("the relay sent no challenge");
    sock.sendJSON({ t: "allocate", auth: await pairAuth(member, fromB64(c.nonce)) });
  } else sock.sendJSON({ t: "allocate" });
  const m = await sock.control();
  if (m.t !== "nameplate") throw new Error("the relay gave no code");
  const code = formatCode(m.n, newWords());
  return {
    code,
    nameplate: m.n,
    expires: m.expires,
    async accept() {
      for (;;) if ((await sock.control()).t === "peer") break;
      const st = await start(code, pairContext(m.n));
      sock.sendBinary(st.msgA);
      const key = await st.finish(await sock.binary());
      return PairChannel.of(sock, key, true, m.n);
    },
    cancel: () => sock.close(),
  };
}

/** Types a code: claims its nameplate at relay and runs CPace. */
export async function claim(relay: string, code: { nameplate: number; code: string }, WS?: typeof WebSocket): Promise<PairChannel> {
  const sock = new PairSocket(pairURL(relay), WS);
  await sock.opened();
  sock.sendJSON({ t: "claim", n: code.nameplate });
  for (;;) if ((await sock.control()).t === "peer") break;
  const msgA = await sock.binary();
  const { msgB, key } = await exchange(code.code, pairContext(code.nameplate), msgA);
  sock.sendBinary(msgB);
  return PairChannel.of(sock, key, false, code.nameplate);
}

// The reverse join's first leg (docs/relay.md "Either side shows the
// code"): the slot, S and the waiter are the shell's (shell/slot.ts: the
// landing page waits before any system runs); D1's side is here.

/** D1: opens the slot of S at relay with its member key (none: an open relay) and sends drop sealed with S. */
export async function sendSlot(relay: string, s: Uint8Array, drop: SlotDrop, member?: SignKey, WS?: typeof WebSocket): Promise<void> {
  const frame = await sealSlot(s, enc.encode(JSON.stringify(drop)));
  const sock = new PairSocket(pairURL(relay), WS);
  try {
    await sock.opened();
    const req: Record<string, unknown> = { t: "allocate", for: await slotID(s) };
    if (member) {
      sock.sendJSON({ t: "challenge" });
      const c = await sock.control();
      if (c.t !== "challenge" || typeof c.nonce !== "string") throw new Error("the relay sent no challenge");
      req.auth = await pairAuth(member, fromB64(c.nonce));
    }
    sock.sendJSON(req);
    for (;;) if ((await sock.control()).t === "peer") break;
    sock.sendBinary(frame);
  } finally {
    sock.close();
  }
}
