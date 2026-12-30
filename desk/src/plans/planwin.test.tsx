// @vitest-environment happy-dom
// The Plans window given a plan GET /plans does not list open (Carl
// 2026-12-28: a plan item "often" opened "This plan is done, or its host
// has not said yet"; docs/dun-acp.md "Plans and asks in the desk"). The
// side bar's ask trees come from the host's model, which carries finished
// plans and is read before /plans; PlansWin read only /plans' open list.
// Now: the open list, then /plans' finished, then the model; else the
// host's word, plainly.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec, planRec } from "../model/testrecs";
import { PlansWin } from "./PlansWin";
import { refreshPlans, resetPlansForTest } from "./plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let listed: object | null = null; // GET /plans: null answers 404
globalThis.fetch = (async (url: string) => {
  if (String(url).endsWith("/plans")) return listed ? new Response(JSON.stringify(listed), { status: 200 }) : new Response("", { status: 404 });
  return new Response("", { status: 404 });
}) as any;

const H = "hz";
const row = {
  session: "d1",
  agent: "dun",
  sessionId: "d1",
  cwd: "/w/site",
  goal: "Launch the beta site",
  closed: 2,
  total: 2,
  asks: 0,
  steps: [
    { id: "1", title: "Copy", status: "done" },
    { id: "2", title: "Ship", status: "dropped" },
  ],
};

let el: HTMLDivElement;
let root: Root;
const hosts = (reachable: boolean) => store.set({ host: H, hosts: [{ name: H, self: true, reachable, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
const show = (session: string) => act(() => root.render(<PlansWin view={{ host: H, session }} />));
const text = () => el.querySelector(".plansWin")!.textContent;
const steps = () => [...el.querySelectorAll(".plStep .plTitle")].map((e) => e.textContent);

beforeEach(() => {
  listed = { plans: [], asks: [] };
  resetModels();
  resetPlansForTest();
  hosts(true);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("the plan window, a plan /plans does not list open", () => {
  it("a finished plan (served apart in /plans' finished) says it is done, with its goal and steps", async () => {
    listed = { plans: [], asks: [], finished: [row] };
    await act(() => refreshPlans(H, true));
    show("d1");
    expect(el.querySelector(".plHead")!.textContent).toBe("This plan is done: Launch the beta site");
    expect(steps()).toEqual(["Copy", "Ship"]);
  });

  it("a not-started session's plan, in the model before /plans lists it, opens with its steps; its worked step opens the session", async () => {
    await act(() => refreshPlans(H, true));
    applyTo(H, {
      epoch: "e1",
      seq: 1,
      snapshot: true,
      records: [
        chatRec("d2", "/w/api", { title: "Fix login", plan: "plan:d2", light: { run: "asleep" } }),
        planRec("d2", "/w/api", [
          { id: "1", title: "Find the bug", status: "doing" },
          { id: "2", title: "Fix it", status: "todo" },
        ], { goal: "Fix the login" }),
      ],
    });
    show("d2");
    expect(el.querySelector(".plHead")!.textContent).toBe("Fix the login");
    expect(steps()).toEqual(["Find the bug", "Fix it"]);
    expect(el.querySelector<HTMLElement>('.plStep[data-step="1"]')!.title).toMatch(/open its session/);
  });

  it("a finished plan only the model has says done", async () => {
    await act(() => refreshPlans(H, true));
    applyTo(H, { epoch: "e1", seq: 1, snapshot: true, records: [chatRec("d3", "/w/x", { plan: "plan:d3" }), planRec("d3", "/w/x", [{ id: "1", title: "All", status: "done" }], { goal: "Tidy" }, true)] });
    show("d3");
    expect(el.querySelector(".plHead")!.textContent).toBe("This plan is done: Tidy");
  });

  it("read, and listed nowhere: the host no longer lists it", async () => {
    await act(() => refreshPlans(H, true));
    show("d9");
    expect(text()).toBe("hz no longer lists this plan.");
  });

  it("an unreachable host has not answered", () => {
    hosts(false);
    show("d1");
    expect(text()).toBe("hz has not answered.");
  });

  it("never the old line that guessed between the two", async () => {
    show("d1");
    expect(text()).not.toMatch(/or its host has not said yet/);
  });
});

// Carl 2026-12-30: "! 197 Proposal: Push branch … waiting on you" did nothing on click.
describe("a step marked you", () => {
  const blocked = { ...row, closed: 0, total: 1, steps: [{ id: "197", title: "Push branch", status: "blocked", blockedBy: "you", ask: "approve" }] };
  const prop = (more: object) => ({ id: "pa9", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/site", step: "197", kind: "approve", question: "Push?", spawnedBy: "", ...more });
  it("whose ask waits on a session says whom, not you", async () => {
    listed = { plans: [blocked], asks: [prop({ to: "d7", toName: "site:0912" })] };
    await act(async () => void (await refreshPlans(H, true)));
    show("d1");
    expect(el.querySelector(".plStep .plState")!.textContent).toBe("waiting on site:0912");
    expect(el.querySelector(".plStep.go")).not.toBeNull();
  });
  it("with no ask listed opens its place, which says why", async () => {
    listed = { plans: [blocked], asks: [] };
    await act(async () => void (await refreshPlans(H, true)));
    act(() => root.render(<PlansWin view={{ host: H, session: "d1", step: "197" }} />));
    expect(el.querySelector(".plStep.go")).not.toBeNull(); // never dead
    expect(el.querySelector(".plSteps .plSaid")!.textContent).toBe("Its ask is not listed: no ask names this step");
  });
});
