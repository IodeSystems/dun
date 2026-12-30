// @vitest-environment happy-dom
// Waiting on you as a queue (waitqueue.ts, QueueView.tsx; docs/asks.md):
// the order (what blocks the most first, then the oldest, a plan's items
// together, Later at the end), the briefing on top of the owner's chat,
// Next and Later, the next opening when one resolves, a proposal's Approve
// on the right, and the stale paths: a stopped owner's chat opened, an
// ended owner's step handed to its parent, a stale ask reopened with its
// main session.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { sessionKey, winTitle } from "../hosts";
import { PlansWin } from "./PlansWin";
import { SideNav } from "../nav/SideNav";
import { resetFolds } from "../nav/fold";
import { setPinnedForTest } from "../pinned";
import { resetLaterForTest, shortLink } from "./QueueView";
import { markAnswered, resetPlansForTest, setPlansForTest, toAsk, toAskStep, toBrief } from "./plans";
import { handOverText, nextOf, queueOf } from "./waitqueue";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const brief = {
  tldr: "Pick the parser: hand-written or generated.",
  options: [
    { label: "Hand-written", pros: "fast errors", cons: "more code", risks: "drift from the grammar" },
    { label: "Generated", pros: "one grammar", cons: "a build step", risks: "slow errors" },
  ],
  recommend: "Generated",
  why: "the grammar is the spec",
  files: ["docs/grammar.md"],
  links: ["https://example.com/issue/12"],
};
const ask = (id: string, more: object = {}) => ({
  id,
  session: "d1",
  agent: "dun",
  sessionId: "d7",
  cwd: "/w/site",
  step: "",
  goal: "",
  kind: "choose",
  question: "Which parser?",
  options: [{ label: "Hand-written" }, { label: "Generated" }],
  recommend: "Generated",
  at: "2026-12-16T14:00:00Z",
  live: undefined,
  ...more,
});
const keptAsk = (id: string, more: object = {}) => ask(id, { step: "2", ...more });

