// @vitest-environment happy-dom
// The hosts window says the signals only (Carl 2026-12-15: "The hosts window
// is horrid"): short build names, and an agent's update on its own line
// only when there is one to take, one running, or one that failed.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { shortBuild } from "../hosts";
import { hostBuild } from "./hostwin";
import { ChannelChoice, InstallLine, type Updates } from "./Updates";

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
  it("says what a press just found, and offers it no more", () => {
    const at = new Date().toISOString();
    // The newest beta, current on its channel: the row says so.
    expect(line({ state: "current", channel: "beta", action: "install", run: { state: "current", channel: "beta", at } })).toBe("Already the newest beta.");
    // Still offered by an older check: the result, not the button.
    expect(line({ state: "available", latest: "v0.25.0", action: "install", run: { state: "current", at } })).toBe("Already the newest release.");
    // Long ago: nothing.
    expect(line({ state: "current", action: "install", run: { state: "current", at: "2026-01-01T00:00:00Z" } })).toBe("");
    // A refusal stays.
    expect(line({ state: "available", latest: "v0.25.0", action: "self-update", run: { state: "failed", error: "not a release build" } })).toContain("Update failed: not a release build");
  });
});

describe("a channel choice", () => {
  const mount = (ans: any, channel: string) => {
    const acts: any[] = [];
    const u = { ans, err: "", busy: false, act: (a: string, b: unknown) => acts.push([a, b]) } as unknown as Updates;
    const el = document.createElement("div");
    act(() => createRoot(el).render(<ChannelChoice id="self" what="dun-acp" channel={channel} u={u} />));
    const button = (t: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === t) as HTMLButtonElement | undefined;
    return { el, acts, button };
  };
  it("marks the one followed and offers the other", () => {
    const { el, button } = mount({ beta: "v0.25.1-beta.3", installs: [] }, "release");
    expect(el.querySelector("[aria-current]")?.textContent).toBe("Release");
    expect(button("Beta")?.disabled).toBe(false);
  });
  it("does not offer Beta where the host has no beta build", () => {
    const { el, button } = mount({ beta: "v0.25.1-beta.3", noBeta: "no beta build for darwin/arm64", installs: [] }, "release");
    expect(button("Beta")?.disabled).toBe(true);
    expect(el.textContent).toContain("no beta build for darwin/arm64");
  });
  it("says what a switch means once, then switches", () => {
    const { el, acts, button } = mount({ beta: "v0.25.1-beta.3", installs: [] }, "release");
    act(() => button("Beta")!.click());
    expect(el.textContent).toContain("dun-acp on Beta: unsigned builds of dev that passed CI.");
    const bs = [...el.querySelectorAll("button")].map((b) => b.textContent);
    expect(bs).toEqual(["Cancel", "Switch"]);
    act(() => button("Switch")!.click());
    expect(acts).toEqual([["channel", { id: "self", channel: "beta" }]]);
  });
  it("says back to Release installs the newest release, lower or not", () => {
    const { el, button } = mount({ beta: "v0.25.1-beta.3", installs: [] }, "beta");
    act(() => button("Release")!.click());
    expect(el.textContent).toContain("the newest signed release installs, even if its version is lower than this beta");
    act(() => button("Cancel")!.click());
    expect(el.querySelector("[aria-current]")?.textContent).toBe("Beta");
  });
});
