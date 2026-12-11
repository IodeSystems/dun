// Pairing by a short code through the relay (docs/relay.md "Pairing"; the
// host's side is internal/pairing). The side that shows the code allocates
// a nameplate; the side that types it claims it (single use); the two run
// CPace keyed by the code and then talk under AES-256-GCM, one key each way
// from CPace's key (HKDF-Expand), counter nonces. A wrong code: the first
// message does not decrypt, and the code is spent.

import { pairAuth } from "./admit";
import { aesKey, dec, fromB64, hkdfExpand32, nonce, open, own, seal, utf8, type Bytes } from "./bytes";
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

/** The relay's /relay/pair WebSocket: control messages (text) and the peer's (binary). */
class PairSocket {
  private ws: WebSocket;
  private bin: Bytes[] = [];
  private ctl: any[] = [];
  private waiters: (() => void)[] = [];
  closed: string | null = null;

  constructor(url: string, WS: typeof WebSocket = WebSocket) {
    this.ws = new WS(url);
    this.ws.binaryType = "arraybuffer";
    this.ws.onmessage = (ev) => {
      if (typeof ev.data === "string") {
        try {
          this.ctl.push(JSON.parse(ev.data));
        } catch {
          /* not ours */
        }
      } else this.bin.push(new Uint8Array(ev.data as ArrayBuffer) as Bytes);
      this.wake();
    };
    this.ws.onclose = () => {
      this.closed ??= "the relay closed the pairing";
      this.wake();
    };
  }

  private wake() {
    const w = this.waiters;
    this.waiters = [];
    for (const f of w) f();
  }

  private wait(): Promise<void> {
    return new Promise((r) => this.waiters.push(r));
  }

  opened(): Promise<void> {
    if (this.ws.readyState === 1) return Promise.resolve();
    return new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve(), { once: true });
      this.ws.addEventListener("close", () => reject(new Error("could not reach the relay")), { once: true });
    });
  }

  sendJSON(v: unknown) {
    this.ws.send(JSON.stringify(v));
  }

  sendBinary(b: Uint8Array) {
    this.ws.send(own(b));
  }

  /** The next control message. */
  async control(): Promise<any> {
    for (;;) {
      const m = this.ctl.shift();
      if (m) {
        if (m.t === "error") throw new Error(m.error || "the relay refused");
        if (m.t === "expired") throw new Error("the code expired before anyone used it");
        return m;
      }
      if (this.closed) throw new Error(this.closed);
      await this.wait();
    }
  }

  /** The peer's next message. */
  async binary(): Promise<Bytes> {
    for (;;) {
      const m = this.bin.shift();
      if (m) return m;
      const c = this.ctl.find((x) => x.t === "error" || x.t === "expired");
      if (c) throw new Error(c.error || "the code expired");
      if (this.closed) throw new Error("the other side left");
      await this.wait();
    }
  }

  close() {
    this.closed ??= "closed";
    this.ws.close();
    this.wake();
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
  ) {}

  static async of(sock: PairSocket, key: Bytes, issuer: boolean): Promise<PairChannel> {
    const toC = await aesKey(await hkdfExpand32(key, `${LABEL} issuer to claimer`));
    const toI = await aesKey(await hkdfExpand32(key, `${LABEL} claimer to issuer`));
    key.fill(0);
    return issuer ? new PairChannel(sock, toC, toI) : new PairChannel(sock, toI, toC);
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
    this.sock.close();
  }
}

function pairURL(relay: string): string {
  const u = new URL("/relay/pair", relay);
  u.protocol = u.protocol === "https:" ? "wss:" : "ws:";
  return u.toString();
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
      return PairChannel.of(sock, key, true);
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
  return PairChannel.of(sock, key, false);
}
