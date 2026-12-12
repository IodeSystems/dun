// The composer's bar on a narrow tile (docs/dun-acp.md, "The composer's
// bar"): what it gives up in which order, how much it needs, and the
// hysteresis that keeps an item from flickering at a boundary width.

import { describe, expect, it } from "vitest";
import { fit, need, shapeAt, slack, step, stepsFor, stops, type Row, type Widths } from "./cbar";

const keys = ["files", "term", "tools", "browser", "mcp", "cfg:model", "cfg:effort", "run", "cfg:other", "usage"];
const W: Record<string, number> = { files: 24, term: 24, tools: 24, browser: 24, mcp: 24, "cfg:model": 120, "cfg:effort": 80, run: 150, "cfg:other": 90, usage: 110, "usage~c": 40 };
const w: Widths = { item: (k) => W[k], end: 32, more: 24, gap: 4 };
const steps = stepsFor(keys, ["model", "effort"]);

describe("the order the bar gives things up in", () => {
  it("compacts the usage, then moves the rest, the model late, files last", () => {
    expect(steps.map((s) => (s.to === "compact" ? s.key + "~c" : s.key))).toEqual(["usage~c", "cfg:other", "run", "cfg:effort", "mcp", "tools", "usage", "cfg:model", "browser", "term", "files"]);
  });
  it("skips what the bar does not hold", () => {
    expect(stepsFor(["files", "term", "tools"], []).map((s) => s.key)).toEqual(["tools", "term", "files"]);
  });
  it("puts the mode (an agent's modes, not a config) after Run until's place", () => {
    expect(stepsFor(["files", "mode", "cfg:m"], ["m"]).map((s) => s.key)).toEqual(["mode", "cfg:m", "files"]);
  });
});

describe("the width a shape needs", () => {
  it("adds the items, the spacer's and end's gaps, and ⋮ once the menu holds something", () => {
    const all = need(keys, shapeAt(steps, 0), w);
    expect(all).toBe(24 * 5 + 120 + 80 + 150 + 90 + 110 + 32 + 4 * 11);
    expect(need(keys, shapeAt(steps, 1), w)).toBe(all - 110 + 40);
    expect(need(keys, shapeAt(steps, 2), w)).toBe(all - 110 + 40 - 90 + 24); // cfg:other out, ⋮ in, one gap the same
    expect(need(keys, shapeAt(steps, steps.length), w)).toBe(32 + 24 + 4 * 2);
  });
});

describe("what fits", () => {
  const all = need(keys, shapeAt(steps, 0), w);
  it("shows everything when it fits, and no ⋮", () => {
    expect(fit(all, keys, steps, w, 0)).toBe(0);
    expect(fit(2000, keys, steps, w, 0)).toBe(0);
  });
  it("gives up the fewest steps that fit", () => {
    expect(fit(all - 1, keys, steps, w, 0)).toBe(1);
    const at = (n: number) => need(keys, shapeAt(steps, n), w);
    for (let n = 1; n < steps.length; n++) expect(fit(at(n), keys, steps, w, n)).toBe(n);
  });
  it("puts everything in the menu when even that does not fit: Send stays", () => {
    expect(fit(10, keys, steps, w, 0)).toBe(steps.length);
  });
  it("takes a step back only with slack to spare, so a boundary does not flicker", () => {
    const at4 = need(keys, shapeAt(steps, 4), w);
    const at5 = need(keys, shapeAt(steps, 5), w);
    // Shrinking past at4: step 5.
    expect(fit(at4 - 1, keys, steps, w, 4)).toBe(5);
    // Growing back: at4 exactly is not enough, nor at4 + slack - 1.
    expect(fit(at4, keys, steps, w, 5)).toBe(5);
    expect(fit(at4 + slack - 1, keys, steps, w, 5)).toBe(5);
    expect(fit(at4 + slack, keys, steps, w, 5)).toBe(4);
    // Inside the band it stays where it was, whichever way it came.
    expect(fit(at4 + 5, keys, steps, w, 4)).toBe(4);
    expect(fit(at4 + 5, keys, steps, w, 5)).toBe(5);
    expect(at5).toBeLessThan(at4);
  });
  it("walks a width sweep down and back up without changing more than once per boundary", () => {
    let n = 0;
    const down: number[] = [];
    for (let a = all + 50; a >= 60; a -= 3) down.push((n = fit(a, keys, steps, w, n)));
    const up: number[] = [];
    for (let a = 60; a <= all + 50; a += 3) up.push((n = fit(a, keys, steps, w, n)));
    const monotone = (xs: number[], d: 1 | -1) => xs.every((x, i) => i === 0 || (x - xs[i - 1]) * d >= 0);
    expect(monotone(down, 1)).toBe(true);
    expect(monotone(up, -1)).toBe(true);
    expect(n).toBe(0);
  });
});

describe("the menu's stops", () => {
  const rows: Row[] = [
    { kind: "info", label: "Usage" },
    { kind: "action", label: "A", onSelect: () => {} },
    { kind: "sep" },
    { kind: "action", label: "B", disabled: true, onSelect: () => {} },
    { kind: "sub", label: "C", rows: [] },
    { kind: "head", label: "h" },
    { kind: "check", label: "D", checked: false, onSelect: () => {} },
  ];
  it("are the rows one can choose", () => expect(stops(rows)).toEqual([1, 4, 6]));
  it("go round", () => {
    const s = stops(rows);
    expect(step(s, 1, 1)).toBe(4);
    expect(step(s, 6, 1)).toBe(1);
    expect(step(s, 1, -1)).toBe(6);
    expect(step(s, -1, 1)).toBe(1);
    expect(step(s, -1, -1)).toBe(6);
    expect(step([], 0, 1)).toBe(-1);
  });
});
