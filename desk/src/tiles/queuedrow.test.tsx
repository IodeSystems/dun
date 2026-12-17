// @vitest-environment happy-dom
// A message sent while a turn runs is the person's message in the
// conversation, last, in queue order, with a quiet mark; delivering it
// moves no row (aw4 i_1ma0bq0788hb7pfv8ka46z: "Queued messages render
// UNDER the composer? (when they send they move to the right place)").

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import { steeredNotes, type Queued } from "../queue";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "./SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
let calls: string[];
let key: string;

const note = (update: any) => ({ method: "session/update", params: { sessionId: "s1", update } });

function setUp(queued: Queued[], working = true) {
  let s: Session = applyNotes(newSession("s1", "fake", "/w", "box"), [note({ sessionUpdate: "user_message_chunk", content: { type: "text", text: "start" } }), note({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: "on it" } })], 0);
  s = { ...s, working, queued };
  key = s.key;
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  act(() => root.render(<SessionTile skey={key} />));
}

const sess = () => store.get().sessions[key];
const update = (f: (s: Session) => Session) => act(() => store.set({ sessions: { ...store.get().sessions, [key]: f(sess()) } }));
// The log is column-reverse: its children run newest first.
const rows = () => [...host.querySelectorAll<HTMLElement>(".log .msg")].reverse();
const texts = () => rows().map((r) => r.firstChild?.textContent ?? "");
const qrow = (text: string) => rows().find((r) => r.classList.contains("queued") && r.textContent!.includes(text))!;

beforeEach(() => {
  localStorage.clear();
  calls = [];
  store.setConnForTest("box", "fake", {
    state: "open",
    request: async (m: string) => {
      calls.push(m);
      return {} as any;
    },
    notify: (m: string) => void calls.push(m),
  } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const q1: Queued = { id: "q-1", text: "first", atts: [], state: "steered" };
const q2: Queued = { id: "q-2", text: "second", atts: [], state: "queued" };

describe("a queued message", () => {
  it("is the person's message after the last item, in queue order, with its state", () => {
    setUp([q1, q2]);
    expect(host.querySelector(".qList")).toBeNull();
    expect(texts()).toEqual(["start", "on it", "first", "second"]);
    const a = qrow("first");
    const b = qrow("second");
    expect(a.classList.contains("user")).toBe(true);
    expect(a.querySelector(".qState")!.textContent).toBe("queued");
    expect(b.querySelector(".qState")!.textContent).toBe("next turn");
    expect(b.querySelector(".qMark")!.getAttribute("title")).toMatch(/next prompt/);
  });

  it("keeps its row when the agent has it, and only its mark goes", () => {
    setUp([q1, q2]);
    const a = qrow("first");
    update((s) => applyNotes(s, steeredNotes(s.id, [{ type: "text", text: "first" }], q1.id)));
    expect(sess().queued.map((q) => q.id)).toEqual(["q-2"]);
    expect(texts()).toEqual(["start", "on it", "first", "second"]);
    const now = rows()[2];
    expect(now).toBe(a); // the same node
    expect(now.classList.contains("queued")).toBe(false);
    expect(now.querySelector(".qState")).toBeNull();
    expect(now.querySelector(".steerMark")!.textContent).toBe("sent during the turn");
  });

  it("keeps its row when it is sent as the next prompt", async () => {
    setUp([q2], false);
    const b = qrow("second");
    await act(async () => store.send(key, "third"));
    expect(texts()).toEqual(["start", "on it", "second", "third"]);
    expect(rows()[2]).toBe(b);
    expect(b.classList.contains("queued")).toBe(false);
    expect(calls).toContain("session/prompt");
  });

  it("stays last while the agent's reply streams", () => {
    setUp([q1, q2]);
    update((s) => applyNotes(s, [note({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: " still" } }), note({ sessionUpdate: "tool_call", toolCallId: "t1", title: "ls", status: "pending" }), note({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: "more" } })]));
    const t = texts();
    expect(t.slice(-2)).toEqual(["first", "second"]);
    expect(t).toContain("more");
  });

  it("is taken back with ×, and sent now with now", () => {
    setUp([q1, q2]);
    expect(qrow("first").querySelector(".qX")).toBeNull(); // the agent has it and takes no unsteer
    act(() => qrow("second").querySelector<HTMLButtonElement>(".qX")!.click());
    expect(sess().queued.map((q) => q.id)).toEqual(["q-1"]);
    expect(texts()).toEqual(["start", "on it", "first"]);
    act(() => qrow("first").querySelector<HTMLButtonElement>(".qNow")!.click());
    expect(calls).toContain("session/cancel");
    expect(sess().stopping).toBe(true);
    expect(qrow("first").querySelector(".qNow")).toBeNull(); // stopping: nothing more to do now
  });
});
