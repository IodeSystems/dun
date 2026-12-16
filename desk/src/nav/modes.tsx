// The side bar's views (Carl 2026-12-11: "the sidebar can be switchable
// between main, projects (anything else?)"). The Main / Projects tabs went
// with the folding sections (docs/mockups/sidebar.html: "Main / Projects
// tabs → gone"): the sessions are the side bar's top; Projects, the tree of
// project folders across the hosts (projects/ProjectsView.tsx), takes their
// place when picked from the switcher (its Projects row) or keyboard mode's
// 2, and its heading's ‹ Sessions comes back. The choice is kept in this
// browser.

import { useSyncExternalStore } from "react";
import * as store from "../store";
import { modeIndexOf, restoredMode } from "./modekeys";

export interface NavMode {
  id: string;
  label: string;
  /** What it lists, for the switcher's row. */
  tip: string;
}

export const navModes: NavMode[] = [
  { id: "main", label: "Sessions", tip: "Sessions, windows and hosts" },
  { id: "projects", label: "Projects", tip: "Project folders and their subprojects, across the hosts" },
];

const KEY = "dun-acp.navMode";
const subs = new Set<() => void>();
let current = (() => {
  try {
    return restoredMode(localStorage.getItem(KEY), navModes.map((m) => m.id));
  } catch {
    return navModes[0].id;
  }
})();

export function navMode(): string {
  return current;
}

export function setNavMode(id: string) {
  if (!navModes.some((m) => m.id === id) || id === current) return;
  current = id;
  try {
    localStorage.setItem(KEY, id);
  } catch {
    /* private mode: kept for the page */
  }
  for (const f of subs) f();
}

export function useNavMode(): string {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => current,
  );
}

export const modeKey = (i: number) => `keyboard mode: ${i + 1}`;

/**
 * In keyboard mode (keys.ts), 1 … 9 pick a view and expand a hidden side
 * bar to show it; keyboard mode stays on. True when e was one.
 */
export function onModeKey(e: KeyboardEvent): boolean {
  const i = modeIndexOf(e, navModes.length);
  if (i === null) return false;
  setNavMode(navModes[i].id);
  if (!store.get().phone && !store.get().sidenav) store.set({ sidenav: true });
  return true;
}

/** Shows the Projects view in the side bar (the switcher's Projects row), showing a hidden side bar. */
export function openProjects() {
  setNavMode("projects");
  if (!store.get().phone && !store.get().sidenav) store.set({ sidenav: true });
}
