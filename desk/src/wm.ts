// The desk's tiling: a tree of splits, as in i3 or sway, whose leaves are
// tiles holding tabs. Every operation is a pure function from one Layout to
// the next, so the desk can store, undo and test it.

export type Dir = "h" | "j" | "k" | "l"; // left, down, up, right

export interface Leaf {
  t: "leaf";
  id: string;
  tabs: string[]; // window ids
  active: number;
}

export interface Split {
  t: "split";
  id: string;
  dir: "row" | "col";
  sizes: number[]; // fractions, summing to 1
  kids: Node[];
}

export type Node = Leaf | Split;

export interface Layout {
  root: Node | null;
  focus: string | null; // a leaf id
  last: string | null; // the leaf focused before, for Tab
  zoom: string | null; // a leaf id
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

const MIN = 0.06; // the smallest share a tile can be resized to

let seq = 0;
export const newId = (p: string) => `${p}${Date.now().toString(36)}${(seq++).toString(36)}`;

export const empty: Layout = { root: null, focus: null, last: null, zoom: null };

export function leaves(n: Node | null): Leaf[] {
  if (!n) return [];
  return n.t === "leaf" ? [n] : n.kids.flatMap(leaves);
}

export function findLeaf(l: Layout, id: string | null): Leaf | undefined {
  return leaves(l.root).find((x) => x.id === id);
}

/** The leaf holding window w. */
export function leafOf(l: Layout, w: string): Leaf | undefined {
  return leaves(l.root).find((x) => x.tabs.includes(w));
}

export function rects(n: Node | null, r: Rect = { x: 0, y: 0, w: 1, h: 1 }, out = new Map<string, Rect>()) {
  if (!n) return out;
  if (n.t === "leaf") {
    out.set(n.id, r);
    return out;
  }
  let off = 0;
  n.kids.forEach((k, i) => {
    const s = n.sizes[i];
    const kr = n.dir === "row" ? { x: r.x + off * r.w, y: r.y, w: s * r.w, h: r.h } : { x: r.x, y: r.y + off * r.h, w: r.w, h: s * r.h };
    off += s;
    rects(k, kr, out);
  });
  return out;
}

/** The leaf next to `from` in direction d, by geometry; null at the edge. */
export function neighbor(l: Layout, from: string, d: Dir): string | null {
  const rs = rects(l.root);
  const f = rs.get(from);
  if (!f) return null;
  const eps = 1e-6;
  let best: { id: string; gap: number; overlap: number; center: number } | null = null;
  for (const [id, r] of rs) {
    if (id === from) continue;
    let gap: number, overlap: number;
    if (d === "l" || d === "h") {
      gap = d === "l" ? r.x - (f.x + f.w) : f.x - (r.x + r.w);
      overlap = Math.min(f.y + f.h, r.y + r.h) - Math.max(f.y, r.y);
    } else {
      gap = d === "j" ? r.y - (f.y + f.h) : f.y - (r.y + r.h);
      overlap = Math.min(f.x + f.w, r.x + r.w) - Math.max(f.x, r.x);
    }
    if (gap < -eps || overlap <= eps) continue;
    // Prefer the nearest; then the one most beside us; then the one whose
    // middle is nearest ours (so focus does not jump to a far corner).
    const fc = d === "l" || d === "h" ? f.y + f.h / 2 : f.x + f.w / 2;
    const rc = d === "l" || d === "h" ? r.y + r.h / 2 : r.x + r.w / 2;
    const cand = { id, gap, overlap, center: Math.abs(fc - rc) };
    if (
      !best ||
      cand.gap < best.gap - eps ||
      (Math.abs(cand.gap - best.gap) <= eps && (cand.overlap > best.overlap + eps || (Math.abs(cand.overlap - best.overlap) <= eps && cand.center < best.center)))
    )
      best = cand;
  }
  return best?.id ?? null;
}

export function focus(l: Layout, id: string | null): Layout {
  if (!id || id === l.focus || !findLeaf(l, id)) return l;
  return { ...l, focus: id, last: l.focus, zoom: l.zoom ? id : null };
}

export function focusDir(l: Layout, d: Dir): Layout {
  return l.focus ? focus(l, neighbor(l, l.focus, d)) : l;
}

export function focusLast(l: Layout): Layout {
  return l.last && findLeaf(l, l.last) ? focus(l, l.last) : l;
}

// Children first, so f may replace a leaf with a split holding it.
function mapNode(n: Node, f: (n: Node) => Node): Node {
  if (n.t === "split") return f({ ...n, kids: n.kids.map((k) => mapNode(k, f)) });
  return f(n);
}

/** Collapse splits of one child and splits inside a split of the same direction. */
export function normalize(n: Node | null): Node | null {
  if (!n || n.t === "leaf") return n;
  let kids: Node[] = [];
  let sizes: number[] = [];
  n.kids.forEach((k, i) => {
    const nk = normalize(k);
    if (!nk) return;
    if (nk.t === "split" && nk.dir === n.dir) {
      nk.kids.forEach((kk, j) => {
        kids.push(kk);
        sizes.push(n.sizes[i] * nk.sizes[j]);
      });
    } else {
      kids.push(nk);
      sizes.push(n.sizes[i]);
    }
  });
  if (kids.length === 0) return null;
  if (kids.length === 1) return kids[0];
  const sum = sizes.reduce((a, b) => a + b, 0);
  sizes = sizes.map((s) => s / sum);
  return { ...n, kids, sizes };
}

/** Removes leaf id from the tree (its siblings take its space). */
function remove(n: Node | null, id: string): Node | null {
  if (!n) return n;
  if (n.t === "leaf") return n.id === id ? null : n;
  const kids: Node[] = [];
  const sizes: number[] = [];
  n.kids.forEach((k, i) => {
    const nk = remove(k, id);
    if (nk) {
      kids.push(nk);
      sizes.push(n.sizes[i]);
    }
  });
  return normalize({ ...n, kids, sizes });
}

/** Opens window w: as a tab of the focused tile, or in a new split of it. */
export function open(l: Layout, w: string, how: "tab" | "right" | "down" = "tab"): Layout {
  const fresh: Leaf = { t: "leaf", id: newId("t"), tabs: [w], active: 0 };
  if (!l.root || !l.focus) return { ...l, root: fresh, focus: fresh.id, last: l.focus, zoom: null };
  if (how === "tab") {
    const root = mapNode(l.root, (n) => (n.t === "leaf" && n.id === l.focus ? { ...n, tabs: [...n.tabs, w], active: n.tabs.length } : n));
    return { ...l, root };
  }
  const dir = how === "right" ? "row" : "col";
  const root = mapNode(l.root, (n) =>
    n.t === "leaf" && n.id === l.focus ? { t: "split", id: newId("s"), dir, sizes: [0.5, 0.5], kids: [n, fresh] } : n,
  );
  return { ...l, root: normalize(root), focus: fresh.id, last: l.focus, zoom: null };
}

/** Closes window w; a tile left with no tabs goes, and focus moves to a neighbour. */
export function close(l: Layout, w: string): Layout {
  const leaf = leafOf(l, w);
  if (!leaf) return l;
  if (leaf.tabs.length > 1) {
    const root = mapNode(l.root!, (n) => {
      if (n.t !== "leaf" || n.id !== leaf.id) return n;
      const i = n.tabs.indexOf(w);
      const tabs = n.tabs.filter((x) => x !== w);
      const active = Math.min(i <= n.active ? Math.max(0, n.active - (i < n.active ? 1 : 0)) : n.active, tabs.length - 1);
      return { ...n, tabs, active };
    });
    return { ...l, root };
  }
  const next = neighbor(l, leaf.id, "h") ?? neighbor(l, leaf.id, "l") ?? neighbor(l, leaf.id, "k") ?? neighbor(l, leaf.id, "j");
  const root = remove(l.root, leaf.id);
  const f = l.focus === leaf.id ? (l.last && l.last !== leaf.id && findLeaf({ ...l, root }, l.last) ? l.last : next) : l.focus;
  return { root, focus: root ? f : null, last: null, zoom: l.zoom === leaf.id ? null : l.zoom };
}

export function activate(l: Layout, w: string): Layout {
  const leaf = leafOf(l, w);
  if (!leaf) return l;
  const root = mapNode(l.root!, (n) => (n.t === "leaf" && n.id === leaf.id ? { ...n, active: n.tabs.indexOf(w) } : n));
  return focus({ ...l, root }, leaf.id);
}

export function cycleTab(l: Layout, step: 1 | -1): Layout {
  const leaf = findLeaf(l, l.focus);
  if (!leaf || leaf.tabs.length < 2) return l;
  const active = (leaf.active + step + leaf.tabs.length) % leaf.tabs.length;
  return { ...l, root: mapNode(l.root!, (n) => (n.id === leaf.id ? { ...(n as Leaf), active } : n)) };
}

export function toggleZoom(l: Layout): Layout {
  if (!l.focus) return l;
  return { ...l, zoom: l.zoom ? null : l.focus };
}

/**
 * Moves the focused tile in direction d (Shift with a direction). It swaps
 * places with the tile it moves onto and keeps the focus; at the desk's
 * edge it leaves its split and becomes a new split along that edge, as in i3.
 */
export function move(l: Layout, d: Dir): Layout {
  if (!l.focus || !l.root) return l;
  const me = findLeaf(l, l.focus)!;
  const other = neighbor(l, me.id, d);
  if (other) {
    const o = findLeaf(l, other)!;
    // Swap contents; ids stay with the places, so focus follows to `other`.
    const root = mapNode(l.root, (n) => {
      if (n.t !== "leaf") return n;
      if (n.id === me.id) return { ...n, tabs: o.tabs, active: o.active };
      if (n.id === o.id) return { ...n, tabs: me.tabs, active: me.active };
      return n;
    });
    return { ...l, root, focus: o.id, last: l.focus };
  }
  // At the edge: take it out and put it along that edge of the whole desk.
  const rest = remove(l.root, me.id);
  if (!rest) return l; // the only tile
  const dir = d === "h" || d === "l" ? "row" : "col";
  const first = d === "h" || d === "k";
  const share = 0.3;
  const kids = first ? [me, rest] : [rest, me];
  const sizes = first ? [share, 1 - share] : [1 - share, share];
  return { ...l, root: normalize({ t: "split", id: newId("s"), dir, sizes, kids }), zoom: null };
}

/**
 * Resizes the focused tile: l and j grow it (wider, taller), h and k shrink
 * it, taking from or giving to the tile beside it in the nearest split
 * along that axis.
 */
export function resize(l: Layout, d: Dir, step = 0.04): Layout {
  if (!l.focus || !l.root) return l;
  const axis = d === "h" || d === "l" ? "row" : "col";
  const grow = d === "l" || d === "j";
  // Find the nearest ancestor split along the axis, and the child index on our path.
  const path: { s: Split; i: number }[] = [];
  const walk = (n: Node): boolean => {
    if (n.t === "leaf") return n.id === l.focus;
    for (let i = 0; i < n.kids.length; i++) {
      if (walk(n.kids[i])) {
        path.push({ s: n, i });
        return true;
      }
    }
    return false;
  };
  walk(l.root);
  const hit = path.find((p) => p.s.dir === axis);
  if (!hit) return l;
  const { s, i } = hit;
  const j = i + 1 < s.kids.length ? i + 1 : i - 1;
  const delta = grow ? step : -step;
  const a = s.sizes[i] + delta;
  const b = s.sizes[j] - delta;
  if (a < MIN || b < MIN) return l;
  const sizes = s.sizes.slice();
  sizes[i] = a;
  sizes[j] = b;
  return { ...l, root: mapNode(l.root, (n) => (n.id === s.id ? { ...(n as Split), sizes } : n)) };
}

/** Sets a split's sizes, as dragging the gap after child i does. */
export function drag(l: Layout, splitId: string, i: number, frac: number): Layout {
  if (!l.root) return l;
  return {
    ...l,
    root: mapNode(l.root, (n) => {
      if (n.t !== "split" || n.id !== splitId) return n;
      const pair = n.sizes[i] + n.sizes[i + 1];
      const a = Math.min(pair - MIN, Math.max(MIN, frac));
      const sizes = n.sizes.slice();
      sizes[i] = a;
      sizes[i + 1] = pair - a;
      return { ...n, sizes };
    }),
  };
}

/** Drops windows no longer known, and tiles left empty. */
export function prune(l: Layout, known: (w: string) => boolean): Layout {
  let out = l;
  for (const leaf of leaves(l.root)) for (const w of leaf.tabs) if (!known(w)) out = close(out, w);
  return out;
}
