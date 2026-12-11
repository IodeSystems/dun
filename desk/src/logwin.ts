// Which of a session's log items are rendered (docs/dun-acp.md, "Long
// sessions"): the tail, about two screens of it, and more as the person
// scrolls up. `from` is the first rendered item's index; the rest render
// below it. Pure, so it can be tested.

/** Items rendered at first, and added per step up. */
export const PAGE = 60;

export interface Win {
  len: number; // the items there were
  from: number | null; // the first rendered; null before there were any
}

/**
 * The first item to render now there are len items. A log that was empty
 * (a replay folded in at once) or is rebuilt shorter starts at its tail. New items render below
 * what is shown; while the person is at the bottom (stuck) and more than
 * two pages are rendered, the top is let go so a long live session does
 * not grow the page without end. Scrolled up, nothing moves.
 */
export function nextFrom(prev: Win, len: number, stuck: boolean, n = PAGE): number {
  if (prev.from === null || prev.len === 0 || len < prev.len) return Math.max(0, len - n);
  if (stuck && len - prev.from > 2 * n) return len - n;
  return Math.min(prev.from, len);
}

/** One step further up. */
export function earlier(from: number, n = PAGE): number {
  return Math.max(0, from - n);
}
