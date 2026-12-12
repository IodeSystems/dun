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

export class AcpConn {
  private ws: WebSocket | null = null;
  private next = 1;
  private pending = new Map<number, Pending>();
  private wantOpen = true;
  private retry = 500;
  init: any = null;
  state: ConnState = "closed";

  constructor(
    /** Names it in errors: "agent @ host". */
    readonly agent: string,
    private h: Handlers,
    private url: string,
  ) {}

  /** Connects, initializes, and reconnects with backoff when dropped. */
  start() {
    this.wantOpen = true;
    this.connect();
  }

  stop() {
    this.wantOpen = false;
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
    ws.onopen = async () => {
      try {
        this.init = await this.request("initialize", {
          protocolVersion: PROTOCOL_VERSION,
          clientCapabilities: { fs: { readTextFile: false, writeTextFile: false }, terminal: false, elicitation: { form: {} } },
          clientInfo: { name: "dun-acp-desk", title: "dun-acp desk" },
        });
        this.retry = 500;
        this.setState("open");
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
        setTimeout(() => this.wantOpen && this.connect(), this.retry);
        this.retry = Math.min(this.retry * 2, 15000);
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
