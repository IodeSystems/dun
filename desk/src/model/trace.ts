// A trace of the Asks list's states, for measuring (docs/notes/
// asks-latency.md): with localStorage "dun-acp.asksTrace" = "1", every
// change of an ask's state as the list draws it is kept in
// window.__dunAsksTrace ({t, key, title, state}), and the sandbox's
// browser reads it (tools/uxdesk/browse.mjs --asks-data). Off, nothing.

import { useEffect } from "react";
import type { Ask } from "../asks/model";

export interface TraceRow {
  t: number;
  key: string;
  title: string;
  state: string;
}

const on = (() => {
  try {
    return localStorage.getItem("dun-acp.asksTrace") === "1";
  } catch {
    return false;
  }
})();

const last = new Map<string, string>();

/** Records each ask whose drawn state changed, and each that left the list ("gone"), into into. */
export function traceAsks(asks: Pick<Ask, "key" | "title" | "state">[], into: TraceRow[], seen: Map<string, string> = last, now = Date.now()) {
  const here = new Set<string>();
  for (const a of asks) {
    here.add(a.key);
    if (seen.get(a.key) === a.state) continue;
    seen.set(a.key, a.state);
    into.push({ t: now, key: a.key, title: a.title, state: a.state });
  }
  for (const k of [...seen.keys()])
    if (!here.has(k)) {
      seen.delete(k);
      into.push({ t: now, key: k, title: "", state: "gone" });
    }
}

/** The Asks view's hook: traces what it draws when the trace is on. */
export function useAsksTrace(asks: Ask[]) {
  useEffect(() => {
    if (!on) return;
    const w = globalThis as any;
    w.__dunAsksTrace ??= [];
    traceAsks(asks, w.__dunAsksTrace);
  }, [asks]);
}
