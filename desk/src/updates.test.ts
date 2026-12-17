import { describe, expect, it } from "vitest";
import { actionLabel, channelAsk, channelBlocked, freshResult, hasUpdate, originWords, RUN_SHOWN_MS, runWords, selfWords, stateWords, type InstallUpdate } from "./updates";

describe("updates", () => {
  it("says where an install stands", () => {
    expect(stateWords("available", "v0.20.0", "v0.21.0")).toBe("update available: v0.21.0");
    expect(stateWords("current")).toBe("up to date");
    expect(stateWords("newer", "v0.22.0", "v0.21.0")).toBe("newer than the release (v0.21.0)");
    expect(stateWords("source", "v0.19.0-27")).toBe("can't tell (a source build)");
    expect(stateWords("unknown", "dev")).toBe("can't tell");
    expect(originWords("go install")).toBe("go install");
    expect(originWords("whatever")).toBe("installed some other way");
  });

  it("offers a button only where dun-acp may run the update", () => {
    const u = (o: Partial<InstallUpdate>): InstallUpdate => ({ id: "x", label: "x", origin: "release", state: "available", ...o });
    expect(actionLabel(u({ action: "self-update" }))).toBe("Update");
    expect(actionLabel(u({ action: "self-update", state: "current" }))).toBe("");
    expect(actionLabel(u({ action: "release-install" }))).toBe("Update");
    expect(actionLabel(u({ action: "release-install", state: "current" }))).toBe("");
    expect(actionLabel(u({ origin: "managed", action: "install" }))).toBe("Update now");
    expect(actionLabel(u({ origin: "go install", command: "go install …" }))).toBe("");
    expect(actionLabel(u({ origin: "source", state: "source" }))).toBe("");
  });

  it("says a run's result", () => {
    expect(runWords({ state: "done", from: "v0.20.0", to: "v0.21.0" })).toBe("Updated from v0.20.0 to v0.21.0.");
    expect(runWords({ state: "done", to: "v0.21.0", auto: true })).toBe("Updated to v0.21.0 (automatically).");
    expect(runWords({ state: "failed", error: "bad key" })).toBe("Update failed: bad key");
    expect(runWords({ state: "done", from: "v0.19.0", to: "v0.20.3", prev: "/home/c/.local/bin/dun.prev" })).toBe("Updated to v0.20.3 (the old one kept as dun.prev).");
    expect(runWords({ state: "running" })).toBe("Updating…");
    expect(runWords({ state: "running", done: 50, total: 100 })).toBe("Updating… 50%");
    expect(runWords(undefined)).toBe("");
  });

  it("says which channel's newest a run found", () => {
    expect(runWords({ state: "current" })).toBe("Already the newest release.");
    expect(runWords({ state: "current", channel: "release" })).toBe("Already the newest release.");
    expect(runWords({ state: "current", channel: "beta" })).toBe("Already the newest beta.");
    expect(runWords({ state: "current", channel: "unstable" })).toBe("Already the newest unstable build.");
    expect(stateWords("newer", "v0.24.3-dev.470", "v0.24.3-dev.459", "unstable")).toBe("newer than the unstable build (v0.24.3-dev.459)");
    expect(stateWords("newer", "v0.25.0", "v0.25.0-rc.2", "beta")).toBe("newer than the beta (v0.25.0-rc.2)");
  });

  it("keeps a run's result on its row for a while after it ends", () => {
    const now = Date.parse("2026-12-17T12:00:00Z");
    const at = (ms: number) => new Date(now - ms).toISOString();
    expect(freshResult({ state: "current", at: at(1000) }, now)).toBe(true);
    expect(freshResult({ state: "done", at: at(1000) }, now)).toBe(true);
    expect(freshResult({ state: "current", at: at(RUN_SHOWN_MS + 1) }, now)).toBe(false);
    expect(freshResult({ state: "current" }, now)).toBe(false);
    expect(freshResult({ state: "running", at: at(1000) }, now)).toBe(false);
    expect(freshResult({ state: "failed", at: at(1000) }, now)).toBe(false);
    expect(freshResult(undefined, now)).toBe(false);
  });

  it("says what a channel switch means, and when one cannot be chosen", () => {
    expect(channelAsk("beta", "dun")).toBe("dun on Beta: signed release candidates.");
    expect(channelAsk("unstable", "dun")).toBe("dun on Unstable: unsigned builds of dev that passed CI.");
    expect(channelAsk("release", "dun", "beta")).toBe("dun on Release: the newest signed release. It installs now, even if its version is lower than this one.");
    expect(channelAsk("beta", "dun", "unstable")).toBe("dun on Beta: signed release candidates. It installs now, even if its version is lower than this one.");
    expect(channelAsk("unstable", "dun", "beta")).toBe("dun on Unstable: unsigned builds of dev that passed CI.");
    const self = { current: "", state: "", release: true, auto: false };
    expect(channelBlocked(null, "unstable")).toBe("no unstable info");
    expect(channelBlocked({ installs: [], available: 0, self }, "unstable")).toBe("no unstable info");
    expect(channelBlocked({ unstable: "v1.0.0-dev.1", noUnstable: "no unstable build for linux/arm64", installs: [], available: 0, self }, "unstable")).toBe("no unstable build for linux/arm64");
    expect(channelBlocked({ unstable: "v1.0.0-dev.1", installs: [], available: 0, self }, "unstable")).toBe("");
    // Beta is built wherever a release is: offered before anything is known of it.
    expect(channelBlocked(null, "beta")).toBe("");
    expect(channelBlocked({ installs: [], available: 0, self }, "beta")).toBe("");
    expect(channelBlocked(null, "release")).toBe("");
  });

    it("badges a host with an update", () => {
    expect(hasUpdate({ available: 1 })).toBe(true);
    expect(hasUpdate({ available: 0 })).toBe(false);
    expect(hasUpdate(undefined)).toBe(false);
  });

  it("names dun-acp's own state", () => {
    expect(selfWords({ current: "v0.20.0", latest: "v0.21.0", state: "available", release: true, auto: true })).toBe("dun-acp v0.20.0 · update available: v0.21.0");
    expect(selfWords({ current: "v0.19.0-3-gabc", state: "unknown", release: false, auto: false })).toBe("dun-acp v0.19.0-3-gabc · development build");
    expect(selfWords({ current: "v0.20.4-dev.12.g1a2b3c4", state: "unknown", release: false, channel: "unstable", auto: true })).toBe("dun-acp unstable v0.20.4-dev.12 · 1a2b3c4 · channel unstable");
    expect(selfWords({ current: "v0.21.0-rc.1", state: "unknown", release: true, channel: "unstable", auto: true })).toBe("dun-acp v0.21.0-rc.1 · channel unstable");
    expect(selfWords({ current: "v0.20.3", state: "unknown", release: true, channel: "beta", auto: true })).toBe("dun-acp v0.20.3 · channel beta");
  });
});
