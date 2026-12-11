import { describe, expect, it } from "vitest";
import { crumbs, filterEntries, searchTree, sortEntries, treeEntries } from "./files";

describe("files window", () => {
  it("lists folders first, names as people sort them", () => {
    const got = sortEntries([
      { name: "b10.go", dir: false },
      { name: "src", dir: true },
      { name: "B2.go", dir: false },
      { name: ".git", dir: true },
    ]).map((e) => e.name);
    expect(got).toEqual([".git", "src", "B2.go", "b10.go"]);
  });
  it("steps from the root down", () => {
    expect(crumbs("/w/proj/", "/w/proj")).toEqual([{ name: "proj", path: "/w/proj" }]);
    expect(crumbs("/w/proj", "/w/proj/a/b")).toEqual([
      { name: "proj", path: "/w/proj" },
      { name: "a", path: "/w/proj/a" },
      { name: "b", path: "/w/proj/a/b" },
    ]);
    expect(crumbs("/w/proj", "/w/projX")).toEqual([{ name: "proj", path: "/w/proj" }]);
  });
  it("filters a folder fuzzily, the best first", () => {
    const es = sortEntries([
      { name: "main.go", dir: false },
      { name: "Makefile", dir: false },
      { name: "internal", dir: true },
      { name: "README.md", dir: false },
      { name: "mobile", dir: true },
    ]);
    expect(filterEntries("", es)).toBe(es);
    expect(filterEntries("ma", es).map((e) => e.name)).toEqual(["main.go", "Makefile"]);
    expect(filterEntries("mk", es).map((e) => e.name)).toEqual(["Makefile"]);
    // A name's start beats a match inside it; equal scores put folders first.
    expect(filterEntries("m", es).map((e) => e.name)).toEqual(["mobile", "main.go", "Makefile", "README.md"]);
    expect(filterEntries("i", [{ name: "ix", dir: false }, { name: "iy", dir: true }]).map((e) => e.name)).toEqual(["iy", "ix"]);
    expect(filterEntries("zz", es)).toEqual([]);
  });
  it("searches the whole tree, folders included", () => {
    const t = treeEntries(["desk/src/App.tsx", "desk/src/tiles/files.ts", "go.mod"]);
    expect(t).toEqual(["desk/", "desk/src/", "desk/src/tiles/", "desk/src/App.tsx", "desk/src/tiles/files.ts", "go.mod"]);
    expect(searchTree("tiles", t)[0]).toBe("desk/src/tiles/");
    expect(searchTree("files", t)[0]).toBe("desk/src/tiles/files.ts");
    expect(searchTree("", t)).toEqual([]);
    expect(searchTree("f", t, 1)).toHaveLength(1);
  });
});
