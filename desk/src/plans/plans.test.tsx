// @vitest-environment happy-dom
// Plans and asks in the desk (plans.ts, PlansWin.tsx, the side bar's Asks
// and Plans; docs/dun-acp.md "Plans and asks in the desk"): the steps'
// marks and states, the rows' "4/9 · 2 asks", each kind of ask answered in
// place with the body the gateway takes, Approve on the right, and the
// line above an originator's composer only.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { winTitle } from "../hosts";
import { SideNav } from "../nav/SideNav";
import { resetFolds } from "../nav/fold";
import { setFavoritesForTest } from "../nav/favorites";
import { SessionTile } from "../tiles/SessionTile";
import { PlansWin } from "./PlansWin";
import { lineDiff, setDiff } from "../artifact/diff";
import { answerBody, asksFrom, filePath, markOf, progressText, resetPlansForTest, runText, setPlansForTest, sortPlans, spendText, stateOf, toAsk, toPlan, type PlanStep } from "./plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
let answer: { status: number; body: string } = { status: 200, body: '{"sent":"step 5: you chose B"}' };
let listed: { plans: unknown[]; asks: unknown[] } | null = null; // GET /plans: null answers 404
let gets = 0;
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (init?.method === "POST") {
    posts.push({ url, body: JSON.parse(String(init.body)) });
    if (String(url).endsWith("/plans/fork")) return new Response(JSON.stringify({ agent: "dun", sessionId: "f1", name: "fork", cwd: "/w/site" }), { status: 200 });
    return new Response(answer.body, { status: answer.status });
  }
  if (String(url).endsWith("/plans")) {
    gets++;
    return listed ? new Response(JSON.stringify(listed), { status: 200 }) : new Response("", { status: 404 });
  }
  if (String(url).includes("/plans/image")) return new Response(new Blob(["x"], { type: "image/png" }), { status: 200 });
  return new Response("", { status: 404 });
}) as any;
if (!URL.createObjectURL) (URL as any).createObjectURL = () => "blob:x";
if (!URL.revokeObjectURL) (URL as any).revokeObjectURL = () => {};

const step = (id: string, status: PlanStep["status"], more: Partial<PlanStep> = {}): PlanStep => ({ id, title: "s" + id, status, needs: [], files: [], ...more });

const planRow = {
  session: "d1",
  agent: "dun",
  sessionId: "d1",
  name: "launch",
  cwd: "/w/site",
  goal: "Launch the beta site",
  closed: 4,
  total: 9,
  asks: 2,
  spawnedBy: "d0",
  origin: { agent: "dun", sessionId: "d0", name: "coordinator", cwd: "/w/dun" },
  steps: [
    { id: "4", title: "Beta channel on hz", status: "done" },
    { id: "5", title: "Landing hero image", status: "blocked", blockedBy: "you", ask: "choose" },
    { id: "6", title: "DNS for beta", status: "blocked", blockedBy: "hz admin" },
    { id: "7", title: "TLS and smoke test", status: "todo", needs: ["6"] },
  ],
};
const askRow = (kind: string, more: object = {}) => ({
  id: "pa_" + kind,
  session: "d1",
  agent: "dun",
  sessionId: "d1",
  cwd: "/w/site",
  step: "5",
  stepTitle: "Landing hero image",
  goal: "Launch the beta site",
  kind,
  question: "Q " + kind,
  at: "2026-12-16T14:02:00Z",
  spawnedBy: "d0",
  origin: { agent: "dun", sessionId: "d0", cwd: "/w/dun" },
  ...more,
});

