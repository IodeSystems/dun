// @vitest-environment happy-dom
// The side bar's folding sections and its bottom (fold.ts, split.ts,
// SideNav.tsx; docs/dun-acp.md "The side bar (as built)"): each section's
// open or shut remembered, nothing opening by itself; the line between the
// top and the bottom dragged within its bounds; the bottom's Scheduled and
// Background jobs from the hosts' loops and the sessions' jobs.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type Job } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import type { HostLoop } from "../recent";
import { FOLD_DEFAULTS, FOLD_KEY, foldsNow, isOpen, parseFolds, resetFolds, setOpen, toggle } from "./fold";
import { clampSplit, parseSplit, setSplit, SPLIT_KEY, SPLIT_MIN_BOTTOM, SPLIT_MIN_TOP, splitAt, splitNow } from "./split";
import { navModel } from "./model";
import { SideNav } from "./SideNav";
import { setFavoritesForTest } from "./favorites";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

describe("folding", () => {
  beforeEach(() => resetFolds());

  it("starts as the mockup opens: Needs you, Pinned, Working, Waiting on others and Background jobs open; Scheduled, Windows and Hosts shut (Hosts its one line, phase h); Recent is no fold (a line in each section)", () => {
    const open = (Object.keys(FOLD_DEFAULTS) as (keyof typeof FOLD_DEFAULTS)[]).filter((id) => isOpen({}, id));
    expect(open).toEqual(["needs", "pinned", "working", "waiting", "jobs"]);
  });

  it("remembers each section's open or shut, in this browser, apart from the others", () => {
    toggle("windows");
    setOpen("hosts", false);
    expect(isOpen(foldsNow(), "windows")).toBe(true);
    expect(isOpen(foldsNow(), "hosts")).toBe(false);
    expect(isOpen(foldsNow(), "working")).toBe(true); // untouched: as it starts
    const kept = localStorage.getItem(FOLD_KEY);
    expect(parseFolds(kept)).toEqual({ windows: true, hosts: false });
    toggle("windows");
    expect(parseFolds(localStorage.getItem(FOLD_KEY))).toEqual({ windows: false, hosts: false });
  });

  it("reads only known sections and booleans back", () => {
    expect(parseFolds('{"recent":false,"working":true,"active":true,"asks":false,"earlier":true,"inbox":true,"yours":false,"plans":false,"hosts":"no","folder:hz\\n/w/api":false}')).toEqual({ working: true }); // Earlier, Today, Active, Waiting on you, Your asks, Tasks and the folder groups are gone; Recent's old fold is ignored
    expect(parseFolds("not json")).toEqual({});
    expect(parseFolds(null)).toEqual({});
  });
});

describe("the bottom's line", () => {
  it("keeps the bottom between one heading and the room less the top's least", () => {
    expect(splitAt(600, 400)).toBe(200);
    expect(splitAt(600, 590)).toBe(SPLIT_MIN_BOTTOM); // dragged to the bottom: a heading still shows
    expect(splitAt(600, 10)).toBe(600 - SPLIT_MIN_TOP); // dragged to the top: the top keeps its least
    expect(clampSplit(600, 1000)).toBe(600 - SPLIT_MIN_TOP);
    expect(clampSplit(50, 200)).toBe(SPLIT_MIN_BOTTOM); // a side bar too short for both: the bottom's least
    expect(splitAt(600, 400.6)).toBe(199);
  });

  it("is kept in this browser; null gives the bottom back to its content", () => {
    setSplit(240);
    expect(localStorage.getItem(SPLIT_KEY)).toBe("240");
    expect(splitNow()).toBe(240);
    setSplit(null);
    expect(localStorage.getItem(SPLIT_KEY)).toBeNull();
    expect(parseSplit("12")).toBeNull(); // under the least: not a height
    expect(parseSplit("x")).toBeNull();
    expect(parseSplit("300")).toBe(300);
  });
});

