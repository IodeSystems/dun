// The debug recorder (docs/dun-acp.md "The debug panel"; Carl 2026-12-11:
// "shift shift d for debug so we can get app.dun debug logs - network,
// rendering, timings, etc"). Always on, and cheap: each event is a
// counter bump or a push into a bounded ring, with no timer and nothing
// that makes React render. Per-second figures are buckets rolled forward
// lazily, when an event or a reader asks. The panel (Panel.tsx) reads it
// a few times a second while it is open; closed, nothing reads it.
//
// Everything kept is redacted as it is kept (redact.ts): a path, never a
// body, header or query value.

import { redactText, redactURL } from "./redact";

/** A bounded buffer: the newest max items, oldest first. */
export class Ring<T> {
  private buf: T[] = [];
  private start = 0;
  dropped = 0;
  constructor(readonly max: number) {}
  push(v: T) {
    if (this.buf.length < this.max) this.buf.push(v);
    else {
      this.buf[this.start] = v;
      this.start = (this.start + 1) % this.max;
      this.dropped++;
    }
  }
  get length() {
    return this.buf.length;
  }
  items(): T[] {
    return this.start === 0 ? this.buf.slice() : this.buf.slice(this.start).concat(this.buf.slice(0, this.start));
  }
  last(): T | undefined {
    if (!this.buf.length) return undefined;
    return this.buf[(this.start + this.buf.length - 1) % this.buf.length];
  }
  clear() {
    this.buf = [];
    this.start = 0;
    this.dropped = 0;
  }
}

export interface Request {
  t: number; // ms since the page's start (performance.now)
  via: "http" | "tunnel";
  method: string;
  path: string; // redacted
  status: number; // 0: it failed
  ms: number;
  bytes: number | null; // the answer's Content-Length, when it said
  error?: string;
}

export type SockKind = "ws" | "tunnel-ws" | "relay" | "direct" | "webrtc";

export interface SockEvent {
  t: number;
  kind: SockKind;
  url: string;
  event: "open" | "close" | "error" | "retry";
  code?: number;
  reason?: string;
}

export interface SockStat {
  url: string;
  kind: SockKind;
  opens: number;
  closes: number;
  open: number; // sockets open now
  inFrames: number;
  outFrames: number;
  inBytes: number;
  outBytes: number;
  lastClose?: string;
  recentOpens: number[]; // times of the last opens, for a reconnect loop
}

export interface TunnelStat {
  label: string;
  state: string;
  path: string;
  why: string;
  direct: string;
  /** The WebRTC path: its state, the network it runs over, why not ("failed: ICE failed …"). */
  webrtc: string;
  handshakeMs: Record<string, number>;
  changes: number;
}

export interface Retry {
  t: number;
  what: string;
  delayMs: number;
  why: string;
}

export interface ErrorEntry {
  t: number;
  kind: "error" | "rejection" | "console.error" | "console.warn" | "boundary" | "fetch";
  message: string;
  stack?: string;
  count: number;
}

/** A programmatic scrollTop write: what moved the view, and to where. */
export interface ScrollEvent {
  t: number;
  what: string; // "earlier", "older-page", "kept", "stream" — the cause
  to: number; // scrollTop written to (column-reverse: 0 is the bottom)
  from: number; // scrollTop before the write
}

/** Messages loaded into a session's log: a replay fold, an older page. */
export interface LoadEvent {
  t: number;
  what: string; // "replay", "older-page"
  n: number; // items folded in
  session: string; // the session key, redacted by the caller
}

export interface CompStat {
  id: string;
  commits: number;
  ms: number;
  maxMs: number;
  recent: Ring<number>; // the times of its last commits
}

export interface SessionTiming {
  key: string; // agent @ host · the id's first characters
  newMs?: number; // session/new's round trip
  firstUpdateMs?: number; // from session/new's start to its first session/update
  startup?: { running?: string; elapsedMs: number; done: boolean; summary?: string };
  turn?: { running?: string; elapsedMs: number; done: boolean; summary?: string };
  turns: { firstChunkMs?: number; totalMs?: number; at: number }[];
  firstRenderMs?: number;
}

interface Bucket {
  sec: number;
  commits: number;
  inputs: number;
  mutations: number;
  framesIn: number;
  framesOut: number;
}

/** Idle commits a second above this, sustained, is a render loop. */
export const IDLE_LOOP = 4;
/** A component committing this often, sustained, for a while. */
export const HOT_COMPONENT = 30;
/** Opens of one socket within RECONNECT_WINDOW_MS that are a reconnect loop. */
export const RECONNECT_LOOP = 5;
export const RECONNECT_WINDOW_MS = 60_000;
/** A request this slow is flagged. */
export const SLOW_MS = 3000;
/** A programmatic scroll moving the view this far is a jump (the bounce). */
export const JUMP_PX = 120;
const SECONDS = 120;

