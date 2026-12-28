// @vitest-environment happy-dom
// Recent per section (docs/product.md principle 12, "Pinned, active,
// recent"; Carl 2026-12-27: "recent isn't global"): Needs you, Working and
// Waiting on others each end with "Recent (N)", N the whole list, shown at
// 0; Pinned has none. A cleared row is in the Recent of the section it
// left (tiers.ts Tiers.leftOf). The line opens that section's Recent
// window (RecentWin.tsx, store.openRecent): its rows searchable, each
// opened, pinned, or pulled back into Active. Every row of the old global
// Recent is in exactly one section's. Fake timers: nothing here waits.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { resetFolds } from "./fold";
import { favorites, setFavoritesForTest, type Favorite } from "./favorites";
import { SideNav } from "./SideNav";
import { RecentWin } from "./RecentWin";
import { REST_MS, setActiveCount, setActiveSort, tiers, Tiers } from "./tiers";
import { resetSeen } from "./seen";
import { groupedNav, splitHold, SplitHold, RECENT_SECTIONS } from "./grouped";
import { navModel, tiered } from "./model";
import { setLoggedForTest } from "../recent";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { winTitle } from "../hosts";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// A gateway that keeps the favorites; everything else is not there.
let kept: Favorite[] = [];
globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
  if (new URL(String(input), "http://desk").pathname === "/favorites") {
    if (init?.method === "PUT") kept = JSON.parse(String(init.body)).favorites;
    return new Response(JSON.stringify({ favorites: kept }), { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

const H = "box";
const sess = (id: string, more: Partial<Session> = {}): Session => ({ ...newSession(id, "fake", "/w/" + id, H), title: id, ...more });
const asks = { ask: { method: "x", params: {}, answer: () => {} } } as unknown as Partial<Session>;
const closed = { archived: { reason: "done", at: "2026-12-27T10:00:00Z" } } as unknown as Partial<Session>;
const key = (id: string) => `${H}/fake/${id}`;

function desk(over: Record<string, Partial<Session>> = {}, ids = ["a", "b", "c", "d"]) {
  const ss = ids.map((id) => sess(id, over[id]));
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "fake", running: true }] } as any], conns: {}, sessions: Object.fromEntries(ss.map((s) => [s.key, s])), wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
}

let el: HTMLDivElement;
let root: Root;
const flush = () => act(async () => {});
beforeEach(() => {
  vi.useFakeTimers();
  tiers.reset();
  splitHold.reset();
  resetSeen();
  resetPlansForTest();
  setActiveSort("seen");
  setLoggedForTest(H, []);
  resetFolds();
  kept = [];
  setFavoritesForTest([]);
  setActiveCount(10);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  setActiveCount(10);
  resetPlansForTest();
  vi.useRealTimers();
});

const Bar = () => (
  <>
    <SideNav variant="rail" />
    <RecentWin section="needs" />
    <RecentWin section="working" />
    <RecentWin section="waiting" />
  </>
);
const names = (sel: string) => [...el.querySelectorAll(`[data-sec="${sel}"] .navLabel`)].map((e) => e.textContent);
const line = (id: string) => el.querySelector<HTMLButtonElement>(`[data-sec="${id}"] .navRecentLine`)?.textContent ?? null;
const lines = () => ({ needs: line("needs"), pinned: line("pinned"), working: line("working"), waiting: line("waiting") });
const recents = () => ({ needs: names("recent-needs"), working: names("recent-working"), waiting: names("recent-waiting") });
const button = (sel: string, id: string, text: string) => [...el.querySelectorAll<HTMLButtonElement>(`[data-sec="${sel}"] [data-skey="${key(id)}"] .navRowAct button`)].find((b) => b.textContent === text)!;

