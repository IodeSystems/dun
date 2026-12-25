// @vitest-environment happy-dom
// A main agent's ask is a node, not a question over its chat (Carl
// 2026-12-18: "Main triggered an ask, I responded to it, and the response
// went to the mainthread, and the ask remained ... it seems like it's
// jammed at the top, floating over progress"; docs/asks.md "The main chat
// never blocks itself"). Its call returned at once: the main session holds
// no open request, its plan has the step waiting on you, and dund keeps
// the node as the person's ask (node: true, a step, no live request). The
// main chat shows one quiet line where it was asked and nothing pinned;
// the plan sheet's step opens the node's item in Waiting on you; the
// answer there is POST /plans/answer, word for word, and nothing goes to
// main as a message; typing in main's composer stays a message to main.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type PlanEntry, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "../tiles/SessionTile";
import { PlanPop } from "../tiles/Composer";
import { PlansWin } from "./PlansWin";
import { resetLaterForTest } from "./QueueView";
import { resetChatAsksForTest } from "./ChatAsks";
import { resetPlansForTest, setPlansForTest } from "./plans";
import { resetFolds } from "../nav/fold";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (init?.method === "POST") {
    posts.push({ url: String(url), body: JSON.parse(String(init.body)) });
    return new Response('{"sent":"step 4: you chose \\"Postgres\\""}', { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

// dund's record of the node (plansvc AskNodeStep; GET /plans): the main
// session's own, step 4, no owner, no live request.
const node = {
  id: "pa3",
  session: "d0",
  agent: "dun",
  sessionId: "d0",
  cwd: "/w/api",
  step: "4",
  stepTitle: "Which database?",
  goal: "Questions",
  kind: "choose",
  node: true,
  question: "Which database?",
  options: [{ label: "Postgres" }, { label: "SQLite" }],
  recommend: "Postgres",
  at: "2026-12-18T21:00:00Z",
};
// The plan entry dun acp sends for it (internal/acp convert.go).
const waiting: PlanEntry = { content: "Waiting on you: Which database?", status: "pending", priority: "high", _meta: { dun: { waitingOn: "you", step: "4" } } };
const plan: PlanEntry[] = [{ content: "Read the schema", status: "completed" }, { content: "Write the migration", status: "in_progress" }, waiting];

let host: HTMLDivElement;
let root: Root;
let reqs: string[];
const main = (): Session => ({
  ...applyNotes(newSession("d0", "dun", "/w/api", "hz"), [{ method: "session/update", params: { update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Added as step 4; going on with the migration." } } } }], 0),
  plan,
});

beforeEach(() => {
  posts = [];
  reqs = [];
  resetPlansForTest();
  resetLaterForTest();
  resetChatAsksForTest();
  resetFolds();
  const s = main();
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  store.setConnForTest("hz", "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: async (m: string) => {
      reqs.push(m);
      return m === "_dun/discuss" ? { agent: 0, started: false } : {};
    },
    notify: () => {},
  } as any);
  setPlansForTest("hz", { asks: [node] });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});

const btn = (sel: string, text: string) => [...host.querySelectorAll<HTMLButtonElement>(sel)].find((b) => b.textContent === text);
const type = (el: HTMLTextAreaElement, v: string) => {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, v);
  el.dispatchEvent(new Event("input", { bubbles: true }));
};

describe("a main agent's ask node", () => {
  it("is one quiet line in main's log where it was asked: no card, no form, nothing pinned over the log", () => {
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    const log = host.querySelector(".log")!;
    expect(host.querySelector(".plAsk, .choices, .plBar, .plOpts")).toBeNull();
    const lines = [...host.querySelectorAll(".askLine")];
    expect(lines.map((l) => l.textContent)).toEqual(["Asked you: Which database? · answer"]);
    expect(log.contains(lines[0])).toBe(true); // a row of the log
    // After the message it came with (the log is drawn newest first).
    const rows = [...log.children].map((c) => c.className);
    expect(rows.indexOf("msg askLine")).toBeLessThan(rows.indexOf("msg agent"));
    // The question is nowhere else in the window but its name in the
    // "In this chat" row (docs/product.md, Carl 2026-12-24: every resource
    // a chat waits on is listed there, and opens as a tab).
    const outside = [...host.querySelector(".pane.session")!.children].filter((c) => !c.contains(log) && !c.matches(".inChat"));
    expect(outside.map((c) => c.textContent).join(" ")).not.toContain("Which database?");
    expect(host.querySelector(".inChat .inChatItem")!.textContent).toBe("Which database?needs you");
    act(() => btn(".askLine button", "answer")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "hz\npa3", of: "hz/dun/d0" } });
  });

  it("is a step of the plan sheet that opens its item in Waiting on you; the sheet pins no question", () => {
    const s = store.get().sessions["hz/dun/d0"];
    act(() => root.render(<PlanPop s={s} count="1/3" label="Plan" />));
    act(() => host.querySelector<HTMLButtonElement>("button[aria-label=Plan]")!.click());
    const rows = [...host.querySelectorAll<HTMLLIElement>(".cPlan li")];
    expect(rows.map((li) => li.textContent)).toEqual(["✓Read the schema", "▸Write the migration", "○Waiting on you: Which database?answer"]);
    expect(rows[2].querySelector("button")!.className).toBe("cPlanGo wait"); // the person's row, marked and saying what it opens
    expect(rows[1].querySelector("button")).toBeNull(); // no sub-agent, not waiting on you: not a link
    expect(host.querySelector(".cPop")!.textContent).toBe("Plan · 1 of 3✓Read the schema▸Write the migration○Waiting on you: Which database?answer");
    act(() => rows[2].querySelector("button")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "hz\npa3", of: "hz/dun/d0" } });
    expect(host.querySelector(".cPop")).toBeNull();
    // An in-turn question (a session with no dund, an ask step's owner) is
    // not pinned there either: it is a line of the log, and the icon's dot.
    const asking = { ...s, ask: { method: "elicitation/create", rid: "1", answer: () => {}, params: { sessionId: "d0", message: "Which parser?", requestedSchema: { type: "object", properties: { answer: { type: "string", enum: ["A", "B"] } } } } } };
    act(() => root.render(<PlanPop s={asking} count="1/3" label="Plan" />));
    act(() => host.querySelector<HTMLButtonElement>("button[aria-label=Plan]")!.click());
    expect(host.querySelector(".cPop")!.textContent).not.toContain("Which parser?");
  });

  it("is answered in its item through /plans/answer, a choice or the person's words as typed; nothing goes to main as a message", async () => {
    await act(async () => root.render(<PlansWin view={{ queue: "hz\npa3", of: "hz/dun/d0" }} />));
    expect(host.querySelector(".plHead")!.textContent).toContain("Which database?");
    expect(btn(".plActs button", "Discuss")).toBeUndefined(); // the item's discussion is the pane's, beside it
    await act(async () => btn(".plOpt", "Postgres (Recommended)")!.click());
    await act(async () => btn(".plActs button", "Send")!.click());
    expect(posts).toEqual([{ url: expect.stringMatching(/plans\/answer$/), body: { id: "pa3", choice: "Postgres" } }]);
    expect(reqs.filter((m) => m === "session/prompt" || m === "_dun/steer")).toEqual([]);
    expect(store.get().sessions["hz/dun/d0"].queued).toEqual([]);

    // The person's own words: the answer word for word.
    act(() => root.unmount());
    root = createRoot(host);
    resetPlansForTest();
    setPlansForTest("hz", { asks: [node] });
    posts = [];
    await act(async () => root.render(<PlansWin view={{ queue: "hz\npa3", of: "hz/dun/d0" }} />));
    await act(async () => btn(".plOpt", "Other…")!.click());
    await act(async () => type(host.querySelector<HTMLTextAreaElement>(".plNote textarea")!, "Neither: keep it in memory until the beta"));
    await act(async () => btn(".plActs button", "Send")!.click());
    expect(posts.map((p) => p.body)).toEqual([{ id: "pa3", note: "Neither: keep it in memory until the beta" }]);
    expect(store.get().sessions["hz/dun/d0"].queued).toEqual([]);
  });

  it("leaves main's composer a message to main: typing there answers nothing", async () => {
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    const box = host.querySelector<HTMLTextAreaElement>("#p-hz\\/dun\\/d0")!;
    await act(async () => type(box, "Postgres"));
    expect(box.value).toBe("Postgres");
    await act(async () => host.querySelector<HTMLButtonElement>(".cSend")!.click());
    expect(posts).toEqual([]);
    expect(reqs).toContain("session/prompt"); // a message to main
    expect(host.querySelector(".askLine")!.textContent).toBe("Asked you: Which database? · answer"); // still open
  });
});
