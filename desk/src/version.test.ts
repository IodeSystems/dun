import { describe, expect, it } from "vitest";
import { entryOf } from "./version";

describe("new desk check", () => {
  it("finds the hashed entry script", () => {
    expect(entryOf('<script type="module" crossorigin src="/assets/index-BgZ1bgjx.js"></script>')).toBe("/assets/index-BgZ1bgjx.js");
    expect(entryOf("<html></html>")).toBe("");
  });
});
