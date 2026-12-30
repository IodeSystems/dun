// @vitest-environment happy-dom
// An ask's tree under its row (asktree.ts, TreeRows.tsx, SideNav.tsx;
// docs/notes/desk-asks.md phase c): the ask's tree from the host's model,
// its steps and their owners at any depth and the streams it started named
// by folder, each with its own signal; shown under the row until the
// person folds it, a state change (done among them) leaving it as it is;
// with nothing there, today's tree from /plans, as it was.

import { fullAsks } from "../plans/testfull";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels, type Rec } from "../model/store";
import { asksOfRecs, chatRec, planRec, questionRec } from "../model/testrecs";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { setLoggedForTest } from "../recent";
import { setPinnedForTest } from "../pinned";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { SideNav } from "./SideNav";
import { resetTreesForTest } from "./TreeRows";
import { askTree, nodeActivity } from "./asktree";
import { boxOf, shortDur } from "./box";
import type { TreeItem } from "./tree";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-21T12:00:00Z"));

const H = "hz";

/**
 * s1, "Fix the login bug in api": step 1 run by its sub-agent s1.1, whose
 * own plan has a step; step 2 running against a 20m box; step 3 handed to
 * an owner in the folder docs (s7); and a stream it started in
 * api/fix-login (s9), an ask of its own that needs the person.
 */
function recs(state = "working"): Rec[] {
  return [
    chatRec("s1", "/w/api", { title: "Fix the login bug in api", plan: "plan:s1", ask: { state, signal: "Step 2 of 3 · the password check", tree: ["s1", "s1.1", "s7", "s9"] } }),
    planRec(
      "s1",
      "/w/api",
      [
        { id: "1", title: "Read the sign-in code", status: "done", owner: "child 1", files: ["notes.md"] },
        { id: "2", title: "Fix the password check", status: "doing", started: "2026-12-21T11:48:00Z", box_at: "2026-12-21T12:08:00Z", critic: "1 finding, sent back (round 1)" },
        { id: "3", title: "Update the sign-in docs", status: "doing" },
        { id: "4", title: "Post to the team", status: "dropped", reason: "not needed" },
      ],
      { tracked: [{ step: "3", title: "Update the sign-in docs", worker: "s7", status: "doing", move: "agent" }] },
    ),
    questionRec({ id: "p4", session: "s1", step: "4", kind: "approve", question: "the post", status: "withdrawn", artifacts: [{ name: "post.md" }], edits: [{ kind: "withdrawn", by: "discussion", reason: "drop this", version: 1, at: "2026-12-21T11:59:00Z" }] }),
    chatRec("s1.1", "/w/api", { title: "Read the sign-in code", parent: { id: "s1" }, plan: "plan:s1.1", light: { run: "idle", outcome: "done" } }),
    planRec("s1.1", "/w/api", [{ id: "1", title: "List the handlers", status: "done" }]),
    chatRec("s7", "/w/docs", { title: "Update the docs", parent: { id: "s1" }, spawned: true, light: { run: "working" } }),
    chatRec("s9", "/w/api/fix-login", { title: "fix-login: Trim the password", parent: { id: "s1" }, spawned: true, ask: { state: "needs", signal: "Which fix?", tree: ["s9"] } }),
  ];
}

const flat = (items: TreeItem[], depth = 0): string[] =>
  items.flatMap((it) => [" ".repeat(depth * 2) + [it.folder, it.title].filter(Boolean).join(" ") + (it.kind === "step" ? " [" + it.status + "]" : " (" + it.activity + ")"), ...flat(it.children, depth + 1)]);

