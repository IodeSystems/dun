import { describe, expect, it } from "vitest";
import { entryOf, newDeskWords, releaseLabel, releaseTitle } from "./version";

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
  it("names a beta with its short sha", () => {
    expect(releaseLabel("v0.20.4-beta.12.g1a2b3c4", false)).toBe("dun-acp beta v0.20.4-beta.12 · 1a2b3c4");
    expect(releaseLabel("v0.20.4-beta.12", false)).toBe("dun-acp beta v0.20.4-beta.12");
    expect(releaseTitle("v0.20.4-beta.12.g1a2b3c4", false)).toContain("beta");
    expect(releaseTitle("v0.20.4", true)).toBe("A signed dun release");
    expect(releaseLabel("v0.20.4-betamax", false)).toContain("development build");
  });
});

describe("the reload bar", () => {
  it("names the dun-acp the new desk came with", () => {
    expect(newDeskWords("v0.21.0")).toBe("dun-acp updated to v0.21.0 — reload to get the new desk.");
    expect(newDeskWords("")).toBe("A new version of the desk is ready.");
  });
});
