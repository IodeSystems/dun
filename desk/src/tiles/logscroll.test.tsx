// @vitest-environment happy-dom
// The log's two ways through it (SessionTile): scrolled up, a ↓ button
// goes back to the newest and says how many came since; at the top, an
// older page loads, and again after it lands (Carl 2026-12-15: "Scrolling
// to the top doesn't load previous messages ... a clickable shortcut
// indicator for navigating to the bottom").

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "./SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

// IntersectionObserver, by hand: each one made, and its callback.
const observers: { cb: IntersectionObserverCallback; on: boolean }[] = [];
class FakeIO {
  r: { cb: IntersectionObserverCallback; on: boolean };
  constructor(cb: IntersectionObserverCallback) {
    this.r = { cb, on: true };
    observers.push(this.r);
  }
  observe() {}
  disconnect() {
    this.r.on = false;
  }
}
(globalThis as any).IntersectionObserver = FakeIO;
const topInView = () => {
  const io = observers.filter((o) => o.on).at(-1)!;
  act(() => io.cb([{ isIntersecting: true, boundingClientRect: { bottom: 20 } } as any], io as any));
};

const msgs = (n: number, from = 0) =>
  Array.from({ length: n }, (_, i) => [
    { method: "session/update", params: { update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: `q${from + i}` } } } },
    { method: "session/update", params: { update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: `a${from + i}` } } } },
  ]).flat();

let host: HTMLDivElement;
let root: Root;
let windows: any[];
let skey: string;
beforeEach(() => {
  observers.length = 0;
  windows = [];
  store.setConnForTest("box", "fake", {
    state: "open",
    request: async (method: string, p: any) => {
      if (method === "_dun/session_window") {
        windows.push(p);
        return { entries: msgs(2, 100 + windows.length * 2), first: p.before - 4, hasOlder: true };
      }
      return {};
    },
  } as any);
  const s = { ...applyNotes(newSession("s1", "fake", "/w", "box"), msgs(3), 0), firstSeq: 50, hasOlder: true };
  skey = s.key;
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root.render(<SessionTile skey={skey} />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const log = () => host.querySelector<HTMLDivElement>(".log")!;
const jump = () => host.querySelector<HTMLButtonElement>('button[aria-label="Jump to the latest"]');
const scrollTo = (top: number) =>
  act(() => {
    log().scrollTop = top;
    log().dispatchEvent(new Event("scroll"));
  });

describe("the log", () => {
  it("shows ↓ once scrolled up, with what came since, and goes back to the newest", () => {
    expect(jump()).toBeNull();
    scrollTo(-600); // column-reverse: up is negative
    expect(jump()).toBeTruthy();
    expect(jump()!.textContent).toBe("↓");
    act(() => {
      const st = store.get();
      store.set({ sessions: { ...st.sessions, [skey]: applyNotes(st.sessions[skey], msgs(1, 9), 0) } });
    });
    expect(jump()!.textContent).toBe("2 new↓"); // a question and its answer
    const to = vi.fn();
    log().scrollTo = to as any;
    act(() => jump()!.click());
    expect(to).toHaveBeenCalledWith({ top: 0, behavior: "smooth" });
    expect(jump()).toBeNull();
    scrollTo(-10); // at the bottom: none
    expect(jump()).toBeNull();
  });

  it("loads an older page at the top, and the next one while the top stays in view", async () => {
    topInView();
    await act(async () => {});
    expect(windows.length).toBe(1);
    expect(windows[0]).toMatchObject({ sessionId: "s1", before: 50 });
    // The page landed and the view was put back; the top is still on
    // screen: a new observer, and the next page.
    topInView();
    await act(async () => {});
    expect(windows.length).toBe(2);
    expect(windows[1].before).toBe(46);
  });
});
