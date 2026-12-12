// The phone view's moves on the store. Each is one store update, so the
// most-recently-used order (store.set's syncMru) sees the close and the new
// focus together.

import * as store from "../store";
import * as wm from "../wm";
import { afterClose, focusedOf, popBack, visit } from "./model";

// The back stack: the windows left, the last at the end. Kept for this page
// only; after a reload Back starts from the recents order.
let hist: string[] = [];
let backing = false;

/** Notes that the phone went from one window to another (not by Back). */
export function visited(from: string | undefined, to: string | undefined) {
  if (backing) backing = false;
  else hist = visit(hist, from, to);
}

/** Whether a window was left on this page (the system Back's next step). */
export function hasHistory(): boolean {
  return hist.length > 0;
}

/** Whether Back has somewhere to go. */
export function canGoBack(st: store.State): boolean {
  return st.mru.length > 1;
}

/** Back: the window last left. */
export function goBack() {
  const st = store.get();
  const b = popBack(hist, st.mru, focusedOf(st.layout), (w) => !!st.wins[w]);
  hist = b.hist;
  if (!b.to) return;
  backing = true;
  store.focusWin(b.to);
}

/** Shows window w (it becomes the most recent). */
export function go(w: string) {
  store.focusWin(w);
}

/**
 * Closes window w, showing the next most recent window rather than the
 * tiles' neighbour. A session keeps running on its host.
 */
export function closeOnPhone(w: string) {
  const st = store.get();
  const empty = store.emptyOnClose(w, st); // nothing in it: it goes (emptyclose.ts)
  const next = afterClose(st.mru, w);
  const wins = { ...st.wins };
  delete wins[w];
  let layout = wm.close(st.layout, w);
  if (next) layout = wm.activate(layout, next);
  store.set({ wins, layout });
  if (empty) void store.closeEmpty(empty);
}
