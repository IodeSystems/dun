// @vitest-environment happy-dom
// The session's plan as one quiet line (docs/dun-acp.md, "The plan"):
// "Plan 2/5 · → the step in progress", shut by default, open to the list;
// × hides it until its steps change; gone once every step is done and the
// turn is over; an empty plan update clears it.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyUpdate, newSession, type PlanEntry } from "../session";
import { planKey, planShown, planSummary, resetPlanState } from "./plan";
import { PlanLine } from "./PlanLine";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const e = (content: string, status = "pending"): PlanEntry => ({
  content,
  status,
});
const five = [e("read", "completed"), e("edit", "completed"), e("test", "in_progress"), e("docs"), e("commit")];

describe("the plan's line", () => {
  it("counts the done and names the step in progress, else the first open", () => {
    expect(planSummary(five)).toEqual({ done: 2, total: 5, now: five[2] });
    expect(planSummary([e("a", "completed"), e("b"), e("c")]).now?.content).toBe("b");
    expect(planSummary([e("a", "completed")]).now).toBeUndefined();
  });
  it("is keyed by its steps' text, not their status", () => {
    expect(planKey(five)).toBe(planKey(five.map((p) => ({ ...p, status: "completed" }))));
    expect(planKey(five)).not.toBe(planKey([...five, e("tag")]));
    expect(planKey([e("a")])).not.toBe(planKey([e("b")]));
  });
  it("is not drawn when empty, hidden for its key, or all done after the turn", () => {
    expect(planShown([], true, undefined)).toBe(false);
    expect(planShown(five, false, undefined)).toBe(true);
    expect(planShown(five, false, planKey(five))).toBe(false);
    expect(planShown([...five, e("more")], false, planKey(five))).toBe(true);
    const done = five.map((p) => ({ ...p, status: "completed" }));
    expect(planShown(done, true, undefined)).toBe(true); // the turn runs: it stays
    expect(planShown(done, false, undefined)).toBe(false);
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

describe("PlanLine", () => {
  let host: HTMLDivElement;
  let root: Root;
  const draw = (plan: PlanEntry[], live = false) => act(() => root.render(<PlanLine skey="s" plan={plan} live={live} />));
  beforeEach(() => {
    resetPlanState();
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });
  const main = () => host.querySelector<HTMLButtonElement>(".trunMain")!;
  const hide = () => host.querySelector<HTMLButtonElement>('button[aria-label="Hide the plan"]');

  it("is one shut line: the count and the step in progress, no list, no box", () => {
    draw(five);
    expect(main().textContent).toBe("▸Plan2/5·→ test");
    expect(main().getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector(".planRows")).toBeNull();
    expect(host.querySelector(".plan")).toBeNull();
  });
  it("opens to every step in a capped box, and shuts again", () => {
    draw(five);
    act(() => main().click());
    expect(main().getAttribute("aria-expanded")).toBe("true");
    const rows = host.querySelector(".planRows")!;
    expect(rows.classList.contains("sbox")).toBe(true);
    expect([...rows.querySelectorAll(".planItem")].map((r) => r.textContent)).toEqual(["✓read", "✓edit", "→test", "○docs", "○commit"]);
    act(() => main().click());
    expect(host.querySelector(".planRows")).toBeNull();
  });
  it("× hides it until its steps change; a step done does not bring it back", () => {
    draw(five);
    act(() => hide()!.click());
    expect(host.querySelector(".planBlock")).toBeNull();
    draw(five.map((p, i) => (i === 2 ? { ...p, status: "completed" } : p)));
    expect(host.querySelector(".planBlock")).toBeNull();
    draw([...five, e("tag")]);
    expect(main().textContent).toContain("Plan2/6");
  });
  it("is gone when every step is done once the turn is over, and when cleared", () => {
    const done = five.map((p) => ({ ...p, status: "completed" }));
    draw(done);
    expect(host.querySelector(".planBlock")).toBeNull();
    draw(five);
    expect(host.querySelector(".planBlock")).not.toBeNull();
    draw([]);
    expect(host.querySelector(".planBlock")).toBeNull();
  });
  it("while the turn runs, all done reads so and the line stays", () => {
    draw(
      five.map((p) => ({ ...p, status: "completed" })),
      true,
    );
    expect(main().textContent).toBe("▸Plan5/5✓ all done");
  });
  it("cleared while the turn runs, its block stays (no bounce), empty; after, it goes", () => {
    draw(five, true);
    draw([], true);
    const b = host.querySelector(".planBlock");
    expect(b).not.toBeNull();
    expect(b!.textContent).toBe("");
    expect(b!.getAttribute("aria-hidden")).toBe("true");
    draw([], false);
    expect(host.querySelector(".planBlock")).toBeNull();
  });
  it("× while the turn runs leaves no block", () => {
    draw(five, true);
    act(() => hide()!.click());
    expect(host.querySelector(".planBlock")).toBeNull();
  });
});
