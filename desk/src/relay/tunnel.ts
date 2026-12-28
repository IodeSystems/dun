// A tunnel to one host (docs/relay.md "The tunnel", "The shortest path"):
// a WebSocket to the host, through the relay's mailbox or straight to the
// host's loopback listener when this browser is on its machine, or a
// WebRTC data channel on any network the two share (rtc.ts, signalled
// inside this tunnel); a Noise_IK handshake with the host's static key
// from the system's list; and a resumable session over it. The session outlives its WebSockets:
// when one drops, or the tunnel moves between the relay and the direct
// path, a new handshake resumes it, so the streams inside (an agent's ACP
// connection, a terminal) carry on. Only the handshake says a direct
// address is the host: another process on 127.0.0.1 lacks its key.
// TunnelSocket and tunnelFetch make a stream look like the WebSocket and
// fetch the desk already uses.

import { dec, utf8, type Bytes } from "./bytes";
import { tunnelRequest } from "../debug/instrument";
import { rec } from "../debug/recorder";
import type { DHKey } from "./devkey";
import { Initiator, Transport } from "./noise";
import { Mux, ProtocolError, Session, type HeadMsg, type OpenMsg, type StreamHandler } from "./session";

export const TUNNEL_VERSION = 1;

export type TunnelState = "connecting" | "open" | "offline" | "closed";

/**
 * Why the relay path last failed, as the tunnel can tell (status.ts says
 * it in words): not_admitted (4403), removed (4410: the system removed the
 * host at the relay), offline (4404: the host is not on the relay),
 * refused (the host closed the handshake: its list does not have this
 * device), version (the host speaks another tunnel version), relay_down
 * (the relay's WebSocket never opened); "" while open or not known.
 */
export type TunnelCause = "" | "not_admitted" | "removed" | "offline" | "refused" | "version" | "relay_down";

/**
 * The way a tunnel's frames go: through the relay; "direct", straight to
 * the host's loopback listener on this machine; "webrtc", a data channel
 * straight to the host on a network both are on (LAN, VPN, the internet).
 */
export type TunnelPath = "relay" | "direct" | "webrtc";

/** A direct attempt's end: which path, whether it connected, why not, how long it took. */
export interface PathAttempt {
  path: Exclude<TunnelPath, "relay">;
  ok: boolean;
  why: string;
  ms: number;
}

/**
 * What the tunnel runs on: a WebSocket, or rtc.ts's data channel with the
 * same shape (binary messages, open and close events).
 */
export interface MsgSocket {
  binaryType: BinaryType;
  readonly readyState: number;
  onopen: ((ev: Event) => void) | null;
  onmessage: ((ev: MessageEvent) => void) | null;
  onclose: ((ev: { code: number; reason?: string }) => void) | null;
  send(data: ArrayBufferLike | ArrayBufferView): void;
  close(): void;
}

/** How long a direct attempt may take before the relay is used: loopback answers at once. */
export const DIRECT_TIMEOUT = 2500;
/** Hidden this long, a resume replaces the transport rather than trust it. */
export const RESUME_REDIAL_MS = 15000;
/** A relay attempt's bound (a hung proxy must not hold the tunnel forever). */
const RELAY_TIMEOUT = 20000;
/** A WebRTC attempt's bound: the signalling round trip, ICE's checks, DTLS, SCTP and the handshake. */
export const RTC_TIMEOUT = 15000;
/**
 * What the desk sent and the host has not acknowledged, with nothing heard
 * since, this long: the host is slow to answer (onSlow). The link is kept:
 * only its end is a loss (docs/relay.md "What counts as lost").
 */
export const SLOW_MS = 5000;

export interface TunnelOptions {
  /** The relay's WebSocket URL for the host's mailbox (wss://…/relay/dev/<mailbox>). */
  url: string;
  /** The host's X25519 key, from the system's list. */
  hostDH: Uint8Array;
  /** This device's X25519 key. */
  device: DHKey;
  /**
   * The host's direct address (ws://127.0.0.1:<port>/tunnel/<nonce>) when
   * it may be tried now without asking the person, else null. Asked before
   * each attempt.
   */
  direct?: () => string | null;
  onState?: (s: TunnelState, why?: string) => void;
  /** The path changed, or a direct attempt (loopback or WebRTC) ended (ok: it connected; else why not). */
  onPath?: (p: TunnelPath, attempt?: PathAttempt) => void;
  /** The host has been slow to answer ms (at least SLOW_MS, told each second), or is not any more (0). */
  onSlow?: (ms: number) => void;
  /** A WebSocket constructor (tests); the browser's by default. */
  WebSocket?: typeof WebSocket;
}

