// @vitest-environment happy-dom
// One discussion per item (Carl 2026-12-18: "I have a STACK of proposals
// from a main agent, and want to have micro discussions with each proposal
// individually"; docs/asks.md "One discussion per item"): a proposal the
// asking session owns itself is discussed by a sub-agent of that session,
// its chat in the item's pane, not the main chat; Discuss or a first
// message starts it, a reopen finds it. An ask step's owner is still the
// discussion, and an agent with no discussions shows its own chat.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { PlansWin } from "./PlansWin";
import { resetFolds } from "../nav/fold";
import { resetLaterForTest } from "./QueueView";
import { resetPlansForTest, setPlansForTest } from "./plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
let posts: any[] = [];
let reviewPosts: any[] = [];
let reviewHas = 0; // the review's discussion: its sub-agent of the host r5
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (init?.method === "POST" && String(url).endsWith("/reviews/discuss")) {
    const b = JSON.parse(String(init.body));
    reviewPosts.push(b);
    const started = b.start && !reviewHas;
    if (b.start) reviewHas = 1;
    return new Response(JSON.stringify(reviewHas ? { n: reviewHas, started, agent: "dun", parent: "r5", sessionId: "r5.1", cwd: "/w/site" } : { n: 0 }), { status: 200 });
  }
  if (init?.method === "POST" && String(url).endsWith("/plans/answer")) {
    posts.push(JSON.parse(String(init.body)));
    return new Response('{"sent":"step 2: sent"}', { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

const proposal = (id: string, more: object = {}) => ({
  id,
  session: "d1",
  agent: "dun",
  sessionId: "d7",
  cwd: "/w/site",
  step: "2",
  goal: "",
  kind: "approve",
  question: "mark PR 12 ready",
  use: "mark PR 12 ready",
  artifacts: [{ label: "PR 12", link: "https://github.com/o/r/pull/12", version: "3f2a9c1" }],
  brief: { tldr: "PR 12 fixes the redirect", risks: "none" },
  options: [],
  at: "2026-12-18T14:00:00Z",
  ...more,
});

let host: HTMLDivElement;
let root: Root;
let reqs: [string, any][];
let has: Record<string, number>; // step -> its discussion
beforeEach(() => {
  resetPlansForTest();
  resetLaterForTest();
  resetFolds();
  reqs = [];
  posts = [];
  reviewPosts = [];
  reviewHas = 0;
  has = {};
  const main = applyNotes(newSession("d7", "dun", "/w/site", "hz"), [], 0);
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  store.setConnForTest("hz", "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: async (m: string, p: any) => {
      reqs.push([m, p]);
      if (m !== "_dun/discuss") return {};
      if (!has[p.step] && p.start) has[p.step] = 2 + Object.keys(has).length;
      return { agent: has[p.step] ?? 0, started: false };
    },
    notify: () => {},
  } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});

const view = () => act(async () => root.render(<PlansWin view={{ queue: "" }} />));
const discusses = () => reqs.filter(([m]) => m === "_dun/discuss").map(([, p]) => p);
const btn = (name: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === name)!;
const composer = () => host.querySelector<HTMLTextAreaElement>(".chatPane .composer textarea")!;
/** Writes text in the item's composer and presses Enter. */
const say = async (text: string) => {
  const box = composer();
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, text);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  await act(async () => new Promise((r) => setTimeout(r, 0))); // the host's answer read
};

describe("a proposal's discussion", () => {
  it("is its sub-agent's chat, not the main chat: the first message starts it once, and a reopen finds it", async () => {
    setPlansForTest("hz", { asks: [proposal("pa1")] });
    await view();
    expect(discusses()).toEqual([{ sessionId: "d7", step: "2", ask: "pa1", start: false }]); // looked up, not started
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toBeNull(); // the heading, no discussion yet
    // Carl 2026-12-28: the chat's own composer, not a box and a Discuss link.
    expect(composer().placeholder).toBe("Ask about this item…");
    expect(host.querySelector(".plQAsk, .chatStart")).toBeNull();
    expect(host.querySelector(".chatPane .msg")).toBeNull(); // the main chat is not shown
    await say("What does it change?");
    expect(discusses()[1]).toEqual({ sessionId: "d7", step: "2", ask: "pa1", start: true, say: "What does it change?" }); // the first message goes with the start (said: dun runs it first)
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
    expect(store.get().sessions["hz/dun/d7.2"]).toBeTruthy(); // the sub-agent's own session, held
    expect(host.querySelector(".chatPane .log")).toBeTruthy(); // its chat
    // Opened again: found, not started again.
    act(() => root.unmount());
    root = createRoot(host);
    reqs = [];
    await view();
    expect(discusses()).toEqual([{ sessionId: "d7", step: "2", ask: "pa1", start: false }]);
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
  });

  it("starts with a first message, which goes to the sub-agent, and each item has its own", async () => {
    setPlansForTest("hz", { asks: [proposal("pa1"), proposal("pa2", { step: "3", question: "reply to Dana", at: "2026-12-18T15:00:00Z" })] });
    await view();
    await say("Why now?");
    expect(discusses().at(-1)).toEqual({ sessionId: "d7", step: "2", ask: "pa1", start: true, say: "Why now?" });
    const sub = store.get().sessions["hz/dun/d7.2"];
    expect([...sub.queued.map((q: any) => q.text), ...sub.items.filter((i: any) => i.kind === "user").map((i: any) => i.text)]).toContain("Why now?");
    expect(store.get().sessions["hz/dun/d7"].queued).toEqual([]); // nothing to the main chat
    await act(async () => btn("Next").click());
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toBeNull(); // the other item: none yet
    await say("And this one?");
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
  });

  it("an ask step's owner keeps its chat as the discussion", async () => {
    const owner = applyNotes(newSession("d9", "dun", "/w/site", "hz"), [], 0);
    store.set({ sessions: { ...store.get().sessions, [owner.key]: owner } });
    setPlansForTest("hz", { asks: [proposal("pa1", { sessionId: "d9", owner: { session: "d9", parent: "d0", parentStep: "4" } })] });
    await view();
    expect(discusses()).toEqual([]);
    expect(host.querySelector(".plQDisc")).toBeNull();
    expect(host.querySelector(".chatPane .log")).toBeTruthy(); // d9's chat, held
  });

  it("an agent with no discussions shows its own chat, as before", async () => {
    store.setConnForTest("hz", "dun", { state: "open", init: { agentCapabilities: { _meta: {} } }, request: async () => ({}), notify: () => {} } as any);
    setPlansForTest("hz", { asks: [proposal("pa1")] });
    await view();
    expect(host.querySelector(".plQDisc")).toBeNull();
    expect(host.querySelector(".chatPane .log")).toBeTruthy(); // d7's own chat
  });

  // The main chat never blocks itself (docs/asks.md, Carl 2026-12-18):
  // the main agent's own question or proposal is its node; answering it on
  // the card resolves it and starts no agent. Only Discuss does.
  it("answering the item starts no agent: a choice, a custom answer, Approve", async () => {
    const question = proposal("pq1", { kind: "choose", question: "Which db?", use: undefined, artifacts: undefined, options: [{ label: "SQLite" }, { label: "Postgres" }], recommend: "SQLite" });
    setPlansForTest("hz", { asks: [question] });
    await view();
    await act(async () => [...host.querySelectorAll<HTMLButtonElement>(".plOpt")].find((b) => b.textContent?.startsWith("Postgres"))!.click());
    await act(async () => btn("Send").click());
    expect(posts).toEqual([{ id: "pq1", choice: "Postgres" }]);
    setPlansForTest("hz", { asks: [{ ...question, id: "pq2", step: "3" }] });
    await view();
    await act(async () => [...host.querySelectorAll<HTMLButtonElement>(".plOpt")].find((b) => b.textContent === "Other…")!.click());
    const words = host.querySelector<HTMLTextAreaElement>(".plNote textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(words, "Neither, keep it in memory");
      words.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => btn("Send").click());
    expect(posts.at(-1)).toEqual({ id: "pq2", note: "Neither, keep it in memory" }); // word for word
    setPlansForTest("hz", { asks: [proposal("pa1")] });
    await view();
    await act(async () => btn("Approve").click());
    expect(posts.at(-1)).toEqual({ id: "pa1", approve: true });
    expect(discusses().filter((p) => p.start)).toEqual([]); // looked up only: no sub-agent started
  });

  // A review is a proposal (Carl 2026-12-19: "Since a review is basically
  // a proposal"): its pane is the same discussion. Its session is closed,
  // so its host asks the gateway, whose session for the review is the
  // sub-agent's parent; nothing starts before the person writes.
  it("a session review's: the same pane, through its host; nothing before the person writes", async () => {
    const rv = proposal("review:ab12", {
      session: "review:ab12",
      sessionId: "",
      step: "",
      goal: "Project review of “Users migration”",
      question: "Approve the items to submit: applied on a new branch.",
      use: "applied on a new branch",
      artifacts: [{ label: "1. A make target", name: "1. A make target", text: "why" }],
      brief: undefined,
      review: { kind: "project", of: "Users migration", items: [{ n: 1, title: "A make target" }] },
    });
    setPlansForTest("hz", { asks: [rv] });
    await view();
    expect(reviewPosts).toEqual([{ id: "review:ab12", start: false }]); // looked up, not started
    expect(discusses()).toEqual([]); // no session's own discussion asked
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toBeNull();
    expect(composer().placeholder).toBe("Ask about this review…");
    await say("Is item 1 worth it?");
    expect(reviewPosts.at(-1)).toEqual({ id: "review:ab12", start: true });
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
    const sub = store.get().sessions["hz/dun/r5.1"]; // the host's sub-agent, held
    expect([...sub.queued.map((q: any) => q.text), ...sub.items.filter((i: any) => i.kind === "user").map((i: any) => i.text)]).toContain("Is item 1 worth it?");
    // Opened again: found, not started again.
    act(() => root.unmount());
    root = createRoot(host);
    reviewPosts = [];
    await view();
    await act(async () => new Promise((r) => setTimeout(r, 0)));
    expect(reviewPosts).toEqual([{ id: "review:ab12", start: false }]);
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
    await act(async () => btn("Approve").click());
    expect(posts.at(-1)).toEqual({ id: "review:ab12", approve: true, items: [1] });
  });
});
