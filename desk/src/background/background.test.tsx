// @vitest-environment happy-dom
// The side bar's Background section (background/; docs/desk-sections.md
// "Background"): every host's running agents, commands and long tool
// calls, grouped by kind, each with its owner and running time; a row
// opens in the tool window (a job: its output, Kill; a call: End call) or
// as its session; an engine is stopped from its row, asked first; a pin
// keeps a row on top and is kept by the gateway (pinned.ts).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyUpdate, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SideNav } from "../nav/SideNav";
import { resetFolds } from "../nav/fold";
import { setSplit } from "../nav/split";
import { setFavoritesForTest } from "../nav/favorites";
import { ToolWin } from "../tools/ToolWin";
import { loadPinned, pinnedFirst, pinnedNow, setPinnedForTest } from "../pinned";
import { AGAIN_MS, allItems, kickBackground, pinKey, resetBackgroundForTest, runningFor, startMs, toItem, type BgItem } from "./background";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const now = Date.now();
const ago = (s: number) => new Date(now - s * 1000).toISOString();
const rows = [
  { kind: "engine", key: "engine:dun:eng-1", agent: "dun", sessionId: "eng-1", cwd: "/w/api", title: "fix the build", owner: "api", state: "busy", started: ago(300), dund: true },
  { kind: "job", key: "job:fake:s1:main:3", agent: "fake", sessionId: "s1", cwd: "/w/dun", title: "go test ./...", owner: "dun", started: ago(41), job: { id: 3, owner: "main" } },
  { kind: "call", key: "call:fake:s1:c1", agent: "fake", sessionId: "s1", cwd: "/w/dun", title: "make e2e", owner: "dun", started: ago(95), call: { id: "c1", name: "bash", kind: "execute", args: "make e2e" } },
];

// The gateway: /h/box/background lists rows; /pinned is kept here, as the gateway's file is.
let kept = '{"pinned":[]}';
let reads = 0;
let puts: string[] = [];
globalThis.fetch = (async (u: string, init?: RequestInit) => {
  const p = new URL(u, "http://x").pathname;
  if (p === "/h/box/background") return reads++, new Response(JSON.stringify({ host: "box", items: rows }), { headers: { "Content-Type": "application/json" } });
  if (p === "/pinned") {
    if (init?.method === "PUT") {
      kept = String(init.body);
      puts.push(kept);
    }
    return new Response(kept, { headers: { "Content-Type": "application/json" } });
  }
  return new Response("", { status: 404 });
}) as any;

let host: HTMLDivElement;
let root: Root;
let reqs: [string, string, any][];
let down: any = null; // the gateway's _dunacp/session/downstream answer

const fakeConn = (agent: string) =>
  store.setConnForTest("box", agent, {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/jobKill": { method: "_dun/job/kill" }, "dun/jobOutput": { method: "_dun/job/output" }, "dun/toolEnd": { method: "_dun/tool/end" } } } },
    request: async (m: string, p: any) => {
      reqs.push([agent, m, p]);
      if (m === "_dun/job/output") return { text: "ok  pkg/a\nok  pkg/b\n", truncated: false, state: "running" };
      if (m === "_dunacp/session/downstream") return down ?? { count: 0, agents: 0, commands: 0, calls: 0, tasks: 0, items: [] };
      return {};
    },
    notify: () => {},
  } as any);

function desk(): Session {
  let s: Session = { ...newSession("s1", "fake", "/w/dun", "box"), jobs: [{ id: 3, cmd: "go test ./...", state: "running", started: ago(41), owner: "main" }] };
  s = { ...applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "c1", title: "make e2e", name: "bash", kind: "execute", status: "in_progress", rawInput: { command: "make e2e" } }), working: true };
  store.set({ host: "box", hosts: [{ name: "box", self: true, reachable: true, agents: [{ name: "fake", running: true }] }], conns: { "box/fake": "open" }, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  return s;
}

const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => await Promise.resolve());
};
const sec = () => host.querySelector<HTMLElement>('[data-sec="jobs"]')!;
const rowOf = (kind: string) => sec().querySelector<HTMLElement>(`[data-bg="${kind}"]`)!;
const btn = (el: ParentNode, text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === text || b.getAttribute("aria-label") === text);

