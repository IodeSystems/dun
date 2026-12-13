import { describe, expect, it } from "vitest";
import { showsSnippet } from "./snippet";

describe("the side bar's snippet setting", () => {
  it("names only: none; while active: waiting and working; always: every row", () => {
    const all = ["waiting", "working", "idle", "detached", "disconnected", "ended"] as const;
    expect(all.filter((s) => showsSnippet("names", s))).toEqual([]);
    expect(all.filter((s) => showsSnippet("active", s))).toEqual(["waiting", "working"]);
    expect(all.filter((s) => showsSnippet("always", s))).toEqual([...all]);
  });
});
