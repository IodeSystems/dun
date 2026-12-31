// @vitest-environment happy-dom
// The title bar's ask line (docs/product.md principle 12; docs/notes/
// desk-asks.md phase d): a chat that is an ask says in its "N waiting on you" slot what the ask
// waits on, from the host's model: the deepest node with its state and
// Open on its chat, or the person's first item with Review or Answer;
// hidden when nothing waits. A chat that is no ask, or a throw computing
// or drawing it: today's "N waiting on you".

import { fullAsks } from "./testfull";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const fail = vi.hoisted(() => ({ wait: false, draw: false }));
const boom = () => {
  throw new Error("the ask layer throws (a test)");
};
vi.mock("./askwait", async (orig) => {
  const m = await orig<typeof import("./askwait")>();
  return {
    ...m,
    askWait: (...a: Parameters<typeof m.askWait>) => {
      if (fail.wait) boom();
      const w = m.askWait(...a);
      // drawing it throws: a getter the line reads while it renders
      return fail.draw && w.on === "node" ? { ...w, get name(): string { return boom(); } } : w;
    },
  };
});

const { newSession } = await import("../session");
const store = await import("../store");
const wm = await import("../wm");
const { applyTo, resetModels } = await import("../model/store");
const { chatRec, planRec, questionRec } = await import("../model/testrecs");
const { onLatest } = await import("../tiles/chat");
const { resetPlansForTest, setPlansForTest } = await import("./plans");
const { WaitingLink, resetChatAsksForTest } = await import("./ChatAsks");
const { rec } = await import("../debug/recorder");
const { resetAskSafeForTest } = await import("../asklayer");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-21T12:00:00Z"));

const H = "hz";
const ask = newSession("s1", "dun", "/w/api", H);
ask.title = "Fix the login bug in api";
const stream = newSession("s2", "dun", "/w/fix-login", H);
const held = () => [...new Set(rec.errors.items().map((e) => /^ask layer: (.+?): the ask layer throws/.exec(e.message)?.[1]).filter(Boolean))];

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  localStorage.clear();
  rec.clear();
  resetAskSafeForTest();
  resetModels();
  resetPlansForTest();
  resetChatAsksForTest();
  store.set({
    host: H,
    hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [ask.key]: ask, [stream.key]: stream },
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
  fail.wait = fail.draw = false;
});

/** The ask s1 in api, waiting on the stream s2 it started in fix-login, and s2 on its sub-agent s2.1 (add-tests, working). */
function model(askView: Record<string, any> = { state: "working", tree: ["s1", "s2"], waits: ["s2"] }) {
  applyTo(H, {
    epoch: "e1",
    seq: 1,
    snapshot: true,
    records: [
      chatRec("s1", "/w/api", { title: "Fix the login bug in api", ask: askView }),
      chatRec("s2", "/w/fix-login", { title: "Trim the password", parent: { id: "s1" }, spawned: true, light: { run: "idle" } }),
      chatRec("s2.1", "/w/fix-login", { title: "add-tests", parent: { id: "s2" }, light: { run: "working" } }),
    ],
  });
}

const proposal = (id: string, question: string) => ({ id, session: "s1", agent: "dun", sessionId: "s1", cwd: "/w/api", step: "2", stepTitle: "Merge", goal: "Fix the login", kind: "approve", question, use: "merge", artifacts: [{ label: "PR #41", link: "https://example.com/pr/41" }], at: "2026-12-21T10:01:00Z" });

const draw = () => {
  act(() => root.render(<WaitingLink skey={ask.key} />));
};
const act$ = () => el.querySelector<HTMLButtonElement>(".waitAct");

