// @vitest-environment happy-dom
// The desk's notifications (notify.ts; docs/dun-acp.md "Notifications"):
// the items and their kinds, the badge's count with no double count, each
// item shown once (a reload, a second window), the worker's key the same as
// the desk's, and the row's one line where it cannot work.

import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { newSession, type Session } from "./session";
import { toAsk } from "./plans/plans";
import type { Logged } from "./recent";
import { KINDS, badgeCount, blocker, itemKey, itemsOf, pushScope, step, summary, waitingSessions, type Env } from "./notify";

const ask = { method: "session/request_permission", params: { toolCall: { title: "Run make test" } }, answer: () => {} };
const sess = (host: string, id: string, more: Partial<Session> = {}) => ({ ...newSession(id, "fake", "/w/" + id, host), ...more }) as Session;
const planAsk = (id: string, sessionId: string, more: Record<string, unknown> = {}) => toAsk("box", { id, session: "d-" + sessionId, step: "2", agent: "fake", sessionId, kind: "approve", question: "Ship it?", ...more })!;
const row = (sessionId: string, more: Partial<Logged> = {}): Logged => ({ host: "box", agent: "fake", sessionId, cwd: "/w", updated: "", size: 0, live: true, ...more });

describe("waitingSessions", () => {
  it("takes the desk's own, then the hosts' rows for sessions it does not hold live", () => {
    const a = sess("box", "a", { ask } as any);
    const b = sess("box", "b"); // held, connected, not waiting: its row's word is old
    const w = waitingSessions({ [a.key]: a, [b.key]: b }, { box: [row("a", { activity: "waiting" }), row("b", { activity: "waiting" }), row("c", { activity: "waiting", title: "Fix it" }), row("d", { state: "asking" }), row("e", { activity: "working" })] });
    expect(w.map((x) => x.sessionId).sort()).toEqual(["a", "c", "d"]);
    expect(w.find((x) => x.sessionId === "a")?.title).toBe("Run make test");
  });
});

describe("badgeCount and itemsOf", () => {
  it("counts a session once when its ask is why it waits", () => {
    const owner = sess("box", "s1", { ask } as any);
    const other = sess("box", "s2", { ask } as any);
    const waiting = waitingSessions({ [owner.key]: owner, [other.key]: other }, {});
    const asks = [planAsk("p1", "s1"), planAsk("p2", "s3"), planAsk("p3", "s4", { budget: true })];
    expect(badgeCount(asks, waiting)).toBe(4); // three asks, and s2's permission
    expect(badgeCount([], waiting)).toBe(2);
    const items = itemsOf(asks, waiting);
    expect(items.map((i) => [i.kind, i.key, i.open])).toEqual([
      ["ask", "ask:box:p1", "ask:p1"],
      ["ask", "ask:box:p2", "ask:p2"],
      ["budget", "ask:box:p3", "ask:p3"],
      ["permission", "wait:box/fake/s2", "wait:fake/s2"],
    ]);
  });
});

describe("step: each item shown once", () => {
  const items = itemsOf([planAsk("p1", "s1"), planAsk("p2", "s2")], []);
  it("shows the new ones and keeps them; a reload or a second window, with the same seen-set, shows nothing", () => {
    const r1 = step({}, items.slice(0, 1), () => false, 1000);
    expect(r1.show.map((i) => i.key)).toEqual(["ask:box:p1"]);
    const r2 = step(r1.seen, items, () => false, 2000);
    expect(r2.show.map((i) => i.key)).toEqual(["ask:box:p2"]);
    expect(step(r2.seen, items, () => false, 3000).show).toEqual([]);
  });
  it("forgets an item only once the desk knows it no longer waits, so it is news if it waits again", () => {
    const seen = step({}, items, () => false, 1000).seen;
    const unknown = step(seen, [], () => false, 2000); // the host not read yet (a reload): kept
    expect(Object.keys(unknown.seen).sort()).toEqual(["ask:box:p1", "ask:box:p2"]);
    const answered = step(seen, items.slice(1), (k) => k === "ask:box:p1", 2000);
    expect(Object.keys(answered.seen)).toEqual(["ask:box:p2"]);
    expect(step(answered.seen, items, () => false, 3000).show.map((i) => i.key)).toEqual(["ask:box:p1"]);
  });
  it("forgets a key after 30 days", () => {
    const seen = step({}, items, () => false, 0).seen;
    expect(step(seen, items, () => false, 31 * 86400_000).show.length).toBe(2);
  });
});

