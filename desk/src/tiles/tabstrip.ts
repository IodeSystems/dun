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
 * The tabs scrolled out of the strip's view: those whose box is not wholly
 * inside [left, right] (pixels, as the strip lays them out).
 */
export function hiddenTabs(boxes: { id: string; left: number; right: number }[], left: number, right: number): string[] {
  return boxes.filter((b) => b.left < left - 0.5 || b.right > right + 0.5).map((b) => b.id);
}

/**
 * The strip's scrollLeft that brings a tab wholly into view, changing it
 * as little as it can (the tab's box is in the strip's content pixels).
 */
export function scrollTo(scrollLeft: number, width: number, tabLeft: number, tabRight: number): number {
  if (tabLeft < scrollLeft) return Math.max(0, tabLeft);
  if (tabRight > scrollLeft + width) return Math.min(tabLeft, tabRight - width);
  return scrollLeft;
}
