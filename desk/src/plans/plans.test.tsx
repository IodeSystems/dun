// @vitest-environment happy-dom
// Plans and asks in the desk (plans.ts, PlansWin.tsx, AskCard.tsx, the side
// bar's Needs you; docs/dun-acp.md "Plans and asks in the desk"): the
// steps' marks and states, each kind of ask answered on its card with the
// body the gateway takes, Approve on the right, and the line above an
// originator's composer only. The Plans window's list and the side bar's
// Tasks went (docs/notes/desk-asks.md phase h): the cards are drawn here as
// the queue, a plan and a chat draw them, one AskCard each.

import { fullAsks } from "./testfull";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { winTitle } from "../hosts";
import { SideNav } from "../nav/SideNav";
import { resetFolds } from "../nav/fold";
import { setFavoritesForTest } from "../nav/favorites";
import { SessionTile } from "../tiles/SessionTile";
import { resetChatAsksForTest, WaitingLink } from "./ChatAsks";
import { PlansWin } from "./PlansWin";
import { queueOf } from "./waitqueue";
import { badgeCount } from "../notify";
import { stepsOnYou } from "../nav/waitsteps";
import { AskCard } from "./AskCard";
import { ArtifactWin } from "../artifact/ArtifactWin";
import { lineDiff, setDiff } from "../artifact/diff";
import { changedLines, resetSeenForTest } from "./ProposalDoc";
import { answerBody, asksFrom, docHash, kindOf, filePath, markOf, plansNow, progressText, refreshPlans, resetPlansForTest, runText, setPlansForTest, sortPlans, spendText, stateOf, toAsk, toPlan, usePlans, type PlanStep } from "./plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
let answer: { status: number; body: string } = { status: 200, body: '{"sent":"step 5: you chose B"}' };
let listed: { plans: unknown[]; asks: unknown[]; closed?: unknown[] } | null = null; // GET /plans: null answers 404
let gets = 0;
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
  if (init?.method === "POST") {
    posts.push({ url, body: JSON.parse(String(init.body)) });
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
    expect(stateOf(step("3", "doing", { owner: "child 2" }), steps)).toBe("sub-agent 2");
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

  it("reads its tracked steps, and drops the ones it cannot read", () => {
    const p = toPlan("hz", {
      ...planRow,
      tracked: [
        { step: "1", title: "Login", status: "blocked", move: "you", worker: "d1", workerSession: { agent: "dun", sessionId: "d1", cwd: "/w" } },
        { step: "4", title: "Hero copy", status: "doing", move: "agent", worker: "d9.2", parent: "d1#1" },
        { step: "5", title: "Odd", status: "nope", move: "nobody" },
        { title: "no step" },
        "junk",
      ],
    })!;
    expect(p.tracked).toEqual([
      { step: "1", title: "Login", status: "blocked", move: "you", worker: "d1", workerSession: { agent: "dun", sessionId: "d1", cwd: "/w" } },
      { step: "4", title: "Hero copy", status: "doing", move: "agent", worker: "d9.2", parent: "d1#1" },
      { step: "5", title: "Odd", status: "todo" },
    ]);
    expect(toPlan("hz", planRow)!.tracked).toEqual([]);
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
    // The old words read as the four kinds: answer a choose, text a clarify.
    expect(a.kind).toBe("choose");
    expect(toAsk("hz", askRow("text"))!.kind).toBe("clarify");
    expect(kindOf("nope")).toBeUndefined();
    // A live ask (an agent's request held open) has no step.
    const l = toAsk("hz", { ...askRow("approve"), step: undefined, id: "live:dun:g1", live: { method: "session/request_permission", params: { toolCall: { title: "Run ls" } } } })!;
    expect(l.live?.method).toBe("session/request_permission");
    expect(toAsk("hz", { ...askRow("approve"), step: undefined })).toBeUndefined();
    expect(asksFrom([a], "hz/dun/d0")).toHaveLength(1);
    expect(asksFrom([a], "hz/dun/d1")).toHaveLength(0);
  });

  it("hashes a document's text as dund does (plansvc.DocHash: sha256 of its UTF-8 bytes)", async () => {
    expect(await docHash("v1 é")).toBe("sha256:45788c15042fca1385134d09ec70790aff1cddec71b72994859c12e374041ec6");
  });

  it("builds the answer's body by kind, or says what is missing", () => {
    expect(answerBody({ id: "a", kind: "choose" }, {})).toMatch(/Pick an option/);
    expect(answerBody({ id: "a", kind: "choose" }, { choice: "B", note: " also x " })).toEqual({ id: "a", choice: "B", note: "also x" });
    expect(answerBody({ id: "a", kind: "approve" }, { approve: true })).toEqual({ id: "a", approve: true });
    // A document's approval carries the text shown: its hash goes, the text never (sendAnswer).
    expect(answerBody({ id: "a", kind: "approve", docText: "v1 é" }, { approve: true })).toEqual({ id: "a", approve: true, shown: "v1 é" });
    // Reject, on every kind, its reason optional: with one the body
    // carries it; with none there is no note at all — no kind demands one.
    const rejectKinds = [
      { id: "a", kind: "choose" as const, options: [{ label: "A" }] },
      { id: "a", kind: "choose" as const, picks: ["/a.png", "/b.png"] },
      { id: "a", kind: "approve" as const },
      { id: "a", kind: "clarify" as const, options: [{ label: "A" }], decides: "requester" },
      { id: "a", kind: "clarify" as const },
    ];
    for (const k of rejectKinds) {
      expect(answerBody(k, { reject: true, note: " too dark " })).toEqual({ id: "a", reject: true, note: "too dark" });
      expect(answerBody(k, { reject: true })).toEqual({ id: "a", reject: true });
    }
    const cl = { id: "a", kind: "clarify" as const, options: [{ label: "A" }, { label: "B" }], decides: "requester" };
    expect(answerBody(cl, { choice: "A" })).toEqual({ id: "a", choice: "A" });
    expect(answerBody(cl, { ask: "Dana" })).toEqual({ id: "a", ask: "Dana" });
    expect(answerBody(cl, { ask: " " })).toMatch(/who to ask/);
    expect(answerBody(cl, {})).toMatch(/reading/);
    expect(answerBody({ id: "a", kind: "choose", picks: ["/a.png", "/b.png"] }, { pick: 1 })).toEqual({ id: "a", pick: 1 });
    expect(answerBody({ id: "a", kind: "choose", picks: ["/a.png", "/b.png"] }, {})).toMatch(/Pick one/);
    // A clarify with no readings is a plain question: the words.
    expect(answerBody({ id: "a", kind: "clarify" }, { note: "" })).toMatch(/Write/);
    expect(answerBody({ id: "a", kind: "clarify" }, { note: "Tuesday" })).toEqual({ id: "a", note: "Tuesday" });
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
  resetSeenForTest();
  resetChatAsksForTest();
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
/** Every open ask's card, as the queue, a plan and a chat each draw one (AskCard.tsx); a proposal's only with only. */
function Cards({ only }: { only?: "proposals" }) {
  const { asks, elsewhere } = usePlans(store.useStore((s) => s));
  return (
    <>
      {[...asks, ...elsewhere].filter((a) => !only || a.kind === "approve").map((a) => (
        <AskCard key={a.host + "\n" + a.id} a={a} />
      ))}
    </>
  );
}

describe("the side bar", () => {
  it("shows Needs you with the count, a row per ask; no Tasks section (phase h): a plan opens from the switcher and its session's tree", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("choose", { picks: ["/w/site/a.png"] }), askRow("text", { id: "pa_t" })] });
    act(() => root.render(<SideNav variant="rail" />));
    const asks = host.querySelector('[data-sec="needs"]')!;
    expect(asks.querySelector(".navSecBtn")!.textContent).toBe("Needs you");
    expect(asks.querySelector(".navSecCount")!.textContent).toBe("2");
    expect([...asks.querySelectorAll(".navQ .navT")].map((t) => t.textContent)).toEqual(["site asks: Q choose", "site asks: Q text"]);
    expect(host.querySelector('[data-sec="plans"], [data-sec="yours"], .navPlan')).toBeNull();
    act(() => store.openPlan("hz", "d1"));
    const w = store.get().wins[store.PLANS_WIN];
    expect(w).toEqual({ id: "plans", kind: "plans", view: { host: "hz", session: "d1" } });
    expect(winTitle(w, "hz")).toBe("site Launch the beta");
  });

  it("shows Needs you with no plans: its heading (no 0, no sentence), nothing under it (no Recent line at 0)", () => {
    act(() => root.render(<SideNav variant="rail" />));
    const w = host.querySelector('[data-sec="needs"]')!;
    expect(w.querySelector(".navSecHead")!.textContent).toBe("Needs you");
    expect(w.querySelector(".navSecBody")?.textContent ?? "").toBe(""); // nothing under it: no Recent line at 0
    expect(w.classList.contains("wait")).toBe(false); // nothing waits: the heading's quiet colour
    expect(host.querySelector('[data-sec="proposals"]')).toBeNull();
    expect(host.textContent).not.toMatch(/waits on you|No proposal|No tasks/);
  });

  it("counts asks and proposals as one, a proposal once, a row each, and opens the row's card", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("text"), askRow("approve", { id: "pa_o", use: "reply in #eng", artifacts: [{ label: "reply", text: "hi" }] })] });
    act(() => root.render(<SideNav variant="rail" />));
    expect([...host.querySelectorAll(".navSecBtn")].map((b) => b.textContent)).not.toContain("Proposals");
    expect(host.querySelector('[data-sec="needs"] .navSecCount')!.textContent).toBe("2");
    const rows = [...host.querySelectorAll<HTMLButtonElement>('[data-sec="needs"] .navQ')];
    expect(rows.map((b) => b.querySelector(".navT")!.textContent)).toEqual(["site asks: Q text", "site proposes: Q approve"]);
    act(() => rows[1].click());
    expect(fullAsks(store.get())).toEqual(["hz\npa_o"]); // its card, in full beside the chat that asked: never the queue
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

  it("an ask that waits on a session is not the person's: not in Needs you or Waiting on you, only on its plan's card, Waiting on it", () => {
    const tracked = [{ step: "5", title: "Landing hero image", move: "you", status: "blocked" }];
    const onSession = askRow("clarify", { id: "pa7", to: "20261228-100000", toName: "dun:main" });
    // Its step is blocked by the session that has the ask, by name (the engine re-blocks it; dund lists no ask kind on it).
    const steps = planRow.steps.map((x) => (x.id === "5" ? { id: "5", title: "Landing hero image", status: "blocked", blockedBy: "dun:main" } : x));
    setPlansForTest("hz", { plans: [{ ...planRow, steps, tracked }], asks: [onSession] });
    const snap = plansNow();
    expect(snap.asks).toEqual([]);
    expect(snap.elsewhere.map((a) => a.id)).toEqual(["pa7"]);
    expect(queueOf(snap.asks, snap.askSteps)).toEqual([]); // Waiting on you
    expect(badgeCount(snap.asks, [])).toBe(0); // the badge, the notification
    expect(stepsOnYou(snap.plans, [...snap.asks, ...snap.elsewhere], snap.askSteps)).toEqual([]); // Needs you: its step is asked, of the session
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
    expect([...host.querySelectorAll(".plSub")].map((e) => e.textContent)).not.toContain("Waiting on you");
    expect([...host.querySelectorAll(".plSub")].map((e) => e.textContent)).toContain("Waiting on others");
    expect(host.querySelector(".plAsk .plWaitOn")!.textContent).toBe("Waiting on dun:main");
    expect([...host.querySelectorAll(".plStep .plState")].map((e) => e.textContent)).toContain("waiting on dun:main");
    expect([...host.querySelectorAll(".plStep .plState")].map((e) => e.textContent)).not.toContain("waiting on you");
    // The person's own ask beside it still waits on them.
    setPlansForTest("hz", { plans: [{ ...planRow, steps, tracked }], asks: [onSession, askRow("answer")] });
    expect(plansNow().asks.map((a) => a.id)).toEqual(["pa_answer"]);
    expect(queueOf(plansNow().asks, plansNow().askSteps)).toHaveLength(1);
  });
});

