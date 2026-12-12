// The session's plan, one quiet line after the transcript (plan.ts says
// when it is drawn; docs/dun-acp.md, "The plan"). Enter or a click opens
// the list, in a box of at most about 2/5 of the screen (.sbox); × hides
// it until its steps change.
//
// No bounce (hold.ts): while the turn runs the block never gets shorter,
// whatever the plan does (a step gone, the plan cleared); after the turn
// an open list lets go only out of view, and a line with nothing left to
// show (cleared, all done) goes at the turn's end. The person's own open,
// shut or × is theirs, at once.

import { memo, useRef } from "react";
import type { PlanEntry } from "../session";
import { useHold } from "./hold";
import { hiddenOf, hidePlan, planKey as planKeyOf, planOpen, planShown, planSummary, setPlanOpen, usePlanState } from "./plan";
import { ScrollBox } from "./Think";

const mark = (s: string) => (s === "completed" ? "✓" : s === "in_progress" ? "→" : "○");

export const PlanLine = memo(function PlanLine({ skey, plan, live }: { skey: string; plan: PlanEntry[]; live: boolean }) {
  usePlanState();
  const ref = useRef<HTMLDivElement>(null);
  const open = planOpen(skey);
  const hidden = hiddenOf(skey);
  const held = useHold(ref, live, `${open}:${hidden ?? ""}`);
  const shown = planShown(plan, live, hidden);
  // Nothing to show: an empty block holds the line's height while the turn
  // runs; after it, or hidden by the person, there is no block (an empty
  // one held in view would be a blank gap that stays).
  if (!shown) return held && live && hidden !== planKeyOf(plan) ? <div ref={ref} className="planBlock" aria-hidden="true" /> : null;
  const { done, total, now } = planSummary(plan);
  return (
    <div ref={ref} className={"planBlock" + (open ? " open" : "")}>
      <div className="trunHead planHead">
        <button type="button" className="trunMain" aria-expanded={open} title={open ? "Fold the plan" : "Show the plan's steps"} onClick={() => setPlanOpen(skey, !open)}>
          <span className="tchev" aria-hidden="true">
            {open ? "▾" : "▸"}
          </span>
          <span className="planLabel">Plan</span>
          <span className="trunCount">
            {done}/{total}
          </span>
          {now ? (
            <>
              <span className="trunSep" aria-hidden="true">
                ·
              </span>
              <span className="trunWhat">
                {mark(now.status)} {now.content}
              </span>
            </>
          ) : (
            <span className="trunWhat planDone">✓ all done</span>
          )}
        </button>
        <button type="button" className="planHide" aria-label="Hide the plan" title="Hide the plan (it comes back when its steps change)" onClick={() => hidePlan(skey, plan)}>
          ×
        </button>
      </div>
      {open && (
        <ScrollBox className="planRows">
          {plan.map((p, i) => (
            <div key={i} className={"planItem " + p.status}>
              <span className="planMark" aria-hidden="true">
                {mark(p.status)}
              </span>
              {p.content}
            </div>
          ))}
        </ScrollBox>
      )}
    </div>
  );
});