export class HostTunnel {
  state: TunnelState = "connecting";
  why = "";
  /** The path the session's frames take now (the last one, while connecting). */
  path: TunnelPath = "relay";
  /** The last handshake's time on each path, in ms (a round trip and some crypto). */
  handshakeMs: Partial<Record<TunnelPath, number>> = {};
  /** Why the relay path last failed ("" once open). */
  cause: TunnelCause = "";
  /** It has been open: connecting now is a lost link redialing, not a first dial. */
  everOpen = false;
  /** How long the host has been slow to answer (ms, 0: it is not; SLOW_MS). */
  slowMs = 0;
  private session = this.watched(new Session());
  private mux = new Mux(this.session);
  private slowTimer: ReturnType<typeof setTimeout> | undefined;
  private freshSession = false; // the last handshake started a new session: report open again
  private ws: MsgSocket | null = null; // the attached transport's
  private retry = 500;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private stopped = false;
  private connecting = false;
  private probing = false;
  private lostWhileProbing = false;
  private relayCode = 0; // the relay's last close code (4404: the host is not on it)
  private relayFirst = false; // the next connect skips the direct address (resume)

  constructor(private o: TunnelOptions) {
    void this.connect();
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

  /**
   * The page is shown again after hidden ms: a phone froze it, and the
   * transport it had may be dead though it still says open (a frozen
   * socket is found out only by a timeout, tens of seconds). After a
   * while hidden it is replaced at once, on the relay (the direct address
   * may be another network's now; the shorter paths are tried after,
   * probeAll): the session resumes on it, its streams carrying on, if the
   * host still holds it (tunnel.DefaultLinger).
   */
  resume(hidden: number) {
    if (this.stopped || this.connecting || this.probing) return;
    if (this.state === "open" && hidden < RESUME_REDIAL_MS) return;
    this.relayFirst = true;
    clearTimeout(this.timer);
    this.retry = 500;
    const ws = this.ws;
    if (this.state === "open" && ws) {
      // Let go of it now: a dead socket's close event waits on a timeout too.
      this.ws = null;
      this.session.detach();
      ws.close();
      this.retry = 0; // lost() redials at once
      this.lost("the page came back: a new transport");
      return;
    }
    void this.connect();
  }

  /** Dials now, past the backoff (the desk's Try again); nothing when open or dialing. */
  retryNow() {
    if (this.stopped || this.state === "open" || this.connecting || this.probing) return;
    clearTimeout(this.timer);
    this.retry = 500;
    void this.connect();
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    clearTimeout(this.slowTimer);
    this.session.close("the desk closed the tunnel");
    this.ws?.close();
    this.setState("closed");
  }

  /**
   * Moves the session to the direct path if it is not there: url is the
   * host's direct address (default: what options.direct says). Resolves
   * with null once direct, else why not; the relay path is kept or
   * restored on failure.
   */
  tryDirect(url?: string | null, timeout = DIRECT_TIMEOUT): Promise<string | null> {
    const u = url ?? this.o.direct?.() ?? null;
    if (!u) return Promise.resolve("no direct address");
    return this.move("direct", this.wsOpener(u), timeout);
  }

  /**
   * Moves the session onto a WebRTC data channel that open makes (rtc.ts:
   * its offer and answer go through this tunnel, on its current path).
   * again: make a new one though the session is on WebRTC now (the network
   * changed: the new channel replaces the old once it is up). Resolves with
   * null once there, else why not; the current path is kept on failure.
   */
  tryRTC(open: () => Promise<MsgSocket>, timeout = RTC_TIMEOUT, again = false): Promise<string | null> {
    return this.move("webrtc", open, timeout, again);
  }

  /** Moves the session back to the relay (the person prefers it for this host). */
  toRelay(): Promise<string | null> {
    return this.move("relay", this.wsOpener(this.o.url), RELAY_TIMEOUT);
  }

  private wsOpener(url: string): () => MsgSocket {
    return () => {
      const WS = this.o.WebSocket ?? WebSocket;
      return new WS(url) as unknown as MsgSocket;
    };
  }

  private async move(path: TunnelPath, open: () => MsgSocket | Promise<MsgSocket>, timeout: number, again = false): Promise<string | null> {
    if (this.stopped) return "the tunnel is closed";
    if (this.path === path && this.state === "open" && !again) return null;
    if (this.probing || this.connecting) return "busy";
    this.probing = true;
    this.lostWhileProbing = false;
    const why = await this.dial(open, path, timeout);
    this.probing = false;
    const lost = this.lostWhileProbing;
    this.lostWhileProbing = false;
    if (why === null) this.connected();
    else if (lost || !this.ws) {
      // The host let go of the old transport for the attempt (or it
      // dropped meanwhile): reconnect at once.
      this.retry = 0;
      this.lost("reconnecting");
    }
    return why;
  }

  /** Connects with no transport: the direct path first when it may be tried, else (or failing) the relay. */
  private async connect() {
    if (this.stopped || this.connecting) return;
    this.connecting = true;
    clearTimeout(this.timer);
    this.setState(this.state === "offline" && !this.everOpen ? "offline" : "connecting", this.why);
    try {
      const d = this.relayFirst ? null : (this.o.direct?.() ?? null);
      this.relayFirst = false;
      if (d && (await this.dial(this.wsOpener(d), "direct", DIRECT_TIMEOUT)) === null) return this.connected();
      if (this.stopped) return;
      const why = await this.dial(this.wsOpener(this.o.url), "relay", RELAY_TIMEOUT);
      if (why === null) return this.connected();
      if (this.stopped) return;
      const offline = this.relayCode === 4404 || this.relayCode === 4403 || this.relayCode === 4410 || this.cause === "refused" || this.cause === "version";
      this.setState(offline ? "offline" : "connecting", why);
      rec.retry("tunnel " + this.o.url, this.retry, why); // the debug panel (debug/)
      this.timer = setTimeout(() => void this.connect(), this.retry);
      this.retry = Math.min(Math.max(this.retry, 250) * 2, 10000);
    } finally {
      this.connecting = false;
    }
  }

  /**
   * Open on a transport. A move within open (another path, the session
   * resumed, its streams carrying on) is no new open: the path's change is
   * onPath's, so the app does not unlock, sync and ask /_sys/paths again.
   */
  private connected() {
    clearTimeout(this.timer);
    this.retry = 500;
    this.everOpen = true;
    this.cause = "";
    const fresh = this.freshSession;
    this.freshSession = false;
    if (this.state !== "open" || fresh) this.setState("open");
  }

  /** Follows s's unacknowledged frames: onSlow once the host is slow to answer. */
  private watched(s: Session): Session {
    s.onPending = () => {
      if (this.slowTimer === undefined && !this.stopped) this.slowTimer = setTimeout(() => this.checkSlow(), 1000);
    };
    return s;
  }

  private checkSlow() {
    this.slowTimer = undefined;
    const w = this.state === "open" ? this.session.waiting(Date.now()) : 0;
    const ms = w >= SLOW_MS ? Math.floor(w / 1000) * 1000 : 0;
    if (ms !== this.slowMs) {
      this.slowMs = ms;
      this.o.onSlow?.(ms);
    }
    if (!this.stopped && this.session.waiting(Date.now()) > 0) this.slowTimer = setTimeout(() => this.checkSlow(), 1000);
  }

  /** The attached transport dropped. */
  private lost(why: string) {
    if (this.stopped) return;
    if (this.probing) {
      this.lostWhileProbing = true; // tryDirect decides once it is done
      return;
    }
    const offline = this.path === "relay" && (this.relayCode === 4404 || this.relayCode === 4403 || this.relayCode === 4410);
    this.setState(offline ? "offline" : "connecting", why);
    clearTimeout(this.timer);
    rec.retry("tunnel " + this.o.url, this.retry, why);
    this.timer = setTimeout(() => void this.connect(), this.retry);
    this.retry = Math.min(Math.max(this.retry, 250) * 2, 10000);
  }

  /**
   * One socket (a WebSocket, or a data channel) and handshake: on success
   * it is the session's transport (the old one, on another path, is
   * closed) and null is returned; else why not. A transport that drops
   * later calls lost().
   */
  private dial(open: () => MsgSocket | Promise<MsgSocket>, path: TunnelPath, timeout: number): Promise<string | null> {
    const started = performance.now();
    const report = (why: string | null) => {
      if (path !== "relay") this.o.onPath?.(this.path, { path, ok: why === null, why: why ?? "", ms: Math.round(performance.now() - started) });
    };
    let made: Promise<MsgSocket>;
    try {
      made = Promise.resolve(open());
    } catch (e) {
      made = Promise.reject(e);
    }
    const bound = new Promise<string>((r) => {
      const t = setTimeout(() => r(path === "direct" ? "no answer on this machine" : path === "webrtc" ? "the direct connection (WebRTC) did not open in time" : "the relay did not answer"), timeout);
      void made.finally(() => clearTimeout(t)).catch(() => {});
    });
    return Promise.race([made.then((ws) => ({ ws }), (e) => ({ err: e instanceof Error ? e.message : String(e) })), bound.then((why) => ({ err: why }))]).then((r) => {
      if ("err" in r) {
        void made.then((ws) => ws.close(), () => {});
        report(r.err as string);
        return r.err as string;
      }
      return this.handshake(r.ws, path, Math.max(1000, timeout - (performance.now() - started)), started, report);
    });
  }

  private handshake(ws: MsgSocket, path: TunnelPath, timeout: number, started: number, report: (why: string | null) => void): Promise<string | null> {
    return new Promise((resolve) => {
      ws.binaryType = "arraybuffer";
      let transport: Transport | null = null;
      let init: Initiator | null = null;
      let settled = false;
      let failWhy = "";
      let opened = false;
      const settle = (why: string | null) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        if (why !== null) {
          try {
            ws.close();
          } catch {
            /* closed */
          }
        }
        report(why);
        resolve(why);
      };
      const fail = (why: string) => {
        failWhy ||= why;
        if (!settled) return settle(why);
        try {
          ws.close();
        } catch {
          /* closed */
        }
      };
      const timer = setTimeout(() => settle(path === "direct" ? "no answer on this machine" : path === "webrtc" ? "no answer on the direct connection (WebRTC)" : "the relay did not answer"), timeout);
      const start = async () => {
        opened = true;
        try {
          init = new Initiator(this.o.device, this.o.hostDH);
          const hello = { v: TUNNEL_VERSION, session: this.session.id || undefined, recv: this.session.recv };
          ws.send(await init.writeMessage(utf8(JSON.stringify(hello))));
        } catch (e) {
          fail("handshake: " + String(e));
        }
      };
      // A data channel arrives open; a WebSocket opens later.
      if (ws.readyState === 1) void start();
      else ws.onopen = () => void start();
      let chain: Promise<void> = Promise.resolve();
      ws.onmessage = (ev) => {
        const m = new Uint8Array(ev.data as ArrayBuffer) as Bytes;
        chain = chain
          .then(async () => {
            if (failWhy || (settled && this.ws !== ws)) return;
            if (!transport) {
              if (!init) return fail("a message before the handshake");
              const r = await init.readMessage(m);
              if (settled) return; // timed out meanwhile
              const w = JSON.parse(dec.decode(r.payload));
              if (w.v !== TUNNEL_VERSION || typeof w.session !== "string" || !w.session) {
                if (path === "relay") this.cause = "version";
                return fail("the host speaks another tunnel version: update dun-acp on it");
              }
              transport = new Transport(r.send, r.recv);
              const t = transport;
              if (!(w.resumed && w.session === this.session.id)) {
                // A new session: the host restarted (or this is the first);
                // the old one's streams close, and their owners reconnect.
                if (this.session.id) {
                  this.session.close("the host restarted", false);
                  this.session = this.watched(new Session());
                  this.mux = new Mux(this.session);
                }
                this.session.id = w.session;
                this.freshSession = true;
              }
              // This socket is the transport now; the other path's goes.
              const old = this.ws;
              this.ws = ws;
              this.session.detach();
              if (old && old !== ws) old.close();
              if (path === "relay") this.relayCode = 0;
              const pathChanged = this.path !== path;
              this.path = path;
              this.handshakeMs[path] = Math.round(performance.now() - started);
              this.session.attach(
                {
                  send: (f) => {
                    if (this.ws !== ws) return;
                    t.encrypt(f).then(
                      (c) => this.ws === ws && ws.readyState === 1 && ws.send(c),
                      () => fail("encrypt"),
                    );
                  },
                },
                Number(w.recv) || 0,
              );
              settle(null);
              if (pathChanged && path === "relay") this.o.onPath?.(path);
              return;
            }
            const p = await transport.decrypt(m);
            this.session.receive(p);
          })
          .catch((e) => fail(e instanceof ProtocolError ? "protocol" : "the tunnel broke: " + String(e)));
      };
      ws.onclose = (ev) => {
        if (path === "relay" && ev.code >= 4000) this.relayCode = ev.code;
        // The host closed the channel before its answer to the handshake:
        // its list of the system has no such device (the relay closes the
        // device's side cleanly after the host's close).
        const refused = path === "relay" && opened && !transport && !failWhy && (ev.code === 1000 || ev.code === 1005);
        if (path === "relay" && !transport) {
          this.cause = ev.code === 4403 ? "not_admitted" : ev.code === 4410 ? "removed" : ev.code === 4404 ? "offline" : refused ? "refused" : !opened && ev.code === 1006 ? "relay_down" : this.cause === "version" ? "version" : "";
        }
        const why =
          path === "direct"
            ? failWhy || (ev.code === 1006 && !transport ? "nothing answered on this machine (or the browser blocked it)" : "the direct connection closed")
            : path === "webrtc"
              ? failWhy || ev.reason || "the direct connection (WebRTC) closed"
            : ev.code === 4403
              ? "this relay is invite-only and this system is not admitted: redeem an invite in the System dialog"
              : ev.code === 4410
                ? "the system removed this host at the relay"
                : ev.code === 4404
                  ? "the host is not connected to the relay"
                  : refused
                    ? "the host refused this device: its list of the system does not have it"
                    : !opened && ev.code === 1006 && !transport
                      ? "the relay did not answer"
                      : failWhy || "reconnecting";
        if (!settled) return settle(why);
        if (this.ws !== ws) return; // replaced by the other path
        this.ws = null;
        this.session.detach();
        this.lost(why);
      };
    });
  }

