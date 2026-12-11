import { describe, expect, it } from "vitest";
import { close, drag, empty, focusDir, focusLast, leafOf, leaves, move, open, rects, resize, toggleZoom, type Layout } from "./wm";

// hosts | chat | (perm / stack), as in the mockup.
function mockup(): Layout {
  let l = open(empty, "hosts");
  l = open(l, "chat", "right");
  l = open(l, "perm", "right");
  l = open(l, "stack", "down");
  return l;
}
const at = (l: Layout) => leaves(l.root).find((x) => x.id === l.focus)!.tabs[0];

describe("tiling", () => {
  it("splits into the mockup's layout", () => {
    const l = mockup();
    expect(leaves(l.root).map((x) => x.tabs[0])).toEqual(["hosts", "chat", "perm", "stack"]);
    const r = rects(l.root);
    const total = [...r.values()].reduce((a, b) => a + b.w * b.h, 0);
    expect(total).toBeCloseTo(1);
  });

  it("moves focus by geometry", () => {
    let l = mockup(); // focus: stack
    expect(at(l)).toBe("stack");
    l = focusDir(l, "k");
    expect(at(l)).toBe("perm");
    l = focusDir(l, "h");
    expect(at(l)).toBe("chat");
    l = focusDir(l, "h");
    expect(at(l)).toBe("hosts");
    l = focusDir(l, "h"); // the edge
    expect(at(l)).toBe("hosts");
    l = focusDir(l, "l");
    expect(at(l)).toBe("chat");
    l = focusLast(l);
    expect(at(l)).toBe("hosts");
  });

  it("moves a tile by swapping, keeping the focus on it", () => {
    let l = focusDir(mockup(), "k"); // perm
    l = move(l, "h");
    expect(leaves(l.root).map((x) => x.tabs[0])).toEqual(["hosts", "perm", "chat", "stack"]);
    expect(at(l)).toBe("perm");
    l = move(l, "h");
    expect(leaves(l.root).map((x) => x.tabs[0])).toEqual(["perm", "hosts", "chat", "stack"]);
    expect(at(l)).toBe("perm");
  });

  it("moves a tile at the edge out along the desk's edge", () => {
    let l = mockup(); // stack, bottom right
    l = move(l, "j");
    const r = rects(l.root);
    const stack = leafOf(l, "stack")!;
    expect(r.get(stack.id)!.y + r.get(stack.id)!.h).toBeCloseTo(1);
    expect(r.get(stack.id)!.w).toBeCloseTo(1); // the whole bottom edge
    expect(leaves(l.root)).toHaveLength(4);
    expect(at(l)).toBe("stack");
  });

  it("closes, giving the space and focus to a neighbour", () => {
    let l = focusDir(mockup(), "k"); // perm
    l = close(l, "perm");
    expect(leaves(l.root).map((x) => x.tabs[0])).toEqual(["hosts", "chat", "stack"]);
    expect(at(l)).toBe("stack"); // the tile focused before
    const r = rects(l.root);
    expect(r.get(leafOf(l, "stack")!.id)!.h).toBeCloseTo(1);
  });

  it("stacks tabs and closes one", () => {
    let l = open(mockup(), "browser");
    const leaf = leafOf(l, "browser")!;
    expect(leaf.tabs).toEqual(["stack", "browser"]);
    expect(leaf.active).toBe(1);
    l = close(l, "browser");
    expect(leafOf(l, "stack")!.tabs).toEqual(["stack"]);
    expect(leaves(l.root)).toHaveLength(4);
  });

  it("resizes within limits", () => {
    let l = focusDir(focusDir(mockup(), "k"), "h"); // chat
    const before = rects(l.root).get(l.focus!)!.w;
    l = resize(l, "l");
    expect(rects(l.root).get(l.focus!)!.w).toBeGreaterThan(before);
    for (let i = 0; i < 50; i++) l = resize(l, "h");
    expect(rects(l.root).get(l.focus!)!.w).toBeGreaterThan(0.01);
  });

  it("drags a gap", () => {
    let l = mockup();
    const root = l.root!;
    if (root.t !== "split") throw new Error("want a split");
    l = drag(l, root.id, 0, 0.2);
    const r = l.root as typeof root;
    expect(r.sizes[0]).toBeCloseTo(0.2);
    expect(r.sizes.reduce((a, b) => a + b)).toBeCloseTo(1);
  });

  it("zooms the focused tile, and focus moves keep the zoom", () => {
    let l = toggleZoom(mockup());
    expect(l.zoom).toBe(l.focus);
    l = focusDir(l, "k");
    expect(l.zoom).toBe(l.focus);
    l = toggleZoom(l);
    expect(l.zoom).toBeNull();
  });
});
