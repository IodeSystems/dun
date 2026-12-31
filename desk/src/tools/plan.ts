// The session's plan's count and the step it is at
// (docs/dun-acp.md, "The plan"). The plan's own line above the transcript is
// gone (Carl 2026-12-17): the composer's Plan chip carries it
// (tiles/Composer.tsx PlanButton), and the plan is a card in the chat
// (plans/PlanCard.tsx).

import type { PlanEntry } from "../session";

/** How much is done and what it names: the entry in progress, else the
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
