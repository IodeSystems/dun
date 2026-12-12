// The composer's bar on a narrow tile (docs/dun-acp.md, "The composer's
// bar"): what the bar holds, in the order it gives things up as its width
// shrinks, and the rows of the "⋮" menu that holds what it gave up.
// Pure: CBar.tsx measures, this decides.

import type { ReactNode } from "react";

/** A row of the "⋮" menu. A leaf (action, check) closes the menu when
 *  chosen; a sub opens its rows in the menu's place (a select's choices,
 *  the tool calls' menu); info is text, not a stop of the arrow keys. */
export type Row =
  | { kind: "action"; label: string; onSelect: () => void; disabled?: boolean }
  | { kind: "check"; label: string; checked: boolean; radio?: boolean; onSelect: () => void; disabled?: boolean }
  | { kind: "sub"; label: string; value?: string; rows: Row[]; disabled?: boolean }
  | { kind: "info"; label: string; node?: ReactNode }
  | { kind: "head"; label: string }
  | { kind: "sep" };

/** One thing on the bar: what it draws there, its rows in the menu, and
 *  optionally a compact form it takes before it moves into the menu. */
export interface BarItem {
  key: string;
  bar: ReactNode;
  compact?: ReactNode;
  rows: Row[];
}

/** A step of giving up width: an item takes its compact form, or moves
 *  into the menu. */
export type Step = { key: string; to: "compact" | "menu" };

/** What the bar shows: the items in the menu, those drawn compact. */
export interface Shape {
  menu: Set<string>;
  compact: Set<string>;
}

/** The shape after the first n steps. */
export function shapeAt(steps: Step[], n: number): Shape {
  const s: Shape = { menu: new Set(), compact: new Set() };
  for (const st of steps.slice(0, n)) (st.to === "menu" ? s.menu : s.compact).add(st.key);
  return s;
}

/** The widths a fit adds up: each item's (and "key~c" for its compact
 *  form), the end (Stop, Send), the ⋮ button, the gap between children. */
export interface Widths {
  item: (key: string) => number;
  end: number;
  more: number;
  gap: number;
}

/** The width the bar needs in a shape: its items, the spacer, ⋮ when the
 *  menu holds something, the end; a gap between each two. */
export function need(keys: string[], shape: Shape, w: Widths): number {
  let sum = w.end;
  let n = 2; // the spacer and the end
  for (const k of keys) {
    if (shape.menu.has(k)) continue;
    sum += w.item(shape.compact.has(k) ? k + "~c" : k);
    n++;
  }
  if (shape.menu.size > 0) {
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
export function fit(avail: number, keys: string[], steps: Step[], w: Widths, prev: number): number {
  for (let n = 0; n <= steps.length; n++) {
    const room = n < prev ? avail - slack : avail;
    if (need(keys, shapeAt(steps, n), w) <= room) return n;
  }
  return steps.length;
}

/** The order the bar gives things up in, first first: the usage meter
 *  goes compact; the agent's other settings, Run until, the mode, the
 *  second and later pickers (effort …) move to the menu; then the MCP
 *  plug, the tool calls' menu, the usage meter, the first picker (the
 *  model), the browser, the terminal and the files. Send and Stop never.
 *  keys are the bar's items as present: "cfg:<id>" for a picker or
 *  another setting, with pickers the ids of the model/effort ones. */
export function stepsFor(keys: string[], pickers: string[]): Step[] {
  const has = new Set(keys);
  const out: Step[] = [];
  const add = (key: string, to: "compact" | "menu") => has.has(key) && out.push({ key, to });
  const pk = pickers.map((id) => "cfg:" + id);
  const rest = keys.filter((k) => k.startsWith("cfg:") && !pk.includes(k));
  add("usage", "compact");
  for (const k of [...rest].reverse()) add(k, "menu");
  add("run", "menu");
  add("mode", "menu");
  for (const k of pk.slice(1).reverse()) add(k, "menu");
  add("mcp", "menu");
  add("tools", "menu");
  add("usage", "menu");
  if (pk[0]) add(pk[0], "menu");
  add("browser", "menu");
  add("term", "menu");
  add("files", "menu");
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
