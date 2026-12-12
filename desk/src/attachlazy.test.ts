// @vitest-environment happy-dom
// Attaching on a reconnect (store.ts "Attaching"; docs/dun-acp.md
// "Attaching on a reconnect"): a connection that comes back attaches only
// the sessions a window shows and those busy, at most ATTACH_AT_ONCE
// session/loads at a time, the focused window's first; the others are
// held as they were, detached (not an error), and attached when opened.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, status, type Session } from "./session";
import { attachFirst } from "./sessions";
import * as store from "./store";
import * as wm from "./wm";

// recent.ts and the desk's save: no gateway here.
globalThis.fetch = async () => new Response("", { status: 404 });

// A connection whose session/loads are answered when the test says.
let loads: { id: string; answer: () => void }[] = [];
let inFlight = 0;
let maxInFlight = 0;
const fake = {
  state: "open" as const,
  request: (method: string, params: any): Promise<any> => {
    if (method !== "session/load") return Promise.resolve({});
    inFlight++;
    maxInFlight = Math.max(maxInFlight, inFlight);
    return new Promise((resolve) => {
      loads.push({
        id: params.sessionId,
        answer: () => {
          inFlight--;
          resolve({});
        },
      });
    });
  },
};

const said = (id: string) => ({ method: "session/update", params: { sessionId: id, update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "hello " + id } } } });
const sess = (i: number, extra: Partial<Session> = {}): Session => ({ ...applyNotes(newSession("s" + i, "fake", "/w/" + i, "box"), [said("s" + i)], 0), ...extra });
const key = (i: number) => `box/fake/s${i}`;
const win = (i: number): store.Win => ({ id: "w" + i, kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s" + i, cwd: "/w/" + i });
const tick = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
};
async function answerAll() {
  for (;;) {
    await tick();
    const l = loads.shift();
    if (!l) return;
    l.answer();
  }
}

// 30 sessions: s0 and s1 with windows (s1 focused), s2 waiting on the
// person when the connection dropped, the rest closed and idle.
function desk() {
  const sessions: Record<string, Session> = {};
  for (let i = 0; i < 30; i++) sessions[key(i)] = sess(i);
  sessions[key(2)] = { ...sessions[key(2)], ask: { method: "session/request_permission", params: {}, rid: "7", answer: () => {} } };
  const layout = wm.open(wm.open(wm.empty, "w0"), "w1", "right");
  store.set({ host: "box", hosts: [], conns: {}, sessions, wins: { w0: win(0), w1: win(1) }, layout, phone: false, popout: null });
}

beforeEach(() => {
  loads = [];
  inFlight = 0;
  maxInFlight = 0;
  store.setConnForTest("box", "fake", fake);
  desk();
});
afterEach(() => store.setConnForTest("box", "fake", null));

describe("attaching on a reconnect", () => {
  it("orders the focused window first, then the other windows, then the busy", () => {
    const st = store.get();
    const all = Object.keys(st.sessions);
    expect(attachFirst(st, all, (s) => !!s.ask)).toEqual([key(1), key(0), key(2)]);
  });

  it("with 30 held, 2 with windows and 1 waiting: loads exactly those 3, at most 3 at once; the rest when opened", async () => {
    store.connStateForTest("box", "fake", "closed");
    store.connStateForTest("box", "fake", "open");
    await tick();
    expect(loads.map((l) => l.id)).toEqual(["s1", "s0", "s2"]);
    await answerAll();
    expect(maxInFlight).toBeLessThanOrEqual(store.ATTACH_AT_ONCE);
    const st = store.get();
    for (const i of [0, 1, 2]) expect(st.sessions[key(i)].connected).toBe(true);
    // The others: held as they were, detached, not reconnecting.
    for (let i = 3; i < 30; i++) {
      const s = st.sessions[key(i)];
      expect(status(s)).toBe("detached");
      expect(s.retry).toBeUndefined();
      expect(s.items.length).toBe(1); // its last known state stays
    }
    // Opening one attaches it.
    store.reopenSession(key(7));
    await tick();
    expect(loads.map((l) => l.id)).toEqual(["s7"]);
    await answerAll();
    expect(store.get().sessions[key(7)].connected).toBe(true);
    expect(status(store.get().sessions[key(8)])).toBe("detached");
  });

  it("never has more than 3 session/loads on the way, however many windows", async () => {
    const wins: Record<string, store.Win> = {};
    let layout = wm.empty;
    for (let i = 0; i < 10; i++) {
      wins["w" + i] = win(i);
      layout = wm.open(layout, "w" + i, "tab");
    }
    store.set({ wins, layout });
    store.connStateForTest("box", "fake", "closed");
    store.connStateForTest("box", "fake", "open");
    await tick();
    expect(loads.length).toBe(3);
    await answerAll();
    expect(maxInFlight).toBe(3);
    for (let i = 0; i < 10; i++) expect(store.get().sessions[key(i)].connected).toBe(true);
    expect(status(store.get().sessions[key(10)])).toBe("detached");
  });

  it("a message sent to a detached session waits in its queue and attaches it", async () => {
    store.connStateForTest("box", "fake", "closed");
    store.connStateForTest("box", "fake", "open");
    await answerAll();
    store.send(key(9), "are you there");
    expect(store.get().sessions[key(9)].queued.length).toBe(1);
    await tick();
    expect(loads.map((l) => l.id)).toEqual(["s9"]);
    await answerAll();
    expect(store.get().sessions[key(9)].connected).toBe(true);
  });
});
