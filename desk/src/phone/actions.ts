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
  // In the Plans window: back to the view an ask was opened from (the inbox, a plan).
  if (focusedOf(st.layout) === store.PLANS_WIN && store.plansBack()) return;
  // A peek — a window the conversation created — is closed by Back, not shown
  // (Carl 2026-12-14: "if me navigating to something creates it, going back
  // should close it"); a window that was already open is only shown.
  const isPeek = (w: string) => {
    const win = st.wins[w];
    return !!win && (win.kind === "preview" || win.kind === "editor" || win.kind === "files") && win.peek === true;
  };
  const b = popBack(hist, st.mru, focusedOf(st.layout), (w) => !!st.wins[w], isPeek);
  hist = b.hist;
  if (b.closes) {
    hist = hist.filter((w) => w !== b.closes);
    closeOnPhone(b.closes);
    return;
  }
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