describe("the bottom's sections", () => {
  const now = Date.parse("2026-12-15T14:00:00Z");
  const job = (id: number, owner: string, state: Job["state"] = "running"): Job => ({ id, cmd: "make e" + id, state, started: new Date(now - 41_000).toISOString(), owner });

  it("Background jobs: each running job of the desk's sessions, keyed by session, owner and id (a child numbers its own from 1)", () => {
    const a = { ...newSession("s1", "fake", "/w/dun", "box"), jobs: [job(1, "main"), job(1, "child 2"), job(2, "main", "done")] };
    const m = navModel({ host: "box", hosts: [], conns: {}, sessions: { [a.key]: a }, wins: {}, layout: wm.empty }, {}, [], {}, now);
    expect(m.jobs.map((j) => [j.key, j.job.cmd])).toEqual([
      ["box/fake/s1#main:1", "make e1"],
      ["box/fake/s1#child 2:1", "make e1"],
    ]);
  });

  it("Scheduled: each host's loops, named as its session's row is", () => {
    const a = { ...newSession("s1", "fake", "/w/dun", "box"), title: "release notes draft now" };
    const loops: HostLoop[] = [
      { from: "dund", at: "2026-12-16T09:00:00Z", every: "24h", agent: "fake", sessionId: "s1", id: 4, name: "release notes" },
      { from: "dund", idle: true, every: "self", gate: "gh run fails", agent: "dun", sessionId: "x9", id: 5, name: "watch CI" },
    ];
    const m = navModel({ host: "box", hosts: [], conns: {}, sessions: { [a.key]: a }, wins: {}, layout: wm.empty }, {}, [], { box: loops }, now);
    expect(m.scheduled.map((r) => [r.key, r.name, !!r.n])).toEqual([
      ["box/fake/s1#dund:4", "release notes draft now", true], // its row's name (navName): its title whole
      ["box/dun/x9#dund:5", "watch CI", false], // no row for it: dund's name
    ]);
  });
});

