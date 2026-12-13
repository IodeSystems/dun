// A tile's tab strip when it holds more tabs than fit (TabStrip.tsx): the
// tabs keep a readable width and the strip scrolls; a quiet "+N" at its
// end lists every tab, the waiting ones first. Pure, for the tests.

export interface TabRow {
  id: string;
  title: string;
  dot: string; // the status dot's class: waiting, working, idle, …
}

/** Past this many tabs the overflow list has a filter box. */
export const FILTER_AT = 8;

/**
 * The overflow list's rows: those waiting on the person first, then the
 * rest, each in the strip's order; with a filter, only the titles that
 * hold it (any case).
 */
export function overflowRows(tabs: TabRow[], filter = ""): TabRow[] {
  const q = filter.trim().toLowerCase();
  const shown = q ? tabs.filter((t) => t.title.toLowerCase().includes(q)) : tabs;
  return [...shown.filter((t) => t.dot === "waiting"), ...shown.filter((t) => t.dot !== "waiting")];
}

/**
 * The tabs the strip shows whole: a run [start, end] of boxes (each tab's
 * left and right, in pixels, as laid out in one row) that fits in avail.
 * When not all fit, "+N" takes more pixels of it. With active, the run
 * holds that tab (moving start as little as it can); a run that reaches
 * the last tab starts as early as fits, so no room is left empty. A tab
 * wider than the strip is shown alone (the strip caps its width).
 */
export function tabWindow(boxes: { left: number; right: number }[], avail: number, start: number, more: number, active?: number): { start: number; end: number } {
  const n = boxes.length;
  if (!n) return { start: 0, end: -1 };
  if (boxes[n - 1].right - boxes[0].left <= avail + 0.5) return { start: 0, end: n - 1 };
  const room = avail - more + 0.5;
  const span = (a: number, b: number) => boxes[b].right - boxes[a].left;
  const endOf = (a: number) => {
    let e = a;
    while (e + 1 < n && span(a, e + 1) <= room) e++;
    return e;
  };
  let s = Math.max(0, Math.min(Math.trunc(start) || 0, n - 1));
  if (active !== undefined && active >= 0 && active < n) {
    if (active < s) s = active;
    if (active > endOf(s)) {
      s = active;
      while (s > 0 && span(s - 1, active) <= room) s--;
    }
  }
  if (endOf(s) === n - 1) while (s > 0 && span(s - 1, n - 1) <= room) s--;
  return { start: s, end: endOf(s) };
}
