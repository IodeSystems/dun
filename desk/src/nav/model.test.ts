import { describe, expect, it } from "vitest";
import { sessionName, stampTitle, winTitle, type HostInfo } from "../hosts";
import { newSession, sessionState, type Session } from "../session";
import type { State, Win } from "../store";
import * as wm from "../wm";
import { activityOf, askedOf, askedShort, barMatch, costShort, drawerSettle, echoesAsked, lastToolLine, navModel, navName, newSessionTarget, rowLine, paceText, saidSinceLastTool, sessionTip, shortTitle, tiered, todaySpend, whenText, type NavModel, type NavSession, type TierOpts } from "./model";
import { Tiers, type TierRow } from "./tiers";
import type { Logged } from "../recent";
import { plainCall, plainTitle } from "../tools/plain";
import { rowAsk } from "./askrows";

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
    expect(m).toEqual({ sessions: [], favorites: [], waiting: [], pinned: [], rest: [], every: [], subsOf: {}, all: 0, spent: "", scheduled: [], jobs: [], windows: [], hosts: [], busy: 0 });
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

describe("the sections: Waiting on you, Pinned, Active, Recent, and All sessions · N", () => {
  const now = new Date(2026, 11, 12, 15, 0).getTime(); // 15:00 local
  const hour = 3600_000;
  const log = (id: string, ago: number, more: Partial<Logged> = {}): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/w/" + id, updated: new Date(now - ago).toISOString(), size: 1, live: false, ...more });
  const ids = (ns: { s: Session }[]) => ns.map((n) => n.s.id);
  const fav = (id: string, cwd = "/w/" + id) => ({ host: "box", agent: "fake", sessionId: id, cwd });
  const model = (st: State, logs: Logged[] = [], favs: ReturnType<typeof fav>[] = []) => navModel(st, { box: logs }, favs, {}, now);
  /** Active without the waiting ones (they are in Waiting on you), and Recent. */
  const tiers = (m: NavModel, o: TierOpts = {}) => {
    const t = tiered(m, { now, ...o });
    return { active: ids(t.active.filter((n) => n.activity !== "waiting")), recent: ids(t.recent) };
  };

  it("Active: the latest not cleared, Active's count of them; Recent: the rest, newest first; the desk's with no log yet are the newest", () => {
    const m = model(desk(), [log("s1", hour), log("y1", 16 * hour), log("t1", 2 * hour), log("y2", 40 * hour)]);
    expect(ids(m.waiting)).toEqual(["s2"]); // a question waits
    expect(ids(m.rest)).toEqual(["s3", "s1", "t1", "y1", "y2"]); // s3: held, no log; then the newest first
    expect(tiers(m, { count: 2 })).toEqual({ active: ["s3", "s1"], recent: ["t1", "y1", "y2"] });
    expect(tiers(m)).toEqual({ active: ["s3", "s1", "t1", "y1", "y2"], recent: [] }); // 10 by default
    expect(tiers(m, { count: 0 })).toEqual({ active: [], recent: ["s3", "s1", "t1", "y1", "y2"] });
    expect(m.pinned).toEqual([]);
    expect(m.all).toBe(4 + 3); // s1..s4 and the host's three others; s4 ended: in the switcher, not listed
    const all = [...m.waiting, ...m.pinned, ...m.rest].map((n) => n.key);
    expect(new Set(all).size).toBe(all.length);
    expect(all).not.toContain("box/fake/s4");
  });

  it("every one that needs the person is Active beyond the count; with the layer, the keys it says", () => {
    const m = model(desk(), [log("s1", hour), log("t1", 2 * hour)]);
    const t = tiered(m, { now, count: 1 });
    expect(ids(t.active)).toEqual(["s2", "s3"]); // s2 waits: Active (shown in Waiting on you), the count is s3's
    expect(ids(tiered(m, { now, count: 1, needs: new Set(["box/fake/t1"]) }).active)).toEqual(["s2", "s3", "t1"]);
  });

  it("a cleared one is in Recent, the newest too: done, and closed (archived), which no longer leaves the bar", () => {
    const st = desk();
    st.sessions["box/fake/s1"] = { ...st.sessions["box/fake/s1"], archived: { reason: "done" } as any };
    const m = model(st, [log("done1", 10 * 60_000, { activity: "done" }), log("arch", 5 * 60_000, { archived: { reason: "done" } as any }), log("t1", 2 * hour)]);
    expect(tiers(m)).toEqual({ active: ["s3", "t1"], recent: ["s1", "arch", "done1"] }); // s1: held, no log, so the newest
    expect(ids(tiered(m, { now, cleared: new Set(["box/fake/t1"]) }).recent)).toContain("t1"); // the layer's: an ask done
  });

  it("lists Pinned in the person's order, whatever their state; an ended one only there; a closed one in Recent", () => {
    const m = model(desk(), [log("cl", hour, { archived: { reason: "done" } as any })], [fav("s4"), fav("s3"), fav("s1"), fav("cl")]);
    expect(ids(m.pinned)).toEqual(["s4", "s3", "s1"]);
    expect(tiers(m)).toEqual({ active: [], recent: ["cl"] });
    expect(ids(m.waiting)).toEqual(["s2"]);
  });

  it("shows a waiting session only under Waiting on you until it is answered, a pinned one too", () => {
    const st = desk();
    const m = model(st, [log("dund1", hour, { dund: true, status: "live", state: "asking" }), log("gw", hour, { activity: "waiting", live: true })], [fav("s2"), fav("s1")]);
    expect(ids(m.waiting)).toEqual(["s2", "dund1", "gw"]); // the pinned one first, then by the desk's order
    expect(ids(m.pinned)).toEqual(["s1"]); // s2 waits: not here as well
    expect(tiers(m).active).not.toContain("s2");
    // Answered: back in Pinned, in its place.
    const s2 = st.sessions["box/fake/s2"];
    st.sessions["box/fake/s2"] = { ...s2, ask: undefined };
    const a = model(st, [], [fav("s2"), fav("s1")]);
    expect(ids(a.waiting)).toEqual([]);
    expect(ids(a.pinned)).toEqual(["s2", "s1"]);
  });

  it("lists every one, Recent whole, the most recently active first, none dropped", () => {
    const logs: Logged[] = [];
    for (let i = 0; i < 30; i++) logs.push(log("old" + i, 24 * hour + i * 60_000));
    const m = model(desk(), logs);
    const t = tiers(m);
    expect(t.active).toEqual(["s1", "s3", "old0", "old1", "old2", "old3", "old4", "old5", "old6", "old7"]);
    expect(t.recent).toHaveLength(30 + 2 - 10);
    expect(t.recent.slice(0, 2)).toEqual(["old8", "old9"]);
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
    expect(m.rest.filter((n) => n.s.id === "s3").map((n) => [n.state, n.activity, n.subagents])).toEqual([["plan-working", "plan-working", 2]]);
  });
});