describe("askTree", () => {
  const asks = asksOfRecs([], recs(), H);
  const byChat = new Map(asks.map((a) => [a.host + "\n" + a.root.id, a]));
  const s1 = asks.find((a) => a.root.id === "s1")!;

  it("is the ask's steps, each owner's own steps under its step, then the streams it started, named by folder", () => {
    expect(flat(askTree(s1, byChat))).toEqual([
      "Read the sign-in [done]",
      "  List the handlers [done]", // the sub-agent's own plan, one deeper
      "Fix the password [doing]",
      "docs Update the sign-in [doing]", // run in another folder: its owner's folder before it
      "Post to the [dropped]",
      "fix-login Trim the password (waiting)", // its own ask's state: it needs the person
    ]);
  });

  it("opens whoever runs a step, else its place in the plan; a child its own chat", () => {
    const t = askTree(s1, byChat);
    expect(t[0].worker).toBe("s1.1");
    expect(t[1].worker).toBeUndefined();
    expect([t[1].plan, t[1].step]).toEqual(["s1", "2"]);
    expect(t[2].worker).toBe("s7");
    expect(t[4].worker).toBe("s9");
    expect(t[4].kind).toBe("agent"); // one kind: a row with a parent is a child (6a)
  });

  it("says how a closed step ended and what it wrote, and keeps a running step's clock", () => {
    const t = askTree(s1, byChat);
    expect(t[0].about).toEqual(["wrote notes.md"]);
    expect(t[3].about).toEqual(["Withdrawn by its discussion: drop this", "not needed"]);
    expect(t[1].box).toEqual({ started: "2026-12-21T11:48:00Z", boxAt: "2026-12-21T12:08:00Z" });
  });

  it("a reported step's tip leads with its outcome: its summary and its check, not its report", () => {
    const rs = recs().map((r) =>
      r.id === "plan:s1"
        ? planRec("s1", "/w/api", [{ id: "1", title: "Read the sign-in code", status: "done", owner: "child 1", result: "/d/1.report.md", summary: "Read it all", check: { command: "go test ./auth", exit: 0, ok: true } }])
        : r,
    );
    const a = asksOfRecs([], rs, H).find((x) => x.root.id === "s1")!;
    expect(askTree(a, byChat)[0].about).toEqual(["Done: Read it all. Check `go test ./auth` passed."]);
  });

  it("carries a step for review's critic verdict as its line (docs/product.md F21)", () => {
    const t = askTree(s1, byChat);
    expect(t[1].critic).toBe("critic: 1 finding, sent back (round 1)");
    expect(t[0].critic).toBeUndefined();
  });

  it("hangs a sub-agent named for a step (by its title) under that step, not again after the steps", () => {
    const [a] = asksOfRecs(
      [],
      [
        chatRec("w1", "/w/work", { title: "Summarize Friday", plan: "plan:w1", ask: { state: "done", tree: ["w1", "w1.1"] } }),
        planRec("w1", "/w/work", [{ id: "1", title: "Gather what was done", status: "done" }]),
        chatRec("w1.1", "/w/work", { title: "Gather what was done", parent: { id: "w1" }, light: { run: "idle", outcome: "done" } }),
      ],
      H,
    ).filter((x) => x.root.id === "w1");
    const t = askTree(a);
    expect(flat(t)).toEqual(["Gather what was [done]"]);
    expect(t[0].worker).toBe("w1.1");
  });

  it("opens a step's sub-agent by its address when the tree has no chat of it", () => {
    const [a] = asksOfRecs(
      [],
      [
        chatRec("w2", "/w/work", { title: "Ship it", plan: "plan:w2", ask: { state: "working", tree: ["w2"] } }),
        planRec("w2", "/w/work", [{ id: "1", title: "Build", status: "doing", owner: "child 5" }]),
      ],
      H,
    ).filter((x) => x.root.id === "w2");
    expect(askTree(a)[0].worker).toBe("w2.5"); // its own tab, not the step's place in w2's plan
  });

  it("is nothing for an ask with no plan that started nothing", () => {
    const [a] = asksOfRecs([], [chatRec("s2", "/w/web", { title: "Say hi", ask: { state: "done", tree: ["s2"] } })], H);
    expect(askTree(a)).toEqual([]);
  });

  it("reads a chat's signal: its own ask's state, else its light", () => {
    const n = (light: any) => ({ host: H, id: "x", open: { agent: "", sessionId: "x", cwd: "" }, cwd: "", light });
    expect(nodeActivity(n({ run: "working" }), undefined)).toBe("working");
    expect(nodeActivity(n({ run: "asking" }), undefined)).toBe("waiting");
    expect(nodeActivity(n({ run: "idle", outcome: "done" }), undefined)).toBe("done");
    expect(nodeActivity(n({ run: "stopped" }), undefined)).toBe("stopped");
    expect(nodeActivity(n({ run: "idle" }), undefined)).toBe("your-turn");
    expect(nodeActivity(n({ run: "working" }), { state: "done" } as any)).toBe("done");
  });

  it("reaches a cycle once", () => {
    const loop = [
      chatRec("c1", "/w/a", { title: "One", ask: { state: "working", tree: ["c1", "c2"] }, parent: { id: "c2" } }),
      chatRec("c2", "/w/b", { title: "Two", parent: { id: "c1" }, spawned: true }),
    ];
    const [a] = asksOfRecs([], loop, H).filter((x) => x.root.id === "c1");
    expect(flat(askTree(a))).toEqual(["b Two (your-turn)"]);
  });
});

