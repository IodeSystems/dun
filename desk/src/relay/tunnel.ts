// A tunnel to one host through the relay (docs/relay.md "The tunnel"): a
// WebSocket to the host's mailbox, a Noise_IK handshake with the host's
// static key from the system's list, and a resumable session over it. When
// the WebSocket drops, the tunnel reconnects (with backoff), runs a new
// handshake and resumes the session, so the streams inside (an agent's ACP
// connection, a terminal) carry on. TunnelSocket and tunnelFetch make a
// stream look like the WebSocket and fetch the desk already uses.

import { dec, utf8, type Bytes } from "./bytes";
import type { DHKey } from "./devkey";
import { Initiator, Transport } from "./noise";
import { Mux, ProtocolError, Session, type HeadMsg, type OpenMsg, type StreamHandler } from "./session";

export const TUNNEL_VERSION = 1;

export type TunnelState = "connecting" | "open" | "offline" | "closed";

export interface TunnelOptions {
  /** The relay's WebSocket URL for the host's mailbox (wss://…/relay/dev/<mailbox>). */
  url: string;
  /** The host's X25519 key, from the system's list. */
  hostDH: Uint8Array;
  /** This device's X25519 key. */
  device: DHKey;
  onState?: (s: TunnelState, why?: string) => void;
  /** A WebSocket constructor (tests); the browser's by default. */
  WebSocket?: typeof WebSocket;
}

export class HostTunnel {
  state: TunnelState = "connecting";
  why = "";
  private session = new Session();
  private mux = new Mux(this.session);
  private ws: WebSocket | null = null;
  private retry = 500;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private stopped = false;
  private everOpen = false;

  constructor(private o: TunnelOptions) {
    this.connect();
  }

  private setState(s: TunnelState, why = "") {
    this.state = s;
    this.why = why;
    this.o.onState?.(s, why);
  }

  /** The current session's streams (a new session after the host restarted). */
  get streams(): Mux {
    return this.mux;
  }

  /** Drops the WebSocket now (tests, and "reconnect"): the session resumes on the next. */
  drop() {
    this.ws?.close();
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    this.session.close("the desk closed the tunnel");
    this.ws?.close();
    this.setState("closed");
  }

  private connect() {
    if (this.stopped) return;
    this.setState(this.everOpen ? "connecting" : this.state === "offline" ? "offline" : "connecting", this.why);
    const WS = this.o.WebSocket ?? WebSocket;
    const ws = new WS(this.o.url);
    ws.binaryType = "arraybuffer";
    this.ws = ws;
    let transport: Transport | null = null;
    let init: Initiator | null = null;
    let failed = false;
    const fail = (why: string) => {
      if (failed) return;
      failed = true;
      try {
        ws.close();
      } catch {
        /* closed */
      }
      this.why = why;
    };
    ws.onopen = async () => {
      try {
        init = new Initiator(this.o.device, this.o.hostDH);
        const hello = { v: TUNNEL_VERSION, session: this.session.id || undefined, recv: this.session.recv };
        ws.send(await init.writeMessage(utf8(JSON.stringify(hello))));
      } catch (e) {
        fail("handshake: " + String(e));
      }
    };
    let chain: Promise<void> = Promise.resolve();
    ws.onmessage = (ev) => {
      const m = new Uint8Array(ev.data as ArrayBuffer) as Bytes;
      chain = chain.then(async () => {
        if (failed || this.ws !== ws) return;
        if (!transport) {
          if (!init) return fail("a message before the handshake");
          const r = await init.readMessage(m);
          const w = JSON.parse(dec.decode(r.payload));
          if (w.v !== TUNNEL_VERSION || typeof w.session !== "string" || !w.session) return fail("a welcome of another version");
          transport = new Transport(r.send, r.recv);
          const t = transport;
          if (!(w.resumed && w.session === this.session.id)) {
            // A new session: the host restarted (or this is the first);
            // the old one's streams close, and their owners reconnect.
            if (this.session.id) {
              this.session.close("the host restarted", false);
              this.session = new Session();
              this.mux = new Mux(this.session);
            }
            this.session.id = w.session;
          }
          this.session.attach(
            {
              send: (f) => {
                if (this.ws !== ws || failed) return;
                t.encrypt(f).then(
                  (c) => this.ws === ws && ws.readyState === 1 && ws.send(c),
                  () => fail("encrypt"),
                );
              },
            },
            Number(w.recv) || 0,
          );
          this.retry = 500;
          this.everOpen = true;
          this.setState("open");
          return;
        }
        const p = await transport.decrypt(m);
        this.session.receive(p);
      }).catch((e) => fail(e instanceof ProtocolError ? "protocol" : "the tunnel broke: " + String(e)));
    };
    ws.onclose = (ev) => {
      if (this.ws !== ws) return;
      this.ws = null;
      this.session.detach();
      if (this.stopped) return;
      const offline = ev.code === 4404 || ev.code === 4403;
      const why =
        ev.code === 4403
          ? "this relay is invite-only and this system is not admitted: redeem an invite in the System dialog"
          : offline
            ? "the host is not connected to the relay"
            : this.why || "reconnecting";
      this.setState(offline ? "offline" : "connecting", why);
      this.timer = setTimeout(() => this.connect(), this.retry);
      this.retry = Math.min(this.retry * 2, 10000);
    };
  }

  /** Opens a stream (queued until the tunnel is up). */
  open(o: OpenMsg, h: StreamHandler): { id: number; mux: Mux } {
    const mux = this.mux;
    return { id: mux.open(o, h), mux };
  }
}

