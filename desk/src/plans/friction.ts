// A harness review's friction report (docs/dun-acp.md "The session
// review"; Carl 2026-12-18: "wire this up to the report issue and only
// include the harness problems if there is significant friction", "offer
// the user to review and submit the friction report"). The items ticked
// become one report, prefilled in Report a bug: one issue a review reads
// better in a tracker than one an item, and keeps a review inside the
// form's rate limit. The person reads it, edits it, and sends it with the
// form's own button; nothing goes before.

import type { ReviewAsk, ReviewItem } from "./plans";
import type { Kind } from "../debug/reports";

/** An item's sort, cost and recurrence, in words. */
export function costLine(it: ReviewItem): string {
  const sort = it.sort === "defect" ? "Defect" : "Friction";
  return `${sort}. Cost: ${it.cost || "not given"}.${it.recurs ? " Recurs: in the harness log from earlier reviews." : " First seen."}`;
}

/** The report of review r's items numbered ns: a bug when one is a dun defect, else a feature request. */
export function frictionReport(r: ReviewAsk, ns: number[]): { kind: Kind; text: string } {
  const items = r.items.filter((i) => ns.includes(i.n));
  const head = `Friction in dun, found by a harness review of a closed session${r.taskKind ? ` (task: ${r.taskKind})` : ""}.`;
  const body = items.map((i) => [`${i.n}. ${i.title}`, costLine(i), i.body].filter(Boolean).join("\n"));
  return { kind: items.some((i) => i.sort === "defect") ? "bug" : "feature", text: [head, ...body].join("\n\n") };
}

