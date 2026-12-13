// @vitest-environment happy-dom
// A tile with many tabs (TabStrip.tsx, tabstrip.ts): the "+N" list puts
// the waiting tabs first, has a filter past eight, picks a tab, and carries
// an amber dot when a tab out of view waits.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import { TabOverflow } from "./TabStrip";
import { FILTER_AT, hiddenTabs, overflowRows, scrollTo, type TabRow } from "./tabstrip";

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

  it("finds the tabs out of view", () => {
    const boxes = [0, 1, 2, 3].map((i) => ({ id: "t" + i, left: i * 100, right: i * 100 + 90 }));
    expect(hiddenTabs(boxes, 100, 300)).toEqual(["t0", "t3"]);
  });

  it("scrolls as little as it can to show a tab", () => {
    expect(scrollTo(0, 300, 50, 140)).toBe(0);
    expect(scrollTo(0, 300, 400, 490)).toBe(190);
    expect(scrollTo(500, 300, 100, 190)).toBe(100);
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
