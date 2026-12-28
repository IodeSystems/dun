// @vitest-environment happy-dom
// A sub-agent's chat (child.ts, ChildTile.tsx): its view asked of the owner
// session's agent, its history and entries drawn as a session's rows, its
// title line, a message to it, and the opener (store.openAgent).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import * as child from "./child";
import { ChildTile } from "./ChildTile";
import { setLoggedForTest } from "../recent";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
let sent: { method: string; params: any }[];
const owner = newSession("s1", "fake", "/w/dun", "box");

function setDesk(phone = false) {
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [owner.key]: owner }, wins: {}, layout: wm.empty, phone, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
}

beforeEach(() => {
  localStorage.clear();
  child.resetForTest();
  sent = [];
  store.setConnForTest("box", "fake", {
    state: "open",
    request: async (method: string, params: any) => {
      sent.push({ method, params });
      return { status: "sent" } as any;
    },
  } as any);
  setDesk();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const win = { id: "agent:x", kind: "agent" as const, host: "box", agent: "fake", sessionId: "s1", cwd: "/w/dun", child: 2 };
const note = (p: any) => act(() => store.handleNotifyForTest("box", "fake", "_dun/agent", { sessionId: "s1", agent: 2, ...p }));
const flush = () => act(async () => {});

describe("childTitle", () => {
  it("is the spawning call's line, else the brief's first line, else the number", () => {
    expect(child.childTitle({ title: "Fix the flaky tests", prompt: "long brief" }, 2)).toBe("Fix the flaky tests");
    expect(child.childTitle({ prompt: "Fix the tests\nmore" }, 2)).toBe("Fix the tests");
    expect(child.childTitle(undefined, 2)).toBe("Sub-agent 2");
  });
});

describe("the child's conversation", () => {
  it("drops a note for a child no window keeps", () => {
    note({ history: true, prompt: "x", updates: [] });
    expect(child.viewOf(child.childKey(owner.key, 2))).toBeUndefined();
  });

  it("takes its history afresh, then its entries, then a tell's answer", () => {
    const key = child.childKey(owner.key, 2);
    child.want(key, win);
    const msg = (t: string) => ({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: t } });
    note({ history: true, prompt: "fix it", updates: [{ sessionUpdate: "user_message_chunk", content: { type: "text", text: "fix it" } }] });
    note({ updates: [msg("done")] });
    expect(child.viewOf(key)!.s.items.map((i) => i.kind)).toEqual(["user", "agent"]);
    note({ history: true, prompt: "fix it", updates: [msg("again")] }); // opened again: no doubles
    expect(child.viewOf(key)!.s.items).toHaveLength(1);
    note({ told: "Told agent #2." });
    expect(child.viewOf(key)!.told).toBe("Told agent #2.");
    expect(child.viewOf(key)!.loaded).toBe(true);
  });
});

describe("ChildTile", () => {
  it("opens the view, shows the title and rows, sends a message, and leaves", async () => {
    act(() => root.render(<ChildTile win={win} />));
    await flush();
    expect(sent).toContainEqual({ method: "_dun/agent/view", params: { sessionId: "s1", agent: 2 } });
    note({
      history: true,
      prompt: "Fix the tests\nall of them",
      title: "Fix the flaky tests",
      updates: [{ sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Looking at the runner" } }],
    });
    expect(host.querySelector(".childHead")!.textContent).toContain("Fix the flaky tests");
    expect(host.textContent).toContain("Looking at the runner");

    const box = host.querySelector("textarea")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, "also lint");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => void box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    await flush();
    expect(sent).toContainEqual({ method: "_dun/agent/tell", params: { sessionId: "s1", agent: 2, text: "also lint" } });
    expect(box.value).toBe("");

    act(() => root.unmount());
    await flush();
    expect(sent.at(-1)).toEqual({ method: "_dun/agent/leave", params: { sessionId: "s1", agent: 2 } });
    root = createRoot(host);
  });

  it("says an open question of its owner's, with the way to it", () => {
    store.set((st) => ({ sessions: { ...st.sessions, [owner.key]: { ...owner, ask: { rid: "1", method: "session/request_permission", params: { toolCall: { title: "Run rm -rf build" } } } as any } } }));
    act(() => root.render(<ChildTile win={win} />));
    expect(host.textContent).toContain("Its owner session asks: Run rm -rf build");
    expect([...host.querySelectorAll("button")].some((b) => b.textContent === "Answer it there")).toBe(true);
  });
});

describe("store.openAgent", () => {
  it("names a child by its own session id: its owner's and its number", () => {
    expect(store.agentId("s1", "child 2")).toBe("s1.2");
    expect(store.agentId("s1", "main")).toBe("s1");
    expect(store.agentId("s1")).toBe("s1");
  });

  it("opens a child's own session once, and the owner's session", () => {
    expect(store.openAgent("box", "s1.2")).toBe(true);
    const wins = () => Object.values(store.get().wins);
    expect(wins()).toEqual([expect.objectContaining({ kind: "session", host: "box", agent: "fake", sessionId: "s1.2" })]);
    expect(store.openAgent("box", "s1.2")).toBe(true);
    expect(wins()).toHaveLength(1);
    expect(store.openAgent("box", "s1")).toBe(true);
    expect(wins().map((w) => (w.kind === "session" ? w.sessionId : "")).sort()).toEqual(["s1", "s1.2"]);
  });

  it("reads an address, and the old <owner>#<n>", () => {
    expect(store.parseAddress("dun#3.5@hz")).toEqual({ agent: undefined, session: "3.5", host: "hz", parent: "3", sub: 5 });
    expect(store.parseAddress("20261217-010203#2")).toMatchObject({ session: "20261217-010203.2", parent: "20261217-010203", sub: 2 });
    expect(store.parseAddress("claude#abc")).toEqual({ agent: "claude", session: "abc", host: undefined });
    expect(store.openAgent("box", "s1#2")).toBe(false); // "s1" is no session id dund makes: an agent's name
    expect(store.openAgent("box", "dun#s1.2@box")).toBe(true);
    expect(Object.values(store.get().wins)).toEqual([expect.objectContaining({ kind: "session", sessionId: "s1.2" })]);
  });

  it("opens a tab on the phone", () => {
    setDesk(true);
    store.openAgent("box", "s1.3");
    const id = Object.keys(store.get().wins)[0];
    expect(wm.leafOf(store.get().layout, id)).toBeTruthy();
  });

  it("says so for a session it does not know", () => {
    expect(store.openAgent("box", "nope#1")).toBe(false);
    expect(store.get().toast).toContain("not on this desk");
    expect(store.openAgent("box", "20261228-1.4")).toBe(false);
    expect(store.get().toast).toBe("Sub-agent 4 is not on this desk: neither it nor its parent session is on box's lists.");
  });

  it("opens a sub-agent by its own row on its host's list, its parent not on the desk", () => {
    setLoggedForTest("box", [{ host: "box", agent: "dun", sessionId: "20261228-1.4", parent: "20261228-1", cwd: "/w/wt", updated: "2026-12-28T00:00:00Z", size: 1, live: false, dund: true }]);
    expect(store.openAgent("box", "20261228-1.4", "tab")).toBe(true);
    expect(Object.values(store.get().wins)).toEqual([expect.objectContaining({ kind: "session", agent: "dun", sessionId: "20261228-1.4", cwd: "/w/wt" })]);
    setLoggedForTest("box", []);
  });
});
