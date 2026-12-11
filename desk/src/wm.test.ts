import { describe, expect, it } from "vitest";
import { close, drag, empty, focusDir, focusLast, leafOf, leaves, move, moveTab, open, rects, resize, toggleZoom, type Layout } from "./wm";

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

describe("moveTab (a dragged tab)", () => {
  // hosts | chat | (perm / stack), with b and c as tabs beside stack.
  function tabs(): Layout {
    let l = open(mockup(), "b");
    return open(l, "c");
  }
  const tabsOf = (l: Layout, w: string) => leafOf(l, w)!.tabs;
  const r = (l: Layout, w: string) => rects(l.root).get(leafOf(l, w)!.id)!;

  it("reorders within a tile, counting positions in the tabs as they are", () => {
    let l = tabs(); // stack b c
    const id = leafOf(l, "c")!.id;
    l = moveTab(l, "c", { kind: "pane", pane: id, index: 0 });
    expect(tabsOf(l, "c")).toEqual(["c", "stack", "b"]);
    expect(leafOf(l, "c")!.active).toBe(0);
    l = moveTab(l, "c", { kind: "pane", pane: id, index: 3 }); // after the last
    expect(tabsOf(l, "c")).toEqual(["stack", "b", "c"]);
    l = moveTab(l, "stack", { kind: "pane", pane: id, index: 2 }); // between b and c
    expect(tabsOf(l, "c")).toEqual(["b", "stack", "c"]);
    expect(leafOf(l, "c")!.active).toBe(1);
  });

  it("dropped where it is, changes nothing", () => {
    const l = tabs();
    const id = leafOf(l, "b")!.id;
    expect(moveTab(l, "b", { kind: "pane", pane: id, index: 1 })).toBe(l); // before itself
    expect(moveTab(l, "b", { kind: "pane", pane: id, index: 2 })).toBe(l); // after itself
  });

  it("moves into another tile's tabs at a position, focus following", () => {
    let l = tabs();
    const chat = leafOf(l, "chat")!.id;
    l = moveTab(l, "b", { kind: "pane", pane: chat, index: 0 });
    expect(tabsOf(l, "chat")).toEqual(["b", "chat"]);
    expect(tabsOf(l, "stack")).toEqual(["stack", "c"]);
    expect(l.focus).toBe(chat);
    expect(leafOf(l, "b")!.active).toBe(0);
    expect(leaves(l.root)).toHaveLength(4);
    // An index past the end is the end.
    l = moveTab(l, "c", { kind: "pane", pane: chat, index: 99 });
    expect(tabsOf(l, "chat")).toEqual(["b", "chat", "c"]);
    expect(leafOf(l, "stack")!.active).toBe(0);
  });

  it("moving the last tab out of a tile removes the tile, as close does", () => {
    let l = mockup(); // focus: stack
    const hosts = leafOf(l, "hosts")!.id;
    l = moveTab(l, "perm", { kind: "pane", pane: hosts, index: 1 });
    expect(leaves(l.root).map((x) => x.tabs)).toEqual([["hosts", "perm"], ["chat"], ["stack"]]);
    expect(r(l, "stack").h).toBeCloseTo(1); // stack took perm's space
    expect(l.focus).toBe(hosts);
    expect(l.last).toBe(leafOf(l, "stack")!.id);
    expect(rects(l.root).size).toBe(3);
  });

  it("splits a tile by each side, the tab in the new half", () => {
    for (const [side, dx, dy] of [
      ["left", -1, 0],
      ["right", 1, 0],
      ["top", 0, -1],
      ["bottom", 0, 1],
    ] as const) {
      const l0 = tabs();
      const chat = leafOf(l0, "chat")!.id;
      const before = rects(l0.root).get(chat)!;
      const l = moveTab(l0, "b", { kind: "split", pane: chat, side });
      expect(tabsOf(l, "b")).toEqual(["b"]);
      expect(tabsOf(l, "stack")).toEqual(["stack", "c"]);
      expect(leaves(l.root)).toHaveLength(5);
      expect(l.focus).toBe(leafOf(l, "b")!.id);
      const nb = r(l, "b");
      const nc = r(l, "chat");
      // The two halves share the tile's place.
      expect(nb.w * nb.h + nc.w * nc.h).toBeCloseTo(before.w * before.h);
      expect(Math.sign(nb.x - nc.x)).toBe(dx);
      expect(Math.sign(nb.y - nc.y)).toBe(dy);
    }
  });

  it("splits its own tile when it has other tabs; alone in it, there is nothing to split", () => {
    let l = tabs();
    const stack = leafOf(l, "stack")!.id;
    l = moveTab(l, "c", { kind: "split", pane: stack, side: "bottom" });
    expect(tabsOf(l, "stack")).toEqual(["stack", "b"]);
    expect(tabsOf(l, "c")).toEqual(["c"]);
    expect(r(l, "c").y).toBeGreaterThan(r(l, "stack").y);
    const perm = mockup();
    expect(moveTab(perm, "perm", { kind: "split", pane: leafOf(perm, "perm")!.id, side: "left" })).toBe(perm);
  });

  it("puts it along each of the desk's edges, full height or width", () => {
    for (const side of ["left", "right", "top", "bottom"] as const) {
      const l = moveTab(tabs(), "b", { kind: "edge", side });
      const nb = r(l, "b");
      if (side === "left" || side === "right") expect(nb.h).toBeCloseTo(1);
      else expect(nb.w).toBeCloseTo(1);
      if (side === "left") expect(nb.x).toBeCloseTo(0);
      if (side === "right") expect(nb.x + nb.w).toBeCloseTo(1);
      if (side === "top") expect(nb.y).toBeCloseTo(0);
      if (side === "bottom") expect(nb.y + nb.h).toBeCloseTo(1);
      expect(leaves(l.root)).toHaveLength(5);
      expect(l.focus).toBe(leafOf(l, "b")!.id);
    }
    // A tile's only tab, to an edge: its tile goes from where it was.
    const l = moveTab(mockup(), "chat", { kind: "edge", side: "bottom" });
    expect(leaves(l.root)).toHaveLength(4);
    expect(r(l, "chat").w).toBeCloseTo(1);
  });

  it("does nothing for what is not there, or a lone tab to an edge", () => {
    const l = tabs();
    expect(moveTab(l, "nope", { kind: "edge", side: "left" })).toBe(l);
    expect(moveTab(l, "b", { kind: "pane", pane: "nope", index: 0 })).toBe(l);
    expect(moveTab(l, "b", { kind: "split", pane: "nope", side: "top" })).toBe(l);
    expect(moveTab(l, "b", { kind: "pane", pane: leafOf(l, "chat")!.id, index: NaN })).toBe(l);
    const one = open(empty, "only");
    expect(moveTab(one, "only", { kind: "edge", side: "right" })).toBe(one);
    expect(moveTab(empty, "x", { kind: "edge", side: "right" })).toBe(empty);
  });

  it("ends a zoom", () => {
    const l = toggleZoom(tabs());
    expect(moveTab(l, "b", { kind: "edge", side: "top" }).zoom).toBeNull();
  });
});
