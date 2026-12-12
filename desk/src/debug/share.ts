// The debug panel popped out into its own window (popout.ts) shows the
// desk's recorder, not its own page's: it asks the desk over a
// BroadcastChannel ("want", every 2 s while it shows) and the desk answers
// with its report twice a second for the next 5 s. Clear in the pop-out
// clears the desk's. Nothing is sent while no pop-out asks.

import { buildReport, type DebugReport } from "./report";
import { rec } from "./recorder";

type Msg = { t: "want" } | { t: "clear" } | { t: "snap"; report: DebugReport };

const CHANNEL = "dun-acp.debug";
const LEASE_MS = 5000;
const EVERY_MS = 500;

/** The desk's side (main.tsx): answer pop-outs that ask. */
export function startShare() {
  if (typeof BroadcastChannel === "undefined") return;
  const ch = new BroadcastChannel(CHANNEL);
  let until = 0;
  let timer: ReturnType<typeof setInterval> | undefined;
  ch.onmessage = (ev: MessageEvent<Msg>) => {
    if (ev.data?.t === "clear") rec.clear();
    if (ev.data?.t !== "want" && ev.data?.t !== "clear") return;
    until = Date.now() + LEASE_MS;
    if (timer) return;
    const tick = () => {
      if (Date.now() > until) {
        clearInterval(timer);
        timer = undefined;
        return;
      }
      ch.postMessage({ t: "snap", report: buildReport(rec, false) } satisfies Msg);
    };
    tick();
    timer = setInterval(tick, EVERY_MS);
  };
}

/** The pop-out's side: the desk's reports as they come; returns the stop and a clear. */
export function watchDesk(on: (r: DebugReport) => void): { stop: () => void; clear: () => void } {
  if (typeof BroadcastChannel === "undefined") return { stop() {}, clear() {} };
  const ch = new BroadcastChannel(CHANNEL);
  ch.onmessage = (ev: MessageEvent<Msg>) => ev.data?.t === "snap" && on(ev.data.report);
  const want = () => ch.postMessage({ t: "want" } satisfies Msg);
  want();
  const t = setInterval(want, 2000);
  return {
    stop() {
      clearInterval(t);
      ch.close();
    },
    clear: () => ch.postMessage({ t: "clear" } satisfies Msg),
  };
}
