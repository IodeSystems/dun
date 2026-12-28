// A graphql-transport-ws client (docs/dun-acp.md "The subscriptions";
// https://github.com/enisdenjo/graphql-ws/blob/master/PROTOCOL.md), written
// here so the hostless bundle carries no graphql-ws: one socket to a
// host's /api/graphql on gwSocket (the tunnel in the hostless app), any
// number of subscriptions on it. It does not reconnect: its owner
// (model/live.ts) decides what a closed socket means.
//
// Liveness: gat sends no ping, so the desk does. A ping every PING_MS
// after the ack; a socket that sent nothing since the last one (no pong,
// no message) is dead and closed. One that is not acknowledged by the
// first ping's time is closed too. Not a socket inside a host's tunnel
// (the hostless app): its tunnel says when the host is lost, and a late
// pong there is a slow host, whose resubscribe would read its model again
// (docs/relay.md "What counts as lost").

import { dialBound } from "../acp";
import { hostPath, wsURL } from "../hosts";
import { gwSocket } from "../net";
import type { TypedDocumentString } from "./graphql";

export const PROTOCOL = "graphql-transport-ws";
/** How often the desk pings an acknowledged socket; one with nothing heard since the last is closed. */
export const PING_MS = 30_000;

export interface Sink<R> {
  next(data: R): void;
  /** The subscription failed or ended (an error frame, a complete, the socket closed): it will send nothing more. */
  end(why: string): void;
}

interface Sub {
  payload: { query: string; variables: unknown };
  sink: Sink<any>;
}

/** A host's /api/graphql socket, by the desk's path to it. */
export function hostSocketURL(host: string): string {
  return wsURL(hostPath(host, "api/graphql"));
}

export class GqlSocket {
  private ws: WebSocket;
  private subs = new Map<string, Sub>();
  private next = 1;
  private acked = false;
  private heard = false;
  private timer: ReturnType<typeof setInterval> | undefined;
  private done = false;
  private tunneled = false; // inside a host's tunnel: the tunnel's liveness, not the pong's

  constructor(
    url: string,
    /** The socket closed: every subscription on it has ended. */
    private onClose: (why: string) => void,
  ) {
    const ws = gwSocket(url, PROTOCOL);
    this.ws = ws;
    const bound = dialBound(ws);
    this.tunneled = !bound;
    const dial = bound ? setTimeout(() => ws.readyState === WebSocket.CONNECTING && this.close("the dial did not open"), bound) : undefined;
    ws.onopen = () => {
      clearTimeout(dial);
      this.send({ type: "connection_init", payload: {} });
      this.timer = setInterval(() => this.tick(), PING_MS);
    };
    ws.onmessage = (ev) => this.onMessage(String(ev.data));
    ws.onclose = () => {
      clearTimeout(dial);
      this.end("the socket closed");
    };
  }

  /** Subscribes doc with vars; the unsubscribe (a complete sent). */
  subscribe<R, V>(doc: TypedDocumentString<R, V>, vars: V, sink: Sink<R>): () => void {
    const id = String(this.next++);
    const sub: Sub = { payload: { query: doc.toString(), variables: vars ?? {} }, sink };
    this.subs.set(id, sub);
    if (this.acked) this.send({ id, type: "subscribe", payload: sub.payload });
    return () => {
      if (!this.subs.delete(id)) return;
      if (this.acked) this.send({ id, type: "complete" });
    };
  }

  /** Closes the socket; its subscriptions end with why. */
  close(why = "closed by the desk") {
    this.ws.close();
    this.end(why);
  }

  private tick() {
    if ((!this.acked || !this.heard) && !this.tunneled) return this.close(this.acked ? "no pong" : "not acknowledged");
    this.heard = false;
    this.send({ type: "ping" });
  }

  private end(why: string) {
    if (this.done) return;
    this.done = true;
    clearInterval(this.timer);
    const subs = [...this.subs.values()];
    this.subs.clear();
    for (const s of subs) s.sink.end(why);
    this.onClose(why);
  }

  private send(m: object) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(m));
  }

  private onMessage(text: string) {
    let m: any;
    try {
      m = JSON.parse(text);
    } catch {
      return;
    }
    this.heard = true;
    switch (m?.type) {
      case "connection_ack":
        this.acked = true;
        for (const [id, s] of this.subs) this.send({ id, type: "subscribe", payload: s.payload });
        return;
      case "ping":
        return this.send({ type: "pong" });
      case "next": {
        const s = this.subs.get(m.id);
        if (!s) return;
        const err = m.payload?.errors?.[0];
        if (err && m.payload?.data == null) return this.drop(m.id, String(err.message ?? "error"));
        return s.sink.next(m.payload?.data);
      }
      case "error":
        return this.drop(m.id, String(m.payload?.[0]?.message ?? "error"));
      case "complete":
        return this.drop(m.id, "completed");
    }
  }

  private drop(id: string, why: string) {
    const s = this.subs.get(id);
    if (!s) return;
    this.subs.delete(id);
    s.sink.end(why);
  }
}