describe("an ask's card", () => {
  const card = () => host.querySelector<HTMLElement>(".plAsk")!;
  const btn = (t: string) => [...card().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t)!;
  const typeIn = (el: HTMLTextAreaElement, v: string) =>
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, v);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
  const show = (a: object) => {
    setPlansForTest("hz", { plans: [planRow], asks: [a] });
    act(() => root.render(<Cards />));
  };

  it("waiting on a session (owner first): says whom and why, and has no answer bar: only that session answers it", () => {
    show(askRow("answer", { options: [{ label: "Yes" }, { label: "No" }], to: "20261228-100000", toName: "dun:main", toWhy: "dun:old is gone (deleted)" }));
    expect(card().querySelector(".plWaitOn")!.textContent).toBe("Waiting on dun:main: dun:old is gone (deleted)");
    expect(card().querySelector(".plBar")).toBeNull();
    expect([...card().querySelectorAll("button")].map((b) => b.textContent)).not.toContain("Send");
  });

  it("choose (an old answer ask): an option, marked recommended, sent as the choice", async () => {
    show(askRow("answer", { options: [{ label: "Yes", detail: "runs without asking" }, { label: "No" }], recommend: "Yes" }));
    expect(card().querySelector(".plAskHead")!.textContent).toBe("Launch the beta site · step 5 · choose");
    expect(card().querySelector(".plOpt")!.textContent).toBe("Yes (Recommended)runs without asking");
    expect(btn("Send").disabled).toBe(true); // nothing to send before a pick
    act(() => card().querySelector<HTMLButtonElement>(".plOpt")!.click());
    expect(btn("Send").disabled).toBe(false);
    await act(async () => btn("Send").click());
    await flush();
    expect(posts).toEqual([{ url: "/h/hz/plans/answer", body: { id: "pa_answer", choice: "Yes" } }]);
    expect(host.querySelector(".plSaid")!.textContent).toBe("Sent: step 5: you chose B");
  });

  it("approve: the document rendered, Reject and Discuss on the left of Approve, its reason optional", async () => {
    show(askRow("approve", { doc: "/w/site/mail.txt", docText: "Hi, the beta desk is ready.", docFormat: "text" }));
    expect(card().querySelector(".docText")!.textContent).toBe("Hi, the beta desk is ready.");
    const acts = [...card().querySelectorAll(".plActs button")].map((b) => b.textContent);
    expect(acts).toEqual(["Reject", "Discuss", "Approve"]);
    expect(card().querySelector(".plActs button.primary")!.textContent).toBe("Approve");
    expect(card().querySelector("textarea")).toBeNull(); // no note field until Reject
    act(() => btn("Reject").click());
    expect([...card().querySelectorAll(".plActs button")].map((b) => b.textContent)).toEqual(["Back", "Reject"]);
    typeIn(card().querySelector("textarea")!, "shorter, please");
    await act(async () => btn("Reject").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_approve", reject: true, note: "shorter, please" });
  });

  it("reject with no reason", async () => {
    show(askRow("choose", { picks: ["/w/site/a.png"] }));
    act(() => btn("Reject").click());
    await act(async () => btn("Reject").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_choose", reject: true });
  });

  it("every kind rejects with an optional reason: the field on Reject, the body with or without it", async () => {
    const kinds: [string, object][] = [
      ["answer", { options: [{ label: "A" }, { label: "B" }] }], // choose, of options
      ["answer", { picks: ["/w/site/a.png"] }], // choose, of images
      ["approve", {}],
      ["clarify", { options: [{ label: "A" }], decides: "requester" }],
      ["clarify", {}], // a plain question: its own words field is not the reason
    ];
    const whyField = () => [...card().querySelectorAll("textarea")].find((t) => /optional/i.test(t.placeholder));
    for (const [i, [kind, more]] of kinds.entries()) {
      const id = "pa_r" + i;
      act(() => root.render(<div />)); // a fresh card: the last one was sent
      show(askRow(kind, { id, ...more }));
      expect([...card().querySelectorAll(".plActs button")].map((b) => b.textContent)).toContain("Reject"); // the affordance, on every kind
      expect(whyField()).toBeUndefined(); // and no reason asked until Reject
      act(() => btn("Reject").click());
      expect(whyField()!.placeholder).toMatch(/optional/i); // asked for, and optional
      typeIn(whyField()!, "not this one");
      await act(async () => btn("Reject").click());
      await flush();
      expect(posts.at(-1)!.body).toEqual({ id, reject: true, note: "not this one" });
      // The same again with no reason typed: the reason stays optional.
      act(() => root.render(<div />));
      show(askRow(kind, { id: id + "b", ...more }));
      act(() => btn("Reject").click());
      await act(async () => btn("Reject").click());
      await flush();
      expect(posts.at(-1)!.body).toEqual({ id: id + "b", reject: true });
    }
  });

  it("an item opened full screen — the overview's rows open it so — rejects with an optional reason too", async () => {
    const a = askRow("clarify", { id: "pa_full" });
    listed = { plans: [planRow], asks: [a] };
    setPlansForTest("hz", listed);
    act(() => store.openAskFull("hz", "pa_full"));
    act(() => root.render(<PlansWin view={(store.get().wins[store.PLANS_WIN] as any).view} />));
    const bar = host.querySelector(".plFullBar")!;
    const reject = () => [...bar.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "Reject")!;
    act(() => reject().click());
    const why = bar.querySelector("textarea")!;
    expect(why.placeholder).toMatch(/optional/i);
    typeIn(why, "not now");
    await act(async () => reject().click());
    await flush();
    expect(posts.at(-1)!.body).toEqual({ id: "pa_full", reject: true, note: "not now" });
  });

  it("answer: your own words only behind Other…", async () => {
    show(askRow("answer", { options: [{ label: "Yes" }, { label: "No" }] }));
    expect(card().querySelector("textarea")).toBeNull();
    const other = [...card().querySelectorAll<HTMLButtonElement>(".plOpt")].find((b) => b.textContent === "Other…")!;
    act(() => other.click());
    typeIn(card().querySelector("textarea")!, "Maybe later");
    await act(async () => btn("Send").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_answer", note: "Maybe later" });
  });

  it("clarify: the readings with what each does, the recommendation, whose call, and the routes", async () => {
    show(
      askRow("clarify", {
        options: [{ label: "A", detail: "renames the flag" }, { label: "B", detail: "adds a second flag" }],
        recommend: "A",
        decides: "Dana",
        decidesWhy: "she asked for it",
      }),
    );
    expect(card().querySelector(".plDecides")!.textContent).toBe("Whose call: Dana · she asked for it");
    const opts = [...card().querySelectorAll<HTMLButtonElement>(".plOpt")];
    expect(opts.map((o) => o.querySelector(".plOptLabel")!.textContent)).toEqual(["A (Recommended)", "B", "Other…", "Ask Dana", "Ask someone else…"]);
    expect(opts[1].querySelector(".plOptDetail")!.textContent).toBe("adds a second flag");
    act(() => opts[4].click());
    const who = card().querySelector<HTMLInputElement>(".plNote input")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(who, "Sam");
      who.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => btn("Send").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_clarify", ask: "Sam" });
  });

  it("clarify: a reading decides it here", async () => {
    show(askRow("clarify", { options: [{ label: "A" }, { label: "B" }], recommend: "A", decides: "requester", decidesWhy: "their words" }));
    const opts = [...card().querySelectorAll<HTMLButtonElement>(".plOpt")];
    expect(opts[3].querySelector(".plOptLabel")!.textContent).toBe("Ask the requester");
    act(() => opts[1].click());
    await act(async () => btn("Send").click());
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_clarify", choice: "B" });
  });

  it("a proposal's card says what Approve does", () => {
    show(askRow("approve", { use: "reply in #eng", artifacts: [{ label: "reply", text: "hi" }] }));
    expect(host.querySelector(".plAsk .obUse")!.textContent).toBe("reply in #eng");
  });

  it("a proposal's text opens in a window of its own beside the queue, the queue left where it was (Carl 2026-12-17)", () => {
    store.openPlans({ queue: "" });
    show(askRow("approve", { use: "the design doc", artifacts: [{ label: "design.md", name: "design.md", text: "# Big\n\nlong" }, { label: "notes.txt", name: "notes.txt", text: "# plain" }] }));
    const opens = [...card().querySelectorAll<HTMLButtonElement>(".obOpen")];
    expect(opens.map((b) => b.textContent)).toEqual(["Open in a window", "Open in a window"]);
    expect(card().querySelector(".obMd h1")!.textContent).toBe("Big"); // the texts, open here, each by its type
    expect([...card().querySelectorAll(".obText")].map((t) => t.textContent)).toEqual(["# plain"]);
    act(() => opens[0].click());
    const st = store.get();
    const w = Object.values(st.wins).find((x) => x.kind === "artifact")!;
    expect(w).toMatchObject({ kind: "artifact", host: "hz", ask: "pa_approve", n: 0, name: "design.md" });
    expect(winTitle(w, "hz")).toBe("design.md");
    expect(wm.leafOf(st.layout, w.id)!.id).not.toBe(wm.leafOf(st.layout, store.PLANS_WIN)!.id); // beside, not over it
    expect(st.layout.zoom).toBeNull();
    // Again: the same window, not a second.
    act(() => opens[0].click());
    expect(Object.values(store.get().wins).filter((x) => x.kind === "artifact")).toHaveLength(1);
    // The window: the ask's head and the text, Markdown by its name; another format as text.
    const el = document.createElement("div");
    const r2 = createRoot(el);
    act(() => r2.render(<ArtifactWin win={w as any} />));
    expect(el.querySelector(".plAskHead")!.textContent).toBe("Launch the beta site · step 5 · proposal");
    expect(el.querySelector(".docBody .md h1")!.textContent).toBe("Big");
    act(() => r2.render(<ArtifactWin win={{ ...(w as any), n: 1, name: "notes.txt" }} />));
    expect(el.querySelector(".docText")!.textContent).toBe("# plain");
    // Answered: it keeps the text it read, and says so.
    act(() => setPlansForTest("hz", { plans: [planRow], asks: [] }));
    expect(el.querySelector(".plAskHead")!.textContent).toBe("Launch the beta site · step 5 · proposal · answered");
    act(() => r2.unmount());
  });

  it("an approve ask's document opens in a window of its own", () => {
    show(askRow("approve", { docText: "# Title", docFormat: "markdown", doc: "/w/site/plan.md" }));
    act(() => card().querySelector<HTMLButtonElement>(".obOpen")!.click());
    expect(Object.values(store.get().wins).find((x) => x.kind === "artifact")).toMatchObject({ n: -1, name: "plan.md" });
  });

  it("on the phone, opening an artifact opens the ask in full: its Artifact and Chat tabs switch between them", () => {
    store.set({ phone: true });
    store.openArtifact("hz", "pa_approve", 0, "design.md");
    expect(Object.values(store.get().wins).some((x) => x.kind === "artifact")).toBe(false);
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ kind: "plans", view: { host: "hz", ask: "pa_approve" } });
  });

  it("the answer's words take the composer's keys: Shift+Enter a new line, Enter sends", async () => {
    show(askRow("clarify"));
    const box = card().querySelector("textarea")!;
    typeIn(box, "ship it");
    act(() => void box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", shiftKey: true, bubbles: true })));
    expect(posts).toEqual([]);
    await act(async () => void box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    await flush();
    expect(posts[0].body).toEqual({ id: "pa_clarify", note: "ship it" });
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

describe("in the originator's chat", () => {
  it("is a line per ask of the plans it spawned, no card and no block above the composer; open opens the queue at it, filtered to this chat", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("text"), askRow("answer", { id: "pa_2" })] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".plOrigin, .plAsk")).toBeNull();
    expect([...host.querySelectorAll(".askLine")].map((l) => l.textContent).sort()).toEqual(["site asked you: Q answerAnswer", "site asked you: Q textAnswer"]);
    const line = [...host.querySelectorAll(".askLine")].find((l) => l.textContent!.includes("Q answer"))!;
    act(() => line.querySelector<HTMLButtonElement>("button")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ kind: "plans", view: { host: "hz", ask: "pa_2" } }); // the ask in full
    act(() => root.render(<SessionTile skey="hz/dun/d9" />));
    expect(host.querySelector(".askLine")).toBeNull();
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
  const open = (a: object, more: { held?: boolean } = {}) => {
    listed = { plans: [plan8], asks: [a] };
    setPlansForTest("hz", listed);
    if (more.held) {
      const f = applyNotes(newSession("d1", "dun", "/w/site", "hz"), [], 0); // the session that asked
      store.set((st) => ({ sessions: { ...st.sessions, [f.key]: f } }));
    }
    act(() => store.openPlans({ host: "hz", ask: (a as any).id })); // the one column (openAskFull's for a chat the desk does not hold; held, the Full Ask View)
    const w = store.get().wins[store.PLANS_WIN];
    expect(wm.leafOf(store.get().layout, store.PLANS_WIN)).toBeTruthy(); // the item pane, beside
    expect(store.get().layout.zoom).toBeNull(); // never zoomed on the desktop (Carl 2026-12-30)
    act(() => root.render(<PlansWin view={(w as any).view} />));
  };
  // The view's own read (GET /plans, started on open) ended: a list the test sets after it is not overwritten by it.
  const opened = () => act(async () => void (await refreshPlans("hz")));

  it("is one column: the head, the document, the context folded, the bar at the bottom; no chat until Discuss (Carl 2026-12-29)", async () => {
    open(mail(), { held: true });
    await flush();
    const top = host.querySelector(".askFull > .askFullTop")!; // over the page's scroll: in view as it scrolls
    expect(top.nextElementSibling!.className).toBe("askFullBody");
    expect(top.querySelector(".plAskHead")!.textContent).toBe("Launch the beta site · step 8 · approve");
    expect(top.querySelector(".plBigQ")!.textContent).toBe("Q approve");
    const body = host.querySelector(".askFull .askFullBody")!;
    expect(body.querySelector(".docText")!.textContent).toBe("Hi,\nthe beta is open.");
    expect(host.querySelector(".chatPane, .composer, .artView, .artTabs")).toBeNull(); // no side bar, no tabs, no chat yet
    expect(host.querySelector(".askFull > .plFullBar")).toBe(host.querySelector(".askFull")!.lastElementChild); // the bar at the bottom
    expect([...host.querySelectorAll(".plFullBar .plActs button")].map((b) => b.textContent)).toEqual(["Reject", "Discuss", "Approve"]); // primary on the right
    const line = host.querySelector<HTMLButtonElement>(".askFullCtx .artCtxLine")!;
    expect(line.textContent).toBe("› Context: why · done when · the step's notes · needs 1 · 1 waiting on it · 3 files"); // the fold names what is in it
    expect(line.getAttribute("aria-expanded")).toBe("false");
    act(() => line.click());
    const ctx = host.querySelector(".askFullCtx .plCtx")!;
    expect(ctx.querySelector(".plCtxStep")!.textContent).toBe("Step 8: Announcement email");
    expect(ctx.textContent).toContain("Done when: the mail is sent");
    expect([...ctx.querySelectorAll(".plCtxList li")].map((li) => li.textContent)).toEqual(["✓ 7 TLS and smoke test done", "○ 9 Open sign-ups needs 8"]);
    expect([...ctx.querySelectorAll(".plCtxFiles .plLink")].map((b) => b.getAttribute("title"))).toEqual(["/w/site/mail.txt", "/home/x/.dun/r8.md"]);
    expect(host.querySelector("dialog[open], [role=dialog]")).toBeNull();
  });

  it("closes once answered, here or anywhere: what was sent, then the host's record; Discuss stays", async () => {
    open(mail(), { held: true });
    await opened();
    answer = { status: 200, body: '{"sent":"step 8: you approved mail.txt"}' };
    const approve = [...host.querySelectorAll<HTMLButtonElement>(".plFullBar button")].find((b) => b.textContent === "Approve")!;
    const n = posts.length;
    await act(async () => approve.click());
    await vi.waitFor(() => expect(posts.length).toBe(n + 1), { timeout: 30_000 }); // the POST, after the answer path's own reads: a busy box takes longer
    await flush();
    // The hash of the text on screen goes with it (dund refuses another: it changed since it was read), never the text.
    expect(posts.at(-1)!.body).toEqual({ id: "pa_approve", approve: true, doc_hash: "sha256:6d7deec9a836decc0d03b7a257b0fbe08d747421b62ea9eafca673b939183d70" });
    expect([...host.querySelectorAll(".plRecord p")].map((p) => p.textContent)).toEqual(["Sent", "step 8: you approved mail.txt"]);
    const rec = { ...mail(), status: "answered", answer: { by: "", at: "2026-12-29T14:02:00Z", words: "step 8: you approved mail.txt" }, outcome: { status: "done", account: "sent to 212 people" } };
    listed = { plans: [plan8], asks: [], closed: [rec] } as any;
    act(() => setPlansForTest("hz", listed as any));
    expect([...host.querySelectorAll(".plRecord p")].map((p) => p.textContent)).toEqual(["Answered by you · Tue 29 Dec, 14:02", "step 8: you approved mail.txt", "Then: the step is done: sent to 212 people"]);
    expect([...host.querySelectorAll(".plRecord button")].map((b) => b.textContent)).toEqual(["Discuss"]);
    expect(host.querySelector(".askFullBody")!.firstElementChild!.className).toBe("plRecord"); // directly under the question: the page's first section
    expect(host.querySelector(".plRecord .plActs")!.lastElementChild!.textContent).toBe("Discuss"); // its one action, on the right
    expect(host.querySelector(".plFullBar")).toBeNull(); // a closed ask has no bar
  });

  it("a revision while open shows as revised and waits to be read; Approve then sends the hash of the new text", async () => {
    open(mail(), { held: true });
    await opened();
    const approve = () => [...host.querySelectorAll<HTMLButtonElement>(".plFullBar button")].find((b) => b.textContent === "Approve")!;
    expect(approve().disabled).toBe(false);
    listed = { plans: [plan8], asks: [mail({ docText: "Hi,\nthe beta is open now.", version: 2 })] };
    act(() => setPlansForTest("hz", listed!));
    await flush();
    expect(host.querySelector(".docText")!.textContent).toBe("Hi,\nthe beta is open now."); // the new text, marked
    expect(host.querySelector(".docRev")!.textContent).toContain("revised");
    expect(approve().disabled).toBe(true); // not read yet
    expect(host.querySelector(".plFullBar [role=status]")!.textContent).toContain("Revised while you read it");
    const changes = [...host.querySelectorAll<HTMLButtonElement>(".docLink")].find((b) => b.textContent === "What changed")!;
    act(() => changes.click());
    expect(approve().disabled).toBe(false);
    answer = { status: 200, body: '{"sent":"step 8: you approved mail.txt"}' };
    const n = posts.length;
    await act(async () => approve().click());
    await vi.waitFor(() => expect(posts.length).toBe(n + 1), { timeout: 30_000 }); // the POST, after the answer path's own reads: a busy box takes longer
    expect(posts.at(-1)!.body).toEqual({ id: "pa_approve", approve: true, version: 2, doc_hash: "sha256:b2a5b64fbe89902364d586c60c662121165a19aa0c55cf6ef7e3aac8fd9d7d7b" });
  });

  it("a revision read by scrolling it can be approved", async () => {
    open(mail(), { held: true });
    await opened();
    listed = { plans: [plan8], asks: [mail({ docText: "Hi,\nthe beta is open now.", version: 2 })] };
    act(() => setPlansForTest("hz", listed!));
    await flush();
    const approve = () => [...host.querySelectorAll<HTMLButtonElement>(".plFullBar button")].find((b) => b.textContent === "Approve")!;
    expect(approve().disabled).toBe(true);
    act(() => void host.querySelector(".docText")!.dispatchEvent(new Event("scroll")));
    expect(approve().disabled).toBe(false);
  });

  it("a step with nothing to add to the head shows no Context fold", async () => {
    const bare = { ...plan8, steps: [{ ...plan8.steps[1], doneWhen: "", body: "", needs: [], files: [], result: "" }] }; // its goal and step are in the head
    listed = { plans: [bare], asks: [mail({ why: "" })] } as any;
    setPlansForTest("hz", listed as any);
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_approve" }} />));
    expect(host.querySelector(".plBigQ")!.textContent).toBe("Q approve");
    expect(host.querySelector(".askFullCtx")).toBeNull();
  });

  it("a closed ask opened later shows its record; none at all says so", async () => {
    const rec = mail({ id: "pa_old", status: "answered", answer: { by: "coordinator", at: "2026-12-29T09:30:00Z", words: "step 8: coordinator rejected mail.txt: too long", rejected: true }, outcome: { status: "dropped", account: "the owner wrote a shorter one" } });
    listed = { plans: [plan8], asks: [], closed: [rec] } as any;
    setPlansForTest("hz", listed as any);
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_old" }} />));
    expect(host.querySelector(".docText")!.textContent).toBe("Hi,\nthe beta is open."); // the document as it was shown
    expect([...host.querySelectorAll(".plRecord p")].map((p) => p.textContent)).toEqual([
      "Rejected by coordinator · Tue 29 Dec, 09:30",
      "step 8: coordinator rejected mail.txt: too long",
      "Then: the step is dropped: the owner wrote a shorter one",
    ]);
    expect(host.querySelector(".plFullBar .primary")).toBeNull(); // nothing to answer
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_none" }} />));
    expect(host.textContent).toBe("Reading hz's asks…"); // the list read before it opened may predate it
    await flush(); // the view's own read ends without it
    expect(host.textContent).toBe("No record of this ask.");
  });

  it("answering one ask, then opening another: the other's bar shows, not the first's answer (Carl 2026-12-29)", async () => {
    const other = mail({ id: "pa_push", step: "9", question: "Push the branch?", doc: "/w/site/push.txt", docText: "git push" });
    listed = { plans: [plan8], asks: [mail(), other] };
    setPlansForTest("hz", listed);
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_approve" }} />));
    answer = { status: 200, body: '{"sent":"step 8: you approved mail.txt"}' };
    const approve = () => [...host.querySelectorAll<HTMLButtonElement>(".plFullBar button")].find((b) => b.textContent === "Approve");
    await act(async () => approve()!.click());
    // The POST goes after the answer path's own reads (the text's hash): on
    // a busy box past one flush, and then into the next test's posts.
    await vi.waitFor(() => expect(posts.length).toBe(1), { timeout: 30_000 });
    await flush();
    expect(host.querySelector(".plRecord")!.textContent).toContain("step 8: you approved mail.txt");
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_push" }} />));
    expect(host.textContent).not.toContain("step 8: you approved mail.txt");
    expect(approve()).toBeDefined();
  });

  it("an open ask waiting on a session is not shown closed; a host not read yet says so", async () => {
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_up" }} />));
    expect(host.textContent).not.toContain("answered or cancelled");
    const up = { plans: [plan8], asks: [mail({ id: "pa_up", to: "d9", toName: "coordinator" })] };
    listed = up;
    act(() => setPlansForTest("hz", up));
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa_up" }} />));
    expect(host.textContent).not.toMatch(/This ask is closed|answered or cancelled/);
    expect(host.textContent).toContain("Q approve");
    expect(host.querySelector(".plFullBar .plWaitOn")!.textContent).toBe("Waiting on coordinator"); // only the session it waits on answers it
    expect(host.querySelector(".plFullBar .primary")).toBeNull();
  });
});

describe("a proposal's card", () => {
  const item = (id: string, at: string, artifacts: object[], more: object = {}) =>
    askRow("approve", { id, at, question: "reply to Dana in #eng", use: "reply to Dana in #eng", why: "Dana asked when", artifacts, ...more });
  const pr = { label: "https://github.com/x/y/pull/12", link: "https://github.com/x/y/pull/12", version: "abc1234" };

  it("one artifact: what it is and what Approve does, itemized, then its text open; Reject, Discuss, Withdraw, then Approve on the right", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [item("o1", "2026-12-16T10:00:00Z", [{ label: "reply", name: "reply", text: "Friday." }]), askRow("text")] });
    act(() => root.render(<Cards only="proposals" />));
    const c = host.querySelector(".plAsk")!;
    expect(host.querySelectorAll(".plAsk")).toHaveLength(1);
    expect(c.querySelector(".plAskHead")!.textContent).toContain("proposal");
    const facts = () => [...c.querySelectorAll(".obFacts dt")].map((d) => [d.textContent, d.nextElementSibling!.textContent]);
    expect(facts()).toEqual([
      ["What", "reply"],
      ["On Approve", "reply to Dana in #eng"],
      ["Why", "Dana asked when"],
    ]);
    // The text is the thing decided on: open, no fold over it.
    expect(c.querySelector(".obText")!.textContent).toBe("Friday.");
    expect(c.querySelector(".obText")!.closest("details")).toBeNull();
    expect(c.querySelectorAll(".obUse")).toHaveLength(1);
    expect(c.querySelectorAll(".obWhy")).toHaveLength(1);
    expect([...c.querySelectorAll(".plActs button")].map((b) => b.textContent)).toEqual(["Reject", "Discuss", "Withdraw", "Approve"]);
    expect(c.querySelector(".plActs button.primary")!.textContent).toBe("Approve");
  });

  it("a revision (the same file, the session's next proposal) says what changed; the version before is folded under its text", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [item("o1", "2026-12-16T10:00:00Z", [{ label: "reply", name: "reply", text: "Hi all.\nFriday." }])] });
    act(() => root.render(<Cards only="proposals" />));
    expect(host.querySelector(".obChanged")).toBeNull(); // a first proposal: nothing before it
    setPlansForTest("hz", { plans: [planRow], asks: [item("o2", "2026-12-16T10:05:00Z", [{ label: "reply", name: "reply", text: "Hi all.\nFriday, quietly." }])] });
    act(() => root.render(<Cards only="proposals" />));
    const c = host.querySelector(".plAsk")!;
    expect([...c.querySelectorAll(".obFacts dt")].map((d) => d.textContent)).toEqual(["What", "On Approve", "Changed", "Why"]);
    expect([...c.querySelectorAll(".obChanged li")].map((l) => [l.className, l.textContent])).toEqual([
      ["add", "+ Friday, quietly."],
      ["del", "\u2212 Friday."],
    ]);
    expect(c.querySelector(".obText")!.textContent).toBe("Hi all.\nFriday, quietly.");
    const was = c.querySelector<HTMLDetailsElement>(".obEarlier")!;
    expect(was.open).toBe(false);
    expect(was.querySelector("summary")!.textContent).toBe("The version before");
    expect(was.querySelector(".obText")!.textContent).toBe("Hi all.\nFriday.");
  });

  it("changedLines: the lines added and removed, none kept, at most six", () => {
    expect(changedLines("a\nb\nc", "a\nB\nc")).toEqual([
      { op: "add", text: "B" },
      { op: "del", text: "b" },
    ]);
    expect(changedLines("a", "a\n")).toEqual([]);
    expect(changedLines("", Array.from({ length: 9 }, (_, i) => "l" + i).join("\n"))).toHaveLength(6);
  });

  it("a session review's: its items ticked, Approve sends the ones still ticked by number; Discuss opens its card in full, where its discussion is", async () => {
    const rv = {
      id: "review:ab12",
      session: "review:ab12",
      agent: "fake",
      sessionId: "",
      cwd: "/w/site",
      step: "",
      kind: "approve",
      goal: "Project review of “Users migration”",
      question: "Approve the items to submit: filed in the project's tracker (aw4 issue ask …).",
      use: "filed in the project's tracker (aw4 issue ask …)",
      at: "2026-12-16T10:00:00Z",
      artifacts: [1, 2, 3].map((n) => ({ label: `${n}. item ${n}`, name: `${n}. item ${n}`, text: `why ${n}` })),
      review: { kind: "project", of: "Users migration", items: [1, 2, 3].map((n) => ({ n, title: `item ${n}` })) },
    };
    expect(toAsk("hz", rv)?.review?.items).toHaveLength(3); // no step, still an ask
    setPlansForTest("hz", { plans: [planRow], asks: [rv] });
    act(() => root.render(<Cards only="proposals" />));
    const picks = [...host.querySelectorAll<HTMLInputElement>(".obArt input.obPick")];
    expect(picks.map((p) => [p.getAttribute("aria-label"), p.checked])).toEqual([["Approve 1. item 1", true], ["Approve 2. item 2", true], ["Approve 3. item 3", true]]);
    const primary = () => host.querySelector<HTMLButtonElement>(".plActs button.primary")!;
    expect(primary().textContent).toBe("Approve");
    expect([...host.querySelectorAll(".plActs button")].map((b) => b.textContent)).toEqual(["Reject", "Discuss", "Approve"]);
    act(() => picks[1].click());
    expect(primary().textContent).toBe("Approve 2 of 3");
    const discuss = [...host.querySelectorAll<HTMLButtonElement>(".plActs button")].find((b) => b.textContent === "Discuss")!;
    act(() => discuss.click());
    expect(fullAsks(store.get())).toEqual(["hz\nreview:ab12"]); // its card in full: the review's discussion (ResourceWin ResChat)
    expect(posts).toEqual([]); // nothing started
    answer = { status: 200, body: '{"sent":"Approved 1, 3: filed in the project\'s tracker."}' };
    await act(async () => primary().click());
    await flush();
    expect(posts.map((p) => [p.url, p.body])).toEqual([["/h/hz/plans/answer", { id: "review:ab12", approve: true, items: [1, 3] }]]);
  });

  it("several artifacts, a link and texts: each a line under What, the link at its version, each text open under its name; one answer for all", async () => {
    setPlansForTest("hz", { plans: [planRow], asks: [item("o1", "2026-12-16T10:00:00Z", [pr, { label: "reply", name: "reply", text: "Friday." }, { label: "text 3", text: "PS" }])] });
    act(() => root.render(<Cards only="proposals" />));
    const arts = host.querySelectorAll(".obArt");
    expect(arts).toHaveLength(3);
    expect(arts[0].querySelector("a")!.getAttribute("href")).toBe("https://github.com/x/y/pull/12");
    expect(arts[0].textContent).toContain("at version abc1234");
    expect([...host.querySelectorAll(".obArt .obName")].map((s) => s.textContent)).toEqual(["https://github.com/x/y/pull/12", "reply", "text 3"]);
    expect([...host.querySelectorAll(".obTextHead .obName")].map((s) => s.textContent)).toEqual(["reply", "text 3"]);
    expect([...host.querySelectorAll(".obText")].map((s) => s.textContent)).toEqual(["Friday.", "PS"]);
    expect(host.querySelectorAll(".plActs")).toHaveLength(1);
    expect(host.querySelectorAll(".obUse")).toHaveLength(1);
    const approve = host.querySelector<HTMLButtonElement>(".plActs button.primary")!;
    await act(async () => approve.click());
    await flush();
    expect(posts.map((p) => [p.url, p.body])).toEqual([["/h/hz/plans/answer", { id: "o1", approve: true }]]);
  });

});