beforeEach(() => {
  reqs = [];
  down = null;
  puts = [];
  kept = '{"pinned":[]}';
  resetFolds();
  setSplit(null);
  setFavoritesForTest([]);
  setPinnedForTest([]);
  resetBackgroundForTest();
  fakeConn("fake");
  fakeConn("dun");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
  store.setConnForTest("box", "dun", null);
});

describe("the data", () => {
  it("a kick reads the hosts at once and once more a little later: a sub-agent ends just after its parent's turn", async () => {
    vi.useFakeTimers();
    try {
      resetBackgroundForTest();
      reads = 0;
      kickBackground(["box"]);
      await vi.advanceTimersByTimeAsync(0);
      expect(reads).toBe(1);
      await vi.advanceTimersByTimeAsync(AGAIN_MS);
      expect(reads).toBe(2);
      await vi.advanceTimersByTimeAsync(AGAIN_MS * 3);
      expect(reads).toBe(2); // once, not a poll of its own
    } finally {
      resetBackgroundForTest();
      vi.useRealTimers();
    }
  });

  it("reads a host's rows, oldest first; a gateway with no /background gives the held sessions' jobs", () => {
    const items = rows.map((r) => toItem("box", r)!);
    expect(items.every(Boolean)).toBe(true);
    expect(toItem("box", { kind: "nope", key: "x", agent: "a", sessionId: "s" })).toBeNull();
    expect(allItems(["box"], {}, { box: items }).map((i) => i.kind)).toEqual(["engine", "call", "job"]);
    const s = desk();
    expect(allItems(["box"], { [s.key]: s }, { box: null }).map((i) => [i.key, i.title])).toEqual([["job:fake:s1:main:3", "go test ./..."]]);
    expect(runningFor({ started: ago(41) } as BgItem, now)).toBe("41s");
    expect(runningFor({ started: ago(3 * 3600 + 120) } as BgItem, now)).toBe("3h 2m");
  });

  it("a running item the gateway lists no start for still shows a time, counting from the desk's first sight of it", () => {
    const it = toItem("box", { kind: "engine", key: "engine:dun:e2", agent: "dun", sessionId: "e2", title: "fresh", state: "busy" })!;
    expect(it.started).toBeUndefined();
    expect(runningFor(it, now)).toBe("0s"); // first sight: it has just started
    expect(runningFor(it, now + 5000)).toBe("5s"); // and it counts up from there
    expect(startMs(it, now + 9000)).toBe(now); // stable: still from that first sight
  });

  it("puts the pinned first, in the order pinned", () => {
    const items = rows.map((r) => toItem("box", r)!);
    const pins = [{ section: "background", key: pinKey(items[2]) }, { section: "background", key: pinKey(items[0]) }];
    expect(pinnedFirst(items, pinKey, pins).map((i) => i.kind)).toEqual(["call", "engine", "job"]);
  });
});