describe("the order", () => {
  it("puts what blocks the most first, then the oldest, a plan's items together, Later last", () => {
    const a = toAsk("hz", keptAsk("a", { plan: "p1", blocks: 0, at: "2026-12-16T10:00:00Z" }))!;
    const b = toAsk("hz", keptAsk("b", { plan: "p2", blocks: 3, at: "2026-12-16T12:00:00Z" }))!;
    const c = toAsk("hz", keptAsk("c", { plan: "p1", blocks: 1, at: "2026-12-16T13:00:00Z" }))!;
    const d = toAsk("hz", keptAsk("d", { plan: "p3", blocks: 0, at: "2026-12-16T09:00:00Z" }))!;
    const keys = (l: { key: string }[]) => l.map((x) => x.key.split("\n")[1]);
    expect(keys(queueOf([a, b, c, d], []))).toEqual(["b", "c", "a", "d"]);
    expect(keys(queueOf([a, b, c, d], [], ["hz\nb"]))).toEqual(["c", "a", "d", "b"]);
    expect(keys(queueOf([a, b, c, d], [], [], ["hz\nd", "hz\na"]))).toEqual(["d", "a", "b", "c"]); // pinned on top, in the order pinned
    const q = queueOf([a, b], []);
    expect(nextOf(q, "hz\nb")?.key).toBe("hz\na");
    expect(nextOf(q, "hz\na")?.key).toBe("hz\nb"); // it wraps
    expect(nextOf(q.slice(0, 1), "hz\nb")).toBeUndefined();
  });

  it("reads the briefing, the owner and the ask steps defensively", () => {
    expect(toBrief({})).toBeUndefined();
    expect(toBrief({ options: [{ label: "A", pros: "p" }, { nope: 1 }], links: ["x", 3] })).toEqual({ options: [{ label: "A", pros: "p" }], links: ["x"], files: [] });
    const a = toAsk("hz", keptAsk("a", { brief, owner: { session: "d7", plan: "/p", step: "1", parent: "d0", parentStep: "4" }, stale: true, blocks: 2 }))!;
    expect(a.brief?.recommend).toBe("Generated");
    expect(a.owner).toEqual({ session: "d7", plan: "/p", step: "1", parent: "d0", parentStep: "4" });
    expect([a.stale, a.blocks]).toEqual([true, 2]);
    expect(toAskStep("hz", { id: "step:p#4", plan: "p", step: "4", owner: "d7", state: "gone", parent: { agent: "dun", sessionId: "d0", cwd: "/w" } })).toBeUndefined();
    const s = toAskStep("hz", { id: "step:p#4", plan: "p", step: "4", title: "Parser", owner: "d7", state: "ended", blocks: 2, parent: { agent: "dun", sessionId: "d0", cwd: "/w/site" }, brief: { question: "Which parser?", brief } })!;
    expect(s.brief?.brief?.tldr).toBe(brief.tldr);
    expect(handOverText({ kind: "step", key: "k", s })).toMatch(/owner of your step 4 \("Parser"\) ended[\s\S]*session d7[\s\S]*Recommended: Generated/);
  });

  it("shortens a link for its row", () => {
    expect(shortLink("https://example.com/issue/12/")).toBe("example.com/issue/12");
    expect(shortLink("https://" + "a".repeat(60))).toHaveLength(48);
  });
});

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetPlansForTest();
  resetLaterForTest();
  resetFolds();
  const owner = applyNotes(newSession("d7", "dun", "/w/site", "hz"), [], 0);
  const main = { ...applyNotes(newSession("d0", "dun", "/w/site", "hz"), [], 0), connected: false }; // its messages wait in its queue
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [owner.key]: owner, [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const view = (at = "") => act(() => root.render(<PlansWin view={{ queue: at }} />));
const pos = () => host.querySelector(".plQPos")!.textContent;
const click = (sel: string, text: string) => act(() => [...host.querySelectorAll<HTMLButtonElement>(sel)].find((b) => b.textContent === text)!.click());

describe("the queue", () => {
  it("shows the briefing on top of the owner's chat, the recommendation marked, a file opening in the editor", () => {
    setPlansForTest("hz", { asks: [keptAsk("a", { brief })] });
    view();
    expect(winTitle({ id: "plans", kind: "plans", view: { queue: "" } }, "hz")).toBe("Waiting on you");
    expect(host.querySelector(".plBriefT")!.textContent).toBe(brief.tldr);
    // A choice's options are said once: its answer's rows, each with its pros, cons and risks.
    expect(host.querySelector(".plBriefOpts")).toBeNull();
    const opts = [...host.querySelectorAll(".plOpts .plOpt")];
    expect(opts.map((b) => b.querySelector(".plOptLabel")!.textContent)).toEqual(["Hand-written", "Generated (Recommended)", "Other…"]);
    expect(opts[0].textContent).toContain("risks drift from the grammar");
    expect(opts[1].textContent).toContain("pros one grammar");
    expect(host.querySelector(".plBriefSee a")!.getAttribute("href")).toBe("https://example.com/issue/12");
    click(".plBriefSee button", "docs/grammar.md");
    expect(Object.values(store.get().wins).find((w) => w.kind === "editor")).toMatchObject({ host: "hz", path: "/w/site/docs/grammar.md" });
    expect(host.querySelector(".chatPane .chatWait")).toBeNull(); // the owner's chat, held by the desk
  });

  it("says the question once: the head, the task under it, the tl;dr in the briefing, the card only what answers it", () => {
    setPlansForTest("hz", { asks: [keptAsk("a", { brief, goal: "Ship the parser", question: "Which parser?" })] });
    view();
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Which parser?"); // the question, not the tl;dr
    expect(host.querySelector(".plQState")!.textContent).toBe("Ship the parser"); // no "step 2 · choose"
    expect(host.querySelector(".plBigQ")).toBeNull();
    expect(host.querySelectorAll(".plBriefT")).toHaveLength(1);
    expect(host.querySelector(".plAsk .plAskHead, .plAsk .plQ")).toBeNull();
    expect(host.querySelector(".plQItem")!.textContent!.split("Which parser?").length - 1).toBe(1);
  });

  // Carl 2026-12-28: "all that vertical space is consumed by the question
  // as opposed to being an item in the chat, scrollable."
  it("draws the item as the first entry of its chat, inside the chat's one scroll", () => {
    setPlansForTest("hz", { asks: [keptAsk("a", { brief, goal: "Ship the parser", question: "Which parser?" })] });
    view();
    const item = host.querySelector(".plQItem")!;
    expect(item.closest(".chatPane .log")).toBeTruthy(); // in the log's scroll, not above it
    expect(item.querySelector(".plHead")!.textContent).toBe("site asks: Which parser?");
    expect(host.querySelector(".plQReturn")).toBeNull(); // in view: no line back to it
  });

  it("goes on with Next and Later, and opens the next when the one shown resolves", () => {
    setPlansForTest("hz", { asks: [keptAsk("a", { plan: "p1", blocks: 2, question: "First?" }), keptAsk("b", { plan: "p2", question: "Second?" })] });
    view();
    expect(pos()).toBe("1 of 2");
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: First?");
    click(".plQBar button", "Next");
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Second?");
    click(".plQBar button", "Later");
    // Later moved "b" to the end, the view on "a" again
    expect(pos()).toBe("1 of 2");
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: First?");
    act(() => setPlansForTest("hz", { asks: [keptAsk("b", { plan: "p2", question: "Second?" })] }));
    expect(pos()).toBe(""); // one: no "1 of 1"
    expect([...host.querySelectorAll(".plQBar button")].map((b) => b.textContent)).not.toContain("Next"); // nor Later, Next
    expect([...host.querySelectorAll(".plQBar button")].map((b) => b.textContent)).not.toContain("Later");
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Second?");
    act(() => setPlansForTest("hz", { asks: [] }));
    expect(host.querySelector(".plQBar")).toBeNull(); // all done
  });

  it("keeps a proposal's Approve, primary, on the right", () => {
    setPlansForTest("hz", { asks: [keptAsk("o", { kind: "approve", question: "Send it?", use: "reply in #eng", artifacts: [{ label: "reply", text: "hi" }], brief: { tldr: "A reply to Dana", risks: "it is public" } })] });
    view();
    const acts = [...host.querySelectorAll(".plActs button")];
    expect(acts[acts.length - 1].textContent).toBe("Approve");
    expect(acts[acts.length - 1].classList.contains("primary")).toBe(true);
    expect(host.querySelector(".plBrief")!.textContent).toContain("risks it is public");
  });
});

describe("a session review's proposal", () => {
  it("is an item with no chat (none opened, none loaded); its pane is its discussion, as any proposal's; its head names the review", async () => {
    const rv = ask("review:1", {
      session: "review:1",
      sessionId: "",
      kind: "approve",
      goal: "Project review of “Users migration”",
      question: "Approve the items to submit: applied on a new branch.",
      use: "applied on a new branch",
      artifacts: [{ label: "1. A make target", name: "1. A make target", text: "why" }],
      review: { kind: "project", of: "Users migration", items: [{ n: 1, title: "A make target" }] },
    });
    setPlansForTest("hz", { asks: [rv] });
    const before = Object.keys(store.get().sessions);
    view();
    expect(host.querySelector(".plHead")!.textContent).toBe("site: Project review of “Users migration”, 1 item");
    expect(host.querySelector(".chatPane .msg")).toBeNull();
    expect(host.querySelector(".chatPane")!.getAttribute("aria-label")).toBe("Discussion"); // looked up (discuss.test.tsx)
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(host.querySelector<HTMLTextAreaElement>(".chatPane .composer textarea")!.placeholder).toBe("Ask about this review…"); // the host answered: none yet; the chat's own composer
    expect(Object.keys(store.get().sessions)).toEqual(before);
    expect(host.querySelector(".plQChat")).toBeNull(); // no "open the chat"
    const acts = [...host.querySelectorAll(".plActs button")];
    expect(acts.map((b) => b.textContent)).toEqual(["Reject", "Approve"]);
  });
});

describe("the side bar's rows", () => {
  it("lists each item of a session with no row of its own in Needs you, with its pin, the pinned on top", () => {
    setPinnedForTest([{ section: "asks", key: "hz\nb", host: "hz" }]);
    setPlansForTest("hz", { asks: [keptAsk("a", { sessionId: "x1", blocks: 2, question: "First?" }), keptAsk("b", { sessionId: "x2", question: "Second?" })] });
    act(() => root.render(<SideNav variant="rail" />));
    const rows = [...host.querySelectorAll('[data-sec="needs"] .navQItem')];
    expect(rows.map((r) => r.querySelector(".navT")!.textContent)).toEqual(["site asks: Second?", "site asks: First?"]);
    expect(rows[0].querySelector(".navPin")!.getAttribute("aria-pressed")).toBe("true");
    expect(rows[1].querySelector(".navPin")!.getAttribute("aria-label")).toBe("Pin site asks: First?");
    setPinnedForTest([]);
  });
});

describe("the item pane", () => {
  // Carl 2026-12-30: the zoom hid the list and the chat he came from, "very annoying on desktop".
  it("opens beside the chat, never zoomed, one pane reused for every item", () => {
    setPlansForTest("hz", { plans: [], asks: [keptAsk("a"), keptAsk("b")] });
    const chat = sessionKey("hz", "dun", "d0");
    act(() => store.reopenSession(chat));
    const chatWin = Object.values(store.get().wins).find((w) => w.kind === "session")!.id;
    for (const open of [() => store.openQueue("hz\na"), () => store.openAskFull("hz", "b"), () => store.openQueue("hz\nb")]) {
      act(open);
      const l = store.get().layout;
      expect(l.zoom).toBeNull();
      expect(wm.leafOf(l, chatWin)).toBeTruthy(); // the chat stays in view
      expect(wm.leafOf(l, store.PLANS_WIN)).toBeTruthy();
      expect(Object.values(store.get().wins).filter((w) => w.kind === "plans").length).toBe(1);
    }
  });

  it("after an answer shows the next item, and closes once none is left", () => {
    setPlansForTest("hz", { plans: [], asks: [keptAsk("a")] });
    act(() => store.openAskFull("hz", "a"));
    act(() => store.itemAnswered());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ queue: "", after: true });
    act(() => root.render(<PlansWin view={(store.get().wins[store.PLANS_WIN] as any).view} />));
    expect(host.textContent).toContain("Send it?"); // the next waiting item
    act(() => setPlansForTest("hz", { plans: [], asks: [] })); // answered: nothing left
    expect(wm.leafOf(store.get().layout, store.PLANS_WIN)).toBeFalsy();
    expect(store.get().wins[store.PLANS_WIN]).toBeUndefined();
  });
});

