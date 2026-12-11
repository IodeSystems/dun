// An agent session's identity in the desk: a colour and an identicon, both
// derived from its session key (hosts.ts sessionKey: host, agent, id), so
// every desk shows the same session the same way. The colour marks its
// windows (the session's border, and a browser window's while the session
// owns it); the icon is a GitHub-style 5x5 mirrored pixel pattern in that
// colour. Red and amber are left out: the desk uses them for danger and
// for waiting on the person.

/**
 * Twelve hues at even steps of OKLCH hue from 112° to 345° (lime through
 * pink: no red, orange or amber), muted so they mark without glaring
 * (docs/dun-acp.md "Look"). Neighbours alternate light (L 0.79, C 0.07)
 * and deep (L 0.68, C 0.085), so two sessions of nearby hues still differ;
 * the blue at 260° is deeper (L 0.64, C 0.09, 268°), apart from the desk's
 * accent blue. Each is 4.9:1 or more on the panel.
 */
export const PALETTE = ["#bbc08c", "#84a46d", "#98c8a7", "#5aaa96", "#83c9ca", "#54a5bb", "#91c1e3", "#758ac3", "#b2b6e7", "#a28cc4", "#d1acd4", "#bf83a4"] as const;

/** FNV-1a, 32 bits. */
export function fnv1a(s: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

/** A 32-bit mix (murmur3's finalizer), so the pattern does not follow the colour. */
function mix(h: number): number {
  h ^= h >>> 16;
  h = Math.imul(h, 0x85ebca6b);
  h ^= h >>> 13;
  h = Math.imul(h, 0xc2b2ae35);
  h ^= h >>> 16;
  return h >>> 0;
}

export interface Ident {
  color: string;
  /** The 5x5 cells, row by row: true is filled. Mirrored left to right. */
  cells: boolean[];
  /** The icon as an SVG document, size pixels square. */
  icon(size: number): string;
}

const cache = new Map<string, Ident>();

export function identOf(sessionKey: string): Ident {
  let id = cache.get(sessionKey);
  if (id) return id;
  const h = fnv1a(sessionKey);
  const color = PALETTE[h % PALETTE.length];
  // Fifteen bits fill the left three columns; the right two mirror them.
  // One too sparse or too full to read as a shape gets another try.
  const count = (b: number) => b.toString(2).replace(/0/g, "").length;
  let bits = 0x2a95; // the fallback: a diamond
  for (let i = 0, x = h ^ 0x9e3779b9; i < 8; i++, x = mix(x + i)) {
    const b = mix(x) & 0x7fff;
    if (count(b) >= 5 && count(b) <= 10) {
      bits = b;
      break;
    }
  }
  const cells: boolean[] = [];
  for (let r = 0; r < 5; r++) {
    for (let c = 0; c < 5; c++) {
      const col = c < 3 ? c : 4 - c;
      cells.push(((bits >> (r * 3 + col)) & 1) === 1);
    }
  }
  id = { color, cells, icon: (size) => svgOf(cells, color, size) };
  cache.set(sessionKey, id);
  return id;
}

/** The icon's rectangles, in a 0..6 box (half a cell of margin). */
export function rects(cells: boolean[]): { x: number; y: number }[] {
  const out: { x: number; y: number }[] = [];
  cells.forEach((on, i) => on && out.push({ x: 0.5 + (i % 5), y: 0.5 + Math.floor(i / 5) }));
  return out;
}

function svgOf(cells: boolean[], color: string, size: number): string {
  const rs = rects(cells)
    .map((p) => `<rect x="${p.x}" y="${p.y}" width="1" height="1"/>`)
    .join("");
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 6 6" shape-rendering="crispEdges"><rect width="6" height="6" rx="1" fill="${color}" fill-opacity="0.12"/><g fill="${color}">${rs}</g></svg>`;
}