export type Flag = { level: "red" | "amber"; id: string; text: string };

export class Recorder {
  now: () => number = () => (typeof performance !== "undefined" ? performance.now() : Date.now());
  requests = new Ring<Request>(500);
  sockEvents = new Ring<SockEvent>(300);
  socks = new Map<string, SockStat>();
  tunnels = new Map<string, TunnelStat>();
  retries = new Ring<Retry>(200);
  errors = new Ring<ErrorEntry>(200);
  longTasks = new Ring<{ t: number; ms: number }>(200);
  shifts = new Ring<{ t: number; value: number }>(200);
  shiftTotal = 0;
  // Scroll: every programmatic scrollTop write (what moved the view and to
  // where), so a disruptive jump is visible with its cause. Scroll: every
  // load of messages into the log (a replay fold, an older page landing).
  scrolls = new Ring<ScrollEvent>(200);
  loads = new Ring<LoadEvent>(200);
  comps = new Map<string, CompStat>();
  sessions = new Map<string, SessionTiming>();
  firstSessionRenderMs?: number;
  totalCommits = 0;
  private buckets = new Ring<Bucket>(SECONDS);
  private cur: Bucket | null = null;
  private errIndex = new Map<string, ErrorEntry>();
  /** Bumped on every change; a reader compares it to skip work. */
  gen = 0;

  // ---- per-second buckets

  private bucket(): Bucket {
    const sec = Math.floor(this.now() / 1000);
    if (this.cur && this.cur.sec === sec) return this.cur;
    if (this.cur) {
      // Seconds with nothing in them are buckets of zeros (at most a ring's worth).
      for (let s = Math.max(this.cur.sec + 1, sec - SECONDS); s < sec; s++) this.buckets.push({ sec: s, commits: 0, inputs: 0, mutations: 0, framesIn: 0, framesOut: 0 });
    }
    this.cur = { sec, commits: 0, inputs: 0, mutations: 0, framesIn: 0, framesOut: 0 };
    this.buckets.push(this.cur);
    return this.cur;
  }

  /** The finished seconds, oldest first (the current one is still filling). */
  seconds(): Bucket[] {
    const b = this.bucket();
    return this.buckets.items().filter((x) => x !== b);
  }

  // ---- inputs: what may make the desk render (frames in, answers, the person)

  input() {
    this.bucket().inputs++;
  }

  // ---- network

  request(r: Omit<Request, "t" | "path"> & { url: string }) {
    const { url, ...rest } = r;
    const e: Request = { ...rest, t: this.now() - r.ms, path: redactURL(url), error: r.error ? redactText(r.error, 300) : undefined };
    this.requests.push(e);
    this.input();
    if (!e.status) this.error("fetch", `${e.method} ${e.path}: ${e.error ?? "failed"}`);
    this.gen++;
  }

  private sock(kind: SockKind, url: string): SockStat {
    const k = kind + " " + url;
    let s = this.socks.get(k);
    if (!s) {
      s = { url, kind, opens: 0, closes: 0, open: 0, inFrames: 0, outFrames: 0, inBytes: 0, outBytes: 0, recentOpens: [] };
      this.socks.set(k, s);
    }
    return s;
  }

  sockOpen(kind: SockKind, rawURL: string) {
    const url = redactURL(rawURL);
    const s = this.sock(kind, url);
    s.opens++;
    s.open++;
    const t = this.now();
    s.recentOpens = [...s.recentOpens.filter((x) => t - x < RECONNECT_WINDOW_MS), t].slice(-20);
    this.sockEvents.push({ t, kind, url, event: "open" });
    this.gen++;
  }

  sockClose(kind: SockKind, rawURL: string, code?: number, reason?: string, wasOpen = true) {
    const url = redactURL(rawURL);
    const s = this.sock(kind, url);
    s.closes++;
    if (wasOpen) s.open = Math.max(0, s.open - 1);
    const r = reason ? redactText(reason, 200) : "";
    s.lastClose = `${code ?? ""}${r ? " " + r : ""}`.trim();
    this.sockEvents.push({ t: this.now(), kind, url, event: "close", code, reason: r || undefined });
    this.gen++;
  }

  sockError(kind: SockKind, rawURL: string) {
    this.sockEvents.push({ t: this.now(), kind, url: redactURL(rawURL), event: "error" });
    this.gen++;
  }

  /** A frame on a socket; in counts as an input. */
  frame(kind: SockKind, rawURL: string, dir: "in" | "out", bytes: number, url = redactURL(rawURL)) {
    const s = this.sock(kind, url);
    const b = this.bucket();
    if (dir === "in") {
      s.inFrames++;
      s.inBytes += bytes;
      b.framesIn++;
      b.inputs++;
    } else {
      s.outFrames++;
      s.outBytes += bytes;
      b.framesOut++;
    }
  }

