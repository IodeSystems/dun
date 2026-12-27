// @vitest-environment happy-dom
// The tracked work under each session (tree.ts, TreeRows.tsx): the tree
// built from the plans' tracked steps (nested by parent, across plans) and
// the session's sub-agents, the row's quiet count, shut until clicked; a
// click opening the chat of whoever works an item, or a step's place in its
// plan; the Tasks heading's summary and the Tasks view it opens; sub-agent
// rows nested under their parent's in the side bar and the session list.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { navModel, type NavSession } from "./model";
import { SideNav } from "./SideNav";
import { resetTreesForTest } from "./TreeRows";
import { dundIds, moveWord, sessionTree, stepActivity, subParent, summaryText, taskCounts, treeCount, treeOpens, type TreeItem } from "./tree";
import { PlansWin } from "../plans/PlansWin";
import { resetPlansForTest, setPlansForTest, toPlan, toAsk, type Plan } from "../plans/plans";
import { setLoggedForTest, type Logged } from "../recent";
import { nestSubs } from "../sessions";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const tr = (step: string, title: string, more: Record<string, unknown> = {}) => ({ step, title, status: "todo", move: "agent", ...more });
const planRow = (session: string, tracked: unknown[], more: Record<string, unknown> = {}) => ({
  session, agent: "dun", sessionId: session, cwd: "/w/site", goal: "Launch the beta site", closed: 1, total: 4, asks: 0, spawnedBy: "you", steps: [], tracked, ...more,
});
const plan = (session: string, tracked: unknown[], more: Record<string, unknown> = {}) => toPlan("hz", planRow(session, tracked, more))!;

// d1's plan: step 2 (a sub-agent works it, d1.1), step 3 under 2, step 4
// delegated to d7, whose own top step 1 nests under it; step 5 nobody works.
const d1Tracked = [
  tr("2", "Hero copy for the landing page", { worker: "d1.1", status: "doing" }),
  tr("3", "Pricing table", { worker: "d1", parent: "d1#2" }),
  tr("4", "Parser", { worker: "d7", move: "someone" }),
  tr("5", "Pick a domain", { move: "you", status: "blocked" }),
];
const d7Tracked = [tr("1", "Grammar", { worker: "d7", parent: "d1#4", status: "done" })];
// d1.1 (the sub-agent working step 2) wrote a sub-plan.
const subTracked = [tr("1", "Draft three headlines", { worker: "d1.1", parent: "d1#2" })];

const flat = (items: TreeItem[], depth = 0): string[] => items.flatMap((it) => [" ".repeat(depth * 2) + it.title, ...flat(it.children, depth + 1)]);