describe("the side bar's sections, drawn", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    resetFolds();
    setSplit(null);
    setFavoritesForTest([]);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });
  const desk = (ask: boolean) => {
    const a = { ...newSession("s1", "fake", "/w/dun", "box"), ...(ask ? { ask: { method: "x", params: {}, answer: () => {} } } : {}), usage: { used: 1, size: 100, cost: { amount: 1.84, currency: "USD", estimate: false } }, jobs: [{ id: 1, cmd: "make e2e", state: "running" as const, started: new Date().toISOString(), owner: "main" }] };
    store.set({ host: "box", hosts: [{ name: "box", self: true, reachable: true, version: "0.24.3", agents: [{ name: "fake", running: true }] }], conns: {}, sessions: { [a.key]: a }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  };
  const sec = (id: string) => host.querySelector<HTMLElement>(`[data-sec="${id}"]`);
  const btn = (id: string) => sec(id)!.querySelector<HTMLButtonElement>(".navSecBtn")!;

  it("Needs you holds the waiting sessions; its heading folds it, and it stays as it was left: nothing opens by itself", () => {
    desk(true);
    act(() => root.render(<SideNav variant="rail" />));
    expect(btn("needs").getAttribute("aria-expanded")).toBe("true");
    expect(sec("needs")!.querySelector(".navSecCount")!.textContent).toBe("1");
    expect(sec("needs")!.querySelectorAll(".navSess")).toHaveLength(1);
    expect(sec("working")!.querySelector(".navSess")).toBeNull(); // only under Needs you
    act(() => btn("needs").click());
    expect(btn("needs").getAttribute("aria-expanded")).toBe("false");
    expect(sec("needs")!.querySelector(".navSess")).toBeNull();
    // Answered, it shows no count (a 0 is noise) and the session is under Working; asked again, it is still shut, as it was left.
    act(() => desk(false));
    expect(sec("needs")!.querySelector(".navSecCount")).toBeNull();
    expect(sec("working")!.querySelectorAll(".navSess")).toHaveLength(1);
    act(() => desk(true));
    expect(btn("needs").getAttribute("aria-expanded")).toBe("false");
    expect(sec("working")!.querySelector(".navSess")).toBeNull(); // only under Needs you, shut or not
  });

  it("offers Usage & Cost in one click in the rail and in the drawer, opening the Usage & Cost window", () => {
    const usageBtn = () => [...host.querySelectorAll("button")].find((b) => b.textContent === "Usage & Cost")!;
    desk(false);
    act(() => root.render(<SideNav variant="rail" />));
    expect(store.get().wins[store.usageWinId("box")]).toBeUndefined(); // nothing opens by itself
    act(() => usageBtn().click());
    expect(store.get().wins[store.usageWinId("box")]).toEqual({ id: "usage:box", kind: "usage", host: "box" });
    // A second click shows the open window; it does not open a second one.
    act(() => usageBtn().click());
    expect(Object.keys(store.get().wins).filter((id) => id.startsWith("usage:"))).toEqual(["usage:box"]);
    // The drawer has the same item, and its click closes the drawer (onDone).
    let closed = 0;
    desk(false);
    act(() => root.render(<SideNav variant="drawer" onDone={() => closed++} />));
    act(() => usageBtn().click());
    expect(store.get().wins[store.usageWinId("box")]).toEqual({ id: "usage:box", kind: "usage", host: "box" });
    expect(closed).toBe(1);
  });

  it("docks Background (a gateway with no /background: the held sessions' jobs) and Hosts below the line, and the last line under them; no Your asks or Tasks (phase h)", () => {
    desk(false);
    act(() => root.render(<SideNav variant="rail" />));
    const bottom = host.querySelector(".navBottom")!;
    expect([...bottom.querySelectorAll(".navSecBtn > span[id]")].map((e) => e.textContent)).toEqual(["Background", "Hosts"]); // no loops, no windows: those sections are not drawn; Your asks and Tasks went (docs/notes/desk-asks.md phase h)
    expect(sec("jobs")!.querySelector(".navT")!.textContent).toBe("make e2e");
    expect(sec("jobs")!.querySelector(".navM")!.textContent).toMatch(/^dun/);
    // Hosts starts shut, one line: each host's name and dot, in its count's place (phase h: its rows took a short screen's sessions' room).
    expect(sec("hosts")!.querySelector(".navSecBtn")!.getAttribute("aria-expanded")).toBe("false");
    expect(sec("hosts")!.querySelector(".navSecLine")!.textContent).toBe("box");
    expect(sec("hosts")!.querySelector(".navSecLine .navDot")!.getAttribute("class")).toBe("navDot up");
    expect(sec("hosts")!.querySelector(".navSecCount")).toBeNull();
    act(() => sec("hosts")!.querySelector<HTMLButtonElement>(".navSecBtn")!.click());
    expect(sec("hosts")!.querySelector(".navSecLine")).toBeNull();
    expect(sec("hosts")!.querySelector(".navHostName")!.textContent).toBe("box");
    expect(sec("hosts")!.querySelector(".navHostHead .navM")!.textContent).toBe("v0.24.3");
    expect(host.querySelector(".navSplit")!.getAttribute("role")).toBe("separator");
    expect(host.querySelector(".navTop .navList .navT")!.textContent).toBe("Overview"); // first: no Asks entry, the Asks view is gone (docs/notes/desk-asks.md phase g)
    const foot = host.querySelector(".navFoot")!;
    expect([...foot.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Your asks", "Theme", "Debug"]); // Your asks' line first (no host has said: no count); no Report a bug: the floating ReportFab carries it
    expect(foot.querySelector(".navSpent")!.textContent).toBe("$1.84 today"); // today's spend is on the last line
  });
});