describe("All dun!", () => {
  const sess = (id: string, cwd: string, more: object = {}) => ({ ...applyNotes(newSession(id, "dun", cwd, "hz"), [], 0), ...more });
  const withSessions = () => {
    const idle = sess("i1", "/w/alpha", { items: [{ kind: "user", text: "hello" }] });
    const busy = sess("b1", "/w/beta", { working: true, connected: true });
    store.set({ sessions: { [idle.key]: idle, [busy.key]: busy } });
  };

  it("lists the working sessions first, then the rest; the search filters and Enter opens the top one", () => {
    withSessions();
    act(() => root.render(<PlansWin view={{ queue: "" }} />));
    expect(host.querySelector(".allDunHead")!.textContent).toBe("All dun!");
    const names = () => [...host.querySelectorAll(".allDunRows .navSessItem")].map((li) => li.getAttribute("data-skey"));
    expect(names()).toEqual(["hz/dun/b1", "hz/dun/i1"]);
    const q = host.querySelector<HTMLInputElement>(".allDunSearch")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(q, "alpha");
      q.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(names()).toEqual(["hz/dun/i1"]);
    act(() => q.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "i1")).toBe(true);
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(q, "");
      q.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(names()).toEqual(["hz/dun/b1", "hz/dun/i1"]);
  });

  it("has the focus in its search on the desktop, not on the phone, nor while the person types elsewhere", () => {
    act(() => root.render(<PlansWin view={{ queue: "" }} />));
    expect(document.activeElement).toBe(host.querySelector(".allDunSearch"));
    act(() => root.render(<div />));
    (document.activeElement as HTMLElement)?.blur();
    store.set({ phone: true });
    act(() => root.render(<PlansWin view={{ queue: "" }} />));
    expect(document.activeElement).not.toBe(host.querySelector(".allDunSearch"));
    act(() => root.render(<div />));
    store.set({ phone: false });
    const other = document.createElement("textarea");
    document.body.appendChild(other);
    other.focus();
    act(() => root.render(<PlansWin view={{ queue: "" }} />));
    expect(document.activeElement).toBe(other);
    other.remove();
  });
});

