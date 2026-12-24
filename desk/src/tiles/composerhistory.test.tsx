// @vitest-environment happy-dom
// Up and Down in the message box (history.ts): Up at the end of a one-line text walks
// back through the sent messages, Down comes back to what was typed, and
// a keystroke ends the walk (aw4: "hitting up and down to navigate message
// history ... think fish").

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { remember } from "./history";
import { SessionTile } from "./SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  localStorage.clear();
  store.setConnForTest("box", "fake", { state: "open", request: async () => ({}) as any });
  const s = applyNotes(newSession("s1", "fake", "/w", "box"), [], 0);
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const box = () => host.querySelector<HTMLTextAreaElement>("textarea.cInput, form textarea")!;
const key = (k: string) => act(() => void box().dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true })));
const type = (v: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), v);
    box().setSelectionRange(v.length, v.length);
    box().dispatchEvent(new Event("input", { bubbles: true }));
  });

describe("the message box's history", () => {
  it("walks the sent messages with Up and Down, narrowed by what was typed", () => {
    ["run the tests", "fix the build", "run make"].forEach(remember);
    act(() => root.render(<SessionTile skey={Object.keys(store.get().sessions)[0]} />));
    expect(box()).toBeTruthy();
    key("ArrowUp");
    expect(box().value).toBe("run make");
    key("ArrowUp");
    expect(box().value).toBe("fix the build");
    key("ArrowDown");
    key("ArrowDown");
    expect(box().value).toBe(""); // back to what was typed
    type("run");
    key("ArrowUp");
    expect(box().value).toBe("run make");
    key("ArrowUp");
    expect(box().value).toBe("run the tests");
    type("run the tests now"); // a keystroke ends the walk
    key("ArrowDown");
    expect(box().value).toBe("run the tests now");
  });

  it("leaves Up to the caret below a draft's first line", () => {
    remember("line one\nline two, and sent"); // it would match the draft
    act(() => root.render(<SessionTile skey={Object.keys(store.get().sessions)[0]} />));
    type("line one\nline two");
    key("ArrowUp");
    expect(box().value).toBe("line one\nline two");
  });
});

it("moves the caret, not the history, when it is not at the end", () => {
  remember("fix the build");
  act(() => root.render(<SessionTile skey={Object.keys(store.get().sessions)[0]} />));
  type("fix");
  act(() => box().setSelectionRange(1, 1));
  key("ArrowUp");
  expect(box().value).toBe("fix");
  act(() => box().setSelectionRange(3, 3));
  key("ArrowUp");
  expect(box().value).toBe("fix the build"); // from the end it walks
  act(() => box().setSelectionRange(2, 2));
  key("ArrowDown");
  expect(box().value).toBe("fix the build"); // mid-walk, off the end: the caret moves
});

describe("the message box's size", () => {
  it("grows with the text and scrolls only past half the window", () => {
    let h = 120;
    const d = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollHeight");
    Object.defineProperty(HTMLTextAreaElement.prototype, "scrollHeight", { configurable: true, get: () => h });
    try {
      Object.defineProperty(window, "innerHeight", { configurable: true, value: 1000 });
      act(() => root.render(<SessionTile skey={Object.keys(store.get().sessions)[0]} />));
      type("a few lines");
      expect(box().style.height).toBe("120px");
      expect(box().style.overflowY).toBe("hidden"); // it fits: no scroll bar
      h = 900;
      type("a few lines, and many more");
      expect(box().style.height).toBe("500px");
      expect(box().style.overflowY).toBe("auto");
    } finally {
      delete (HTMLTextAreaElement.prototype as any).scrollHeight;
      if (d) Object.defineProperty(HTMLElement.prototype, "scrollHeight", d);
    }
  });
});
