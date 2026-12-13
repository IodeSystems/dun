import { describe, expect, it } from "vitest";
import type { HostInfo } from "../hosts";
import { newSession, type Session } from "../session";
import type { State, Win } from "../store";
import * as wm from "../wm";
import { drawerSettle, navModel, newSessionTarget, OLDER_ENDED_MS, OLDER_IDLE_MS, sessionTip } from "./model";
import type { Logged } from "../recent";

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
    expect(m).toEqual({ sessions: [], listed: [], older: [], clearable: [], windows: [], hosts: [], waiting: 0, working: 0 });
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

describe("tidying the list", () => {
  const now = Date.parse("2026-12-11T12:00:00Z");
  const log = (id: string, ago: number): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/w", updated: new Date(now - ago).toISOString(), size: 1, live: true });

  it("folds closed idle sessions after 3 days and ended ones after a day; never one with a window, working or waiting", () => {
    const st = desk();
    const s5 = newSession("s5", "fake", "/w/eps", "box"); // closed, idle
    const s6 = newSession("s6", "fake", "/w/zeta", "box"); // closed, idle, recent
    const s7 = newSession("s7", "fake", "/w/eta", "box"); // closed, idle, no log: age unknown
    st.sessions = { ...st.sessions, [s5.key]: s5, [s6.key]: s6, [s7.key]: s7 };
    const day = 86400_000;
    const logged = { box: [log("s1", 9 * day), log("s2", 9 * day), log("s3", 9 * day), log("s4", OLDER_ENDED_MS + 1000), log("s5", OLDER_IDLE_MS + 1000), log("s6", 2 * day)] };
    const m = navModel(st, logged, now);
    expect(m.older.map((n) => n.s.id)).toEqual(["s5", "s4"]); // ended last, as in the list
    expect(m.listed.map((n) => n.s.id)).toEqual(["s1", "s2", "s3", "s6", "s7"]); // s1, s2 have windows; s3 works
    expect(m.sessions).toHaveLength(7);
    expect(m.sessions.find((n) => n.s.id === "s5")?.at).toBe(now - OLDER_IDLE_MS - 1000);
  });

  it("an ended one less than a day old is still listed", () => {
    const m = navModel(desk(), { box: [log("s4", OLDER_ENDED_MS - 1000)] }, now);
    expect(m.older).toEqual([]);
  });

  it("Remove N takes the ended and the closed idle ones, not windows, working or waiting ones", () => {
    const st = desk();
    const s5 = newSession("s5", "fake", "/w/eps", "box");
    const s6 = { ...newSession("s6", "fake", "/w/zeta", "box"), connected: false }; // reconnecting
    st.sessions = { ...st.sessions, [s5.key]: s5, [s6.key]: s6 };
    expect(navModel(st, {}, now).clearable).toEqual([s5.key, "box/fake/s4"]);
  });
});

describe("a session's name and snippet", () => {
  const logged = (sessionId: string, more: Partial<Logged>): Record<string, Logged[]> => ({
    box: [{ host: "box", agent: "fake", sessionId, cwd: "/w", updated: new Date(0).toISOString(), size: 1, live: false, ...more }],
  });
  it("is named by its folder when it has no title, not its agent, host or first prompt", () => {
    const st = desk();
    const m = navModel(st);
    const by = (id: string) => m.sessions.find((n) => n.s.id === id)!;
    expect(by("s2").title).toBe("beta"); // "/w/beta/": the trailing slash is not the name
    expect(by("s1").title).toBe("Fix the build");
  });
  it("shows what it asks, else its last message, else its host's log's", () => {
    const st = desk();
    const s1 = st.sessions["box/fake/s1"];
    st.sessions["box/fake/s1"] = { ...s1, items: [{ kind: "user", text: "fix it" }, { kind: "agent", text: "Fixed\n  the  build." }] };
    const m = navModel(st, logged("s3", { last: "Running the suite", prompt: "first" }));
    const by = (id: string) => m.sessions.find((n) => n.s.id === id)!;
    expect(by("s1").snippet).toBe("Fixed the build.");
    expect(by("s2").snippet).toBe("The agent asks"); // waiting: its question
    expect(by("s3").snippet).toBe("Running the suite"); // not attached: the log's
    expect(by("s4").snippet).toBe("");
    expect(navModel(st, logged("s3", { prompt: "first" })).sessions.find((n) => n.s.id === "s3")!.snippet).toBe("first"); // an older gateway: its prompt
  });
});