describe("the steps", () => {
  it("marks each by where it stands: blocked on you (or with an ask), on others, done, doing, todo", () => {
    expect(markOf(step("1", "done"))).toBe("done");
    expect(markOf(step("1", "doing"))).toBe("doing");
    expect(markOf(step("1", "blocked", { blockedBy: "you" }))).toBe("you");
    expect(markOf(step("1", "blocked", { blockedBy: "hz admin" }))).toBe("other");
    expect(markOf(step("1", "blocked", { blockedBy: "step 2" }))).toBe("other");
    expect(markOf(step("1", "blocked"))).toBe("you"); // none named: the person's (docs/plan-format.md)
    expect(markOf(step("1", "blocked", { owner: "child 2" }))).toBe("other");
    expect(markOf(step("1", "todo"))).toBe("todo");
  });

  it("says a short state: the ask's kind, who, the open needs, ready", () => {
    const steps = [step("6", "blocked", { blockedBy: "hz admin" }), step("7", "todo", { needs: ["6"] }), step("8", "done"), step("9", "todo", { needs: ["7", "8", "10"] }), step("10", "todo")];
    expect(stateOf(step("5", "blocked", { blockedBy: "you", ask: "choose" }), steps)).toBe("waiting on you: choose");
    expect(stateOf(steps[0], steps)).toBe("waiting on hz admin");
    expect(stateOf(steps[1], steps)).toBe("needs 6");
    expect(stateOf(steps[3], steps)).toBe("needs 7, 10");
    expect(stateOf(steps[4], steps)).toBe("ready");
    expect(stateOf(step("3", "doing", { owner: "child 2" }), steps)).toBe("child 2");
  });

  it("reads the run's fields, and words them", () => {
    const p = toPlan("hz", { ...planRow, queued: true, paused: "", spend: 0.42, budget: 2, spendUnknown: false })!;
    expect([p.queued, p.paused, p.spend, p.budget, p.spendUnknown]).toEqual([true, undefined, 0.42, 2, undefined]);
    expect(runText(p)).toBe("queued");
    expect(spendText(p)).toBe("$0.42 of $2");
    expect(runText({ paused: "stopped", queued: true })).toBe("stopped");
    expect(runText({ spendUnknown: true })).toBe("spend unknown");
    expect(runText({ spendUnknown: true, spend: 1 })).toBe("");
    expect(spendText({})).toBe("");
  });

  it("reads rows defensively, and sorts plans with asks first", () => {
    expect(toPlan("hz", { goal: "x" })).toBeUndefined();
    expect(toAsk("hz", { id: "a" })).toBeUndefined();
    const p = toPlan("hz", planRow)!;
    expect(progressText(p)).toBe("4/9");
    expect(p.steps[1].ask).toBe("choose");
    const q = toPlan("hz", { ...planRow, session: "d2", asks: 0, goal: "Other" })!;
    expect(sortPlans([q, p]).map((x) => x.session)).toEqual(["d1", "d2"]);
    const a = toAsk("hz", askRow("answer", { options: [{ label: "A" }, { nope: 1 }, { label: "B", detail: "b" }] }))!;
    expect(a.options).toEqual([{ label: "A" }, { label: "B", detail: "b" }]);
    expect(asksFrom([a], "hz/dun/d0")).toHaveLength(1);
    expect(asksFrom([a], "hz/dun/d1")).toHaveLength(0);
  });

  it("builds the answer's body by kind, or says what is missing", () => {
    expect(answerBody({ id: "a", kind: "answer" }, {})).toMatch(/Pick an option/);
    expect(answerBody({ id: "a", kind: "answer" }, { choice: "B", note: " also x " })).toEqual({ id: "a", choice: "B", note: "also x" });
    expect(answerBody({ id: "a", kind: "approve" }, { approve: true })).toEqual({ id: "a", approve: true });
    expect(answerBody({ id: "a", kind: "approve" }, { approve: false })).toMatch(/what to change/);
    expect(answerBody({ id: "a", kind: "choose" }, { pick: 1 })).toEqual({ id: "a", pick: 1 });
    expect(answerBody({ id: "a", kind: "text" }, { note: "" })).toMatch(/Write/);
  });
});

