import { describe, expect, it } from "vitest";
import type { HostInfo } from "../hosts";
import { newSession, sessionState, type Session } from "../session";
import type { State, Win } from "../store";
import * as wm from "../wm";
import { drawerSettle, navModel, newSessionTarget, RECENT_MAX, sessionTip } from "./model";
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
    expect(m.busy).toBe(1);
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
    expect(m).toEqual({ sessions: [], favorites: [], needsYou: [], working: [], recent: [], rail: [], rest: 0, windows: [], hosts: [], waiting: 0, busy: 0 });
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

describe("the groups: Favorites, Needs you, Working, Recent, and All sessions (N)", () => {
  const now = Date.parse("2026-12-12T12:00:00Z");
  const log = (id: string, ago: number, more: Partial<Logged> = {}): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/w/" + id, updated: new Date(now - ago).toISOString(), size: 1, live: false, ...more });
  const ids = (ns: { s: Session }[]) => ns.map((n) => n.s.id);
  const fav = (id: string, cwd = "/w/" + id) => ({ host: "box", agent: "fake", sessionId: id, cwd });

  it("lists each session once, in the first group it belongs to, by its state; an ended one only as a favorite", () => {
    const m = navModel(desk());
    expect(ids(m.needsYou)).toEqual(["s2"]); // a question waits
    expect(ids(m.working)).toEqual(["s3"]);
    expect(ids(m.recent)).toEqual(["s1"]); // its turn ended; its window does not matter
    expect(m.favorites).toEqual([]);
    expect(m.rest).toBe(1); // s4 ended: in the switcher, not listed
    const f = navModel(desk(), {}, [fav("s3"), fav("s4")]);
    expect(ids(f.favorites)).toEqual(["s3", "s4"]); // the person's order, whatever their state
    expect(ids(f.working)).toEqual([]);
    const all = [...f.favorites, ...f.needsYou, ...f.working, ...f.recent].map((n) => n.key);
    expect(new Set(all).size).toBe(all.length);
    expect(ids(f.rail)).toEqual(["s3", "s4", "s2"]); // the collapsed rail: favorites, needs you, working
  });

  it("puts a finished plan under Needs you after the questions, and a turn on a plan under Working", () => {
    const st = desk();
    const done = { ...newSession("p1", "fake", "/w/p1", "box"), plan: [{ content: "a", status: "completed" }] };
    const onPlan = { ...newSession("p2", "fake", "/w/p2", "box"), working: true, plan: [{ content: "a", status: "completed" }, { content: "b", status: "in_progress" }] };
    st.sessions = { [done.key]: done, ...st.sessions, [onPlan.key]: onPlan };
    const m = navModel(st);
    expect(m.needsYou.map((n) => [n.s.id, n.state])).toEqual([["s2", "interaction"], ["p1", "plan-finished"]]);
    expect(m.working.map((n) => [n.s.id, n.state])).toEqual([["s3", "working"], ["p2", "plan-working"]]);
  });

  it("caps Recent at RECENT_MAX, the most recently active first; the rest are counted", () => {
    const st = desk();
    const logs: Logged[] = [];
    for (let i = 0; i < 20; i++) {
      const s = newSession("k" + i, "fake", "/w/k" + i, "box");
      st.sessions[s.key] = s;
      logs.push(log("k" + i, (i + 1) * 60_000));
    }
    logs.push(log("s1", 3600_000));
    for (let i = 0; i < 70; i++) logs.push(log("old" + i, 86400_000 + i)); // its host's, not the desk's
    const m = navModel(st, { box: logs });
    expect(m.recent).toHaveLength(RECENT_MAX);
    expect(ids(m.recent)).toEqual(["k0", "k1", "k2", "k3", "k4", "k5", "k6", "k7", "k8", "k9"]);
    expect(m.rest).toBe(4 + 20 + 70 - 1 - 1 - 10); // the desk's 24 and its host's 70, less those listed
  });

  it("shows a favorite that does not run, dimmed: from its host's log, else from what the favorite kept", () => {
    const m = navModel(desk(), { box: [log("was", 3600_000, { title: "Old work", last: "Done." })] }, [fav("was"), fav("gone", "/w/archive/")]);
    const [was, gone] = m.favorites;
    expect([was.key, was.title, was.held, was.running, was.snippet]).toEqual(["box/fake/was", "Old work", false, false, "Done."]);
    expect([gone.key, gone.title, gone.held, gone.running]).toEqual(["box/fake/gone", "archive", false, false]);
    expect(sessionTip(gone, "idle")).toBe("archive · fake @ box · not running");
  });

  it("lists one another client runs under Needs you or Working when it asks or works; the others are only counted", () => {
    const m = navModel(desk(), { box: [log("ide", 1000, { dund: true, status: "live", state: "busy" }), log("cli", 1000, { dund: true, status: "live", state: "asking" }), log("tui", 1000, { dund: true, status: "idle" })] });
    expect(ids(m.working)).toEqual(["s3", "ide"]);
    expect(ids(m.needsYou)).toEqual(["s2", "cli"]);
    expect(m.rest).toBe(2); // s4 (ended), tui
  });

  it("counts the subagents a turn runs, when the agent says", () => {
    const st = desk();
    const s3 = st.sessions["box/fake/s3"];
    const t = (id: string, status: string, rawInput: any) => ({ id, title: "Task", status, content: [], locations: [], rawInput });
    st.sessions["box/fake/s3"] = { ...s3, tools: { a: t("a", "in_progress", { subagent_type: "general" }), b: t("b", "pending", { subagent_type: "explore" }), c: t("c", "completed", { subagent_type: "x" }), d: t("d", "in_progress", { command: "ls" }) } };
    const m = navModel(st);
    expect(m.working.map((n) => [n.s.id, n.state, n.subagents])).toEqual([["s3", "plan-working", 2]]);
  });
});

describe("sessionState", () => {
  const base = newSession("x", "fake", "/w", "box");
  it("is one of the person's states, from what the desk has", () => {
    expect(sessionState(base)).toBe("your-turn");
    expect(sessionState({ ...base, ask: { method: "x", params: {}, answer: () => {} } as Session["ask"], working: true })).toBe("interaction"); // asked mid-turn
    expect(sessionState({ ...base, working: true })).toBe("working");
    expect(sessionState({ ...base, working: true, plan: [{ content: "a", status: "pending" }] })).toBe("plan-working");
    expect(sessionState({ ...base, working: true, plan: [{ content: "a", status: "completed" }] })).toBe("working"); // the plan done, the turn still going
    expect(sessionState({ ...base, plan: [{ content: "a", status: "completed" }] })).toBe("plan-finished");
    expect(sessionState({ ...base, plan: [{ content: "a", status: "pending" }] })).toBe("your-turn"); // stopped with the plan unfinished
    expect(sessionState(base, { archived: true })).toBe("archived");
  });
});
