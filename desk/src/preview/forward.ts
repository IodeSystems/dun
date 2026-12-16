// A port on another host, opened at localhost here (docs/dun-acp.md
// "Forwarding a port to this machine"; Carl 2026-12-15: "if we have a
// dun-acp agent at the local box, this enables us to tunnel to that and
// directly open links in the native browser"). As ssh -L: this machine's
// dun-acp listens on 127.0.0.1 (GET /forward/listen), and the desk carries
// each connection to it to the session host's port (GET /forward/conn here,
// GET /forward/dial there), a socket to each end. Host-to-host links would
// carry it without the desk; they are not built (docs/relay.md).
//
// A forward lives while the desk is open, and closes after forwardIdle with
// no connection, or when the person closes it (the preview window's bar).

import { hostPath, wsURL } from "../hosts";
import { gwSocket } from "../net";
import * as hostless from "../relay/app";
import * as store from "../store";
import { localURL, thisMachine } from "./local";

export const forwardIdle = 30 * 60_000;

export interface Forward {
  key: string; // remote:port
  remote: string;
  port: number; // on the remote host
  local: string; // this machine's host
  bound: number; // on this machine (port, or another when it is taken)
  conns: number;
}

interface Live extends Forward {
  ws: WebSocket;
  ready: Promise<number>;
  idle?: ReturnType<typeof setTimeout>;
}

const live = new Map<string, Live>();
const subs = new Set<() => void>();
const changed = () => subs.forEach((f) => f());

export function subscribe(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

/** The forwards open now. */
export function forwards(): Forward[] {
  return [...live.values()].filter((f) => f.bound > 0).map(({ key, remote, port, local, bound, conns }) => ({ key, remote, port, local, bound, conns }));
}

export const forwardOf = (remote: string, port: number) => forwards().find((f) => f.remote === remote && f.port === port);

/** The host on the machine this browser runs on, if one is connected (preview/local.ts); null if none. */
export function localHost(): string | null {
  if (hostless.active()) return hostless.get().hosts.find((h) => thisMachine(h.label))?.label ?? null;
  const self = store.get().host;
  return self && thisMachine(self) ? self : null;
}

/** Whether a port on remote can be opened here through a forward. */
export const canForward = (remote: string) => !thisMachine(remote) && localHost() !== null;

const sock = (host: string, route: string) => {
  const ws = gwSocket(wsURL(hostPath(host, route)));
  ws.binaryType = "arraybuffer";
  return ws;
};

/** Forwards remote's port to this machine: the local port it listens on. */
export function forwardPort(remote: string, port: number): Promise<number> {
  const key = `${remote}:${port}`;
  const have = live.get(key);
  if (have) return have.ready;
  const local = localHost();
  if (!local) return Promise.reject(new Error("no dun-acp on this machine is connected"));
  const ws = sock(local, `forward/listen?any=1&port=${port}`);
  const f: Live = { key, remote, port, local, bound: 0, conns: 0, ws, ready: Promise.resolve(0) };
  const idle = () => {
    clearTimeout(f.idle);
    if (f.conns === 0) f.idle = setTimeout(() => closeForward(key), forwardIdle);
  };
  f.ready = new Promise<number>((resolve, reject) => {
    ws.onmessage = (ev) => {
      let m: { port?: number; conn?: string };
      try {
        m = JSON.parse(String(ev.data));
      } catch {
        return;
      }
      if (m.port) {
        f.bound = m.port;
        idle();
        changed();
        resolve(m.port);
      } else if (m.conn) {
        f.conns++;
        clearTimeout(f.idle);
        changed();
        pipe(sock(local, `forward/conn?id=${encodeURIComponent(m.conn)}`), sock(remote, `forward/dial?port=${port}`), () => {
          f.conns--;
          idle();
          changed();
        });
      }
    };
    ws.onclose = () => {
      reject(new Error(`this machine's dun-acp could not listen for localhost:${port}`));
      if (live.get(key) === f) {
        clearTimeout(f.idle);
        live.delete(key);
        changed();
      }
    };
  });
  live.set(key, f);
  return f.ready;
}

/** Closes a forward: its port here and its connections. */
export function closeForward(key: string) {
  const f = live.get(key);
  if (!f) return;
  clearTimeout(f.idle);
  live.delete(key);
  f.ws.close();
  changed();
}

/** Carries a and b's binary messages to each other; one closing closes the other. */
export function pipe(a: WebSocket, b: WebSocket, done: () => void) {
  const held: { to: WebSocket; data: ArrayBuffer }[] = [];
  let over = false;
  const end = () => {
    if (over) return;
    over = true;
    a.close();
    b.close();
    done();
  };
  const flush = () => {
    for (let i = 0; i < held.length; ) {
      if (held[i].to.readyState !== WebSocket.OPEN) {
        i++;
        continue;
      }
      held[i].to.send(held[i].data);
      held.splice(i, 1);
    }
  };
  const send = (to: WebSocket, data: ArrayBuffer) => {
    if (to.readyState === WebSocket.OPEN && held.every((h) => h.to !== to)) to.send(data);
    else held.push({ to, data });
  };
  a.onmessage = (ev) => send(b, ev.data as ArrayBuffer);
  b.onmessage = (ev) => send(a, ev.data as ArrayBuffer);
  a.onopen = b.onopen = flush;
  a.onclose = b.onclose = a.onerror = b.onerror = end;
}

/**
 * Opens remote's port in a tab of its own, at localhost here, through a
 * forward. The tab is opened at once (a popup blocker allows only a
 * click's own window) and sent to the port when the forward listens; on a
 * failure it closes, and the error is thrown.
 */
export async function openForwarded(remote: string, port: number, urlPath?: string) {
  const tab = window.open("about:blank", "_blank");
  if (tab) tab.opener = null;
  try {
    const bound = await forwardPort(remote, port);
    const url = localURL(bound, urlPath);
    if (tab) tab.location.href = url;
    else window.open(url, "_blank", "noopener,noreferrer");
  } catch (e) {
    tab?.close();
    throw e;
  }
}

const loopbackHost = /^(localhost|127\.\d+\.\d+\.\d+|\[::1\]|0\.0\.0\.0)$/;

/**
 * How url, as host's own browser sees it, opens in this browser: "direct"
 * (the web, or a port when host is this machine), "forward" (a port on
 * another host, through this machine's dun-acp), or "" (a port elsewhere
 * with no dun-acp here to forward it; or not http).
 */
export function mineHow(host: string, url: string): "direct" | "forward" | "" {
  let u: URL;
  try {
    u = new URL(url);
  } catch {
    return "";
  }
  if (u.protocol !== "http:" && u.protocol !== "https:") return "";
  if (!loopbackHost.test(u.hostname) || thisMachine(host)) return "direct";
  return canForward(host) ? "forward" : "";
}

/** Opens url, as host's browser sees it, in a tab of this browser (mineHow). */
export async function openMine(host: string, url: string) {
  const how = mineHow(host, url);
  if (how === "direct") {
    window.open(url, "_blank", "noopener,noreferrer");
    return;
  }
  if (how !== "forward") throw new Error(`${url} is on ${host}'s loopback, and no dun-acp on this machine is connected to forward it`);
  const u = new URL(url);
  const port = Number(u.port) || (u.protocol === "https:" ? 443 : 80);
  await openForwarded(host, port, u.pathname + u.search + u.hash);
}
