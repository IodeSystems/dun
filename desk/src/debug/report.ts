// The debug report: what the recorder (recorder.ts) holds, as one JSON
// value. The panel draws from it (Panel.tsx), "Copy report" and "Download
// report (JSON)" give it whole, and a bug report attaches it (reports.ts).
// It is redacted as the recorder kept it; redactValue goes over it once
// more, so a value that came from elsewhere (a host's name, a version) is
// checked too.

import { rec, type Flag, type Recorder } from "./recorder";
import { redactURL, redactValue } from "./redact";

export interface Context {
  at: string; // ISO time
  desk: string; // the desk build
  serving: string; // the gateway's or the app's dun-acp version
  hostless: boolean;
  hosts: { name: string; version: string; reachable: boolean; agents: { name: string; version: string }[] }[];
  ua: string;
  display: string; // standalone (installed) or browser (a tab)
  window: string; // inner size
  route: string; // the page's path, redacted
  popout: boolean;
}

export interface DebugReport {
  report: "dun-acp desk debug";
  version: 1;
  context: Context;
  flags: Flag[];
  network: {
    requests: Recorder["requests"] extends { items(): infer T } ? T : never;
    sockets: { url: string; kind: string; opens: number; closes: number; open: number; inFrames: number; outFrames: number; inBytes: number; outBytes: number; lastClose?: string; inPerSec?: number }[];
    socketEvents: ReturnType<Recorder["sockEvents"]["items"]>;
    tunnels: ReturnType<Recorder["tunnels"]["values"]> extends Iterable<infer T> ? T[] : never;
    retries: ReturnType<Recorder["retries"]["items"]>;
    framesPerSec: { in: number; out: number };
  };
  rendering: {
    commitsPerSec: number;
    idleCommitsPerSec: number;
    idleSeconds: number;
    totalCommits: number;
    components: { id: string; commits: number; perSec: number; ms: number; maxMs: number }[];
    seconds: { sec: number; commits: number; inputs: number; mutations: number }[];
    mutationsPerSec: number;
    longTasks: ReturnType<Recorder["longTasks"]["items"]>;
    layoutShift: number;
  };
  timings: {
    page: { ttfbMs?: number; domContentLoadedMs?: number; loadMs?: number; transferBytes?: number };
    firstSessionRenderMs?: number;
    sessions: ReturnType<Recorder["sessions"]["values"]> extends Iterable<infer T> ? T[] : never;
  };
  errors: ReturnType<Recorder["errors"]["items"]>;
}

/** What the page knows of where it runs; filled in by main.tsx (the store, the hostless app). */
export const context: { get?: () => Partial<Context> } = {};

function pageTimings(): DebugReport["timings"]["page"] {
  try {
    const n = performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined;
    if (!n) return {};
    return { ttfbMs: Math.round(n.responseStart), domContentLoadedMs: Math.round(n.domContentLoadedEventEnd), loadMs: Math.round(n.loadEventEnd), transferBytes: n.transferSize };
  } catch {
    return {};
  }
}

function baseContext(): Context {
  const w = typeof window !== "undefined";
  return {
    at: new Date().toISOString(),
    desk: "",
    serving: "",
    hostless: false,
    hosts: [],
    ua: w ? navigator.userAgent : "",
    display: w && typeof matchMedia === "function" && matchMedia("(display-mode: standalone)").matches ? "standalone (installed app)" : "browser (a tab)",
    window: w ? `${innerWidth}×${innerHeight} @${devicePixelRatio}x` : "",
    route: w ? redactURL(location.pathname + location.search) : "",
    popout: w ? new URLSearchParams(location.search).has("win") : false,
  };
}

const round = (n: number) => Math.round(n * 10) / 10;

/** The report now, from r (the page's recorder by default). */
export function buildReport(r: Recorder = rec, final = true): DebugReport {
  const secs = r.seconds().slice(-60);
  const idle = r.idleCommits();
  const comps = [...r.comps.values()].map((c) => ({ id: c.id, commits: c.commits, perSec: round(r.compRate(c)), ms: round(c.ms), maxMs: round(c.maxMs) })).sort((a, b) => b.commits - a.commits);
  const out: DebugReport = {
    report: "dun-acp desk debug",
    version: 1,
    context: { ...baseContext(), ...(context.get?.() ?? {}) },
    flags: r.flags(),
    network: {
      requests: r.requests.items(),
      sockets: [...r.socks.values()].map(({ recentOpens: _, ...s }) => s),
      socketEvents: r.sockEvents.items(),
      tunnels: [...r.tunnels.values()],
      retries: r.retries.items(),
      framesPerSec: { in: round(r.rate("framesIn")), out: round(r.rate("framesOut")) },
    },
    rendering: {
      commitsPerSec: round(r.rate("commits")),
      idleCommitsPerSec: round(idle.rate),
      idleSeconds: idle.seconds,
      totalCommits: r.totalCommits,
      components: comps,
      seconds: secs.map((b) => ({ sec: b.sec, commits: b.commits, inputs: b.inputs, mutations: b.mutations })),
      mutationsPerSec: round(r.rate("mutations")),
      longTasks: r.longTasks.items(),
      layoutShift: Math.round(r.shiftTotal * 1000) / 1000,
    },
    timings: { page: pageTimings(), firstSessionRenderMs: r.firstSessionRenderMs, sessions: [...r.sessions.values()] },
    errors: r.errors.items(),
  };
  // The recorder kept it redacted; once more over the whole for what came
  // from elsewhere. The panel's twice-a-second view skips this (final false).
  return final ? (redactValue(out) as DebugReport) : out;
}

/** The report as a file's text. */
export const reportJSON = (r = buildReport()) => JSON.stringify(r, null, 2);
