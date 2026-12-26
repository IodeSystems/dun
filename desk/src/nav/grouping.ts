// Whether the side bar groups its sessions by what was asked (docs/product.md
// principle 12, "Grouping labels, it does not move"; docs/notes/desk-asks.md
// phase b): off, one Pinned, Active, Recent for the whole bar; on, Needs
// you, Pinned, a group per folder with its active and recent rows
// (SideNav.tsx, grouped.ts). Off by default until the
// flip (the note's increments). Kept in this browser, as snippet.ts is.

import { useSyncExternalStore } from "react";

export const GROUPING_KEY = "dun-acp.navGroupByAsk";

const subs = new Set<() => void>();

/** The setting: off unless this browser keeps it on. */
export function groupingOn(): boolean {
  try {
    return typeof localStorage !== "undefined" && localStorage.getItem(GROUPING_KEY) === "on";
  } catch {
    return false; // a sandboxed frame
  }
}

export function setGrouping(on: boolean) {
  try {
    if (on) localStorage.setItem(GROUPING_KEY, "on");
    else localStorage.removeItem(GROUPING_KEY);
  } catch {
    /* private mode: not kept */
  }
  for (const f of subs) f();
}

export function useGrouping(): boolean {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    groupingOn,
    () => false,
  );
}
