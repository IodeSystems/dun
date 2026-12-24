// A running task's time against its box (docs/product.md "Every task is
// time-boxed"): "12m of 20m", and past it "past its 20m" in the warning
// colour. From the record's clock (the step's started and box_at, the
// host's): nothing derived but now against it. Small text, no chip.

import { useEffect, useState } from "react";

/** A duration as the host says it: "1h05m", "12m", "40s". */
export function shortDur(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s >= 3600) {
    const m = Math.round(s / 60);
    return `${Math.floor(m / 60)}h${String(m % 60).padStart(2, "0")}m`;
  }
  if (s >= 120) return `${Math.round(s / 60)}m`;
  return `${s}s`;
}

/** Step s's time against its box at now, or nothing when it has no clock. */
export function boxOf(s: { started?: string; boxAt?: string } | undefined, now: number): { text: string; past: boolean } | undefined {
  const start = s?.started ? Date.parse(s.started) : NaN;
  const end = s?.boxAt ? Date.parse(s.boxAt) : NaN;
  if (isNaN(start) || isNaN(end)) return undefined;
  const box = shortDur(end - start);
  if (now >= end) return { text: "past its " + box, past: true };
  return { text: shortDur(now - start) + " of " + box, past: false };
}

/** Now, again every 30 s while on: a re-render of the time, not a read. */
export function useNow(on: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

/** " · 12m of 20m" after a running step's words (alone: no " · "); nothing without a clock. */
export function BoxTime({ s, now, alone }: { s: { started?: string; boxAt?: string } | undefined; now?: number; alone?: boolean }) {
  const ticking = useNow(now === undefined && !!s?.boxAt);
  const b = boxOf(s, now ?? ticking);
  if (!b) return null;
  return (
    <span className={"asksBox" + (b.past ? " past" : "")}>
      {alone ? "" : " · "}
      {b.text}
    </span>
  );
}