describe("the title bar's ask line", () => {
  it("the layer on: the deepest node it waits on, by its folder, with its state; Open opens that node's chat", () => {
    model();
    draw();
    expect(el.textContent).toBe("Waiting on fix-login · idle" + "Open");
    expect(el.querySelector(".waitWhat")!.getAttribute("title")).toBe("Waiting on fix-login");
    expect(act$()!.getAttribute("aria-label")).toBe("Open fix-login");
    expect(el.querySelector(".waitDot")).toBeNull(); // amber is the person's
    act(() => act$()!.click());
    expect(Object.values(store.get().wins).some((w: any) => w.kind === "session" && w.host === H && w.sessionId === "s2")).toBe(true);
  });

  it("a deeper wait: its last node, by its title in its parent's folder, the path in its tip", () => {
    model({ state: "working", tree: ["s1", "s2", "s2.1"], waits: ["s2", "s2.1"] });
    draw();
    expect(el.querySelector(".waitWhat")!.textContent).toBe("Waiting on add-tests · working");
    expect(el.querySelector(".waitWhat")!.getAttribute("title")).toBe("Waiting on fix-login › add-tests");
  });

  it("waiting on the person: the first item's words, +N for more; Review with its chat not drawn opens it in full, never the queue", () => {
    model({ state: "needs", tree: ["s1", "s2"], waits: ["s2"] });
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge"), proposal("p2", "Approve PR #42 for merge")] as any });
    draw();
    expect(el.querySelector(".waitWhat")!.textContent).toBe("Waiting on you · Approve PR #41 for merge +1");
    expect(el.querySelector(".waitDot")).not.toBeNull();
    expect(act$()!.textContent).toBe("Review");
    act(() => act$()!.click());
    expect(fullAsks(store.get())).toEqual([H + "\np1"]);
  });

  it("needing the person with nothing asked (its turn ended): Your turn, no dot, no act", () => {
    model({ state: "needs", tree: ["s1"] });
    draw();
    expect(el.textContent).toBe("Your turn");
    expect(el.querySelector(".waitDot")).toBeNull();
    expect(act$()).toBeNull();
  });

  it("nothing waits: hidden", () => {
    model({ state: "working", tree: ["s1", "s2"] });
    setPlansForTest(H, { asks: [] });
    draw();
    expect(el.textContent).toBe("");
  });

  it("a chat that is no ask (no AskView, no model): today's slot", () => {
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge")] as any });
    draw();
    expect(el.textContent).toBe("1 waiting on you");
    resetModels();
    applyTo(H, { epoch: "e1", seq: 1, snapshot: true, records: [chatRec("s1", "/w/api", { title: "Fix the login bug in api" })] });
    draw();
    expect(el.textContent).toBe("1 waiting on you");
    expect(held()).toEqual([]);
  });

  it("computing it throws: today's slot, the throw held", () => {
    fail.wait = true;
    model();
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge")] as any });
    draw();
    expect(el.textContent).toBe("1 waiting on you");
    expect(held()).toEqual(["title bar: what the ask waits on"]);
  });

  it("drawing it throws: today's slot, the throw held", () => {
    fail.draw = true;
    model();
    draw();
    expect(el.textContent).toBe(""); // today's slot at 0: hidden
    expect(held()).toEqual(["title bar: what the ask waits on"]);
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge")] as any });
    draw();
    expect(el.textContent).toBe("1 waiting on you");
  });
});

// Carl 2026-12-30: "even in the title bar, I see 'Waiting on you' and it's
// unclickable, so I'm unsure of what 'waiting on me' wants and how I can oblige."
describe("every waiting on you opens what waits", () => {
  const pane = () => store.get().wins[store.PLANS_WIN] as any;
  const words = () => el.querySelector<HTMLButtonElement>("button.waitWhat, button.waitLink")!;
  /** s1 needing the person for its plan's step 4, a proposal its queue does not have. */
  const stepModel = () =>
    applyTo(H, {
      epoch: "e1",
      seq: 1,
      snapshot: true,
      records: [
        chatRec("s1", "/w/api", { title: "Fix the login bug in api", plan: "plan:s1", ask: { state: "needs", tree: ["s1"] } }),
        planRec("s1", "/w/api", [{ id: "4", title: "Proposal: Push branch", status: "blocked", blocked_by: "you", ask: "approve" }]),
      ],
    });

  it("one item: its ask in full; the tip says what it wants", () => {
    model({ state: "needs", tree: ["s1"] });
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge")] as any });
    draw();
    expect(words().getAttribute("title")).toBe("Approve or reject: Approve PR #41 for merge");
    act(() => words().click());
    expect(fullAsks(store.get())).toEqual([H + "\np1"]);
  });

  it("several, their cards not drawn: the first's ask in full, never the queue", () => {
    model({ state: "needs", tree: ["s1"] });
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge"), proposal("p2", "Approve PR #42 for merge")] as any });
    draw();
    act(() => words().click());
    expect(fullAsks(store.get())).toEqual([H + "\np1"]);
    expect(pane()).toBeUndefined();
  });

  it("a step's ask waiting on a session (not in the queue): found by its step, opened in full", () => {
    stepModel();
    setPlansForTest(H, { asks: [{ ...proposal("pa4", "Push the branch?"), step: "4", to: "s7", toName: "site:0912" }] as any });
    draw();
    expect(words().textContent).toBe("Waiting on you");
    expect(words().getAttribute("title")).toBe("Approve or reject: Push the branch?");
    act(() => words().click());
    expect(fullAsks(store.get())).toEqual([H + "\npa4"]);
  });

  it("none listed: Reading…, and opens the plan's step", () => {
    stepModel();
    draw(); // nothing read yet: the host reads
    expect(words().textContent).toBe("Waiting on you · Reading…");
    act(() => words().click());
    expect(pane()).toMatchObject({ view: { host: H, session: "s1", step: "4" } });
  });

  it("a chat that is no ask, its own request open and not listed: counted; opened at the chat's end, where its card is, never the queue", () => {
    store.set({ sessions: { ...store.get().sessions, [ask.key]: { ...ask, connected: true, ask: { method: "session/request_permission", params: { toolCall: { title: "Run rm -rf build" } }, answer: () => {} } } } });
    const went: string[] = [];
    const stop = onLatest(ask.key, (b) => void went.push(b));
    draw();
    expect(words().textContent).toBe("1 waiting on you");
    expect(words().getAttribute("title")).toBe("Approve or reject: Run rm -rf build");
    act(() => words().click());
    stop();
    expect(went).toEqual(["smooth"]);
    expect(store.get().wins).toEqual({});
  });
});

