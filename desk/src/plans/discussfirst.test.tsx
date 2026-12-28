// @vitest-environment happy-dom
// A discussion's first message shows at once (Carl 2026-12-28: "huge
// delay when refining an ask -- initial message waits ~30s before my
// message is even shown as queued"; "Shouldn't the brief and my message
// get instantly queued?"; docs/asks.md "One discussion per item"). Sent
// before the sub-agent exists, the message is queued under the chat's
// pending key in the same render, after the brief's line still to come,
// kept on this device; the chat made, it moves into its queue as the same
// item, once. A failed start keeps it, with Retry.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import * as drafts from "../drafts";
import { readKept } from "../keptqueue";
import { ItemDiscussion } from "./Discussion";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const PKEY = 'pending:hz:{"yours":"ya1"}';
// Each test's own sub-agent number: a child's load left open by one test
// (its session/load is never answered here) would hold its key in the next.
let n = 1;
let CHILD = "";
let host: HTMLDivElement;
let root: Root;
let starts: { p: any; resolve: (v: any) => void; reject: (e: Error) => void }[];
let prompts: any[]; // what went to the agent besides _dun/discuss (session/prompt, _session/steering)
let looks: number;
let has: number; // the discussion's sub-agent, 0 none

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-28T12:00:00Z"));
  localStorage.clear();
  starts = [];
  prompts = [];
  looks = 0;
  has = 0;
  n++;
  CHILD = `hz/dun/d1.${n}`;
  const main = applyNotes(newSession("d1", "dun", "/w/api", "hz"), [], 0);
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false, pendingQ: {} });
  store.setConnForTest("hz", "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: (m: string, p: any) => {
      if (m === "session/prompt" || m === "_session/steering") prompts.push([m, p]);
      if (m !== "_dun/discuss") return new Promise(() => {}); // the child's session/load: not answered here
      if (!p.start) {
        looks++;
        return Promise.resolve({ agent: has });
      }
      return new Promise((resolve, reject) => starts.push({ p, resolve, reject })); // the engine's spawn: answered by the test
    },
    notify: () => {},
  } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
  drafts.dropDraft(PKEY);
  vi.useRealTimers();
});

const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => await Promise.resolve());
};
const open = async () => {
  await act(async () => root.render(<ItemDiscussion host="hz" s={{ agent: "dun", sessionId: "d1", cwd: "/w/api" }} parent="hz/dun/d1" of={{ yours: "ya1" }} about="your ask" title="Discuss, refine or correct this ask" />));
  await flush();
};
const box = () => host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
/** Types text and presses Enter; returns the log as it is in the render the send made, before any request answers. */
const say = (text: string) => {
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), text);
    box().dispatchEvent(new Event("input", { bubbles: true }));
  });
  act(() => void box().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
};
const rows = () => [...host.querySelectorAll(".log .msg")].reverse().map((m) => m.textContent ?? "");