describe("sessionTree", () => {
  const plans = [plan("d1", d1Tracked), plan("d7", d7Tracked), plan("d1.1", subTracked)];

  it("nests the tracked steps by parent, across plans, a sub-agent's own under the step it works", () => {
    const t = sessionTree("hz", new Set(["d1"]), plans);
    expect(flat(t)).toEqual(["Hero copy for", "  Pricing table", "  Draft three headlines", "Parser", "  Grammar", "Pick a domain"]);
    expect(t[0].full).toBe("Hero copy for the landing page");
    expect(treeCount(t)).toBe(6);
  });

  it("is a delegated owner's own tree too, its top steps at the top", () => {
    expect(flat(sessionTree("hz", new Set(["d7"]), plans))).toEqual(["Grammar"]);
  });

  it("lists a sub-agent that works no tracked step, with its own plan's top steps", () => {
    const sub = (id: string, short: string) => ({ s: newSession(id, "dun", "/w/site", "hz"), short, title: "site " + short, activity: "working" as const });
    const t = sessionTree("hz", new Set(["d1"]), [plan("d1", []), plan("d1.3", [tr("1", "Check the links")])], [sub("d1.3", "Audit the old site"), sub("d1.1", "")]);
    expect(t.map((x) => [x.kind, x.title, x.worker, x.activity])).toEqual([
      ["agent", "Audit the old", "d1.3", "working"],
      ["agent", "site", "d1.1", "working"], // no title: its name
    ]);
    expect(flat(t[0].children)).toEqual(["Check the links"]);
    // One that works a step is that step's row, not a second one.
    expect(sessionTree("hz", new Set(["d1"]), plans, [sub("d1.1", "Hero")]).filter((x) => x.kind === "agent")).toEqual([]);
  });

  it("stops at a cycle, and leaves other hosts' plans out", () => {
    const loop = [plan("a", [tr("1", "One", { parent: "b#1" })]), plan("b", [tr("1", "Two", { parent: "a#1" })])];
    expect(flat(sessionTree("hz", new Set(["a"]), loop))).toEqual(["One", "  Two"]);
    expect(sessionTree("box", new Set(["d1"]), plans)).toEqual([]);
  });

  it("knows a session by its id, its rebuilt log's agent id and its plan's owner id", () => {
    const n = { key: "hz/dun/g1", s: newSession("g1", "dun", "/w", "hz"), l: { agentSessionId: "d9" } as Logged } as Pick<NavSession, "key" | "s" | "l">;
    expect([...dundIds(n, [{ host: "hz", agent: "dun", sessionId: "g1", session: "d1" }])]).toEqual(["g1", "d9", "d1"]);
  });

  it("opens whoever works an item, else the step's place in its plan", () => {
    const t = sessionTree("hz", new Set(["d1"]), plans);
    expect(treeOpens(t[0])).toEqual({ agent: "d1.1" });
    expect(treeOpens(t[2])).toEqual({ plan: "d1", step: "5" });
  });

  it("marks a step by the sessions' legend, and says whose move when not the agent's", () => {
    const [hero, parser, domain] = sessionTree("hz", new Set(["d1"]), plans);
    expect([stepActivity(hero), stepActivity(parser), stepActivity(domain), stepActivity(parser.children[0])]).toEqual(["plan-working", "your-turn", "waiting", "done"]);
    expect([moveWord(hero), moveWord(parser), moveWord(domain), moveWord(parser.children[0])]).toEqual(["", "someone", "you", ""]);
  });

  it("carries a delegated step's old title and its watch's retarget, the old target short", () => {
    const long = "gh pr view 212 --repo iodesystems/dun --json state,mergedAt";
    const p = plan("d2", [tr("1", "Fix landed via PR 230", { worker: "d8", move: "checking", was: "PR 212", watch: "gh pr view 230", retargeted: { from: long, to: "gh pr view 230", at: "2026-12-17T09:30:00Z", note: "split" } })]);
    expect(p.tracked[0]).toMatchObject({ was: "PR 212", watch: "gh pr view 230", retargeted: { from: long, at: "2026-12-17T09:30:00Z", note: "split" } });
    const [it] = sessionTree("hz", new Set(["d2"]), [p]);
    expect(it).toMatchObject({ title: "Fix landed via", was: "PR 212", retargeted: "gh pr view 212 --repo iodesystems/dun -…" });
    expect(it.retargeted!.length).toBe(40);
    expect(sessionTree("hz", new Set(["d1"]), plans)[0].retargeted).toBeUndefined();
  });

  it("reads a sub-agent's session id", () => {
    expect(subParent("d1.2")).toBe("d1");
    expect(subParent("20261217-010203.12")).toBe("20261217-010203");
    expect(subParent("d1")).toBeUndefined();
    expect(subParent("d1.0")).toBeUndefined();
  });
});

describe("taskCounts", () => {
  const idle = { activity: "your-turn" as const, subagents: 0, s: newSession("x", "dun", "/w", "hz") };
  it("counts the owners running: in a turn, with sub-agents or shells, queued; and what waits on the person", () => {
    const ps: Plan[] = [
      plan("a", []),
      plan("b", []),
      plan("c", [], { queued: true }),
      plan("d", []),
      plan("e", []),
      plan("f", [tr("1", "Pick", { move: "you" }), tr("2", "Approve copy", { move: "you" }), tr("3", "Done", { move: "agent" })]),
    ];
    const owners: Record<string, Pick<NavSession, "activity" | "subagents" | "s">> = {
      a: { ...idle, activity: "working" },
      b: { ...idle, subagents: 2 },
      d: { ...idle, s: { ...idle.s, jobs: [{ id: 1, owner: "main", cmd: "make", state: "running" }] } as Session },
      e: idle,
    };
    const asks = [toAsk("hz", { id: "pa1", session: "f", agent: "dun", sessionId: "f", cwd: "/w", step: "1", kind: "choose", question: "Which?" })!];
    expect(taskCounts(ps, asks, (p) => owners[p.session])).toEqual({ running: 4, waiting: 2 }); // step 1's ask counts once
    // A sub-agent running counts its owner.
    expect(taskCounts([plan("e", [])], [], () => idle, () => [{ ...idle, activity: "working" }])).toEqual({ running: 1, waiting: 0 });
  });

  it("says it in plain words", () => {
    expect(summaryText({ running: 2, waiting: 1, total: 5 })).toBe("5 tasks · 2 running · 1 waiting on you");
    expect(summaryText({ running: 1, waiting: 0, total: 1 })).toBe("1 task · 1 running");
    expect(summaryText({ running: 0, waiting: 3, total: 2 })).toBe("2 tasks · 3 waiting on you");
    expect(summaryText({ running: 0, waiting: 0, total: 4 })).toBe("4 tasks");
    expect(summaryText({ running: 0, waiting: 0, total: 0 })).toBe("No tasks");
  });
});