// Carl's beta, 2026-12-30: "vds-bogdan-daily +1" said "Waiting on you"; a
// click opened Waiting on you filtered to the chat, "All dun!". The host's
// ask said needs; the queue had nothing in the chat's scope; the line drew
// the word from the one and opened the other. Now one lookup (stepask.ts
// waitGo) gives both, and no title bar path opens the queue.
describe("the word and its target are one lookup", () => {
  const words = () => el.querySelector<HTMLButtonElement>("button.waitWhat, button.waitLink")!;
  const noQueue = () => expect(store.get().wins[store.PLANS_WIN]).toBeUndefined();
  /** s1 with five sub-agents, every one idle; extra records and its ask view's needs as given. */
  const daily = (needs: string[] = [], kids: Record<string, any> = {}, recs: any[] = []) =>
    applyTo(H, {
      epoch: "e1",
      seq: 1,
      snapshot: true,
      records: [
        chatRec("s1", "/w/api", { title: "vds-bogdan-daily", ask: { state: "needs", tree: ["s1", "k1", "k2", "k3", "k4", "k5"], needs } }),
        ...["k1", "k2", "k3", "k4", "k5"].map((k) => chatRec(k, "/w/api", { title: "child " + k, parent: { id: "s1" }, spawned: true, light: { run: "idle" }, ...(kids[k] ?? {}) })),
        ...recs,
      ],
    });

  it("Carl's case: the host says needs, nothing is asked, the turn ended: Your turn; its click goes to the chat's last message and composer, never the queue", () => {
    daily();
    setPlansForTest(H, { asks: [] });
    const field = document.createElement("textarea");
    field.dataset.chat = ask.key;
    document.body.append(field);
    const went: string[] = [];
    const stop = onLatest(ask.key, (b) => void went.push(b));
    draw();
    expect(el.textContent).toBe("Your turn");
    act(() => words().click());
    stop();
    expect(went).toEqual(["smooth"]);
    expect(document.activeElement).toBe(field);
    expect(store.get().wins).toEqual({});
    field.remove();
  });

  it("a sub-agent waits on the person, its ask not listed: Reading…, and its chat opens; never the queue", () => {
    daily([], { k3: { light: { run: "asking" } } });
    setPlansForTest(H, { asks: [] });
    draw();
    expect(words().textContent).toBe("Waiting on you · Reading…");
    act(() => words().click());
    expect(Object.values(store.get().wins).some((w: any) => w.kind === "session" && w.sessionId === "k3")).toBe(true);
    noQueue();
  });

  it("then listed: the word is its ask's, and the click its card", () => {
    daily([], { k3: { light: { run: "asking" } } });
    setPlansForTest(H, { asks: [{ ...proposal("pk3", "Push the branch?"), session: "k3", sessionId: "k3" }] as any });
    draw();
    expect(words().textContent).toBe("Waiting on you · Push the branch?");
    act(() => words().click());
    expect(fullAsks(store.get())).toEqual([H + "\npk3"]);
    noQueue();
  });

  it("an open ask the host counts that the queue does not list (a stale or closed listing): that ask, never the queue", () => {
    daily(["q:a1"], {}, [questionRec({ id: "a1", session: "s1", step: "3", kind: "clarify", question: "Which parser?" })]);
    setPlansForTest(H, { asks: [], closed: [{ ...proposal("a1", "Which parser?"), kind: "clarify", status: "answered" }] } as any);
    draw();
    expect(words().textContent).toBe("Waiting on you");
    expect(words().getAttribute("title")).toBe("Answer: Which parser?");
    act(() => words().click());
    expect(fullAsks(store.get())).toEqual([H + "\na1"]);
    noQueue();
  });

  it("nothing waits: no word", () => {
    applyTo(H, { epoch: "e1", seq: 1, snapshot: true, records: [chatRec("s1", "/w/api", { title: "vds-bogdan-daily", ask: { state: "done", tree: ["s1"] } })] });
    setPlansForTest(H, { asks: [] });
    draw();
    expect(el.textContent).toBe("");
  });
});

