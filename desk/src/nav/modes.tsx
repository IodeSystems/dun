// The side bar's modes (Carl 2026-12-11: "the sidebar can be switchable
// between main, projects (anything else?)"): a compact switch at the top of
// the side bar, and the mode's view below it. Main is the side navigation
// as it was (SideNav.tsx); Projects is the tree of project folders across
// the hosts (projects/ProjectsView.tsx). A later mode (an organizer Inbox)
// is one more entry in navModes. Window mode's 1, 2 … pick one (Shift Shift, then the digit); the choice is
// kept in this browser. The phone's drawer has the same switch.

import { useSyncExternalStore, type ReactNode } from "react";
import * as store from "../store";
import { ProjectsView } from "../projects/ProjectsView";
import { SideNav, type SideNavProps } from "./SideNav";
import { modeIndexOf, restoredMode } from "./modekeys";
import "../projects/projects.css";

export interface NavMode {
  id: string;
  label: string;
  /** What it lists, for the switch's tooltip. */
  tip: string;
  icon: () => ReactNode;
  /** The expanded view (the collapsed rail is Main's for every mode). */
  View: (p: SideNavProps) => ReactNode;
}

export const navModes: NavMode[] = [
  { id: "main", label: "Main", tip: "Sessions, windows and hosts", icon: IconMain, View: (p) => <SideNav {...p} /> },
  { id: "projects", label: "Projects", tip: "Project folders and their subprojects, across the hosts", icon: IconProjects, View: (p) => <ProjectsView {...p} /> },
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

export const modeKey = (i: number) => `Shift Shift ${i + 1}`;

/**
 * In window mode (keys.ts), 1 … 9 pick a mode and expand a collapsed side
 * bar to show it; window mode then ends. True when e was one.
 */
export function onModeKey(e: KeyboardEvent): boolean {
  const i = modeIndexOf(e, navModes.length);
  if (i === null) return false;
  setNavMode(navModes[i].id);
  store.set({ mode: null, ...(!store.get().phone && !store.get().sidenav ? { sidenav: true } : {}) });
  return true;
}

/** The switch: a row of the modes, the current one pressed. */
export function ModeSwitch({ collapsed = false, onPick }: { collapsed?: boolean; onPick?: () => void }) {
  const mode = useNavMode();
  return (
    <div className={"modeSwitch" + (collapsed ? " col" : "")} role="tablist" aria-label="Side bar mode">
      {navModes.map((m, i) => (
        <button
          key={m.id}
          role="tab"
          aria-selected={m.id === mode}
          className={"modeBtn" + (m.id === mode ? " on" : "")}
          title={`${m.label}: ${m.tip} (${modeKey(i)})`}
          aria-label={collapsed ? `${m.label} (${modeKey(i)})` : undefined}
          onClick={() => {
            setNavMode(m.id);
            if (collapsed) store.set({ sidenav: true });
            onPick?.();
          }}
        >
          {m.icon()}
          {!collapsed && <span>{m.label}</span>}
        </button>
      ))}
    </div>
  );
}

/** The side bar's body: the switch, then the mode's view. */
export function NavModes(p: SideNavProps) {
  const mode = useNavMode();
  if (p.collapsed)
    return (
      <>
        <ModeSwitch collapsed />
        <SideNav {...p} />
      </>
    );
  const m = navModes.find((x) => x.id === mode) ?? navModes[0];
  return (
    <>
      <ModeSwitch />
      <m.View {...p} />
    </>
  );
}

const svg = { width: 16, height: 16, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 1.8, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

function IconMain() {
  return (
    <svg {...svg}>
      <path d="M5 6.5h14M5 12h14M5 17.5h9" />
    </svg>
  );
}

export function IconProjects() {
  return (
    <svg {...svg}>
      <path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />
      <path d="M9 13.5h6" />
    </svg>
  );
}
