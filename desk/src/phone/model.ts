// The phone view's model (docs/dun-acp.md "Phone"): when the desk is
// narrow it shows one window at a time, and the windows are ordered most
// recently used first, as Android's recents are. Pure, so it is tested.

import * as wm from "../wm";

/**
 * Phone mode: a narrow viewport, or a touch screen too short for tiles (a
 * phone on its side). A tablet, and a narrow desktop window over 700px, get
 * the tiles.
 */
export const PHONE_QUERY = "(max-width: 700px), (pointer: coarse) and (max-height: 500px)";

export function phoneNow(): boolean {
  return typeof matchMedia === "function" && matchMedia(PHONE_QUERY).matches;
}

/** The focused tile's active window. */
export function focusedOf(l: wm.Layout): string | undefined {
  return wm.focusedTab(l);
}

/**
 * The most-recently-used order after a change to the windows or the
 * focus: windows that are gone leave it, new ones join at the end (they
 * come first once focused), and the focused window comes first. The
 * focused window is the phone's current one, so the desktop's clicks and
 * keys keep the order too.
 */
export function syncMru(mru: string[], wins: string[], focused?: string): string[] {
  const have = new Set(wins);
  const out = mru.filter((w) => have.has(w));
  const seen = new Set(out);
  for (const w of wins) if (!seen.has(w)) out.push(w);
  if (focused && have.has(focused) && out[0] !== focused) return [focused, ...out.filter((w) => w !== focused)];
  return equal(out, mru) ? mru : out;
}

function equal(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

const HISTORY = 50;

/**
 * A visit from one window to another, for Back: the window left is pushed
 * on the back stack (once: an earlier visit to it is dropped).
 */
export function visit(hist: string[], from: string | undefined, to: string | undefined): string[] {
  if (!from || from === to) return hist;
  return [...hist.filter((w) => w !== from), from].slice(-HISTORY);
}

/**
 * Back: the window last left that is still open, popped off the stack. With
 * nothing on it (after a reload, say) it is the next most recent window, so
 * Back is never a dead end while two windows are open. A peek — a window the
 * conversation created (preview/editor/files opened from a link) — is closed
 * by Back, not shown: `closes` says so and the caller closes it; a window
 * that was already open is only shown.
 */
export function popBack(hist: string[], mru: string[], cur: string | undefined, open: (w: string) => boolean, closes?: (w: string) => boolean): { hist: string[]; to?: string; closes?: string } {
  const h = [...hist];
  while (h.length) {
    const w = h.pop()!;
    if (w !== cur && open(w)) return closes?.(w) ? { hist: h, closes: w } : { hist: h, to: w };
  }
  return { hist: h, to: mru.find((w) => w !== cur) };
}

/** The window shown after closing w: the next most recent one if w is current. */
export function afterClose(mru: string[], w: string): string | undefined {
  return mru.filter((x) => x !== w)[0];
}

/**
 * A quick switch along the bottom bar, as Android's gesture bar does:
 * at is the position in the order held since the streak began (0 is the
 * current window), dir +1 goes to an older window (a swipe to the right),
 * -1 back toward the newer. It stops at the ends.
 */
export function step(at: number, len: number, dir: 1 | -1): number {
  return Math.max(0, Math.min(len - 1, at + dir));
}

/** The overview's cards, left to right: the oldest first, the current window last. */
export function cards(mru: string[]): string[] {
  return [...mru].reverse();
}