describe("sub-agent rows", () => {
  const at = new Date().toISOString(); // one time for all: newest first is then the list's order
  const row = (id: string, more: Partial<Logged> = {}): Logged => ({ host: "hz", agent: "dun", sessionId: id, cwd: "/w/site", updated: at, size: 1, live: false, dund: true, ...more });
  const st = { host: "hz", hosts: [], conns: {}, sessions: {}, wins: {}, layout: wm.empty };

  it("nest under their parent's in the side bar; a waiting one stays in Waiting on you", () => {
    const m = navModel(st, { hz: [row("d1"), row("d1.1", { parent: "d1", title: "Hero copy" }), row("d1.2", { parent: "d1", activity: "waiting" }), row("x.1", { parent: "x" })] });
    expect(m.rest.map((n) => n.s.id)).toEqual(["d1", "x.1"]); // x is not listed: its sub-agent stays
    expect(m.waiting.map((n) => n.s.id)).toEqual(["d1.2"]);
    expect(m.subsOf["hz/dun/d1"].map((n) => [n.s.id, n.parent])).toEqual([["d1.1", "d1"]]);
    expect(m.every.map((n) => n.s.id)).toContain("d1.1");
  });

  // A plan owner (dund's spawnedBy) and a stream another session started
  // (its gateway's startedBy, "<agent>:<session>") nest as a sub-agent
  // does (docs/notes/stream-children.md, phase b); "you" and a row from an
  // older host (neither field) stay roots.
  it("nest a plan owner and a started stream under who started them", () => {
    const rows = [row("r1"), row("k1", { startedBy: "dun:r1", title: "fix-login" }), row("o1", { spawnedBy: "r1" }), row("p1", { spawnedBy: "you" }), row("q1")];
    const m = navModel(st, { hz: rows });
    expect(m.rest.map((n) => n.s.id)).toEqual(["r1", "p1", "q1"]);
    expect(m.subsOf["hz/dun/r1"].map((n) => [n.s.id, n.parent])).toEqual([["k1", "r1"], ["o1", "r1"]]);
    expect(nestSubs(rows).map(({ l, sub }) => (sub ? "  " : "") + l.sessionId)).toEqual(["r1", "  k1", "  o1", "p1", "q1"]);
  });

  it("follow their parent's in the session list", () => {
    const rows = [row("d1.1", { parent: "d1" }), row("d2"), row("d1"), row("x.1", { parent: "x" })];
    expect(nestSubs(rows).map(({ l, sub }) => (sub ? "  " : "") + l.sessionId)).toEqual(["d2", "d1", "  d1.1", "x.1"]);
  });
});

// ---- the side bar

let host: HTMLDivElement;
let root: Root;
const owner = newSession("d1", "dun", "/w/site", "hz");
beforeEach(() => {
  localStorage.clear();
  resetFolds();
  resetTreesForTest();
  setFavoritesForTest([]);
  resetPlansForTest();
  setLoggedForTest("hz", []);
  store.setConnForTest("hz", "dun", { state: "open", request: async () => ({}) } as any);
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [owner.key]: owner }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false, toast: undefined });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});

const sessItem = () => host.querySelector<HTMLElement>(`[data-sec="working"] .navSessItem[data-skey="${owner.key}"]`)!;
const treeRows = () => [...host.querySelectorAll<HTMLButtonElement>('[data-sec="working"] .navTreeRow')];

