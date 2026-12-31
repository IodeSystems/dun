// @vitest-environment happy-dom
// Asks off the chat (Carl 2026-12-18; plans/ChatAsks.tsx; docs/asks.md
// "Where an ask renders"): a session's chat shows no ask or proposal card,
// only a quiet line where each was made ("Asked you: … · open"), which
// keeps how it ended; its window has one link, "N waiting on you",
// counting its sub-agents' too; Waiting on you filters to that chat, Next
// and Later walk only those, "Show all N" clears it, "Back to the chat"
// and "open the chat" lead back. A tool's permission and a form the turn
// needs typed into stay in the chat.

import { fullAsks } from "./testfull";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "../tiles/SessionTile";
import { PlansWin } from "./PlansWin";
import { resetLaterForTest } from "./QueueView";
import { openCard, resetChatAsksForTest, toCard, WaitingLink } from "./ChatAsks";
import { markAnswered, resetPlansForTest, setPlansForTest } from "./plans";
import { isPersonAsk } from "../forms/form";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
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
// A model approval (harness modelgate.go) as internal/acp/elicit.go asks it.
const moveSchema = { type: "object", title: "dun asks", properties: { answer: { type: "string", title: "Choose one (recommended: Allow once)", enum: ["Allow once", "Allow for this session", "Deny"], default: "Allow once" }, other: { type: "string", title: "Other" } } };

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
    expect(isPersonAsk(moveSchema)).toBe(false);
    expect(isPersonAsk(undefined)).toBe(false);
  });
});

