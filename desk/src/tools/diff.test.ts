import { describe, expect, it } from "vitest";
import { editRows, hunks, lineDiff, lines } from "./diff";

const kinds = (rows: { kind: string; text: string }[]) => rows.map((r) => r.kind + r.text).join("|");

describe("lineDiff", () => {
  it("keeps, removes and adds with line numbers", () => {
    const r = lineDiff(["a", "b", "c"], ["a", "x", "c", "d"]);
    expect(kinds(r)).toBe(" a|-b|+x| c|+d");
    expect(r.map((x) => [x.oldNo ?? null, x.newNo ?? null])).toEqual([[1, 1], [2, null], [null, 2], [3, 3], [null, 4]]);
  });
  it("handles empty sides", () => {
    expect(kinds(lineDiff([], ["a"]))).toBe("+a");
    expect(kinds(lineDiff(["a"], []))).toBe("-a");
    expect(kinds(lineDiff([], []))).toBe("");
  });
  it("finds the moved-around common lines", () => {
    expect(kinds(lineDiff(["x", "a", "b"], ["a", "b", "y"]))).toBe("-x| a| b|+y");
  });
});

describe("hunks", () => {
  it("keeps three lines of context and counts the rest", () => {
    const a = Array.from({ length: 20 }, (_, i) => "l" + i);
    const b = [...a];
    b[10] = "changed";
    const h = hunks(lineDiff(a, b));
    expect(h[0]).toEqual({ kind: "gap", text: "7 unchanged lines" });
    expect(kinds(h.slice(1, -1))).toBe(" l7| l8| l9|-l10|+changed| l11| l12| l13");
    expect(h[h.length - 1]).toEqual({ kind: "gap", text: "6 unchanged lines" });
  });
});

describe("editRows", () => {
  it("counts an edit and finds its first line", () => {
    const e = editRows("a\nb\nc\n", "a\nB\nc\n");
    expect([e.added, e.removed, e.firstLine]).toEqual([1, 1, 2]);
  });
  it("shows a new file whole", () => {
    const e = editRows(null, "x\ny\n");
    expect(kinds(e.rows)).toBe("+x|+y");
    expect(e.firstLine).toBe(1);
  });
  it("reads a final newline as ending a line", () => {
    expect(lines("a\nb\n")).toEqual(["a", "b"]);
    expect(lines("")).toEqual([]);
  });
});
