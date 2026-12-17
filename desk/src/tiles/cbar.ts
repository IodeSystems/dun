// The composer's bar on a narrow tile (docs/dun-acp.md, "The composer's
// bar"): what the bar holds, in the order it gives things up as its width
// shrinks, and the rows of the "⋮" menu that holds what it gave up.
// Pure: CBar.tsx measures, this decides.

import type { ReactNode } from "react";

/** A row of the "⋮" menu. A leaf (action, check) closes the menu when
 *  chosen; a sub opens its rows in the menu's place (a select's choices,
 *  the tool calls' menu); info is text, not a stop of the arrow keys. */
export type Row =
  | { kind: "action"; label: string; hint?: string; onSelect: () => void; disabled?: boolean }
  | { kind: "check"; label: string; hint?: string; checked: boolean; radio?: boolean; onSelect: () => void; disabled?: boolean }
  | { kind: "sub"; label: string; value?: string; rows: Row[]; disabled?: boolean }
  | { kind: "info"; label: string; node?: ReactNode }
  | { kind: "head"; label: string }
  | { kind: "sep" };

/** One thing on the bar: what it draws there, its rows in the menu, and
 *  optionally a compact form it takes before it moves into the menu. A
 *  bar (or compact) given as a function is a menu of its own that takes
 *  in the rows of the items folded into it (a Step's into). */
export interface BarItem {
  key: string;
  bar: ReactNode | ((extra: Row[]) => ReactNode);
  compact?: ReactNode | ((extra: Row[]) => ReactNode);
  rows: Row[];
}

/** A step of giving up width: an item takes its compact form, or moves
 *  into the menu: ⋮, or into another item's own menu (the computer's),
 *  while that item is on the bar. */
export type Step = { key: string; to: "compact" | "menu"; into?: string };

/** What the bar shows: the items in a menu, those drawn compact, and
 *  which of those in a menu went into another item's. */
export interface Shape {
  menu: Set<string>;
  compact: Set<string>;
  into: Map<string, string>;
}

/** The shape after the first n steps. */
export function shapeAt(steps: Step[], n: number): Shape {
  const s: Shape = { menu: new Set(), compact: new Set(), into: new Map() };
  for (const st of steps.slice(0, n)) {
    (st.to === "menu" ? s.menu : s.compact).add(st.key);
    if (st.to === "menu" && st.into) s.into.set(st.key, st.into);
  }
  return s;
}

/** Where an item in a menu has its rows: the item it went into while
 *  that one is on the bar, else ⋮ (""). */
export function hostOf(shape: Shape, key: string): string {
  const h = shape.into.get(key);
  return h && !shape.menu.has(h) ? h : "";
}

/** The items whose rows are in ⋮, so whether ⋮ is drawn. */
export const inMore = (shape: Shape): string[] => [...shape.menu].filter((k) => hostOf(shape, k) === "");

/** The widths a fit adds up: each item's (and "key~c" for its compact
 *  form), the end (Stop, Send), the ⋮ button, the gap between children. */
export interface Widths {
  item: (key: string) => number;
  end: number;
  more: number;
  gap: number;
}

/** The width the bar needs in a shape: its items, the spacer (two round
 *  the middle's items, mids, when one is drawn), ⋮ when it holds
 *  something, the end; a gap between each two. */
export function need(keys: string[], shape: Shape, w: Widths, mids: string[] = []): number {
  let sum = w.end;
  let n = 2; // the spacer and the end
  let mid = false;
  for (const k of keys) {
    if (shape.menu.has(k)) continue;
    sum += w.item(shape.compact.has(k) ? k + "~c" : k);
    n++;
    if (mids.includes(k)) mid = true;
  }
  if (mid) n++;
  if (inMore(shape).length > 0) {
    sum += w.more;
    n++;
  }
  return sum + w.gap * (n - 1);
}

/** Hysteresis: a step is taken back (an item leaves the menu, or grows
 *  out of its compact form) only with this much width to spare, so a
 *  tile dragged across a boundary does not flicker the item in and out. */
export const slack = 24;

/** How many steps the bar takes at width avail, given the steps it had
 *  taken (prev): the fewest that fit, but fewer than prev only with slack
 *  to spare. All of them when nothing fits (Send stays; the rest is in
 *  the menu). */
export function fit(avail: number, keys: string[], steps: Step[], w: Widths, prev: number, mids: string[] = []): number {
  for (let n = 0; n <= steps.length; n++) {
    const room = n < prev ? avail - slack : avail;
    if (need(keys, shapeAt(steps, n), w, mids) <= room) return n;
  }
  return steps.length;
}

/** The order the bar gives things up in, first first (docs/dun-acp.md,
 *  "The composer's bar"): the jobs' lines go to a count, the context and
 *  cost to the percentage; the MCP plug and the tool calls' menu move
 *  into the computer's menu; then into ⋮ go the plan, the mode, the
 *  done-when check, the context and cost, the jobs, the model's weight and last the
 *  computer. Send (or Stop) never. keys are the bar's items as present. */
export function stepsFor(keys: string[]): Step[] {
  const has = new Set(keys);
  const out: Step[] = [];
  const add = (key: string, to: "compact" | "menu", into?: string) => {
    if (!has.has(key)) return;
    out.push(into && has.has(into) ? { key, to, into } : { key, to });
  };
  add("jobs", "compact");
  add("usage", "compact");
  add("mcp", "menu", "pc");
  add("tools", "menu", "pc");
  add("plan", "menu");
  add("mode", "menu");
  add("check", "menu");
  add("usage", "menu");
  add("jobs", "menu");
  add("weight", "menu");
  add("pc", "menu");
  return out;
}

/** The rows a focus moves between: not info, heads or separators, nor a
 *  disabled row. */
export function stops(rows: Row[]): number[] {
  const out: number[] = [];
  rows.forEach((r, i) => {
    if ((r.kind === "action" || r.kind === "check" || r.kind === "sub") && !r.disabled) out.push(i);
  });
  return out;
}

/** The next stop from at by d (±1), round; the first (or last) when at is
 *  none of them. */
export function step(stopsAt: number[], at: number, d: 1 | -1): number {
  if (stopsAt.length === 0) return -1;
  const i = stopsAt.indexOf(at);
  if (i < 0) return d > 0 ? stopsAt[0] : stopsAt[stopsAt.length - 1];
  return stopsAt[(i + d + stopsAt.length) % stopsAt.length];
}
