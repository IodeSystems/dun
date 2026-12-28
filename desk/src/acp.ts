// An ACP connection to one agent on a gateway, over the remote transport
// RFD's WebSocket: one JSON-RPC message per text frame, initialize first.
// The gateway's cookie carries the token, so the page never holds it.

import { hostPath, wsURL } from "./hosts";
import { gwSocket } from "./net";
import { rec } from "./debug/recorder";

export type Json = unknown;

export interface RpcError {
  code: number;
  message: string;
  data?: Json;
}

export class AcpError extends Error {
  constructor(public rpc: RpcError) {
    super(errorText(rpc));
  }
}

// errorText is the agent's own words when it gave any: "Internal error"
// alone tells the person nothing, the data's error or message does.
export function errorText(rpc: RpcError): string {
  const d = rpc.data;
  if (typeof d === "string" && d) return d;
  if (d && typeof d === "object" && !Array.isArray(d)) {
    const o = d as Record<string, Json>;
    for (const k of ["error", "message", "details"]) {
      if (typeof o[k] === "string" && o[k]) return o[k] as string;
    }
  }
  return rpc.message;
}

interface Pending {
  resolve: (v: Json) => void;
  reject: (e: Error) => void;
}

export type ConnState = "connecting" | "open" | "closed";

export interface Handlers {
  /** A notification from the agent (session/update, _dunacp/…). */
  notify(method: string, params: any): void;
  /** A request from the agent; resolve with its result or throw an AcpError. */
  request(method: string, params: any, id: string): Promise<Json>;
  /** The connection opened (initialized) or closed. */
  state(s: ConnState, init?: any): void;
}

/** The protocol version this desk speaks. */
export const PROTOCOL_VERSION = 1;

/** An agent's ACP endpoint on host, through the desk's gateway. */
export function agentURL(host: string, agent: string, base = location.href): string {
  return wsURL(hostPath(host, `a/${encodeURIComponent(agent)}/acp`), base);
}

// Reconnecting (Carl 2026-12-11: "reconnecting takes FOREVER"): the
// first retry is quick and the wait grows to at most RETRY_MAX_MS, not
// the 15 s it was; a dial that hangs is dropped after DIAL_TIMEOUT_MS; and
// every waiting connection dials at once when the tab is shown again, the
// window is focused, or the network comes back (a laptop waking, Wi-Fi
// rejoined), since a hidden tab's timers are throttled.
export const RETRY_FIRST_MS = 250;
export const RETRY_MAX_MS = 4000;
export const DIAL_TIMEOUT_MS = 8000;
/**
 * How long a dial may take before it is dropped: DIAL_TIMEOUT_MS for a
 * WebSocket of its own; none (0) for a stream inside a host's tunnel
 * (relay/tunnel.ts TunnelSocket), whose tunnel delivers the answer,
 * however slow, or closes the stream when its session ends. Dropping a
 * slow one and dialing again made a host slower than 8 s unreachable
 * (docs/relay.md "What counts as lost").
 */
export function dialBound(ws: WebSocket): number {
  return (ws as { tunneled?: boolean }).tunneled ? 0 : DIAL_TIMEOUT_MS;
}
export function nextRetry(ms: number): number {
  return Math.min(ms * 2, RETRY_MAX_MS);
}
const live = new Set<AcpConn>();
const wakers = new Set<() => void>();
/** Calls f each time the desk wakes (wakeAll): the tab shown, the window focused, the network back. */
export function onWake(f: () => void) {
  wakers.add(f);
}
/** Dials every waiting connection now (wake on each), and tells the others that wait on a wake (onWake). */
export function wakeAll() {
  for (const c of live) c.wake();
  for (const f of wakers) f();
}
if (typeof window !== "undefined") {
  window.addEventListener("online", wakeAll);
  window.addEventListener("focus", wakeAll);
  window.addEventListener("pageshow", wakeAll);
  document.addEventListener("visibilitychange", () => document.visibilityState === "visible" && wakeAll());
}

export class AcpConn {
  private ws: WebSocket | null = null;
  private next = 1;
  private pending = new Map<number, Pending>();
  private wantOpen = true;
  private retry = RETRY_FIRST_MS;
  private timer: ReturnType<typeof setTimeout> | undefined;
  init: any = null;
  state: ConnState = "closed";
  /** What the last initialize sent asked: ACP's host-wide pushes or not. */
  private asked: boolean | undefined;

  constructor(
    /** Names it in errors: "agent @ host". */
    readonly agent: string,
    private h: Handlers,
    private url: string,
    /**
     * Whether initialize asks for the host-wide pushes
     * (_meta["dunacp/sessions"]: _dunacp/sessions, _dun/model,
     * _dunacp/trust); model/live.ts says, per host. Yes by default.
     */
    private pushes: () => boolean = () => true,
  ) {}

