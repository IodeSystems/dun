import { describe, expect, it } from "vitest";
import { blocksOf, held, merged, preview, route, steerCaps, steeredNotes, withState, without, type Queued } from "./queue";
import { applyNotes, applyUpdate, newSession, queuedItem, queuedMeta, type Note } from "./session";

const text = (t: string) => ({ type: "text", text: t });
const img = { type: "image", mimeType: "image/png", data: "x" };
const q = (id: string, t: string, state: Queued["state"] = "queued", atts: any[] = []): Queued => ({ id, text: t, atts, state });

describe("queue", () => {
  it("routes: a prompt when idle, steering in a turn, held when it cannot go in", () => {
    expect(route(false, undefined, [img])).toEqual({ how: "prompt" });
    expect(route(true, undefined, [])).toEqual({ how: "steer" });
    expect(route(true, true, [text("a")])).toEqual({ how: "steer" });
    expect(route(true, undefined, [img])).toEqual({ how: "queue", why: "image" });
    expect(route(true, false, [])).toEqual({ how: "queue", why: "refused" });
    expect(route(true, undefined, [], true)).toEqual({ how: "queue", why: "stopping" });
  });

  it("merges held messages into one prompt: texts apart, attachments after", () => {
    const m = merged([q("1", "first"), q("2", "  "), q("3", "third\n", "queued", [img])]);
    expect(m).toEqual({ text: "first\n\nthird", atts: [img] });
    expect(blocksOf(m.text, m.atts)).toEqual([text("first\n\nthird"), img]);
    expect(blocksOf(" ", [])).toEqual([]);
  });

  it("keeps state per message", () => {
    const qs = [q("1", "a", "steered"), q("2", "b"), q("3", "c", "sending")];
    expect(held(qs).map((x) => x.id)).toEqual(["2"]);
    expect(held(withState(qs, "1", "queued")).map((x) => x.id)).toEqual(["1", "2"]);
    expect(without(qs, "2").map((x) => x.id)).toEqual(["1", "3"]);
    expect(preview(q("1", "line one\nline two", "queued", [img, img]))).toBe("line one · 📎 2");
  });

  it("reads the agent's steering capabilities", () => {
    expect(steerCaps({ agentCapabilities: { _meta: { "dun/steering": { notifications: true, unsteer: true } } } })).toEqual({ notifications: true, unsteer: true });
    expect(steerCaps({ agentCapabilities: {} })).toEqual({ notifications: false, unsteer: false });
    expect(steerCaps(null)).toEqual({ notifications: false, unsteer: false });
  });

  it("a delivered message leaves the queue and lands in the log, marked", () => {
    let s = { ...newSession("s", "dun", "/w"), queued: [q("q1", "go left", "steered"), q("q2", "later")] };
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("fix it") });
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("on it") });
    s = applyNotes(s, steeredNotes("s", [text("go left"), { type: "text", text: '<attachment name="a.txt">\nx\n</attachment>' }], "q1"));
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("ok, left") });
    expect(s.queued.map((x) => x.id)).toEqual(["q2"]);
    expect(s.items).toEqual([
      { kind: "user", text: "fix it" },
      { kind: "agent", text: "on it" },
      { kind: "user", text: "go left\n📎 a.txt", steered: true, qid: "q1" }, // its queued row's key
      { kind: "agent", text: "ok, left" },
    ]);
  });

  it("held messages sent as one prompt are one item each, keyed as they were queued", () => {
    let s = newSession("s", "dun", "/w");
    const up = (content: any, id?: string) => (s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content, ...(id ? { _meta: { [queuedMeta]: id } } : {}) }));
    up(text("a"), "q1");
    up({ type: "text", text: '<attachment name="a.txt">\nx\n</attachment>' }, "q1");
    up(text("b"), "q2");
    up(text("c"));
    expect(s.items).toEqual([
      { kind: "user", text: "a\n📎 a.txt", qid: "q1" },
      { kind: "user", text: "b", qid: "q2" },
      { kind: "user", text: "c" },
    ]);
    expect(queuedItem("q1", [text("a"), { type: "text", text: '<attachment name="a.txt">\nx\n</attachment>' }])).toEqual(s.items[0]);
  });

  it("two steered messages in a row are two bubbles; a prompt after one is its own", () => {
    let s = newSession("s", "dun", "/w");
    s = applyNotes(s, [...steeredNotes("s", [text("a")]), ...steeredNotes("s", [text("b")])]);
    s = applyNotes(s, [{ method: "_dunacp/prompt_done", params: {} }]);
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("c") });
    expect(s.items.map((i) => ("text" in i ? i.text : ""))).toEqual(["a", "b", "c"]);
  });

  it("a replay folded at once equals one update at a time", () => {
    const notes: Note[] = [];
    const up = (u: any) => notes.push({ method: "session/update", params: { update: u } });
    up({ sessionUpdate: "user_message_chunk", content: text("go") });
    notes.push({ method: "_dunacp/prompt_started", params: {} });
    for (let i = 0; i < 50; i++) {
      up({ sessionUpdate: "agent_message_chunk", content: text("w" + i + " ") });
      up({ sessionUpdate: "tool_call", toolCallId: "t" + i, title: "run " + i, status: "in_progress" });
      up({ sessionUpdate: "tool_call_update", toolCallId: "t" + i, status: "completed" });
    }
    notes.push({ method: "_dunacp/prompt_done", params: {} });
    notes.push({ method: "_dunacp/session_restored", params: { message: "restored" } });
    const start = newSession("s", "dun", "/w");
    const batched = applyNotes(start, notes);
    const oneByOne = notes.reduce((s, n) => applyNotes(s, [n]), start);
    expect(batched).toEqual(oneByOne);
    expect(batched.items.length).toBe(1 + 100 + 1);
    expect(batched.working).toBe(false);
    expect(start.items).toEqual([]); // not changed in place
  });

  it("an unchanged item keeps its identity (rows are memoized on it)", () => {
    let s = applyUpdate(newSession("s", "dun", "/w"), { sessionUpdate: "user_message_chunk", content: text("go") });
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("a") });
    const first = s.items[0];
    const before = s.items[1];
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("b") });
    expect(s.items[0]).toBe(first);
    expect(s.items[1]).not.toBe(before);
    expect(before).toEqual({ kind: "agent", text: "a" });
  });
});