describe("the chat", () => {
  it("shows its open question as one line where it was asked; Answer opens its form there, marked: never the queue", () => {
    const s = applyNotes(sess("d0"), [{ method: "session/update", params: { update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Two ways to go." } } } }, asked("f1", "Which parser?", askSchema)], 0);
    hold({ ...s, ask: ask({ sessionId: "d0", message: "Which parser?", requestedSchema: askSchema }) });
    setPlansForTest("hz", { asks: [liveQ("d0")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".choices, .plAsk")).toBeNull(); // no form, no card
    expect(lines()).toEqual(["Asked you: Which parser?Answer"]);
    // Where it was asked: after the message before it (the log is drawn newest first).
    const log = [...host.querySelector(".log")!.children].map((c) => c.className);
    expect(log.indexOf("msg askLine")).toBeLessThan(log.indexOf("msg agent"));
    act(() => btn(".askLine button", "Answer").click());
    expect(store.get().wins).toEqual({}); // nothing in a chat sends the person to the index
    const card = host.querySelector(".askLine.askCardOpen")!;
    expect(card.classList.contains("askLineMark")).toBe(true);
    expect(card.querySelector(".askLineText")!.textContent).toBe("Asked you: Which parser?");
    expect(card.querySelector(".choices")).toBeTruthy(); // its form, at the line where it was asked
    expect(host.querySelectorAll(".choices")).toHaveLength(1);
  });

  it("its form in place answers the turn's own request", async () => {
    const said: any[] = [];
    const s = applyNotes(sess("d0"), [asked("f1", "Which parser?", askSchema)], 0);
    hold({ ...s, ask: { ...ask({ sessionId: "d0", message: "Which parser?", requestedSchema: askSchema }), answer: (r: any) => void said.push(r) } as any });
    setPlansForTest("hz", { asks: [liveQ("d0")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    act(() => btn(".askLine button", "Answer").click());
    await act(async () => choice("Generated")!.click());
    expect(said).toEqual([{ action: "accept", content: { answer: "Generated" } }]);
    expect(posts).toEqual([]); // the request, not the queue's route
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

  // Carl 2026-12-30: a model approval's line said "answer", which opened
  // Waiting on you with nothing to answer, then "no longer asked".
  it("shows an open model approval as a card in the chat; closed, its line says how it ended, with no link", () => {
    const s = applyNotes(sess("d0"), [asked("f1", "The main agent wants a sub-agent on big …", moveSchema)], 0);
    hold({ ...s, ask: ask({ sessionId: "d0", message: "The main agent wants a sub-agent on big …", requestedSchema: moveSchema }) });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    const opts = () => [...host.querySelectorAll<HTMLInputElement>(".ffAsk input[type=radio]")].map((i) => i.value);
    expect(opts()).toEqual(["Allow once", "Allow for this session", "Deny"]);
    expect(btn(".ffAsk .askButtons button", "Send").className).toBe("primary"); // the primary on the right
    expect(lines()).toEqual([]);
    act(() => hold(applyNotes(sess("d0"), [asked("f1", "The main agent wants a sub-agent on big …", moveSchema), { method: "_dunacp/form_done", params: { formId: "f1", action: "accept", content: { answer: "Deny" } } }], 0)));
    expect(opts()).toEqual([]);
    expect(host.querySelector(".askLine button, .formLog button.linkish")).toBeNull();
    expect(host.querySelector(".formLog")!.textContent).toContain("Deny");
  });

  it("has a line for each kept ask and sub-agent proposal, none for another session's; an answered one keeps its line", () => {
    hold(sess("d0"));
    setPlansForTest("hz", { asks: [row("k1", "d0"), proposal("p2", "d0.2"), row("x9", "d9")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".plAsk")).toBeNull();
    expect(lines().sort()).toEqual(["Asked you: Which error format?Answer", "Sub-agent 2 proposed: Approve PR #41 for mergeReview"]);
    act(() => btn(".askLine button", "Answer").click()); // the condensed card's act: the ask in full (docs/asks.md increment a)
    expect(fullAsks(store.get())).toEqual(["hz\nk1"]);
    act(() => markAnswered("hz", "k1"));
    act(() => setPlansForTest("hz", { asks: [proposal("p2", "d0.2"), row("x9", "d9")] }));
    expect(lines()).toContain("Asked you: Which error format? · answered");
  });
});

describe("the window's link", () => {
  it("counts the session's own and every sub-agent's open items, not another session's; opens the first, never the queue; hidden at 0", () => {
    hold(sess("d0"));
    setPlansForTest("hz", {
      plans: [{ session: "dd0", agent: "dun", sessionId: "d0", cwd: "/w/api", goal: "Write the parser", steps: [] }], // its plan's dund id: dd0
      asks: [row("k1", "d0"), proposal("p2", "d0.2"), row("g3", "dd0.4"), row("x9", "d9"), liveQ("d0")],
      askSteps: [{ id: "step:p#5", plan: "p", step: "5", title: "Name the flag", owner: "d0.3", state: "stopped", blocks: 1, parent: { agent: "dun", sessionId: "d0", cwd: "/w/api" } }],
    });
    act(() => root.render(<WaitingLink skey="hz/dun/d0" />));
    expect(host.textContent).toBe("5 waiting on you");
    act(() => host.querySelector<HTMLButtonElement>(".waitLink")!.click());
    expect((store.get().wins[store.PLANS_WIN] as any)?.view?.queue).toBeUndefined();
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

  it("leads back: Back to the chat brings the session's window up, the queue never full screen; open the chat opens a sub-agent's", () => {
    hold(sess("d0"), sess("d0.2"));
    plans();
    act(() => store.openQueue("hz\np2", "new", "hz/dun/d0"));
    view((store.get().wins[store.PLANS_WIN] as any).view);
    expect(store.get().layout.zoom).toBeNull();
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

// Carl's first desk round (2026-12-19, ux/scenarios/desk-asks.md): when
// main asks with `dunctl ask`, the call is the question's line, there at
// once; dund's notice of the answer is one quiet line of what was decided;
// the rename nudge's turn and dun's turn-end account are not drawn; two
// turns' texts are two messages.
describe("a dunctl ask in the chat", () => {
  const cmd = `dunctl ask "Which greeting should Friday's release print?" --tldr "greet prints hello" --option "Keep it as it is" --pros "none" --option "Shorten it" --recommend "Keep it as it is" --why "release day"`;
  const upd = (u: object) => ({ method: "session/update", params: { update: u } });
  const call = (status: string, exit = 0) => [
    upd({ sessionUpdate: "tool_call", toolCallId: "c1", title: "bash: dunctl ask …", kind: "execute", status: "pending", rawInput: { command: cmd } }),
    upd({ sessionUpdate: "tool_call_update", toolCallId: "c1", status, rawOutput: { exitCode: exit } }),
  ];
  const said = (t: string, mid?: string, meta?: object) => upd({ sessionUpdate: "agent_message_chunk", ...(mid ? { messageId: mid } : {}), content: { type: "text", text: t, ...(meta ? { _meta: meta } : {}) } });
  const notice = upd({
    sessionUpdate: "user_message_chunk",
    content: { type: "text", text: `[dun] step 1 ("Which greeting should Friday's release print?") answered by you\nyou chose "Keep it as it is".\nStep 1, your question, is done with the answer: the answer is the person's, as given: decide what follows from it.` },
  });

  it("parses the question from the call, and only from a dunctl ask that ran", async () => {
    const { askOfCall } = await import("./ChatAsks");
    const t = (command: string, more: object = {}) => ({ kind: "execute", rawInput: { command }, status: "completed", ...more }) as any;
    expect(askOfCall(t(cmd))).toBe("Which greeting should Friday's release print?");
    expect(askOfCall(t(`cd /w && dunctl ask 'Ship it?' --option yes`))).toBe("Ship it?");
    expect(askOfCall(t(`dunctl ask "Say \\"hi\\"?"`))).toBe('Say "hi"?');
    expect(askOfCall(t(cmd, { status: "pending" }))).toBeUndefined();
    expect(askOfCall(t(cmd, { exit: 2 }))).toBeUndefined(); // refused: its card says why
    expect(askOfCall(t("echo dunctl"))).toBeUndefined();
    expect(askOfCall(t("dunctl ask --help"))).toBeUndefined();
  });

  it("draws the call as its question's line at once, Reading… until its ask is listed, then Answer opening it; then answered, with what was chosen", () => {
    let s = applyNotes(sess("d0"), [upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: "Get greet ready" } }), ...call("completed"), said("I have asked you.", "m.1"), said("\n\nWaiting on you:\n- Which greeting…: waiting on the person's answer", "m.1.end", { "dun/turnNote": true })], 0);
    hold(s);
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual(["Asked you: Which greeting should Friday's release print? · Reading…"]); // before the plan is read: no act, never the queue
    expect(host.querySelector(".askLine button")).toBeNull();
    expect(host.querySelector(".tool, .trunBlock")).toBeNull(); // no RUN bash: dunctl ask …
    expect(host.textContent).not.toContain("waiting on the person's answer"); // the turn's end note is the desk's own lines
    act(() => setPlansForTest("hz", { asks: [row("a1", "d0", { question: "Which greeting should Friday's release print?" })] }));
    expect(lines()).toEqual(["Asked you: Which greeting should Friday's release print?Answer"]);
    act(() => btn(".askLine button", "Answer").click());
    expect(fullAsks(store.get())).toEqual(["hz\na1"]);
    act(() => setPlansForTest("hz", { asks: [] }));
    s = applyNotes(s, [notice, said("You chose to keep it. greet is ready.", "m.2"), said("Noted: nothing else is waiting.", "m.3")], 0);
    act(() => hold(s));
    expect(lines()).toEqual(['Asked you: Which greeting should Friday\'s release print? · you chose "Keep it as it is"']);
    expect(host.querySelector(".msg.auto")).toBeNull(); // the notice is the model's: the line says the answer
    expect(host.textContent).not.toContain("decide what follows");
    expect([...host.querySelectorAll(".msg.agent")].map((m) => m.textContent).reverse()).toEqual(["I have asked you.", "You chose to keep it. greet is ready.", "Noted: nothing else is waiting."]);
  });

  it("does not draw the plan's own line for the step again", () => {
    const s = applyNotes(sess("d0"), [...call("completed")], 0);
    hold(s);
    setPlansForTest("hz", { asks: [row("a1", "d0", { question: "Which greeting should Friday's release print?" })] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual(["Asked you: Which greeting should Friday's release print?Answer"]);
    act(() => btn(".askLine button", "Answer").click());
    expect(fullAsks(store.get())).toEqual(["hz\na1"]); // the ask in full
  });

  it("draws a dunctl propose as its proposal's line; one sent back and made again: each call its own outcome", async () => {
    const { proposeOfCall } = await import("./ChatAsks");
    const use = "the release note for Friday, saved as release-note.md";
    const pcmd = (text: string) => `dunctl propose --name "release-note.md" --text "${text}" --use "${use}" --why "the team reads it"`;
    expect(proposeOfCall({ kind: "execute", rawInput: { command: pcmd("x") }, status: "completed" } as any)).toBe(use);
    expect(proposeOfCall({ kind: "execute", rawInput: { command: "dunctl propose --help" }, status: "completed" } as any)).toBeUndefined();
    const prop = (id: string, text: string) => [
      upd({ sessionUpdate: "tool_call", toolCallId: id, title: "Proposed: …", kind: "execute", status: "pending", rawInput: { command: pcmd(text) } }),
      upd({ sessionUpdate: "tool_call_update", toolCallId: id, status: "completed", rawOutput: { exitCode: 0 } }),
    ];
    const back = upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: `[dun] step 1 ("${use}") rejected by you\nyou rejected proposal pa1 (${use}): say it is a quiet release.\nrevise it as asked` } });
    let s = applyNotes(sess("d0"), [upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: "Write the release note" } }), ...prop("p1", "greet 1.1"), said("I put it to you.", "m.1")], 0);
    hold(s);
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual([`Proposed: ${use} · Reading…`]); // not listed yet: no act
    expect(host.querySelector(".tool, .trunBlock")).toBeNull(); // no RUN bash: dunctl propose …
    s = applyNotes(s, [back, ...prop("p2", "greet 1.1: a quiet release"), said("I revised it.", "m.2")], 0);
    act(() => hold(s));
    expect(lines().reverse()).toEqual([`Proposed: ${use} · you sent it back: say it is a quiet release`, `Proposed: ${use} · Reading…`]); // the log is newest first
    const ok = upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: `[dun] step 2 ("${use}") approved by you\nyou approved proposal pa2 (${use}): text release-note.md.` } });
    act(() => hold(applyNotes(s, [ok], 0)));
    expect(lines().reverse()).toEqual([`Proposed: ${use} · you sent it back: say it is a quiet release`, `Proposed: ${use} · you approved it`]);
  });

  it("reads the plans again for a call that may change them: dunctl, a write to the plan", async () => {
    const { changesPlans } = await import("./ChatAsks");
    const t = (rawInput: object, more: object = {}) => ({ kind: "execute", rawInput, status: "completed", ...more }) as any;
    expect(changesPlans(t({ command: "dunctl plan import - <<'EOF'\n# Plan: x\nEOF" }))).toBe(true);
    expect(changesPlans(t({ command: "cd /w && dunctl agent run --step 1" }))).toBe(true);
    expect(changesPlans(t({ path: "$DUN_PLAN", section: "1" }))).toBe(true);
    expect(changesPlans(t({ path: "/home/sam/.dun/acp/s/plan.md" }))).toBe(true);
    expect(changesPlans(t({ command: "go test ./..." }))).toBe(false);
    expect(changesPlans(t({ command: "dunctl plan show" }, { status: "pending" }))).toBe(false);
  });

  it("says how a plan's own ask ended (one an import made, with no call), from its notice", () => {
    const q = "Which version should Friday's release be?";
    let s = applyNotes(sess("d0"), [upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: "Plan Friday's release" } }), said("Step 3 waits on you.", "m.1")], 0);
    hold(s);
    setPlansForTest("hz", { asks: [row("a3", "d0", { question: q })] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toHaveLength(1);
    expect(lines()[0]).toContain(q);
    expect(lines()[0]).toMatch(/(Review|Answer)$/); // waiting: its act
    act(() => setPlansForTest("hz", { asks: [] })); // answered: gone from the queue
    s = applyNotes(s, [upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: `[dun] step 3 (${JSON.stringify(q)}) answered by you\nyou chose "v1.1.0".` } })], 0);
    act(() => hold(s));
    expect(lines()[0]).toContain('· you chose "v1.1.0"');
  });

  it("keeps a refused call's card", () => {
    hold(applyNotes(sess("d0"), [...call("failed", 2)], 0));
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual([]);
    expect(host.querySelector(".tool, .trunBlock")).not.toBeNull();
  });

  it("shows nothing of the rename nudge's turn", () => {
    const s = applyNotes(sess("d0"), [said("Done.", "m.1"), upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: "[dun-acp] Not from the person: name this session", _meta: { "dunacp/nudge": { kind: "rename" } } } }), said("Friday release", "m.2"), { method: "_dunacp/prompt_done", params: {} }], 0);
    hold(s);
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(host.querySelector(".log")!.textContent).not.toContain("name this session");
    expect(host.querySelector(".log")!.textContent).not.toContain("Friday release");
    expect(host.querySelector(".log")!.textContent).toContain("Done.");
  });

  it("names the session, not the agent, in the composer", () => {
    hold({ ...sess("d1"), cwd: "/home/sam/greet", title: "Friday release prep work" });
    act(() => root.render(<SessionTile skey="hz/dun/d1" />));
    expect(host.querySelector("textarea")!.getAttribute("placeholder")).toBe("Message greet · Friday release prep…");
    expect(host.querySelector("label.sr")!.textContent).toBe("Message greet · Friday release prep");
  });
});

