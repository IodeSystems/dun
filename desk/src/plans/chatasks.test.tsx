// @vitest-environment happy-dom
// Asks off the chat (Carl 2026-12-18; plans/ChatAsks.tsx; docs/asks.md
// "Where an ask renders"): a session's chat shows no ask or proposal card,
// only a quiet line where each was made ("Asked you: … · open"), which
// keeps how it ended; its window has one link, "N waiting on you",
// counting its sub-agents' too; Waiting on you filters to that chat, Next
// and Later walk only those, "Show all N" clears it, "Back to the chat"
// and "open the chat" lead back. A tool's permission and a form the turn
// needs typed into stay in the chat.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "../tiles/SessionTile";
import { PlansWin } from "./PlansWin";
import { resetLaterForTest } from "./QueueView";
import { resetChatAsksForTest, WaitingLink } from "./ChatAsks";
import { markAnswered, resetPlansForTest, setPlansForTest } from "./plans";
import { isPersonAsk } from "../forms/form";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (init?.method === "POST") {
    posts.push({ url: String(url), body: JSON.parse(String(init.body)) });
    return new Response('{"sent":"answered"}', { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

// dun's question as its form (internal/acp/elicit.go): an "answer" choice and the custom answer.
const askSchema = {
  type: "object",
  title: "dun asks",
  properties: {
    answer: { type: "string", title: "Choose one", enum: ["Hand-written", "Generated"] },
    other: { type: "string", title: "Other", _meta: { _askUserQuestionCustomAnswer: true } },
  },
};
// /login's form (internal/acp/form.go): fields, a secret.
const loginSchema = { type: "object", title: "dun asks", properties: { url: { type: "string", title: "Address" }, key: { type: "string", title: "API key", _meta: { secret: true } } } };
// The file-access question (internal/acp/elicit.go allowRequest).
const allowSchema = { type: "object", title: "dun asks", properties: { answer: { type: "string", title: "Allow", enum: ["yes, this session", "yes, this project", "yes, everywhere (every project)", "no"] } } };

const row = (id: string, sessionId: string, more: object = {}) => ({
  id,
  session: sessionId,
  agent: "dun",
  sessionId,
  cwd: "/w/api",
  step: "3",
  stepTitle: "Error format",
  goal: "Write the parser",
  kind: "choose",
  question: "Which error format?",
  options: [{ label: "A" }, { label: "B" }],
  at: "2026-12-18T10:00:00Z",
  ...more,
});
const proposal = (id: string, sessionId: string) =>
  row(id, sessionId, { kind: "approve", question: "Approve PR #41 for merge", use: "merge", artifacts: [{ label: "PR #41", link: "https://example.com/pr/41" }], at: "2026-12-18T10:01:00Z" });
const liveQ = (sessionId: string) =>
  row("live:dun:g1", sessionId, { step: undefined, kind: "clarify", question: "Which parser?", live: { method: "elicitation/create", params: { sessionId, message: "Which parser?", requestedSchema: askSchema } } });

let host: HTMLDivElement;
let root: Root;
const sess = (id: string, more: Partial<Session> = {}): Session => ({ ...applyNotes(newSession(id, "dun", "/w/api", "hz"), [], 0), title: id === "d0" ? "Write the parser" : undefined, ...more });
const hold = (...ss: Session[]) => store.set((st) => ({ sessions: { ...st.sessions, ...Object.fromEntries(ss.map((s) => [s.key, s])) } }));

beforeEach(() => {
  posts = [];
  resetPlansForTest();
  resetLaterForTest();
  resetChatAsksForTest();
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const lines = () => [...host.querySelectorAll(".askLine")].map((l) => l.textContent);
const btn = (sel: string, text: string) => [...host.querySelectorAll<HTMLButtonElement>(sel)].find((b) => b.textContent === text)!;
const asked = (formId: string, message: string, schema: object) => ({ method: "_dunacp/form", params: { formId, message, requestedSchema: schema } });
const ask = (params: object, rid = "1") => ({ method: "elicitation/create", params, rid, answer: () => {} });
const choice = (text: string) => [...host.querySelectorAll<HTMLButtonElement>(".chRow")].find((b) => b.querySelector(".chLabel")?.textContent === text);

describe("which forms are the person's question", () => {
  it("dun's question is; a form the turn needs (a key) and the file-access question are not", () => {
    expect(isPersonAsk(askSchema)).toBe(true);
    expect(isPersonAsk({ properties: { answer: { type: "string" } } })).toBe(true); // a question with no options
    expect(isPersonAsk(loginSchema)).toBe(false);
    expect(isPersonAsk(allowSchema)).toBe(false);
    expect(isPersonAsk(undefined)).toBe(false);
  });
});

describe("the chat", () => {
  it("shows no card for its open question: one line where it was asked, open leading to the queue at it, filtered to this chat", () => {
    const s = applyNotes(sess("d0"), [{ method: "session/update", params: { update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Two ways to go." } } } }, asked("f1", "Which parser?", askSchema)], 0);
    hold({ ...s, ask: ask({ sessionId: "d0", message: "Which parser?", requestedSchema: askSchema }) });
    setPlansForTest("hz", { asks: [liveQ("d0")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".choices, .plAsk")).toBeNull(); // no form, no card
    expect(lines()).toEqual(["Asked you: Which parser? · open"]);
    // Where it was asked: after the message before it (the log is drawn newest first).
    const log = [...host.querySelector(".log")!.children].map((c) => c.className);
    expect(log.indexOf("msg askLine")).toBeLessThan(log.indexOf("msg agent"));
    act(() => btn(".askLine button", "open").click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "hz\nlive:dun:g1", of: "hz/dun/d0" } });
    expect(store.get().layout.zoom).toBe(store.PLANS_WIN);
  });

  it("keeps the line of an answered question, with what was picked or said", () => {
    const s = applyNotes(
      sess("d0"),
      [
        asked("f1", "Which parser?", askSchema),
        { method: "_dunacp/form_done", params: { formId: "f1", action: "accept", content: { answer: "Generated" } } },
        asked("f2", "Ship it?", askSchema),
        { method: "_dunacp/form_done", params: { formId: "f2", action: "accept", content: { other: "after the review" } } },
        asked("f3", "Skip me?", askSchema),
        { method: "_dunacp/form_done", params: { formId: "f3", action: "decline" } },
      ],
      0,
    );
    hold(s);
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines().reverse()).toEqual(["Asked you: Which parser? · you picked Generated", "Asked you: Ship it? · you answered: after the review", "Asked you: Skip me? · skipped"]);
  });

  it("keeps a form the turn needs, the file-access question and a tool's permission as cards in the chat", () => {
    hold({ ...sess("d0"), ask: ask({ sessionId: "d0", message: "Your API key", requestedSchema: loginSchema }) });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector("input[type=password]")).toBeTruthy();
    expect(lines()).toEqual([]);
    act(() => hold({ ...sess("d0"), ask: ask({ sessionId: "d0", message: "Read ~/notes?", requestedSchema: allowSchema }, "2") }));
    expect(choice("yes, this session")).toBeTruthy();
    act(() => hold({ ...sess("d0"), ask: { method: "session/request_permission", rid: "2", answer: () => {}, params: { sessionId: "d0", toolCall: { title: "Run rm -rf build" }, options: [{ optionId: "a", name: "Allow", kind: "allow_once" }] } } }));
    expect(host.querySelector(".chQ")!.textContent).toBe("Run rm -rf build");
    expect(lines()).toEqual([]);
  });

  it("has a line for each kept ask and sub-agent proposal, none for another session's; an answered one keeps its line", () => {
    hold(sess("d0"));
    setPlansForTest("hz", { asks: [row("k1", "d0"), proposal("p2", "d0.2"), row("x9", "d9")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".plAsk")).toBeNull();
    expect(lines().sort()).toEqual(["Asked you: Which error format? · open", "Sub-agent 2 proposed: Approve PR #41 for merge · open"]);
    act(() => btn(".askLine button", "open").click()); // the newest first: the proposal
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { of: "hz/dun/d0" } });
    act(() => markAnswered("hz", "k1"));
    act(() => setPlansForTest("hz", { asks: [proposal("p2", "d0.2"), row("x9", "d9")] }));
    expect(lines()).toContain("Asked you: Which error format? · answered");
  });
});

describe("the window's link", () => {
  it("counts the session's own and every sub-agent's open items, not another session's; hidden at 0", () => {
    hold(sess("d0"));
    setPlansForTest("hz", {
      plans: [{ session: "dd0", agent: "dun", sessionId: "d0", cwd: "/w/api", goal: "Write the parser", steps: [] }], // its plan's dund id: dd0
      asks: [row("k1", "d0"), proposal("p2", "d0.2"), row("g3", "dd0.2.1"), row("x9", "d9"), liveQ("d0")],
      askSteps: [{ id: "step:p#5", plan: "p", step: "5", title: "Name the flag", owner: "d0.3", state: "stopped", blocks: 1, parent: { agent: "dun", sessionId: "d0", cwd: "/w/api" } }],
    });
    act(() => root.render(<WaitingLink skey="hz/dun/d0" />));
    expect(host.textContent).toBe("5 waiting on you");
    act(() => host.querySelector<HTMLButtonElement>(".waitLink")!.click());
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "", of: "hz/dun/d0" } });
    act(() => root.render(<WaitingLink skey="hz/dun/d9" />));
    expect(host.textContent).toBe("1 waiting on you");
    act(() => root.render(<WaitingLink skey="hz/dun/d5" />));
    expect(host.querySelector(".waitLink")).toBeNull();
  });
});

describe("Waiting on you, filtered to a chat", () => {
  const plans = () =>
    setPlansForTest("hz", { asks: [row("k1", "d0", { blocks: 2 }), proposal("p2", "d0.2"), row("x9", "d9", { blocks: 5 }), row("x8", "d8", { blocks: 4 })] });
  const view = (v: object) => act(() => root.render(<PlansWin view={v as any} />));
  const pos = () => host.querySelector(".plQPos")!.textContent;
  const head = () => host.querySelector(".plHead")!.textContent;

  it("shows only that chat's and its sub-agents' items; Next and Later walk those; Show all clears it", () => {
    hold(sess("d0"), sess("d0.2"));
    plans();
    view({ queue: "", of: "hz/dun/d0" });
    expect(host.querySelector(".plQOfName")!.textContent).toBe("Write the parser, and its sub-agents");
    expect(btn(".plQOf button", "Show all 4")).toBeTruthy();
    expect(pos()).toBe("1 of 2");
    const seen = [head()];
    act(() => btn(".plQBar button", "Next").click());
    seen.push(head());
    act(() => btn(".plQBar button", "Next").click());
    seen.push(head());
    expect(seen).toEqual(["api asks: Which error format?", "api proposes: Approve PR #41 for merge", "api asks: Which error format?"]);
    act(() => btn(".plQBar button", "Later").click());
    expect(head()).toBe("api proposes: Approve PR #41 for merge");
    act(() => btn(".plQOf button", "Show all 4").click());
    const w = store.get().wins[store.PLANS_WIN] as any;
    expect(w.view).toEqual({ queue: "hz\np2" }); // at the same item, no filter
    view(w.view);
    expect(host.querySelector(".plQOf")).toBeNull();
    expect(pos()).toMatch(/ of 4$/);
  });

  it("opens at the item an open line names, and the filter stays as the queue moves on", () => {
    hold(sess("d0"), sess("d0.2"));
    plans();
    act(() => store.openQueue("hz\np2", "new", "hz/dun/d0"));
    view((store.get().wins[store.PLANS_WIN] as any).view);
    expect(head()).toBe("api proposes: Approve PR #41 for merge");
    act(() => btn(".plQBar button", "Next").click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ queue: "hz\nk1", of: "hz/dun/d0" });
  });

  it("leads back: Back to the chat brings the session's window up, the queue no longer full screen; open the chat opens a sub-agent's", () => {
    hold(sess("d0"), sess("d0.2"));
    plans();
    act(() => store.openQueue("hz\np2", "new", "hz/dun/d0"));
    view((store.get().wins[store.PLANS_WIN] as any).view);
    expect(store.get().layout.zoom).toBe(store.PLANS_WIN);
    act(() => btn(".plQBar button", "open the chat").click()); // the proposal's: sub-agent 2's chat
    expect(store.get().layout.zoom).toBeNull();
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "d0.2")).toBe(true);
    act(() => store.openQueue("hz\nk1", "new", "hz/dun/d0"));
    view((store.get().wins[store.PLANS_WIN] as any).view);
    expect([...host.querySelectorAll(".plQBar button")].map((b) => b.textContent)).not.toContain("open the chat"); // its own: Back to the chat is it
    act(() => btn(".plQOf button", "Back to the chat").click());
    expect(store.get().layout.zoom).toBeNull();
    const w = Object.values(store.get().wins).find((x) => x.kind === "session" && x.sessionId === "d0")!;
    expect(store.get().layout.focus && wm.leafOf(store.get().layout, w.id)).toBeTruthy();
  });

  it("answers the turn from the queue: the open question's form is the item's, answered through the gateway", async () => {
    hold({ ...sess("d0"), ask: ask({ sessionId: "d0", message: "Which parser?", requestedSchema: askSchema }) });
    setPlansForTest("hz", { asks: [liveQ("d0")] });
    act(() => store.openQueue("hz\nlive:dun:g1", "new", "hz/dun/d0"));
    view((store.get().wins[store.PLANS_WIN] as any).view);
    await act(async () => choice("Generated")!.click());
    expect(posts.at(-1)).toMatchObject({ body: { id: "live:dun:g1", result: { action: "accept", content: { answer: "Generated" } } } });
    expect(posts.at(-1)!.url).toMatch(/plans\/answer$/);
  });

  it("says when nothing of the chat's waits, with Show all", () => {
    hold(sess("d0"));
    setPlansForTest("hz", { asks: [row("x9", "d9")] });
    view({ queue: "", of: "hz/dun/d0" });
    expect(host.querySelector(".plSaid")!.textContent).toBe("Nothing of this chat's waits on you.");
    expect(btn(".plQOf button", "Show all 1")).toBeTruthy();
  });
});
