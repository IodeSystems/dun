// @vitest-environment happy-dom
// A sub-agent row's state (Carl 2026-12-30; tree.ts AgentState, asktree.ts
// chatState): exactly one of working, waiting on you, waiting on a
// session, done, dropped, stopped, idle, from the fields the host sends;
// its word at the row's right, its icon by it (a check for done, the plain
// ring for idle only); the "N more" line counts the done.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Ask, Node } from "../asks/model";
import type { PlanStep } from "../plans/plans";
import { chatState } from "./asktree";
import { resetTreesForTest, toggleTree, TreeList } from "./TreeRows";
import { agentWord, isLive, stateOfActivity, stepActivity, type TreeItem } from "./tree";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-30T12:00:00Z"));

const H = "hz";
const node = (id: string, more: Partial<Node> = {}): Node => ({ host: H, id, open: { agent: "dun", sessionId: id, cwd: "/w/api" }, cwd: "/w/api", ...more });
const parent = node("p1");
const ask = (state: Ask["state"], more: Partial<Ask> = {}) => ({ state, ...more }) as Ask;
const step = (status: PlanStep["status"], reason?: string) => ({ id: "2", title: "Fix it", status, ...(reason ? { reason } : {}) }) as PlanStep;

describe("chatState", () => {
  it("is each state from its fields", () => {
    const st = (c: Node, own?: Ask, p: Node = parent, s?: PlanStep) => chatState(c, own, p, s);
    expect(st(node("a", { light: { run: "asking" } }))).toEqual({ state: "waiting" });
    expect(st(node("a", { light: { run: "idle", outcome: "blocked-you" } }))).toEqual({ state: "waiting" });
    expect(st(node("a"), ask("needs"))).toEqual({ state: "waiting" });
    expect(st(node("a", { light: { run: "working" } }))).toEqual({ state: "working" });
    expect(st(node("a", { row: { state: "busy" } as Node["row"] }))).toEqual({ state: "working" });
    // An ask whose turn is over, waiting on what it started: named.
    const kid = node("k", { cwd: "/w/api/fix-login" });
    expect(st(node("a", { light: { run: "idle" } }), ask("working", { waits: [kid] }))).toEqual({ state: "waiting-on", on: "fix-login" });
    expect(st(node("a", { light: { run: "idle", outcome: "done" } }))).toEqual({ state: "done" }); // it reported (proto.ModelSession.Done)
    expect(st(node("a", { light: { run: "idle" } }), undefined, parent, step("done"))).toEqual({ state: "done" });
    expect(st(node("a", { light: { run: "idle", outcome: "done" } }), undefined, parent, step("dropped", "not needed"))).toEqual({ state: "dropped", why: "its step was dropped: not needed" });
    expect(st(node("a", { light: { run: "idle" } }), undefined, node("p1", { light: { run: "idle", outcome: "done" } }))).toEqual({ state: "dropped", why: "its parent finished before it did" });
    expect(st(node("a", { light: { run: "stopped", outcome: "failed" } }))).toEqual({ state: "stopped", why: "its last turn ended short" });
    expect(st(node("a", { light: { run: "idle" } }))).toEqual({ state: "idle" });
    // Carl's beta (2026-12-30): its turn over, no outcome, its step still open: its parent owes the next move.
    expect(st(node("a", { light: { run: "idle" } }), undefined, parent, step("doing"))).toEqual({ state: "waiting-on", on: "its parent", why: "its turn ended; its step 2 is doing, its parent's to check and close" });
    expect(st(node("a", { light: { run: "idle" } }), undefined, parent, step("todo"))).toEqual({ state: "idle" }); // not started on it
  });

  it("a side bar session's activity: your turn and scheduled are idle", () => {
    expect(stateOfActivity("your-turn")).toBe("idle");
    expect(stateOfActivity("scheduled")).toBe("idle");
    expect(stateOfActivity("plan-working")).toBe("working");
    expect(stateOfActivity("done")).toBe("done");
  });

  it("its word and icon follow the state; only working and waiting are live", () => {
    const it = (state: TreeItem["state"], on?: string): TreeItem => ({ key: "a", kind: "agent", host: H, title: "a", full: "a", state, ...(on ? { on } : {}), children: [] });
    expect(agentWord(it("waiting"))).toBe("waiting on you");
    expect(agentWord(it("waiting-on", "fix-login"))).toBe("waiting on fix-login");
    expect(agentWord(it("idle"))).toBe("finished its turn"); // never a bare "idle"
    expect(stepActivity(it("done"))).toBe("done");
    expect(stepActivity(it("idle"))).toBe("your-turn"); // the plain ring
    expect(stepActivity(it("dropped"))).toBe("dropped");
    expect(isLive(it("waiting-on"))).toBe(true);
    expect(isLive(it("done"))).toBe(false);
    expect(isLive(it("idle"))).toBe(false);
  });
});

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetTreesForTest();
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("a sub-agent's row", () => {
  const agent = (key: string, state: TreeItem["state"], more: Partial<TreeItem> = {}): TreeItem => ({ key, kind: "agent", host: H, title: key, full: key, worker: key, state, children: [], ...more });

  it("says its state at its right; the N more line counts the done", () => {
    act(() => toggleTree("t"));
    const items = [agent("Fix the tow-source", "done", { at: 3 }), agent("Explain why stg", "idle", { at: 2 }), agent("Run the tests", "working"), agent("Old probe", "dropped", { why: "its parent finished before it did", at: 1 })];
    act(() => root.render(<TreeList tkey="t" items={items} onOpen={() => {}} />));
    const fold = el.querySelector<HTMLButtonElement>(".navTreeFold")!;
    expect(fold.textContent).toBe("3 more, 1 done");
    act(() => fold.click());
    const rows = [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow:not(.navTreeFold)")];
    expect(rows.map((r) => r.querySelector(".navM")?.textContent)).toEqual(["working", "done", "finished its turn", "dropped"]);
    expect(rows.map((r) => r.querySelector(".navSt")!.getAttribute("class"))).toEqual(["navSt working", "navSt done", "navSt your-turn", "navSt dropped"]);
    expect(rows[3].getAttribute("aria-label")).toBe("Old probe · dropped · its parent finished before it did · opens its chat");
  });
});
