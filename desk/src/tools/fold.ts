// What is open of a session's tool calls (docs/dun-acp.md, "Tool call
// groups"): a run (named by its first call's id) and a call, each open or
// shut by the person; Expand all / Collapse all over a session; and the
// browser's setting, grouped (the default) or every call drawn whole as
// before. Kept in memory per session, outside the log's rows, so it lasts
// through re-renders and the log's paging; the setting in localStorage.

import { useSyncExternalStore } from "react";

export type ToolsView = "grouped" | "expanded";
export const VIEW_KEY = "dun-acp.tools.view";

interface SessionFold {
  all?: boolean; // the last Expand all (true) or Collapse all (false)
  open: Map<string, boolean>; // runs and calls the person opened or shut since
}

const folds = new Map<string, SessionFold>();
const subs = new Set<() => void>();
let ver = 0;
let view: ToolsView = readView();

function readView(): ToolsView {
  try {
    return typeof localStorage !== "undefined" && localStorage.getItem(VIEW_KEY) === "expanded" ? "expanded" : "grouped";
  } catch {
    return "grouped";
  }
}

function changed() {
  ver++;
  subs.forEach((f) => f());
}

const fold = (skey: string) => {
  let f = folds.get(skey);
  if (!f) folds.set(skey, (f = { open: new Map() }));
  return f;
};

/** Whether a run or call (by id) is open in a session; dflt when no one said. */
export function isOpen(skey: string, id: string, dflt = false): boolean {
  const f = folds.get(skey);
  return f?.open.get(id) ?? f?.all ?? dflt;
}

/** What the person said of a run, call or thought (opened, shut, or by
 *  Expand all / Collapse all); undefined when they said nothing. */
export function said(skey: string, id: string): boolean | undefined {
  const f = folds.get(skey);
  return f?.open.get(id) ?? f?.all;
}

export function setOpen(skey: string, id: string, open: boolean) {
  fold(skey).open.set(id, open);
  changed();
}

export const toggle = (skey: string, id: string, dflt = false) => setOpen(skey, id, !isOpen(skey, id, dflt));

/** Expand all (every run and call open) or Collapse all (every one shut). */
export function setAll(skey: string, open: boolean) {
  const f = fold(skey);
  f.all = open;
  f.open.clear();
  changed();
}

/** The last of Expand all / Collapse all in a session, if either was used. */
export const allOf = (skey: string) => folds.get(skey)?.all;

export const getView = () => view;

export function setView(v: ToolsView) {
  view = v;
  try {
    localStorage.setItem(VIEW_KEY, v);
  } catch {
    /* private mode: for this page only */
  }
  changed();
}

/** Re-renders on any change of the above; returns a version number. */
export function useFolds(): number {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => ver,
    () => ver,
  );
}

/** Tests: forget everything. */
export function resetFolds() {
  folds.clear();
  view = readView();
  changed();
}
