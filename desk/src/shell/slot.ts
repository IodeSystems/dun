// The relay's pairing socket, and the reverse join's first leg
// (docs/relay.md "Either side shows the code"; the Go side is
// internal/pairing/slot.go). D2 makes a secret S, waits on the relay's slot
// named from S, and shows a link carrying S; a member D1 opens the slot with
// its signed allocate plus for (relay/pair.ts sendSlot) and sends one frame
// sealed with S. Here, in the shell, because the landing page waits before
// any system runs; S is only in the fragment, never sent.

type Bytes = Uint8Array<ArrayBuffer>;
const enc = new TextEncoder();

/** The relay's /relay/pair WebSocket: control messages (text) and the peer's (binary). */
export class PairSocket {
  private ws: WebSocket;
  private bin: Uint8Array<ArrayBuffer>[] = [];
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
      } else this.bin.push(new Uint8Array(ev.data as ArrayBuffer));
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
    this.ws.send(new Uint8Array(b));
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
  async binary(): Promise<Uint8Array<ArrayBuffer>> {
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

/** The relay's /relay/pair WebSocket address. */
export function pairURL(relay: string): string {
  const u = new URL("/relay/pair", relay);
  u.protocol = u.protocol === "https:" ? "wss:" : "ws:";
  return u.toString();
}

const SLOT_ID = "dun-pair-slot-v1\n";
const SLOT_KEY = "dun-pair-slot-key-v1\n";
const SLOT_AAD = "dun-slot-v1\n";
export const SECRET_SIZE = 16;
export const MAX_SLOT_FRAME = 1024;

const cat = (...p: Uint8Array[]): Bytes => {
  const out = new Uint8Array(p.reduce((n, x) => n + x.length, 0));
  let o = 0;
  for (const x of p) (out.set(x, o), (o += x.length));
  return out;
};
const b64url = (b: Uint8Array) => btoa(String.fromCharCode(...b)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const fromB64url = (s: string): Bytes => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

/** The slot of S: hex(SHA-256("dun-pair-slot-v1\n" ‖ S)[:16]). */
export async function slotID(s: Uint8Array): Promise<string> {
  const h = new Uint8Array(await crypto.subtle.digest("SHA-256", cat(enc.encode(SLOT_ID), s)));
  return Array.from(h.subarray(0, 16), (x) => x.toString(16).padStart(2, "0")).join("");
}

/** AES-256-GCM under HKDF-SHA256(S, no salt, "dun-pair-slot-key-v1\n"). */
async function slotKey(s: Uint8Array): Promise<CryptoKey> {
  const k = await crypto.subtle.importKey("raw", cat(s), "HKDF", false, ["deriveBits"]);
  const raw = await crypto.subtle.deriveBits({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: enc.encode(SLOT_KEY) }, k, 256);
  return crypto.subtle.importKey("raw", raw, { name: "AES-GCM" }, false, ["encrypt", "decrypt"]);
}

/** The additional data: "dun-slot-v1\n" ‖ the slot id's 32 hex digits. */
const slotAAD = async (s: Uint8Array) => enc.encode(SLOT_AAD + (await slotID(s)));

/** Seals msg for the slot of S: a random 12-byte nonce, then the ciphertext; at most 1 KiB. */
export async function sealSlot(s: Uint8Array, msg: Uint8Array, iv: Uint8Array = crypto.getRandomValues(new Uint8Array(12))): Promise<Bytes> {
  const c = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv: cat(iv), additionalData: await slotAAD(s), tagLength: 128 }, await slotKey(s), cat(msg)));
  const out = cat(iv, c);
  if (out.length > MAX_SLOT_FRAME) throw new Error(`the sealed frame is ${out.length} bytes, over ${MAX_SLOT_FRAME}`);
  return out;
}

/** Opens a frame sealSlot made, or throws. */
export async function openSlot(s: Uint8Array, frame: Uint8Array): Promise<Bytes> {
  if (frame.length > MAX_SLOT_FRAME || frame.length < 12 + 16) throw new Error("the frame is not a sealed pairing frame");
  try {
    return new Uint8Array(await crypto.subtle.decrypt({ name: "AES-GCM", iv: cat(frame.subarray(0, 12)), additionalData: await slotAAD(s), tagLength: 128 }, await slotKey(s), cat(frame.subarray(12))));
  } catch {
    throw new Error("the frame does not open with this code");
  }
}

/** The link D2 shows: its relay's scheme and host, S in the fragment (base64url, no padding). */
export function slotLink(relay: string, s: Uint8Array): string {
  const u = new URL(relay);
  return `${u.protocol}//${u.host}/#pair=${b64url(s)}`;
}

/** slotLink's reverse: the relay (scheme and host) and S; null when it is not one. */
export function parseSlotLink(link: string): { relay: string; host: string; secret: Bytes } | null {
  let u: URL;
  try {
    u = new URL(link.trim());
  } catch {
    return null;
  }
  if (!u.host || (u.protocol !== "https:" && u.protocol !== "http:")) return null;
  const m = /^#pair=([A-Za-z0-9_-]+)$/.exec(u.hash);
  if (!m) return null;
  let s: Bytes;
  try {
    s = fromB64url(m[1]);
  } catch {
    return null;
  }
  return s.length === SECRET_SIZE ? { relay: `${u.protocol}//${u.host}`, host: u.host, secret: s } : null;
}

/**
 * Whether this page was opened with a #pair= link (a phone camera opened a
 * code another device shows); taken from the address at once whatever it
 * is, so S leaves the address before anything runs. Nothing is done with
 * it: the landing page says where to scan it (docs/relay.md O6).
 */
export function takePair(hash = location.hash): boolean {
  if (!/^#pair=/.test(hash)) return false;
  if (typeof history !== "undefined") history.replaceState(null, "", location.pathname + location.search);
  return true;
}

/** What D1 sends D2 in the sealed frame (JSON): the system's name, its origin, and the join link's fragment. */
export interface SlotDrop {
  name: string;
  origin: string;
  /** "#join=N-w-w-w" */
  link: string;
}

export interface SlotWaiter {
  /** Unix ms. */
  expires: number;
  /** The link to show (slotLink). */
  link: string;
  /** Waits for the member's one frame and opens it. Throws when the slot dies or expires. */
  recv(): Promise<SlotDrop>;
  cancel(): void;
}

/** D2: makes S and waits on its slot at relay; resolves once the relay answers waiting (only then may D2 show the link). */
export async function waitSlot(relay: string, WS?: typeof WebSocket): Promise<SlotWaiter> {
  const s = crypto.getRandomValues(new Uint8Array(SECRET_SIZE));
  const sock = new PairSocket(pairURL(relay), WS);
  try {
    await sock.opened();
    sock.sendJSON({ t: "wait", slot: await slotID(s) });
    const m = await sock.control();
    if (m.t !== "waiting") throw new Error("the relay gave no slot");
    return {
      expires: m.expires,
      link: slotLink(relay, s),
      async recv() {
        try {
          for (;;) if ((await sock.control()).t === "peer") break;
          const v = JSON.parse(new TextDecoder().decode(await openSlot(s, await sock.binary())));
          if (typeof v?.name !== "string" || typeof v?.origin !== "string" || typeof v?.link !== "string") throw new Error("the other device sent something else");
          return { name: v.name.slice(0, 64), origin: v.origin, link: v.link };
        } finally {
          s.fill(0);
          sock.close();
        }
      },
      cancel: () => (s.fill(0), sock.close()),
    };
  } catch (e) {
    sock.close();
    throw e;
  }
}
