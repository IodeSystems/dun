// Which of a session's log items are rendered (docs/dun-acp.md, "Long
// sessions"): the tail, about two screens of it, and more as the person
// scrolls up. `from` is the first rendered item's index; `to`, when set,
// is the end (exclusive): scrolled far up, the rows far below are let go
// and come back as the person scrolls down. Unset, the window runs to the
// newest. Pure, so it can be tested.

/** Items rendered at first, and added per step up or down. */
export const PAGE = 60;

/** The most rows rendered while scrolled up: past it, the far end is let go. */
export const MOST = 4 * PAGE;

export interface Win {
  len: number; // the items there were
  from: number | null; // the first rendered; null before there were any
  to?: number; // the end, exclusive, when the newest are let go; unset: len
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
  if (prev.to !== undefined) return Math.min(prev.from, len); // scrolled far up: nothing moves
  if (stuck && len > prev.len && len - prev.from > 2 * tail) return len - tail;
  return Math.min(prev.from, len);
}

/** The window now there are len items: nextFrom's top, and `to` kept
 *  unless the log was rebuilt (empty before, or shorter). */
export function nextWin(prev: Win, len: number, stuck: boolean, n = PAGE): Win {
  const from = nextFrom(prev, len, stuck, n);
  const rebuilt = prev.from === null || prev.len === 0 || len < prev.len;
  return { ...prev, len, from, to: rebuilt ? undefined : prev.to };
}

/** n items were put above the log (an older page landed): what is
 *  rendered below stays the same rows. */
export function shifted(w: Win, n: number): Win {
  return w.to === undefined ? w : { ...w, to: w.to + n };
}

/** One step further up. */
export function earlier(from: number, n = PAGE): number {
  return Math.max(0, from - n);
}

/** The end of what is rendered. */
export function endOf(w: Win): number {
  return w.to === undefined ? w.len : Math.min(w.to, w.len);
}

/** The window after a step up: at the bottom (stuck), what is rendered is
 *  what the tail needs to fill the log, kept so letting go of the top
 *  does not take it back. */
export function grown(w: Win, stuck: boolean, n = PAGE): Win {
  if (w.from === null || w.from === 0) return w;
  const from = earlier(w.from, n);
  return stuck ? { ...w, from, tail: Math.max(w.tail ?? 0, w.len - from) } : { ...w, from };
}

/** One step down, toward the newest: to the newest again, `to` is unset. */
export function later(w: Win, n = PAGE): Win {
  if (w.to === undefined) return w;
  const to = w.to + n;
  return to >= w.len ? { ...w, to: undefined } : { ...w, to };
}

/** Past MOST rows, the far end goes: the bottom after a step up (`to`
 *  set), the top after a step down. At the newest (stuck) nothing goes
 *  here: nextFrom lets go of the top as items come. starts: each drawn
 *  row's first item, in order (tools/groups.ts blocks), when a row can be
 *  more than one item: a run of tool calls folded to its line is one row.
 *  Counted in items, 240 items of a tool-heavy chat were a dozen rows, a
 *  screen or two: each few wheel ticks up let the bottom go, the bar
 *  jumped and never reached an end (Carl 2026-12-30). Without starts, an
 *  item is a row (the expanded log). */
export function trimmed(w: Win, up: boolean, stuck: boolean, most = MOST, starts?: readonly number[]): Win {
  if (w.from === null || stuck) return w;
  const end = endOf(w);
  if (!starts) {
    if (end - w.from <= most) return w;
    return up ? { ...w, to: w.from + most } : { ...w, from: end - most };
  }
  // The rows drawn: the one at from (a run that begins above it is drawn whole), to the last that begins before end.
  let lo = 0;
  while (lo + 1 < starts.length && starts[lo + 1] <= w.from) lo++;
  let hi = lo;
  while (hi < starts.length && starts[hi] < end) hi++;
  if (hi - lo <= most) return w;
  return up ? { ...w, to: starts[lo + most] } : { ...w, from: starts[hi - most] };
}
