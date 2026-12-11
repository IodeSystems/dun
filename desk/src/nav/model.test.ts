import { describe, expect, it } from "vitest";
import type { HostInfo } from "../hosts";
import { newSession, type Session } from "../session";
import type { State, Win } from "../store";
import * as wm from "../wm";
import { drawerSettle, navModel, newSessionTarget, sessionTip } from "./model";

const hosts: HostInfo[] = [
  { name: "far", reachable: false, error: "dial: refused", agents: [] },
  { name: "box", self: true, reachable: true, home: "/home/me", agents: [{ name: "fake", running: true }, { name: "other", running: false }] },
];

function desk(): State {
  const a = { ...newSession("s1", "fake", "/w/alpha", "box"), title: "Fix the build" } as Session;
  const b = { ...newSession("s2", "fake", "/w/beta/", "box"), ask: { method: "x", params: {}, answer: () => {} } } as Session;
  const c = { ...newSession("s3", "fake", "/w/gamma", "box"), working: true } as Session;
  const d = { ...newSession("s4", "fake", "/w/delta", "box"), ended: "the agent exited" } as Session;
  const wa: Win = { id: "wa", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s1", cwd: "/w/alpha" };
  const wb: Win = { id: "wb", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s2", cwd: "/w/beta/" };
  const t: Win = { id: "t1", kind: "terminal", host: "box", cwd: "/w/alpha", title: "vim" };
  const f: Win = { id: "f1", kind: "files", host: "box", root: "/w/alpha", path: "/w/alpha/src" };
  const gone: Win = { id: "b1", kind: "browser", host: "box", browser: "x" }; // in wins, not on the tiles
  let layout = wm.open(wm.empty, "wa");
  layout = wm.open(layout, "t1", "right");
  layout = wm.open(layout, "f1", "tab");
  layout = wm.open(layout, "wb", "down");
  return {
    host: "box",
    hosts,
    conns: { "box/fake": "open" },
    sessions: { [d.key]: d, [a.key]: a, [b.key]: b, [c.key]: c },
    wins: { wa, wb, t1: t, f1: f, b1: gone },
    layout,
    phone: false,
  } as unknown as State;
}

describe("navModel", () => {
  it("lists the sessions in the desk's order, ended last, with their windows", () => {
    const m = navModel(desk());
    expect(m.sessions.map((s) => [s.s.id, s.status, s.title, s.win ?? null, s.current])).toEqual([
      ["s1", "idle", "Fix the build", "wa", false],
      ["s2", "waiting", "beta", "wb", true], // focused: opened last
      ["s3", "working", "gamma", null, false], // closed, still running
      ["s4", "ended", "delta", null, false],
    ]);
    expect(m.waiting).toBe(1);
    expect(m.working).toBe(1);
  });

  it("lists the other windows on the tiles, shown and focused marked", () => {
    const m = navModel(desk());
    expect(m.windows.map((w) => [w.id, w.kind, w.title, w.detail, w.shown, w.current])).toEqual([
      ["t1", "terminal", "Terminal: vim", "/w/alpha", false, false], // f1 is its tile's active tab
      ["f1", "files", "Files: src", "/w/alpha/src", true, false],
    ]);
  });

  it("lists the hosts with their agents' states", () => {
    const m = navModel(desk());
    expect(m.hosts.map((h) => [h.name, h.self, h.reachable, h.agents.map((a) => `${a.name}:${a.state}`)])).toEqual([
      ["far", false, false, []],
      ["box", true, true, ["fake:open", "other:not started"]],
    ]);
    expect(m.hosts[0].error).toBe("dial: refused");
  });

  it("is empty for a new desk", () => {
    const m = navModel({ host: "box", hosts: [], conns: {}, sessions: {}, wins: {}, layout: wm.empty });
    expect(m).toEqual({ sessions: [], windows: [], hosts: [], waiting: 0, working: 0 });
  });
});

describe("newSessionTarget", () => {
  it("starts like the focused session", () => {
    expect(newSessionTarget(desk())).toEqual({ host: "box", agent: "fake", cwd: "/w/beta/" });
  });

  it("else with this gateway's first agent, where it last started, else its home", () => {
    const st = { ...desk(), layout: wm.activate(desk().layout, "t1") };
    expect(newSessionTarget(st)).toEqual({ host: "box", agent: "fake", cwd: "/home/me" });
    expect(newSessionTarget(st, (h, a) => (h === "box" && a === "fake" ? "/w/last" : ""))).toEqual({ host: "box", agent: "fake", cwd: "/w/last" });
  });

  it("is null when no agent answers", () => {
    const st = { ...desk(), layout: wm.empty, hosts: [hosts[0]] };
    expect(newSessionTarget(st)).toBeNull();
  });
});

describe("drawerSettle", () => {
  it("opens from the edge past a third of its width, or on a flick", () => {
    expect(drawerSettle(90, 0.1, 300, "closed")).toBe("closed");
    expect(drawerSettle(120, 0.1, 300, "closed")).toBe("open");
    expect(drawerSettle(40, 0.9, 300, "closed")).toBe("open");
    expect(drawerSettle(10, 0.9, 300, "closed")).toBe("closed"); // a twitch, not a flick
    expect(drawerSettle(200, -0.8, 300, "closed")).toBe("open"); // far enough, though it turned back
  });

  it("closes when swiped back the same way", () => {
    expect(drawerSettle(-80, -0.1, 300, "open")).toBe("open");
    expect(drawerSettle(-120, -0.1, 300, "open")).toBe("closed");
    expect(drawerSettle(-40, -0.9, 300, "open")).toBe("closed");
    expect(drawerSettle(40, 0.9, 300, "open")).toBe("open");
  });
});

describe("sessionTip", () => {
  it("says what the session is and whether it is closed", () => {
    const m = navModel(desk());
    expect(sessionTip(m.sessions[0], "idle")).toBe("Fix the build · fake @ box · idle");
    expect(sessionTip(m.sessions[2], "working")).toBe("gamma · fake @ box · closed, working");
  });
});
