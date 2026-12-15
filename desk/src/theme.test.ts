// @vitest-environment happy-dom
import { describe, expect, it } from "vitest";
import { THEMES, getTheme, nextTheme, type Theme } from "./theme";

describe("theme", () => {
  it("defaults to amber when nothing is stored", () => {
    expect(getTheme()).toBe("amber");
  });

  it("walks the ring and comes home", () => {
    let t: Theme = THEMES[0];
    for (const want of [...THEMES.slice(1), THEMES[0]]) {
      t = nextTheme(t);
      expect(t).toBe(want);
    }
  });
});