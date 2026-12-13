// @vitest-environment happy-dom
// The side bar's groups at scale (SideNav.tsx, model.ts, favorites.ts;
// docs/dun-acp.md "The side navigation"; Carl 2026-12-12: "100 sessions,
// 6 active, 3 favorite, 10 total recent"): Favorites, Needs you, Working,
// Recent, and
// All sessions (N)…; favorites kept on the gateway (GET and PUT /favorites).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { addFavorite, favorites, loadFavorites, moveFavorite, removeFavorite, setFavoritesForTest, type Favorite } from "./favorites";
import { SideNav } from "./SideNav";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// A gateway: its favorites file and one host's 100 logs.
let kept: Favorite[] = [];
let puts = 0;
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
  const headings = () => [...host.querySelectorAll(".navSec h2 > span[id]")].map((e) => e.textContent);
  const names = (id: string) => [...(host.querySelector(`[aria-labelledby="${id}"]`)?.querySelectorAll(".navLabel") ?? [])].map((e) => e.textContent);

  it("lists Favorites, Needs you, Working and Recent, then All sessions (N)…, which opens the switcher on sessions", async () => {
    desk();
    kept = [
      { host: "box", agent: "fake", sessionId: "l5", cwd: "/w/l5" },
      { host: "box", agent: "fake", sessionId: "l90", cwd: "/w/p90" }, // only its host's log: not running
      { host: "box", agent: "fake", sessionId: "lost", cwd: "/w/lost" }, // no host lists it now
    ];
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    await flush();
    expect(headings()).toEqual(["Favorites", "Needs you", "Working", "Recent", "Hosts"]);
    expect(names("navFavorites")).toEqual(["l5", "p90", "lost"]);
    expect(names("navNeeds")).toEqual(["ask"]);
    expect(names("navWorking")).toEqual(["busy"]);
    expect(names("navRecent")).toHaveLength(10);
    expect(names("navRecent").slice(0, 2)).toEqual(["open", "l0"]); // the most recently active first ("open": no log yet, just started)
    const gone = [...host.querySelectorAll<HTMLElement>('[aria-labelledby="navFavorites"] .navSess')].map((b) => b.classList.contains("gone"));
    expect(gone).toEqual([false, true, true]); // held (closed, idle) / its log only / nothing: dimmed, still listed
    // Known: the desk's 33 and the host's 100 (30 shared), and "lost": 104; listed 15.
    const all = [...host.querySelectorAll<HTMLButtonElement>(".navMore")].find((b) => b.textContent?.startsWith("All sessions"))!;
    expect(all.textContent).toBe("All sessions (89)…");
    act(() => all.click());
    expect(store.get().switcher).toBe(true);
    expect(store.get().switcherOnly).toBe("sessions");
  });
});
