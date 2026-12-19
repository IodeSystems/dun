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

// A windowed load's replay (internal/acpgw/window.go): the newest window's
// entries as session/update notifications, and the note that says the
// window's seq range, sent before the load's answer.
const windowNotes = (n: number, from: number) =>
  msgs(n, from).map((e) => ({ ...e, params: { ...e.params, sessionId: "s1" } }));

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
      if (method === "session/load") {
        // The windowed load's answer: the newest window's replay, then the
        // seq-range note, then the info (window.go: the note goes before
        // the load's answer).
        for (const n of windowNotes(5, 41)) store.handleNotifyForTest("box", "fake", n.method, n.params);
        store.handleNotifyForTest("box", "fake", "_dunacp/window", { sessionId: "s1", first: 41, last: 50, hasOlder: true });
        return {};
      }
      if (method === "_dun/session_window") {
        windows.push(p);
        // The page's items land above the view: in a browser the log
        // shifts under the person; happy-dom has no layout to shift it, so
        // the shift is set here and SessionTile's restore (the anchor taken
        // when "older" was asked for, put back on pageLanded) must undo it.
        log().scrollTop = 0;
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

  it("sending while scrolled up goes back to the newest (aw4 i_1ma5cn4z63c0g8zeccvr6x)", async () => {
    scrollTo(-600);
    expect(jump()).toBeTruthy();
    const to = vi.fn();
    log().scrollTo = to as any;
    const box = host.querySelector<HTMLTextAreaElement>("textarea")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, "next question");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      box.closest("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(to).toHaveBeenCalledWith({ top: 0, behavior: "auto" });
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

  it("a windowed load pages older entries at the top, keeping the view", async () => {
    // The session arrives through a windowed load, not built by hand: the
    // connection drops and comes back, the desk reattaches the session its
    // window shows (session/load with _dun/window), and the gateway answers
    // with the newest window and its seq range (window.go).
    const wa: store.Win = { id: "wa", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s1", cwd: "/w" };
    const st = store.get();
    act(() => {
      store.set({
        sessions: { ...st.sessions, [skey]: newSession("s1", "fake", "/w", "box") },
        wins: { ...st.wins, wa },
        layout: wm.open(wm.empty, "wa"),
      });
      store.connStateForTest("box", "fake", "closed");
      store.connStateForTest("box", "fake", "open");
    });
    await act(async () => {}); // the session/load and its window land
    const s = store.get().sessions[skey];
    expect(s.firstSeq).toBe(41); // the windowed load's seq range, folded from its note
    expect(s.hasOlder).toBe(true);
    expect(s.items.length).toBe(10); // the newest window's five questions and answers
    expect(s.connected).toBe(true);

    scrollTo(-600); // the person scrolls up
    topInView(); // the log's top sentinel comes into view
    await act(async () => {}); // the older page is asked for and lands
    expect(windows.length).toBe(1);
    expect(windows[0]).toMatchObject({ sessionId: "s1", before: 41 }); // paged from the window load's first seq
    expect(store.get().sessions[skey].items.length).toBe(14); // the page folded above
    expect(log().scrollTop).toBe(-600); // the view kept where it was while the page landed
  });
});
