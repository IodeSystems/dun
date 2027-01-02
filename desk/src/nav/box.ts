// A running step's time against its box (docs/product.md "Every task is
// time-boxed"), on its row in an ask's tree (asktree.ts, TreeRows.tsx):
// "12m of 20m", and past it "over 20m" in the waiting colour. From the
// record's clock (the step's started and box_at, the host's): nothing
// derived but now against it. The Asks view had it (asks/box.tsx, in git
// at 200264e2); phase c of docs/notes/desk-asks.md brings it to the tree.

import { useEffect, useState } from "react";

/** A duration as the host says it: "1h05m", "1h", "12m", "40s". */
export function shortDur(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  const m = Math.round(s / 60);
  if (m >= 60) {
    const mm = m % 60;
    return mm ? `${Math.floor(m / 60)}h${String(mm).padStart(2, "0")}m` : `${Math.floor(m / 60)}h`;
  }
  if (s >= 120) return `${m}m`;
  return `${s}s`;
}

/** A step's clock at now: its time against its box, or nothing when it has none. */
export function boxOf(s: { started?: string; boxAt?: string } | undefined, now: number): { text: string; past: boolean } | undefined {
  const start = s?.started ? Date.parse(s.started) : NaN;
  const end = s?.boxAt ? Date.parse(s.boxAt) : NaN;
  if (isNaN(start) || isNaN(end)) return undefined;
  const box = shortDur(end - start);
  if (now >= end) return { text: "over " + box, past: true };
  return { text: shortDur(now - start) + " of " + box, past: false };
}

/** Now, again every 30 s while on: a re-render of the time, not a read. */
export function useBoxNow(on: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}
