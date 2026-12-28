// @vitest-environment happy-dom
// The side bar's Pinned, Active and Recent, drawn (tiers.ts, SideNav.tsx;
// docs/product.md principle 12, "Pinned, active, recent"): Active's count
// is a setting; a row cleared while the bar is in use stays where it is
// until the bar is at rest (REST_MS after the pointer leaves); a row the
// person opens comes back to Active at once, as the newest; one answered
// from the queue (by its ask's id) too. Active sorts by last seen (the
// default) or last activity, the person's pick, sorted again only at rest.
// Fake timers: nothing here waits.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { SideNav } from "./SideNav";
import { RecentWin } from "./RecentWin";
import { SideBarSettings } from "./SideBarSettings";
import { ACTIVE_KEY, activeCount, activeSort, REST_MS, setActiveCount, setActiveSort, SORT_KEY, tiers } from "./tiers";
import { markSeen, resetSeen } from "./seen";
import { setLoggedForTest, type Logged } from "../recent";
import { answerAsk, resetPlansForTest, setPlansForTest } from "../plans/plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const H = "box";
const sess = (id: string, more: Partial<Session> = {}): Session => ({ ...newSession(id, "fake", "/w/" + id, H), title: id, ...more });
const done = { plan: [{ content: "it", status: "completed", priority: "medium" }] } as Partial<Session>;

function desk(over: Record<string, Partial<Session>> = {}) {
  const ss = ["a", "b", "c"].map((id) => sess(id, over[id]));
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "fake", running: true }] } as any], conns: {}, sessions: Object.fromEntries(ss.map((s) => [s.key, s])), wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
}

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.useFakeTimers();
  tiers.reset();
  resetSeen();
  setActiveSort("seen");
  setLoggedForTest(H, []);
  resetFolds();
  setFavoritesForTest([]);
  setActiveCount(2);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  setActiveCount(10);
  setActiveSort("seen");
  resetPlansForTest();
  vi.useRealTimers();
});

// The bar and Working's Recent window beside it (RecentWin.tsx): "recent" is that window's rows.
const Bar = () => (
  <>
    <SideNav variant="rail" />
    <RecentWin section="working" />
  </>
);
const sel = (id: string) => (id === "recent" ? '[data-sec="recent-working"]' : `[data-sec="${id}"]`);
const names = (id: string) => [...el.querySelectorAll(`${sel(id)} .navLabel`)].map((e) => e.textContent);
const body = () => el.querySelector<HTMLElement>(".navBody")!;
const pointer = (type: "pointerover" | "pointerout") => act(() => void body().dispatchEvent(new PointerEvent(type, { bubbles: true })));

describe("Pinned, active, recent, drawn", () => {
  it("Active holds the latest, Active's count of them; Recent the rest", () => {
    desk();
    act(() => root.render(<Bar />));
    expect(names("working")).toEqual(["a", "b"]);
    expect(names("recent")).toEqual(["c"]);
  });

  it("a row cleared while the bar is in use keeps its place, marked; it goes to Recent once the bar rests", () => {
    desk();
    act(() => root.render(<Bar />));
    pointer("pointerover"); // the pointer is on the bar
    act(() => desk({ b: done }));
    expect(names("working")).toEqual(["a", "b"]); // under the finger: not moved
    expect(el.querySelector('[data-sec="working"] .navSessItem[data-skey="box/fake/b"] .navSt')?.getAttribute("class")).toBe("navSt done");
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS - 1));
    expect(names("working")).toEqual(["a", "b"]);
    act(() => vi.advanceTimersByTime(1));
    expect(names("working")).toEqual(["a", "c"]); // c back from Recent, at Active's end
    expect(names("recent")).toEqual(["b"]);
  });

  it("the pointer back before the bar rests holds it again", () => {
    desk();
    act(() => root.render(<Bar />));
    pointer("pointerover");
    act(() => desk({ b: done }));
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS / 2));
    pointer("pointerover");
    act(() => vi.advanceTimersByTime(REST_MS * 2));
    expect(names("working")).toEqual(["a", "b"]);
  });

  it("a cleared row drawn from rest is in Recent at once", () => {
    desk({ b: done });
    act(() => root.render(<Bar />));
    expect(names("working")).toEqual(["a", "c"]);
    expect(names("recent")).toEqual(["b"]);
  });

  it("a row opened from Recent comes back to Active as the newest, at once; the oldest of the count goes to Recent at rest", () => {
    desk();
    act(() => root.render(<Bar />));
    pointer("pointerover");
    act(() => el.querySelector<HTMLButtonElement>('[data-sec="recent-working"] .navSess')!.click());
    expect(names("working")).toEqual(["c", "a", "b"]); // in use: c at the top, none pushed out under the finger
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS));
    expect(names("working")).toEqual(["c", "a"]);
    expect(names("recent")).toEqual(["b"]);
  });
});

