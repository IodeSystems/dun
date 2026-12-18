// Bug reports, feature requests and error logs (docs/dun-acp.md "Bug
// reports and error logs"; Carl 2026-12-11: "Perhaps we need to integrate
// with aw4 to get bug reports!", "and error logs", "We hide the
// error/issue report behind an interface"). The desk knows no tracker: it
// posts to the server that served it (/debug/report, /debug/error), which
// forwards to whatever its operator configured (internal/bugreport), or
// says there is none (/debug/info): then the desk offers Copy report and
// Download, and errors stay in the panel.
//
// On the hostless app the device signs each report with its own key
// (the system's relay id, the device's key, the time, a nonce, and the
// payload's SHA-256); the app checks the key is a member of the system
// the relay admitted. The device's name and the person's display name ride
// along as labels nobody checks.
//
// Errors go once per distinct error per page load (its message and top
// stack frame), at most MAX_PER_PAGE a page (as aw4's own UI sends them),
// never the reporter's own failures.

import { gwFetch } from "../net";
import * as hostless from "../relay/app";
import { authBytes } from "../relay/admit";
import { b64, u64, utf8 } from "../relay/bytes";
import { deskBuild } from "../version";
import { buildReport, type DebugReport } from "./report";
import { redactText, redactURL } from "./redact";
import { hooks } from "./instrument";
import { rec } from "./recorder";

export const MAX_PER_PAGE = 10;

export type Kind = "bug" | "feature";

export interface Info {
  available: boolean;
  label?: string; // what to call it ("dun's tracker")
  screenshots?: boolean;
  signed?: boolean; // the server wants the device's signature (the hostless app)
}

let cached: { at: number; info: Info } | null = null;

/** What the serving server offers; asked again after a minute. */
export async function info(fresh = false): Promise<Info> {
  if (!fresh && cached && Date.now() - cached.at < 60_000) return cached.info;
  let out: Info = { available: false };
  try {
    const r = await gwFetch("/debug/info", { credentials: "same-origin", cache: "no-store" });
    if (r.ok) out = await r.json();
  } catch {
    /* an older server: none */
  }
  cached = { at: Date.now(), info: out };
  return out;
}

const SIGN_LABEL = "dun-report-v1\n"; // internal/bugreport.SignLabel

async function sha256(b: Uint8Array): Promise<Uint8Array> {
  return new Uint8Array(await crypto.subtle.digest("SHA-256", b as BufferSource));
}

/** What a device signs (internal/bugreport.SignedBytes). */
export async function signedBytes(system: string, key: Uint8Array, at: number, nonce: Uint8Array, payload: string): Promise<Uint8Array> {
  return authBytes(SIGN_LABEL, utf8(system), key, u64(at), nonce, await sha256(utf8(payload)));
}

async function sign(payload: string) {
  const s = hostless.get();
  const keys = await hostless.deviceKeys();
  const at = Date.now();
  const nonce = crypto.getRandomValues(new Uint8Array(16));
  const sig = await keys.sign.sign(await signedBytes(s.relaySys, keys.sign.pub, at, nonce, payload));
  return { system: s.relaySys, key: b64(keys.sign.pub), deviceName: s.sys?.deviceName ?? "", at, nonce: b64(nonce), sig: b64(sig) };
}

async function post(path: string, p: object): Promise<Response> {
  const payload = JSON.stringify(p);
  const i = await info();
  const auth = i.signed && hostless.active() ? await sign(payload) : undefined;
  return gwFetch(path, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ payload, auth }) });
}

export interface Filed {
  issue: string;
  url?: string;
  status?: string; // e.g. awaiting_approval
}

const NAME_KEY = "dun-acp.debug.displayName";
/** The name the person gives with a report (kept in this browser; unverified). */
export const displayName = () => localStorage.getItem(NAME_KEY) ?? "";
export const setDisplayName = (v: string) => localStorage.setItem(NAME_KEY, v);

/**
 * Files a bug or a feature request: the person's words as they wrote them,
 * the redacted debug report when attached, a screenshot (a JPEG's base64)
 * when attached.
 */
export async function fileReport(o: { kind: Kind; text: string; contact?: string; displayName?: string; report?: DebugReport; screenshot?: string }): Promise<Filed> {
  const i = await info();
  if (!i.available) throw new Error("Bug reports are not set up here");
  const r = await post("/debug/report", { kind: o.kind, text: o.text, contact: o.contact ?? "", displayName: o.displayName ?? "", report: o.report, screenshot: o.screenshot, route: redactURL(location.pathname), build: deskBuild() });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j?.error || `not filed (${r.status})`);
  return { issue: j.issue, url: j.url, status: j.status };
}

// ---- error logs

const SEND_KEY = "dun-acp.debug.sendErrors";

