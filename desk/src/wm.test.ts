import { describe, expect, it } from "vitest";
import { activate, close, commit, cycleTab, drag, empty, focus, focusDir, focusedTab, focusLast, fold, leafOf, lendZoom, leaves, leftmost, MIN_W, move, moveTab, open, place, placeTab, pxRects, rects, remember, resize, toggleZoom, view, type Layout } from "./wm";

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

  // Carl 2026-12-28: "when dealing with asks, and then clicking on a pane, it full screens the pane".
  it("a lent zoom (the queue's) stays on its tile: focus elsewhere or closing it puts the zoom before it back", () => {
    let l = lendZoom(mockup(), "perm");
    expect(l.zoom).toBe(leafOf(l, "perm")!.id); // a leaf id, not the window's
    expect(at(l)).toBe("perm");
    const off = activate(l, "chat");
    expect(off.zoom).toBeNull();
    expect(off.lent).toBeUndefined();
    expect(at(off)).toBe("chat");
    // The person had maximized: the queue's goes, theirs comes back (it follows the focus).
    l = lendZoom(toggleZoom(mockup()), "perm");
    expect(activate(l, "chat").zoom).toBe(leafOf(l, "chat")!.id);
    expect(close(l, "perm").zoom).toBe(close(l, "perm").focus);
    expect(close(lendZoom(mockup(), "perm"), "perm").zoom).toBeNull();
    // The person's Maximize/Restore on it makes the zoom theirs.
    l = toggleZoom(toggleZoom(lendZoom(mockup(), "perm")));
    expect(l.lent).toBeUndefined();
    expect(activate(l, "chat").zoom).toBe(leafOf(l, "chat")!.id);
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

// The minimum pane width and new-window placement (docs/decisions.md "A
// tile is at least 400 px wide").
describe("placement within the minimum", () => {
  const W = (w: number, h = 800) => ({ w, h });
  const cols = (l: Layout) => leaves(l.root).map((x) => x.tabs);
  const widths = (l: Layout, fit: { w: number; h: number }) => leaves(l.root).map((x) => Math.round(pxRects(l.root, fit).get(x.id)!.w));
  const openNew = (l: Layout, w: string, fit: { w: number; h: number }) => place(l, w, "new", fit).layout;

  it("puts a new window in a new leftmost column while one fits", () => {
    const fit = W(1672); // 1920 with the side bar open: 4 columns
    let l = open(empty, "a");
    for (const w of ["b", "c", "d"]) l = openNew(l, w, fit);
    expect(cols(l)).toEqual([["d"], ["c"], ["b"], ["a"]]);
    expect(Math.min(...widths(l, fit))).toBeGreaterThanOrEqual(MIN_W);
    expect(at(l)).toBe("d"); // focus on the new one
  });

  it("makes it the active tab of the leftmost tile when no column fits", () => {
    const fit = W(1192); // 1440 with the side bar open: 2 columns
    let l = open(empty, "a");
    l = openNew(l, "b", fit);
    const r = place(l, "c", "new", fit);
    expect(r.fell).toBe(false); // the as-built default: no toast
    expect(cols(r.layout)).toEqual([["b", "c"], ["a"]]);
    const left = leafOf(r.layout, "c")!;
    expect(left.tabs[left.active]).toBe("c");
    expect(r.layout.focus).toBe(left.id);
  });

  it("evens the columns when scaling them would not leave room", () => {
    const fit = W(1300);
    let l = open(empty, "a");
    l = openNew(l, "b", fit);
    // The person dragged b wide: a scaled share would leave a under the minimum.
    l = drag(l, l.root!.id, 0, 0.66, fit);
    l = openNew(l, "c", fit);
    expect(cols(l)).toEqual([["c"], ["b"], ["a"]]);
    expect(Math.min(...widths(l, fit))).toBeGreaterThanOrEqual(MIN_W);
  });

  it("refuses an explicit split with no room: a tab there, and fell says so", () => {
    const fit = W(700);
    const l = open(empty, "a");
    const r = place(l, "b", "right", fit);
    expect(r.fell).toBe(true);
    expect(cols(r.layout)).toEqual([["a", "b"]]);
    const down = place(l, "b", "down", W(1000, 400)); // two rows of 197 px
    expect(down.fell).toBe(true);
    const ok = place(l, "b", "right", W(900));
    expect(ok.fell).toBe(false);
    expect(cols(ok.layout)).toEqual([["a"], ["b"]]);
  });

  it("splits as before with no fit (tests, the phone's callers)", () => {
    expect(cols(open(open(empty, "a"), "b", "right"))).toEqual([["a"], ["b"]]);
    expect(cols(open(open(empty, "a"), "b", "new"))).toEqual([["b"], ["a"]]);
  });

  it("clamps a drag at the minimum", () => {
    const fit = W(1000);
    let l = open(empty, "a");
    l = open(l, "b", "right");
    l = drag(l, l.root!.id, 0, 0.1, fit);
    expect(widths(l, fit)[0]).toBe(MIN_W);
    l = drag(l, l.root!.id, 0, 0.95, fit);
    expect(widths(l, fit)[1]).toBe(MIN_W);
    // With no room for both, the gap stays where it is.
    const tight = W(700);
    const before = l;
    expect(drag(before, before.root!.id, 0, 0.2, tight)).toEqual(before);
  });

  it("refuses a resize past the minimum", () => {
    const fit = W(860);
    let l = open(empty, "a");
    l = open(l, "b", "right"); // focus b, both 427 px
    expect(resize(l, "h", 0.04, fit)).toBe(l);
    expect(resize(l, "h", 0.04)).not.toBe(l); // with no fit, as before
  });

  it("drops a tab on a split with no room as a tab of that tile", () => {
    const fit = W(1000);
    let l = open(empty, "a");
    l = open(l, "b", "right");
    l = open(l, "c", "tab"); // b | c in the right tile
    const right = leafOf(l, "b")!.id;
    const r = placeTab(l, "c", { kind: "split", pane: leafOf(l, "a")!.id, side: "right" }, fit);
    expect(r.fell).toBe(true);
    expect(cols(r.layout)).toEqual([["a", "c"], ["b"]]);
    const edge = placeTab(l, "c", { kind: "edge", side: "right" }, W(1400));
    expect(edge.fell).toBe(false);
    expect(Math.min(...widths(edge.layout, W(1400)))).toBeGreaterThanOrEqual(MIN_W);
    expect(leafOf(edge.layout, "b")!.id).toBe(right);
  });

  it("folds the narrowest columns into their left neighbour as the desk shrinks", () => {
    let l = open(empty, "a");
    for (const w of ["b", "c", "d"]) l = openNew(l, w, W(1672)); // d c b a
    const f3 = fold(l, W(1300)); // three fit
    expect(cols(f3)).toEqual([["d"], ["c"], ["b", "a"]]);
    const f1 = fold(l, W(600));
    expect(cols(f1)).toEqual([["d", "c", "b", "a"]]);
    expect(fold(f3, W(1300))).toBe(f3); // nothing to do: the same layout
    expect(fold(f3, W(1900))).toBe(f3); // fold itself only merges; view of the saved layout unfolds
  });

  it("folds the focused tile's tabs and keeps its tab active", () => {
    let l = open(empty, "a");
    l = openNew(l, "b", W(1000)); // b | a, focus b
    l = { ...l, focus: leafOf(l, "a")!.id };
    const f = fold(l, W(700));
    const leaf = leafOf(f, "a")!;
    expect(leaf.tabs).toEqual(["b", "a"]);
    expect(leaf.tabs[leaf.active]).toBe("a");
    expect(f.focus).toBe(leaf.id);
  });

  it("folds a tile too short into the one above", () => {
    let l = open(empty, "a");
    l = open(l, "b", "down");
    expect(cols(fold(l, W(800, 400)))).toEqual([["a", "b"]]);
  });

  it("keeps the edge move within the minimum", () => {
    let l = open(empty, "a");
    l = open(l, "b", "right");
    l = open(l, "c", "down"); // a | (b / c), focus c
    expect(move(l, "l", W(900))).toBe(l); // a column of its own would be under 400
    const m = move(l, "l", W(1400));
    expect(Math.min(...widths(m, W(1400)))).toBeGreaterThanOrEqual(MIN_W);
  });

  it("finds the leftmost tile", () => {
    let l = open(empty, "a");
    l = open(l, "b", "right");
    l = focusDir(l, "h");
    l = open(l, "c", "down"); // (a / c) | b
    expect(leftmost(l)!.tabs).toEqual(["a"]);
  });
});

describe("closing a tab", () => {
  it("activates its neighbour: the next one, else the one before", () => {
    let l = open(empty, "a");
    for (const w of ["b", "c", "d"]) l = open(l, w, "tab");
    const act = (l: Layout) => leafOf(l, "a")!.tabs[leafOf(l, "a")!.active];
    l = { ...l, root: { ...(l.root as any), active: 1 } }; // b
    l = close(l, "b");
    expect(act(l)).toBe("c");
    l = { ...l, root: { ...(l.root as any), active: 2 } }; // d, the last
    l = close(l, "d");
    expect(act(l)).toBe("c");
  });
});

// Folding draws the layout narrower without changing it (wm.view): the
// saved layout is what the person arranged.
describe("folding is only drawn", () => {
  const wide = { w: 1672, h: 800 };
  const narrow = { w: 1000, h: 800 };
  const cols = (l: Layout) => leaves(l.root).map((x) => x.tabs);
  const drawn = (l: Layout, f: { w: number; h: number }) => {
    const v = view(l, f);
    return { cols: cols(v), shows: leaves(v.root).map((x) => x.tabs[x.active]), focus: focusedTab(v) };
  };
  // d | c | b | a, as four new windows at 1920 make it.
  const four = () => {
    let l = open(empty, "a");
    for (const w of ["b", "c", "d"]) l = place(l, w, "new", wide).layout;
    return l;
  };

  it("restores the wide layout: wide, narrow, wide", () => {
    const l = remember(four(), narrow);
    expect(drawn(l, narrow).cols).toEqual([["d"], ["c", "b", "a"]]);
    expect(cols(l)).toEqual([["d"], ["c"], ["b"], ["a"]]); // the saved layout is untouched
    const back = remember(l, wide);
    expect(view(back, wide)).toBe(back);
    expect(cols(back)).toEqual([["d"], ["c"], ["b"], ["a"]]);
    expect(back.shown).toBeUndefined();
  });

  it("keeps a picked tab shown in a folded tile when the focus leaves it", () => {
    let l = four(); // focus d
    l = remember(activate(l, "a"), narrow); // a's own tile is folded into c's
    expect(drawn(l, narrow).shows).toEqual(["d", "a"]);
    expect(drawn(l, narrow).focus).toBe("a");
    l = remember(focusDir(l, "h", narrow), narrow);
    expect(drawn(l, narrow).focus).toBe("d");
    expect(drawn(l, narrow).shows).toEqual(["d", "a"]); // still a
    l = remember(cycleTab(focusDir(l, "l", narrow), 1, narrow), narrow);
    expect(drawn(l, narrow).shows).toEqual(["d", "c"]); // the drawn tabs cycle: a, then c
    expect(focusedTab(l)).toBe("c");
    // Wide again: every window in its own tile, a still active in its own.
    expect(cols(remember(l, wide))).toEqual([["d"], ["c"], ["b"], ["a"]]);
  });

  it("keeps a close or a tab drop made while narrow", () => {
    let l = remember(four(), narrow);
    l = remember(close(l, "b"), narrow);
    const c = leafOf(l, "c")!.id;
    l = remember(moveTab(l, "a", { kind: "pane", pane: leafOf(l, "d")!.id, index: 1 }), narrow);
    expect(cols(l)).toEqual([["d", "a"], ["c"]]); // saved: b gone, a moved
    expect(leafOf(l, "c")!.id).toBe(c);
    expect(drawn(l, narrow).shows[0]).toBe("a");
    expect(cols(remember(l, wide))).toEqual([["d", "a"], ["c"]]);
  });

  it("makes what is drawn the person's on a split, drag or move", () => {
    let l = remember(four(), narrow);
    const r = place(l, "e", "right", narrow); // the drawn d | c,b,a; d splits
    expect(r.fell).toBe(true); // 1000 px holds no third column
    l = commit(l, narrow);
    expect(cols(l)).toEqual([["d"], ["c", "b", "a"]]);
    expect(commit(l, narrow)).toBe(l); // nothing folded now
    l = drag(l, l.root!.id, 0, 0.55, narrow);
    expect(cols(remember(l, wide))).toEqual([["d"], ["c", "b", "a"]]); // it stays as arranged
  });

  it("puts a new window in the leftmost drawn tile while folded, and keeps the saved tiles", () => {
    let l = remember(four(), narrow);
    l = remember(place(l, "e", "new", narrow).layout, narrow);
    expect(cols(l)).toEqual([["d", "e"], ["c"], ["b"], ["a"]]);
    expect(drawn(l, narrow).cols[0]).toEqual(["d", "e"]);
    expect(drawn(l, narrow).focus).toBe("e");
    expect(cols(remember(l, wide))).toEqual([["d", "e"], ["c"], ["b"], ["a"]]);
  });

  it("names the focused tab a folded tile shows", () => {
    let l = remember(activate(four(), "b"), narrow);
    l = remember(focus(l, leafOf(l, "c")!.id), narrow);
    expect(focusedTab(l)).toBe("b");
  });
});
