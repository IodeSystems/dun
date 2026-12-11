// Where a tab dragged on the desk would land (Carl 2026-12-11: "Dragging a
// tab should be able to move the tab to another window or out of a
// window"; docs/dun-acp.md "Dragging tabs"). Pure: the drag (TabDrag.tsx)
// measures the desk and asks here, and wm.moveTab makes the move.

import type * as wm from "../wm";

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** A tile as it is on the screen: its tab strip, its body, its tabs in order. */
export interface Pane {
  id: string;
  strip: Rect;
  body: Rect;
  tabs: { id: string; r: Rect }[];
}

export interface Geom {
  view: { w: number; h: number }; // the browser window's page
  desk: Rect; // where tiles are (main)
  panes: Pane[];
  pop: Rect | null; // the "own window" zone shown while dragging
  tiles: number; // the layout's tiles (a zoomed desk shows one of them)
}

/** What the drag shows and, dropped, does. */
export interface Hit {
  target: wm.Target | "popout" | null; // null: dropped here it changes nothing
  shade: Rect | null; // the place it would take
  caret: Rect | null; // an insertion mark between tabs
}

export const SPLIT = 0.25; // a body's edges, as a share of it: split there
export const DESK_EDGE = 24; // px inside the desk's left, right and bottom edges: a tile along the whole edge
export const DESK_TOP = 10; // the top's band is thinner: tab strips start just below it
export const EDGE_SHARE = 0.3; // as wm's

const inside = (r: Rect, x: number, y: number) => x >= r.x && x < r.x + r.w && y >= r.y && y < r.y + r.h;

/** r, cut to what of it is inside c along x. */
function clip(r: Rect, c: Rect): Rect {
  const x = Math.min(Math.max(r.x, c.x), c.x + c.w);
  const right = Math.min(Math.max(r.x + r.w, c.x), c.x + c.w);
  return { ...r, x, w: right - x };
}

const none: Hit ={ target: null, shade: null, caret: null };

/** The half (or the band) of r on one side. */
export function sideOf(r: Rect, side: wm.Side, share = 0.5): Rect {
  switch (side) {
    case "left":
      return { x: r.x, y: r.y, w: r.w * share, h: r.h };
    case "right":
      return { x: r.x + r.w * (1 - share), y: r.y, w: r.w * share, h: r.h };
    case "top":
      return { x: r.x, y: r.y, w: r.w, h: r.h * share };
    case "bottom":
      return { x: r.x, y: r.y + r.h * (1 - share), w: r.w, h: r.h * share };
  }
}

/**
 * Where window `win` (a tab of tile `from`) lands if dropped at x, y:
 * outside the page or on the pop zone, its own browser window; a tab
 * strip, before the tab under the pointer's half; the desk's outer band,
 * a tile along that edge; a tile's body, its edges (a quarter) split it,
 * its middle adds the tab there. What would change nothing is no target.
 */
export function hitTest(g: Geom, x: number, y: number, win: string, from: string): Hit {
  if (x < 0 || y < 0 || x >= g.view.w || y >= g.view.h) return { target: "popout", shade: null, caret: null };
  if (g.pop && inside(g.pop, x, y)) return { target: "popout", shade: g.pop, caret: null };
  const self = g.panes.find((p) => p.id === from);
  const alone = !!self && self.tabs.length === 1;
  const edge = (side: wm.Side): Hit => {
    // The desk's only tab is the whole desk already.
    if (alone && g.tiles === 1) return none;
    return { target: { kind: "edge", side }, shade: sideOf(g.desk, side, EDGE_SHARE), caret: null };
  };
  const d = g.desk;
  if (inside(d, x, y) && y < d.y + DESK_TOP) return edge("top");
  for (const p of g.panes) {
    if (!inside(p.strip, x, y)) continue;
    // The tabs as seen: a long one runs past the strip's end, hidden.
    const seen = p.tabs.map((t) => clip(t.r, p.strip));
    let index = seen.findIndex((r) => x < r.x + r.w / 2);
    if (index < 0) index = p.tabs.length;
    if (p.id === from) {
      const i = p.tabs.findIndex((t) => t.id === win);
      if (index === i || index === i + 1) return none;
    }
    const before = seen[index];
    const after = seen[index - 1];
    const cx = before ? before.x - 1 : after ? after.x + after.w + 1 : p.strip.x + 6;
    const top = before ?? after;
    return { target: { kind: "pane", pane: p.id, index }, shade: null, caret: { x: cx - 1, y: top ? top.y : p.strip.y + 4, w: 3, h: top ? top.h : p.strip.h - 8 } };
  }
  if (inside(d, x, y)) {
    if (x < d.x + DESK_EDGE) return edge("left");
    if (x >= d.x + d.w - DESK_EDGE) return edge("right");
    if (y >= d.y + d.h - DESK_EDGE) return edge("bottom");
  }
  for (const p of g.panes) {
    const b = p.body;
    if (!inside(b, x, y)) continue;
    const fx = (x - b.x) / b.w;
    const fy = (y - b.y) / b.h;
    const near: [wm.Side, number][] = [
      ["left", fx],
      ["right", 1 - fx],
      ["top", fy],
      ["bottom", 1 - fy],
    ];
    const [side, dist] = near.reduce((a, c) => (c[1] < a[1] ? c : a));
    if (dist < SPLIT) {
      if (p.id === from && alone) return none;
      return { target: { kind: "split", pane: p.id, side }, shade: sideOf(b, side), caret: null };
    }
    if (p.id === from) return none;
    return { target: { kind: "pane", pane: p.id, index: p.tabs.length }, shade: b, caret: null };
  }
  return none;
}