describe("the tiers, held (tiers.ts)", () => {
  const row = (key: string, time: number, more: Partial<TierRow> = {}): TierRow => ({ key, time, needs: false, cleared: false, ...more });
  const keys = (p: { active: TierRow[]; recent: TierRow[] }) => ({ active: p.active.map((r) => r.key), recent: p.recent.map((r) => r.key) });
  const rows = (over: Record<string, Partial<TierRow>> = {}) => ["a", "b", "c", "d"].map((k, i) => row(k, 100 - i * 10, over[k]));

  it("a row holds its place in Active: newer activity does not move it", () => {
    const t = new Tiers();
    expect(keys(t.place(rows(), 3, false, 1000))).toEqual({ active: ["a", "b", "c"], recent: ["d"] });
    expect(keys(t.place(rows({ c: { time: 500 } }), 3, false, 1001))).toEqual({ active: ["a", "b", "c"], recent: ["d"] });
  });

  it("a row used comes back to Active as the newest, at its top; the oldest of the count goes to Recent", () => {
    const t = new Tiers();
    t.place(rows(), 3, false, 1000);
    t.touch("d", 2000);
    expect(keys(t.place(rows(), 3, false, 2001))).toEqual({ active: ["d", "a", "b"], recent: ["c"] });
  });

  it("in use, a cleared row stays where it is; at rest it goes to Recent, newest first there", () => {
    const t = new Tiers();
    t.place(rows(), 3, false, 1000);
    const done = rows({ b: { cleared: true } });
    expect(keys(t.place(done, 3, true, 1001))).toEqual({ active: ["a", "b", "c"], recent: ["d"] });
    expect(keys(t.place(done, 3, false, 1002))).toEqual({ active: ["a", "c", "d"], recent: ["b"] });
  });

  it("in use, one that needs the person and one the person used move at once (one back from Recent at Active's end); the count waits for rest", () => {
    const t = new Tiers();
    t.place(rows(), 2, false, 1000);
    expect(keys(t.place(rows({ d: { needs: true } }), 2, true, 1001))).toEqual({ active: ["a", "b", "d"], recent: ["c"] });
    t.touch("c", 2000);
    expect(keys(t.place(rows(), 2, true, 2001))).toEqual({ active: ["c", "a", "b", "d"], recent: [] }); // d no longer needs: held while in use
    expect(keys(t.place(rows(), 2, false, 2002))).toEqual({ active: ["c", "a"], recent: ["b", "d"] });
  });

  it("by last activity: at rest Active is newest first by its last update; in use every row holds its place", () => {
    const t = new Tiers();
    const by = { sort: "activity" as const };
    expect(keys(t.place(rows(), 3, false, 1000, by)).active).toEqual(["a", "b", "c"]);
    const working = rows({ c: { time: 500 } }); // c did something
    expect(keys(t.place(working, 3, true, 1001, by)).active).toEqual(["a", "b", "c"]); // under the pointer: held
    expect(keys(t.place(working, 3, false, 1002, by)).active).toEqual(["c", "a", "b"]); // at rest: c first
  });

  it("by last seen: the person's last look first, then a row not seen here by its time when it came; its activity does not move it", () => {
    const t = new Tiers();
    const seen = new Map([["c", 900]]);
    const by = { sort: "seen" as const, seen: (k: string) => seen.get(k) };
    expect(keys(t.place(rows(), 3, false, 1000, by)).active).toEqual(["c", "a", "b"]);
    expect(keys(t.place(rows({ b: { time: 950 } }), 3, false, 1001, by)).active).toEqual(["c", "a", "b"]); // b worked: not moved
    seen.set("b", 1100);
    expect(keys(t.place(rows({ b: { time: 950 } }), 3, true, 1101, by)).active).toEqual(["c", "a", "b"]); // in use: held
    expect(keys(t.place(rows({ b: { time: 950 } }), 3, false, 1102, by)).active).toEqual(["b", "c", "a"]);
  });

  it("a new sort picked sorts Active at once, in use too", () => {
    const t = new Tiers();
    const seen = (k: string) => (k === "c" ? 900 : undefined);
    expect(keys(t.place(rows(), 3, true, 1000, { sort: "seen", seen })).active).toEqual(["c", "a", "b"]);
    expect(keys(t.place(rows(), 3, true, 1001, { sort: "activity", seen })).active).toEqual(["a", "b", "c"]);
  });

  it("a cleared row used again (a closed one opened) is Active until it is cleared again", () => {
    const t = new Tiers();
    const closed = rows({ a: { cleared: true } });
    expect(keys(t.place(closed, 3, false, 1000)).recent).toEqual(["a"]);
    t.touch("a", 2000);
    expect(keys(t.place(closed, 3, false, 2001)).active[0]).toBe("a");
  });
});

