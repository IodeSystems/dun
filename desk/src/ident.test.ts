import { describe, expect, it } from "vitest";
import { fnv1a, identOf, PALETTE } from "./ident";

const keys = (n: number) => Array.from({ length: n }, (_, i) => `host${i % 7}.lan:7477/${["dun", "claude", "codex"][i % 3]}/sess-${i.toString(36)}-${(i * 7919).toString(16)}`);

describe("identOf", () => {
  it("is deterministic: the same key, the same colour and icon", () => {
    for (const k of keys(50)) {
      const a = identOf(k);
      const b = identOf(String(k)); // a new string, the same key
      expect(b.color).toBe(a.color);
      expect(b.cells).toEqual(a.cells);
      expect(b.icon(16)).toBe(a.icon(16));
    }
    // Pinned, so a change to the hash (every desk's colours) is deliberate.
    expect(fnv1a("")).toBe(0x811c9dc5);
    expect(fnv1a("a")).toBe(0xe40c292c);
    expect(identOf("me.lan:7477/dun/s1").color).toBe(PALETTE[fnv1a("me.lan:7477/dun/s1") % PALETTE.length]);
  });

  it("mirrors the icon left to right and keeps it a readable shape", () => {
    for (const k of keys(300)) {
      const { cells } = identOf(k);
      expect(cells).toHaveLength(25);
      for (let r = 0; r < 5; r++) for (let c = 0; c < 5; c++) expect(cells[r * 5 + c]).toBe(cells[r * 5 + (4 - c)]);
      const n = cells.filter(Boolean).length;
      expect(n).toBeGreaterThanOrEqual(5);
      expect(n).toBeLessThanOrEqual(20);
    }
  });

  it("spreads sessions over the whole palette, and icons rarely repeat", () => {
    const n = 1200;
    const per = new Map<string, number>();
    const icons = new Set<string>();
    for (const k of keys(n)) {
      const id = identOf(k);
      per.set(id.color, (per.get(id.color) ?? 0) + 1);
      icons.add(id.cells.map((c) => (c ? 1 : 0)).join(""));
    }
    expect(per.size).toBe(PALETTE.length);
    for (const c of PALETTE) expect(per.get(c)!).toBeGreaterThan((n / PALETTE.length) * 0.6);
    expect(icons.size).toBeGreaterThan(n * 0.8);
  });

  it("has distinct colours, none of them red or amber", () => {
    expect(new Set(PALETTE).size).toBe(PALETTE.length);
    for (const c of PALETTE) {
      const [r, g, b] = [1, 3, 5].map((i) => parseInt(c.slice(i, i + 2), 16));
      // The HSL hue: red and amber are 340° to 50°.
      const max = Math.max(r, g, b),
        min = Math.min(r, g, b),
        d = max - min;
      const hue = (max === r ? ((g - b) / d) % 6 : max === g ? (b - r) / d + 2 : (r - g) / d + 4) * 60;
      const deg = (hue + 360) % 360;
      expect(deg > 50 && deg < 340, `${c} at ${deg.toFixed(0)}°`).toBe(true);
    }
  });

  it("draws the icon as an SVG in the session's colour", () => {
    const id = identOf("x/dun/1");
    const svg = id.icon(20);
    expect(svg).toMatch(/^<svg [^>]*width="20" height="20"/);
    expect(svg).toContain(`fill="${id.color}"`);
    expect(svg.match(/<rect x=/g)?.length).toBe(id.cells.filter(Boolean).length);
  });
});
