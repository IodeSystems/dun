import { describe, expect, it } from "vitest";
import { entryOf, newDeskWords, releaseLabel } from "./version";

describe("new desk check", () => {
  it("finds the hashed entry script", () => {
    expect(entryOf('<script type="module" crossorigin src="/assets/index-BgZ1bgjx.js"></script>')).toBe("/assets/index-BgZ1bgjx.js");
    expect(entryOf("<html></html>")).toBe("");
  });
});

describe("release label", () => {
  it("names a release, and says when a build is not one", () => {
    expect(releaseLabel("v0.20.0", true)).toBe("dun-acp v0.20.0");
    expect(releaseLabel("v0.19.0-4-gabc1234", false)).toBe("dun-acp v0.19.0-4-gabc1234 · development build");
    expect(releaseLabel("dev", false)).toContain("development build");
    expect(releaseLabel(undefined, undefined)).toBe("");
  });
});

describe("the reload bar", () => {
  it("names the dun-acp the new desk came with", () => {
    expect(newDeskWords("v0.21.0")).toBe("dun-acp updated to v0.21.0 — reload to get the new desk.");
    expect(newDeskWords("")).toBe("A new version of the desk is ready.");
  });
});
