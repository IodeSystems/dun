import { describe, expect, it } from "vitest";
import { sessionKey } from "./hosts";
import { ago, previousOf, recentLocations, type Logged } from "./recent";
import { newSession, type Session } from "./session";
import { closedRows, keptOf, lastMessage, oneLine, reopened, sessionRows, sessionSnippet } from "./sessions";
import type { State, Win } from "./store";
import * as wm from "./wm";

function desk(): State {
  const a = newSession("s1", "fake", "/w/a", "h");
  const b = { ...newSession("s2", "fake", "/w/b", "h"), ask: { method: "x", params: {}, answer: () => {} } } as Session;
  const wa: Win = { id: "wa", kind: "session", host: "h", workspace: "h", agent: "fake", sessionId: "s1", cwd: "/w/a" };
  const wb: Win = { id: "wb", kind: "session", host: "h", workspace: "h", agent: "fake", sessionId: "s2", cwd: "/w/b" };
  let layout = wm.open(wm.empty, "wa");
  layout = wm.open(layout, "wb", "right");
  return { sessions: { [a.key]: a, [b.key]: b }, wins: { wa, wb }, layout, phone: false } as unknown as State;
}

// What store.closeWin does: the window goes, the session stays.
function closeWin(st: State, id: string): State {
  const wins = { ...st.wins };
  delete wins[id];
  return { ...st, wins, layout: wm.close(st.layout, id) };
}

describe("closing a session's window", () => {
  it("keeps the session, listed as closed and kept for the saved desk", () => {
    let st = desk();
    expect(sessionRows(st).map((r) => [r.s.id, r.win])).toEqual([
      ["s2", "wb"], // waiting first
      ["s1", "wa"],
    ]);
    st = closeWin(st, "wa");
    expect(Object.keys(st.sessions)).toHaveLength(2);
    expect(closedRows(st).map((r) => r.s.id)).toEqual(["s1"]);
    expect(keptOf(st)).toEqual([{ host: "h", agent: "fake", sessionId: "s1", cwd: "/w/a", workspace: "h" }]);
  });

  it("reopens it in a new window, and shows an open one where it is", () => {
    let st = closeWin(desk(), "wa");
    const key = sessionKey("h", "fake", "s1");
    st = { ...st, ...reopened(st, key, "right", () => "w9") };
    expect(st.wins.w9).toMatchObject({ kind: "session", sessionId: "s1", cwd: "/w/a" });
    expect(wm.leafOf(st.layout, "w9")).toBeTruthy();
    expect(closedRows(st)).toEqual([]);
    // Again: the same window, focused; nothing new.
    const again = reopened(st, key, "right", () => "w10");
    expect(Object.keys(again.wins)).toEqual(Object.keys(st.wins));
    expect(wm.leafOf(again.layout, "w9")!.id).toBe(again.layout.focus);
  });

  it("reopens on an empty desk, and as a tab on the phone", () => {
    let st = closeWin(closeWin(desk(), "wa"), "wb");
    expect(st.layout.root).toBeNull();
    expect(closedRows(st)).toHaveLength(2);
    st = { ...st, phone: true };
    const next = reopened(st, sessionKey("h", "fake", "s2"), "right", () => "w1");
    expect(wm.leaves(next.layout.root).map((l) => l.tabs)).toEqual([["w1"]]);
  });

  it("keeps no ended session, and ignores one it does not hold", () => {
    let st = closeWin(desk(), "wa");
    const k = sessionKey("h", "fake", "s1");
    st = { ...st, sessions: { ...st.sessions, [k]: { ...st.sessions[k], ended: "the agent exited" } } };
    expect(keptOf(st)).toEqual([]);
    expect(closedRows(st).map((r) => r.status)).toEqual(["ended"]);
    expect(reopened(st, "h/fake/nope", "tab").wins).toBe(st.wins);
  });
});

