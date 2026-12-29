// @vitest-environment happy-dom
// The desk's callers on the gat ops (docs/dun-acp.md "The mutations and
// the reads"; gql/client.ts orOld): where the path to the host serves
// /api/, each asks its op and not its route or ACP method; where it
// answers 404 (an older host or gateway on the path), the old call, as
// before. Mutations made in one tick go in one batch; the slow ones alone.
// Run with TZ=UTC.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import { cleanUpEmpty, renameSession } from "../recent";
import { discussReview, withdrawAsk } from "../plans/plans";
import { updatesCall } from "../updates";
import { fetchUsage } from "../usage/usage";
import { resetChanges } from "../model/changes";
import { resetGql } from "./client";

interface Call {
  url: string;
  method: string;
  body: any;
}

let calls: Call[];
let acp: [string, any][];
/** Whether the host's path serves /api/; else its /api/graphql answers 404. */
let api: boolean;
/** The data for each op field, by name. */
let data: Record<string, unknown>;
/** A route's answer by its path. */
let routes: Record<string, unknown>;

const H = "hz";
const A = "dun";

function answerDoc(d: { query: string }) {
  const field = Object.keys(data).find((f) => d.query.includes(f + "(") || d.query.includes(f + " {"));
  if (!field) return { errors: [{ message: "no field in the test for " + d.query }] };
  const v = data[field];
  if (v instanceof Error) return { errors: [{ message: v.message, extensions: { status: (v as any).status } }] };
  return { data: { dun: { v1: { [field]: v } } } };
}

beforeEach(() => {
  calls = [];
  acp = [];
  api = true;
  data = {};
  routes = {};
  localStorage.clear();
  globalThis.fetch = (async (url: string, init?: RequestInit) => {
    const u = String(url);
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ url: u, method: init?.method ?? "GET", body });
    if (u.endsWith("/api/graphql")) {
      if (!api) return new Response("404 page not found", { status: 404 });
      return new Response(JSON.stringify(Array.isArray(body) ? body.map(answerDoc) : answerDoc(body)), { status: 200 });
    }
    const path = new URL(u, "http://x").pathname.replace(`/h/${H}/`, "");
    if (path in routes) return new Response(JSON.stringify(routes[path]), { status: 200 });
    return new Response(JSON.stringify({ sessions: [], empty: 0 }), { status: 200 }); // the side bar's read again
  }) as any;
  store.setConnForTest(H, A, {
    state: "open",
    request: async (method: string, params: any) => {
      acp.push([method, params]);
      if (method === "_dunacp/session/downstream") return { count: 2, agents: 1, commands: 1, calls: 0, tasks: 0 } as any;
      if (method === "_dunacp/session/archive") return { archived: { reason: "done", at: "2026-12-27T10:00:00Z" } } as any;
      return {} as any;
    },
  });
});

afterEach(() => {
  store.setConnForTest(H, A, null);
  resetGql();
  resetChanges();
});

const posts = () => calls.filter((c) => c.url.endsWith("/api/graphql"));
const stand = () => newSession("s1", A, "/w", H);

