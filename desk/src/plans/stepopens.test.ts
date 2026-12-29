// @vitest-environment happy-dom
// A plan's step row opens what it needs (PlansWin.tsx stepOpens): a step
// whose ask waits on the person opens that ask in full (Carl 2026-12-28:
// "I am unable to click on things and address them"); a worked step its
// worker's session; the rest nothing.

import { describe, expect, it, vi } from "vitest";

const openAskFull = vi.fn();
const openAgent = vi.fn();
vi.mock("../store", async (orig) => ({ ...(await orig<object>()), openAskFull: (h: string, a: string) => openAskFull(h, a), openAgent: (h: string, id: string) => openAgent(h, id) }));

import { stepOpens } from "./PlansWin";
import { stepWorker, type Plan, type PlanAsk } from "./plans";

const p = { host: "work", session: "s1", agent: "dun", sessionId: "s1", cwd: "/w", tracked: [] } as unknown as Plan;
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
    expect(stepOpens(p, { id: "13", status: "doing" }, [], [])?.tip).toMatch(/owner works it/);
  });

  it("a step a sub-agent works or worked opens that sub-agent's own session, never its parent's", () => {
    const go = stepOpens(p, { id: "13", status: "doing", owner: "child 2" }, [], []);
    expect(go?.tip).toBe("sub-agent 2 works it: open its session");
    go!.open();
    expect(openAgent).toHaveBeenLastCalledWith("work", "s1.2");
    // Done: "child N" is cleared (harness stepEnded); the sub-agent titled for it.
    const done = stepOpens(p, { id: "13", title: "Fix login", status: "done" }, [], [{ id: "s1.3", title: "Fix login" }]);
    expect(done?.tip).toBe("sub-agent 3 worked it: open its session");
    done!.open();
    expect(openAgent).toHaveBeenLastCalledWith("work", "s1.3");
    expect(stepOpens(p, { id: "13", title: "Fix login", status: "done" }, [], [])).toBeUndefined(); // the plan's own: nothing
  });
});

describe("stepWorker", () => {
  const plan = (tracked: { step: string; worker?: string }[] = []) => ({ session: "s1", tracked }) as unknown as Plan;
  it("reads the owner, the tracked worker, the sub-agent titled for it, else the plan's own session", () => {
    expect(stepWorker(plan(), { id: "1", owner: "child 4" })).toBe("s1.4");
    expect(stepWorker(plan(), { id: "1", owner: "child 20261229-101500" })).toBe("20261229-101500"); // a spawned child (6d)
    expect(stepWorker(plan([{ step: "1", worker: "d7" }]), { id: "1" })).toBe("d7");
    expect(stepWorker(plan([{ step: "1", worker: "s1" }]), { id: "1", title: "Parse" }, [{ id: "s1.1", title: "Parse" }, { id: "s1.3", title: " Parse " }, { id: "s2.9", title: "Parse" }])).toBe("s1.3"); // the newest of its own
    expect(stepWorker(plan(), { id: "1", title: "Parse" }, [{ id: "s1.1", title: "Other" }, { id: "s1.2" }])).toBe("s1");
    expect(stepWorker(plan(), { id: "1", title: "" }, [{ id: "s1.1", title: "" }])).toBe("s1");
  });
});
