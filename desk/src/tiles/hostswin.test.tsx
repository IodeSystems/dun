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
  it("say an unstable build short, and leave the rest", () => {
    expect(shortBuild("dun v0.24.3-dev.394.ga723f97")).toBe("dun unstable v0.24.3-dev.394 · a723f97");
    expect(shortBuild("dun v0.24.3-beta.394.ga723f97")).toBe("dun unstable v0.24.3-beta.394 · a723f97");
    expect(shortBuild("dun v0.26.0-rc.2.dev.394.ga723f97")).toBe("dun unstable v0.26.0-rc.2.dev.394 · a723f97");
    expect(shortBuild("dun v0.26.0-rc.2")).toBe("dun v0.26.0-rc.2");
    expect(shortBuild("dun v0.19.0-27")).toBe("dun v0.19.0-27");
    expect(hostBuild("v0.24.2", true)).toBe("dun-acp v0.24.2");
    expect(hostBuild("v0.24.2-dev.393.g8704fd2", false)).toBe("dun-acp unstable v0.24.2-dev.393 · 8704fd2");
    expect(hostBuild("v0.26.0-rc.2.dev.393.g8704fd2", false)).toBe("dun-acp unstable v0.26.0-rc.2.dev.393 · 8704fd2");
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
    // The newest on its channel: the row says so.
    expect(line({ state: "current", channel: "beta", action: "install", run: { state: "current", channel: "beta", at } })).toBe("Already the newest beta.");
    expect(line({ state: "current", channel: "unstable", action: "install", run: { state: "current", channel: "unstable", at } })).toBe("Already the newest unstable build.");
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
  const ans = (more: object = {}) => ({ unstable: "v0.25.1-dev.3.gabc", installs: [], self: { current: "", state: "", release: true, auto: false }, ...more });
  it("offers three, the one followed marked", () => {
    const { el, button } = mount(ans(), "release");
    expect(el.querySelector("[aria-current]")?.textContent).toBe("Release");
    expect(el.textContent).toBe("Release · Beta · Unstable");
    expect(button("Beta")?.disabled).toBe(false);
    expect(button("Unstable")?.disabled).toBe(false);
  });
  it("does not offer Unstable where the host has no unstable build; Beta still", () => {
    const { el, button } = mount(ans({ noUnstable: "no unstable build for linux/arm64" }), "release");
    expect(button("Unstable")?.disabled).toBe(true);
    expect(button("Unstable")?.title).toBe("no unstable build for linux/arm64");
    expect(button("Beta")?.disabled).toBe(false);
    expect(el.textContent).toContain("no unstable build for linux/arm64");
  });
  it("does not offer Unstable before it is known", () => {
    const { button } = mount(ans({ unstable: undefined }), "beta");
    expect(button("Unstable")?.disabled).toBe(true);
    expect(button("Release")?.disabled).toBe(false);
  });
  it("says what a switch means once, then switches", () => {
    for (const [to, words] of [
      ["Beta", "dun-acp on Beta: signed release candidates."],
      ["Unstable", "dun-acp on Unstable: unsigned builds of dev that passed CI."],
    ]) {
      const { el, acts, button } = mount(ans(), "release");
      act(() => button(to)!.click());
      expect(el.textContent).toContain(words);
      expect(el.textContent).not.toContain("lower");
      const bs = [...el.querySelectorAll("button")].map((b) => b.textContent);
      expect(bs).toEqual(["Cancel", "Switch"]);
      act(() => button("Switch")!.click());
      expect(acts).toEqual([["channel", { id: "self", channel: to.toLowerCase() }]]);
    }
  });
  it("says a more stable channel's newest installs, lower or not", () => {
    const { el, button } = mount(ans(), "unstable");
    act(() => button("Beta")!.click());
    expect(el.textContent).toContain("dun-acp on Beta: signed release candidates. It installs now, even if its version is lower than this one.");
    act(() => button("Cancel")!.click());
    act(() => button("Release")!.click());
    expect(el.textContent).toContain("dun-acp on Release: the newest signed release. It installs now, even if its version is lower than this one.");
    act(() => button("Cancel")!.click());
    expect(el.querySelector("[aria-current]")?.textContent).toBe("Unstable");
  });
});