  private initialize(): Promise<any> {
    const ask = this.pushes();
    this.asked = ask;
    return this.request("initialize", {
      protocolVersion: PROTOCOL_VERSION,
      // _meta: the host-wide pushes (internal/acpgw/sidebar.go sideTopics), unless the subscriptions carry them (model/live.ts).
      clientCapabilities: { fs: { readTextFile: false, writeTextFile: false }, terminal: false, elicitation: { form: {} }, _meta: ask ? { "dunacp/sessions": true } : {} },
      clientInfo: { name: "dun-acp-desk", title: "dun-acp desk" },
    });
  }

  /**
   * Initializes again when what it asked differs from pushes() now: the
   * gateway's hub replaces what this connection asked before. Resolves
   * when it is answered, at once when there is nothing to send or it is
   * not open (its next initialize asks what pushes() says then).
   */
  async askPushes(): Promise<void> {
    if (this.state !== "open" || this.asked === this.pushes()) return;
    try {
      this.init = await this.initialize();
    } catch {
      /* closed meanwhile: its next initialize asks */
    }
    if (this.state === "open" && this.asked !== this.pushes()) return this.askPushes();
  }

  /** Connects, initializes, and reconnects with backoff when dropped. */
  start() {
    this.wantOpen = true;
    live.add(this);
    this.connect();
  }

  /**
   * Dials now, past the backoff, when it is waiting to (the tab came back,
   * the network did, the person asked). A dial already under way is left.
   */
  wake() {
    if (!this.wantOpen || this.state !== "closed") return;
    clearTimeout(this.timer);
    this.retry = RETRY_FIRST_MS;
    this.connect();
  }

  stop() {
    this.wantOpen = false;
    live.delete(this);
    clearTimeout(this.timer);
    this.ws?.close();
  }

  private setState(s: ConnState) {
    this.state = s;
    this.h.state(s, this.init);
  }

  private connect() {
    this.setState("connecting");
    const ws = gwSocket(this.url);
    this.ws = ws;
    // A dial that neither opens nor fails (a dead route, a sleeping relay)
    // is given up after a while, so the next one starts.
    const bound = dialBound(ws);
    const dial = bound ? setTimeout(() => ws.readyState === WebSocket.CONNECTING && ws.close(), bound) : undefined;
    ws.addEventListener("open", () => clearTimeout(dial));
    ws.addEventListener("close", () => clearTimeout(dial));
    ws.onopen = async () => {
      try {
        this.init = await this.initialize();
        this.retry = RETRY_FIRST_MS;
        this.setState("open");
        void this.askPushes(); // pushes() changed while it was asked
      } catch {
        ws.close();
      }
    };
    ws.onmessage = (ev) => this.onMessage(String(ev.data));
    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.ws = null;
      for (const p of this.pending.values()) p.reject(new Error("the connection closed"));
      this.pending.clear();
      this.setState("closed");
      if (this.wantOpen) {
        rec.retry(`acp ${this.agent}`, this.retry, "the connection closed"); // the debug panel (debug/)
        clearTimeout(this.timer);
        this.timer = setTimeout(() => this.wantOpen && this.state === "closed" && this.connect(), this.retry);
        this.retry = nextRetry(this.retry);
      }
    };
  }

  private send(m: object) {
    this.ws?.send(JSON.stringify({ jsonrpc: "2.0", ...m }));
  }

  request<T = any>(method: string, params?: Json): Promise<T> {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return Promise.reject(new Error(`${this.agent} is not connected`));
    const id = this.next++;
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, { resolve: resolve as (v: Json) => void, reject });
      this.send({ id, method, params });
    });
  }

  notify(method: string, params?: Json) {
    this.send({ method, params });
  }

  private async onMessage(text: string) {
    let m: any;
    try {
      m = JSON.parse(text);
    } catch {
      return;
    }
    if (m.method && m.id !== undefined && m.id !== null) {
      try {
        const result = await this.h.request(m.method, m.params, JSON.stringify(m.id));
        this.send({ id: m.id, result: result ?? null });
      } catch (e) {
        const rpc = e instanceof AcpError ? e.rpc : { code: -32603, message: String(e) };
        this.send({ id: m.id, error: rpc });
      }
      return;
    }
    if (m.method) {
      this.h.notify(m.method, m.params);
      return;
    }
    const p = this.pending.get(m.id);
    if (!p) return;
    this.pending.delete(m.id);
    if (m.error) p.reject(new AcpError(m.error));
    else p.resolve(m.result);
  }
}
