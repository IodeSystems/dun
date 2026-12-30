// A step's sub-agent report as the plan view shows it (Carl 2026-12-30;
// docs/plan-format.md "Sub-agent report"): one line of resolution first,
// from the step's status, its report's first line (the result file's
// summary) and its check, then the report's words, then its closing block
// as two lists (markdown/ReportBlock.tsx), never the raw JSON.
//
//   Done: <summary>. Check `<command>` passed.
//   Done: <summary>. Check `<command>` failed (exit N).
//   Done: <summary>. No check.            (done when names no command)
//   Not done: <why>.
//
// The summary and the check are the listing's (PlanStep summary, check:
// the outcome dun keeps beside the report, proto.StepOutcome); the
// report's text, when the caller has it, adds its words and its lists.
// No check known (a dun from before): no check clause.

import { Markdown } from "../markdown/Markdown";
import { ReportBlock, splitReport } from "../markdown/ReportBlock";
import type { PlanStep } from "./plans";
import { reportLead, summaryOf } from "./reportlead";

/** A step's report: its lead line, then, given the report's text, its words after their first line and its closing block as lists. */
export function ReportView({ step, report = "", host, cwd }: { step: Pick<PlanStep, "status" | "reason" | "summary" | "check">; report?: string; host: string; cwd: string }) {
  const { words, closing } = splitReport(report);
  const said = summaryOf(report);
  const rest = words.trim().split("\n").slice(said ? 1 : 0).join("\n").trim();
  return (
    <div className="plReport">
      <p className="plReportLead">{reportLead(step, step.summary || said)}</p>
      {rest && <Markdown text={rest} cwd={cwd} host={host} />}
      {closing && (
        <div className="md">
          <ReportBlock c={closing} />
        </div>
      )}
    </div>
  );
}
