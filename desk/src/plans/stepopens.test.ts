// @vitest-environment happy-dom
// A plan's step row opens what it needs (PlansWin.tsx stepOpens): a step
// whose ask waits on the person opens that ask in full (Carl 2026-12-28:
// "I am unable to click on things and address them"); a worked step its
// worker's session; the rest nothing.

import { describe, expect, it, vi } from "vitest";

const openAskFull = vi.fn();
vi.mock("../store", async (orig) => ({ ...(await orig<object>()), openAskFull: (h: string, a: string) => openAskFull(h, a) }));

import { stepOpens } from "./PlansWin";
import type { Plan, PlanAsk } from "./plans";

const p = { host: "work", session: "s1", agent: "dun", sessionId: "s1", cwd: "/w" } as unknown as Plan;
const ask = (more: Partial<PlanAsk> = {}) => ({ id: "pa_197", host: "work", session: "s1", step: "197", ...more }) as PlanAsk;

describe("stepOpens", () => {
  it("a step whose proposal waits on you opens that proposal", () => {
    const go = stepOpens(p, { id: "197", status: "todo" }, [ask()]);
    expect(go?.tip).toMatch(/waits on you/);
    go!.open();
    expect(openAskFull).toHaveBeenCalledWith("work", "pa_197");
  });

  it("a closed ask, another step's or another session's, opens nothing for a step nobody works", () => {
    expect(stepOpens(p, { id: "197", status: "todo" }, [ask({ status: "withdrawn" })])).toBeUndefined();
    expect(stepOpens(p, { id: "198", status: "todo" }, [ask()])).toBeUndefined();
    expect(stepOpens(p, { id: "197", status: "todo" }, [ask({ session: "s2" })])).toBeUndefined();
  });

  it("a worked step still opens its worker's session", () => {
    expect(stepOpens(p, { id: "13", status: "doing" }, [])?.tip).toMatch(/owner works it/);
  });
});