describe("a step being worked", () => {
  it("opens the owner's session; a sub-agent's opens the sub-agent's own session; a done one opens nothing", () => {
    const steps = [
      { id: "1", title: "Parse", status: "doing" },
      { id: "2", title: "Lint", status: "doing", owner: "child 2" },
      { id: "3", title: "Ship", status: "done" },
    ];
    setPlansForTest("hz", { plans: [{ ...planRow, steps }], asks: [] });
    act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
    const rows = [...host.querySelectorAll<HTMLLIElement>(".plStep")];
    expect(rows.map((r) => r.classList.contains("go"))).toEqual([true, true, false]);
    expect(rows[1].getAttribute("title")).toContain("sub-agent 2 works it");
    expect(rows[1].querySelector(".plState")!.textContent).toBe("sub-agent 2");
    act(() => rows[0].click());
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "d1")).toBe(true);
    act(() => rows[1].click());
    expect(Object.values(store.get().wins).filter((w) => w.kind === "session" && w.sessionId === "d1.2")).toEqual([expect.objectContaining({ host: "hz", agent: "dun" })]);
  });
});

describe("on a phone", () => {
  beforeEach(() => store.set({ phone: true }));
  const mail = (more: object = {}) => askRow("approve", { doc: "/w/site/mail.txt", docText: "Hi,\nthe beta is open.\n\nSee you there.", docFormat: "text", ...more });
  const full = (a: object) => {
    listed = { plans: [planRow], asks: [a] };
    setPlansForTest("hz", listed);
    act(() => store.openAskFull("hz", (a as any).id));
    act(() => root.render(<PlansWin view={(store.get().wins[store.PLANS_WIN] as any).view} />));
  };

  it("an ask opened in full from the queue replaces it in place; Back returns to the queue", async () => {
    setPlansForTest("hz", { plans: [planRow], asks: [mail(), askRow("text", { id: "pa_t" })] });
    act(() => store.openQueue(""));
    act(() => store.openAskFull("hz", "pa_approve"));
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: "hz", ask: "pa_approve" } });
    expect(document.querySelector("dialog[open], [role=dialog]")).toBeNull();
    const { goBack } = await import("../phone/actions");
    act(() => goBack());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "" } });
  });

  it("is the desktop's one column: no tabs, the bar at the bottom, no composer until Discuss", async () => {
    full(mail());
    await flush();
    expect(host.querySelector(".artTabs, .artTab, .artView")).toBeNull();
    expect(host.querySelector(".askFullTop .plBigQ")!.textContent).toBe("Q approve");
    expect([...host.querySelectorAll(".plFullBar .plActs button")].map((b) => b.textContent)).toEqual(["Reject", "Discuss", "Approve"]);
    expect(host.querySelectorAll("textarea")).toHaveLength(0);
  });

  it("the thread shows no cards of its plans' asks: a line each, no link above it; the bar's About link opens the phone's queue filtered to it", () => {
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("text"), askRow("answer", { id: "pa_2" })] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".plOriginCards, .plAsk")).toBeNull();
    expect(host.querySelectorAll(".askLine")).toHaveLength(2);
    expect(host.querySelector(".waitLink, .waitLine")).toBeNull(); // in the top bar's About menu (phone/Phone.tsx), not a row above the chat
    act(() => root.render(<WaitingLink skey="hz/dun/d0" />)); // what About's menu draws
    const link = host.querySelector<HTMLButtonElement>(".waitLink")!;
    expect(link.textContent).toBe("2 waiting on you");
    act(() => link.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "", of: "hz/dun/d0" } });
    expect(wm.zoomed(store.get().layout, store.PLANS_WIN)).toBe(false); // the phone's window is the screen
  });
});

