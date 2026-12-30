import { describe, expect, it } from "vitest";
import { addNote, applyInfo, applyNotes, applyUpdate, endTurn, loopTip, newSession, phasesStatus, queuedMeta, startFailedAt, startFailedLine, STARTUP_STALE_MS, status } from "./session";

const text = (t: string) => ({ type: "text", text: t });

describe("session", () => {
  it("says what dun's start is doing, then keeps its summary, from session_info_update's phases", () => {
    const ph = (m: object) => ({ sessionUpdate: "session_info_update", _meta: { "dun/phases": m } });
    let s = newSession("s1", "dun", "/w");
    expect(phasesStatus(s)).toBeUndefined();
    s = applyUpdate(s, ph({ scope: "startup", running: "tools", elapsedMs: 420 }));
    expect(phasesStatus(s)).toBe("Starting dun: tools… 0.4s");
    s = applyUpdate(s, ph({ scope: "startup", elapsedMs: 900, done: true, summary: "0.90s (tools 0.40)" }));
    expect(phasesStatus(s)).toBeUndefined();
    expect(s.startup?.summary).toBe("0.90s (tools 0.40)");
    s = applyUpdate({ ...s, working: true }, ph({ scope: "turn", running: "prompt build", elapsedMs: 120 }));
    expect(phasesStatus(s)).toBe("Preparing: prompt build… 0.1s");
    // A title update alone leaves the phases as they were.
    s = applyUpdate(s, { sessionUpdate: "session_info_update", title: "t" });
    expect(s.title).toBe("t");
    expect(s.turnPhases?.running).toBe("prompt build");
  });

  it("never says a start is running once the session has had a turn, after a prompt's end, or when it has said nothing for long", () => {
    const ph = (m: object) => ({ method: "session/update", params: { update: { sessionUpdate: "session_info_update", _meta: { "dun/phases": m } } } });
    const setup = ph({ scope: "startup", running: "setup", elapsedMs: 300 });
    const t0 = 1_000_000;
    // The agent answered: the start is over, and the stale one a bridge
    // held for the first prompt (sent after the done) is not shown.
    let s = applyNotes(newSession("s1", "dun", "/w"), [setup], t0);
    expect(phasesStatus(s, t0)).toBe("Starting dun: setup… 0.3s");
    s = applyNotes(s, [{ method: "session/update", params: { update: { sessionUpdate: "agent_message_chunk", content: text("hi") } } }], t0);
    expect(phasesStatus(s, t0)).toBeUndefined();
    s = applyNotes(s, [setup], t0);
    expect(phasesStatus(s, t0)).toBeUndefined();
    // A prompt's end, from the gateway or the prompt's response.
    s = applyNotes(newSession("s1", "dun", "/w"), [setup, { method: "_dunacp/prompt_done", params: {} }], t0);
    expect(phasesStatus(s, t0)).toBeUndefined();
    s = endTurn(applyNotes(newSession("s1", "dun", "/w"), [setup], t0));
    expect(phasesStatus(s, t0)).toBeUndefined();
    // A done one, with no running phase, ends it and keeps its summary.
    s = applyNotes(newSession("s1", "dun", "/w"), [setup, ph({ scope: "startup", elapsedMs: 900, done: true, summary: "0.90s" })], t0);
    expect(phasesStatus(s, t0)).toBeUndefined();
    expect(s.startup?.summary).toBe("0.90s");
    // No update for longer than STARTUP_STALE_MS: the line goes.
    s = applyNotes(newSession("s1", "dun", "/w"), [setup], t0);
    expect(phasesStatus(s, t0 + STARTUP_STALE_MS)).toBe("Starting dun: setup… 0.3s");
    expect(phasesStatus(s, t0 + STARTUP_STALE_MS + 1)).toBeUndefined();
    // Another phase starts the wait again.
    s = applyNotes(s, [ph({ scope: "startup", running: "tools", elapsedMs: 61_000 })], t0 + STARTUP_STALE_MS);
    expect(phasesStatus(s, t0 + STARTUP_STALE_MS + 1)).toBe("Starting dun: tools… 61.0s");
  });

  it("joins chunks of one kind and keeps tool calls in order", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("fix it") });
    s = applyUpdate(s, { sessionUpdate: "agent_thought_chunk", content: text("hmm ") });
    s = applyUpdate(s, { sessionUpdate: "agent_thought_chunk", content: text("ok") });
    s = applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "t1", title: "read a.go", kind: "read", status: "pending" });
    s = applyUpdate(s, { sessionUpdate: "tool_call_update", toolCallId: "t1", status: "completed" });
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("Done") });
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text(".") });
    expect(s.items).toEqual([
      { kind: "user", text: "fix it" },
      { kind: "thought", text: "hmm ok" },
      { kind: "tool", id: "t1" },
      { kind: "agent", text: "Done." },
    ]);
    expect(s.tools.t1.status).toBe("completed");
    expect(s.tools.t1.title).toBe("read a.go");
  });

  it("shows another session's message as its own, from its sender, without the model's header", () => {
    let s = newSession("s1", "dun", "/w");
    const from = { type: "text", text: "[Message from proj-claude (a claude session, id 7), through dun-acp. …]\n\nare the tests green?", _meta: { "dunacp/from": { name: "proj-claude", id: "7", agent: "claude" } } };
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: from });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("and mine") });
    expect(s.items).toEqual([
      { kind: "user", text: "are the tests green?", from: "proj-claude" },
      { kind: "user", text: "and mine" },
    ]);
  });

  it("shows a [tag] message dun sent in the person's place as its own, auto", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("[dun] dund is restarting into v2 now.") });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("and mine") });
    expect(s.items).toEqual([
      { kind: "user", text: "[dun] dund is restarting into v2 now.", auto: true },
      { kind: "user", text: "and mine" },
    ]);
  });

  it("shows a plan's notices (internal/plansvc notice.go) as dun's line, not the person's", () => {
    let s = newSession("s1", "claude", "/w");
    const digest = "[dun] site step 2: changed by you\n(- before, + now)\n+ use the brand's words\n\n[dun] site step 3: need met by lexer";
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text(digest) });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("go on") });
    expect(s.items).toEqual([
      { kind: "user", text: digest, auto: true },
      { kind: "user", text: "go on" },
    ]);
  });

  it("puts the gateway's note between messages", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("before") });
    s = addNote(s, "Rebuilt from the gateway's log");
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("after") });
    expect(s.items).toEqual([
      { kind: "agent", text: "before" },
      { kind: "note", text: "Rebuilt from the gateway's log" },
      { kind: "agent", text: "after" },
    ]);
  });

  it("describes diffs and keeps the plan, modes and commands", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyInfo(s, { modes: { currentModeId: "code", availableModes: [{ id: "code", name: "Code" }] } });
    s = applyUpdate(s, {
      sessionUpdate: "tool_call",
      toolCallId: "t2",
      title: "edit",
      content: [{ type: "diff", path: "/w/a.go", oldText: "a\nb", newText: "a\nb\nc" }],
    });
    s = applyUpdate(s, { sessionUpdate: "plan", entries: [{ content: "step", status: "in_progress" }] });
    s = applyUpdate(s, { sessionUpdate: "available_commands_update", availableCommands: [{ name: "plan" }] });
    s = applyUpdate(s, { sessionUpdate: "current_mode_update", currentModeId: "ask" });
    expect(s.tools.t2.content).toEqual([{ type: "diff", path: "/w/a.go", oldText: "a\nb", newText: "a\nb\nc" }]);
    expect(s.plan[0].status).toBe("in_progress");
    expect(s.commands[0].name).toBe("plan");
    expect(s.mode).toBe("ask");
    expect(s.modes[0].name).toBe("Code");
  });

  it("says what state it is in", () => {
    const s = newSession("s1", "dun", "/w");
    expect(status(s)).toBe("idle");
    expect(status({ ...s, working: true })).toBe("working");
    expect(status({ ...s, working: true, ask: { method: "m", params: {}, answer: () => {} } })).toBe("waiting");
    expect(status({ ...s, connected: false })).toBe("disconnected");
    expect(status({ ...s, ended: "the agent exited" })).toBe("ended");
  });
});

