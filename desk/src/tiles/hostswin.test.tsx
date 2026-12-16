// @vitest-environment happy-dom
// The hosts window says the signals only (Carl 2026-12-15: "The hosts window
// is horrid"): short build names, and an agent's update on its own line
// only when there is one to take, one running, or one that failed.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { shortBuild } from "../hosts";
import { hostBuild } from "./HostsTile";
import { InstallLine, type Updates } from "./Updates";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("build names", () => {
  it("say a beta short, and leave the rest", () => {
    expect(shortBuild("dun v0.24.3-beta.394.ga723f97")).toBe("dun v0.24.3 beta");
    expect(shortBuild("dun v0.19.0-27")).toBe("dun v0.19.0-27");
    expect(hostBuild("v0.24.2", true)).toBe("dun-acp v0.24.2");
    expect(hostBuild("v0.24.2-beta.393.g8704fd2", false)).toBe("dun-acp v0.24.2 beta");
    expect(hostBuild("v0.24.0-3-gabc", false)).toBe("dun-acp v0.24.0-3-gabc dev");
    expect(hostBuild(undefined, false)).toBe("");
  });
});

describe("an agent's update", () => {
  const u = { ans: null, err: "", busy: false, act: () => {} } as unknown as Updates;
  const line = (x: any) => {
    const el = document.createElement("div");
    act(() => createRoot(el).render(<InstallLine x={{ id: "dun.managed", label: "dun", origin: "managed", ...x }} u={u} />));
    return el.textContent;
  };
  it("is nothing when it is current, newer or a source build", () => {
    expect(line({ state: "current" })).toBe("");
    expect(line({ state: "newer", latest: "v0.24.2" })).toBe("");
    expect(line({ state: "source" })).toBe("");
  });
  it("says one to take, with its button", () => {
    expect(line({ state: "available", latest: "v0.25.0", action: "install" })).toContain("update available: v0.25.0");
  });
});
