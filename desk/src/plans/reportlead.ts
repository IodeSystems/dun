// A step's report's lead line (Carl 2026-12-30; docs/plan-format.md
// "Sub-agent report"), pure: the plan view (ReportView.tsx) and the side
// bar's tree tip (nav/asktree.ts) say it the same way.

import { splitReport } from "../markdown/ReportBlock";
import type { PlanStep } from "./plans";

const stop = (s: string) => (/[.!?]$/.test(s) ? s : s + ".");

/** A report's first line, its resolution, as the sub-agent wrote it (agents.go resolutionLine): "" when it starts with its block. */
export function summaryOf(report: string): string {
  const first = splitReport(report).words.trim().split("\n")[0]?.trim() ?? "";
  return first.replace(/^#+\s*/, "");
}

/** The report's lead line, from the step's status, the report's summary and the check: "No check." when done when names no command. */
export function reportLead(step: Pick<PlanStep, "status" | "reason" | "summary" | "check">, said = step.summary ?? ""): string {
  const summary = said.replace(/^(not )?done\s*[:.-]\s*/i, ""); // its own "Done:" is the lead's
  if (step.status !== "done") return "Not done: " + stop(step.reason || summary || "its step is " + step.status);
  let out = "Done" + (summary ? ": " + stop(summary) : ".");
  const c = step.check;
  if (c) out += c.command ? " Check `" + c.command + "` " + (c.ok ? "passed." : "failed (exit " + c.exit + ").") : " No check.";
  return out;
}

