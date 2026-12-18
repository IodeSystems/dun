// @vitest-environment happy-dom
// Stop's two layers (Carl 2026-12-17; tiles/StopAsk.tsx): Stop asks the
// gateway what runs under the session; nothing, and it stops the turn at
// once; something, and it asks inline, Stop agent left, Stop all · N right
// with the breakdown and what it ends. Stop all is the gateway's
// stop_all; the line it sends is a note in the conversation. ⌘↵ / Ctrl+↵
// stops the turn alone, as before.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "./SessionTile";
import { stopEnds, stopWords } from "./StopAsk";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
let key: string;
let sent: [string, any][];
let down: any;

const note = (update: any) => ({ method: "session/update", params: { sessionId: "s1", update } });

function setUp() {
  let s: Session = applyNotes(newSession("s1", "fake", "/w", "box"), [note({ sessionUpdate: "user_message_chunk", content: { type: "text", text: "start" } })], 0);
  s = { ...s, working: true };
  key = s.key;
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  act(() => root.render(<SessionTile skey={key} />));
}

const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => await Promise.resolve());
};
const stopBtn = () => host.querySelector<HTMLButtonElement>('button[aria-label="Stop"]')!;
const ask = () => host.querySelector<HTMLElement>('[role="group"][aria-label="Stop"]');
const btn = (el: ParentNode, text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === text)!;
const cancels = () => sent.filter((x) => x[0] === "session/cancel");

beforeEach(() => {
  sent = [];
  down = { count: 0, agents: 0, commands: 0, calls: 0, tasks: 0, items: [] };
  store.setConnForTest("box", "fake", {
    state: "open",
    request: async (m: string, p: any) => {
      sent.push([m, p]);
      if (m === "_dunacp/session/downstream") return down;
      if (m === "_dunacp/session/stop_all") {
        store.handleNotifyForTest("box", "fake", "_dunacp/session_stopped", { sessionId: "s1", message: "Stopped: the turn, 2 sub-agents and 3 commands." });
        return { turn: true };
      }
      return {} as any;
    },
    notify: (m: string, p: any) => void sent.push([m, p]),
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

describe("the words", () => {
  it("count each kind and say what Stop all does to it", () => {
    const d = { count: 6, agents: 2, commands: 3, calls: 1, tasks: 0 };
    expect(stopWords(d)).toBe("2 sub-agents, 3 commands and 1 tool call");
    expect(stopEnds(d)).toBe("stops the sub-agents, kills the commands and ends the tool call");
    expect(stopWords({ count: 1, agents: 0, commands: 0, calls: 0, tasks: 1 })).toBe("1 task");
  });
});

describe("Stop", () => {
  it("with nothing downstream, stops the turn and asks nothing", async () => {
    setUp();
    act(() => stopBtn().click());
    await flush();
    expect(sent[0]).toEqual(["_dunacp/session/downstream", { sessionId: "s1" }]);
    expect(ask()).toBeNull();
    expect(cancels()).toEqual([["session/cancel", { sessionId: "s1", _meta: { "dun/stopTurn": true } }]]);
  });

  it("with something downstream, asks: Stop agent left, Stop all · N right, with the breakdown", async () => {
    down = { count: 6, agents: 2, commands: 3, calls: 1, tasks: 0, items: [] };
    setUp();
    act(() => stopBtn().click());
    await flush();
    const g = ask()!;
    expect(g).not.toBeNull();
    expect(g.textContent).toContain("2 sub-agents, 3 commands and 1 tool call");
    expect(g.textContent).toContain("Stop all also stops the sub-agents, kills the commands and ends the tool call");
    const bs = [...g.querySelectorAll("button")].map((b) => b.textContent);
    expect(bs).toEqual(["Stop agent", "Stop all · 6"]);
    expect(document.activeElement?.textContent).toBe("Stop agent"); // not the destructive one by accident
    expect(cancels()).toEqual([]);
    act(() => btn(g, "Stop agent").click());
    expect(cancels().length).toBe(1);
    expect(ask()).toBeNull();
  });

  it("Stop all sends the gateway's stop_all, and its line is in the conversation", async () => {
    down = { count: 5, agents: 2, commands: 3, calls: 0, tasks: 0, items: [] };
    setUp();
    act(() => stopBtn().click());
    await flush();
    act(() => btn(ask()!, "Stop all · 5").click());
    await flush();
    expect(sent.filter((x) => x[0] === "_dunacp/session/stop_all")).toEqual([["_dunacp/session/stop_all", { sessionId: "s1" }]]);
    expect(cancels()).toEqual([]); // the gateway stops the turn
    expect(ask()).toBeNull();
    const items = store.get().sessions[key].items;
    expect(items[items.length - 1]).toEqual({ kind: "note", text: "Stopped: the turn, 2 sub-agents and 3 commands." });
  });

  it("Escape closes the ask, and ⌘↵ / Ctrl+↵ stops the turn alone", async () => {
    down = { count: 1, agents: 0, commands: 1, calls: 0, tasks: 0, items: [] };
    setUp();
    act(() => stopBtn().click());
    await flush();
    act(() => ask()!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(ask()).toBeNull();
    const ta = host.querySelector("textarea")!;
    act(() => ta.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, metaKey: true, bubbles: true })));
    await flush();
    expect(cancels().length).toBe(1);
    expect(sent.filter((x) => x[0] === "_dunacp/session/downstream").length).toBe(1); // the shortcut asks nothing
  });
});
