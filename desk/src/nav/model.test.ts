import { describe, expect, it } from "vitest";
import type { HostInfo } from "../hosts";
import { newSession, sessionState, type Session } from "../session";
import type { State, Win } from "../store";
import * as wm from "../wm";
import { activityOf, costShort, drawerSettle, EARLIER_MAX, lastToolLine, navModel, newSessionTarget, paceText, saidSinceLastTool, sessionTip, shortTitle, todaySpend, whenText } from "./model";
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
    expect(m.waiting.map((n) => n.s.id)).toEqual(["s2"]);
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
    expect(m).toEqual({ sessions: [], favorites: [], waiting: [], pinned: [], today: [], earlier: [], earlierCount: 0, every: [], subsOf: {}, all: 0, spent: "", scheduled: [], jobs: [], windows: [], hosts: [], busy: 0 });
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

describe("the sections: Waiting on you, Pinned, Today, Earlier, and All sessions · N", () => {
  const now = new Date(2026, 11, 12, 15, 0).getTime(); // 15:00 local
  const hour = 3600_000;
  const log = (id: string, ago: number, more: Partial<Logged> = {}): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/w/" + id, updated: new Date(now - ago).toISOString(), size: 1, live: false, ...more });
  const ids = (ns: { s: Session }[]) => ns.map((n) => n.s.id);
  const fav = (id: string, cwd = "/w/" + id) => ({ host: "box", agent: "fake", sessionId: id, cwd });
  const model = (st: State, logs: Logged[] = [], favs: ReturnType<typeof fav>[] = []) => navModel(st, { box: logs }, favs, {}, now);

  it("groups by when each was active: today since local midnight, earlier before; the desk's with no log yet are today's", () => {
    const m = model(desk(), [log("s1", hour), log("y1", 16 * hour), log("t1", 2 * hour), log("y2", 40 * hour)]);
    expect(ids(m.waiting)).toEqual(["s2"]); // a question waits
    expect(ids(m.today)).toEqual(["s3", "s1", "t1"]); // s3: held, no log; then the newest first
    expect(ids(m.earlier)).toEqual(["y1", "y2"]); // 16 h ago is yesterday at 23:00
    expect(m.earlierCount).toBe(2);
    expect(m.pinned).toEqual([]);
    expect(m.all).toBe(4 + 3); // s1..s4 and the host's three others; s4 ended: in the switcher, not listed
    const all = [...m.waiting, ...m.pinned, ...m.today, ...m.earlier].map((n) => n.key);
    expect(new Set(all).size).toBe(all.length);
    expect(all).not.toContain("box/fake/s4");
  });

  it("lists Pinned in the person's order, whatever their state; an ended one only there", () => {
    const m = model(desk(), [], [fav("s4"), fav("s3"), fav("s1")]);
    expect(ids(m.pinned)).toEqual(["s4", "s3", "s1"]);
    expect(ids(m.today)).toEqual([]);
    expect(ids(m.waiting)).toEqual(["s2"]);
  });

  it("shows a waiting session only under Waiting on you until it is answered, a pinned one too", () => {
    const st = desk();
    const m = model(st, [log("dund1", hour, { dund: true, status: "live", state: "asking" }), log("gw", hour, { activity: "waiting", live: true })], [fav("s2"), fav("s1")]);
    expect(ids(m.waiting)).toEqual(["s2", "dund1", "gw"]); // the pinned one first, then by the desk's order
    expect(ids(m.pinned)).toEqual(["s1"]); // s2 waits: not here as well
    expect(ids(m.today)).not.toContain("s2");
    // Answered: back in Pinned, in its place.
    const s2 = st.sessions["box/fake/s2"];
    st.sessions["box/fake/s2"] = { ...s2, ask: undefined };
    const a = model(st, [], [fav("s2"), fav("s1")]);
    expect(ids(a.waiting)).toEqual([]);
    expect(ids(a.pinned)).toEqual(["s2", "s1"]);
  });

  it("lists EARLIER_MAX under Earlier, the most recently active first; its heading counts them all", () => {
    const logs: Logged[] = [];
    for (let i = 0; i < 30; i++) logs.push(log("old" + i, 24 * hour + i * 60_000));
    const m = model(desk(), logs);
    expect(m.earlier).toHaveLength(EARLIER_MAX);
    expect(ids(m.earlier).slice(0, 3)).toEqual(["old0", "old1", "old2"]);
    expect(m.earlierCount).toBe(30);
    expect(m.all).toBe(4 + 30);
  });

  it("shows a pinned one that does not run, dimmed: from its host's log, else from what the favorite kept", () => {
    const m = model(desk(), [log("was", hour, { title: "Old work", last: "Done." })], [fav("was"), fav("gone", "/w/archive/")]);
    const [was, gone] = m.pinned;
    expect([was.key, was.title, was.held, was.running, was.snippet]).toEqual(["box/fake/was", "Old work", false, false, "Done."]);
    expect([gone.key, gone.title, gone.held, gone.running]).toEqual(["box/fake/gone", "archive", false, false]);
    expect(sessionTip(gone, "idle")).toBe("archive · fake @ box · not running");
  });

  it("counts the subagents a turn runs, when the agent says", () => {
    const st = desk();
    const s3 = st.sessions["box/fake/s3"];
    const t = (id: string, status: string, rawInput: any) => ({ id, title: "Task", status, content: [], locations: [], rawInput });
    st.sessions["box/fake/s3"] = { ...s3, tools: { a: t("a", "in_progress", { subagent_type: "general" }), b: t("b", "pending", { subagent_type: "explore" }), c: t("c", "completed", { subagent_type: "x" }), d: t("d", "in_progress", { command: "ls" }) } };
    const m = model(st);
    expect(m.today.filter((n) => n.s.id === "s3").map((n) => [n.state, n.activity, n.subagents])).toEqual([["plan-working", "plan-working", 2]]);
  });
});