describe("dund's other notices in the chat", () => {
  it("are one quiet line without their tag", async () => {
    const { autoTrace } = await import("./askcall");
    expect(autoTrace("[dun] plan step 3: changed by dun\nthe body")).toBe("plan step 3: changed by dun");
    expect(autoTrace('[dun] step 1 ("Q") rejected by you\nyou rejected proposal pa1 (post it): too long.')).toBe("You rejected proposal pa1 (post it): too long.");
  });
});

describe("a sub-agent's chat", () => {
  it("folds its brief, its parent's words, to one line, and a discussion's composer asks about the item", () => {
    const brief = { method: "session/update", params: { update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "Discuss one item with the person: your parent's question, step 1 of its plan." } } } };
    hold(sess("d0"), applyNotes(sess("d0.1"), [brief], 0));
    act(() => root.render(<SessionTile skey="hz/dun/d0.1" />));
    const d = host.querySelector("details.brief")!;
    expect(d.querySelector("summary")!.textContent).toBe("What Write the parser asked it to do");
    expect(d.hasAttribute("open")).toBe(false); // nothing opens by itself
    expect(host.querySelector(".msg.user")).toBeNull(); // not the person's bubble
    act(() => root.unmount());
    root = createRoot(host);
    act(() => root.render(<SessionTile skey="hz/dun/d0.1" discussion />));
    expect(host.querySelector("textarea")!.getAttribute("placeholder")).toBe("Ask about this item…");
    expect(host.querySelector(".subOf")).toBeNull(); // the discussion's own head says whose it is
  });
});