let host: HTMLDivElement;
let root: Root;
const desk = () => {
  const a = applyNotes(newSession("d0", "dun", "/w/dun", "hz"), [], 0);
  const b = applyNotes(newSession("d9", "dun", "/w/other", "hz"), [], 0);
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [a.key]: a, [b.key]: b }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
};
beforeEach(() => {
  posts = [];
  listed = null;
  gets = 0;
  answer = { status: 200, body: '{"sent":"step 5: you chose B"}' };
  resetFolds();
  setFavoritesForTest([]);
  resetPlansForTest();
  desk();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

describe("the side bar", () => {
  it("shows Waiting on you with the count, and a row per plan: folder, short goal, 4/9 · 2 asks", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("choose", { picks: ["/w/site/a.png"] }), askRow("text", { id: "pa_t" })] });
    act(() => root.render(<SideNav variant="rail" />));
    const asks = host.querySelector('[data-sec="asks"]')!;
    expect(asks.querySelector(".navT")!.textContent).toBe("Waiting on you");
    expect(asks.querySelector(".navAsksN")!.textContent).toBe("2");
    const row = host.querySelector('[data-sec="plans"] .navPlan')!;
    expect(row.querySelector(".navT")!.textContent).toBe("site Launch the beta");
    expect(row.querySelector(".navM")!.textContent).toBe("4/9 · 2 asks");
    expect(row.querySelector(".navAsks")).toBeTruthy(); // the wait colour
    act(() => (row as HTMLButtonElement).click());
    const w = store.get().wins[store.PLANS_WIN];
    expect(w).toEqual({ id: "plans", kind: "plans", view: { host: "hz", session: "d1" } });
    expect(winTitle(w, "hz")).toBe("site Launch the beta");
  });

  it("says a plan's run in plain words: queued, paused, spend unknown", () => {
    setPlansForTest("hz", { plans: [{ ...planRow, asks: 0, queued: true, spendUnknown: true }], asks: [] });
    act(() => root.render(<SideNav variant="rail" />));
    const row = host.querySelector('[data-sec="plans"] .navPlan')!;
    expect(row.querySelector(".navM")!.textContent).toBe("4/9 · queued · spend unknown");
    expect(row.querySelector(".navAsks")).toBeNull();
  });

  it("says what a plan waits on in another plan", () => {
    setPlansForTest("hz", { plans: [{ ...planRow, asks: 0, waitingOn: "Write the parser for the config" }], asks: [] });
    act(() => root.render(<SideNav variant="rail" />));
    const row = host.querySelector('[data-sec="plans"] .navPlan')!;
    expect(row.querySelector(".navM")!.textContent).toBe("4/9 · waiting on Write the parser");
    expect(row.getAttribute("title")).toContain("waiting on Write the parser for the config");
  });

  it("shows neither section with no plans", () => {
    act(() => root.render(<SideNav variant="rail" />));
    expect(host.querySelector('[data-sec="asks"]')).toBeNull();
    expect(host.querySelector('[data-sec="plans"]')).toBeNull();
  });
});