describe("Recent (N) under each section", () => {
  it("shows under Needs you, Working and Waiting on others, none at 0 (nothing to open); Pinned has none; the bar has no Recent pane and no search", () => {
    desk();
    kept = [{ host: H, agent: "fake", sessionId: "d", cwd: "/w/d" }];
    setFavoritesForTest(kept);
    act(() => root.render(<SideNav variant="rail" />));
    expect(names("pinned")).toEqual(["d"]);
    expect(lines()).toEqual({ needs: null, pinned: null, working: null, waiting: null });
    expect(el.querySelector('[data-sec="waiting"]')).toBeNull(); // nothing waits on another and its Recent is empty: no section
    expect(el.querySelector('[data-sec="recent"], input.navSearch')).toBeNull();
  });

  it("counts the whole list, no cap", () => {
    setActiveCount(0);
    const ids = Array.from({ length: 40 }, (_, i) => "r" + i);
    desk({}, ids);
    act(() => root.render(<SideNav variant="rail" />));
    expect(line("working")).toBe("Recent (40)");
  });

  it("opens that section's window as a tab: one per section, named for it", () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    // Both Recents are empty, so the bar has no line for them (none at 0): opened as the line opens them.
    act(() => store.openRecent("needs"));
    act(() => store.openRecent("waiting"));
    act(() => store.openRecent("needs")); // shown again, not a second one
    const wins = Object.values(store.get().wins).filter((w) => w.kind === "recent");
    expect(wins.map((w) => w.id).sort()).toEqual(["recent:needs", "recent:waiting"]);
    expect(wins.map((w) => winTitle(w, H)).sort()).toEqual(["Needs you · Recent", "Waiting on others · Recent"]);
  });
});

describe("which Recent a cleared row lands in: the section it left", () => {
  it("an answered ask cleared from Needs you: Needs you's", () => {
    desk({ a: asks });
    act(() => root.render(<Bar />));
    expect(names("needs")).toEqual(["a"]);
    act(() => desk({ a: closed })); // answered, and closed with it
    expect(recents()).toEqual({ needs: ["a"], working: [], waiting: [] });
    expect(line("needs")).toBe("Recent (1)");
  });

  it("a session done or closed from Working: Working's; one pushed past Active's count too", () => {
    setActiveCount(3);
    desk();
    act(() => root.render(<Bar />));
    expect(names("working")).toEqual(["a", "b", "c"]);
    expect(recents().working).toEqual(["d"]); // past the count
    act(() => desk({ b: closed }));
    expect(names("working")).toEqual(["a", "c", "d"]); // d back by the count
    expect(recents()).toEqual({ needs: [], working: ["b"], waiting: [] });
  });

  it("a waiting row that ended done: Waiting on others'", async () => {
    desk();
    setPlansForTest(H, { plans: [{ session: "d1", agent: "fake", sessionId: "b", cwd: "/w/b", goal: "Ship it", waitingOn: "Fix the login form", closed: 1, total: 3, asks: 0, steps: [] }] });
    act(() => root.render(<Bar />));
    await flush();
    expect(names("waiting")).toEqual(["b"]);
    act(() => desk({ b: closed }));
    expect(recents()).toEqual({ needs: [], working: [], waiting: ["b"] });
    expect(line("waiting")).toBe("Recent (1)");
  });

  it("a pinned row counts in its state's section: closed, that one's Recent", async () => {
    desk();
    setPlansForTest(H, { plans: [{ session: "d1", agent: "fake", sessionId: "c", cwd: "/w/c", goal: "Ship it", waitingOn: "Fix the login form", closed: 1, total: 3, asks: 0, steps: [] }] });
    kept = [{ host: H, agent: "fake", sessionId: "c", cwd: "/w/c" }]; // the gateway's list: the bar reads it again
    setFavoritesForTest(kept);
    act(() => root.render(<Bar />));
    await flush();
    expect(names("pinned")).toEqual(["c"]);
    // Closed while pinned (a closed pinned row is in Recent), its wait gone with it: the section it was in by state, not the state now.
    act(() => {
      setPlansForTest(H, { plans: [] });
      desk({ c: closed });
    });
    expect(names("pinned")).toEqual([]);
    expect(recents()).toEqual({ needs: [], working: [], waiting: ["c"] });
  });

  it("a row first seen cleared (a reload) takes its state then: waiting on another, Waiting on others'; else Working's", async () => {
    desk({ b: closed, c: closed });
    setPlansForTest(H, { plans: [{ session: "d1", agent: "fake", sessionId: "c", cwd: "/w/c", goal: "Ship it", waitingOn: "Fix the login form", closed: 1, total: 3, asks: 0, steps: [] }] });
    act(() => root.render(<Bar />));
    await flush();
    expect(recents()).toEqual({ needs: [], working: ["b"], waiting: ["c"] });
  });
});

