// @vitest-environment happy-dom
// The plan's count and its step in progress (docs/dun-acp.md, "The plan"):
// the composer's Plan chip says it (tiles/Composer.tsx PlanButton); an empty
// plan update clears the session's plan.

import { describe, expect, it } from "vitest";
import { applyUpdate, newSession, type PlanEntry } from "../session";
import { planSummary } from "./plan";

const e = (content: string, status = "pending"): PlanEntry => ({
  content,
  status,
});
const five = [e("read", "completed"), e("edit", "completed"), e("test", "in_progress"), e("docs"), e("commit")];

describe("the plan's count", () => {
  it("counts the done and names the step in progress, else the first open", () => {
    expect(planSummary(five)).toEqual({ done: 2, total: 5, now: five[2] });
    expect(planSummary([e("a", "completed"), e("b"), e("c")]).now?.content).toBe("b");
    expect(planSummary([e("a", "completed")]).now).toBeUndefined();
  });
  it("an empty plan update clears the session's plan", () => {
    let s = newSession("k", "a", "/w", "h");
    s = applyUpdate(s, {
      sessionUpdate: "plan",
      entries: [{ content: "step", status: "in_progress" }],
    });
    expect(s.plan).toHaveLength(1);
    s = applyUpdate(s, { sessionUpdate: "plan", entries: [] });
    expect(s.plan).toEqual([]);
  });
});