describe("the item pane, answered in the queue", () => {
  it("closes once the answered item is no longer listed and nothing else waits", () => {
    setPlansForTest("hz", { plans: [], asks: [keptAsk("a")] });
    act(() => store.openQueue("hz\na"));
    act(() => root.render(<PlansWin view={(store.get().wins[store.PLANS_WIN] as any).view} />));
    expect(host.textContent).toContain("Which parser?");
    act(() => markAnswered("hz", "a")); // the answer, sent from the queue
    act(() => setPlansForTest("hz", { plans: [], asks: [] })); // the next read lists it no more
    expect(store.get().wins[store.PLANS_WIN]).toBeUndefined();
  });
});

describe("the item in hand", () => {
  it("is marked in the side bar, and the mark follows Next; a plan open marks no item", () => {
    setPlansForTest("hz", {
      plans: [{ session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/site", goal: "Launch", closed: 0, total: 2, asks: 2, steps: [] }],
      asks: [keptAsk("a", { sessionId: "x1", plan: "p1", blocks: 2, question: "First?", goal: "Launch", step: "2" }), keptAsk("b", { sessionId: "x2", plan: "p2", question: "Second?" })],
    });
    act(() => store.openQueue("hz\na"));
    const side = document.createElement("div");
    document.body.appendChild(side);
    const sr = createRoot(side);
    act(() => sr.render(<SideNav variant="rail" />));
    // The row names its plan and step in its tip: one ask, where it sits.
    expect(side.querySelector('[data-sec="needs"] .navQ')!.getAttribute("title")).toBe("site asks: First? · Launch · step 2");
    view("hz\na");
    // Marked: the item's own row, or its session's once the desk holds that session (its row in Needs you carries the item).
    const on = () => [
      ...[...side.querySelectorAll('[data-sec="needs"] .navQ.on')].map((b) => b.querySelector(".navT")!.textContent),
      ...[...side.querySelectorAll<HTMLElement>('[data-sec="needs"] .navSessItem')].filter((li) => li.querySelector(".navSess.on")).map((li) => li.dataset.skey),
    ];
    expect(on()).toEqual(["hz/dun/x1"]);
    click(".plQBar button", "Next");
    expect(on()).toEqual(["hz/dun/x2"]);
    act(() => store.openPlan("hz", "d1"));
    expect(on()).toEqual([]); // Tasks, which marked the plan's row, went (docs/notes/desk-asks.md phase h)
    act(() => sr.unmount());
    side.remove();
  });
});

describe("stale items", () => {
  const parent = { agent: "dun", sessionId: "d0", cwd: "/w/site" };
  it("a stopped owner: its chat opens, which starts it again", () => {
    setPlansForTest("hz", { askSteps: [{ id: "step:p#4", plan: "p", step: "4", title: "Parser", question: "Which parser?", owner: "d7", ownerSession: { agent: "dun", sessionId: "d7", cwd: "/w/site" }, state: "stopped", parent }] });
    view();
    expect(host.querySelector(".plQState")!.textContent).toBe("its owner stopped");
    expect(host.querySelector(".chatPane .chatWait")).toBeNull(); // d7's chat is the desk's
  });

  it("an ended owner: Hand to <main session> sends the parent the question and the briefing", () => {
    setPlansForTest("hz", { askSteps: [{ id: "step:p#4", plan: "p", step: "4", title: "Parser", question: "Which parser?", owner: "d7", state: "ended", parent, brief: { question: "Which parser?", brief } }] });
    view();
    expect(host.querySelector(".plQState")!.textContent).toBe("its owner ended");
    click(".plActs button", "Hand to site");
    const main = store.get().sessions["hz/dun/d0"];
    const sent = main.queued.map((q: any) => q.text).join("\n");
    expect(sent).toMatch(/owner of your step 4 \("Parser"\) ended/);
    expect(sent).toContain("TL;DR: " + brief.tldr);
    expect(host.querySelector(".plSaid")!.textContent).toBe("Sent to site.");
  });

  it("a stale ask: Reopen with <main session> sends it to the session whose plan asked", () => {
    setPlansForTest("hz", { asks: [keptAsk("s", { stale: true, owner: { session: "d7", parent: "d0", parentStep: "4" }, brief })] });
    view();
    expect(host.querySelector(".plQState")!.textContent).toMatch(/stale$/);
    expect(host.querySelector(".plAsk")).toBeNull(); // no answer for it here
    click(".plActs button", "Reopen with site");
    const sent = store.get().sessions["hz/dun/d0"].queued.map((q: any) => q.text).join("\n");
    expect(sent).toMatch(/reopens with you an ask whose plan or step is closed: Which parser\?/);
    expect(sent).toContain("It was step 4 of your plan, owned by session d7.");
  });
});

describe("answering from the queue", () => {
  // The gateway's /plans as the test serves it, and how often /plans was
  // read: only that path, since other lists read on their own clocks (the
  // background's kick after a session's running state changes, KICK_MS
  // and AGAIN_MS later) and land in a step at load.
  let served: { plans?: unknown[]; asks?: unknown[]; askSteps?: unknown[] } = {};
  let reads = 0;
  beforeEach(() => {
    reads = 0;
    globalThis.fetch = (async (url: string) => {
      if (new URL(String(url), "http://x").pathname.endsWith("/plans")) reads++;
      return new Response(JSON.stringify(served), { status: 200 });
    }) as any;
  });
  afterEach(() => {
    globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
  });
  const flush = () => act(async () => {
    for (let i = 0; i < 5; i++) await Promise.resolve();
  });
  const parentPlan = (status: string) => ({ session: "d0", agent: "dun", sessionId: "d0", cwd: "/w/site", goal: "Ship the parser", closed: 0, total: 1, asks: 0, spawnedBy: "", steps: [{ id: "4", title: "Parser", status }] });
  const formParams = { message: "Which parser?", requestedSchema: { type: "object", properties: {} } };
  const liveAsk = ask("live:dun:1", { kind: "clarify", blocks: 2, plan: "d0", question: "Which parser?", options: [], live: { method: "elicitation/create", params: formParams }, owner: { session: "d7", parent: "d0", parentStep: "4" } });
  const other = keptAsk("b", { session: "d9", sessionId: "d9", plan: "p2", question: "Second?" });
  const setOwner = (f: (s: any) => any) => act(() => store.set((st) => ({ sessions: { ...st.sessions, "hz/dun/d7": f(st.sessions["hz/dun/d7"]) } })));
  const openAsk = { method: "elicitation/create", params: formParams, rid: "1", answer: () => {} };

  it("a reply in the owner's chat while its question is open answers it: the queue goes on at once and says the owner is closing it, until the step closes", async () => {
    served = { plans: [parentPlan("blocked")], asks: [liveAsk, other] };
    setPlansForTest("hz", served);
    setOwner((s) => ({ ...s, working: true, ask: openAsk }));
    view();
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Which parser?");
    expect(pos()).toBe("1 of 2");
    // The person writes in the chat; dun takes it as the answer, and the form is withdrawn.
    setOwner((s) => ({ ...s, items: [...s.items, { kind: "user", text: "the generated one, but keep the errors fast" }] }));
    setOwner((s) => ({ ...s, ask: undefined }));
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Second?"); // at once, no read
    expect(pos()).toBe("Answered · site is closing it");
    expect(host.querySelector(".plQSaid")!.textContent).toBe("Answered · site is closing it");
    // The host no longer lists the ask; its step is still open: still closing.
    served = { plans: [parentPlan("blocked")], asks: [other] };
    await flush();
    expect(reads).toBeGreaterThan(0); // the owner's moves read the host again
    expect(host.querySelector(".plQSaid")!.textContent).toContain("closing it");
    // The owner closes its root; the parent's step is done: gone.
    act(() => setPlansForTest("hz", { plans: [parentPlan("done")], asks: [other] }));
    expect(host.querySelector(".plQSaid")).toBeNull();
    expect(pos()).toBe("");
  });

  it("leaves the side bar's rows at once too", () => {
    setPlansForTest("hz", { plans: [parentPlan("blocked")], asks: [liveAsk, other] });
    act(() => root.render(<SideNav variant="rail" />));
    // The owner's ask is its session's row in Needs you; the other's session has no row: its item is one.
    const items = () => [...host.querySelectorAll('[data-sec="needs"] .navQItem')].map((r) => r.querySelector(".navT")!.textContent);
    const sessions = () => [...host.querySelectorAll<HTMLElement>('[data-sec="needs"] .navSessItem')].map((r) => r.dataset.skey);
    expect(items()).toEqual(["site asks: Second?"]);
    expect(sessions()).toEqual(["hz/dun/d7"]);
    act(() => markAnswered("hz", liveAsk.id));
    expect(items()).toEqual(["site asks: Second?"]);
    expect(sessions()).toEqual([]);
  });

  it("shows the answered item itself when nothing else waits", () => {
    served = { plans: [parentPlan("blocked")], asks: [liveAsk] };
    setPlansForTest("hz", served);
    setOwner((s) => ({ ...s, working: true, ask: openAsk }));
    view();
    setOwner((s) => ({ ...s, items: [...s.items, { kind: "user", text: "generated" }] }));
    setOwner((s) => ({ ...s, ask: undefined }));
    expect(host.querySelector(".plQBar")).toBeNull();
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Which parser?");
    expect(host.querySelector(".plQState")!.textContent).toBe("Answered · site is closing it");
    expect(host.querySelector(".plAsk, .formCard")).toBeNull(); // nothing to answer
    act(() => setPlansForTest("hz", { plans: [parentPlan("done")], asks: [] }));
    expect(host.querySelector(".plQState")).toBeNull(); // all done
    // All dun! leads back to the chat just answered.
    expect(host.querySelector(".allDunHead")!.textContent).toBe("All dun!");
    expect(host.querySelector(".allDunBack button")!.textContent).toBe("Back to site");
  });

  it("a question closed with no word from the person (an interrupt) is not taken as answered", () => {
    served = { plans: [parentPlan("blocked")], asks: [liveAsk, other] };
    setPlansForTest("hz", served);
    setOwner((s) => ({ ...s, working: true, ask: openAsk }));
    view();
    setOwner((s) => ({ ...s, working: false, ask: undefined }));
    expect(host.querySelector(".plHead")!.textContent).toBe("site asks: Which parser?"); // until the host says
    expect(host.querySelector(".plQSaid")).toBeNull();
  });

  it("reads the host again when the owner's turn moves or the person sends", async () => {
    // Only the reads these changes cause: nothing on a timer reads it.
    served = { asks: [keptAsk("a")] };
    setPlansForTest("hz", served);
    view();
    await flush();
    const n = reads;
    setOwner((s) => ({ ...s, working: true }));
    await vi.waitFor(() => expect(reads).toBe(n + 1));
    setOwner((s) => ({ ...s, tools: { c1: { id: "c1", title: "bash", status: "completed", content: [], locations: [] } } }));
    await vi.waitFor(() => expect(reads).toBe(n + 2));
    setOwner((s) => ({ ...s, items: [...s.items, { kind: "user", text: "and the tests?" }] }));
    await vi.waitFor(() => expect(reads).toBe(n + 3));
    setOwner((s) => ({ ...s, items: [...s.items, { kind: "agent", text: "on it" }] })); // streamed text: no read
    await flush();
    expect(reads).toBe(n + 3);
  });
});

describe("the phone's bar over Waiting on you", () => {
  it("says how many wait, and nothing once none do (it said One at a time over All dun!)", async () => {
    const { queueSub } = await import("../phone/Phone");
    expect(queueSub(0)).toBe("Nothing waiting");
    expect(queueSub(1)).toBe("1 waiting");
    expect(queueSub(3)).toBe("3 waiting, one at a time");
  });
});
