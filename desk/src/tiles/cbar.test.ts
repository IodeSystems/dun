// The composer's bar on a narrow tile (docs/dun-acp.md, "The composer's
// bar"): what it gives up in which order, how much it needs, and the
// hysteresis that keeps an item from flickering at a boundary width.

import { describe, expect, it } from "vitest";
import { fit, hostOf, inMore, need, shapeAt, slack, step, stepsFor, stops, type Row, type Widths } from "./cbar";

const keys = ["pc", "tools", "mcp", "jobs", "check", "weight", "plan", "usage"];
const W: Record<string, number> = { pc: 34, tools: 34, mcp: 34, jobs: 200, "jobs~c": 40, check: 34, weight: 34, plan: 50, usage: 80, "usage~c": 40 };
const w: Widths = { item: (k) => W[k], end: 36, more: 34, gap: 4 };
const mids = ["jobs"];
const steps = stepsFor(keys);
const named = (st: typeof steps) => st.map((s) => (s.to === "compact" ? s.key + "~c" : s.into ? `${s.key}>${s.into}` : s.key));

describe("the order the bar gives things up in", () => {
  it("shrinks the jobs to a count and the usage to its percent, folds MCP and tool calls into the computer, then the rest into ⋮, the computer last", () => {
    expect(named(steps)).toEqual(["jobs~c", "usage~c", "mcp>pc", "tools>pc", "plan", "check", "usage", "jobs", "weight", "pc"]);
  });
  it("skips what the bar does not hold (the phone: no tool calls or MCP of their own)", () => {
    expect(named(stepsFor(["pc", "check", "weight"]))).toEqual(["check", "weight", "pc"]);
  });
  it("folds into ⋮ when there is no computer to fold into", () => {
    expect(named(stepsFor(["tools", "mcp"]))).toEqual(["mcp", "tools"]);
  });
});

describe("folding into the computer", () => {
  it("keeps ⋮ away while what folded is in the computer's menu", () => {
    const sh = shapeAt(steps, 4);
    expect(hostOf(sh, "mcp")).toBe("pc");
    expect(hostOf(sh, "tools")).toBe("pc");
    expect(inMore(sh)).toEqual([]);
  });
  it("sends them to ⋮ with the computer once it folds too", () => {
    const sh = shapeAt(steps, steps.length);
    expect(hostOf(sh, "mcp")).toBe("");
    expect(inMore(sh).sort()).toEqual([...keys].sort());
  });
});

describe("the width a shape needs", () => {
  it("adds the items, the spacers' and end's gaps, and ⋮ once it holds something", () => {
    const all = need(keys, shapeAt(steps, 0), w, mids);
    // 8 items, two spacers, the end: 10 gaps.
    expect(all).toBe(34 * 5 + 200 + 50 + 80 + 36 + 4 * 10);
    expect(need(keys, shapeAt(steps, 1), w, mids)).toBe(all - 200 + 40);
    expect(need(keys, shapeAt(steps, 2), w, mids)).toBe(all - 200 + 40 - 80 + 40);
    // MCP into the computer: one item less, no ⋮.
    expect(need(keys, shapeAt(steps, 3), w, mids)).toBe(all - 200 + 40 - 80 + 40 - 34 - 4);
    // The plan into ⋮: ⋮ comes in for it.
    expect(need(keys, shapeAt(steps, 5), w, mids)).toBe(need(keys, shapeAt(steps, 4), w, mids) - 50 + 34);
    // Everything in ⋮: ⋮ and the end, one spacer.
    expect(need(keys, shapeAt(steps, steps.length), w, mids)).toBe(36 + 34 + 4 * 2);
  });
  it("counts the second spacer only while a middle item is drawn", () => {
    const k = ["pc", "usage"];
    expect(need(k, shapeAt([], 0), w, mids)).toBe(34 + 80 + 36 + 4 * 3);
  });
});

describe("what fits", () => {
  const all = need(keys, shapeAt(steps, 0), w, mids);
  it("shows everything when it fits, and no ⋮", () => {
    expect(fit(all, keys, steps, w, 0, mids)).toBe(0);
    expect(fit(2000, keys, steps, w, 0, mids)).toBe(0);
  });
  it("gives up the fewest steps that fit", () => {
    expect(fit(all - 1, keys, steps, w, 0, mids)).toBe(1);
    const at = (n: number) => need(keys, shapeAt(steps, n), w, mids);
    for (let n = 1; n < steps.length; n++) if (at(n) < at(n - 1)) expect(fit(at(n), keys, steps, w, n, mids)).toBe(n);
  });
  it("puts everything in the menu when even that does not fit: Send stays", () => {
    expect(fit(10, keys, steps, w, 0, mids)).toBe(steps.length);
  });
  it("takes a step back only with slack to spare, so a boundary does not flicker", () => {
    const at1 = need(keys, shapeAt(steps, 1), w, mids);
    expect(fit(at1 - 1, keys, steps, w, 1, mids)).toBe(2);
    expect(fit(at1, keys, steps, w, 2, mids)).toBe(2);
    expect(fit(at1 + slack - 1, keys, steps, w, 2, mids)).toBe(2);
    expect(fit(at1 + slack, keys, steps, w, 2, mids)).toBe(1);
  });
  it("walks a width sweep down and back up without changing more than once per boundary", () => {
    let n = 0;
    const down: number[] = [];
    for (let a = all + 50; a >= 60; a -= 3) down.push((n = fit(a, keys, steps, w, n, mids)));
    const up: number[] = [];
    for (let a = 60; a <= all + 50; a += 3) up.push((n = fit(a, keys, steps, w, n, mids)));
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
