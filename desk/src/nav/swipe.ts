// A session row's swipe on touch (SideNav.tsx; docs/dun-acp.md "Removing
// sessions from the side bar"): swiped left, the row slides to show a
// Remove button on its right; a tap on it removes the session from the
// list (it stays on its host, under Previous sessions). A swipe never
// removes by itself, however far it goes: it only shows the button. Pure,
// so it is tested; the pointer handling is SideNav's.

/** px a finger moves before the gesture is a swipe or a scroll. */
export const LOCK = 10;
/** The Remove button's width: how far an open row sits to the left. */
export const ACTION_W = 88;
/** px per ms that count as a flick. */
const FLICK = 0.5;

export type Axis = "none" | "x" | "y";

/**
 * Which way a touch is going: none until it moved more than LOCK, then
 * x when it is more sideways than up or down (a swipe), else y (a
 * scroll, left to the list).
 */
export function lockAxis(dx: number, dy: number): Axis {
  if (Math.abs(dx) <= LOCK && Math.abs(dy) <= LOCK) return "none";
  return Math.abs(dx) > Math.abs(dy) ? "x" : "y";
}

/**
 * Whether the row takes a sideways gesture: to the left on a closed row,
 * either way on an open one. A rightward swipe on a closed row is not
 * the row's (the drawer's, or nothing).
 */
export function claims(axis: Axis, dx: number, open: boolean): boolean {
  return axis === "x" && (open || dx < 0);
}

/** Where the row sits while the finger holds it: 0 (closed) to -ACTION_W (open), a little past it, resisting. */
export function rowOffset(dx: number, open: boolean, width = ACTION_W): number {
  const at = (open ? -width : 0) + dx;
  if (at > 0) return 0;
  if (at < -width) return -width - Math.min(24, (-width - at) * 0.25);
  return at;
}

/**
 * Whether the row stays open when the finger lets go: a flick left opens
 * it and a flick right closes it, else it settles on the nearer side.
 * Never a removal: only the button removes.
 */
export function rowSettle(dx: number, v: number, open: boolean, width = ACTION_W): boolean {
  if (v < -FLICK && dx < 0) return true;
  if (v > FLICK && dx > 0) return false;
  return rowOffset(dx, open, width) < -width / 2;
}