describe("Active's count, a setting", () => {
  it("is 10 by default, kept in this browser, and set in the side bar's settings", () => {
    setActiveCount(10);
    expect(localStorage.getItem(ACTIVE_KEY)).toBeNull();
    expect(activeCount()).toBe(10);
    act(() => root.render(<SideBarSettings />));
    const box = el.querySelector<HTMLInputElement>('input[type="number"]')!;
    expect(box.value).toBe("10");
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(box, "3");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(activeCount()).toBe(3);
    expect(localStorage.getItem(ACTIVE_KEY)).toBe("3");
    localStorage.setItem(ACTIVE_KEY, "lots");
    expect(activeCount()).toBe(10); // what is not a count is the default
  });
});

describe("Active's sort", () => {
  const sortBtn = () => el.querySelector<HTMLButtonElement>('[data-sec="working"] .navSort')!;
  const log = (id: string, at: number): Logged => ({ host: H, agent: "fake", sessionId: id, cwd: "/w/" + id, updated: new Date(at).toISOString(), size: 1, live: true });

  it("is last seen by default, a quiet word in Working's heading; a click picks last activity, kept in this browser, and again last seen", () => {
    desk();
    act(() => root.render(<Bar />));
    expect(sortBtn().textContent).toBe("last seen");
    act(() => sortBtn().click());
    expect(sortBtn().textContent).toBe("last activity");
    expect(localStorage.getItem(SORT_KEY)).toBe("activity");
    expect(activeSort()).toBe("activity");
    act(() => sortBtn().click());
    expect(localStorage.getItem(SORT_KEY)).toBeNull(); // the default is not kept
  });

  it("by last seen: a row the person looked at goes to Active's top once the bar rests, never under the pointer", () => {
    setActiveCount(3);
    desk();
    act(() => root.render(<Bar />));
    expect(names("working")).toEqual(["a", "b", "c"]);
    pointer("pointerover");
    act(() => vi.advanceTimersByTime(1000));
    act(() => markSeen("box/fake/c"));
    expect(names("working")).toEqual(["a", "b", "c"]);
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS));
    expect(names("working")).toEqual(["c", "a", "b"]);
  });

  it("by last activity: a row that works moves to the top, never under the pointer", () => {
    setActiveCount(3);
    setActiveSort("activity");
    const t0 = Date.now();
    setLoggedForTest(H, [log("a", t0 - 1000), log("b", t0 - 2000), log("c", t0 - 3000)]);
    desk();
    act(() => root.render(<Bar />));
    expect(names("working")).toEqual(["a", "b", "c"]);
    pointer("pointerover");
    setLoggedForTest(H, [log("a", t0 - 1000), log("b", t0 - 2000), log("c", t0)]); // c did something
    act(() => desk());
    expect(names("working")).toEqual(["a", "b", "c"]); // under the pointer: held
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS - 1));
    expect(names("working")).toEqual(["a", "b", "c"]);
    act(() => vi.advanceTimersByTime(1));
    expect(names("working")).toEqual(["c", "a", "b"]);
  });
});

describe("Recent, with the rows grouped by responsibility", () => {
  it("a row cleared while the bar is in use stays in Working, marked; at rest it is in Working's Recent, its folder on its row", () => {
    setActiveCount(3);
    desk();
    act(() => root.render(<Bar />));
    expect(names("recent")).toEqual([]);
    pointer("pointerover");
    act(() => desk({ b: done }));
    expect(el.querySelector('[data-sec="working"] [data-skey="box/fake/b"] .navSt')?.getAttribute("class")).toBe("navSt done");
    expect(names("recent")).toEqual([]);
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS));
    expect(names("working")).not.toContain("b");
    expect(names("recent")).toEqual(["b"]);
    expect(el.querySelector('[data-sec="recent-working"] .navCtx')?.textContent).toBe("b");
    expect(el.querySelector('[data-sec="recent-working"] .navState')?.textContent).toMatch(/^done/);
    expect(el.querySelector(".navPaneFolder, .navGroup")).toBeNull();
  });
});

describe("an answer from Waiting on you or a proposal's card", () => {
  it("counts as use of the ask's session: back to Active as the newest, by the ask's id alone too", async () => {
    desk();
    act(() => root.render(<Bar />));
    expect(names("recent")).toEqual(["c"]);
    await answerAsk(H, { id: "q1", choice: "A" }, { agent: "fake", sessionId: "c", cwd: "/w/c" }).catch(() => {}); // the host has no such ask: still used
    act(() => desk());
    expect(names("working")).toEqual(["c", "a"]);
    setPlansForTest(H, { asks: [{ id: "q2", session: "d1", agent: "fake", sessionId: "b", cwd: "/w/b", step: "1", kind: "choose", question: "Which?", options: [{ label: "A" }] }] });
    await answerAsk(H, { id: "q2", choice: "A" }).catch(() => {}); // the answer carries only the ask's id: its session is the ask's
    act(() => desk());
    expect(names("working")).toEqual(["b", "c"]);
  });
});