describe("a discussion's first message", () => {
  it("is in the log as queued in the render the send made, after the brief's line, and the composer is empty", async () => {
    await open();
    say("the done when is wrong");
    expect(rows()).toEqual(["Brief · starting the discussion…", expect.stringContaining("the done when is wrong")]);
    expect(host.querySelector(".msg.user.queued .qState")!.textContent).toBe("queued: starting the discussion…");
    expect(box().value).toBe("");
    expect(readKept(PKEY).queued.map((q) => q.text)).toEqual(["the done when is wrong"]); // kept on this device
    await flush();
    expect(starts).toHaveLength(1); // asked, not answered: it stays queued
    expect(rows().at(-1)).toContain("the done when is wrong");
  });

  it("goes as the discussion's first message (say), delivered once: sent nowhere else, on screen until the chat's log has it", async () => {
    await open();
    say("the done when is wrong");
    await flush();
    expect(starts[0].p.say).toBe("the done when is wrong");
    has = n;
    await act(async () => starts[0].resolve({ agent: n, started: true, said: true }));
    await flush();
    expect(store.get().sessions[CHILD].queued).toEqual([]); // not into its queue: dun has it
    expect(rows().filter((r) => r.includes("the done when is wrong"))).toHaveLength(1); // still on screen
    expect(host.querySelector(".msg.user.queued .qState")!.textContent).not.toContain("starting");
    expect(readKept(PKEY).queued.map((q) => q.state)).toEqual(["steered"]); // a reload sends it nowhere either
    // dun's echo of it in the chat's log: the pending row goes, one row stays.
    const sub = store.get().sessions[CHILD];
    const echo = { method: "session/update", params: { sessionId: sub.id, update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "the done when is wrong" } } } };
    await act(async () => store.set({ sessions: { ...store.get().sessions, [CHILD]: applyNotes(sub, [echo as any], 0) } }));
    await flush();
    expect(store.get().pendingQ![PKEY]).toBeUndefined();
    expect(readKept(PKEY).queued).toEqual([]);
    expect(rows().filter((r) => r.includes("the done when is wrong"))).toHaveLength(1);
    expect(host.querySelector(".msg.user.queued")).toBeNull(); // no stale mark
    expect(prompts).toEqual([]); // never sent a second time
  });

  it("an engine that does not take say: it moves into the chat's queue as the same item, once, when its sub-agent starts", async () => {
    await open();
    say("the done when is wrong");
    await flush();
    expect(starts[0].p.say).toBe("the done when is wrong"); // asked; not said in the answer
    const id = store.get().pendingQ![PKEY][0].id;
    has = n;
    await act(async () => starts[0].resolve({ agent: n, started: true }));
    await flush();
    const sub = store.get().sessions[CHILD];
    expect(sub.queued.map((q) => [q.id, q.text])).toEqual([[id, "the done when is wrong"]]);
    expect(store.get().pendingQ![PKEY]).toBeUndefined();
    expect(readKept(PKEY).queued).toEqual([]);
    expect(readKept(CHILD).queued.map((q) => q.id)).toEqual([id]); // the child's queue keeps it now
    expect(rows().filter((r) => r.includes("the done when is wrong"))).toHaveLength(1); // the same row in its chat, one
    // Rendered again (another store change): still one.
    await act(async () => store.set({ toast: "x" }));
    await flush();
    expect(store.get().sessions[CHILD].queued).toHaveLength(1);
    expect(store.get().sessions["hz/dun/d1"].queued).toEqual([]); // nothing to the owner's chat
  });

  it("a failed start keeps it, says why, and Retry starts it again", async () => {
    await open();
    say("the done when is wrong");
    await flush();
    await act(async () => starts[0].reject(new Error("this session runs 2 sub-agents (agents.max 2)")));
    await flush();
    expect(host.querySelector(".discErr")!.textContent).toContain("agents.max 2");
    expect(rows().at(-1)).toContain("the done when is wrong");
    const retry = [...host.querySelectorAll<HTMLButtonElement>(".discErr button")].find((b) => b.textContent === "Retry")!;
    await act(async () => retry.click());
    expect(starts).toHaveLength(2);
    has = n;
    await act(async () => starts[1].resolve({ agent: n, started: true }));
    await flush();
    expect(store.get().sessions[CHILD].queued.map((q) => q.text)).toEqual(["the done when is wrong"]);
  });

  it("a reload before it is delivered keeps it, and starts the discussion with it", async () => {
    await open();
    say("the done when is wrong");
    await flush();
    // The page goes: its state with it; this device kept the queue.
    act(() => root.unmount());
    store.set({ pendingQ: {} });
    root = createRoot(host);
    starts = [];
    await open();
    expect(looks).toBe(2); // looked up again: none yet
    expect(rows()).toEqual(["Brief · starting the discussion…", expect.stringContaining("the done when is wrong")]);
    expect(starts).toHaveLength(1); // started again with it, unasked
    has = n;
    await act(async () => starts[0].resolve({ agent: n, started: true }));
    await flush();
    expect(store.get().sessions[CHILD].queued.map((q) => q.text)).toEqual(["the done when is wrong"]);
  });
});