  retry(what: string, delayMs: number, why = "") {
    this.retries.push({ t: this.now(), what: redactText(what, 200), delayMs, why: redactText(why, 200) });
    this.gen++;
  }

  tunnel(label: string, v: { state: string; path: string; why: string; direct: string; webrtc?: string; handshakeMs: Record<string, number> }) {
    const old = this.tunnels.get(label);
    const why = redactText(v.why, 200);
    const webrtc = redactText(v.webrtc ?? "", 200);
    if (old && old.state === v.state && old.path === v.path && old.why === why && old.direct === v.direct && old.webrtc === webrtc) return;
    this.tunnels.set(label, { label, ...v, why, webrtc, changes: (old?.changes ?? -1) + 1 });
    this.sockEvents.push({ t: this.now(), kind: v.path === "direct" ? "direct" : v.path === "webrtc" ? "webrtc" : "relay", url: `tunnel ${label}`, event: v.state === "open" ? "open" : "close", reason: `${v.state} via ${v.path}${why ? ": " + why : ""}${v.direct ? ` (loopback: ${v.direct})` : ""}${webrtc ? ` (webrtc: ${webrtc})` : ""}` });
    this.gen++;
  }

  // ---- rendering

  /** A React commit of a profiled tree (prof.tsx): its id, and the ms it took. */
  commit(id: string, ms: number) {
    let c = this.comps.get(id);
    if (!c) {
      c = { id, commits: 0, ms: 0, maxMs: 0, recent: new Ring<number>(256) };
      this.comps.set(id, c);
    }
    c.commits++;
    c.ms += ms;
    if (ms > c.maxMs) c.maxMs = ms;
    c.recent.push(this.now());
    if (id === ROOT) {
      this.totalCommits++;
      this.bucket().commits++;
    }
  }

  mutations(n: number) {
    this.bucket().mutations += n;
  }

  longTask(ms: number, at = this.now()) {
    this.longTasks.push({ t: at, ms });
    this.gen++;
  }

  layoutShift(value: number, at = this.now()) {
    this.shiftTotal += value;
    this.shifts.push({ t: at, value });
  }

  /** A programmatic scrollTop write: what moved the view, and to where. */
  scroll(what: string, to: number, from: number) {
    this.scrolls.push({ t: this.now(), what, to, from });
    this.gen++;
  }

  /** Messages loaded into a session's log (a replay fold, an older page). */
  load(what: string, n: number, session: string) {
    this.loads.push({ t: this.now(), what, n, session });
    this.gen++;
  }

  /** Commits a second over the last n finished seconds. */
  rate(field: "commits" | "inputs" | "mutations" | "framesIn" | "framesOut", n = 5): number {
    const s = this.seconds().slice(-n);
    return s.length ? s.reduce((a, b) => a + b[field], 0) / s.length : 0;
  }

  /**
   * Commits a second in the recent seconds nothing came in (no frame, no
   * answer, no key or pointer): ~0 on a healthy desk; a render loop shows
   * here. Of the last up to 5 such seconds in the last 30, and how many.
   */
  idleCommits(): { rate: number; seconds: number } {
    const idle = this.seconds()
      .slice(-30)
      .filter((b) => b.inputs === 0)
      .slice(-5);
    return { rate: idle.length ? idle.reduce((a, b) => a + b.commits, 0) / idle.length : 0, seconds: idle.length };
  }

  /** A component's commits a second over the last 5 s. */
  compRate(c: CompStat): number {
    const t = this.now();
    let n = 0;
    for (const x of c.recent.items()) if (t - x < 5000) n++;
    return n / 5;
  }

  // ---- timings

  session(key: string): SessionTiming {
    let s = this.sessions.get(key);
    if (!s) {
      s = { key, turns: [] };
      this.sessions.set(key, s);
      if (this.sessions.size > 50) this.sessions.delete(this.sessions.keys().next().value!);
    }
    this.gen++;
    return s;
  }

  // ---- errors

  error(kind: ErrorEntry["kind"], message: string, stack?: string): ErrorEntry {
    const m = redactText(message, 1000);
    const st = stack ? redactText(stack, 4000) : undefined;
    const k = kind + "\n" + m + "\n" + (st?.split("\n")[1] ?? "");
    const old = this.errIndex.get(k);
    if (old) {
      old.count++;
      old.t = this.now();
      this.gen++;
      return old;
    }
    const e: ErrorEntry = { t: this.now(), kind, message: m, stack: st, count: 1 };
    this.errors.push(e);
    this.errIndex.set(k, e);
    if (this.errIndex.size > 400) this.errIndex = new Map([...this.errIndex].slice(-200));
    this.gen++;
    return e;
  }

