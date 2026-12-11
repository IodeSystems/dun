import { describe, expect, it } from "vitest";
import { agentLabel, agentsOf, defaultAgentOf, progressText, splitLabel, type HostInfo } from "../hosts";
import { newSessionTarget, navModel } from "../nav/model";
import type { State } from "../store";
import * as wm from "../wm";

const box: HostInfo = {
  name: "box",
  reachable: true,
  home: "/home/me",
  defaultAgent: "dun.managed",
  agents: [
    { name: "dun.local-bin", running: false, version: "v0.19.0-27-g9ae9b170", label: "dun v0.19.0-27 · ~/.local/bin (source build)", source: "PATH" },
    { name: "claude.local-bin", running: false, label: "Claude Code v0.12.0 · ~/.local/bin", source: "PATH" },
    { name: "dun.managed", running: false, version: "v0.20.0", label: "dun v0.20.0 · managed", source: "managed", default: true },
    { name: "broken", running: false, error: "did not answer initialize within 10s" },
  ],
};

describe("a host's agents", () => {
  it("lists those that may start a session, the default first", () => {
    expect(agentsOf(box).map((a) => a.name)).toEqual(["dun.managed", "dun.local-bin", "claude.local-bin"]);
    expect(defaultAgentOf(box)?.name).toBe("dun.managed");
    expect(defaultAgentOf({ ...box, defaultAgent: undefined, agents: box.agents.map((a) => ({ ...a, default: false })) })?.name).toBe("dun.local-bin");
    expect(defaultAgentOf({ name: "x", reachable: true, agents: [] })).toBeUndefined();
  });

  it("labels each by what it is and where", () => {
    expect(splitLabel(box.agents[0])).toEqual(["dun v0.19.0-27", "~/.local/bin (source build)"]);
    expect(splitLabel({ name: "fake", running: false })).toEqual(["fake", ""]); // an older gateway
    expect(agentLabel(box.agents[2])).toBe("dun v0.20.0 · managed");
  });

  it("says how far an install got", () => {
    expect(progressText({ state: "running" })).toBe("");
    expect(progressText({ state: "running", done: 1 << 20, total: 4 << 20 })).toBe("1.0 of 4.0 MB");
  });

  it("starts New session with the default, in the nav and on the rail", () => {
    const st = { host: "box", hosts: [box], conns: {}, wins: {}, sessions: {}, layout: wm.empty } as unknown as State;
    expect(newSessionTarget(st)).toEqual({ host: "box", agent: "dun.managed", cwd: "/home/me" });
    const nav = navModel(st).hosts[0];
    expect(nav.agents.map((a) => [a.name, a.what, a.where, a.default])).toEqual([
      ["dun.managed", "dun v0.20.0", "managed", true],
      ["dun.local-bin", "dun v0.19.0-27", "~/.local/bin (source build)", false],
      ["claude.local-bin", "Claude Code v0.12.0", "~/.local/bin", false],
    ]);
    // a host with none is skipped for the next one with one
    const bare: HostInfo = { name: "bare", reachable: true, agents: [], agentSetup: { install: ["dun"] } };
    expect(newSessionTarget({ ...st, host: "bare", hosts: [bare, box] } as State)?.agent).toBe("dun.managed");
  });
});