import { errorText } from "./acp";

describe("errorText", () => {
  it("prefers the agent's own words", () => {
    expect(errorText({ code: -32603, message: "Internal error", data: { error: "dun: not logged in" } })).toBe("dun: not logged in");
    expect(errorText({ code: -32603, message: "Internal error", data: "boom" })).toBe("boom");
    expect(errorText({ code: -32603, message: "Internal error" })).toBe("Internal error");
  });
});

describe("attachments in the log", () => {
  it("names attached files instead of showing them", () => {
    let s = newSession("s", "a", "/p");
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("look") });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: { type: "text", text: '<attachment name="a.go">\npackage a\n</attachment>' } });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: { type: "resource", resource: { uri: "attachment:///b%20c.md", text: "x" } } });
    expect(s.items[0]).toEqual({ kind: "user", text: "look\n📎 a.go\n📎 b c.md" });
  });
});

describe("turns", () => {
  it("keeps two prompts with no answer between them apart", () => {
    const user = (text: string) => ({ sessionUpdate: "user_message_chunk", content: { type: "text", text } });
    let s = newSession("s1", "dun", "/w");
    s = applyUpdate(s, user("commands"));
    s = endTurn(s);
    s = applyUpdate(s, user("/plan it"));
    s = applyUpdate(s, user(" more")); // the same prompt's next block
    expect(s.items.map((i) => ("text" in i ? i.text : ""))).toEqual(["commands", "/plan it more"]);
    expect(s.turnEnded).toBe(false);
  });
});

