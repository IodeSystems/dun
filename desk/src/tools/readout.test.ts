import { describe, expect, it } from "vitest";
import { readout } from "./readout";

describe("readout", () => {
  it("takes bare text as the code", () => {
    expect(readout("package a\n\nfunc A() {}\n")).toEqual({ head: [], gutter: ["", "", ""], nums: ["", "", ""], code: "package a\n\nfunc A() {}", tail: [] });
  });
  it("takes a fence off", () => {
    const r = readout("```\npackage a\n```");
    expect(r.head).toEqual([]);
    expect(r.tail).toEqual([]);
    expect(r.code).toBe("package a");
  });
  it("takes line numbers off, after a header line", () => {
    const r = readout("desk/src/a.ts: 3 lines\n1\t// one\n2\tconst a = 1;\n3\t");
    expect(r.head).toEqual(["desk/src/a.ts: 3 lines"]);
    expect(r.gutter).toEqual(["1\t", "2\t", "3\t"]);
    expect(r.code).toBe("// one\nconst a = 1;\n");
  });
  it("reads Claude Code's arrows inside a fence", () => {
    const r = readout("````\n     9→func A() {\n    10→}\n````");
    expect(r.head).toEqual([]);
    expect(r.gutter).toEqual(["     9→", "    10→"]);
    expect(r.nums).toEqual(["9", "10"]);
    expect(r.code).toBe("func A() {\n}");
  });
  it("leaves lines alone that are not all numbered", () => {
    const r = readout("1\tone\ntwo\n3\tthree");
    expect(r.gutter).toEqual(["", "", ""]);
    expect(r.code).toBe("1\tone\ntwo\n3\tthree");
  });
});
