import { describe, expect, it } from "vitest";
import { crumbs, sortEntries } from "./files";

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
});
