// @vitest-environment happy-dom
// The start screen's New session rows (EmptyDesk.tsx): the agent and its
// host lead, its build is a quiet line under them (docs/decisions.md "What
// opens: the signal of the thing in focus"; the walks found the version the
// loudest words on the row). With something waiting it says so and offers
// the queue, the desk's own (no Switch to Asks: the Asks view is gone,
// docs/notes/desk-asks.md phase g).
import { describe, expect, it } from "vitest";
import { buildOf, nameOf } from "./EmptyDesk";

// The gateway: nothing to say (no roots, no sessions), and no real request.
globalThis.fetch = (async () => new Response("{}", { status: 404 })) as any;

describe("a New session row's label", () => {
  it("leads with the agent's name; the build goes under it", () => {
    expect(nameOf("dun v0.26.0-rc.2-285")).toBe("dun");
    expect(buildOf("dun v0.26.0-rc.2-285")).toBe("v0.26.0-rc.2-285");
    expect(nameOf("dun unstable v0.24.3-dev.394 · a723f97")).toBe("dun");
    expect(buildOf("dun unstable v0.24.3-dev.394 · a723f97")).toBe("unstable v0.24.3-dev.394 · a723f97");
  });

  it("keeps a label with no build as it is", () => {
    expect(nameOf("Claude Code")).toBe("Claude Code");
    expect(buildOf("Claude Code")).toBe("");
  });
});

describe("the start screen", () => {
  it("a New session row: the agent @ host, its build and where under it; no lone ~; Files says it needs a session", async () => {
    const { act } = await import("react");
    const { createRoot } = await import("react-dom/client");
    const store = await import("./store");
    const wm = await import("./wm");
    const { EmptyDesk } = await import("./EmptyDesk");
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    store.set({ host: "laptop", hosts: [{ name: "laptop", self: true, reachable: true, home: "/home/sam", agents: [{ name: "dun.managed", label: "dun v0.26.0-rc.2-285 · managed", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
    const el = document.createElement("div");
    document.body.appendChild(el);
    const root = createRoot(el);
    act(() => root.render(<EmptyDesk />));
    const lines = [...el.querySelectorAll(".edAgentText > span")].map((s) => s.textContent);
    expect(lines).toEqual(["dun @ laptop", "v0.26.0-rc.2-285 · managed"]);
    expect(el.textContent).toContain("needs a session");
    act(() => root.unmount());
    el.remove();
  });

  it("with something waiting: N need you, and Answer the first opens its card beside the chat that asked; no queue, no Switch to Asks", async () => {
    const { act } = await import("react");
    const { createRoot } = await import("react-dom/client");
    const store = await import("./store");
    const wm = await import("./wm");
    const plans = await import("./plans/plans");
    const { EmptyDesk } = await import("./EmptyDesk");
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    store.set({ host: "laptop", hosts: [{ name: "laptop", self: true, reachable: true, home: "/home/sam", agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
    const ask = (id: string) => ({ id, session: "d1", agent: "dun", sessionId: "d1", cwd: "/home/sam/site", step: "1", stepTitle: "Pick one", kind: "choose", question: "Which?", options: [{ label: "a" }], at: "2026-12-16T14:02:00Z" });
    const el = document.createElement("div");
    document.body.appendChild(el);
    const root = createRoot(el);
    await act(async () => root.render(<EmptyDesk />));
    plans.setPlansForTest("laptop", { asks: [ask("pa1"), ask("pa2")] }); // after its first read (a 404): what the host says now
    await act(async () => {});
    expect(el.querySelector("h1")?.textContent).toBe("2 need you");
    const buttons = [...el.querySelectorAll("button")];
    expect(buttons.some((b) => b.textContent === "Switch to Asks")).toBe(false);
    await act(async () => buttons.find((b) => b.textContent === "Answer the first")!.click());
    const wins = Object.values(store.get().wins) as any[];
    expect(wins.filter((w) => w.kind === "session").map((w) => w.sessionId)).toEqual(["d1"]); // the chat that asked
    expect(wins.filter((w) => w.kind === "artifact").map((w) => w.ask)).toEqual(["pa1"]); // its Full Ask View beside
    expect(store.get().wins[store.PLANS_WIN]).toBeUndefined();
    act(() => root.unmount());
    el.remove();
    plans.resetPlansForTest();
  });
});