describe("a running step's box", () => {
  it("says its time against its box, and past it", () => {
    const s = { started: "2026-12-21T11:48:00Z", boxAt: "2026-12-21T12:08:00Z" };
    expect(boxOf(s, Date.parse("2026-12-21T12:00:00Z"))).toEqual({ text: "12m of 20m", past: false });
    expect(boxOf(s, Date.parse("2026-12-21T12:09:00Z"))).toEqual({ text: "over 20m", past: true });
    expect(boxOf({}, Date.now())).toBeUndefined();
    expect(shortDur(65 * 60_000)).toBe("1h05m");
  });
});

// ---- on the side bar

let el: HTMLDivElement;
let root: Root;
const flush = () => act(async () => {});
const owner = newSession("s1", "dun", "/w/api", H);
owner.title = "Fix the login bug in api";

/** Today's tree of s1, from /plans: one tracked step. */
const todayPlans = () =>
  setPlansForTest(H, {
    plans: [{ session: "s1", agent: "dun", sessionId: "s1", cwd: "/w/api", goal: "Fix the login", closed: 0, total: 1, asks: 0, spawnedBy: "you", steps: [], tracked: [{ step: "9", title: "Today's tracked step", status: "doing", move: "agent" }] }],
    asks: [],
  });

beforeEach(() => {
  localStorage.clear();
  resetFolds();
  resetTreesForTest();
  resetModels();
  resetPlansForTest();
  setFavoritesForTest([]);
  setPinnedForTest([]);
  setLoggedForTest(H, []);
  store.setConnForTest(H, "dun", { state: "open", request: async () => ({}) } as any);
  store.set({
    host: H,
    hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [owner.key]: owner },
    wins: {},
    mru: [],
    layout: wm.empty,
    phone: false,
    popout: null,
    sidenav: true,
    switcher: false,
  });
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  store.setConnForTest(H, "dun", null);
});