// docs/asks.md "Where an ask renders", increment a: the condensed card.
// Carl 2026-12-30: "Asked you: The main agent wants a sub-agent on
// google/gemini-4-neon on openrouter, which dun cannot show the move costs
// no more (~d… · no longer asked (answered elsewhere, or the turn ended)",
// which still offered answer, and answer opened a second tab of the chat.
describe("the condensed card (Carl's gemini case)", () => {
  const q = "The main agent wants a sub-agent on google/gemini-4-neon on openrouter, which dun cannot show the move costs no more (~d9 a day)";
  const done = (formId: string) => ({ method: "_dunacp/form_done", params: { formId, action: "withdrawn" } });
  const acts = () => [...host.querySelectorAll(".askLineAct")].map((b) => b.textContent);
  const shown = "Asked you: The main agent wants a sub-agent on google/gemini-4-neon on openrouter, which dun cannot show the move costs no more (~d…"; // Carl's line, cut as he saw it

  it("withdrawn with no one's answer: one quiet line, the turn ended, no act", () => {
    hold(applyNotes(sess("d0"), [asked("f1", q, askSchema), done("f1")], 0));
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual([shown + " · the turn ended"]);
    expect(acts()).toEqual([]);
    expect(host.querySelector(".askLine button")).toBeNull(); // nothing to open: no record
  });

  it("withdrawn because it was answered elsewhere: who answered, and what", () => {
    hold(applyNotes(sess("d0"), [asked("f1", q, askSchema), done("f1")], 0));
    setPlansForTest("hz", { asks: [], closed: [row("a1", "d0", { question: q, status: "answered", answer: { by: "", at: "2026-12-30T10:00:00Z", words: "yes, gemini" } })] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual([shown + " · you answered: yes, gemini"]);
    expect(acts()).toEqual([]);
  });

  it("asked again (its open request): one card, open, Answer on the right; never a chat tab", () => {
    const s = applyNotes(sess("d0"), [asked("f1", q, askSchema), done("f1"), asked("f2", q, askSchema)], 0);
    hold({ ...s, ask: ask({ sessionId: "d0", message: q, requestedSchema: askSchema }) });
    setPlansForTest("hz", { asks: [{ ...liveQ("d0"), question: q }] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(lines()).toEqual([shown + "Answer"]);
    expect(host.querySelector(".askLine")!.lastElementChild!.textContent).toBe("Answer"); // the act at the right
    const tabs = () => Object.values(store.get().wins).filter((w: any) => w.kind === "session").length;
    const before = tabs();
    act(() => btn(".askLine button", "Answer").click());
    expect(tabs()).toBe(before); // no second tab of the chat
    expect(host.querySelector(".askCardOpen .choices")).toBeTruthy(); // answered in place
  });

  it("a kept proposal: Review on the right, and its text expands it in full", () => {
    hold(sess("d0"));
    setPlansForTest("hz", { asks: [proposal("p1", "d0")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(acts()).toEqual(["Review"]);
    act(() => host.querySelector<HTMLButtonElement>(".askLineGo")!.click());
    expect(Object.values(store.get().wins).find((w) => w.kind === "artifact")).toMatchObject({ host: "hz", ask: "p1", of: "hz/dun/d0" }); // the Full Ask View, beside the chat that asked
  });
});

// docs/asks.md increment c: the title bar's jump finds the chat's own log and its open card.
describe("the title bar's jump in the chat", () => {
  it("finds this chat's log and its open card, not a discussion's", () => {
    hold(sess("d0"));
    setPlansForTest("hz", { asks: [proposal("p1", "d0")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(toCard("hz/dun/d0")).toBe(true);
    expect(host.querySelector(".askLine.askLineMark")!.textContent).toContain("Approve PR #41 for merge");
    expect(toCard("hz/dun/d9")).toBe(false);
  });
});

// docs/asks.md increment e: the index opens the card in the chat that asked.
describe("the index opens the card", () => {
  it("the live question: its chat opened, scrolled to its card, its form in place; never the queue", () => {
    const s = applyNotes(sess("d0"), [asked("f1", "Which parser?", askSchema)], 0);
    hold({ ...s, ask: ask({ sessionId: "d0", message: "Which parser?", requestedSchema: askSchema }) });
    setPlansForTest("hz", { asks: [liveQ("d0")] });
    act(() => openCard("hz\nlive:dun:g1"));
    expect(Object.values(store.get().wins).map((w: any) => w.kind + ":" + (w.sessionId ?? ""))).toEqual(["session:d0"]);
    act(() => root.render(<SessionTile skey="hz/dun/d0" />)); // its window draws the chat
    const card = host.querySelector(".askLine.askCardOpen")!;
    expect(card.classList.contains("askLineMark")).toBe(true);
    expect(card.querySelector(".choices")).toBeTruthy();
    expect(store.get().wins[store.PLANS_WIN]).toBeUndefined();
  });

  it("a kept ask: its chat and its Full Ask View beside; its card marked once drawn, not opened twice", () => {
    hold(sess("d0"));
    setPlansForTest("hz", { asks: [row("k1", "d0")] });
    act(() => openCard("hz\nk1"));
    act(() => root.render(<SessionTile skey="hz/dun/d0" />));
    expect(fullAsks(store.get())).toEqual(["hz\nk1"]);
    expect(host.querySelector('.askLine[data-ask="hz\nk1"]')!.classList.contains("askLineMark")).toBe(true);
    expect(Object.values(store.get().wins).filter((w) => w.kind === "artifact")).toHaveLength(1);
  });

  it("the phone: the Full Ask View takes the screen; back in the chat its card is marked", () => {
    hold(sess("d0"));
    store.set({ phone: true });
    setPlansForTest("hz", { asks: [row("k1", "d0")] });
    act(() => root.render(<SessionTile skey="hz/dun/d0" />)); // the chat is the screen
    act(() => {
      openCard("hz\nk1");
      root.render(<div />); // the Full Ask View is the screen now: the chat is not drawn
    });
    expect(fullAsks(store.get())).toEqual(["hz\nk1"]);
    act(() => root.render(<SessionTile skey="hz/dun/d0" />)); // Back: the chat is drawn again
    expect(host.querySelector('.askLine[data-ask="hz\nk1"]')!.classList.contains("askLineMark")).toBe(true);
    store.set({ phone: false });
  });

  it("an item no listing has: the queue at it, the one place that knows it", () => {
    act(() => openCard("hz\nnope"));
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "hz\nnope" } });
  });
});