describe("a row's fields", () => {
  const now = new Date(2026, 11, 12, 15, 0).getTime();
  const log = (id: string, more: Partial<Logged> = {}): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/home/me/src/dun", updated: new Date(now - 60_000).toISOString(), size: 1, live: false, ...more });
  const one = (st: State, logs: Logged[], id: string) => navModel(st, { box: logs }, [], {}, now).rest.concat(navModel(st, { box: logs }, [], {}, now).waiting).find((n) => n.s.id === id)!;

  it("names it by its folder, then its title in three words at most", () => {
    const n = one(desk(), [log("x", { title: "Sending jobs on session_info_update" })], "x");
    expect([n.folder, n.short]).toEqual(["dun", "Sending jobs on"]);
    expect(one(desk(), [log("y")], "y").short).toBe(""); // no title: its folder alone
    expect(shortTitle("dun", "dun")).toBe(""); // a title that is the folder says nothing more
  });

  it("with no title of its own, names it by what it was asked: its three most telling words", () => {
    const n = one(desk(), [log("x", { prompt: "What changed in the notes this week?" })], "x");
    expect([n.folder, n.short, n.titled, n.asked]).toEqual(["dun", "changed notes week", false, "What changed in the notes this week?"]);
    expect(one(desk(), [log("y", { prompt: "Fix it." })], "y").short).toBe("Fix"); // a trailing stop dropped
    const t = one(desk(), [log("z", { title: "Budget notes", prompt: "Which notes mention the budget?" })], "z");
    expect([t.short, t.titled, t.asked]).toEqual(["Budget notes", true, undefined]); // a real title wins
    const w = one(desk(), [log("w", { title: "dun", prompt: "Which notes?" })], "w");
    expect([w.titled, w.title, navName(w)]).toEqual([true, "dun", "dun"]); // a name equal to its folder's is still its name (Carl 2026-12-28)
    expect(one(desk(), [log("v", { prompt: "[dun-acp] Not from the person: name this session" })], "v").short).toBe(""); // dun's own: its folder alone
    expect(one(desk(), [log("u", { prompt: "[Instructions for this session: be brief]" })], "u").short).toBe("");
  });

  it("drops filler from what was asked: question words, auxiliaries, articles, pronouns, prepositions", () => {
    expect(askedShort("What are the three oldest notes?", "dun")).toBe("three oldest notes");
    expect(askedShort("Is there a note on the release?", "dun")).toBe("note release");
    expect(askedShort("Can we summarize the friday notes", "dun")).toBe("summarize friday notes");
    expect(askedShort("Which links in links.md are broken", "dun")).toBe("links links.md broken");
    expect(askedShort("Could you please check the notes, then the links", "dun")).toBe("check notes then");
    expect(askedShort("What is it?", "dun")).toBe("What is it"); // all filler: its first three words
    expect(askedShort("dun", "dun")).toBe(""); // only its folder's name
    expect(shortTitle("What are the release notes", "dun")).toBe("What are the"); // a real title keeps its words
    const t = one(desk(), [log("t", { title: "What are the release notes", prompt: "What are the three oldest notes?" })], "t");
    expect([t.short, t.titled]).toEqual(["What are the", true]);
  });

  it("a row named by what it was asked shows no line that only says it again", () => {
    const asked = "What are the three oldest notes?";
    const line = (n: NavSession) => rowLine(n, 0);
    const n = one(desk(), [log("x", { prompt: asked, last: "You said “" + asked + "”. I am the sandbox's stand-in model: I answer every message." })], "x");
    expect([n.short, n.snippet.startsWith("You said"), line(n)]).toEqual(["three oldest notes", true, ""]);
    expect(line({ ...n, snippet: asked })).toBe(""); // the ask itself
    expect(line({ ...n, snippet: "You said “What are the three…”. I am the stand-in." })).toBe(""); // quoted cut short
    expect(echoesAsked("What are the three oldest…", asked)).toBe(true);
    expect(line({ ...n, snippet: "The oldest are a.md, b.md and c.md." })).toBe("The oldest are a.md, b.md and c.md."); // a later message stays
    expect(line({ ...n, line: "Read notes.md" })).toBe("Read notes.md"); // a tool line stays
    expect(line({ ...n, snippet: "You said “Which links are old?”." })).toBe("You said “Which links are old?”."); // another message quoted stays
    const t = one(desk(), [log("y", { title: "Oldest notes", prompt: asked, last: asked })], "y");
    expect(line(t)).toBe(asked); // a row with a title of its own keeps it
  });

  it("a held one is named by the person's first message, past dun's notices and the rename nudge", () => {
    const st = desk();
    const s3 = st.sessions["box/fake/s3"];
    st.sessions["box/fake/s3"] = {
      ...s3,
      items: [
        { kind: "user", text: "[Instructions for this session] be kind" },
        { kind: "user", text: "Step 2 is ready", auto: true },
        { kind: "user", text: "from the other one", from: "box/fake/s9" },
        { kind: "user", text: "[dun-acp] Not from the person: name this session" },
        { kind: "note", text: "Asked the agent to name this session.", nudge: true },
        { kind: "user", text: "Summarize the retro notes" },
        { kind: "user", text: "and the plans" },
      ],
    };
    const n = one(st, [log("s3", { prompt: "older prompt here" })], "s3");
    expect([n.folder, n.short]).toEqual(["gamma", "Summarize retro notes"]);
    expect(askedOf({ items: [] }, { prompt: "Which links are old?" })).toBe("Which links are old?"); // not held since a reload: its log's
    expect(askedOf({ items: [{ kind: "user", text: "Step 2 is ready", auto: true }] }, undefined)).toBe("");
    expect(askedOf({ items: [{ kind: "user", text: "[dun] your plan's step 1 is yours: Fix signup" }] }, { prompt: "[dun] your plan" })).toBe(""); // dund's notice to a stream: no name of it
    st.sessions["box/fake/s3"] = { ...st.sessions["box/fake/s3"], title: "Retro summary" };
    expect(one(st, [log("s3")], "s3").short).toBe("Retro summary"); // its title, once it has one
    expect(one(desk(), [log("s3")], "s3").short).toBe(""); // nothing asked, no title: its folder alone
  });

  it("the ask layer's title names a row with no title of its own; a real title wins; a folder-titled ask is none", () => {
    const n = one(desk(), [log("x", { prompt: "What changed in the notes?" })], "x");
    const ask = (title: string) => ({ title, root: { cwd: "/home/me/src/dun" }, state: "working", signal: "", needs: [], updated: 0 }) as any;
    expect(rowAsk(n, ask("Weekly notes digest for Sam"), [], 0).name).toBe("Weekly notes digest");
    expect(rowAsk(n, ask("/home/me/src/dun"), [], 0).name).toBeUndefined(); // the ask's fallback, its folder: none
    expect(rowAsk(n, ask("dun"), [], 0).name).toBeUndefined();
    const t = one(desk(), [log("y", { title: "Budget notes" })], "y");
    expect(rowAsk(t, ask("Weekly notes digest"), [], 0).name).toBeUndefined();
  });

  it("names a row one way: its set name, over the ask layer's title and what it was asked; a stamp is no name (Carl 2026-12-28)", () => {
    const ask = (title: string) => ({ title, root: { cwd: "/home/me/vds-daily-report" }, state: "idle", signal: "", needs: [], updated: 0 }) as any;
    const vds = (title: string | undefined, more: Partial<Logged> = {}) => {
      const st = desk();
      st.sessions["box/fake/v"] = { ...st.sessions["box/fake/s3"], id: "v", cwd: "/home/me/vds-daily-report", title, items: [{ kind: "user", text: "Check email tows and the daily repo" }] };
      return one(st, [log("v", { cwd: "/home/me/vds-daily-report", ...more })], "v");
    };
    // Carl's row: renamed "vds-daily-report" in a folder of that name; the ask layer's title is "Check email tows…".
    const n = vds("vds-daily-report");
    const a = rowAsk(n, ask("Check email tows daily"), [], 0);
    expect([navName(n, a.name), a.name]).toEqual(["vds-daily-report", undefined]);
    expect(winTitle({ id: "w", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "v", cwd: "/home/me/vds-daily-report" }, "desk", { "box/fake/v": { title: "vds-daily-report" } })).toBe("vds-daily-report");
    // A name of any words, set by the person or dun_rename: whole, over the ask layer's.
    const r = vds("Daily report for Sam and the team");
    expect(navName(r, rowAsk(r, ask("Check email tows daily"), [], 0).name)).toBe("Daily report for Sam and the team");
    // The desk holds no title yet (a reload): its host's row's set name, the same on the row and in its title field.
    const l = vds(undefined, { title: "Morning digest" });
    expect([l.title, l.titled, navName(l, rowAsk(l, ask("Check email tows daily"), [], 0).name)]).toEqual(["Morning digest", true, "Morning digest"]);
    // No title: the ask layer's, else what it was asked, else the folder.
    const u = vds(undefined);
    expect(navName(u, rowAsk(u, ask("Check email tows daily"), [], 0).name)).toBe("Check email tows");
    expect(navName(u)).toBe("Check email tows");
    // Stamps name nothing: dund's "<folder>:<time>", the session's id, dun's tag.
    for (const stamp of ["vds-daily-report:034445", "[dun] your plan's step 1", "[dun-acp] Not from the person"]) {
      const x = vds(stamp);
      expect([x.titled, navName(x)]).toEqual([false, "Check email tows"]);
    }
    expect(stampTitle("20261217", { cwd: "/w/dun", id: "20261217-150405" })).toBe(true);
    expect(stampTitle("other:034445", { cwd: "/w/dun" })).toBe(false);
    expect(sessionName({ title: "dun:034445", cwd: "/w/dun" })).toBe("dun");
    expect(sessionName({ cwd: "/w/dun" }, "three oldest notes")).toBe("three oldest notes");
  });

  it("search finds a row by the name it was asked by", () => {
    const n = one(desk(), [log("x", { prompt: "Summarize the retro notes" })], "x");
    expect(barMatch({ ...n, snippet: "" }, "summarize retro")).toBe(true);
    expect(barMatch({ ...n, snippet: "" }, "digest", "Weekly notes digest")).toBe(true); // the ask layer's name, given as shown
    expect(barMatch({ ...n, snippet: "" }, "budget")).toBe(false);
  });

  it("says a call in plain words when it has no title_for_user", () => {
    const c = (title: string, rawInput?: any, name?: string) => plainCall({ title, rawInput, name });
    expect(c("file_edit: internal/acp/tools.go", { path: "/w/internal/acp/tools.go" }, "file_edit")).toBe("Edited tools.go");
    expect(c("edit: a/b.ts")).toBe("Edited b.ts");
    expect(c("file_edit: the plan", { path: "/home/me/.dun/acp/dun-1/plan.md" }, "file_edit")).toBe("Updated the plan");
    expect(c("file_read: docs/product.md")).toBe("Read product.md");
    expect(c("read: x.go")).toBe("Read x.go");
    expect(c("file_write: launch-checklist.md")).toBe("Wrote launch-checklist.md");
    expect(c("write: notes/a.md")).toBe("Wrote a.md");
    expect(c("bash: node --test")).toBe("Ran node --test");
    expect(c("bash: go test ./internal/... -count=1")).toBe("Ran go test");
    expect(c("exec", { command: "cd desk && npx vitest run src/nav | tail" }, "exec")).toBe("Ran npx vitest");
    expect(c("shell: /usr/bin/make test")).toBe("Ran make test");
    expect(c("bash: dunctl plan import - <<'EOF'")).toBe("Updated the plan");
    expect(c("file_grep: budget")).toBe("Searched for budget");
    expect(c("grep", { pattern: "TODO" }, "grep")).toBe("Searched for TODO");
    expect(c("search: offsite date")).toBe("Searched for offsite date");
    expect(c("web_fetch", { url: "https://www.example.com/a/b?c=1" }, "web_fetch")).toBe("Read example.com");
    expect(c("fetch: https://go.dev/doc")).toBe("Read go.dev");
    expect(c("plan_update: 2")).toBe("Updated the plan");
    expect(c("plan_add")).toBe("Updated the plan");
    expect(c("mcp__srv__file_read: a/c.md")).toBe("Read c.md"); // an MCP server's tool, by its own name
  });

  it("an unknown tool is its name in words, never a snake_case id; a title in words is left as it is", () => {
    expect(plainTitle("dun_subproject: Fix the login bug")).toBe("Dun subproject: Fix the login bug");
    expect(plainTitle("srv__make_thing")).toBe("Make thing");
    expect(plainTitle("Proposed: post to #announce")).toBe("Proposed: post to #announce");
    expect(plainTitle("Asked you: Which greeting?")).toBe("Asked you: Which greeting?");
    expect(plainTitle("Read a.go")).toBe("Read a.go");
    expect(plainCall({ title: "Run tests", name: "Bash", rawInput: { command: "go vet ./..." } })).toBe("Ran go vet"); // another agent's name for the tool
    const n = one(desk(), [log("x", { line: "file_edit: the plan" })], "x");
    expect(n.line).toBe("Updated the plan"); // its host's line, in words too
    expect(lastToolLine({ tools: { a: { id: "a", title: "file_write: pricing.html", status: "completed", content: [], locations: [] } } })).toBe("Wrote pricing.html");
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
