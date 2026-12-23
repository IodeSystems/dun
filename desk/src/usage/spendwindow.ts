// The window every spend figure is for (docs/product.md "Spend is
// partitioned by chat"): today, 7 days, 30 days, all time or a range of
// days, one choice for every figure on the desk, today by default, kept on
// the device (localStorage). Days are the device's own: today starts at
// its local midnight, and a range runs from the start of its first day to
// the end of its last. Each figure names its window ("today $1.20").

import { useEffect, useMemo, useState, useSyncExternalStore } from "react";

export type SpendWindow =
  | { kind: "today" }
  | { kind: "days"; days: 7 | 30 }
  | { kind: "all" }
  | { kind: "range"; from: string; to: string }; // local days, YYYY-MM-DD, both in it

export const TODAY: SpendWindow = { kind: "today" };

/** The choices offered, in order; a range is set with its days. */
export const CHOICES: { label: string; w: SpendWindow }[] = [
  { label: "Today", w: TODAY },
  { label: "7 days", w: { kind: "days", days: 7 } },
  { label: "30 days", w: { kind: "days", days: 30 } },
  { label: "All time", w: { kind: "all" } },
];

const KEY = "dunacp.spendWindow";
const DAY = /^\d{4}-\d{2}-\d{2}$/;

/** A local day's start, from YYYY-MM-DD; undefined when it is not a day. */
export function dayStart(d: string): Date | undefined {
  if (!DAY.test(d)) return undefined;
  const [y, m, dd] = d.split("-").map(Number);
  const t = new Date(y, m - 1, dd);
  return t.getFullYear() === y && t.getMonth() === m - 1 && t.getDate() === dd ? t : undefined;
}

/** now's local day, YYYY-MM-DD. */
export function dayOf(now: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

/** A window read back, checked: undefined when it is not one. */
export function toWindow(v: unknown): SpendWindow | undefined {
  if (!v || typeof v !== "object") return undefined;
  const w = v as Record<string, unknown>;
  if (w.kind === "today" || w.kind === "all") return { kind: w.kind };
  if (w.kind === "days" && (w.days === 7 || w.days === 30)) return { kind: "days", days: w.days };
  if (w.kind === "range" && typeof w.from === "string" && typeof w.to === "string" && dayStart(w.from) && dayStart(w.to) && w.from <= w.to)
    return { kind: "range", from: w.from, to: w.to };
  return undefined;
}

function read(): SpendWindow {
  try {
    return toWindow(JSON.parse(localStorage.getItem(KEY) ?? "null")) ?? TODAY;
  } catch {
    return TODAY;
  }
}

let current: SpendWindow | undefined;
const subs = new Set<() => void>();

/** The person's window. */
export function spendWindow(): SpendWindow {
  return (current ??= read());
}

/** Sets the person's window, for every figure, and keeps it on the device. */
export function setSpendWindow(w: SpendWindow) {
  current = toWindow(w) ?? TODAY;
  try {
    if (current.kind === "today") localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, JSON.stringify(current));
  } catch {
    /* private mode: kept until the page goes */
  }
  for (const f of subs) f();
}

/** Forgets the window read (tests: the next read is localStorage's). */
export function resetSpendWindow() {
  current = undefined;
  for (const f of subs) f();
}

/** The window as a query's bounds: since and until (RFC 3339), each
 *  absent when the window has none. */
export function windowBounds(w: SpendWindow, now = new Date()): { since?: string; until?: string } {
  const midnight = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  switch (w.kind) {
    case "today":
      return { since: midnight.toISOString() };
    case "days": {
      const s = new Date(midnight);
      s.setDate(s.getDate() - (w.days - 1));
      return { since: s.toISOString() };
    }
    case "all":
      return {};
    case "range": {
      const from = dayStart(w.from);
      const to = dayStart(w.to);
      if (!from || !to) return { since: midnight.toISOString() };
      to.setDate(to.getDate() + 1);
      return { since: from.toISOString(), until: to.toISOString() };
    }
  }
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const short = (d: Date) => `${MONTHS[d.getMonth()]} ${d.getDate()}`;

/** The window's name, as a figure says it: "today", "7 days", "all time",
 *  "Dec 1–5", "Nov 28 – Dec 3". */
export function windowName(w: SpendWindow): string {
  switch (w.kind) {
    case "today":
      return "today";
    case "days":
      return `${w.days} days`;
    case "all":
      return "all time";
    case "range": {
      const a = dayStart(w.from);
      const b = dayStart(w.to);
      if (!a || !b) return "today";
      if (w.from === w.to) return short(a);
      if (a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth()) return `${short(a)}–${b.getDate()}`;
      return `${short(a)} – ${short(b)}`;
    }
  }
}

/** The person's window, live: a change anywhere redraws every figure. */
export function useSpendWindow(): SpendWindow {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    spendWindow,
    spendWindow,
  );
}

/** The window's bounds now, moved on at the device's next midnight (the
 *  day turning is what changes "today"; nothing is polled). */
export function useWindowBounds(w: SpendWindow): { since?: string; until?: string } {
  const [day, setDay] = useState(() => dayOf(new Date()));
  useEffect(() => {
    const now = new Date();
    const next = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    const t = setTimeout(() => setDay(dayOf(new Date())), next.getTime() - now.getTime() + 50);
    return () => clearTimeout(t);
  }, [day]);
  const key = JSON.stringify(w);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useMemo(() => windowBounds(w), [day, key]);
}
