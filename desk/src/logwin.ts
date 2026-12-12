// Which of a session's log items are rendered (docs/dun-acp.md, "Long
// sessions"): the tail, about two screens of it, and more as the person
// scrolls up. `from` is the first rendered item's index; the rest render
// below it. Pure, so it can be tested.

/** Items rendered at first, and added per step up. */
export const PAGE = 60;

export interface Win {
  len: number; // the items there were
  from: number | null; // the first rendered; null before there were any
  // The items the tail needed to fill the log: rendered from the bottom,
  // its top came into view and more were rendered (see grown). A short
  // tail (a run of tool calls folded to a line) can need more than a page.
  tail?: number;
}

/**
 * The first item to render now there are len items. A log that was empty
 * (a replay folded in at once) or is rebuilt shorter starts at its tail. New items render below
 * what is shown; while the person is at the bottom (stuck) and more than
 * two tails are rendered, the top is let go so a long live session does
 * not grow the page without end. Only when items came: letting go on a
 * render without new ones undoes what "earlier" just rendered, the top
 * comes into view again, and the two take turns every frame (the log
 * flashed, Carl 2026-12-11). Scrolled up, nothing moves.
 */
export function nextFrom(prev: Win, len: number, stuck: boolean, n = PAGE): number {
  const tail = Math.max(n, prev.tail ?? 0);
  if (prev.from === null || prev.len === 0 || len < prev.len) return Math.max(0, len - tail);
  if (stuck && len > prev.len && len - prev.from > 2 * tail) return len - tail;
  return Math.min(prev.from, len);
}

/** One step further up. */
export function earlier(from: number, n = PAGE): number {
  return Math.max(0, from - n);
}

/** The window after a step up: at the bottom (stuck), what is rendered is
 *  what the tail needs to fill the log, kept so letting go of the top
 *  does not take it back. */
export function grown(w: Win, stuck: boolean, n = PAGE): Win {
  if (w.from === null || w.from === 0) return w;
  const from = earlier(w.from, n);
  return stuck ? { ...w, from, tail: Math.max(w.tail ?? 0, w.len - from) } : { ...w, from };
}