// docs/asks.md "Where an ask renders", increment c: the title bar goes to the card.
describe("the title bar goes to the card", () => {
  const words = () => el.querySelector<HTMLButtonElement>("button.waitWhat, button.waitLink")!;
  let log: HTMLDivElement;
  /** The chat's log as SessionTile draws it: column-reverse, the newest first; open cards marked waiting. */
  const chatLog = (cards: ("open" | "closed")[]) => {
    log = document.createElement("div");
    log.className = "log";
    log.dataset.chat = ask.key;
    log.innerHTML = cards.map((c, i) => `<div class="msg askLine${c === "open" ? " waiting" : ""}" data-n="${i}"></div>`).join("");
    document.body.append(log);
  };
  afterEach(() => log?.remove());
  const marked = () => [...log.querySelectorAll<HTMLElement>(".askLineMark")].map((c) => c.dataset.n);

  it("scrolls to the latest open card and marks it; each click the next older; after the oldest the latest; no window opens", () => {
    model({ state: "needs", tree: ["s1"] });
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge"), proposal("p2", "Approve PR #42 for merge")] as any });
    chatLog(["open", "closed", "open"]);
    const seen: string[] = [];
    for (const c of log.children) (c as HTMLElement).scrollIntoView = () => void seen.push((c as HTMLElement).dataset.n!);
    draw();
    act(() => words().click());
    expect(marked()).toEqual(["0"]);
    act(() => words().click());
    expect(marked()).toEqual(["2"]); // the closed one skipped
    act(() => words().click());
    expect(marked()).toEqual(["0"]);
    expect(seen).toEqual(["0", "2", "0"]);
    expect(store.get().wins).toEqual({});
  });

  it("today's count too", () => {
    store.set({ sessions: { ...store.get().sessions, [ask.key]: { ...ask, connected: true, ask: { method: "session/request_permission", params: { toolCall: { title: "Run rm -rf build" } }, answer: () => {} } } } });
    chatLog(["open"]);
    draw();
    expect(words().textContent).toBe("1 waiting on you");
    act(() => words().click());
    expect(marked()).toEqual(["0"]);
    expect(store.get().wins).toEqual({});
  });

  it("no open card drawn (the chat not on screen, or the card older than its log draws): opens what waits", () => {
    model({ state: "needs", tree: ["s1"] });
    setPlansForTest(H, { asks: [proposal("p1", "Approve PR #41 for merge")] as any });
    chatLog(["closed"]);
    draw();
    act(() => words().click());
    expect(fullAsks(store.get())).toEqual([H + "\np1"]);
  });

  it("the line's act: that item's card in the chat, marked and opened; the live question's form in place, no window", () => {
    model({ state: "needs", tree: ["s1"] });
    setPlansForTest(H, { asks: [{ ...proposal("live:dun:g1", "Which parser?"), kind: "clarify", live: { method: "elicitation/create", params: {} } }] as any });
    chatLog(["open"]);
    const card = log.children[0] as HTMLElement;
    card.dataset.ask = "live";
    let opened = 0;
    card.innerHTML = '<button class="askLineAct">Answer</button>';
    card.querySelector("button")!.addEventListener("click", () => opened++);
    draw();
    act(() => act$()!.click());
    expect(marked()).toEqual(["0"]);
    expect(opened).toBe(1);
    expect(store.get().wins).toEqual({});
  });
});