describe("the Recent window", () => {
  it("lists its section's Recent newest first, each row with Pin and Pull back at its right; a click opens it", () => {
    setActiveCount(1);
    desk();
    act(() => root.render(<Bar />));
    expect(recents().working).toEqual(["b", "c", "d"]);
    const acts = [...el.querySelectorAll(`[data-sec="recent-working"] [data-skey="${key("b")}"] .navRowAct button`)].map((b) => b.textContent);
    expect(acts).toEqual(["Pin", "Pull back"]); // the primary, Pull back, last
    expect(el.querySelector('[data-sec="recent-needs"]')?.textContent).toContain("Nothing recent here yet.");
    act(() => el.querySelector<HTMLButtonElement>(`[data-sec="recent-working"] [data-skey="${key("c")}"] .navSess`)!.click());
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "c")).toBe(true);
  });

  it("Pin puts the row in Pinned and off the window", async () => {
    setActiveCount(1);
    desk();
    act(() => root.render(<Bar />));
    await act(async () => button("recent-working", "c", "Pin").click());
    await flush();
    expect(favorites().map((f) => f.sessionId)).toEqual(["c"]);
    expect(kept.map((f) => f.sessionId)).toEqual(["c"]);
    expect(names("pinned")).toEqual(["c"]);
    expect(recents().working).toEqual(["b", "d"]);
  });

  it("Pull back puts the row in Active as the newest, in its state's section; the oldest of the count goes to Recent once the bar rests", () => {
    setActiveCount(2);
    desk();
    act(() => root.render(<Bar />));
    expect(names("working")).toEqual(["a", "b"]);
    const win = el.querySelector<HTMLElement>('[data-sec="recent-working"]')!;
    act(() => void win.dispatchEvent(new PointerEvent("pointerover", { bubbles: true }))); // the window in use holds the bar too
    act(() => button("recent-working", "d", "Pull back").click());
    expect(names("working")).toEqual(["d", "a", "b"]); // in use: d at the top, none pushed out under the pointer
    expect(recents().working).toEqual(["c"]);
    act(() => void win.dispatchEvent(new PointerEvent("pointerout", { bubbles: true })));
    act(() => vi.advanceTimersByTime(REST_MS));
    expect(names("working")).toEqual(["d", "a"]);
    expect(recents().working).toEqual(["b", "c"]);
  });

  it("Pull back from Needs you's Recent: into Working (Needs you holds only what waits on the person)", () => {
    desk({ a: asks });
    act(() => root.render(<Bar />));
    act(() => desk({ a: { ...closed } }));
    expect(recents().needs).toEqual(["a"]);
    act(() => button("recent-needs", "a", "Pull back").click());
    expect(names("working")[0]).toBe("a");
    expect(recents().needs).toEqual([]);
  });
});

describe("nothing is lost against the one global Recent", () => {
  it("every row of Recent is in exactly one section's, whatever the states", () => {
    const ids = Array.from({ length: 24 }, (_, i) => "s" + i);
    const over: Record<string, Partial<Session>> = {};
    ids.forEach((id, i) => {
      if (i % 4 === 0) over[id] = closed;
      if (i % 5 === 0) over[id] = asks;
      if (i % 7 === 0) over[id] = { working: true };
    });
    desk(over, ids);
    const m = navModel(store.get(), {}, [], {}, Date.now());
    const waits = new Set(ids.filter((_, i) => i % 3 === 0).map(key));
    const t = new Tiers();
    const g = groupedNav(m, new Set(), waits, { tiers: t, split: new SplitHold(), count: 5 });
    const old = tiered(m, { tiers: new Tiers(), count: 5 }).recent.map((n) => n.key); // the global Recent as it was
    const each = RECENT_SECTIONS.flatMap((s) => g.recentOf[s].map((n) => n.key));
    expect(each.length).toBe(new Set(each).size); // in one section only
    expect([...each].sort()).toEqual([...old].sort());
    expect(g.recent.map((n) => n.key)).toEqual(old);
    expect(old.length).toBeGreaterThan(5);
  });
});