describe("summary and keys", () => {
  it("names counts by kind, in KINDS' order", () => {
    expect(summary({ budget: 1, ask: 2 })).toBe("2 asks, 1 budget pause");
    expect(summary({ permission: 1 })).toBe("1 permission");
    expect(summary({})).toBe("");
    expect(KINDS).toEqual(["ask", "proposal", "budget", "permission"]);
    expect(summary({ proposal: 2, ask: 1 })).toBe("1 ask, 2 proposals");
  });
  it("makes a push's key as the desk does (public/sw.js has the same itemKey), and a scope per host", () => {
    expect(itemKey("box", "ask:p1")).toBe("ask:box:p1");
    expect(itemKey("box", "wait:fake/s2")).toBe("wait:box/fake/s2");
    expect(pushScope("my.box")).toBe("/push/my.box/");
  });
});

describe("blocker", () => {
  const ok: Env = { notification: true, permission: "default", push: true, ios: false, installed: false };
  it("says in one line why it cannot, else nothing", () => {
    expect(blocker(ok)).toBe("");
    expect(blocker({ ...ok, ios: true })).toMatch(/Home Screen/);
    expect(blocker({ ...ok, ios: true, installed: true })).toBe("");
    expect(blocker({ ...ok, notification: false, permission: "unsupported" })).toMatch(/does not show/);
    expect(blocker({ ...ok, permission: "denied" })).toMatch(/blocked/);
  });
});

describe("public/sw.js", () => {
  const src = readFileSync("public/sw.js", "utf8") // vitest runs in desk/;
  const load = () => {
    const on: Record<string, (e: any) => void> = {};
    const shown: any[] = [];
    const opened: string[] = [];
    const posted: any[] = [];
    const clients: any[] = [];
    const self = {
      addEventListener: (k: string, f: (e: any) => void) => (on[k] = f),
      skipWaiting: () => {},
      registration: { showNotification: (t: string, o: any) => (shown.push({ t, ...o }), Promise.resolve()) },
      clients: { matchAll: () => Promise.resolve(clients), openWindow: (u: string) => (opened.push(u), Promise.resolve()) },
    };
    new Function("self", "navigator", src)(self, {});
    return { on, shown, opened, posted, clients };
  };
  it("handles push and notificationclick only: no fetch handler", () => {
    expect(Object.keys(load().on).sort()).toEqual(["install", "notificationclick", "push"]);
  });
  it("shows a push's counts and kinds, tagged with the item's key", async () => {
    const w = load();
    let wait: Promise<unknown> = Promise.resolve();
    w.on.push({ data: { json: () => ({ host: "box", counts: { ask: 1 }, kind: "ask", open: "ask:p1", waiting: 3 }) }, waitUntil: (p: Promise<unknown>) => (wait = p) });
    await wait;
    expect(w.shown).toEqual([{ t: "Waiting on you", body: "1 ask · box", tag: itemKey("box", "ask:p1"), icon: "/icon-192.png", data: { host: "box", open: "ask:p1" } }]);
    w.on.push({ data: { json: () => ({ host: "box", counts: { ask: 2, budget: 1 }, open: "ask:p3", titles: ["Ship it?"] }) }, waitUntil: (p: Promise<unknown>) => (wait = p) });
    await wait;
    expect(w.shown[1]).toMatchObject({ t: "3 things wait on you", body: "Ship it?", tag: "dun-acp.waiting" });
  });
  it("a click opens the item in a desk's window, else a new one", async () => {
    const w = load();
    let wait: Promise<unknown> = Promise.resolve();
    const n = { close: () => {}, data: { host: "box", open: "ask:p1" } };
    w.on.notificationclick({ notification: n, waitUntil: (p: Promise<unknown>) => (wait = p) });
    await wait;
    expect(w.opened).toEqual(["/?open=" + encodeURIComponent("box\nask:p1")]);
    const msgs: any[] = [];
    let focused = "";
    w.clients.push({ url: "https://x/?win=w1", postMessage: () => msgs.push("popout"), focus: () => (focused = "popout") }, { url: "https://x/", postMessage: (m: any) => msgs.push(m), focus: () => (focused = "desk") });
    w.on.notificationclick({ notification: n, waitUntil: (p: Promise<unknown>) => (wait = p) });
    await wait;
    expect(msgs).toEqual([{ type: "dun-open", host: "box", open: "ask:p1" }]);
    expect(focused).toBe("desk");
  });
});
