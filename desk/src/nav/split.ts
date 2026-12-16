// The line between the side bar's sessions and what is docked below them
// (Scheduled, Background jobs, Windows, Hosts), which drags as IntelliJ's
// does (Carl's mockup, docs/mockups/sidebar.html: "Drag: more room for the
// top or the bottom"). Until it is dragged the bottom is as tall as what it
// holds, half the side bar at most; dragged, it is that many pixels, kept
// in this browser; a double-click gives it back to its content. Pure but
// for the storage, so tested.

import { useSyncExternalStore } from "react";

/** The bottom keeps one section's heading; the top keeps a heading and a row or two. */
export const SPLIT_MIN_BOTTOM = 28;
export const SPLIT_MIN_TOP = 72;
/** A key's step (↑ ↓ on the line). */
export const SPLIT_STEP = 24;

/** The bottom's height, total being the room for both, clamped so each keeps its least. */
export function clampSplit(total: number, bottom: number): number {
  const max = Math.max(SPLIT_MIN_BOTTOM, total - SPLIT_MIN_TOP);
  return Math.round(Math.max(SPLIT_MIN_BOTTOM, Math.min(max, bottom)));
}

/** The bottom's height when the line is dragged to y (px from the top of the room both share). */
export function splitAt(total: number, y: number): number {
  return clampSplit(total, total - y);
}

export const SPLIT_KEY = "dun-acp.navSplit";

/** A kept height, if it is one. */
export function parseSplit(raw: string | null): number | null {
  const n = raw === null ? NaN : Number(raw);
  return Number.isFinite(n) && n >= SPLIT_MIN_BOTTOM ? Math.round(n) : null;
}

let split: number | null = (() => {
  try {
    return parseSplit(typeof localStorage !== "undefined" ? localStorage.getItem(SPLIT_KEY) : null);
  } catch {
    return null;
  }
})();
const subs = new Set<() => void>();

/** Sets the bottom's height (null: as tall as its content), and keeps it. */
export function setSplit(v: number | null) {
  split = v;
  try {
    if (v === null) localStorage.removeItem(SPLIT_KEY);
    else localStorage.setItem(SPLIT_KEY, String(v));
  } catch {
    /* private mode: kept for the page */
  }
  for (const f of subs) f();
}

export function splitNow(): number | null {
  return split;
}

export function useSplit(): number | null {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => split,
    () => split,
  );
}
