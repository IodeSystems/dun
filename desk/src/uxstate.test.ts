// @vitest-environment happy-dom
import { describe, expect, it } from "vitest";
import { selectionOf } from "./uxstate";

describe("selectionOf", () => {
  it("reads the selection bin/graph-view --render puts in the address", () => {
    // tools/graphview hashOf: JSON, query-escaped, spaces as %20
    const h = "#ux=" + encodeURIComponent(JSON.stringify({ view: "asks", context: "site", ask: "Write a launch checklist" }));
    expect(selectionOf(h)).toEqual({ view: "asks", context: "site", ask: "Write a launch checklist" });
  });
  it("is nothing when the address has none", () => {
    expect(selectionOf("")).toBeUndefined();
    expect(selectionOf("#plans")).toBeUndefined();
  });
});
