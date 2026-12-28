// @vitest-environment happy-dom
// The side bar's sections at scale (SideNav.tsx, model.ts, favorites.ts;
// docs/dun-acp.md "The side bar (as built)"; Carl 2026-12-12: "100
// sessions, 6 active, 3 favorite, 10 total recent"): Needs you, Pinned,
// Working, Waiting on others, each but Pinned with its Recent (N), which
// opens that section's Recent window; pinned sessions (favorites)
// kept on the gateway (GET and PUT /favorites).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { addFavorite, favorites, loadFavorites, moveFavorite, removeFavorite, setFavoritesForTest, type Favorite } from "./favorites";
import { SideNav } from "./SideNav";
import { RecentWin } from "./RecentWin";
import { resetFolds } from "./fold";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// A gateway: its favorites file and one host's 100 logs.
let kept: Favorite[] = [];
let puts = 0;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date(2026, 11, 12, 15, 0)); // 15:00 local
const now = Date.now();
const logs = Array.from({ length: 100 }, (_, i) => ({ agent: "fake", sessionId: "l" + i, cwd: "/w/p" + i, updated: new Date(now - (i + 1) * 3600_000).toISOString(), size: 10, live: false }));
globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
  const u = new URL(String(input), "http://desk");
  if (u.pathname === "/favorites") {
    if (init?.method === "PUT") {
      puts++;
      kept = JSON.parse(String(init.body)).favorites;
    }
    return new Response(JSON.stringify({ favorites: kept }), { headers: { "Content-Type": "application/json" } });
  }
  if (u.pathname === "/h/box/sessions") return new Response(JSON.stringify({ sessions: logs }), { headers: { "Content-Type": "application/json" } });
  return new Response("", { status: 404 });
}) as typeof fetch;

const flush = () => act(async () => {});
let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  kept = [];
  puts = 0;
  setFavoritesForTest([]);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("favorites on the gateway", () => {
  it("are put there, read back by another device, and in the person's order", async () => {
    await addFavorite({ host: "box", agent: "fake", sessionId: "a", cwd: "/w/a" });
    await addFavorite({ host: "box", agent: "fake", sessionId: "b", cwd: "/w/b", title: "B" });
    expect(kept.map((f) => f.sessionId)).toEqual(["a", "b"]);
    expect(kept[1]).toEqual({ host: "box", agent: "fake", sessionId: "b", cwd: "/w/b", title: "B" });
    setFavoritesForTest([]); // another device, just opened
    expect((await loadFavorites()).map((f) => f.sessionId)).toEqual(["a", "b"]);
    await moveFavorite("box/fake/b", -1);
    expect(kept.map((f) => f.sessionId)).toEqual(["b", "a"]);
    await removeFavorite("box/fake/a");
    expect(kept.map((f) => f.sessionId)).toEqual(["b"]);
  });

  it("a change applies to the gateway's list as it is now, not this device's older copy", async () => {
    await addFavorite({ host: "box", agent: "fake", sessionId: "a" });
    kept = [...kept, { host: "box", agent: "fake", sessionId: "phone" }]; // added on the phone meanwhile
    await addFavorite({ host: "box", agent: "fake", sessionId: "c" });
    expect(kept.map((f) => f.sessionId)).toEqual(["a", "phone", "c"]);
    expect(favorites().map((f) => f.sessionId)).toEqual(["a", "phone", "c"]);
  });
});

