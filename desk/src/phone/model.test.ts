import { describe, expect, it } from "vitest";
import * as wm from "../wm";
import { afterClose, cards, focusedOf, popBack, step, syncMru, visit } from "./model";

describe("syncMru", () => {
  it("puts the focused window first and keeps the rest in order", () => {
    expect(syncMru(["a", "b", "c"], ["a", "b", "c"], "c")).toEqual(["c", "a", "b"]);
  });
  it("drops windows that are gone", () => {
    expect(syncMru(["a", "b", "c"], ["a", "c"], "a")).toEqual(["a", "c"]);
  });
  it("appends windows it has not seen, a desk saved before the order was", () => {
    expect(syncMru([], ["a", "b", "c"], "b")).toEqual(["b", "a", "c"]);
  });
  it("a new focused window comes first", () => {
    expect(syncMru(["a", "b"], ["a", "b", "n"], "n")).toEqual(["n", "a", "b"]);
  });
  it("returns the same array when nothing changes", () => {
    const m = ["a", "b"];
    expect(syncMru(m, ["b", "a"], "a")).toBe(m);
  });
  it("ignores a focus on a window it does not know", () => {
    expect(syncMru(["a"], ["a"], "zz")).toEqual(["a"]);
  });
});

describe("back", () => {
  const open = (w: string) => w !== "gone";
  it("goes to the window last left, then the one before", () => {
    let h = visit([], "hosts", "s1");
    h = visit(h, "s1", "s2");
    let b = popBack(h, ["s2", "s1", "hosts"], "s2", open);
    expect(b.to).toBe("s1");
    b = popBack(b.hist, ["s1", "s2", "hosts"], "s1", open);
    expect(b.to).toBe("hosts");
  });
  it("skips windows closed since, and the current one", () => {
    const b = popBack(["a", "gone", "c"], ["c", "a"], "c", open);
    expect(b).toEqual({ hist: [], to: "a" });
  });
  it("with an empty stack goes to the next most recent window", () => {
    expect(popBack([], ["a", "b"], "a", open).to).toBe("b");
    expect(popBack([], ["a"], "a", open).to).toBeUndefined();
  });
  it("closes a peek it lands on, shows a window that was already open", () => {
    const open = (w: string) => w !== "gone";
    const peek = (w: string) => w === "p1";
    let h = visit([], "s1", "p1");
    h = visit(h, "p1", "s2");
    // Back from s2 lands on p1, a peek: it is closed, not shown.
    let b = popBack(h, ["s2", "p1", "s1"], "s2", open, peek);
    expect(b).toEqual({ hist: ["s1"], closes: "p1" });
    // Back again lands on s1, not a peek: it is shown.
    b = popBack(b.hist, ["s1"], "s2", open, peek);
    expect(b).toEqual({ hist: [], to: "s1" });
  });
  it("keeps one entry per window", () => {
    expect(visit(["a", "b"], "a", "c")).toEqual(["b", "a"]);
    expect(visit(["a"], "a", "a")).toEqual(["a"]);
    expect(visit(["a"], undefined, "b")).toEqual(["a"]);
  });
  it("the recents order is not changed by Back", () => {
    // s2 left by Back is still the second most recent: a swipe along the bar returns to it.
    expect(syncMru(["s2", "s1", "hosts"], ["s2", "s1", "hosts"], "s1")).toEqual(["s1", "s2", "hosts"]);
  });
});

describe("closing", () => {
  it("closing the current window shows the next most recent", () => {
    expect(afterClose(["a", "b", "c"], "a")).toBe("b");
  });
  it("closing another keeps the current", () => {
    expect(afterClose(["a", "b", "c"], "c")).toBe("a");
  });
  it("closing the last leaves nothing", () => {
    expect(afterClose(["a"], "a")).toBeUndefined();
  });
  it("the store's order follows a close through syncMru", () => {
    const mru = ["a", "b", "c"];
    const next = afterClose(mru, "a")!;
    expect(syncMru(mru, ["b", "c"], next)).toEqual(["b", "c"]);
  });
});

describe("quick switch", () => {
  it("steps to older and newer windows and stops at the ends", () => {
    expect(step(0, 3, 1)).toBe(1);
    expect(step(2, 3, 1)).toBe(2);
    expect(step(1, 3, -1)).toBe(0);
    expect(step(0, 3, -1)).toBe(0);
    expect(step(0, 0, 1)).toBe(0);
  });
});

describe("cards", () => {
  it("are oldest first, the current window last", () => {
    expect(cards(["c", "b", "a"])).toEqual(["a", "b", "c"]);
  });
});

describe("focusedOf", () => {
  it("is the focused tile's active tab", () => {
    let l = wm.open(wm.empty, "a");
    l = wm.open(l, "b", "tab");
    expect(focusedOf(l)).toBe("b");
    l = wm.open(l, "c", "right");
    expect(focusedOf(l)).toBe("c");
    expect(focusedOf(wm.empty)).toBeUndefined();
  });
});