describe("previous sessions and recent locations", () => {
  const l = (id: string, cwd: string, updated: string): Logged => ({ host: "h", agent: "fake", sessionId: id, cwd, updated, size: 1, live: false });
  it("offers the logged sessions the desk does not hold", () => {
    const st = desk();
    expect(previousOf([l("s1", "/w/a", "2026-12-10T10:00:00Z"), l("old", "/w/c", "2026-12-09T10:00:00Z")], st.sessions).map((x) => x.sessionId)).toEqual(["old"]);
  });
  it("orders locations by their latest use, each once", () => {
    const logs = [l("1", "/w/a", "2026-12-10T10:00:00Z"), l("2", "/w/b", "2026-12-10T12:00:00Z"), l("3", "/w/a", "2026-12-08T10:00:00Z")];
    const local = [{ cwd: "/w/c", at: Date.parse("2026-12-10T11:00:00Z") }, { cwd: "/w/b", at: Date.parse("2026-12-01T00:00:00Z") }];
    expect(recentLocations(logs, local).map((x) => x.cwd)).toEqual(["/w/b", "/w/c", "/w/a"]);
    expect(recentLocations(logs, local, 2)).toHaveLength(2);
  });
  it("says when", () => {
    const now = Date.parse("2026-12-10T12:00:00Z");
    expect(ago(now - 30_000, now)).toBe("just now");
    expect(ago(now - 5 * 60_000, now)).toBe("5 min ago");
    expect(ago(now - 3 * 3600_000, now)).toBe("3 h ago");
    expect(ago(now - 30 * 3600_000, now)).toBe("yesterday");
  });
});

describe("a session's snippet", () => {
  const s = (items: Session["items"]) => ({ ...newSession("s", "fake", "/w/a", "h"), items });
  it("is its last message, the agent's or the person's, on one line", () => {
    expect(lastMessage(s([{ kind: "user", text: "fix it" }, { kind: "agent", text: "Done:\n\n  it  works" }, { kind: "tool", id: "t" }]))).toEqual({ who: "agent", text: "Done: it works" });
    expect(lastMessage(s([{ kind: "agent", text: "ok" }, { kind: "user", text: "and the docs" }, { kind: "note", text: "x" }]))).toEqual({ who: "user", text: "and the docs" });
    expect(lastMessage(s([{ kind: "thought", text: "hmm" }]))).toBeUndefined();
  });
  it("skips what the gateway put in: instructions, another session's message", () => {
    const items: Session["items"] = [
      { kind: "agent", text: "Went." },
      { kind: "user", text: "run make", instr: { kind: "startup", from: "dun", file: "x" } },
      { kind: "user", text: "hi", from: "other" },
      { kind: "user", text: "[Instructions for this session, from dun-acp; they are not the person's message]\nbe brief" },
    ];
    expect(lastMessage(s(items))?.text).toBe("Went.");
  });
  it("is the question while it waits, else the log's last message or prompt", () => {
    const ask = { method: "session/request_permission", params: { toolCall: { title: "Run rm -rf build/" } }, answer: () => {} };
    expect(sessionSnippet({ ...s([{ kind: "agent", text: "ok" }]), ask })).toBe("Run rm -rf build/");
    expect(sessionSnippet(s([]), { last: "from the log", prompt: "first" })).toBe("from the log");
    expect(sessionSnippet(undefined, { prompt: "first" })).toBe("first");
    expect(sessionSnippet(undefined)).toBe("");
    expect(oneLine("x".repeat(250))).toBe("x".repeat(200) + "…");
  });
});

describe("the sessions' order", () => {
  it("waiting first, then working, then the most recently active", () => {
    const mk = (id: string, more: Partial<Session> = {}) => ({ ...newSession(id, "fake", "/w/" + id, "h"), ...more }) as Session;
    const ask = { method: "x", params: {}, answer: () => {} };
    const ss = [mk("old"), mk("new"), mk("busy", { working: true }), mk("asks", { ask } as any), mk("done", { ended: "exited" })];
    const st = { sessions: Object.fromEntries(ss.map((x) => [x.key, x])), wins: {}, layout: wm.empty } as unknown as State;
    const at = new Map([["h/fake/old", 1000], ["h/fake/new", 5000], ["h/fake/done", 9000]]);
    expect(sessionRows(st, at).map((r) => r.s.id)).toEqual(["asks", "busy", "new", "old", "done"]);
  });
});