describe("the side bar's tree", () => {
  beforeEach(() => setPlansForTest("hz", { plans: [planRow("d1", d1Tracked), planRow("d7", d7Tracked, { cwd: "/w/parser" }), planRow("d1.1", subTracked)], asks: [] }));

  it("shows a quiet count on the session's row, its tree shut until the count is clicked", () => {
    act(() => root.render(<SideNav variant="rail" />));
    const btn = sessItem().querySelector<HTMLButtonElement>(".navTreeBtn")!;
    expect(btn.textContent).toBe("6"); // everything inside, the nested ones too
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(treeRows()).toEqual([]);
    act(() => btn.click());
    expect(btn.getAttribute("aria-expanded")).toBe("true");
    expect(treeRows().map((b) => b.querySelector(".navT")!.textContent)).toEqual(["Hero copy for", "Parser", "Pick a domain"]);
    expect(treeRows()[2].querySelector(".navM")!.textContent).toBe("you");
    // A nested item's own tree is shut too.
    const inner = host.querySelector<HTMLButtonElement>('[data-sec="working"] .navTreeItem .navTreeBtn')!;
    expect(inner.textContent).toBe("2");
    act(() => inner.click());
    expect(treeRows().map((b) => b.querySelector(".navT")!.textContent)).toEqual(["Hero copy for", "Pricing table", "Draft three headlines", "Parser", "Pick a domain"]);
    act(() => btn.click());
    expect(treeRows()).toEqual([]);
  });

  it("shows a retargeted step's old target as a quiet line under its row, its old title in the tip", () => {
    setPlansForTest("hz", { plans: [planRow("d1", [tr("4", "Fix landed via PR 230", { worker: "d7", move: "checking", was: "PR 212", retargeted: { from: "gh pr view 212", to: "gh pr view 230", at: "2026-12-17T09:30:00Z" } }), tr("5", "Pick a domain")])], asks: [] });
    act(() => root.render(<SideNav variant="rail" />));
    act(() => sessItem().querySelector<HTMLButtonElement>(".navTreeBtn")!.click());
    const notes = [...host.querySelectorAll('[data-sec="working"] .navTreeNote')].map((n) => n.textContent);
    expect(notes).toEqual(["retargeted from gh pr view 212"]); // the other step has none
    expect(treeRows()[0].title).toContain("was PR 212");
    expect(treeRows()[0].title).toContain("retargeted from gh pr view 212");
  });

  it("opens the chat of the sub-agent working an item, and a step nobody works in its plan", () => {
    act(() => root.render(<SideNav variant="rail" />));
    act(() => sessItem().querySelector<HTMLButtonElement>(".navTreeBtn")!.click());
    act(() => treeRows()[0].click());
    expect(Object.values(store.get().wins)).toEqual([expect.objectContaining({ kind: "session", host: "hz", agent: "dun", sessionId: "d1.1" })]);
    act(() => treeRows()[2].click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: "hz", session: "d1", step: "5" } });
  });

  it("puts the summary at the top of Tasks; a click opens the Tasks view", () => {
    act(() => root.render(<SideNav variant="rail" />));
    const sum = host.querySelector<HTMLButtonElement>('[data-sec="plans"] .navSummary')!;
    expect(sum.textContent).toBe("3 tasks · 1 waiting on you"); // step 5's move is the person's; no owner runs
    act(() => sum.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: "tasks" });
  });

  it("shows the summary in the phone's drawer too", () => {
    store.set({ phone: true });
    act(() => root.render(<SideNav variant="drawer" />));
    expect(host.querySelector('[data-sec="plans"] .navSummary')!.textContent).toBe("3 tasks · 1 waiting on you");
  });

  it("nests a sub-agent's session row in its parent's tree", () => {
    setPlansForTest("hz", { plans: [], asks: [] });
    setLoggedForTest("hz", [{ host: "hz", agent: "dun", sessionId: "d1.4", parent: "d1", title: "Audit the old site", cwd: "/w/site", updated: new Date().toISOString(), size: 1, live: false, dund: true }]);
    act(() => root.render(<SideNav variant="rail" />));
    expect([...host.querySelectorAll('[data-sec="working"] .navSessItem')].map((e) => e.getAttribute("data-skey"))).toEqual([owner.key]);
    act(() => sessItem().querySelector<HTMLButtonElement>(".navTreeBtn")!.click());
    expect(treeRows().map((b) => b.querySelector(".navT")!.textContent)).toEqual(["Audit the old"]);
    act(() => treeRows()[0].click());
    expect(Object.values(store.get().wins)).toEqual([expect.objectContaining({ kind: "session", sessionId: "d1.4" })]);
  });
});

describe("the Tasks view and a step's place", () => {
  it("lists every plan with its count and the summary; a step opened from the tree is marked", () => {
    setPlansForTest("hz", { plans: [planRow("d1", d1Tracked)], asks: [] });
    act(() => root.render(<PlansWin view="tasks" />));
    expect(host.querySelector(".plHead")!.textContent).toBe("Tasks");
    expect(host.querySelector(".tkSummary")!.textContent).toBe("1 task · 1 waiting on you");
    expect(host.querySelector(".tkPlan .navT")!.textContent).toBe("site Launch the beta");
    expect(host.querySelector(".tkPlan .navTreeBtn")!.textContent).toBe("4"); // d7's and d1.1's plans are not listed here
    expect(host.querySelector(".navTreeRow")).toBeNull();
    setPlansForTest("hz", { plans: [planRow("d1", d1Tracked, { steps: [{ id: "4", title: "Parser", status: "todo" }, { id: "5", title: "Pick a domain", status: "blocked" }] })], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1", step: "5" }} />));
    expect([...host.querySelectorAll(".plStep")].map((e) => e.classList.contains("here"))).toEqual([false, true]);
  });
});