describe("a message queued while a turn runs (docs/acp.md, \"The queue is said to the client\")", () => {
  const q = (p: object) => ({ method: "_dun/queue", params: { sessionId: "s1", ...p } });
  const rows = (s: { items: { kind: string; text?: string }[] }) => s.items.map((i) => (i.kind === "user" ? i.text : i.kind));

  it("draws the queued messages in the conversation above the composer, in the order they were queued", () => {
    let s = newSession("s1", "dun", "/w");
    // The prompt that started the turn is in the conversation (the
    // gateway logs it; a queued one is said not at all).
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "user_message_chunk", content: text("one") } } }]);
    s = applyNotes(s, [q({ id: "m2", text: "two", state: "queued" }), q({ id: "m3", text: "three", state: "queued" })]);
    // Two rows of their own — the queued messages join nothing — at the
    // end of the conversation, the log's bottom above the composer, in
    // the order dun queued them, each marked as waiting.
    expect(rows(s)).toEqual(["one", "two", "three"]);
    expect(s.items[1]).toEqual({ kind: "user", text: "two", queue: { id: "m2", state: "queued" } });
    expect(s.items[2]).toEqual({ kind: "user", text: "three", queue: { id: "m3", state: "queued" } });
  });

  it("settles a delivered message where it rendered, without drawing a second row", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyNotes(s, [q({ id: "m2", text: "two", state: "queued" }), q({ id: "m3", text: "three", state: "queued" })]);
    s = applyNotes(s, [q({ id: "m2", text: "two", state: "delivered", callId: "c1" })]);
    expect(s.items).toHaveLength(2); // no second row
    expect(s.items[0]).toEqual({ kind: "user", text: "two", queue: { id: "m2", state: "delivered" } });
    expect(s.items[1]).toEqual({ kind: "user", text: "three", queue: { id: "m3", state: "queued" } });
  });

  it("a prompt this desk drew as it sent it, which dun queued into a turn the desk did not know ran, is that row, not a second one", () => {
    // An item chat's first message (plans/Discussion.tsx), sent while the
    // sub-agent's first turn (its brief) ran on the host: the desk drew it
    // (its qid), and dun then said it queued (i_1manwx2yw8dndazbxktayj).
    let s = newSession("s1", "dun", "/w");
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: text("who made it faster?"), _meta: { [queuedMeta]: "q1" } });
    s = applyNotes(s, [q({ id: "m7", text: "who made it faster?", state: "queued" })]);
    expect(s.items).toEqual([{ kind: "user", text: "who made it faster?", qid: "q1", queue: { id: "m7", state: "queued" } }]);
    s = applyNotes(s, [q({ id: "m7", text: "who made it faster?", state: "delivered" })]);
    expect(s.items).toEqual([{ kind: "user", text: "who made it faster?", qid: "q1", queue: { id: "m7", state: "delivered" } }]);
    // Another message of the same words, queued after: a row of its own.
    s = applyNotes(s, [q({ id: "m8", text: "who made it faster?", state: "queued" })]);
    expect(s.items).toHaveLength(2);
  });

  it("takes a withdrawn message's row back, leaving no leftover", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyNotes(s, [q({ id: "m2", text: "two", state: "queued" }), q({ id: "m3", text: "three", state: "queued" })]);
    s = applyNotes(s, [q({ id: "m3", text: "three", state: "withdrawn" })]);
    expect(rows(s)).toEqual(["two"]);
  });

  it("draws nothing for a note with no id, or a state the desk does not know", () => {
    let s = newSession("s1", "dun", "/w");
    // An echo with no id (an engine older than ids) is said not at all:
    // it would never settle.
    s = applyNotes(s, [q({ id: "", text: "two", state: "queued" })]);
    expect(s.items).toHaveLength(0);
    // A state the desk does not know draws nothing, and settles nothing.
    s = applyNotes(s, [q({ id: "m4", text: "four", state: "holding" }), q({ id: "m2", text: "two", state: "delivered" })]);
    expect(s.items).toHaveLength(0);
  });
});

