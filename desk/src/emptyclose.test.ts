import { beforeEach, describe, expect, it, vi } from "vitest";

// A Map-backed localStorage (drafts.ts keeps the text there, where a
// pop-out's page sees it) and a page's location: the store reads them as
// it loads.
const mem = vi.hoisted(() => {
  const mem = new Map<string, string>();
  Object.assign(globalThis, {
    localStorage: {
      getItem: (k: string) => mem.get(k) ?? null,
      setItem: (k: string, v: string) => void mem.set(k, String(v)),
      removeItem: (k: string) => void mem.delete(k),
      key: (i: number) => [...mem.keys()][i] ?? null,
      get length() {
        return mem.size;
      },
    },
    location: new URL("http://box:7477/"),
  });
  Object.defineProperty(globalThis, "navigator", { value: { platform: "Linux" }, configurable: true });
  return mem;
});

import * as drafts from "./drafts";
import { closedLine, letGo, notEmpty } from "./emptyclose";
import { applyNotes, newSession, type Session } from "./session";
import * as store from "./store";
import * as wm from "./wm";

const none = { draft: false, otherWindow: false };

function fresh(): Session {
  return newSession("s1", "dun", "/w/a", "h");
}

describe("the empty rule", () => {
  it("a new session nothing was typed or sent in is empty", () => {
    expect(notEmpty(fresh(), none)).toBe("");
  });

  it("an agent's own notes and messages (dun's start) do not make it used", () => {
    const s = applyNotes(fresh(), [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "dun is starting" } } } }], 0);
    expect(notEmpty(s, none)).toBe("");
  });

  it("draft text keeps it", () => {
    expect(notEmpty(fresh(), { ...none, draft: true })).toBe("it has a draft");
  });

  it("sent text keeps it, from this desk or another client", () => {
    const s = applyNotes(fresh(), [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "fix it" } } } }], 0);
    expect(notEmpty(s, none)).toBe("it has messages");
  });

  it("loaded history keeps it (a resumed session's replay)", () => {
    const s = applyNotes(
      fresh(),
      [
        { method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "earlier" } } } },
        { method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "done" } } } },
      ],
      0,
    );
    expect(notEmpty(s, none)).not.toBe("");
  });

  it("a running turn, an open question or queued messages keep it", () => {
    expect(notEmpty({ ...fresh(), working: true }, none)).toBe("a turn is running");
    expect(notEmpty({ ...fresh(), ask: { method: "session/request_permission", params: {}, answer: () => {} } }, none)).toBe("a question is open");
    expect(notEmpty({ ...fresh(), queued: [{ id: "q1", text: "next", state: "queued" } as any] }, none)).toBe("messages wait to be sent");
  });

  it("a tool it ran keeps it", () => {
    const s = applyNotes(fresh(), [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "tool_call", toolCallId: "t1", title: "ls", status: "completed" } } }], 0);
    expect(notEmpty(s, none)).not.toBe("");
  });

  it("a second window still showing it keeps it", () => {
    expect(notEmpty(fresh(), { ...none, otherWindow: true })).toBe("another window shows it");
  });

  it("an ended or unreachable one is left alone", () => {
    expect(notEmpty({ ...fresh(), ended: "gone" }, none)).toBe("it ended");
    expect(notEmpty({ ...fresh(), connected: false }, none)).toBe("its host is not reachable");
  });
});

describe("the gateway's answer", () => {
  it("lets go when closed or open on another desk, keeps it otherwise", () => {
    expect(letGo({ closed: true, deleted: true, removed: ["s1.jsonl"] })).toBe(true);
    expect(letGo({ closed: false, elsewhere: true })).toBe(true);
    expect(letGo({ closed: false, kept: "it has a message" })).toBe(false);
    expect(letGo(null)).toBe(false);
  });

  it("logs what was removed", () => {
    expect(closedLine("s1", { closed: true, deleted: true, removed: ["s1.jsonl", "s1.plan"] })).toBe("closed empty session s1; removed s1.jsonl, s1.plan");
    expect(closedLine("s1", { closed: true, deleted: false })).toBe("closed empty session s1; its agent keeps its own files");
  });
});

describe("drafts", () => {
  beforeEach(() => mem.clear());

  it("are kept per session, in localStorage for a pop-out and a reload", () => {
    drafts.setDraft("k1", "half a thought");
    expect(drafts.hasDraft("k1")).toBe(true);
    expect(drafts.draftText("k1")).toBe("half a thought");
    expect(drafts.hasDraft("k2")).toBe(false);
    drafts.setDraft("k1", "   ");
    expect(drafts.hasDraft("k1")).toBe(false);
  });

  it("an attachment alone is a draft", () => {
    drafts.setDraft("k1", "", [{ id: "a1", name: "a.png" } as any]);
    expect(drafts.hasDraft("k1")).toBe(true);
    drafts.dropDraft("k1");
    expect(drafts.hasDraft("k1")).toBe(false);
  });
});

describe("closing a session's window", () => {
  beforeEach(() => mem.clear());

  function desk(...ids: string[]): store.State {
    const s = fresh();
    const wins: Record<string, store.Win> = {};
    let layout = wm.empty;
    for (const id of ids) {
      wins[id] = { id, kind: "session", host: "h", workspace: "h", agent: "dun", sessionId: "s1", cwd: "/w/a" };
      layout = wm.open(layout, id, "right");
    }
    return { ...store.get(), sessions: { [s.key]: s }, wins, layout, popout: null } as store.State;
  }

  it("its last window, with nothing in it: empty", () => {
    expect(store.emptyOnClose("w1", desk("w1"))).toBe(fresh().key);
  });

  it("a second window still open: kept", () => {
    expect(store.emptyOnClose("w1", desk("w1", "w2"))).toBeNull();
  });

  it("text typed and not sent: kept", () => {
    drafts.setDraft(fresh().key, "not yet");
    expect(store.emptyOnClose("w1", desk("w1"))).toBeNull();
  });

  it("in a pop-out's page: its desk decides", () => {
    expect(store.emptyOnClose("w1", { ...desk("w1"), popout: "w1" })).toBeNull();
  });

  it("not a session's window: nothing to decide", () => {
    const st = desk();
    expect(store.emptyOnClose("nope", st)).toBeNull();
  });
});