  // ---- what is wrong

  flags(): Flag[] {
    const out: Flag[] = [];
    const idle = this.idleCommits();
    if (idle.seconds >= 3 && idle.rate > IDLE_LOOP)
      out.push({ level: "red", id: "idle-loop", text: `Render loop: ${idle.rate.toFixed(1)} commits/s with nothing coming in (should be ~0)${this.hottest() ? `; most: ${this.hottest()}` : ""}` });
    for (const c of this.comps.values()) {
      if (c.id === ROOT) continue;
      const r = this.compRate(c);
      if (r >= HOT_COMPONENT) out.push({ level: "amber", id: "hot-" + c.id, text: `${c.id} commits ${r.toFixed(0)}/s` });
    }
    for (const s of this.socks.values()) {
      const t = this.now();
      const n = s.recentOpens.filter((x) => t - x < RECONNECT_WINDOW_MS).length;
      if (n >= RECONNECT_LOOP) out.push({ level: "red", id: "reconnect-" + s.url, text: `Reconnect loop: ${s.url} opened ${n} times in a minute${s.lastClose ? ` (last close: ${s.lastClose})` : ""}` });
    }
    const slow = this.requests.items().filter((r) => r.ms >= SLOW_MS);
    if (slow.length) out.push({ level: "amber", id: "slow", text: `${slow.length} slow request${slow.length > 1 ? "s" : ""} (≥ ${SLOW_MS / 1000}s); slowest ${Math.round(Math.max(...slow.map((r) => r.ms)))} ms ${slow.sort((a, b) => b.ms - a.ms)[0].path}` });
    const errs = this.errors.items().filter((e) => e.kind !== "console.warn");
    if (errs.length) out.push({ level: "red", id: "errors", text: `${errs.reduce((a, e) => a + e.count, 0)} error${errs.length > 1 || errs[0].count > 1 ? "s" : ""}: ${errs[errs.length - 1].message.slice(0, 120)}` });
    const warns = this.errors.items().filter((e) => e.kind === "console.warn");
    if (warns.length) out.push({ level: "amber", id: "warnings", text: `${warns.reduce((a, e) => a + e.count, 0)} console warnings` });
    const long = this.longTasks.items().filter((x) => this.now() - x.t < 60_000);
    if (long.length >= 5) out.push({ level: "amber", id: "longtasks", text: `${long.length} long tasks in the last minute (longest ${Math.round(Math.max(...long.map((x) => x.ms)))} ms)` });
    if (this.shiftTotal > 0.25) out.push({ level: "amber", id: "shift", text: `Layout shift ${this.shiftTotal.toFixed(2)} (> 0.25)` });
    // A programmatic scroll that jumped the view a long way: the disruptive
    // "bounce" the person sees when a load or an anchor moves the transcript
    // under them. The last few, with their causes.
    const jumps = this.scrolls.items().filter((e) => Math.abs(e.to - e.from) >= JUMP_PX && this.now() - e.t < 60_000);
    if (jumps.length >= 2) out.push({ level: "red", id: "scroll-jump", text: `${jumps.length} scroll jumps ≥ ${JUMP_PX}px in the last minute (latest: ${jumps[jumps.length - 1].what} → ${Math.round(jumps[jumps.length - 1].to)} from ${Math.round(jumps[jumps.length - 1].from)})` });
    return out;
  }

  /** The component (not the root) with the most commits in the last 5 s. */
  hottest(): string {
    let best = "";
    let n = 0;
    for (const c of this.comps.values()) {
      if (c.id === ROOT) continue;
      const r = this.compRate(c);
      if (r > n) {
        n = r;
        best = c.id;
      }
    }
    return best;
  }

  clear() {
    this.requests.clear();
    this.sockEvents.clear();
    for (const s of this.socks.values()) Object.assign(s, { opens: s.open, closes: 0, inFrames: 0, outFrames: 0, inBytes: 0, outBytes: 0, recentOpens: [], lastClose: undefined });
    for (const [k, s] of this.socks) if (!s.open) this.socks.delete(k);
    this.retries.clear();
    this.errors.clear();
    this.errIndex.clear();
    this.longTasks.clear();
    this.shifts.clear();
    this.shiftTotal = 0;
    this.scrolls.clear();
    this.loads.clear();
    this.comps.clear();
    this.buckets.clear();
    this.cur = null;
    this.totalCommits = 0;
    this.sessions.clear();
    this.gen++;
  }
}

/** The app root's profiler id: its commits are the desk's commits. */
export const ROOT = "app";

/** The page's recorder. */
export const rec = new Recorder();
