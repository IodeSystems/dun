// The Asks view's switch (docs/asks.md "The Asks view"): a setting that
// shows the Asks view in place of the desk, on a laptop and a phone,
// reachable from both (the side bar's foot, the Asks view's rail). Off,
// the desk is as it was. Kept in this browser, as the side bar's view is
// (nav/modes.tsx).

import { useSyncExternalStore } from "react";

const KEY = "dun-acp.asksView";
const subs = new Set<() => void>();

function read(): boolean {
  try {
    return localStorage.getItem(KEY) === "on";
  } catch {
    return false;
  }
}

let on = read();

/** Whether the Asks view shows. */
export const asksViewOn = () => on;

/** Shows the Asks view (true) or the desk. */
export function setAsksView(v: boolean) {
  if (v === on) return;
  on = v;
  try {
    if (v) localStorage.setItem(KEY, "on");
    else localStorage.removeItem(KEY);
  } catch {
    /* private mode: kept for the page */
  }
  for (const f of subs) f();
}

export function useAsksView(): boolean {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => on,
  );
}

/** For tests: the setting as a fresh page reads it. */
export function reloadAsksViewForTest() {
  on = read();
  for (const f of subs) f();
}
