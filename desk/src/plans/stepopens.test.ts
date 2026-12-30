// @vitest-environment happy-dom
// A plan's step row opens what it needs (PlansWin.tsx stepOpens): a step
// whose ask waits on the person opens that ask in full (Carl 2026-12-28:
// "I am unable to click on things and address them"); a worked step its
// worker's session; the rest nothing.

import { describe, expect, it, vi } from "vitest";

const openAskFull = vi.fn();
const openAgent = vi.fn();
const openPlans = vi.fn();
vi.mock("../store", async (orig) => ({ ...(await orig<object>()), openAskFull: (h: string, a: string) => openAskFull(h, a), openAgent: (h: string, id: string) => openAgent(h, id), openPlans: (v: object) => openPlans(v) }));

import { stepOpens } from "./PlansWin";
import { resetPlansForTest, setPlansForTest, stepWorker, type Plan, type PlanAsk } from "./plans";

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

  // Carl 2026-12-30: "! 197 Proposal: Push branch … waiting on you" did nothing on click.
  describe("a step marked you always opens something", () => {
    const you = { id: "197", status: "blocked" as const, blockedBy: "you", ask: "approve" as const };
    it("its ask waiting on a session (owner first): opens it, and says whom it waits on", () => {
      const go = stepOpens(p, you, [ask({ to: "s7", toName: "site:0912" })], []);
      expect(go?.tip).toBe("waits on site:0912: open it");
      go!.open();
      expect(openAskFull).toHaveBeenLastCalledWith("work", "pa_197");
    });
    it("its ask from a session in the plan's tree (a sub-agent, a spawned one): opens it", () => {
      stepOpens(p, you, [ask({ id: "pa_sub", session: "s1.2" })], [])!.open();
      expect(openAskFull).toHaveBeenLastCalledWith("work", "pa_sub");
      stepOpens(p, you, [ask({ id: "pa_kid", session: "k9", spawnedBy: "s1" })], [])!.open();
      expect(openAskFull).toHaveBeenLastCalledWith("work", "pa_kid");
      expect(stepOpens(p, you, [ask({ id: "pa_sub", session: "s1.2" }), ask({ id: "pa_own" })], [])!.tip).toMatch(/waits on you/); // the plan's own first
    });
    it("its owner's ask handed up to it (owner first): opens that ask", () => {
      stepOpens(p, you, [ask({ id: "pa_owner", session: "o3", step: "2", owner: { parent: "s1", parentStep: "197" } as PlanAsk["owner"] })], [])!.open();
      expect(openAskFull).toHaveBeenLastCalledWith("work", "pa_owner");
    });
    it("no ask listed for it (not read yet, a listing older than the step): opens the step's place in the plan", () => {
      const go = stepOpens(p, you, [], []);
      expect(go?.tip).toBe("its ask is not listed: open the step");
      go!.open();
      expect(openPlans).toHaveBeenLastCalledWith({ host: "work", session: "s1", step: "197" });
    });
    it("its ask closed: opens the record", () => {
      setPlansForTest("work", { closed: [{ id: "pa_was", session: "s1", agent: "dun", sessionId: "s1", cwd: "/w", step: "197", kind: "approve", question: "Push?", spawnedBy: "", status: "withdrawn" }] });
      const go = stepOpens(p, you, [], []);
      expect(go?.tip).toMatch(/you were asked/);
      go!.open();
      expect(openAskFull).toHaveBeenLastCalledWith("work", "pa_was");
      resetPlansForTest();
    });
  });
});