/** Whether uncaught errors are sent on (System dialog, the panel's Errors): on unless turned off. */
export function sendErrors(): boolean {
  try {
    return localStorage.getItem(SEND_KEY) !== "off";
  } catch {
    return true;
  }
}
export function setSendErrors(on: boolean) {
  try {
    localStorage.setItem(SEND_KEY, on ? "on" : "off");
  } catch {
    /* private mode */
  }
}

/** The message and stack of anything a page can throw (aw4's describe). */
export function describe(e: unknown): { message: string; stack: string } {
  if (e instanceof Error) return { message: e.message || e.name || "Error", stack: e.stack ?? "" };
  if (typeof e === "string") return { message: e, stack: "" };
  if (e && typeof e === "object") {
    const o = e as { message?: unknown; stack?: unknown };
    if (typeof o.message === "string" && o.message) return { message: o.message, stack: typeof o.stack === "string" ? o.stack : "" };
    try {
      return { message: JSON.stringify(e), stack: "" };
    } catch {
      /* below */
    }
  }
  return { message: String(e), stack: "" };
}

/** The first stack line that is a frame, without its line and column (aw4's topFrame). */
export function topFrame(stack: string): string {
  for (const raw of stack.split("\n")) {
    const ln = raw.trim();
    if (ln.startsWith("at ") || (ln.includes("@") && ln.includes(":"))) return ln.replace(/(:\d+){1,2}(\)?)$/, "$2");
  }
  return "";
}

export const errorKey = (message: string, stack: string) => message.trim() + "\n" + topFrame(stack);

/**
 * A browser notification that reaches window's error event but is no
 * crash: "ResizeObserver loop completed with undelivered notifications"
 * (Chrome; "ResizeObserver loop limit exceeded" in older ones) says an
 * observer's callback changed a size it observes, and the browser deferred
 * the rest to the next frame. Nothing threw and nothing is lost, so it is
 * not sent on as an error (21 sightings filed as crashes,
 * i_1m9vn1k2dfw8xtat3w85fk); the panel's error log still shows it.
 */
export function benign(message: string): boolean {
  return /^ResizeObserver loop (completed with undelivered notifications|limit exceeded)/.test(message.trim());
}

export interface ErrorBody {
  message: string;
  stack: string;
  where: string;
  route: string;
  build: string;
  context: string;
}

/**
 * A reporter: each distinct error once, at most MAX_PER_PAGE, while
 * enabled() says so. Pure but for send, so a test checks the rules.
 */
export function createReporter(o: { send: (b: ErrorBody) => Promise<unknown>; enabled: () => boolean; context: () => string; build: () => string; route: () => string }) {
  const sent = new Set<string>();
  return {
    sent,
    report(e: unknown, where: string) {
      try {
        if (!o.enabled()) return;
        const d = describe(e);
        const message = redactText(d.message, 1000);
        const stack = redactText(d.stack, 8000);
        if (!message.trim() || benign(message)) return;
        const k = errorKey(message, stack);
        if (sent.has(k) || sent.size >= MAX_PER_PAGE) return;
        sent.add(k);
        void o.send({ message, stack, where, route: o.route(), build: o.build(), context: o.context() }).catch(() => {});
      } catch {
        /* never report the reporter */
      }
    },
  };
}

/** The last few seconds, for an error: flags, the last requests and socket events, the last errors. */
export function recentContext(r: DebugReport = buildReport(), ms = 10_000): string {
  const now = rec.now();
  const lines: string[] = [];
  for (const f of r.flags) lines.push(`flag ${f.level}: ${f.text}`);
  for (const q of r.network.requests.filter((x) => now - x.t < ms).slice(-15)) lines.push(`${q.via} ${q.method} ${q.path} ${q.status || "failed"} ${Math.round(q.ms)}ms`);
  for (const s of r.network.socketEvents.filter((x) => now - x.t < ms).slice(-10)) lines.push(`${s.kind} ${s.event} ${s.url}${s.code ? " " + s.code : ""}${s.reason ? " " + s.reason : ""}`);
  for (const e of r.errors.slice(-5)) lines.push(`${e.kind}${e.count > 1 ? " ×" + e.count : ""}: ${e.message.slice(0, 200)}`);
  lines.push(`commits/s ${r.rendering.commitsPerSec}, idle ${r.rendering.idleCommitsPerSec}; ${r.context.display}; ${r.context.window}; serving ${r.context.serving}`);
  return lines.join("\n");
}

let reporter: ReturnType<typeof createReporter> | null = null;

/** Sends uncaught errors on where the server has a tracker and the setting is on (main.tsx). */
export function startErrorReports() {
  reporter = createReporter({
    enabled: sendErrors,
    build: deskBuild,
    route: () => redactURL(location.pathname),
    context: () => recentContext(),
    send: async (b) => {
      if (!(await info()).available) return; // kept in the panel only
      await post("/debug/error", { ...b, displayName: displayName() });
    },
  });
  hooks.uncaught = (e, where) => reporter?.report(e, where);
}

/** A React error boundary's catch (Boundary.tsx). */
export function reportBoundary(e: unknown) {
  reporter?.report(e, "boundary");
}
