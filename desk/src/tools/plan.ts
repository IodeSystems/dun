// The session's plan as one quiet line (docs/dun-acp.md, "The plan"):
//
//   ▸ Plan 2/5 · → Run the tests                              ×
//
// It was a bordered box after the transcript, always open, never gone;
// with the fold's ask node as its one entry it sat large and stale while
// the person chatted on (Carl 2026-12-11). Now a line like a run of tool
// calls: shut by default, open to the list in a box of at most about 2/5
// of the screen. It is not drawn when there is nothing to show: no
// entries, every entry completed once the turn is over, or the person
// hid it (×), which lasts until the plan's steps change (its key).

import { useSyncExternalStore } from "react";
import type { PlanEntry } from "../session";

/** The line's count and what it names: the entry in progress, else the
 *  first not completed; undefined when every entry is completed. */
export function planSummary(plan: PlanEntry[]): {
  done: number;
  total: number;
  now?: PlanEntry;
} {
  const done = plan.filter((p) => p.status === "completed").length;
  const now = plan.find((p) => p.status === "in_progress") ?? plan.find((p) => p.status !== "completed");
  return { done, total: plan.length, now };
}

/** A plan's key for the person's ×: its steps' text, so a step done does
 *  not bring a hidden plan back, a step added, removed or reworded does. */
export const planKey = (plan: PlanEntry[]): string => JSON.stringify(plan.map((p) => p.content));

/** Whether the line is drawn. live: the session's turn runs now; hidden:
 *  the key the person hid, if any. */
export function planShown(plan: PlanEntry[], live: boolean, hidden: string | undefined): boolean {
  if (plan.length === 0) return false;
  if (hidden !== undefined && hidden === planKey(plan)) return false;
  if (!live && plan.every((p) => p.status === "completed")) return false;
  return true;
}

// The person's × and open, per session, in memory (like tools/fold.ts):
// it lasts through re-renders and a tile's remount, not a reload.
const hiddenKeys = new Map<string, string>();
const opened = new Map<string, boolean>();
const subs = new Set<() => void>();
let ver = 0;
const changed = () => {
  ver++;
  subs.forEach((f) => f());
};

export const hiddenOf = (skey: string) => hiddenKeys.get(skey);
export function hidePlan(skey: string, plan: PlanEntry[]) {
  hiddenKeys.set(skey, planKey(plan));
  changed();
}
export const planOpen = (skey: string) => opened.get(skey) ?? false;
export function setPlanOpen(skey: string, open: boolean) {
  opened.set(skey, open);
  changed();
}

export function usePlanState(): number {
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
export function resetPlanState() {
  hiddenKeys.clear();
  opened.clear();
  changed();
}
