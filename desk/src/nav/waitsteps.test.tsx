// @vitest-environment happy-dom
// A tracked step that waits on the person with no ask is in Needs you
// (waitsteps.ts, SideNav.tsx; docs/notes/desk-asks.md "Phase h, as built";
// Carl 2026-12-27): its session's row when the bar has one, with the
// step's words and Open; else a row of its own; it leaves Needs you at
// once when it is answered or unblocked. The source is dund's /plans, so it
// holds with no model (no AskView) on the host: every case here has none.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { resetModels } from "../model/store";
import { setPinnedForTest } from "../pinned";
import { resetPlansForTest, setPlansForTest, toPlan, type Plan } from "../plans/plans";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { splitHold } from "./grouped";
import { tiers } from "./tiers";
import { SideNav } from "./SideNav";
import { stepsOnYou } from "./waitsteps";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-27T12:00:00Z"));

const H = "hz";
const sess = (id: string, cwd: string, title: string): Session => ({ ...newSession(id, "dun", cwd, H), title });

function desk(ss: Session[]) {
  store.set({
    host: H,
    hosts: [{ name: H, self: true, reachable: true, home: "/home/me", agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: Object.fromEntries(ss.map((s) => [s.key, s])),
    wins: {},
    mru: [],
    layout: wm.empty,
    phone: false,
    popout: null,
    sidenav: true,
    switcher: false,
  });
}

/** Plan d1, held by session s1 in /w/site: step 3 is the person's move (blocked on them) unless move says otherwise; step 1 is the agent's. */
const plan = (move = "you", more: Record<string, unknown> = {}) => ({
  session: "d1",
  agent: "dun",
  sessionId: "s1",
  cwd: "/w/site",
  goal: "Launch the beta",
  closed: 0,
  total: 3,
  asks: 0,
  steps: [{ id: "1", title: "Write the page", status: "doing" }, { id: "3", title: "Pick the logo", status: "blocked" }],
  tracked: [
    { step: "1", title: "Write the page", status: "doing", move: "agent" },
    { step: "3", title: "Pick the logo", status: "blocked", move },
  ],
  ...more,
});

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetFolds();
  resetModels();
  resetPlansForTest();
  tiers.reset();
  splitHold.reset();
  setFavoritesForTest([]);
  setPinnedForTest([]);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const sec = (id: string) => el.querySelector(`[data-sec="${id}"]`);
const count = () => sec("needs")!.querySelector(".navSecCount")?.textContent ?? "";
const rowsOf = (id: string) =>
  [...(sec(id)?.querySelectorAll<HTMLElement>(".navSessItem") ?? [])].map((li) => ({
    name: li.querySelector(".navLabel")?.textContent,
    state: [li.querySelector(".navState")?.textContent, li.querySelector(".navSnip")?.textContent].filter(Boolean).join(" · "),
    act: li.querySelector(".navRowAct")?.textContent ?? "",
  }));
const ownRows = () => [...(sec("needs")?.querySelectorAll<HTMLElement>(".navQItem") ?? [])].map((li) => [li.querySelector(".navT")?.textContent, li.querySelector(".navM")?.textContent]);

describe("a tracked step that waits on you, with no ask, in Needs you", () => {
  it("is its session's row there, the step's words on its line, Open the plan at the step; not in Working too", () => {
    desk([sess("s1", "/w/site", "Ship the site"), sess("s2", "/w/api", "Add rate limits")]);
    setPlansForTest(H, { plans: [plan()] });
    act(() => root.render(<SideNav variant="rail" />));
    expect(rowsOf("needs")).toEqual([{ name: "Ship the site", state: "step 3 waits on you · Pick the logo", act: "Open" }]);
    expect(count()).toBe("1");
    expect(ownRows()).toEqual([]);
    expect(rowsOf("working").map((r) => r.name)).toEqual(["Add rate limits"]);
    act(() => sec("needs")!.querySelector<HTMLButtonElement>(".navRowAct button")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: H, session: "d1", step: "3" } });
  });

  it("is a row of its own when no row holds its session; a click opens its plan at the step", () => {
    desk([sess("s2", "/w/api", "Add rate limits")]);
    setPlansForTest(H, { plans: [plan()] });
    act(() => root.render(<SideNav variant="rail" />));
    expect(ownRows()).toEqual([["site: Pick the logo", "step 3 waits on you"]]);
    expect(rowsOf("needs")).toEqual([]);
    expect(count()).toBe("1");
    act(() => sec("needs")!.querySelector<HTMLButtonElement>(".navQ")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: H, session: "d1", step: "3" } });
  });

  it("leaves Needs you at once when it is unblocked or answered: the row back in Working, the own row gone, no dimmed tail", () => {
    desk([sess("s1", "/w/site", "Ship the site")]);
    setPlansForTest(H, { plans: [plan()] });
    act(() => root.render(<SideNav variant="rail" />));
    expect(count()).toBe("1");
    act(() => setPlansForTest(H, { plans: [plan("agent")] })); // unblocked: the agent's move again
    expect(rowsOf("needs")).toEqual([]);
    expect(count()).toBe("");
    expect(rowsOf("working").map((r) => r.name)).toEqual(["Ship the site"]);

    act(() => store.set({ sessions: {} })); // no row holds it now
    act(() => setPlansForTest(H, { plans: [plan()] }));
    expect(ownRows()).toEqual([["site: Pick the logo", "step 3 waits on you"]]);
    act(() => setPlansForTest(H, { plans: [plan("", { tracked: [{ step: "3", title: "Pick the logo", status: "done" }] })] })); // answered: done
    expect(ownRows()).toEqual([]);
    expect(el.querySelector('[data-sec="needs"] .dim')).toBeNull();
  });

  it("is not there twice when an ask is open on it: the ask's row is", () => {
    desk([]);
    setPlansForTest(H, { plans: [plan()], asks: [{ id: "a1", session: "d1", agent: "dun", sessionId: "s1", cwd: "/w/site", step: "3", kind: "text", question: "Which logo?", at: "2026-12-27T10:00:00Z" }] });
    act(() => root.render(<SideNav variant="rail" />));
    expect(ownRows()).toEqual([["site asks: Which logo?", undefined]]);
    expect(count()).toBe("1");
  });
});

describe("stepsOnYou", () => {
  const p = (r: Record<string, unknown>) => toPlan(H, { ...plan(), ...r }) as Plan;
  it("takes open tracked steps whose move is the person's, in the plans' order; none of a finished plan, a closed step or one with an ask", () => {
    expect(stepsOnYou([p({})]).map((w) => [w.key, w.skey, w.title, w.folder])).toEqual([[H + "\nd1#3", "hz/dun/s1", "Pick the logo", "site"]]);
    expect(stepsOnYou([p({ finished: true })])).toEqual([]);
    expect(stepsOnYou([p({ tracked: [{ step: "3", title: "Pick the logo", status: "dropped", move: "you" }] })])).toEqual([]);
    expect(stepsOnYou([p({ steps: [{ id: "3", title: "Pick the logo", status: "blocked", ask: "choose" }] })])).toEqual([]);
    const delegated = { host: H, id: "q", session: "o1", step: "1", owner: { plan: "d1", parentStep: "3" } } as any;
    expect(stepsOnYou([p({})], [delegated])).toEqual([]);
    expect(stepsOnYou([p({})], [], [{ host: H, plan: "d1", step: "3" } as any])).toEqual([]);
  });
});