describe("the plan view", () => {
  it("lists the steps with their marks and states, the owner and the originator", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
    expect(host.querySelector(".plHead")!.textContent).toBe("Launch the beta site");
    expect(host.querySelector(".plMeta")!.textContent).toBe("site · 4 of 9 steps · owner site · launch · from dun · coordinator");
    const rows = [...host.querySelectorAll(".plStep")].map((li) => [li.querySelector(".plMark")!.textContent, li.querySelector(".plState")!.textContent]);
    expect(rows).toEqual([
      ["✓", "done"],
      ["!", "waiting on you: choose"],
      ["…", "waiting on hz admin"],
      ["○", "needs 6"],
    ]);
  });

  it("says the run after the originator, the spend in its tooltip", () => {
    setPlansForTest("hz", { plans: [{ ...planRow, paused: "budget", spend: 2.5, budget: 2 }], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
    expect(host.querySelector(".plMeta")!.textContent).toMatch(/· from dun · coordinator · paused$/);
    expect(host.querySelector(".plMeta span[title]")!.getAttribute("title")).toBe("$2.50 of $2");
  });

  it("shows a need on another plan's step as a link to that plan; lost when it is gone", () => {
    const x = (state: string) => ({ plan: "d7", step: "3", title: "Write the parser", stepTitle: "Parse", state });
    const steps = [
      { id: "1", title: "Sum up", status: "todo", xneeds: [x("waiting")] },
      { id: "2", title: "Ship", status: "blocked", blockedBy: '"Write the parser" step 3', xneeds: [x("lost")] },
      { id: "3", title: "Tidy", status: "todo", xneeds: [x("met")] },
    ];
    setPlansForTest("hz", { plans: [{ ...planRow, steps }, { ...planRow, session: "d7", goal: "Write the parser", steps: [] }], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
    const states = [...host.querySelectorAll(".plStep .plState")].map((e) => e.textContent);
    expect(states).toEqual(['waiting on "Write the parser" step 3', 'lost "Write the parser" step 3', "ready"]);
    const link = host.querySelector(".plStep .plState .plLink") as HTMLButtonElement;
    expect(link.getAttribute("title")).toBe('"Write the parser" step 3: Parse');
    act(() => link.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: "hz", session: "d7" } });
    const s = toPlan("hz", { ...planRow, steps: [{ id: "1", xneeds: [{ plan: "d7" }, { step: "2" }, x("waiting")] }] })!.steps[0];
    expect(s.xneeds).toHaveLength(1);
    expect(stateOf(s, [s])).toBe('waiting on "Write the parser" step 3');
  });

  it("says you when the person spawned it", () => {
    setPlansForTest("hz", { plans: [{ ...planRow, spawnedBy: "you", origin: undefined }], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
    expect(host.querySelector(".plMeta")!.textContent).toMatch(/· from you$/);
  });
});

describe("the Asks inbox", () => {
  const card = () => host.querySelector<HTMLElement>(".plAsk")!;
  const btn = (t: string) => [...card().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t)!;
  const typeIn = (el: HTMLTextAreaElement, v: string) =>
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, v);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
  const show = (a: object) => {
    setPlansForTest("hz", { plans: [planRow], asks: [a] });
    act(() => root.render(<PlansWin view="asks" />));
  };

  it("answer: an option, marked recommended, sent as the choice", async () => {
    show(askRow("answer", { options: [{ label: "Yes", detail: "runs without asking" }, { label: "No" }], recommend: "Yes" }));
    expect(card().querySelector(".plAskHead")!.textContent).toBe("Launch the beta site · step 5 · answer");
    expect(card().querySelector(".plOpt")!.textContent).toBe("Yes (Recommended)runs without asking");
    act(() => card().querySelector<HTMLButtonElement>(".plOpt")!.click());
    await act(async () => btn("Send").click());
    await flush();
    expect(posts).toEqual([{ url: "/h/hz/plans/answer", body: { id: "pa_answer", choice: "Yes" } }]);
    expect(host.querySelector(".plSaid")!.textContent).toBe("Sent: step 5: you chose B");
  });

  it("approve: the document rendered, Ask for changes on the left of Approve, and it needs a note", async () => {
    show(askRow("approve", { doc: "/w/site/mail.txt", docText: "Hi, the beta desk is ready.", docFormat: "text" }));
    expect(card().querySelector(".docText")!.textContent).toBe("Hi, the beta desk is ready.");
    const acts = [...card().querySelectorAll(".plActs button")].map((b) => b.textContent);
    expect(acts).toEqual(["Ask for changes", "Approve"]);
    expect(card().querySelector(".plActs button.primary")!.textContent).toBe("Approve");
    await act(async () => btn("Ask for changes").click());
    expect(posts).toEqual([]);
    expect(card().querySelector(".plErr")!.textContent).toBe("Say what to change");
    typeIn(card().querySelector("textarea")!, "shorter, please");
    await act(async () => btn("Ask for changes").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_approve", approve: false, note: "shorter, please" });
  });

  it("approve: a markdown document is rendered as markdown", () => {
    show(askRow("approve", { docText: "# Title\n\n**bold**", docFormat: "markdown" }));
    expect(card().querySelector(".docBody .md h1")!.textContent).toBe("Title");
  });

  it("choose: the images side by side, the pick pressed, sent by index", async () => {
    show(askRow("choose", { picks: ["/w/site/a.png", "/w/site/b.png"] }));
    const picks = [...card().querySelectorAll<HTMLButtonElement>(".docImg")];
    expect(picks.map((p) => p.querySelector(".docImgName")!.textContent)).toEqual(["a.png", "b.png"]);
    act(() => picks[1].click());
    expect(picks[1].getAttribute("aria-pressed")).toBe("true");
    expect(picks[0].getAttribute("aria-pressed")).toBe("false");
    await act(async () => btn("Choose").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_choose", pick: 1 });
  });

  it("text: the words, required; a gone ask says so and leaves the list", async () => {
    show(askRow("text"));
    typeIn(card().querySelector("textarea")!, "ship it friday");
    answer = { status: 404, body: "no such ask" };
    await act(async () => btn("Send").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_text", note: "ship it friday" });
    expect(host.querySelector(".plAsk")).toBeNull(); // dropped at once
  });
});

describe("above the composer", () => {
  it("shows the originator its plans' asks, and no other session", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("text"), askRow("answer", { id: "pa_2" })] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".plOrigin")!.textContent).toBe("2 asks from your plans");
    act(() => host.querySelector<HTMLButtonElement>(".plOriginBtn")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ kind: "plans", view: "asks" });
    act(() => root.render(<SessionTile skey="hz/dun/d9" />));
    expect(host.querySelector(".plOrigin")).toBeNull();
  });
});

