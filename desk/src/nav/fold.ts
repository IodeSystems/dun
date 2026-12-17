// The side bar's sections fold (docs/dun-acp.md "The side bar (as built)";
// Carl's mockup, docs/mockups/sidebar.html "Proposed"): each one's open or
// shut is the person's, remembered in this browser, and nothing opens by
// itself: a section that appears (Waiting on you) or fills is as it was
// left, else as it starts. Pure but for the browser's storage, so tested.

import { useSyncExternalStore } from "react";

export type SectionId = "asks" | "proposals" | "plans" | "waiting" | "pinned" | "today" | "earlier" | "scheduled" | "jobs" | "windows" | "hosts";

/** How each section starts, before the person folds it: the mockup's "as it would open". */
export const FOLD_DEFAULTS: Record<SectionId, boolean> = {
  asks: true,
  proposals: true,
  plans: true,
  waiting: true,
  pinned: true,
  today: true,
  earlier: false,
  scheduled: false,
  jobs: true,
  windows: false,
  hosts: true,
};

export const FOLD_KEY = "dun-acp.navFold";

/** The remembered folds, read from what the browser kept: only known sections, only booleans. */
export function parseFolds(raw: string | null): Partial<Record<SectionId, boolean>> {
  if (!raw) return {};
  try {
    const v = JSON.parse(raw);
    const out: Partial<Record<SectionId, boolean>> = {};
    if (!v || typeof v !== "object") return out;
    for (const k of Object.keys(FOLD_DEFAULTS) as SectionId[]) if (typeof v[k] === "boolean") out[k] = v[k];
    return out;
  } catch {
    return {};
  }
}

/** Whether a section is open: as the person left it, else as it starts. */
export function isOpen(folds: Partial<Record<SectionId, boolean>>, id: SectionId): boolean {
  return folds[id] ?? FOLD_DEFAULTS[id];
}

let folds: Partial<Record<SectionId, boolean>> = (() => {
  try {
    return parseFolds(typeof localStorage !== "undefined" ? localStorage.getItem(FOLD_KEY) : null);
  } catch {
    return {}; // a sandboxed frame
  }
})();
const subs = new Set<() => void>();

export function foldsNow(): Partial<Record<SectionId, boolean>> {
  return folds;
}

/** Opens or shuts a section, and remembers it. */
export function setOpen(id: SectionId, open: boolean) {
  folds = { ...folds, [id]: open };
  try {
    localStorage.setItem(FOLD_KEY, JSON.stringify(folds));
  } catch {
    /* private mode: kept for the page */
  }
  for (const f of subs) f();
}

export const toggle = (id: SectionId) => setOpen(id, !isOpen(folds, id));

/** Forgets every fold (tests; a reset). */
export function resetFolds() {
  folds = {};
  try {
    localStorage.removeItem(FOLD_KEY);
  } catch {
    /* nothing kept */
  }
  for (const f of subs) f();
}

export function useFolds(): Partial<Record<SectionId, boolean>> {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => folds,
    () => folds,
  );
}
