// A step's sub-agent report as the plan view shows it (Carl 2026-12-30;
// docs/plan-format.md "Sub-agent report"): one line of resolution first,
// from the step's status, its report's first line (the result file's
// summary) and its check, then the report's words, then its closing block
// as two lists (markdown/ReportBlock.tsx), never the raw JSON.
//
//   Done: <summary>. Check `<done when>` passed.
//   Done: <summary>. Check `<done when>` failed (exit N).
//   Not done: <why>.
//
// The check's clause only when the check is known (check: its exit); a
// step with no done when has none.

import { Markdown } from "../markdown/Markdown";
import { ReportBlock, splitReport } from "../markdown/ReportBlock";
import type { PlanStep } from "./plans";

export interface StepCheck {
  exit: number;
  ok: boolean;
}

const stop = (s: string) => (/[.!?]$/.test(s) ? s : s + ".");

/** A report's first line, its resolution, as the sub-agent wrote it (agents.go resolutionLine): "" when it starts with its block. */
export function summaryOf(report: string): string {
  const first = splitReport(report).words.trim().split("\n")[0]?.trim() ?? "";
  return first.replace(/^#+\s*/, "");
}

/** The report's lead line, from the step's status, the report's summary and the check. */
export function reportLead(step: Pick<PlanStep, "status" | "reason" | "doneWhen">, said: string, check?: StepCheck): string {
  const summary = said.replace(/^(not )?done\s*[:.-]\s*/i, ""); // its own "Done:" is the lead's
  if (step.status !== "done") return "Not done: " + stop(step.reason || summary || "its step is " + step.status);
  let out = "Done" + (summary ? ": " + stop(summary) : ".");
  if (check && step.doneWhen) out += " Check `" + step.doneWhen + "` " + (check.ok ? "passed." : "failed (exit " + check.exit + ").");
  return out;
}

/** A step's report: its lead line, its words after their first line, its closing block as lists. */
export function ReportView({ step, report, check, host, cwd }: { step: Pick<PlanStep, "status" | "reason" | "doneWhen">; report: string; check?: StepCheck; host: string; cwd: string }) {
  const { words, closing } = splitReport(report);
  const summary = summaryOf(report);
  const rest = words.trim().split("\n").slice(summary ? 1 : 0).join("\n").trim();
  return (
    <div className="plReport">
      <p className="plReportLead">{reportLead(step, summary, check)}</p>
      {rest && <Markdown text={rest} cwd={cwd} host={host} />}
      {closing && (
        <div className="md">
          <ReportBlock c={closing} />
        </div>
      )}
    </div>
  );
}
