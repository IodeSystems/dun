// @vitest-environment happy-dom
// A host's window (tiles/HostWindow.tsx; docs/mockups/hosts.html): the
// header's signals, dun-acp's upgrade (What changed left, Upgrade right,
// what happens to running work), Running, the duns with their star and
// switch (each persisted on the host's gateway), the MCP problem in amber
// with its fix, Sessions with "N more", and the offline state's last known
// view with Try now and Forget.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const NOW = Date.now();
let posts: [string, any][] = [];
let facts: any;
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (init?.method === "POST") posts.push([path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    if (path === "/h/box/host") return json(facts);
    if (path === "/h/box/host/hide") return json({ ...facts, hidden: body.hidden ? [body.id] : [] });
    if (path === "/h/box/host/upgrade") return json({ ...facts, upgrade: { state: "waiting", since: new Date().toISOString() } });
    if (path === "/h/box/updates")
      return json({ release: "v0.24.3", summary: "Faster tunnels.", self: { current: "v0.24.2", latest: "v0.24.3", state: "available", release: true, auto: true, canRun: true }, installs: [], available: 1 });
    if (path === "/h/box/agents/default") return json({ agents: [] });
    if (path.startsWith("/hosts")) return json({ self: "box", hosts: [] });
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const recent = await import("../recent");
const { forgetKnown } = await import("./hostwin");
const { HostWindow } = await import("./HostWindow");

const box = {
  name: "box",
  self: true,
  reachable: true,
  home: "/home/c",
  updates: { available: 1 },
  agents: [
    { name: "dun.managed", running: true, kind: "dun", label: "dun v0.24.2 · managed", default: true },
    { name: "dun.old", running: false, kind: "dun", label: "dun v0.18.2 · /usr/local/bin", hidden: true },
  ],
};
const row = (id: string, p: any) => ({ host: "box", agent: "dun.managed", sessionId: id, cwd: `/w/${id}`, updated: new Date(NOW - 3600_000).toISOString(), size: 1, live: false, ...p });

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => {});
};
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const sec = (name: string) => el.querySelector(`section[aria-label="${name}"]`) as HTMLElement;

