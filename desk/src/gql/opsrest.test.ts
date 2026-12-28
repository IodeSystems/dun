// @vitest-environment happy-dom
// The desk's callers on e's rest of the write ops (docs/dun-acp.md "The
// other writes (as built)"; gql/client.ts orOld): where the path to the
// host serves /api/, each asks its mutation and not its route; where
// /api/graphql answers 404 (an older host or gateway on the path), the
// route, as before. Run with TZ=UTC.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import * as store from "../store";
import { bless, blessAgent, editModel, putUse, stopUse } from "../tiles/shares";
import { checkModel, hideAgent, upgradeHost } from "../tiles/hostwin";
import { askRun, deliverSigned, denyRun } from "../tiles/hostsec";
import { saveScope } from "../mcp/mcp";
import { markProject, newSubproject, projectsOf } from "../projects/api";
import { ConflictError, poke, writeRaw } from "../plans/living";
import { resetGql } from "./client";

interface Call {
  url: string;
  method: string;
  body: any;
}

let calls: Call[];
/** Whether the host's path serves /api/; else its /api/graphql answers 404. */
let api: boolean;
/** The data for each op field, by name. */
let data: Record<string, unknown>;
/** A route's answer by its path. */
let routes: Record<string, unknown>;

const H = "hz";

function answerDoc(d: { query: string }) {
  const field = Object.keys(data).find((f) => d.query.includes(f + "(") || d.query.includes(f + " {"));
  if (!field) return { errors: [{ message: "no field in the test for " + d.query }] };
  const v = data[field];
  if (v instanceof Error) return { errors: [{ message: v.message, extensions: { status: (v as any).status } }] };
  return { data: { dun: { v1: { [field]: v } } } };
}

beforeEach(() => {
  calls = [];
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
    if (path in routes) {
      const r = routes[path];
      if (r instanceof Error) return new Response(r.message, { status: (r as any).status });
      return new Response(JSON.stringify(r), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    return new Response(JSON.stringify({ sessions: [], empty: 0 }), { status: 200 });
  }) as any;
});

afterEach(() => resetGql());

const posts = () => calls.filter((c) => c.url.endsWith("/api/graphql"));
/** The writes that went to a route, not /api/graphql. */
const routeWrites = () => calls.filter((c) => c.method !== "GET" && !c.url.endsWith("/api/graphql")).map((c) => `${c.method} ${c.url.replace(`/h/${H}/`, "")}`);
/** Answers every op as 404: an older host. */
const older = () => {
  resetGql();
  api = false;
  calls = [];
};
const refusal = (msg: string, status: number) => Object.assign(new Error(msg), { status });

