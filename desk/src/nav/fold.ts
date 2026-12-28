// The side bar's sections fold (docs/dun-acp.md "The side bar (as built)";
// Carl's mockup, docs/mockups/sidebar.html "Proposed"): each one's open or
// shut is the person's, remembered in this browser, and nothing opens by
// itself: a section that appears (Scheduled) or fills is as it was
// left, else as it starts. Recent is no section (a "Recent (N)" line in
// each, SideNav.tsx): a fold kept for it before is ignored. Pure but for the
// browser's storage, so tested.

import { useSyncExternalStore } from "react";

/**
 * A section's id. The folder groups' ("folder:…") and the flat bar's
 * Waiting on you and Active ("asks", "active"), gone with grouping by
 * responsibility (grouped.ts), and Your asks and Tasks ("yours", "plans"),
 * gone in docs/notes/desk-asks.md phase h, are ignored when read back.
 */
export type SectionId = "needs" | "pinned" | "working" | "waiting" | "scheduled" | "jobs" | "windows" | "hosts";

/** How each section starts, before the person folds it: the mockup's "as it would open". */
export const FOLD_DEFAULTS: Record<SectionId, boolean> = {
  needs: true,
  pinned: true,
  working: true,
  waiting: true,
  scheduled: false,
  jobs: true,
  windows: false,
  hosts: false, // its one line, each host's name and dot (phase h: on a short screen its rows took the sessions' room)
};

export const FOLD_KEY = "dun-acp.navFold";

/** The remembered folds, read from what the browser kept: only known sections, only booleans. */
export function parseFolds(raw: string | null): Partial<Record<SectionId, boolean>> {
  if (!raw) return {};
  try {
    const v = JSON.parse(raw);
    const out: Partial<Record<SectionId, boolean>> = {};
    if (!v || typeof v !== "object") return out;
    for (const k of Object.keys(v)) if (Object.hasOwn(FOLD_DEFAULTS, k) && typeof v[k] === "boolean") out[k as SectionId] = v[k];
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