  /** Opens a stream (queued until the tunnel is up). */
  open(o: OpenMsg, h: StreamHandler): { id: number; mux: Mux } {
    const mux = this.mux;
    return { id: mux.open(o, h), mux };
  }
}

/** A WebSocket over a tunnel stream, with the parts of WebSocket's API the desk uses. */
export class TunnelSocket extends EventTarget {
  /** Inside a host's tunnel: the tunnel says when the host is lost, not a dial bound (acp.ts dialBound). */
  readonly tunneled = true;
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
export function tunnelFetch(tunnel: HostTunnel, path: string, init: RequestInit = {}): Promise<Response> {
  return tunnelRequest(path, init, () => streamFetch(tunnel, path, init)); // the debug panel's Network (debug/)
}

async function streamFetch(tunnel: HostTunnel, path: string, init: RequestInit): Promise<Response> {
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
            try {
              for (const p of pending) c.enqueue(p);
              if (ended) c.close();
            } catch {
              /* cancelled before it started */
            }
          },
          cancel() {
            r.mux.reset(r.id, 1000, "cancelled");
          },
        });
        resolve(new Response(rs, { status: hd.status, headers: hs }));
      },
      data: (_b, chunk) => {
        if (ended) return; // nothing after the end
        if (!ctl) return void pending.push(chunk);
        try {
          ctl.enqueue(chunk);
        } catch {
          /* the reader went away */
        }
      },
      end: () => {
        if (ended) return;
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