describe("the agents' acts and the model setup", () => {
  const agents = { agents: [], defaultAgent: "dun", detected: true, bridges: null, updates: null, failed: [] };

  it("asks the mutations; the slow ones alone; an older host the routes", async () => {
    data = { refreshAgents: agents, setDefaultAgent: agents, followAgent: agents, setupModel: { provider: "p", model: "m", keySet: true } };
    await store.refreshAgents(H);
    await store.setDefaultAgent(H, "dun");
    await store.followBridges(H, "dun");
    expect(await store.setupModel(H, "https://x/v1", "sk", "m")).toBeNull();
    expect(routeWrites()).toEqual([]);
    expect(posts().map((c) => [c.body.query.match(/(\w+)\(body|(\w+) \{\n\s+\.\.\./)?.slice(1).find(Boolean), c.body.variables])).toEqual([
      ["refreshAgents", {}],
      ["setDefaultAgent", { body: { id: "dun" } }],
      ["followAgent", { body: { id: "dun" } }],
      ["setupModel", { body: { url: "https://x/v1", key: "sk", model: "m" } }],
    ]);

    older();
    routes = { "agents/default": agents, "setup-model": { provider: "p", model: "m", keySet: true } };
    await store.setDefaultAgent(H, "dun");
    expect(await store.setupModel(H, "https://x/v1", "sk", "m")).toBeNull();
    expect(routeWrites()).toEqual(["POST agents/default", "POST setup-model"]);
  });

  it("a setup's refusal is the host's words, either path", async () => {
    data = { setupModel: refusal("the provider refused the key", 400) };
    expect(await store.setupModel(H, "https://x/v1", "bad", "m")).toBe("the provider refused the key");
    older();
    routes = { "setup-model": refusal("the provider refused the key", 400) };
    expect(await store.setupModel(H, "https://x/v1", "bad", "m")).toBe("the provider refused the key");
  });
});

describe("the shares' and providers' writes", () => {
  const use = { id: "desktop:jira", kind: "mcp", host: "desktop", name: "jira", scope: "host", on: true, path: null };

  it("use, stop, edit-model and bless ask their mutations; an older host the routes", async () => {
    data = {
      useShare: use,
      stopShare: { ...use, on: false },
      editModel: { provider: "p", model: "m2", keySet: true },
      blessProvider: { provider: { name: "p", blessed: true }, agent: null },
    };
    expect(await putUse(H, { kind: "mcp", id: "desktop:jira", scope: "host" })).toEqual({ id: "desktop:jira", kind: "mcp", host: "desktop", name: "jira", scope: "host", on: true });
    expect((await stopUse(H, { kind: "mcp", id: "desktop:jira", scope: "host" })).on).toBe(false);
    expect(await editModel(H, { provider: "p", model: "m2" })).toEqual({ provider: "p", model: "m2", keySet: true });
    expect(await bless(H, "p", true)).toEqual({ name: "p", blessed: true });
    expect(routeWrites()).toEqual([]);
    expect(posts().map((c) => c.body.variables.body)).toEqual([
      { kind: "mcp", id: "desktop:jira", scope: "host" },
      { kind: "mcp", id: "desktop:jira", scope: "host" },
      { provider: "p", model: "m2" },
      { provider: "p", model: "", blessed: true },
    ]);

    older();
    routes = { "shares/use": use, "edit-model": { provider: "p", model: "m2", keySet: true }, "providers/bless": { agent: { name: "claude", noZdr: "x", blessed: true } } };
    await putUse(H, { kind: "mcp", id: "desktop:jira" });
    await stopUse(H, { kind: "mcp", id: "desktop:jira" });
    await editModel(H, { provider: "p", model: "m2" });
    expect(await blessAgent(H, "claude", true)).toEqual({ name: "claude", noZdr: "x", blessed: true });
    expect(routeWrites()).toEqual(["PUT shares/use", "DELETE shares/use", "POST edit-model", "POST providers/bless"]);
  });
});

describe("the host window's writes", () => {
  it("hide and upgrade ask their mutations, model-check its query, alone; a Long a number; an older host the routes", async () => {
    const host = { host: H, hidden: ["fake"], mcp: [], turns: "2", upgrade: null };
    data = { hideAgent: host, upgradeHost: { ...host, upgrade: { state: "waiting", since: "2026-12-27T10:00:00Z" } }, modelCheck: { ok: false, refused: true, models: null, error: null } };
    const f = await hideAgent(H, "fake", true);
    expect(f.hidden).toEqual(["fake"]);
    expect(f.turns).toBe(2);
    expect((await upgradeHost(H)).upgrade?.state).toBe("waiting");
    expect(await checkModel(H, "https://x/v1", "sk")).toEqual({ ok: false, refused: true });
    expect(routeWrites()).toEqual([]);
    expect(posts().map((c) => c.body.variables)).toEqual([{ body: { id: "fake", hidden: true } }, {}, { url: "https://x/v1", key: "sk" }]);
    expect(posts()[2].body.query.trim()).toMatch(/^query ModelCheck/);

    older();
    routes = { "host/hide": { host: H, hidden: [], mcp: [], turns: 0 }, "host/model-check": { ok: true, models: ["m"] } };
    await hideAgent(H, "fake", false);
    expect(await checkModel(H, "https://x/v1", "sk")).toEqual({ ok: true, models: ["m"] });
    expect(routeWrites()).toEqual(["POST host/hide", "POST host/model-check"]);
  });
});

describe("the trust runs", () => {
  const run = { id: "r1", script: "grant", state: "pending", summary: "grant /w", fingerprint: "K7Q2AB", fresh: "code+fingerprint", exitCode: null, draft: { canon: "Y2Fub24=", sha256: "ab", domain: "dun-trust" } };

  it("ask, deny and approve ask their mutations with the route's body; an older host the routes", async () => {
    data = { askTrust: run, denyTrust: { ...run, state: "rejected" }, approveTrust: { ...run, state: "approved", exitCode: "0" } };
    expect((await askRun(H, "grant", "/w")).id).toBe("r1");
    expect((await denyRun(H, "r1", "not now")).state).toBe("rejected");
    const ok = await deliverSigned(H, run as any, "c2ln", "ZGV2");
    expect(ok.state).toBe("approved");
    expect((ok as unknown as { exitCode: number }).exitCode).toBe(0); // a Long, a number as the route gives it
    expect(routeWrites()).toEqual([]);
    expect(posts().map((c) => c.body.variables.body)).toEqual([
      { step: "grant", arg: "/w" },
      { id: "r1", reason: "not now" },
      { id: "r1", canon: "Y2Fub24=", sig: "c2ln", device: "ZGV2", fingerprint: "K7Q2AB" },
    ]);

    older();
    routes = { "host/trust/ask": run, "host/trust/approve": { ...run, state: "approved" } };
    await askRun(H, "grant", "/w");
    await deliverSigned(H, run as any, "c2ln", "ZGV2");
    expect(routeWrites()).toEqual(["POST host/trust/ask", "POST host/trust/approve"]);
    expect(calls.at(-1)!.body).toEqual({ id: "r1", canon: "Y2Fub24=", sig: "c2ln", device: "ZGV2", fingerprint: "K7Q2AB" });
  });

  it("an approval waits out the gossip on the mutation's 409 as on the route's", async () => {
    data = { approveTrust: refusal("no approval of this run by the system yet", 409) };
    let waits = 0;
    await expect(
      deliverSigned(H, run as any, "c2ln", "ZGV2", async () => {
        waits++;
      }),
    ).rejects.toThrow("no approval");
    expect(waits).toBe(4);
    expect(posts()).toHaveLength(5);
  });
});

describe("the MCP panel's saves", () => {
  it("each scope asks its mutation, timeout a Long; an older host PUT the scope's route", async () => {
    data = { setMCPGlobal: { saved: true }, setMCPProject: { saved: true }, setMCPSession: { saved: true } };
    const t = { host: H, agent: "dun", sessionId: "s1" };
    const c = { servers: [{ id: "gh", command: "gh-mcp", timeout: 30 }], rules: "terse" };
    await saveScope(H, "global", t, undefined, c);
    await saveScope(H, "project", t, "/w/p", c);
    await saveScope(H, "session", t, undefined, { servers: [] });
    expect(routeWrites()).toEqual([]);
    expect(posts().map((x) => x.body.variables.body)).toEqual([
      { servers: [{ id: "gh", command: "gh-mcp", timeout: "30" }], rules: "terse" },
      { servers: [{ id: "gh", command: "gh-mcp", timeout: "30" }], rules: "terse", path: "/w/p" },
      { servers: [], rules: "", agent: "dun", session: "s1" },
    ]);

    older();
    routes = { "mcp/project": {} };
    await saveScope(H, "project", t, "/w/p", c);
    expect(calls.filter((x) => x.method === "PUT").map((x) => [x.url, x.body])).toEqual([[`/h/${H}/mcp/project?path=%2Fw%2Fp`, { servers: [{ id: "gh", command: "gh-mcp", timeout: 30 }], rules: "terse" }]]);
  });
});

describe("the projects' writes", () => {
  const tree = { host: H, home: "/home/x", projects: [{ path: "/w/p", name: "p", title: "p", status: "active", created: "2026-12-27T10:00:00Z" }], stored: true, allowOutsideHome: false };

  it("mark and new ask their mutations; the tree is the host's; an older host the routes", async () => {
    data = { markProject: tree, newSubproject: { path: "/w/p/x", slug: "x", title: "X", sessionId: null, node: null } };
    await markProject(H, "/w/p");
    expect(projectsOf(H)?.projects.map((n) => n.path)).toEqual(["/w/p"]);
    expect(await newSubproject(H, { parent: "/w/p", prompt: "x", start: false })).toEqual({ path: "/w/p/x", slug: "x", title: "X" });
    expect(routeWrites()).toEqual([]);
    expect(posts().map((c) => c.body.variables.body)).toEqual([{ path: "/w/p" }, { parent: "/w/p", prompt: "x", start: false }]);

    older();
    routes = { "projects/mark": tree };
    await markProject(H, "/w/q");
    expect(routeWrites()).toEqual(["POST projects/mark"]);
  });

  it("a refusal takes the mark out again, in the host's words", async () => {
    data = { markProject: refusal("/tmp is outside your home folder", 403) };
    await expect(markProject(H, "/tmp")).rejects.toThrow("/tmp is outside your home folder");
  });
});

describe("the living items' writes", () => {
  const item = { key: "k", kind: "artifact", mode: "raw", fields: [], fails: "0", version: "v2" };

  it("poke and raw ask their mutations; a 409 is a ConflictError either path; an older host the routes", async () => {
    data = { pokeLiving: item, writeLivingRaw: refusal("the file changed since v1", 409) };
    expect((await poke(H, "s1", "k"))?.version).toBe("v2");
    await expect(writeRaw(H, "s1", "k", "x", "v1")).rejects.toBeInstanceOf(ConflictError);
    expect(routeWrites()).toEqual([]);
    expect(posts().map((c) => c.body.variables.body)).toEqual([
      { session: "s1", key: "k" },
      { session: "s1", key: "k", text: "x", version: "v1" },
    ]);

    older();
    routes = { "plans/living/poke": { ...item, fails: 0 }, "plans/living/raw": refusal("the file changed since v1", 409) };
    expect((await poke(H, "s1", "k"))?.version).toBe("v2");
    await expect(writeRaw(H, "s1", "k", "x", "v1")).rejects.toBeInstanceOf(ConflictError);
    expect(routeWrites()).toEqual(["POST plans/living/poke", "POST plans/living/raw"]);
  });
});
