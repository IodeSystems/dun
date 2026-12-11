import { describe, expect, it } from "vitest";
import { hitTest, type Geom, type Pane } from "./tabdrag";

// Two tiles side by side in a 1000x600 desk at (200, 0): A with tabs a1 a2
// a3, B with b1. The pop zone is the side bar, 0..200.
function pane(id: string, x: number, tabs: string[]): Pane {
  return {
    id,
    strip: { x, y: 4, w: 500, h: 34 },
    body: { x, y: 38, w: 500, h: 562 },
    tabs: tabs.map((t, i) => ({ id: t, r: { x: x + 6 + i * 100, y: 8, w: 96, h: 28 } })),
  };
}
const g: Geom = {
  view: { w: 1200, h: 600 },
  desk: { x: 200, y: 0, w: 1000, h: 600 },
  panes: [pane("A", 200, ["a1", "a2", "a3"]), pane("B", 700, ["b1"])],
  pop: { x: 0, y: 0, w: 200, h: 600 },
  tiles: 2,
};

describe("where a dragged tab lands", () => {
  it("outside the page, or on the pop zone, is its own window", () => {
    expect(hitTest(g, -5, 300, "a1", "A").target).toBe("popout");
    expect(hitTest(g, 600, 700, "a1", "A").target).toBe("popout");
    expect(hitTest(g, 100, 300, "a1", "A").target).toBe("popout");
  });

  it("on a tab strip, before the tab whose half it is in", () => {
    expect(hitTest(g, 720, 20, "a1", "A").target).toEqual({ kind: "pane", pane: "B", index: 0 });
    expect(hitTest(g, 790, 20, "a1", "A").target).toEqual({ kind: "pane", pane: "B", index: 1 });
    expect(hitTest(g, 1100, 20, "a1", "A").target).toEqual({ kind: "pane", pane: "B", index: 1 }); // the strip's empty end
    expect(hitTest(g, 790, 20, "a1", "A").caret).not.toBeNull();
  });

  it("a tab running past its strip's end counts by what of it is seen", () => {
    const wide: Geom = { ...g, panes: [g.panes[0], { ...g.panes[1], tabs: [{ id: "b1", r: { x: 706, y: 8, w: 900, h: 28 } }] }] };
    expect(hitTest(wide, 1100, 20, "a1", "A").target).toEqual({ kind: "pane", pane: "B", index: 1 });
    expect(hitTest(wide, 800, 20, "a1", "A").target).toEqual({ kind: "pane", pane: "B", index: 0 });
  });

  it("reorders in its own strip; beside itself is no move", () => {
    expect(hitTest(g, 480, 20, "a1", "A").target).toEqual({ kind: "pane", pane: "A", index: 3 });
    expect(hitTest(g, 210, 20, "a3", "A").target).toEqual({ kind: "pane", pane: "A", index: 0 });
    expect(hitTest(g, 230, 20, "a1", "A").target).toBeNull(); // before itself
    expect(hitTest(g, 290, 20, "a1", "A").target).toBeNull(); // after itself
  });

  it("a body's edges split it, its middle adds the tab", () => {
    expect(hitTest(g, 720 + 30, 300, "a1", "A").target).toEqual({ kind: "split", pane: "B", side: "left" });
    expect(hitTest(g, 1150, 300, "a1", "A").target).toEqual({ kind: "split", pane: "B", side: "right" });
    expect(hitTest(g, 950, 60, "a1", "A").target).toEqual({ kind: "split", pane: "B", side: "top" });
    expect(hitTest(g, 950, 540, "a1", "A").target).toEqual({ kind: "split", pane: "B", side: "bottom" });
    const mid = hitTest(g, 950, 320, "a1", "A");
    expect(mid.target).toEqual({ kind: "pane", pane: "B", index: 1 });
    expect(mid.shade).toEqual(g.panes[1].body);
    expect(hitTest(g, 950, 540, "a1", "A").shade).toEqual({ x: 700, y: 38 + 281, w: 500, h: 281 });
  });

  it("its own body: edges split it when it has other tabs; the middle is no move", () => {
    expect(hitTest(g, 450, 320, "a1", "A").target).toBeNull();
    expect(hitTest(g, 450, 560, "a1", "A").target).toEqual({ kind: "split", pane: "A", side: "bottom" });
    expect(hitTest(g, 950, 560, "b1", "B").target).toBeNull(); // b1 alone in B
  });

  it("the desk's outer band is a tile along the whole edge", () => {
    expect(hitTest(g, 210, 300, "a1", "A").target).toEqual({ kind: "edge", side: "left" });
    expect(hitTest(g, 1190, 300, "a1", "A").target).toEqual({ kind: "edge", side: "right" });
    expect(hitTest(g, 600, 590, "a1", "A").target).toEqual({ kind: "edge", side: "bottom" });
    expect(hitTest(g, 600, 3, "a1", "A").target).toEqual({ kind: "edge", side: "top" });
    expect(hitTest(g, 600, 3, "a1", "A").shade).toEqual({ x: 200, y: 0, w: 1000, h: 180 });
    const one: Geom = { ...g, panes: [pane("A", 200, ["a1"])], tiles: 1 };
    expect(hitTest(one, 210, 300, "a1", "A").target).toBeNull(); // the desk's only tab
  });
});
