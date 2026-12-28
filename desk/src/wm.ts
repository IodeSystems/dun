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
  // Set while the zoom is a window's own (lendZoom: the queue's), not the
  // person's Maximize: was is the zoom before it. Focus on another tile,
  // closing the zoomed one, or the person's Maximize/Restore ends it and
  // puts was back.
  lent?: { was: string | null };
  // While the desk is folded (view): the tab each folded tile shows, by
  // its leaf id, when that tab came from a tile folded into it (remember).
  shown?: Record<string, string>;
}

/** l without its lent zoom's mark (the zoom is the person's, or none). */
function own(l: Layout): Layout {
  if (!l.lent) return l;
  const { lent: _, ...rest } = l;
  return rest;
}

/**
 * Zooms the tile of window w for w (the queue): w its active tab, the tile
 * focused and zoomed. The person's zoom before it comes back when the
 * focus goes to another tile or the tile closes (focus, close).
 */
export function lendZoom(l: Layout, w: string): Layout {
  const leaf = leafOf(l, w);
  if (!leaf) return l;
  const was = l.lent ? l.lent.was : l.zoom;
  return { ...own(activate(l, w)), zoom: leaf.id, lent: { was } };
}

/** Whether window w's tile is the zoomed one. */
export const zoomed = (l: Layout, w: string) => !!l.zoom && leafOf(l, w)?.id === l.zoom;

/** No zoom: the person's ended, a lent one ended without putting the one before back (the window gives its room up). */
export function unzoom(l: Layout): Layout {
  return l.zoom === null && !l.lent ? l : { ...own(l), zoom: null };
}

/** shown without leaf id's entry. */
function unshow(shown: Record<string, string> | undefined, id: string | null): Record<string, string> | undefined {
  if (!shown || !id || !(id in shown)) return shown;
  const { [id]: _, ...rest } = shown;
  return Object.keys(rest).length ? rest : undefined;
}

