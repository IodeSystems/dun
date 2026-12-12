// What feeds the debug recorder (recorder.ts) from the page: the page's
// fetch and WebSocket (every request and socket the desk makes, the
// relay's and the direct path's included), the tunnels' fetches and
// sockets (relay/tunnel.ts calls tunnelRequest and watchSocket), the
// browser's long tasks and layout shifts, console errors and warnings,
// uncaught errors and rejections, and the person's input (what makes a
// second not idle). Installed once, first thing (main.tsx).

import { rec, type SockKind } from "./recorder";

let installed = false;

/** Byte length of a frame without copying it. */
function sizeOf(d: unknown): number {
  if (typeof d === "string") return d.length; // UTF-16 units: close enough, and free
  if (d instanceof ArrayBuffer) return d.byteLength;
  if (ArrayBuffer.isView(d)) return d.byteLength;
  if (typeof Blob !== "undefined" && d instanceof Blob) return d.size;
  return 0;
}

/**
 * Follows a WebSocket (or the tunnel's look-alike): opens, closes with
 * their code and reason, and frames in and out. Never the frames' content.
 */
export function watchSocket<T extends { addEventListener: EventTarget["addEventListener"]; send: (d: any) => void; url: string }>(ws: T, kind: SockKind): T {
  const url = ws.url;
  let wasOpen = false;
  ws.addEventListener("open", () => {
    wasOpen = true;
    rec.sockOpen(kind, url);
  });
  ws.addEventListener("message", (ev: Event) => rec.frame(kind, url, "in", sizeOf((ev as MessageEvent).data)));
  ws.addEventListener("error", () => rec.sockError(kind, url));
  ws.addEventListener("close", (ev: Event) => {
    const c = ev as CloseEvent;
    rec.sockClose(kind, url, c.code, c.reason, wasOpen);
  });
  const send = ws.send;
  ws.send = function (this: T, d: any) {
    rec.frame(kind, url, "out", sizeOf(d));
    return send.call(this, d);
  };
  return ws;
}

/** A fetch through a host's tunnel (relay/tunnel.ts tunnelFetch). */
export async function tunnelRequest(path: string, init: RequestInit, f: () => Promise<Response>): Promise<Response> {
  const t0 = rec.now();
  const method = (init.method ?? "GET").toUpperCase();
  try {
    const r = await f();
    rec.request({ via: "tunnel", method, url: path, status: r.status, ms: rec.now() - t0, bytes: lengthOf(r) });
    return r;
  } catch (e) {
    rec.request({ via: "tunnel", method, url: path, status: 0, ms: rec.now() - t0, bytes: null, error: String((e as Error)?.message ?? e) });
    throw e;
  }
}

function lengthOf(r: Response): number | null {
  const n = Number(r.headers.get("content-length"));
  return Number.isFinite(n) && r.headers.has("content-length") ? n : null;
}

function wsKind(url: string): SockKind {
  try {
    const u = new URL(url, location.href);
    if (u.pathname.startsWith("/relay/")) return "relay";
    if (u.pathname.startsWith("/tunnel/")) return "direct";
  } catch {
    /* ws */
  }
  return "ws";
}

/** Installs the page's hooks. Idempotent. */
export function install() {
  if (installed || typeof window === "undefined") return;
  installed = true;

  // fetch: method, path, status, time, the answer's declared size.
  const f0 = window.fetch.bind(window);
  window.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
    const t0 = rec.now();
    const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
    const method = (init?.method ?? (input instanceof Request ? input.method : "GET")).toUpperCase();
    try {
      const r = await f0(input, init);
      rec.request({ via: "http", method, url, status: r.status, ms: rec.now() - t0, bytes: lengthOf(r) });
      return r;
    } catch (e) {
      rec.request({ via: "http", method, url, status: 0, ms: rec.now() - t0, bytes: null, error: String((e as Error)?.message ?? e) });
      throw e;
    }
  };

  // WebSocket: the page's own, the relay's and the direct path's.
  const WS0 = window.WebSocket;
  class WatchedSocket extends WS0 {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols);
      watchSocket(this, wsKind(String(url)));
    }
  }
  window.WebSocket = WatchedSocket as typeof WebSocket;

  // Errors.
  addEventListener("error", (ev) => {
    const e = (ev as ErrorEvent).error;
    rec.error("error", (ev as ErrorEvent).message || String(e), e?.stack);
    hooks.uncaught?.(e ?? (ev as ErrorEvent).message, "error");
  });
  addEventListener("unhandledrejection", (ev) => {
    const r = (ev as PromiseRejectionEvent).reason;
    rec.error("rejection", r?.message ?? String(r), r?.stack);
    hooks.uncaught?.(r, "unhandledrejection");
  });
  for (const level of ["error", "warn"] as const) {
    const orig = console[level].bind(console);
    console[level] = (...args: unknown[]) => {
      try {
        const msg = args.map((a) => (a instanceof Error ? a.message : typeof a === "string" ? a : safeJSON(a))).join(" ");
        const err = args.find((a): a is Error => a instanceof Error);
        rec.error(level === "error" ? "console.error" : "console.warn", msg, err?.stack);
      } catch {
        /* never let the recorder break a log */
      }
      orig(...args);
    };
  }

  // The person's input: a second with any is not idle.
  for (const t of ["keydown", "pointerdown", "pointermove", "wheel", "input", "scroll", "resize", "focus", "visibilitychange"]) addEventListener(t, () => rec.input(), { capture: true, passive: true });

  // Long tasks and layout shifts.
  try {
    new PerformanceObserver((l) => {
      for (const e of l.getEntries()) rec.longTask(e.duration, e.startTime);
    }).observe({ type: "longtask", buffered: true });
  } catch {
    /* not in this browser */
  }
  try {
    new PerformanceObserver((l) => {
      for (const e of l.getEntries() as any[]) if (!e.hadRecentInput) rec.layoutShift(e.value, e.startTime);
    }).observe({ type: "layout-shift", buffered: true });
  } catch {
    /* not in this browser */
  }
}

function safeJSON(a: unknown): string {
  try {
    return JSON.stringify(a)?.slice(0, 500) ?? String(a);
  } catch {
    return String(a);
  }
}

/** Set by report.ts: an uncaught error, to send on (aw4). */
export const hooks: { uncaught?: (e: unknown, where: string) => void } = {};
