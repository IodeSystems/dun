// @vitest-environment happy-dom
// A tile with many tabs (TabStrip.tsx, tabstrip.ts): the strip shows whole
// tabs only, holding the active one; the "+N" list puts
// the waiting tabs first, has a filter past eight, picks a tab, and carries
// an amber dot when a tab out of view waits.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import { TabOverflow } from "./TabStrip";
import { FILTER_AT, overflowRows, tabWindow, type TabRow } from "./tabstrip";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const many = (n: number, waiting: number[] = []): TabRow[] =>
  Array.from({ length: n }, (_, i) => ({ id: "w" + i, title: "session " + i, dot: waiting.includes(i) ? "waiting" : "idle" }));

describe("tabstrip", () => {
  it("lists the waiting first, each in the strip's order", () => {
    const rows = overflowRows(many(5, [3, 1]));
    expect(rows.map((r) => r.id)).toEqual(["w1", "w3", "w0", "w2", "w4"]);
  });

  it("filters by title, any case", () => {
    expect(overflowRows(many(25), "SESSION 2").map((r) => r.id)).toEqual(["w2", "w20", "w21", "w22", "w23", "w24"]);
    expect(overflowRows(many(3), "  ").length).toBe(3);
  });

  // Ten tabs of 90 px with 10 px between: tab k is [100k, 100k+90].
  const boxes = Array.from({ length: 10 }, (_, k) => ({ left: k * 100, right: k * 100 + 90 }));
  const shown = (r: { start: number; end: number }) => [r.start, r.end];

  it("shows every tab when all fit", () => {
    expect(shown(tabWindow(boxes, 990, 3, 50))).toEqual([0, 9]);
  });

  it("shows only whole tabs, leaving room for +N", () => {
    // 400 px less 50 for +N: tabs 0..2 (290 px) fit whole; tab 3 would end at 390.
    expect(shown(tabWindow(boxes, 400, 0, 50))).toEqual([0, 2]);
    expect(shown(tabWindow(boxes, 441, 0, 50))).toEqual([0, 3]);
  });

  it("moves the run as little as it can to hold the active tab", () => {
    expect(shown(tabWindow(boxes, 400, 0, 50, 5))).toEqual([3, 5]);
    expect(shown(tabWindow(boxes, 400, 4, 50, 1))).toEqual([1, 3]);
    expect(shown(tabWindow(boxes, 400, 1, 50, 2))).toEqual([1, 3]); // already in: stays
  });

  it("leaves no empty room at the end", () => {
    expect(shown(tabWindow(boxes, 400, 9, 50))).toEqual([7, 9]);
  });

  it("shows a tab wider than the strip alone", () => {
    const wide = [{ left: 0, right: 90 }, { left: 100, right: 700 }, { left: 710, right: 800 }];
    expect(shown(tabWindow(wide, 400, 0, 50, 1))).toEqual([1, 1]);
  });
});

describe("the +N list", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });
  const btn = () => host.querySelector<HTMLButtonElement>(".tabMoreBtn")!;

  it("carries an amber dot only when a tab out of view waits", () => {
    const rows = many(22, [20]);
    act(() => root.render(<TabOverflow rows={rows} hidden={["w19", "w20", "w21"]} active="w0" />));
    expect(btn().textContent).toBe("+3");
    expect(btn().querySelector(".dot.waiting")).toBeTruthy();
    act(() => root.render(<TabOverflow rows={rows} hidden={["w21"]} active="w0" />));
    expect(btn().querySelector(".dot.waiting")).toBeNull();
  });

  it("lists every tab, waiting first, filters past eight, and picks one", () => {
    const focus = vi.spyOn(store, "focusWin").mockImplementation(() => {});
    const rows = many(22, [7]);
    act(() => root.render(<TabOverflow rows={rows} hidden={["w21"]} active="w0" />));
    act(() => btn().click());
    const names = () => [...host.querySelectorAll(".tabMenuRow .tabName")].map((e) => e.textContent);
    expect(names().length).toBe(22);
    expect(names()[0]).toBe("session 7");
    expect(rows.length).toBeGreaterThan(FILTER_AT);
    const input = host.querySelector<HTMLInputElement>(".tabFilter")!;
    expect(document.activeElement).toBe(input);
    act(() => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      set.call(input, "session 13");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(names()).toEqual(["session 13"]);
    act(() => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    expect(focus).toHaveBeenCalledWith("w13");
    expect(host.querySelector(".tabMenu")).toBeNull();
  });

  it("has no filter box with few tabs", () => {
    act(() => root.render(<TabOverflow rows={many(5)} hidden={["w4"]} active="w0" />));
    act(() => btn().click());
    expect(host.querySelector(".tabFilter")).toBeNull();
  });
});
