// @vitest-environment happy-dom
// The debug panel's action id (debug.toggle), and where it is bound today:
// the keyboard mode's `d` (keys.ts) and Ctrl K's row. A keymap change moves
// the binding, not the action.

import { describe, expect, it } from "vitest";
import * as keys from "../keys";
import * as store from "../store";
import { runAction } from "./actions";

const key = (k: string, ctrlKey = false) => new KeyboardEvent("keydown", { key: k, ctrlKey, bubbles: true, cancelable: true });

describe("the debug panel's action", () => {
  it("debug.toggle opens the panel's window and closes it again", () => {
    store.set({ phone: false, mode: null });
    runAction("debug.toggle");
    expect(store.get().wins[store.DEBUG_WIN]?.kind).toBe("debug");
    runAction("debug.toggle");
    expect(store.get().wins[store.DEBUG_WIN]).toBeUndefined();
    runAction("debug.open");
    runAction("debug.open");
    expect(store.get().wins[store.DEBUG_WIN]?.kind).toBe("debug");
    runAction("debug.toggle");
  });
  it("is the keyboard mode's d (Ctrl K twice), which keeps the mode: d again closes it", () => {
    store.set({ phone: false, mode: null });
    keys.onKeyDown(key("k", true));
    keys.onKeyDown(key("k", true));
    expect(store.get().mode).not.toBeNull();
    keys.onKeyDown(key("d"));
    expect(store.get().wins[store.DEBUG_WIN]?.kind).toBe("debug");
    expect(store.get().mode).not.toBeNull();
    keys.onKeyDown(key("d"));
    expect(store.get().wins[store.DEBUG_WIN]).toBeUndefined();
    store.set({ mode: null });
  });
  it("is typing outside the keyboard mode", () => {
    store.set({ phone: false, mode: null });
    keys.onKeyDown(key("d"));
    expect(store.get().wins[store.DEBUG_WIN]).toBeUndefined();
  });
  it("d is in the keyboard mode's hints, and used by nothing else there", () => {
    expect(keys.windowHints.some(([k, d]) => k === "d" && d === "debug panel")).toBe(true);
    expect(keys.windowHints.filter(([k]) => k.split(/[ /]+/).includes("d")).length).toBe(1);
  });
});