/** A WebSocket over a tunnel stream, with the parts of WebSocket's API the desk uses. */
export class TunnelSocket extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;
  readonly CONNECTING = 0;
  readonly OPEN = 1;
  readonly CLOSING = 2;
  readonly CLOSED = 3;
  readyState = 0;
  binaryType: BinaryType = "blob";
  protocol = "";
  bufferedAmount = 0;
  extensions = "";
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: ((ev: CloseEvent) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  private id = 0;
  private mux: Mux | null = null;

  constructor(
    readonly url: string,
    tunnel: HostTunnel,
    path: string,
    protocols: string[] = [],
  ) {
    super();
    const h: StreamHandler = {
      head: (hd: HeadMsg) => {
        if (hd.status !== 101) return this.finish(1006, `the gateway answered ${hd.status}`, true);
        this.protocol = hd.protocol ?? "";
        this.readyState = 1;
        this.fire("open", new Event("open"));
      },
      data: (binary, body) => {
        if (this.readyState !== 1) return;
        const data = binary ? (this.binaryType === "arraybuffer" ? body.buffer.slice(body.byteOffset, body.byteOffset + body.byteLength) : new Blob([body])) : dec.decode(body);
        this.fire("message", new MessageEvent("message", { data }));
      },
      end: () => {},
      close: (code, reason) => this.finish(code, reason, code === 1006 && this.readyState === 0),
    };
    try {
      const r = tunnel.open({ kind: "ws", path, protocols }, h);
      this.id = r.id;
      this.mux = r.mux;
    } catch (e) {
      queueMicrotask(() => this.finish(1006, String(e), true));
    }
  }

  private fire(type: string, ev: Event) {
    const f = (this as any)["on" + type];
    if (typeof f === "function") f.call(this, ev);
    this.dispatchEvent(ev);
  }

  private finish(code: number, reason: string, error: boolean) {
    if (this.readyState === 3) return;
    this.readyState = 3;
    if (error) this.fire("error", new Event("error"));
    const init = { code, reason, wasClean: code === 1000 };
    const ev = typeof CloseEvent === "function" ? new CloseEvent("close", init) : Object.assign(new Event("close"), init);
    this.fire("close", ev);
  }

  send(data: string | ArrayBufferLike | ArrayBufferView | Blob) {
    if (this.readyState !== 1 || !this.mux) throw new DOMException("not open", "InvalidStateError");
    const mux = this.mux;
    if (typeof data === "string") mux.data(this.id, false, utf8(data));
    else if (data instanceof Blob) void data.arrayBuffer().then((b) => this.readyState === 1 && mux.data(this.id, true, new Uint8Array(b)));
    else if (ArrayBuffer.isView(data)) mux.data(this.id, true, new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
    else mux.data(this.id, true, new Uint8Array(data as ArrayBuffer));
  }

  close(code = 1000, reason = "") {
    if (this.readyState >= 2) return;
    this.mux?.reset(this.id, code, reason);
  }
}

const NULL_BODY = new Set([101, 103, 204, 205, 304]);

async function bodyBytes(b: BodyInit | null | undefined): Promise<Uint8Array | null> {
  if (b == null) return null;
  if (typeof b === "string") return utf8(b);
  if (b instanceof URLSearchParams) return utf8(b.toString());
  if (b instanceof Blob) return new Uint8Array(await b.arrayBuffer());
  if (b instanceof ArrayBuffer) return new Uint8Array(b);
  if (ArrayBuffer.isView(b)) return new Uint8Array(b.buffer, b.byteOffset, b.byteLength);
  return new Uint8Array(await new Response(b).arrayBuffer());
}

/** fetch over a tunnel stream: path is the gateway's (/agents, /fs/…). */
export async function tunnelFetch(tunnel: HostTunnel, path: string, init: RequestInit = {}): Promise<Response> {
  const headers: Record<string, string> = {};
  new Headers(init.headers).forEach((v, k) => (headers[k] = v));
  const body = await bodyBytes(init.body);
  return new Promise<Response>((resolve, reject) => {
    let ctl: ReadableStreamDefaultController<Uint8Array> | null = null;
    let settled = false;
    let head: HeadMsg | null = null;
    const pending: Uint8Array[] = [];
    let ended = false;
    const h: StreamHandler = {
      head: (hd) => {
        head = hd;
        settled = true;
        const hs = new Headers(hd.headers ?? {});
        if (NULL_BODY.has(hd.status)) return resolve(new Response(null, { status: hd.status, headers: hs }));
        const rs = new ReadableStream<Uint8Array>({
          start(c) {
            ctl = c;
            for (const p of pending) c.enqueue(p);
            if (ended) c.close();
          },
          cancel() {
            r.mux.reset(r.id, 1000, "cancelled");
          },
        });
        resolve(new Response(rs, { status: hd.status, headers: hs }));
      },
      data: (_b, chunk) => (ctl ? ctl.enqueue(chunk) : pending.push(chunk)),
      end: () => {
        ended = true;
        try {
          ctl?.close();
        } catch {
          /* cancelled */
        }
      },
      close: (_code, reason) => {
        const err = new TypeError("the tunnel closed the request" + (reason ? ": " + reason : ""));
        if (!settled) {
          settled = true;
          reject(err);
        } else if (head && !ended) {
          try {
            ctl?.error(err);
          } catch {
            /* done */
          }
        }
      },
    };
    let r: { id: number; mux: Mux };
    try {
      r = tunnel.open({ kind: "http", method: (init.method ?? "GET").toUpperCase(), path, headers }, h);
    } catch (e) {
      return reject(new TypeError(String(e)));
    }
    if (body && body.length) r.mux.data(r.id, true, body); // in MAX_CHUNK fragments
    r.mux.end(r.id);
    init.signal?.addEventListener("abort", () => {
      r.mux.reset(r.id, 1000, "aborted");
      if (!settled) {
        settled = true;
        reject(new DOMException("aborted", "AbortError"));
      }
    });
  });
}