/** The focused tile's shown window, folded or not. */
export function focusedTab(l: Layout): string | undefined {
  const leaf = findLeaf(l, l.focus);
  if (!leaf) return undefined;
  return l.shown?.[leaf.id] ?? leaf.tabs[leaf.active];
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

const MIN = 0.06; // the smallest share a tile can be resized to, with no Fit

/**
 * The desk's size in CSS pixels (its main area, without the side bar). With
 * one, no operation makes a tile narrower than MIN_W or shorter than MIN_H
 * (docs/decisions.md "A tile is at least 400 px wide").
 */
export interface Fit {
  w: number;
  h: number;
}

export const MIN_W = 400; // a tile's least width: ~50 characters of prose at 15 px
export const MIN_H = 240; // a tile's least height: its tab strip, a few lines and the composer
export const GAP = 1; // the line between tiles (styles.css .gap; its grip is wider, over it)

/** How a window opens: "new" places it (place); the others are as asked. */
export type How = "new" | "new" | "tab" | "right" | "down";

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

/** Every node's rectangle in pixels, as the desk lays it out: gaps take their pixels first. */
export function pxRects(n: Node | null, fit: Fit): Map<string, Rect> {
  const out = new Map<string, Rect>();
  const go = (n: Node, r: Rect) => {
    out.set(n.id, r);
    if (n.t === "leaf") return;
    const row = n.dir === "row";
    const avail = Math.max(0, (row ? r.w : r.h) - GAP * (n.kids.length - 1));
    let off = row ? r.x : r.y;
    n.kids.forEach((k, i) => {
      const len = n.sizes[i] * avail;
      go(k, row ? { x: off, y: r.y, w: len, h: r.h } : { x: r.x, y: off, w: r.w, h: len });
      off += len + GAP;
    });
  };
  if (n) go(n, { x: 0, y: 0, w: fit.w, h: fit.h });
  return out;
}

const EPS = 0.5; // a pixel's rounding

/** Whether every tile of n keeps its minimum in fit (one tile always does: it is the whole desk). */
export function fits(n: Node | null, fit: Fit): boolean {
  const ls = leaves(n);
  if (ls.length < 2) return true;
  const rs = pxRects(n, fit);
  return ls.every((x) => {
    const r = rs.get(x.id)!;
    return r.w >= MIN_W - EPS && r.h >= MIN_H - EPS;
  });
}

/** The least pixels node n needs along an axis (row: width). */
export function minAlong(n: Node, axis: "row" | "col"): number {
  if (n.t === "leaf") return axis === "row" ? MIN_W : MIN_H;
  const ms = n.kids.map((k) => minAlong(k, axis));
  return n.dir === axis ? ms.reduce((a, b) => a + b, 0) + GAP * (n.kids.length - 1) : Math.max(...ms);
}

/** The top-left tile: where new windows go when no column fits. */
export function leftmost(l: Layout): Leaf | undefined {
  const rs = rects(l.root);
  let best: Leaf | undefined;
  for (const x of leaves(l.root)) {
    const r = rs.get(x.id)!;
    const b = best && rs.get(best.id)!;
    if (!b || r.x < b.x - 1e-9 || (Math.abs(r.x - b.x) <= 1e-9 && r.y < b.y)) best = x;
  }
  return best;
}

/** Window w as the active tab of tile id, focused. */
function tabIn(l: Layout, id: string, w: string): Layout {
  const root = mapNode(l.root!, (n) => (n.t === "leaf" && n.id === id ? { ...n, tabs: [...n.tabs, w], active: n.tabs.length } : n));
  return focus({ ...own(l), root, zoom: null, shown: unshow(l.shown, id) }, id);
}

/**
 * Places a newly opened window w. "new" makes it a new leftmost column
 * when one fits (the columns there give it a share: theirs scaled, else
 * all equal), else the active tab of the leftmost tile. "tab", "right"
 * and "down" are as the person asked (open), but a split that would make a
 * tile smaller than the minimum is a tab of the focused tile instead, and
 * fell says so (the desk says it in a toast). With no fit (tests, the
 * phone) nothing is too small.
 */
export function place(l: Layout, w: string, how: How, fit?: Fit): { layout: Layout; fell: boolean } {
  if (!l.root || !l.focus) return { layout: open(l, w), fell: false };
  if (fit && !fits(l.root, fit)) {
    // Folded: a new window is a tab of the leftmost tile drawn, and the
    // saved layout keeps its tiles; a split the person asks for splits
    // what they see (commit).
    if (how === "new") return { layout: tabIn(l, leftmost(view(l, fit))!.id, w), fell: false };
    if (how !== "tab") l = commit(l, fit);
  }
  if (how !== "new") {
    const next = open(l, w, how);
    if (how === "tab" || !fit || fits(next.root, fit)) return { layout: next, fell: false };
    return { layout: open(l, w, "tab"), fell: true };
  }
  const fresh: Leaf = { t: "leaf", id: newId("t"), tabs: [w], active: 0 };
  const top = l.root!;
  const cols = top.t === "split" && top.dir === "row" ? top : null;
  const n = cols ? cols.kids.length : 1;
  const tries: Node[] = cols
    ? [
        { ...cols, kids: [fresh, ...cols.kids], sizes: [1 / (n + 1), ...cols.sizes.map((s) => (s * n) / (n + 1))] },
        { ...cols, kids: [fresh, ...cols.kids], sizes: Array(n + 1).fill(1 / (n + 1)) },
      ]
    : [{ t: "split", id: newId("s"), dir: "row", sizes: [0.5, 0.5], kids: [fresh, top] }];
  for (const root of tries) if (!fit || fits(root, fit)) return { layout: { ...own(l), root, focus: fresh.id, last: l.focus, zoom: null }, fell: false };
  return { layout: tabIn(l, leftmost(l)!.id, w), fell: false };
}

/**
 * Folds the tiles that no longer keep their minimum in fit (the window
 * shrank, the side bar opened): the narrowest such tile (the rightmost,
 * of equals) goes, its tabs joining the tile to its left (else right; a
 * tile too short joins the one above, else below), until every tile fits.
 * Returns l itself when nothing folds. The desk draws view(l), not this.
 */
export function fold(l: Layout, fit: Fit): Layout {
  let out = l;
  for (;;) {
    if (fits(out.root, fit)) return out;
    const rs = pxRects(out.root, fit);
    const bad = leaves(out.root)
      .map((x) => ({ x, r: rs.get(x.id)! }))
      .filter(({ r }) => r.w < MIN_W - EPS || r.h < MIN_H - EPS)
      .sort((a, b) => {
        const an = a.r.w < MIN_W - EPS, bn = b.r.w < MIN_W - EPS;
        if (an !== bn) return an ? -1 : 1; // the narrow before the short
        const d = an ? a.r.w - b.r.w : a.r.h - b.r.h;
        return Math.abs(d) > EPS ? d : b.r.x - a.r.x || b.r.y - a.r.y;
      });
    const { x: gone, r } = bad[0];
    const narrow = r.w < MIN_W - EPS;
    const into = (narrow ? neighbor(out, gone.id, "h") ?? neighbor(out, gone.id, "l") : null) ?? neighbor(out, gone.id, "k") ?? neighbor(out, gone.id, "j") ?? neighbor(out, gone.id, "h") ?? neighbor(out, gone.id, "l");
    if (!into) return out;
    out = merge(out, gone.id, into);
  }
}

/**
 * What the desk draws: the person's layout l folded to fit (fold), each
 * folded tile showing the tab it showed (l.shown) unless the focus came in
 * with a tile folded into it. Pure: l, the saved layout, is not changed,
 * so a wider desk draws l's own tiles again. Returns l itself when nothing
 * folds.
 */
export function view(l: Layout, fit: Fit): Layout {
  const out = fold(l, fit);
  if (out === l) return l;
  const came = l.focus && !findLeaf(out, l.focus) ? out.focus : null; // the focus was in a folded tile
  const root = mapNode(out.root!, (n) => {
    if (n.t !== "leaf" || n.id === came) return n;
    const w = l.shown?.[n.id];
    const i = w ? n.tabs.indexOf(w) : -1;
    return i >= 0 && findLeaf(l, n.id)?.tabs.length !== n.tabs.length ? { ...n, active: i } : n;
  });
  return { root, focus: out.focus, last: out.last, zoom: out.zoom, ...(l.lent ? { lent: l.lent } : {}) };
}

/**
 * l with shown set to what view(l, fit) draws in each folded tile, so the
 * tab a folded tile shows stays when the focus leaves it. l itself when
 * that is unchanged (nothing folded: no shown).
 */
export function remember(l: Layout, fit: Fit): Layout {
  const v = view(l, fit);
  const shown: Record<string, string> = {};
  if (v !== l) for (const x of leaves(v.root)) if (findLeaf(l, x.id)?.tabs.length !== x.tabs.length) shown[x.id] = x.tabs[x.active];
  const keys = Object.keys(shown);
  const had = l.shown ?? {};
  if (keys.length === Object.keys(had).length && keys.every((k) => had[k] === shown[k])) return l;
  const { shown: _, ...rest } = l;
  return keys.length ? { ...rest, shown } : rest;
}

/**
 * The layout as drawn, made the person's: a split, a drag, a resize or a
 * move on a folded desk arranges what the person sees (view). l itself
 * when nothing is folded.
 */
export function commit(l: Layout, fit?: Fit): Layout {
  if (!fit) return l;
  const v = view(l, fit);
  return v === l ? l : v;
}

/** Tile from's tabs join tile to's (after its own); from goes. */
function merge(l: Layout, from: string, to: string): Layout {
  const a = findLeaf(l, from)!;
  const had = l.focus === from;
  const root = remove(
    mapNode(l.root!, (n) => (n.t === "leaf" && n.id === to ? { ...n, tabs: [...n.tabs, ...a.tabs], active: had ? n.tabs.length + a.active : n.active } : n)),
    from,
  );
  const focusId = had ? to : l.focus;
  return { root, focus: focusId, last: l.last === from ? null : l.last, zoom: l.zoom === from ? to : l.zoom, ...(l.lent ? { lent: l.lent } : {}) };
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
  // A lent zoom stays on its own tile: the focus elsewhere ends it, the person's zoom before it back (it follows the focus, as theirs does).
  if (l.lent) return { ...own(l), focus: id, last: l.focus, zoom: l.lent.was ? id : null };
  return { ...l, focus: id, last: l.focus, zoom: l.zoom ? id : null };
}

export function focusDir(l: Layout, d: Dir, fit?: Fit): Layout {
  const v = fit ? view(l, fit) : l; // by what is drawn
  return v.focus ? focus(l, neighbor(v, v.focus, d)) : l;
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

/** Opens window w: as a tab of the focused tile, or in a new split of it ("new": place, with no minimum). */
export function open(l: Layout, w: string, how: How = "tab"): Layout {
  if (how === "new" && l.root && l.focus) return place(l, w, "new").layout;
  const fresh: Leaf = { t: "leaf", id: newId("t"), tabs: [w], active: 0 };
  if (!l.root || !l.focus) return { ...own(l), root: fresh, focus: fresh.id, last: l.focus, zoom: null };
  if (how === "tab") {
    const root = mapNode(l.root, (n) => (n.t === "leaf" && n.id === l.focus ? { ...n, tabs: [...n.tabs, w], active: n.tabs.length } : n));
    return { ...l, root, shown: unshow(l.shown, l.focus) };
  }
  const dir = how === "right" ? "row" : "col";
  const root = mapNode(l.root, (n) =>
    n.t === "leaf" && n.id === l.focus ? { t: "split", id: newId("s"), dir, sizes: [0.5, 0.5], kids: [n, fresh] } : n,
  );
  return { ...own(l), root: normalize(root), focus: fresh.id, last: l.focus, zoom: null };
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
  // The zoomed tile closing ends its zoom; a lent one puts the person's back, on the tile the focus goes to.
  const zoom = l.zoom !== leaf.id ? l.zoom : l.lent?.was && root ? f : null;
  const lent = l.lent && l.zoom !== leaf.id ? { lent: l.lent } : {};
  return { root, focus: root ? f : null, last: null, zoom, ...lent, shown: unshow(l.shown, leaf.id) };
}

/**
 * Shows window w's tab and focuses its tile. On a folded desk the tile
 * drawn holding w shows it: the focus is in w's own tile (view), or that
 * tile is drawn and shows its own active tab.
 */
export function activate(l: Layout, w: string): Layout {
  const leaf = leafOf(l, w);
  if (!leaf) return l;
  const shown = unshow(l.shown, leaf.id);
  const root = mapNode(l.root!, (n) => (n.t === "leaf" && n.id === leaf.id ? { ...n, active: n.tabs.indexOf(w) } : n));
  const out: Layout = { ...l, root, shown };
  if (!shown) delete out.shown;
  return focus(out, leaf.id);
}

export function cycleTab(l: Layout, step: 1 | -1, fit?: Fit): Layout {
  if (fit) {
    const v = view(l, fit); // the tabs drawn in the focused tile
    const x = findLeaf(v, v.focus);
    if (v !== l && x && x.tabs.length > 1) return activate(l, x.tabs[(x.active + step + x.tabs.length) % x.tabs.length]);
  }
  const leaf = findLeaf(l, l.focus);
  if (!leaf || leaf.tabs.length < 2) return l;
  const active = (leaf.active + step + leaf.tabs.length) % leaf.tabs.length;
  return { ...l, root: mapNode(l.root!, (n) => (n.id === leaf.id ? { ...(n as Leaf), active } : n)) };
}

export function toggleZoom(l: Layout): Layout {
  if (!l.focus) return l;
  return { ...own(l), zoom: l.zoom ? null : l.focus };
}

/**
 * Moves the focused tile in direction d (Shift with a direction). It swaps
 * places with the tile it moves onto and keeps the focus; at the desk's
 * edge it leaves its split and becomes a new split along that edge, as in i3.
 */
export function move(l: Layout, d: Dir, fit?: Fit): Layout {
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
  const share = edgeShare(dir, fit);
  const kids = first ? [me, rest] : [rest, me];
  const sizes = first ? [share, 1 - share] : [1 - share, share];
  const root = normalize({ t: "split", id: newId("s"), dir, sizes, kids });
  if (fit && !fits(root, fit)) return l; // no room along that edge
  return { ...own(l), root, zoom: null };
}

/**
 * Resizes the focused tile: l and j grow it (wider, taller), h and k shrink
 * it, taking from or giving to the tile beside it in the nearest split
 * along that axis.
 */
export function resize(l: Layout, d: Dir, step = 0.04, fit?: Fit): Layout {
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
  const least = (k: number) => (fit ? Math.max(MIN, minShare(l.root!, s, k, fit)) : MIN);
  if (a < least(i) - 1e-9 || b < least(j) - 1e-9) return l;
  const sizes = s.sizes.slice();
  sizes[i] = a;
  sizes[j] = b;
  return { ...l, root: mapNode(l.root, (n) => (n.id === s.id ? { ...(n as Split), sizes } : n)) };
}

/** The least share child k of split s can have in fit: its minimum over the split's pixels. */
function minShare(root: Node, s: Split, k: number, fit: Fit): number {
  const r = pxRects(root, fit).get(s.id);
  if (!r) return MIN;
  const avail = (s.dir === "row" ? r.w : r.h) - GAP * (s.kids.length - 1);
  return avail > 0 ? minAlong(s.kids[k], s.dir) / avail : 1;
}

/**
 * Sets a split's sizes, as dragging the gap after child i does. With fit,
 * neither side goes under its minimum; when the pair cannot keep both, the
 * gap does not move.
 */
export function drag(l: Layout, splitId: string, i: number, frac: number, fit?: Fit): Layout {
  if (!l.root) return l;
  const root0 = l.root;
  return {
    ...l,
    root: mapNode(l.root, (n) => {
      if (n.t !== "split" || n.id !== splitId) return n;
      const pair = n.sizes[i] + n.sizes[i + 1];
      const lo = fit ? Math.max(MIN, minShare(root0, n, i, fit)) : MIN;
      const hi = pair - (fit ? Math.max(MIN, minShare(root0, n, i + 1, fit)) : MIN);
      if (lo > hi + 1e-9) return n;
      const a = Math.min(hi, Math.max(lo, frac));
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

export type Side = "left" | "right" | "top" | "bottom";

/**
 * Where a dragged tab goes (moveTab): into a tile's tabs before index
 * (0..tabs.length; within its own tile, a reorder); into a new tile that
 * splits a tile on one side; or into a new full-height or full-width tile
 * along one of the desk's edges.
 */
export type Target = { kind: "pane"; pane: string; index: number } | { kind: "split"; pane: string; side: Side } | { kind: "edge"; side: Side };

const EDGE_SHARE = 0.3; // a tile put along the desk's edge, as move's

/** The share of a tile put along the desk's edge: EDGE_SHARE, or its minimum in fit. */
function edgeShare(dir: "row" | "col", fit?: Fit): number {
  if (!fit) return EDGE_SHARE;
  const len = dir === "row" ? fit.w : fit.h;
  const least = len > GAP ? (dir === "row" ? MIN_W : MIN_H) / (len - GAP) : 1;
  return Math.min(0.5, Math.max(EDGE_SHARE, least));
}

/** The tile along side of the desk (the first such, top or left first). */
function edgeLeaf(l: Layout, side: Side): Leaf | undefined {
  const rs = rects(l.root);
  const key = (r: Rect) => (side === "left" ? r.x : side === "right" ? -(r.x + r.w) : side === "top" ? r.y : -(r.y + r.h));
  let best: Leaf | undefined;
  for (const x of leaves(l.root)) if (!best || key(rs.get(x.id)!) < key(rs.get(best.id)!) - 1e-9) best = x;
  return best;
}

/**
 * moveTab within the minimum: a split or edge that would leave a tile
 * smaller than it puts the tab in that tile (the edge's tile) instead,
 * and fell says so.
 */
export function placeTab(l: Layout, w: string, t: Target, fit?: Fit): { layout: Layout; fell: boolean } {
  const share = t.kind === "edge" ? edgeShare(t.side === "left" || t.side === "right" ? "row" : "col", fit) : EDGE_SHARE;
  const next = moveTab(l, w, t, share);
  if (!fit || t.kind === "pane" || next === l || fits(next.root, fit)) return { layout: next, fell: false };
  const pane = t.kind === "split" ? findLeaf(l, t.pane) : edgeLeaf(l, t.side);
  if (!pane) return { layout: l, fell: true };
  return { layout: moveTab(l, w, { kind: "pane", pane: pane.id, index: pane.tabs.length }), fell: true };
}

/** Takes window w out of its tile; a tile left with no tabs goes. */
function takeOut(n: Node, w: string): Node | null {
  const leaf = leaves(n).find((x) => x.tabs.includes(w));
  if (!leaf) return n;
  if (leaf.tabs.length === 1) return remove(n, leaf.id);
  return mapNode(n, (k) => {
    if (k.t !== "leaf" || k.id !== leaf.id) return k;
    const i = k.tabs.indexOf(w);
    const tabs = k.tabs.filter((x) => x !== w);
    const active = i < k.active ? k.active - 1 : Math.min(k.active, tabs.length - 1);
    return { ...k, tabs, active };
  });
}

/**
 * Moves window w's tab to target t (a tab dragged on the desk), in one
 * step, with the focus on the tile it lands in, its tab active. A tile left
 * with no tabs goes, as close does. A target that would change nothing,
 * or names a tile that is not there, returns l itself.
 */
export function moveTab(l: Layout, w: string, t: Target, edge = EDGE_SHARE): Layout {
  const from = leafOf(l, w);
  if (!from || !l.root) return l;
  const done = (root: Node | null): Layout => {
    const at = leaves(root).find((x) => x.tabs.includes(w))!;
    const has = (id: string | null) => !!id && id !== at.id && !!findLeaf({ ...l, root }, id);
    const shown = unshow(l.shown, at.id);
    return { root, focus: at.id, last: has(l.focus) ? l.focus : has(l.last) ? l.last : null, zoom: null, ...(shown ? { shown } : {}) };
  };
  const fresh = (): Leaf => ({ t: "leaf", id: newId("t"), tabs: [w], active: 0 });
  const across = (s: Side) => (s === "left" || s === "right" ? "row" : "col");
  const first = (s: Side) => s === "left" || s === "top";
  switch (t.kind) {
    case "pane": {
      const to = findLeaf(l, t.pane);
      if (!to || !Number.isFinite(t.index)) return l;
      const index = Math.max(0, Math.min(Math.trunc(t.index), to.tabs.length));
      if (to.id === from.id) {
        // A reorder: index counts the tabs as they are, the moved one among them.
        const i = from.tabs.indexOf(w);
        const j = index > i ? index - 1 : index;
        if (j === i) return l;
        const tabs = from.tabs.filter((x) => x !== w);
        tabs.splice(j, 0, w);
        return done(mapNode(l.root, (n) => (n.t === "leaf" && n.id === from.id ? { ...n, tabs, active: j } : n)));
      }
      const rest = takeOut(l.root, w)!; // the target tile stays, so something does
      const root = mapNode(rest, (n) => {
        if (n.t !== "leaf" || n.id !== to.id) return n;
        const tabs = n.tabs.slice();
        tabs.splice(index, 0, w);
        return { ...n, tabs, active: index };
      });
      return done(root);
    }
    case "split": {
      const rest = takeOut(l.root, w);
      // Its own tile with nothing else in it: nothing is left to split.
      if (!rest || !leaves(rest).some((x) => x.id === t.pane)) return l;
      const root = mapNode(rest, (n) =>
        n.t === "leaf" && n.id === t.pane ? { t: "split", id: newId("s"), dir: across(t.side), sizes: [0.5, 0.5], kids: first(t.side) ? [fresh(), n] : [n, fresh()] } : n,
      );
      return done(normalize(root));
    }
    case "edge": {
      const rest = takeOut(l.root, w);
      if (!rest) return l; // the desk's only tab is already the whole desk
      const kids = first(t.side) ? [fresh(), rest] : [rest, fresh()];
      const sizes = first(t.side) ? [edge, 1 - edge] : [1 - edge, edge];
      return done(normalize({ t: "split", id: newId("s"), dir: across(t.side), sizes, kids }));
    }
  }
  return l;
}