describe("what changed", () => {
  it("diffs lines: the kept, the added and the removed, in order", () => {
    expect(lineDiff("a\nb\nc", "a\nB\nc\nd")).toEqual([
      { op: "same", text: "a" },
      { op: "add", text: "B" },
      { op: "del", text: "b" },
      { op: "same", text: "c" },
      { op: "add", text: "d" },
    ]);
    expect(lineDiff("x", "x")).toEqual([{ op: "same", text: "x" }]);
  });

  it("compares an image set by name", () => {
    expect(setDiff(["/w/a.png", "/w/c.png"], ["a.png", "b.png"])).toEqual({ added: ["c.png"], removed: ["b.png"] });
  });

  it("resolves a step's files against the plan's folder, and skips globs", () => {
    expect(filePath("/w/site", "web/index.html")).toBe("/w/site/web/index.html");
    expect(filePath("/w/site", "./a.md")).toBe("/w/site/a.md");
    expect(filePath("/w/site", "/etc/x")).toBe("/etc/x");
    expect(filePath("/w/site", "web/*.css")).toBeUndefined();
  });
});

describe("an ask full screen", () => {
  const mail = (more: object = {}) =>
    askRow("approve", { step: "8", doc: "/w/site/mail.txt", docText: "Hi,\nthe beta is open.", docFormat: "text", why: "Short is better: **two lines**.", ...more });
  const plan8 = {
    ...planRow,
    steps: [
      { id: "7", title: "TLS and smoke test", status: "done" },
      { id: "8", title: "Announcement email", status: "blocked", blockedBy: "you", ask: "approve", needs: ["7"], doneWhen: "the mail is sent", body: "To the beta list.", files: ["mail.txt", "drafts/*.txt"], result: "/home/x/.dun/r8.md" },
      { id: "9", title: "Open sign-ups", status: "todo", needs: ["8"] },
    ],
  };
  const open = (a: object, more: { fork?: boolean } = {}) => {
    listed = { plans: [plan8], asks: [a] };
    setPlansForTest("hz", listed);
    if (more.fork) {
      const f = applyNotes(newSession("f1", "dun", "/w/site", "hz"), [], 0);
      store.set((st) => ({ sessions: { ...st.sessions, [f.key]: f } }));
    }
    act(() => store.openAskFull("hz", (a as any).id));
    const w = store.get().wins[store.PLANS_WIN];
    expect(store.get().layout.zoom).toBe(store.PLANS_WIN); // full screen
    act(() => root.render(<PlansWin view={(w as any).view} />));
  };

  it("opens the fork when the ask has none, and says so while it starts", async () => {
    open(mail());
    expect(host.querySelector(".chatWait")!.textContent).toBe("Opening the discussion…");
    await flush();
    expect(posts.find((p) => p.url === "/h/hz/plans/fork")?.body).toEqual({ id: "pa_approve" });
  });

  it("makes no fork of an ask that has no discussion, and says why where the chat would be", async () => {
    open(mail({ noFork: "No discussion here: its owner is another agent." }));
    await flush();
    expect(posts.some((p) => p.url.endsWith("/plans/fork"))).toBe(false);
    expect(host.querySelector(".chatWait")!.textContent).toBe("No discussion here: its owner is another agent.");
  });

  it("puts the document beside the fork's conversation, the step's context under it, the answer at the bottom", async () => {
    open(mail({ fork: { agent: "dun", sessionId: "f1", cwd: "/w/site" } }), { fork: true });
    await flush();
    expect(posts.some((p) => p.url.endsWith("/plans/fork"))).toBe(false); // it has one: reopened, not made
    expect(host.querySelector(".artDoc .docText")!.textContent).toBe("Hi,\nthe beta is open.");
    expect(host.querySelector(".artChat .composer")).toBeTruthy(); // the desk's own session rendering
    const ctx = host.querySelector(".plCtx")!;
    expect(ctx.querySelector(".plCtxStep")!.textContent).toBe("Step 8: Announcement email");
    expect(ctx.textContent).toContain("Done when: the mail is sent");
    expect(ctx.querySelector(".plCtxWhy strong")!.textContent).toBe("two lines");
    expect([...ctx.querySelectorAll(".plCtxList li")].map((li) => li.textContent)).toEqual(["✓ 7 TLS and smoke test done", "○ 9 Open sign-ups needs 8"]);
    expect([...ctx.querySelectorAll(".plCtxFiles .plLink")].map((b) => b.getAttribute("title"))).toEqual(["/w/site/mail.txt", "/home/x/.dun/r8.md"]);
    expect([...host.querySelectorAll(".artBar .plActs button")].map((b) => b.textContent)).toEqual(["Ask for changes", "Approve"]);
  });

  it("follows the fork's revisions: marked revised, what changed on asking, and closed once answered", async () => {
    open(mail({ fork: { agent: "dun", sessionId: "f1", cwd: "/w/site" } }), { fork: true });
    expect(host.querySelector(".docRev")).toBeNull();
    listed = { plans: [plan8], asks: [mail({ fork: { agent: "dun", sessionId: "f1", cwd: "/w/site" }, rev: 2, original: "Hi,\nthe beta is open.", docText: "Hi,\nthe beta desk is open." })] };
    await act(async () => void (await import("./plans")).refreshPlans("hz", true));
    await flush();
    expect(host.querySelector(".docRev")!.textContent).toBe("revised · revision 2");
    expect(host.querySelector(".docChanges")).toBeNull(); // nothing opens by itself
    act(() => host.querySelector<HTMLButtonElement>(".docLink")!.click());
    expect([...host.querySelectorAll(".docDiff .dl")].map((l) => l.className + ":" + l.textContent!.trim())).toEqual(["dl same:Hi,", "dl add:+ the beta desk is open.", "dl del:- the beta is open."]);
    answer = { status: 200, body: '{"sent":"step 8: you approved revision 2 of mail.txt"}' };
    const approve = [...host.querySelectorAll<HTMLButtonElement>(".artBar button")].find((b) => b.textContent === "Approve")!;
    await act(async () => approve.click());
    await flush();
    expect(posts.at(-1)!.body).toEqual({ id: "pa_approve", approve: true });
    expect(host.querySelector(".artBar .plSaid")!.textContent).toBe("This ask is closed: step 8: you approved revision 2 of mail.txt. The discussion stays open.");
    expect(host.querySelector(".artChat .composer")).toBeTruthy();
  });

  it("marks an image set's new variants, and lists the new and the removed", () => {
    open(askRow("choose", { picks: ["/w/site/a.png", "/w/site/c.png"], rev: 1, originalPicks: ["a.png", "b.png"], fork: { agent: "dun", sessionId: "f1", cwd: "/w/site" } }), { fork: true });
    expect([...host.querySelectorAll(".docImgName")].map((e) => e.textContent)).toEqual(["a.png", "c.png new"]);
    act(() => host.querySelector<HTMLButtonElement>(".docLink")!.click());
    expect(host.querySelector(".docAdd")!.textContent).toBe("new: c.png");
    expect(host.querySelector(".docDel")!.textContent).toBe("removed: b.png");
  });

  it("opens from the line above the originator's composer when one ask waits", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("text")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    act(() => host.querySelector<HTMLButtonElement>(".plOriginBtn")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: "hz", ask: "pa_text" } });
  });
});