describe("an agent that stops", () => {
  it("leaves the session reconnecting, not ended", () => {
    const s = applyNotes({ ...newSession("s1", "dun", "/w", "box"), working: true }, [{ method: "_dunacp/agent_exited", params: { sessionId: "s1" } }]);
    expect(s.ended).toBeUndefined();
    expect(s.connected).toBe(false);
    expect(s.working).toBe(false);
    expect(s.stopped).toBe(1);
    expect(status(s)).toBe("disconnected");
  });
});

describe("dun's /clear", () => {
  it("records where the new conversation starts", () => {
    let s = newSession("s1", "dun", "/w", "box");
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "before" } } } }]);
    const n = s.items.length;
    s = applyNotes(s, [{ method: "_dun/reset", params: { sessionId: "s1", conversation: "s1.c2" } }]);
    expect(s.clearedAt).toBe(n);
    expect(s.conversation).toBe("s1.c2");
    expect(s.ended).toBeUndefined();
  });

  it("resets the context figure and keeps the session's lifetime spend", () => {
    let s = newSession("s1", "dun", "/w", "box");
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "usage_update", used: 42_000, size: 200_000, cost: { amount: 1.25, currency: "USD" } } } }]);
    expect(s.usage?.used).toBe(42_000);
    s = applyNotes(s, [{ method: "_dun/reset", params: { sessionId: "s1", conversation: "s1.c2" } }]);
    expect(s.usage).toEqual({ used: 0, size: 200_000, cost: { amount: 1.25, currency: "USD", estimate: false } });
  });

  it("keys per-turn totals by turn and keeps them across a mid-turn usage_update", () => {
    let s = newSession("s1", "dun", "/w", "box");
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "usage_update", used: 10_000, size: 200_000, cost: { amount: 0.1, currency: "USD" }, _meta: { dun: { turn: { turn: 1, prompt: 9_000, completion: 1_000, cost: 0.1, cur: "USD", costed: 2 } } } } } }]);
    expect(s.usage?.turns).toEqual({ 1: { turn: 1, prompt: 9_000, completion: 1_000, cost: 0.1, currency: "USD", costed: 2 } });
    // A mid-turn update carries no turn: the totals already read stay.
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "usage_update", used: 12_000, size: 200_000, cost: { amount: 0.15, currency: "USD" } } } }]);
    expect(s.usage?.used).toBe(12_000);
    expect(s.usage?.turns).toEqual({ 1: { turn: 1, prompt: 9_000, completion: 1_000, cost: 0.1, currency: "USD", costed: 2 } });
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "usage_update", used: 20_000, size: 200_000, _meta: { dun: { turn: { turn: 2, prompt: 8_000, completion: 2_000 } } } } } }]);
    expect(Object.keys(s.usage?.turns ?? {})).toEqual(["1", "2"]);
    expect(s.usage?.turns?.[2]).toEqual({ turn: 2, prompt: 8_000, completion: 2_000 });
  });

  it("marks the gateway's rename nudge and what its turn says as the agent's (not drawn), and takes dun_rename's title", () => {
    const user = (content: object) => ({ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "user_message_chunk", content } } });
    const agent = (t: string) => ({ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "agent_message_chunk", content: text(t) } } });
    let s = applyNotes(newSession("s1", "fake", "/w/alpha"), [
      user(text("fix the login bug")),
      agent("done"),
      user({ ...text("[dun-acp] Not from the person: name this session…"), _meta: { "dunacp/nudge": { kind: "rename" } } }),
      { method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "tool_call", toolCallId: "r1", title: "dun_rename", status: "completed" } } },
      agent("Login bug"),
      { method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "session_info_update", title: "Login bug" } } },
      { method: "_dunacp/prompt_done", params: { sessionId: "s1" } },
    ]);
    expect(s.items).toEqual([
      { kind: "user", text: "fix the login bug" },
      { kind: "agent", text: "done" },
      { kind: "note", text: "Asked the agent to name this session.", nudge: true },
      { kind: "tool", id: "r1", nudge: true },
      { kind: "agent", text: "Login bug", nudge: true },
    ]);
    expect(s.title).toBe("Login bug");
    // The turn is over: the agent's next words are its own message, drawn.
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: text("ok") });
    expect(s.items.at(-1)).toEqual({ kind: "agent", text: "ok" });
  });

  it("names a sub-agent by the step its brief gives it, until it has a title of its own", () => {
    const user = (t: string) => ({ method: "session/update", params: { sessionId: "s1.1", update: { sessionUpdate: "user_message_chunk", content: text(t) } } });
    const brief = "Work step 1 of your parent's plan:\n\n## 1 [>] Check the README and go.mod\nagent: sub\ndone when: the sub-agent reports";
    let s = applyNotes(newSession("s1.1", "fake", "/w/greet"), [user(brief)]);
    expect(s.title).toBe("Check the README and go.mod");
    s = applyNotes(s, [{ method: "session/update", params: { sessionId: "s1.1", update: { sessionUpdate: "session_info_update", title: "README check" } } }]);
    expect(s.title).toBe("README check");
    expect(applyNotes(newSession("s2", "fake", "/w"), [user("Work step 1 of your parent's plan, please")]).title).toBeUndefined();
    expect(applyNotes(newSession("s3", "fake", "/w"), [user("fix it"), user(brief)]).title).toBeUndefined(); // only its first message
  });

  it("keeps the session's loop from the gateway's _dunacp/loop, and drops it at its end", () => {
    let s = applyNotes(newSession("s1", "fake", "/w"), [{ method: "_dunacp/loop", params: { sessionId: "s1", loop: { every: "5m", prompt: "check CI", next: "2026-12-12T09:05:00Z" } } }]);
    expect(s.loop).toEqual({ every: "5m", prompt: "check CI", next: "2026-12-12T09:05:00Z" });
    expect(loopTip(s.loop!)).toBe("Loops every 5m: check CI");
    s = applyNotes(s, [{ method: "_dunacp/loop", params: { sessionId: "s1", loop: { every: "5m", prompt: "check CI", gate: "make check", skips: 2, lastExit: 1 } } }]);
    expect(loopTip(s.loop!)).toBe("Loops every 5m, if `make check` passes: check CI (skipped 2 times; last exit 1)");
    expect(loopTip({ every: "1h", prompt: "p", gate: "slow", skips: 1, lastExit: -1 })).toBe("Loops every 1h, if `slow` passes: p (skipped 1 time; last exit timed out)");
    s = applyNotes(s, [{ method: "_dunacp/loop", params: { sessionId: "s1", loop: null } }]);
    expect(s.loop).toBeUndefined();
  });

  it("takes a windowed load's seq range from the gateway's _dunacp/window", () => {
    // A windowed session/load answers with the newest window, not the whole
    // log: the note says what "older" pages from (internal/acpgw/window.go).
    let s = applyNotes(newSession("s1", "dun", "/w"), [
      { method: "_dunacp/window", params: { sessionId: "s1", first: 41, last: 50, hasOlder: true } },
    ]);
    expect(s.firstSeq).toBe(41);
    expect(s.hasOlder).toBe(true);
    s = applyNotes(s, [{ method: "_dunacp/window", params: { sessionId: "s1", first: 1, last: 10, hasOlder: false } }]);
    expect(s.firstSeq).toBe(1);
    expect(s.hasOlder).toBe(false);
  });
});

