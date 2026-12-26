// @vitest-environment happy-dom
// An ask's tree throwing (docs/product.md principle 12, "Two layers";
// docs/notes/desk-asks.md phase c): computing it (asktree.ts) or drawing
// it (a row's clock, box.ts) throws, and the ask's row has today's tree
// from /plans in its place, the throw held where it was.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const fail = vi.hoisted(() => ({ tree: false, box: false }));
const boom = () => {
  throw new Error("the ask layer throws (a test)");
};
vi.mock("./asktree", async (orig) => {
  const m = await orig<typeof import("./asktree")>();
  return { ...m, askTree: (...a: Parameters<typeof m.askTree>) => (fail.tree ? boom() : m.askTree(...a)) };
});
vi.mock("./box", async (orig) => {
  const m = await orig<typeof import("./box")>();
  return { ...m, boxOf: (...a: Parameters<typeof m.boxOf>) => (fail.box ? boom() : m.boxOf(...a)) };
});

const { newSession } = await import("../session");
const store = await import("../store");
const wm = await import("../wm");
const { applyTo, resetModels } = await import("../model/store");
const { chatRec, planRec } = await import("../model/testrecs");
const { resetPlansForTest, setPlansForTest } = await import("../plans/plans");
const { setLoggedForTest } = await import("../recent");
const { setPinnedForTest } = await import("../pinned");
const { resetFolds } = await import("./fold");
const { setFavoritesForTest } = await import("./favorites");
const { setGrouping } = await import("./grouping");
const { SideNav } = await import("./SideNav");
const { resetTreesForTest } = await import("./TreeRows");
const { rec } = await import("../debug/recorder");
const { resetAskSafeForTest } = await import("../asklayer");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-21T12:00:00Z"));

const H = "hz";
const owner = newSession("s1", "dun", "/w/api", H);
owner.title = "Fix the login bug in api";
const held = () => [...new Set(rec.errors.items().map((e) => /^ask layer: (.+?): the ask layer throws/.exec(e.message)?.[1]).filter(Boolean))];

let el: HTMLDivElement;
let root: Root;
const flush = () => act(async () => {});
beforeEach(() => {
  localStorage.clear();
  rec.clear();
  resetAskSafeForTest();
  resetFolds();
  resetTreesForTest();
  resetModels();
  resetPlansForTest();
  setFavoritesForTest([]);
  setPinnedForTest([]);
  setLoggedForTest(H, []);
  store.setConnForTest(H, "dun", { state: "open", request: async () => ({}) } as any);
  store.set({
    host: H,
    hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [owner.key]: owner },
    wins: {},
    mru: [],
    layout: wm.empty,
    phone: false,
    popout: null,
    sidenav: true,
    switcher: false,
  });
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  setGrouping(false);
  store.setConnForTest(H, "dun", null);
  fail.tree = fail.box = false;
});

/** The ask s1 with one running step on a clock; today's tree from /plans has another step. */
async function draw() {
  applyTo(H, {
    epoch: "e1",
    seq: 1,
    snapshot: true,
    records: [
      chatRec("s1", "/w/api", { title: "Fix the login bug in api", plan: "plan:s1", ask: { state: "working", tree: ["s1"] } }),
      planRec("s1", "/w/api", [{ id: "1", title: "Fix the password check", status: "doing", started: "2026-12-21T11:48:00Z", box_at: "2026-12-21T12:08:00Z" }]),
    ],
  });
  setGrouping(true);
  act(() => root.render(<SideNav variant="rail" />));
  await flush();
  act(() =>
    setPlansForTest(H, {
      plans: [{ session: "s1", agent: "dun", sessionId: "s1", cwd: "/w/api", goal: "Fix the login", closed: 0, total: 1, asks: 0, spawnedBy: "you", steps: [], tracked: [{ step: "9", title: "Today's tracked step", status: "todo", move: "agent" }] }],
      asks: [],
    }),
  );
}

const btn = () => el.querySelector<HTMLButtonElement>(".navSessItem .navTreeBtn");
const shown = () => [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")].map((b) => b.querySelector(".navT")!.textContent);

describe("an ask's tree throwing", () => {
  it("unbroken: the ask's tree, shown", async () => {
    await draw();
    expect(shown()).toEqual(["Fix the password"]);
    expect(held()).toEqual([]);
  });

  it("computing it: today's tree in its place, shut as today's starts", async () => {
    fail.tree = true;
    await draw();
    expect(btn()!.getAttribute("aria-expanded")).toBe("false");
    act(() => btn()!.click());
    expect(shown()).toEqual(["Today's tracked step"]);
    expect(held()).toEqual(["side bar: an ask's tree"]);
  });

  it("drawing it: today's tree in its place", async () => {
    fail.box = true;
    await draw();
    expect(shown()).not.toContain("Fix the password");
    act(() => btn()!.click());
    expect(shown()).toEqual(["Today's tracked step"]);
    expect(held()).toContain("side bar: an ask's tree");
    expect(el.querySelector(".navSessItem")).not.toBeNull(); // the row itself is whole
  });
});