describe("the session-admin ops", () => {
  it("asks each op with the method's params and its agent, and no ACP method", async () => {
    data = {
      downstream: { count: "3", agents: "1", commands: "2", calls: "0", tasks: "0" },
      stopAll: { message: "Stopped: the turn." },
      stopEngine: { stopped: true },
      restartEngine: { restarted: true },
      archiveSession: { archived: { reason: "done", note: null, at: "2026-12-27T10:00:00Z" }, reviewError: null, reviewing: true },
      deleteSession: { deleted: true },
    };
    expect(await store.downstreamOf(H, A, "s1")).toEqual({ count: 3, agents: 1, commands: 2, calls: 0, tasks: 0 });
    expect(await store.stopAll(H, A, "s1")).toBeNull();
    expect(await store.stopEngine(H, A, "s1")).toBeNull();
    expect(await store.restartEngine("none", stand())).toBeNull();
    expect(await store.closeSession("none", "done", "", true, stand())).toBe(true);
    expect(await store.deleteSession("none", stand())).toBe(true);
    expect(acp).toEqual([]);
    const ops = posts().map((c) => c.body);
    expect(ops.map((b) => b.variables)).toEqual([
      { agent: A, sessionId: "s1" },
      { body: { agent: A, sessionId: "s1" } },
      { body: { agent: A, sessionId: "s1" } },
      { body: { agent: A, sessionId: "s1" } },
      { body: { agent: A, sessionId: "s1", reason: "done", review: true, title: "w", cwd: "/w" } },
      { body: { agent: A, sessionId: "s1" } },
    ]);
    expect(store.get().toast).toContain("Reviewing it in the background.");
  });

  it("an op's refusal is the call's error, in the host's words", async () => {
    data = { stopEngine: Object.assign(new Error("fake is not dun: only a dun session's engine is stopped here"), { status: 400 }) };
    expect(await store.stopEngine(H, A, "s1")).toBe("fake is not dun: only a dun session's engine is stopped here");
    expect(acp).toEqual([]);
  });

  it("an older host (404): the ACP methods, as before, and /api/ not asked again", async () => {
    api = false;
    expect(await store.downstreamOf(H, A, "s1")).toEqual({ count: 2, agents: 1, commands: 1, calls: 0, tasks: 0 });
    expect(await store.stopAll(H, A, "s1")).toBeNull();
    expect(await store.restartEngine("none", stand())).toBeNull();
    expect(await store.closeSession("none", "done", "", false, stand())).toBe(true);
    expect(await store.deleteSession("none", stand())).toBe(true);
    expect(acp.map(([m]) => m)).toEqual(["_dunacp/session/downstream", "_dunacp/session/stop_all", "_dunacp/session/restart_engine", "_dunacp/session/archive", "_dunacp/session/delete"]);
    expect(posts()).toHaveLength(1);
  });

  it("coalesces the mutations made in one tick into one batch; a slow one goes alone", async () => {
    data = { downstream: { count: "0", agents: "0", commands: "0", calls: "0", tasks: "0" }, stopLoop: { stopped: true }, restartEngine: { restarted: true } };
    const s = { ...stand(), loop: { every: "5m" } as any };
    store.set({ sessions: { [s.key]: s } });
    await Promise.all([store.downstreamOf(H, A, "s1"), store.stopLoop(s.key), store.restartEngine(s.key)]);
    const ps = posts();
    expect(ps).toHaveLength(2);
    expect(ps[0].body.query).toContain("restartEngine"); // alone, sent at once
    expect(Array.isArray(ps[1].body) && ps[1].body.map((d: any) => d.query.match(/(downstream|stopLoop)\(/)![1])).toEqual(["downstream", "stopLoop"]);
    expect(store.get().sessions[s.key].loop).toBeUndefined();
  });
});

describe("the write routes' ops", () => {
  it("rename, clean up, withdraw and discuss ask their mutations; an older host the routes", async () => {
    data = {
      renameSession: { title: "Login fix" },
      cleanupSessions: { removed: "2" },
      withdrawPlan: { sent: "you withdrew it" },
      discussReview: { n: "1", agent: A, parent: "p1", name: null, cwd: "/w" },
    };
    await renameSession(H, A, "s1", "Login fix");
    expect(await cleanUpEmpty(H)).toBe(2);
    expect(await withdrawAsk(H, "pa1", "done by hand")).toBe("you withdrew it");
    expect(await discussReview(H, "review:1", true)).toEqual({ id: "p1.1", s: { agent: A, sessionId: "p1", name: undefined, cwd: "/w" } }); // an older gateway: no sessionId, its sub-agent n
    expect(calls.filter((c) => c.method === "POST" && !c.url.endsWith("/api/graphql"))).toEqual([]);
    expect(posts().map((c) => c.body.variables)).toEqual([{ body: { agent: A, sessionId: "s1", title: "Login fix" } }, {}, { body: { id: "pa1", reason: "done by hand" } }, { body: { id: "review:1", start: true } }]);

    resetGql();
    api = false;
    calls = [];
    routes = { "sessions/rename": { title: "Login fix" }, "sessions/cleanup": { removed: 1 }, "plans/withdraw": { sent: "you withdrew it" }, "reviews/discuss": { n: 0, agent: A, parent: "", cwd: "/w" } };
    await renameSession(H, A, "s1", "Login fix");
    expect(await cleanUpEmpty(H)).toBe(1);
    expect(await withdrawAsk(H, "pa2", "again")).toBe("you withdrew it");
    expect(await discussReview(H, "review:1", false)).toEqual({ id: "", s: { agent: A, sessionId: "", name: undefined, cwd: "/w" } });
    expect(calls.filter((c) => c.method === "POST").map((c) => c.url)).toEqual([
      `/h/${H}/api/graphql`,
      `/h/${H}/sessions/rename`,
      `/h/${H}/sessions/cleanup`,
      `/h/${H}/plans/withdraw`,
      `/h/${H}/reviews/discuss`,
    ]);
  });

  it("a mutation's 404 is gone: the withdrawal is dropped, not failed", async () => {
    data = { withdrawPlan: Object.assign(new Error("no such ask: it was answered or cancelled"), { status: 404 }) };
    await expect(withdrawAsk(H, "pa1", "x")).rejects.toMatchObject({ gone: true, message: "no such ask: it was answered or cancelled" });
  });
});

describe("the reads' queries", () => {
  const figure = { session: "s1", turn: null, since: null, until: null, rounds: "3", prompt: "600", cached: "40", cache_write: "5", completion: "60", cost: 0.04, currency: "USD", costed: "2", mixed: null, costs: null };

  it("usage: the query's figure is the route's (a Long a number, a null left out); an older host GET /usage", async () => {
    data = { usageSession: figure };
    const want = { session: "s1", rounds: 3, prompt: 600, cached: 40, cacheWrite: 5, completion: 60, cost: 0.04, currency: "USD", costed: 2 };
    expect(await fetchUsage(H, { kind: "session", session: "s1" })).toEqual(want);
    expect(posts()[0].body.variables).toEqual({ session: "s1" });

    resetGql();
    api = false;
    routes = { usage: { session: "s1", rounds: 3, prompt: 600, cached: 40, cache_write: 5, completion: 60, cost: 0.04, currency: "USD", costed: 2 } };
    expect(await fetchUsage(H, { kind: "session", session: "s1" })).toEqual(want);
    expect(calls.at(-1)!.url).toBe(`/h/${H}/usage?kind=session&session=s1`);
  });

  it("updates: the query, and each act its mutation alone; an older host the routes", async () => {
    const ans = { available: "1", self: { current: "v1", state: "current", auto: false, release: true }, installs: [{ id: "i1", label: "dun", origin: "release", state: "available", run: { at: "2026-12-27T10:00:00Z", state: "done", done: "10", total: "10" } }] };
    data = { updates: ans, setUpdateChannel: ans };
    const a = await updatesCall(H);
    expect(a.available).toBe(1);
    expect(a.installs[0].run).toEqual({ at: "2026-12-27T10:00:00Z", state: "done", done: 10, total: 10 });
    await updatesCall(H, "channel", { id: "i1", channel: "beta" });
    expect(posts().map((c) => c.body.variables)).toEqual([{}, { body: { id: "i1", channel: "beta" } }]);

    resetGql();
    api = false;
    calls = [];
    routes = { "updates/channel": { available: 0, self: {}, installs: [] } };
    await updatesCall(H, "channel", { id: "i1", channel: "beta" });
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([`POST /h/${H}/api/graphql`, `POST /h/${H}/updates/channel`]);
  });

  it("setup: Set up is the mutation startSetup; an older host POST /setup", async () => {
    data = { startSetup: { up: false, host: H, problem: "failed", key: "k2", install: null } };
    await store.setupDund(H);
    expect(posts()[0].body.query).toContain("startSetup");
    resetGql();
    api = false;
    calls = [];
    routes = { setup: { up: false, host: H, problem: "failed", key: "k3" } };
    await store.setupDund(H);
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([`POST /h/${H}/api/graphql`, `POST /h/${H}/setup`]);
  });
});