describe("the side bar at scale", () => {
  function desk() {
    const sessions: Record<string, ReturnType<typeof newSession>> = {};
    const add = (id: string, more: object = {}) => {
      const s = { ...newSession(id, "fake", "/w/" + id, "box"), ...more };
      sessions[s.key] = s;
    };
    add("ask", { ask: { method: "x", params: {}, answer: () => {} } });
    add("busy", { working: true });
    add("open");
    for (let i = 0; i < 30; i++) add("l" + i); // the desk holds 30 of the host's 100, closed and idle
    const w: store.Win = { id: "w1", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "open", cwd: "/w/open" };
    store.set({ host: "box", hosts: [{ name: "box", self: true, reachable: true, agents: [{ name: "fake", running: true }] }], conns: {}, sessions, wins: { w1: w }, layout: wm.open(wm.empty, "w1"), phone: false, popout: null, sidenav: true, switcher: false });
  }
  const headings = () => [...host.querySelectorAll(".navSecBtn > span[id]")].map((e) => e.textContent);
  const names = (id: string) => [...(host.querySelector(`[data-sec="${id}"]`)?.querySelectorAll(".navLabel") ?? [])].map((e) => e.textContent);
  const count = (id: string) => host.querySelector(`[data-sec="${id}"] .navSecCount`)?.textContent;

  it("lists Needs you, Pinned, Working (Active: the latest 10), each with its Recent (N); Working's Recent (90) opens its window, every row, newest first", async () => {
    resetFolds();
    desk();
    kept = [
      { host: "box", agent: "fake", sessionId: "l5", cwd: "/w/l5" },
      { host: "box", agent: "fake", sessionId: "l90", cwd: "/w/p90" }, // only its host's log: not running
      { host: "box", agent: "fake", sessionId: "lost", cwd: "/w/lost" }, // no host lists it now
    ];
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    await flush();
    expect(headings()).toEqual(["Needs you", "Pinned", "Working", "Waiting on others", "Hosts"]); // Needs you, Working and Waiting on others always show, for their Recent (N); Your asks and Tasks went (phase h)
    expect(host.querySelector('[data-sec="recent"], input.navSearch')).toBeNull(); // no Recent pane, no search
    expect(names("needs")).toEqual(["ask"]);
    expect(names("pinned")).toEqual(["l5", "p90", "lost"]);
    // Sorted by last seen: open (the focused window) first; busy has no log yet, just started; then the latest (l5 is pinned): 10 of them.
    expect(names("working")).toEqual(["open", "busy", "l0", "l1", "l2", "l3", "l4", "l6", "l7", "l8"]);
    expect(count("working")).toBe("10");
    const pinned = [...host.querySelectorAll<HTMLElement>('[data-sec="pinned"] .navSess')].map((b) => b.classList.contains("gone"));
    expect(pinned).toEqual([false, true, true]); // held (closed, idle) / its log only / nothing: dimmed, still listed
    // Each section a container (no indent, no header per folder); each row's folder on its second line.
    expect([...host.querySelectorAll(".navTop .navBox")].map((e) => e.getAttribute("data-sec"))).toEqual(["needs", "pinned", "working", "waiting"]);
    expect(host.querySelector('[data-sec="working"] .navSessItem .navCtx')?.textContent).toBe("open");
    // Recent (N): the whole list, no cap; 0 shown too. l9 … l99, less l90 (pinned): 1 + 3 + 10 + 90 = 104 known.
    const line = (id: string) => host.querySelector<HTMLButtonElement>(`[data-sec="${id}"] .navRecentLine`);
    expect([line("needs")?.textContent, line("pinned"), line("working")?.textContent, line("waiting")?.textContent]).toEqual(["Recent (0)", null, "Recent (90)", "Recent (0)"]);
    expect(host.querySelector(".navMore")?.textContent).not.toMatch(/^All sessions/); // the pane's All sessions · N went with it: Ctrl+K lists every session
    act(() => line("working")!.click());
    const w = Object.values(store.get().wins).find((x) => x.kind === "recent");
    expect(w).toEqual({ id: "recent:working", kind: "recent", section: "working" });
    act(() => root.render(<><SideNav variant="rail" /><RecentWin section="working" /></>));
    expect(names("recent-working")).toHaveLength(90);
    expect(names("recent-working").slice(0, 3)).toEqual(["l9", "l10", "l11"]);
  });
});