describe("a row's fields", () => {
  const now = new Date(2026, 11, 12, 15, 0).getTime();
  const log = (id: string, more: Partial<Logged> = {}): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/home/me/src/dun", updated: new Date(now - 60_000).toISOString(), size: 1, live: false, ...more });
  const one = (st: State, logs: Logged[], id: string) => navModel(st, { box: logs }, [], {}, now).today.concat(navModel(st, { box: logs }, [], {}, now).waiting).find((n) => n.s.id === id)!;

  it("names it by its folder, then its title in three words at most", () => {
    const n = one(desk(), [log("x", { title: "Sending jobs on session_info_update" })], "x");
    expect([n.folder, n.short]).toEqual(["dun", "Sending jobs on"]);
    expect(one(desk(), [log("y")], "y").short).toBe(""); // no title: its folder alone
    expect(shortTitle("dun", "dun")).toBe(""); // a title that is the folder says nothing more
  });

  it("takes its cost, line, activity and next from its host's row", () => {
    const next = { from: "gateway", at: new Date(now + 3600_000).toISOString(), every: "1h" };
    const n = one(desk(), [log("x", { cost: { amount: 1.84, currency: "USD", estimate: true }, line: "Running the e2e suite", activity: "stopped", next })], "x");
    expect([n.cost?.amount, n.line, n.activity, n.next?.every]).toEqual([1.84, "Running the e2e suite", "stopped", "1h"]);
    expect(costShort(n.cost!)).toBe("$1.84");
  });

  it("a held, connected one's own turn and question come first; then its host's word for the rest", () => {
    const st = desk();
    const s3 = st.sessions["box/fake/s3"]; // working
    st.sessions["box/fake/s3"] = { ...s3, tools: { a: { id: "a", title: "Run tests", status: "in_progress", content: [], locations: [], rawInput: { title_for_user: "Running the suite" } } } };
    const n = one(st, [log("s3", { activity: "your-turn", line: "older" })], "s3");
    expect([n.activity, n.line]).toEqual(["working", "Running the suite"]);
    const s1 = one(st, [log("s1", { activity: "stopped" })], "s1"); // its turn over: the host's stopped
    expect(s1.activity).toBe("stopped");
    expect(activityOf({ held: true, state: "your-turn", s: { ...newSession("z", "fake", "/w", "box"), loop: { every: "5m", prompt: "p" } }, l: undefined })).toBe("scheduled");
    expect(activityOf({ held: true, state: "plan-finished", s: newSession("z", "fake", "/w", "box"), l: undefined })).toBe("done");
  });

  it("once a held session said something after its last call, its line is what it said, not the call", () => {
    const st = desk();
    const s1 = st.sessions["box/fake/s1"];
    const call = { id: "a", title: "Asked you: Which greeting?", status: "completed", content: [], locations: [] } as any;
    st.sessions["box/fake/s1"] = { ...s1, tools: { a: call }, items: [{ kind: "tool", id: "a" }, { kind: "agent", text: "You chose to keep it." }] };
    const n = one(st, [log("s1", { activity: "stopped", line: "Asked you: Which greeting?" })], "s1");
    expect([n.line, n.snippet]).toEqual(["", "You chose to keep it."]);
    expect(saidSinceLastTool({ items: [{ kind: "agent", text: "x" }, { kind: "tool", id: "a" }] })).toBe(false);
    expect(saidSinceLastTool({ items: [{ kind: "tool", id: "a" }, { kind: "agent", text: "named", nudge: true }] })).toBe(false); // the rename nudge's turn
  });

  it("the last tool call's title_for_user, else its title", () => {
    const tool = (id: string, title: string, rawInput?: any) => ({ id, title, status: "completed", content: [], locations: [], rawInput });
    expect(lastToolLine({ tools: { a: tool("a", "Read a.go"), b: tool("b", "Bash", { title_for_user: "Running\n the  build" }) } })).toBe("Running the build");
    expect(lastToolLine({ tools: { a: tool("a", "Read a.go") } })).toBe("Read a.go");
    expect(lastToolLine({ tools: {} })).toBe("");
  });

  it("says when a loop fires next in a few characters", () => {
    const at = (h: number, d = 12) => new Date(2026, 11, d, h, 0).toISOString();
    expect(whenText({ at: at(9, 13) }, now)).toBe("09:00"); // tomorrow morning
    expect(whenText({ at: at(9, 18) }, now)).toBe("Fri");
    expect(whenText({ at: at(9, 30) }, now)).toBe("Dec 30");
    expect(whenText({ idle: true, gate: "gh run list | grep -q failure" }, now)).toBe("idle, if gh run list | grep -q failure");
    expect(whenText({ idle: true }, now)).toBe("idle");
  });

  it("says a loop's pace: an interval, self-paced, cron, idle, once", () => {
    expect(paceText("5m")).toBe("every 5m");
    expect(paceText("self")).toBe("self-paced");
    expect(paceText("cron 0 2 * * *")).toBe("cron 0 2 * * *"); // not "every cron …"
    expect(paceText("idle 10m")).toBe("idle 10m");
    expect(paceText(undefined)).toBe("once");
  });
});

describe("today's spend", () => {
  const now = new Date(2026, 11, 12, 15, 0).getTime();
  const n = (key: string, amount: number | null, at: number | undefined, held = false, currency = "USD") => ({ key, held, at, cost: amount === null ? undefined : { amount, currency, estimate: false } });
  it("sums the cost of every session active today, once each; none: nothing", () => {
    const today = new Date(2026, 11, 12, 9, 0).getTime();
    const yesterday = new Date(2026, 11, 11, 23, 0).getTime();
    expect(todaySpend([n("a", 1.84, today), n("b", 0.92, today), n("a", 1.84, today), n("c", 2.1, yesterday), n("d", 0.31, undefined, true), n("e", null, today)], now)).toBe("$3.07");
    expect(todaySpend([n("c", 2.1, yesterday)], now)).toBe("");
    expect(todaySpend([n("a", 1, today), n("b", 2, today, false, "EUR"), n("c", 0.5, today, false, "")], now)).toBe("$1.50 + €2.00");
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