const model = (state = "working", seq = 1) => applyTo(H, { epoch: "e1", seq, snapshot: true, records: recs(state) });
const rowItem = () => [...el.querySelectorAll<HTMLElement>(`.navSessItem[data-skey="${owner.key}"]`)].pop()!; // its row (a pinned one in Needs you is in Pinned last)
const toggle = () => rowItem().querySelector<HTMLButtonElement>(".navTreeBtn")!;
const shown = () => [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")].map((b) => b.querySelector(".navT")!.textContent);
const moreLine = () => el.querySelector<HTMLButtonElement>(".navTreeFold")!; // the tree's top level's (a nested one is after it)

describe("the side bar's ask trees", () => {
  it("shows the ask's tree under its row, its nested levels shut; each item its own signal", async () => {
    model();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => todayPlans()); // today's tree is there too, and not drawn
    expect(toggle().getAttribute("aria-expanded")).toBe("true"); // shown, nobody clicked
    expect(toggle().textContent).toBe("6"); // everything in it, the nested step too
    // What works and what needs the person; the done and the dropped step in the "N more" line, shut.
    expect(shown()).toEqual(["Fix the password", "docs Update the sign-in", "fix-login Trim the password", "2 more, 1 done"]);
    expect(shown()).not.toContain("Today's tracked step");
    const marks = [...el.querySelectorAll(".navTreeRow .navSt")].map((s) => s.getAttribute("class")!.replace("navSt ", ""));
    expect(marks[2]).toContain("waiting"); // the stream needs the person
    // The stream: its folder in the folder's quiet colour, before its title.
    const stream = [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")][2];
    expect(stream.querySelector(".navFolder")!.textContent).toBe("fix-login");
    expect(stream.getAttribute("aria-label")).toBe("fix-login: Trim the password · waiting on you · opens its chat");
    // The running step's clock, at its right.
    const running = [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")][0];
    expect(running.querySelector(".navM")!.textContent).toBe("12m of 20m");
    // Opened, the rest in place, last update first: step 1's runner's record, then the dropped step with no time.
    act(() => moreLine().click());
    expect(shown()).toEqual(["Fix the password", "docs Update the sign-in", "fix-login Trim the password", "2 more, 1 done", "Read the sign-in", "Post to the"]);
    expect([...el.querySelectorAll(".navTreeRow .navSt")].map((s) => s.getAttribute("class")!)[3]).toContain("done");
    // What a closed step did, in its label (the screen reader's and the tip).
    expect([...el.querySelectorAll(".navTreeRow")][4].getAttribute("aria-label")).toContain("wrote notes.md");
    expect([...el.querySelectorAll(".navTreeRow")][5].getAttribute("aria-label")).toContain("dropped · Withdrawn by its discussion: drop this · not needed");
    // A deeper level opens at its own count, with its own "N more" line: its one step is done.
    const inner = el.querySelector<HTMLButtonElement>(".navTreeItem .navTreeBtn")!;
    expect(inner.getAttribute("aria-expanded")).toBe("false");
    act(() => inner.click());
    expect(shown()).toEqual(["Fix the password", "docs Update the sign-in", "fix-login Trim the password", "2 more, 1 done", "Read the sign-in", "1 more, 1 done", "Post to the"]);
  });

  it("an ask with nothing in its tree keeps today's", async () => {
    applyTo(H, { epoch: "e1", seq: 1, snapshot: true, records: [chatRec("s1", "/w/api", { title: "Fix the login bug in api", ask: { state: "working", tree: ["s1"] } })] });
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => todayPlans());
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    act(() => toggle().click());
    expect(shown()).toEqual(["Today's tracked step"]);
  });

  it("is folded and unfolded only by the person: a state change, done among them, leaves it as it is", async () => {
    model();
    setFavoritesForTest([{ host: H, agent: "dun", sessionId: owner.id, cwd: owner.cwd }]); // pinned: done, it stays on the bar (else in Working's Recent window, which draws no trees)
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    act(() => toggle().click()); // the person folds it
    expect(shown()).toEqual([]);
    act(() => model("needs", 2));
    await flush();
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    act(() => model("done", 3));
    await flush();
    expect(toggle().getAttribute("aria-expanded")).toBe("false"); // done does not open it
    act(() => toggle().click()); // the person opens it
    expect(shown()).toHaveLength(4); // three live, the "N more" line
    act(() => moreLine().click());
    expect(shown()).toHaveLength(6);
    act(() => model("working", 4));
    await flush();
    expect(shown()).toHaveLength(6); // the "N more" line stays open too
  });

  it("stays shown when the ask is done (pinned: else it is in Working's Recent window, which draws no trees)", async () => {
    model("done");
    setFavoritesForTest([{ host: H, agent: "dun", sessionId: owner.id, cwd: owner.cwd }]);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(rowItem()).not.toBeNull();
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    expect(shown()).toEqual(["Fix the password", "docs Update the sign-in", "fix-login Trim the password", "2 more, 1 done"]);
  });

  it("is drawn once: a pinned row that needs the person is in Needs you and in Pinned, its tree under Pinned's", async () => {
    model("needs");
    setFavoritesForTest([{ host: H, agent: "dun", sessionId: owner.id, cwd: owner.cwd }]);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(el.querySelectorAll(`[data-sec="needs"] .navSessItem[data-skey="${owner.key}"]`).length).toBe(1);
    expect(el.querySelectorAll(`[data-sec="pinned"] .navSessItem[data-skey="${owner.key}"]`).length).toBe(1);
    expect(el.querySelectorAll(".navTreeWrap").length).toBe(1);
    expect(el.querySelector('[data-sec="needs"] .navTreeWrap')).toBeNull();
    setFavoritesForTest([]);
  });

  it("not pinned, a row that needs the person is in Needs you alone, its tree with it", async () => {
    model("needs");
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(el.querySelectorAll(`.navSessItem[data-skey="${owner.key}"]`).length).toBe(1);
    expect(el.querySelectorAll('[data-sec="needs"] .navTreeWrap').length).toBe(1);
  });
});

describe("a step its own stream works", () => {
  it("leaves the folder to the stream's row under it, so the step's title has the room; its label still says whose", async () => {
    const { TreeList, toggleTree } = await import("./TreeRows");
    const stream: TreeItem = { key: "st", kind: "agent", host: H, title: "Fix the signup", full: "Fix the signup", folder: "fix-signup", children: [] };
    const step: TreeItem = { key: "s1", kind: "step", host: H, title: "Fix signup in", full: "Fix signup in the api", status: "doing", folder: "fix-signup", children: [stream] };
    const other: TreeItem = { key: "s2", kind: "step", host: H, title: "Update the docs", full: "Update the docs", status: "doing", folder: "docs", children: [] };
    act(() => toggleTree("t"));
    act(() => root.render(<TreeList tkey="t" items={[step, other]} onOpen={() => {}} />));
    const rows = [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")];
    expect(rows[0].querySelector(".navT")!.textContent).toBe("Fix signup in");
    expect(rows[0].getAttribute("aria-label")).toContain("by fix-signup");
    expect(rows[1].querySelector(".navT")!.textContent).toBe("docs Update the docs"); // owned elsewhere, no stream of its own: its folder first
  });
});

// Carl 2026-12-30: the row's "needs you · Step 4 of 6 · Proposal…" line and its
// tree's "Proposal: Push branch · you" rows did nothing that opened the ask.
describe("what needs you opens its ask", () => {
  /** s1's plan: step 4, a proposal waiting on the person; step 5, one more proposal of the same first three words. */
  const needRecs = (): Rec[] => [
    chatRec("s1", "/w/api", { title: "Fix the login bug in api", plan: "plan:s1", ask: { state: "needs", signal: "Step 4 of 6 · Proposal: Push branch", tree: ["s1"] } }),
    planRec("s1", "/w/api", [
      { id: "4", title: "Proposal: Push branch fix-login", status: "blocked", blocked_by: "you", ask: "approve" },
      { id: "5", title: "Proposal: Push branch docs", status: "blocked", blocked_by: "you", ask: "approve" },
    ]),
  ];
  const listedAsk = (more: object = {}) => ({ id: "pa4", session: "s1", agent: "dun", sessionId: "s1", cwd: "/w/api", step: "4", kind: "approve", question: "Push fix-login?", spawnedBy: "you", ...more });
  const pane = () => Object.values(store.get().wins).find((w: any) => w.kind === "plans") as any;
  const show = async () => {
    applyTo(H, { epoch: "e1", seq: 1, snapshot: true, records: needRecs() });
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
  };
  const treeRow = (t: string) => [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")].find((b) => b.querySelector(".navT")!.textContent === t)!;

  it("the row's needs-you words open the step's ask, waiting on a session (owner first) as on you; the row's Open too", async () => {
    setPlansForTest(H, { plans: [], asks: [listedAsk({ to: "s7", toName: "site:0912" })] });
    await show();
    const words = rowItem().querySelector<HTMLElement>(".navStateGo")!;
    expect(words.textContent).toBe("needs you");
    act(() => words.click());
    expect(fullAsks(store.get())).toEqual([H + "\npa4"]);
    expect(Object.values(store.get().wins).some((w: any) => w.kind === "session" && w.sessionId === "s1")).toBe(true); // its chat too, the card in it (ChatAsks.tsx openAsk)
    expect(rowItem().querySelector(".navRowAct button")!.textContent).toBe("Open");
  });

  it("a tree step whose ask waits on a session names that session, not you", async () => {
    setPlansForTest(H, { plans: [], asks: [listedAsk({ to: "s7", toName: "site:0912" })] });
    await show();
    const word = (t: string) => treeRow(t).querySelector(".navM")!.textContent;
    expect(word("Proposal: Push branch fix-login")).toBe("site:0912");
    expect(treeRow("Proposal: Push branch fix-login").getAttribute("aria-label")).toContain("waiting on site:0912");
    expect(word("Proposal: Push branch docs")).toBe("you"); // no ask listed for it: the step's own word
  });

  it("a tree step whose move is yours opens its ask; two steps of one three-word title are told apart", async () => {
    setPlansForTest(H, { plans: [], asks: [listedAsk({ session: "s1.2", sessionId: "s1.2" })] }); // asked by a sub-agent's session
    await show();
    expect(shown()).toEqual(["Proposal: Push branch fix-login", "Proposal: Push branch docs"]);
    act(() => treeRow("Proposal: Push branch fix-login").click());
    expect(fullAsks(store.get())).toEqual([H + "\npa4"]);
    expect(Object.values(store.get().wins).some((w: any) => w.kind === "session" && w.sessionId === "s1.2")).toBe(true); // the asking chat too, the card in it: as Needs you's Answer does (ChatAsks.tsx openAsk)
    expect(treeRow("Proposal: Push branch fix-login").getAttribute("aria-label")).toMatch(/opens its ask$/);
  });

  it("not listed yet: the step's place in its plan, which says why", async () => {
    setPlansForTest(H, { plans: [], asks: [] });
    await show();
    act(() => treeRow("Proposal: Push branch docs").click());
    expect(pane()?.view).toEqual({ host: H, session: "s1", step: "5" });
    act(() => rowItem().querySelector<HTMLElement>(".navStateGo")!.click());
    expect(pane()?.view).toEqual({ host: H, session: "s1", step: "4" }); // the first step that needs you
  });
});