describe("the section", () => {
  it("lists every kind under its group, each with what, its owner and for how long", async () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(sec().querySelector(".navSecBtn > span[id]")!.textContent).toBe("Background");
    expect(sec().querySelector(".navSecCount")!.textContent).toBe("3");
    expect([...sec().querySelectorAll(".navSubHead")].map((e) => e.textContent)).toEqual(["Agents", "Commands", "Tool calls"]);
    expect(rowOf("job").querySelector(".navT")!.textContent).toBe("go test ./...");
    expect(rowOf("job").querySelector(".navM")!.textContent).toMatch(/^dun · 4\ds$/);
    expect(rowOf("engine").querySelector(".navM")!.textContent).toBe("api · 5m");
  });

  it("opens a job in the tool window: its command, its output, and Kill sent for the job", async () => {
    const s = desk();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => rowOf("job").querySelector<HTMLButtonElement>(".navB")!.click());
    const id = "tool:" + s.key + ":job:main:3";
    const w = store.get().wins[id];
    expect(w).toMatchObject({ kind: "tool", host: "box", agent: "fake", sessionId: "s1", job: { id: 3, owner: "main" } });
    expect(wm.leafOf(store.get().layout, id)).toBeTruthy();
    act(() => root.render(<ToolWin win={w as Extract<store.Win, { kind: "tool" }>} />));
    await flush();
    expect(host.querySelector(".twTitle")!.textContent).toBe("go test ./...");
    expect(host.querySelector(".twOut")!.textContent).toBe("ok  pkg/a\nok  pkg/b");
    expect(reqs).toContainEqual(["fake", "_dun/job/output", { sessionId: "s1", jobId: 3, owner: "main" }]);
    await act(async () => btn(host, "Kill")!.click());
    expect(reqs).toContainEqual(["fake", "_dun/job/kill", { sessionId: "s1", jobId: 3, owner: "main" }]);
  });

  it("opens a long tool call in the tool window, with End call", async () => {
    const s = desk();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => rowOf("call").querySelector<HTMLButtonElement>(".navB")!.click());
    const w = store.get().wins["tool:" + s.key + ":c1"] as Extract<store.Win, { kind: "tool" }>;
    expect(w).toMatchObject({ kind: "tool", call: "c1" });
    expect(w.job).toBeUndefined();
    act(() => root.render(<ToolWin win={w} />));
    await act(async () => btn(host, "End call")!.click());
    expect(reqs).toContainEqual(["fake", "_dun/tool/end", { sessionId: "s1", toolCallId: "c1", reason: "" }]);
  });

  it("stops an engine from its row, asked first: Cancel on the left, Stop engine on the right", async () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => btn(rowOf("engine"), "Stop engine: fix the build")!.click());
    const ask = rowOf("engine").querySelector(".navAsk")!;
    const [cancel, stop] = [...ask.querySelectorAll("button")];
    expect([cancel.textContent, stop.textContent]).toEqual(["Cancel", "Stop engine"]);
    expect(reqs.filter((r) => r[1].includes("stop_engine"))).toEqual([]);
    await act(async () => stop.click());
    expect(reqs).toContainEqual(["dun", "_dunacp/session/stop_engine", { sessionId: "eng-1" }]);
    expect(rowOf("engine").querySelector(".navAsk")).toBeNull();
  });

  // Stop's two layers (tiles/StopAsk.tsx) on a sub-agent's row.
  const subRow = { kind: "agent", key: "agent:dun:eng-1.2", agent: "dun", sessionId: "eng-1.2", parent: "eng-1", cwd: "/w/api", title: "Write the parser", owner: "api", state: "busy", started: ago(60), dund: true };
  const withSub = async (f: () => Promise<void>) => {
    rows.push(subRow);
    try {
      await f();
    } finally {
      rows.pop();
    }
  };

  it("stops a sub-agent with nothing under it at once, no ask", () =>
    withSub(async () => {
      desk();
      act(() => root.render(<SideNav variant="rail" />));
      await flush();
      await act(async () => btn(rowOf("agent"), "Stop: Write the parser")!.click());
      await flush();
      expect(reqs).toContainEqual(["dun", "_dunacp/session/downstream", { sessionId: "eng-1.2" }]);
      expect(rowOf("agent").querySelector(".navAsk")).toBeNull();
      expect(reqs).toContainEqual(["dun", "_dunacp/session/stop_engine", { sessionId: "eng-1.2" }]);
    }));

  it("asks for a sub-agent with commands under it, and Stop all sends stop_all", () =>
    withSub(async () => {
      down = { count: 2, agents: 0, commands: 2, calls: 0, tasks: 0, items: [] };
      desk();
      act(() => root.render(<SideNav variant="rail" />));
      await flush();
      await act(async () => btn(rowOf("agent"), "Stop: Write the parser")!.click());
      await flush();
      const ask = rowOf("agent").querySelector(".navAsk")!;
      expect(ask.textContent).toContain("Running under it: 2 commands. Stop all also kills the commands.");
      expect([...ask.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Stop agent", "Stop all · 2"]);
      expect(reqs.filter((r) => r[1].includes("stop_"))).toEqual([]);
      await act(async () => btn(ask, "Stop all · 2")!.click());
      await flush();
      expect(reqs).toContainEqual(["dun", "_dunacp/session/stop_all", { sessionId: "eng-1.2" }]);
      expect(reqs.filter((r) => r[1].includes("stop_engine"))).toEqual([]);
      expect(rowOf("agent").querySelector(".navAsk")).toBeNull();
    }));

  // Carl's "child 2" (aw4 i_1ma5evt8p6629dr4ph7eev): a running sub-agent
  // is named as the desk names a session (its folder, then three words),
  // opens its own session, the one window every way to it opens, and its
  // parent's from its row.
  it("names a sub-agent by its folder and three words; it opens its own session, the window openAgent opens, and its parent", async () => {
    const sub = { ...subRow, key: "agent:dun:eng-1.4", sessionId: "eng-1.4", title: "Write the parser for plans" };
    rows.push(sub);
    try {
      const s = desk();
      const parent = newSession("eng-1", "dun", "/w/api", "box");
      store.set({ sessions: { [s.key]: s, [parent.key]: parent } });
      act(() => root.render(<SideNav variant="rail" />));
      await flush();
      const r = sec().querySelector<HTMLElement>('[data-bg="agent"]')!;
      expect(r.querySelector(".navT")!.textContent).toBe("api Write the parser");
      expect(r.querySelector(".navB")!.getAttribute("title")).toContain("Write the parser for plans");
      act(() => r.querySelector<HTMLButtonElement>(".navB")!.click());
      const subs = () => Object.values(store.get().wins).filter((w) => w.kind === "session" && w.sessionId === "eng-1.4");
      expect(subs()).toEqual([expect.objectContaining({ host: "box", agent: "dun" })]);
      expect(store.openAgent("box", "eng-1.4")).toBe(true);
      expect(subs()).toHaveLength(1);
      act(() => btn(r, "Open api")!.click());
      expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "eng-1")).toBe(true);
    } finally {
      rows.pop();
    }
  });

  it("opens a row's owner session from its row", async () => {
    const s = desk();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => btn(rowOf("job"), "Open dun")!.click());
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === s.id)).toBe(true);
  });

  it("lists a closed session's review under Agents; its row opens nothing and has no owner link (that would unarchive it)", async () => {
    rows.push({ kind: "review", key: "review:fake:s9:project", agent: "fake", sessionId: "s9", cwd: "/w/dun", title: "Project review: Users migration", owner: "Users migration", started: ago(20) } as any);
    try {
      desk();
      act(() => root.render(<SideNav variant="rail" />));
      await flush();
      const r = rowOf("review");
      expect(r.querySelector(".navT")!.textContent).toBe("Project review: Users migration");
      expect(btn(r, "Open Users migration")).toBeUndefined();
      const wins = Object.keys(store.get().wins).length;
      act(() => r.querySelector<HTMLButtonElement>(".navB")!.click());
      expect(Object.keys(store.get().wins).length).toBe(wins);
      expect(reqs.some(([, m]) => m === "session/load")).toBe(false);
    } finally {
      rows.pop();
    }
  });

  it("keeps a pinned row on top, the pin put to the gateway and read back after a reload", async () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    await act(async () => btn(rowOf("job"), "Pin go test ./...")!.click());
    await flush();
    expect(puts).toHaveLength(1);
    expect(JSON.parse(puts[0]).pinned).toMatchObject([{ section: "background", key: "box|job:fake:s1:main:3", host: "box", title: "go test ./..." }]);
    expect(sec().querySelector(".bgList > .bgItem")!.getAttribute("data-bg")).toBe("job"); // on top, above the groups
    // A reload: nothing in memory, the gateway's list read again.
    setPinnedForTest([]);
    await act(async () => void (await loadPinned()));
    expect(pinnedNow().map((p) => p.key)).toEqual(["box|job:fake:s1:main:3"]);
    expect(sec().querySelector(".bgList > .bgItem.pinned")!.getAttribute("data-bg")).toBe("job");
  });
});