beforeEach(async () => {
  posts = [];
  forgetKnown();
  facts = {
    host: "box",
    started: new Date(NOW - 3 * 86400_000 - 60_000).toISOString(),
    hidden: ["dun.old"],
    turns: 1,
    isolation: { user: "dun", separate: true, person: "c", folders: 3 },
    mcp: [
      { id: "bash", transport: "stdio", via: "mcpx", on: true, state: "stopped" },
      { id: "github", transport: "http", via: "mcpx", on: true, state: "failed", auth: "needs_login", error: "401 Unauthorized" },
    ],
  };
  recent.setLoggedForTest("box", [
    row("fix", { title: "fix e2e nightly", activity: "waiting", cost: { amount: 1.84, currency: "USD", estimate: false } }),
    row("look", { title: "sidebar look", activity: "your-turn", cost: { amount: 0.05, currency: "USD", estimate: false } }),
    ...Array.from({ length: 5 }, (_, i) => row(`old${i}`, { updated: new Date(NOW - (50 + i) * 3600_000).toISOString() })),
  ]);
  store.set({ host: "box", hosts: [box as any], sessions: {}, wins: {}, phone: false, conns: {} });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root.render(<HostWindow host="box" />));
  await flush();
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("a host's window", () => {
  it("says the host in one line: where it is, how it is reached, its uptime and today's spend", () => {
    expect(el.querySelector(".hwHead h3")!.textContent).toBe("box");
    const meta = el.querySelector(".hwHead .hwM")!.textContent!;
    expect(meta).toContain("this gateway");
    expect(meta).toContain("up 3 d");
    expect(meta).toContain("$1.89 today");
    expect(el.querySelector('[aria-label="Terminal on box"]')).toBeTruthy();
    expect(el.querySelector('[aria-label="Browser on box"]')).toBeTruthy();
  });

  it("says which user it runs as in one line, and opens Security from it", async () => {
    expect(button("runs as dun · 3 folders · Security…")).toBeTruthy();
    await act(async () => button("runs as dun · 3 folders · Security…")!.click());
    expect(Object.values(store.get().wins)).toContainEqual({ id: "hostsec:box", kind: "hostsec", host: "box" });
  });

  it("offers dun-acp's upgrade: What changed on the left, Upgrade on the right, and what happens to running work", async () => {
    const line = el.querySelector(".hwAcp.warn")!;
    expect(line.textContent).toContain("dun-acp v0.24.2 → v0.24.3 is ready");
    const bs = [...line.querySelectorAll("button")].map((b) => b.textContent);
    expect(bs).toEqual(["What changed", "Upgrade box"]);
    expect(el.querySelector(".hwNote")!.textContent).toContain("1 session is working: it finishes its turn first");
    expect(el.querySelector(".hwWhy")).toBeNull(); // nothing opens by itself
    await act(async () => button("What changed")!.click());
    expect(el.querySelector(".hwWhy")!.textContent).toBe("Faster tunnels.");
    await act(async () => button("Upgrade box")!.click());
    await flush();
    expect(posts.map((p) => p[0])).toContain("/h/box/host/upgrade");
    expect(button("Waiting for the turns…")).toBeTruthy();
  });

  it("lists what runs, the duns with the star and the switch, the MCP problem with its fix, and the rest", async () => {
    expect([...sec("Running").querySelectorAll(".hwR")].map((r) => r.textContent)).toEqual(["fix fix e2e nightlywaiting on you · $1.84"]);
    const duns = [...sec("dun versions").querySelectorAll(".hwAg")];
    expect(duns.map((d) => d.classList.contains("off"))).toEqual([false, true]);
    expect(duns[0].querySelector(".hwStar.on")).toBeTruthy();
    expect(duns[0].querySelector(".hwM")!.textContent).toBe("7 sessions");
    const mcp = [...sec("MCP servers").querySelectorAll(".hwR")];
    expect(mcp[0].querySelector(".hwM")!.textContent).toBe("on");
    expect(mcp[1].querySelector(".hwM.warn")!.textContent).toBe("sign in again");
    expect(sec("Sessions").querySelector(".hwK")!.textContent).toBe("6");
    expect(button("3 more")).toBeTruthy();

    // The switch: shown again, kept on the host's gateway.
    await act(async () => (duns[1].querySelector('[role="switch"]') as HTMLButtonElement).click());
    await flush();
    expect(posts).toContainEqual(["/h/box/host/hide", { id: "dun.old", hidden: false }]);
    // The default's switch cannot hide it: star another first.
    expect((duns[0].querySelector('[role="switch"]') as HTMLButtonElement).disabled).toBe(true);
  });

  it("moves the star: New session starts with the one clicked", async () => {
    store.set({ hosts: [{ ...box, agents: [box.agents[0], { ...box.agents[1], hidden: false }] } as any] });
    await flush();
    const star = sec("dun versions").querySelectorAll(".hwStar")[1] as HTMLButtonElement;
    await act(async () => star.click());
    await flush();
    expect(posts).toContainEqual(["/h/box/agents/default", { id: "dun.old" }]);
  });

  it("keeps an offline host's last known state, faint, with Forget on the left and Try now on the right", async () => {
    store.set({ host: "desk", hosts: [{ ...box, self: false, reachable: false, error: "no answer" } as any] });
    await flush();
    expect(el.querySelector(".hw.hwOff")).toBeTruthy();
    const off = el.querySelector(".hwOffLine")!;
    expect(off.textContent).toMatch(/offline · last seen \d\d:\d\d/);
    expect([...off.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Forget", "Try now"]);
    expect(sec("dun versions").querySelectorAll(".hwAg").length).toBe(2); // what it had
    expect(sec("MCP servers").querySelectorAll(".hwR").length).toBe(2);
  });
});
