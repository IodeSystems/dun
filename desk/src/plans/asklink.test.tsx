// @vitest-environment happy-dom
// An ask opened from a link (#ask:pa85) before the host's list has it
// (Carl 2026-12-30, flow F1/F2): "No record of this ask." showed while the
// read the view started was under way, then the ask came. A list read
// before the view opened says nothing about it.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import * as wm from "../wm";
import { PlansWin } from "./PlansWin";
import { QueueView } from "./QueueView";
import { refreshPlans, resetPlansForTest, setPlansForTest } from "./plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// GET /plans: each read waits for the test to answer it (a number: that status, no list).
let pending: ((j: object | number) => void)[] = [];
let one: ((j: object | number) => void)[] = []; // GET /plans/ask, the same way
globalThis.fetch = (async (url: string) => {
  if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 });
  if (String(url).includes("/plans/ask?id=")) return new Promise((res) => one.push((j) => res(typeof j === "number" ? new Response("", { status: j }) : new Response(JSON.stringify(j), { status: 200 }))));
  if (String(url).endsWith("/plans")) return new Promise((res) => pending.push((j) => res(typeof j === "number" ? new Response("dund did not answer within 5s", { status: j }) : new Response(JSON.stringify(j), { status: 200 }))));
  return new Response("", { status: 404 });
}) as any;

const ask = { id: "pa85", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w", step: "1", stepTitle: "Pick", goal: "g", kind: "choose", question: "Which one?", use: "pick", options: ["A", "B"], spawnedBy: "" };

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers();
  pending = [];
  one = [];
  resetPlansForTest();
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false, pendingQ: {} });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const settle = () => act(async () => void (await vi.advanceTimersByTimeAsync(0)));
const answer = async (j: object | number) => {
  const f = pending.shift()!;
  expect(f).toBeDefined();
  f(j);
  await settle();
};

describe("an ask opened from a link", () => {
  it("says Reading until a read started after it opened ends, then shows the ask", async () => {
    setPlansForTest("hz", { plans: [], asks: [] }); // an old list, without pa85
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa85" }} />));
    await settle();
    expect(pending.length).toBe(1); // the view's forced read is under way
    expect(host.textContent).toBe("Reading hz's asks…");
    await answer({ plans: [], asks: [ask] });
    expect(host.querySelector(".plBigQ")!.textContent).toBe("Which one?");
  });

  it("a read under way when it opened does not count: the one after it does", async () => {
    setPlansForTest("hz", { plans: [], asks: [] });
    void refreshPlans("hz", true); // a read started before the link was clicked
    await settle();
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa85" }} />));
    await settle();
    await answer({ plans: [], asks: [] }); // the older read ends without it
    expect(host.textContent).toBe("Reading hz's asks…");
    expect(pending.length).toBe(1); // the view's read, run after it
    await answer({ plans: [], asks: [ask] });
    expect(host.querySelector(".plBigQ")!.textContent).toBe("Which one?");
  });

  it("says No record only after its own read ends without the ask", async () => {
    setPlansForTest("hz", { plans: [], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa85" }} />));
    await settle();
    expect(host.textContent).toBe("Reading hz's asks…");
    await answer({ plans: [], asks: [] });
    expect(host.textContent).toBe("No record of this ask.");
  });

  it("a host whose dund is slow (503) keeps its last list, and says so", async () => {
    setPlansForTest("hz", { plans: [], asks: [ask] });
    act(() => root.render(<QueueView />));
    await settle();
    expect(host.textContent).toContain("Which one?");
    void refreshPlans("hz", true);
    await settle();
    await answer(503);
    expect(host.textContent).toContain("Which one?"); // the last list stays
    expect(host.textContent).toContain("hz is slow to answer; showing what it last said.");
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa86" }} />));
    await settle();
    await answer(503);
    expect(host.textContent).toBe("hz is slow to answer; this ask is not in what it last said."); // not "No record"
    void refreshPlans("hz", true);
    await settle();
    await answer({ plans: [], asks: [ask] });
    expect(host.textContent).toBe("No record of this ask.");
  });

  it("a new ask shows from its own read, before the listing ends", async () => {
    setPlansForTest("hz", { plans: [], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa85" }} />));
    await settle();
    expect(one.length).toBe(1);
    one.shift()!({ ask });
    await settle();
    expect(host.querySelector(".plBigQ")!.textContent).toBe("Which one?"); // the listing is still under way
    expect(pending.length).toBe(1);
  });

  it("a closed ask listed without its document shows its head at once, then the document", async () => {
    const rec = { ...ask, id: "pa70", kind: "approve", question: "Send it?", status: "answered", answer: { by: "you", at: "2026-12-29T09:30:00Z", words: "you approved it" } };
    setPlansForTest("hz", { plans: [], asks: [], closed: [{ ...rec, trimmed: true }] });
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa70" }} />));
    await settle();
    expect(host.querySelector(".plBigQ")!.textContent).toBe("Send it?");
    expect(host.querySelector(".docText")).toBeNull();
    one.shift()!({ ask: { ...rec, docText: "Hi,\nthe beta is open." } });
    await settle();
    expect(host.querySelector(".docText")!.textContent).toBe("Hi,\nthe beta is open.");
  });
});