describe("a start that failed (docs/dun-acp.md \"A failed start\")", () => {
  const failed = (reason: string, person = true) => ({ method: "_dun/start_failed", params: { sessionId: "s1", reason, person } });
  const said = (t: string) => ({ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "user_message_chunk", content: text(t) } } });
  const agent = { method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "agent_message_chunk", content: text("ok") } } };

  it("is the session's state: under the person's last message when theirs waits first, else at the end; an engine started clears it", () => {
    let s = newSession("s1", "dun", "/w");
    s = applyNotes(s, [said("one"), agent, said("two")]);
    expect(startFailedAt(s)).toBeUndefined();
    s = applyNotes(s, [failed("no such binary")]);
    expect(s.startFailed).toEqual({ reason: "no such binary", person: true });
    expect(s.items[startFailedAt(s)!]).toMatchObject({ kind: "user", text: "two" });
    s = applyNotes(s, [failed("no such binary", false)]);
    expect(startFailedAt(s)).toBe(-1); // not the person's: one line at the end of the chat
    expect(startFailedLine("no such binary.")).toBe("The engine did not start: no such binary. Your message waits.");
    s = applyNotes(s, [failed("")]);
    expect(s.startFailed).toBeUndefined();
    expect(startFailedAt(s)).toBeUndefined();
  });

  it("comes back with a replay (a reload), which says the last engine state again", () => {
    const fresh = applyNotes(newSession("s1", "dun", "/w"), [said("one"), failed("no such binary")]);
    expect(fresh.startFailed?.reason).toBe("no such binary");
  });
});