describe("an ask in its session's chat", () => {
  it("is a line in the chat of the session that asked, not a card, and only there; its live permission is not a line (its card is the chat's own request)", () => {
    setPlansForTest("hz", {
      plans: [planRow],
      asks: [
        askRow("answer", { options: [{ label: "Yes" }, { label: "No" }], sessionId: "d0", agent: "dun" }),
        { ...askRow("approve"), id: "live:dun:g1", step: undefined, sessionId: "d0", live: { method: "session/request_permission", params: { toolCall: { title: "Run ls" } } } },
      ],
    });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".plAsk")).toBeNull();
    expect([...host.querySelectorAll(".askLine")].map((l) => l.textContent)).toEqual(["Asked you: Q answerAnswer"]);
    act(() => root.render(<SessionTile skey="hz/dun/d9" />));
    expect(host.querySelector(".askLine, .plAsk")).toBeNull();
  });

  it("answers from its card: the same route, and Discuss opens the asking session", async () => {
    const d1 = applyNotes(newSession("d1", "dun", "/w/site", "hz"), [], 0); // the session that asked, held by this desk
    store.set((st) => ({ sessions: { ...st.sessions, [d1.key]: d1 } }));
    setPlansForTest("hz", { plans: [planRow], asks: [askRow("answer", { options: [{ label: "Yes" }, { label: "No" }] })] });
    act(() => root.render(<Cards />));
    const discuss = [...host.querySelectorAll<HTMLButtonElement>(".plActs button")].find((b) => b.textContent === "Discuss")!;
    act(() => discuss.click());
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "d1")).toBe(true);
  });

  it("draws a live permission's card and answers it through the route", async () => {
    setPlansForTest("hz", {
      plans: [],
      asks: [{ ...askRow("approve"), id: "live:dun:g1", step: undefined, live: { method: "session/request_permission", params: { sessionId: "d1", toolCall: { title: "Run ls" }, options: [{ optionId: "a", name: "Allow", kind: "allow_once" }, { optionId: "r", name: "Reject", kind: "reject_once" }] } } }],
    });
    act(() => root.render(<Cards />));
    expect(host.querySelector(".chQ")!.textContent).toBe("Run ls");
    const allow = [...host.querySelectorAll<HTMLElement>('[role="option"]')].find((r) => r.textContent?.includes("Allow"))!;
    await act(async () => allow.querySelector<HTMLElement>("button, .chLabel")!.click());
    await flush();
    expect(posts.at(-1)).toEqual({ url: "/h/hz/plans/answer", body: { id: "live:dun:g1", result: { outcome: { outcome: "selected", optionId: "a" } } } });
  });
});

describe("a plan's owner, named", () => {
  it("is its folder, and its own name when it has one; the host's stamp (folder:time) is no name", async () => {
    const { ownName } = await import("./PlansWin");
    expect(ownName({ cwd: "/home/sam/greet", name: "greet:034445" })).toBe("");
    expect(ownName({ cwd: "/home/sam/greet", name: "greet" })).toBe("");
    expect(ownName({ cwd: "/home/sam/greet", name: "Friday release" })).toBe("Friday release");
    expect(ownName({ cwd: "/home/sam/greet", name: "other:034445" })).toBe("other:034445");
  });
});
