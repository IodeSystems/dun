// The desk's gat client (gql/client.ts): the calls of one tick to one host
// go in one POST, gat's JSON-array batch; a call marked alone goes by
// itself; a 404 or 405 means the old routes until the host's version changes; a
// field's error is the call's.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { apiAbsent, GqlError, gql, hostVersions, NoAPI, resetGql } from "./client";
import { ModelDocument } from "./graphql";

interface Post {
  url: string;
  body: any;
}

let posts: Post[] = [];
let answer: (p: Post) => Response;

beforeEach(() => {
  vi.useFakeTimers();
  posts = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const p = { url, body: JSON.parse(String(init?.body)) };
      posts.push(p);
      return answer(p);
    }),
  );
});

afterEach(() => {
  resetGql();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
const model = (epoch: string) => ({ dun: { v1: { model: { host: "h", schema: "1", epoch, seq: "1", snapshot: true, records: [], deltas: null } } } });
/** Answers each document with a model whose epoch is its variables' epoch. */
const echo = (p: Post) => (Array.isArray(p.body) ? json(p.body.map((d: any) => ({ data: model(d.variables.epoch) }))) : json({ data: model(p.body.variables.epoch) }));

describe("coalescing", () => {
  it("sends the calls of one tick to one host as one JSON-array batch, each its own answer; another host its own POST", async () => {
    answer = echo;
    const [a, b, c] = await Promise.all([
      gql("hz", ModelDocument, { epoch: "a" }),
      gql("hz", ModelDocument, { epoch: "b" }),
      gql("box", ModelDocument, { epoch: "c" }),
    ]);
    expect([a.dun.v1.model?.epoch, b.dun.v1.model?.epoch, c.dun.v1.model?.epoch]).toEqual(["a", "b", "c"]);
    expect(posts.map((p) => [p.url, Array.isArray(p.body) ? p.body.length : 1])).toEqual([
      ["/h/hz/api/graphql", 2],
      ["/h/box/api/graphql", 1],
    ]);
    expect(posts[0].body[0]).toEqual({ query: ModelDocument.toString(), variables: { epoch: "a" } });
  });

  it("sends a call marked alone by itself, and the next tick's calls in a POST of their own", async () => {
    answer = echo;
    await Promise.all([gql("hz", ModelDocument, { epoch: "slow" }, { alone: true }), gql("hz", ModelDocument, { epoch: "a" }), gql("hz", ModelDocument, { epoch: "b" })]);
    await gql("hz", ModelDocument, { epoch: "later" });
    expect(posts.map((p) => (Array.isArray(p.body) ? p.body.map((d: any) => d.variables.epoch) : [p.body.variables.epoch]))).toEqual([["slow"], ["a", "b"], ["later"]]);
  });
});

describe("the path decides", () => {
  it("a 404 is the old routes for every call in it, remembered until the host's version changes", async () => {
    answer = () => new Response("404 page not found", { status: 404 });
    hostVersions([{ name: "hz", version: "v0.30.0" }]);
    const got = await Promise.allSettled([gql("hz", ModelDocument, {}), gql("hz", ModelDocument, {})]);
    expect(got.map((g) => g.status === "rejected" && g.reason instanceof NoAPI)).toEqual([true, true]);
    expect(apiAbsent("hz")).toBe(true);
    await expect(gql("hz", ModelDocument, {})).rejects.toBeInstanceOf(NoAPI);
    expect(posts).toHaveLength(1); // not asked again
    hostVersions([{ name: "hz", version: "v0.30.0" }, { name: "hz" }]); // the same version, or none known: still the old routes
    expect(apiAbsent("hz")).toBe(true);
    hostVersions([{ name: "hz", version: "v0.31.0" }]);
    expect(apiAbsent("hz")).toBe(false);
    answer = echo;
    await expect(gql("hz", ModelDocument, { epoch: "e" })).resolves.toEqual(model("e"));
    expect(posts).toHaveLength(2);
  });

  it("a 405 (an older gateway's desk files refusing the POST with \"GET\") is the old routes, as a 404", async () => {
    answer = () => new Response("GET", { status: 405 });
    hostVersions([{ name: "hz", version: "v0.26.0-rc.2.dev.600" }]);
    await expect(gql("hz", ModelDocument, {})).rejects.toBeInstanceOf(NoAPI);
    expect(apiAbsent("hz")).toBe(true);
  });

  it("a field's error is its call's, with its status; the batch's other call gets its data", async () => {
    answer = (p) => json([{ data: null, errors: [{ message: "dund isn't usable on hz: the host is in setup mode", extensions: { status: 503 } }] }, { data: model(p.body[1].variables.epoch) }]);
    const [bad, good] = await Promise.allSettled([gql("hz", ModelDocument, { epoch: "x" }), gql("hz", ModelDocument, { epoch: "y" })]);
    expect(bad.status === "rejected" && bad.reason instanceof GqlError && bad.reason.status === 503 && /setup mode/.test(bad.reason.message)).toBe(true);
    expect(good.status === "fulfilled" && good.value.dun.v1.model?.epoch).toBe("y");
    expect(apiAbsent("hz")).toBe(false);
  });

  it("another HTTP error fails the calls and is not the old routes", async () => {
    answer = () => new Response("host hz is unreachable: timed out", { status: 502 });
    const e = await gql("hz", ModelDocument, {}).catch((x) => x);
    expect(e instanceof GqlError && e.status === 502 && e.message).toBe("host hz is unreachable: timed out");
    expect(apiAbsent("hz")).toBe(false);
  });
});
