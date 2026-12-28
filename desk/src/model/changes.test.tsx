// @vitest-environment happy-dom
// A change is laid over the asks at once and holds only when the host says so
// (model/changes.ts, model/asks.ts, asks/data.ts overlayChanges; docs/model.md
// "Pending and loading"; docs/product.md phase 0 step 8): the desk's own
// change pending from the click until the host acknowledges it, refused
// failed in place with a retry; a host's record pending, failed or loading
// read as such, a loading one in its shape and never as done. (The Asks
// view's row drew these; since phase h the side bar's row does:
// nav/homes.test.tsx.) Nothing
// here polls: the desk reads the model again only when its connection
// opens again, from its seq.

import { act } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { asksFromModels } from "./asks";
import { changesNow, resetChanges } from "./changes";
import { applyAnswer, modelOf, modelReconnected, readModel, resetModels, type Rec } from "./store";
import { overlayChanges } from "../asks/data";
import { answerAsk } from "../plans/plans";
import { resetGql } from "../gql/client";
import { gatModel } from "../gql/testgat";
import type { Ask, Context } from "../asks/model";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const H = "laptop";
const greet: Context = { host: H, path: "/home/sam/greet", title: "greet" };
const you = { kind: "person", id: "you" };
const agent = (id: string) => ({ kind: "agent", id });

const chat = (id: string, ask: any, x: Partial<Rec> = {}): Rec => ({
  id,
  type: "chat",
  version: 1,
  owner: you,
  by: agent(id),
  at: "2026-12-23T10:00:00Z",
  body: { title: "Fix the login", cwd: greet.path, agent: "dun", light: { run: "idle" }, ask: { tree: [id], ...ask }, updated: "2026-12-23T10:00:00Z" },
  ...x,
});

const question = (id: string, session: string, x: Partial<Rec> = {}): Rec => ({
  id: "q:" + id,
  type: "artifact",
  kind: "question",
  version: 1,
  owner: agent(session),
  by: agent(session),
  at: "2026-12-23T10:00:00Z",
  body: { title: "Approve welcome.md?", size: "review", state: "open", asking: { chat: session }, ask: { id, session, step: "1", kind: "approve", question: "Approve welcome.md?" } },
  ...x,
});

const asksOf = (recs: Rec[]): Ask[] => asksFromModels([greet], { [H]: applyAnswer(undefined, { epoch: "e1", seq: 1, snapshot: true, records: recs }).model! });
const needsYou = () => asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1")]);
const drawn = () => overlayChanges(needsYou(), changesNow())[0];


/** A fetch whose answers the test gives, one call at a time. The host's
 *  path has no /api/ (an older host: the routes), unless api. */
function heldFetch(api = false) {
  const calls: { url: string; body: any; answer: (status: number, body: string) => void }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(
      (url: string, init?: RequestInit) =>
        new Promise<Response>((resolve) => {
          if (!api && url.endsWith("/api/graphql")) return resolve(new Response("404 page not found", { status: 404 }));
          calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined, answer: (status, body) => resolve(new Response(body, { status })) });
        }),
    ),
  );
  return calls;
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout"] }); // the answer's "sent" moment reads the plans again later: not in these tests
});

afterEach(() => {
  resetChanges();
  resetModels();
  resetGql();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

/** Lets the promises run until calls has n (the 404 of /api/ first, on an older host). */
async function reached(calls: unknown[], n: number) {
  for (let i = 0; i < 50 && calls.length < n; i++) await Promise.resolve();
}

describe("the desk's own change", () => {
  it("is pending from the click until the host acknowledges it, then gone", async () => {
    const calls = heldFetch();
    const sent = answerAsk(H, { id: "p1", approve: true });
    expect(drawn().pending).toEqual({ what: "approve", error: undefined, retry: undefined });
    await reached(calls, 1);
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/h/laptop/plans/answer");
    await act(async () => {
      calls[0].answer(200, JSON.stringify({ sent: "step 1: approved" }));
      await sent;
    });
    expect(changesNow()).toHaveLength(0);
    expect(drawn().pending).toBeUndefined();
  });

  it("refused, is failed in place with the reason, and Retry asks again as the same change", async () => {
    const calls = heldFetch();
    const sent = answerAsk(H, { id: "p1", approve: true });
    await reached(calls, 1);
    await act(async () => {
      calls[0].answer(500, "the engine did not take it");
      await sent.catch(() => {});
    });
    const a = drawn();
    expect(a.pending?.error).toBe("the engine did not take it");
    expect(a.state).toBe("needs"); // in place: still where it was
    expect(a.pending?.retry).toBeTruthy();
    await act(async () => a.pending!.retry!());
    expect(calls).toHaveLength(2);
    expect(calls[1].body).toEqual({ id: "p1", approve: true });
    expect(drawn().pending).toEqual({ what: "approve", error: undefined, retry: undefined }); // pending again
    await act(async () => {
      calls[1].answer(200, "{}");
      await Promise.resolve();
    });
    await act(async () => {
      await Promise.resolve();
    });
    expect(changesNow()).toHaveLength(0);
  });

  it("answered elsewhere already (gone), is dropped, not failed", async () => {
    const calls = heldFetch();
    const sent = answerAsk(H, { id: "p1", approve: true });
    await reached(calls, 1);
    await act(async () => {
      calls[0].answer(404, "already answered");
      await sent.catch(() => {});
    });
    expect(changesNow()).toHaveLength(0);
  });

  it("where the path serves /api/: the mutation answerPlan, its 404 gone, another refusal failed in place", async () => {
    const calls = heldFetch(true);
    const sent = answerAsk(H, { id: "p1", approve: true });
    await reached(calls, 1);
    expect(calls[0].url).toBe("/h/laptop/api/graphql");
    expect(calls[0].body.query).toContain("answerPlan(body: $body)");
    expect(calls[0].body.variables).toEqual({ body: { id: "p1", approve: true } });
    await act(async () => {
      calls[0].answer(200, JSON.stringify({ data: { dun: { v1: { answerPlan: { sent: "step 1: approved" } } } } }));
      await sent;
    });
    expect(await sent).toBe("step 1: approved");
    expect(changesNow()).toHaveLength(0);

    const refused = answerAsk(H, { id: "p1", approve: true });
    await reached(calls, 2);
    await act(async () => {
      calls[1].answer(200, JSON.stringify({ errors: [{ message: "the engine did not take it", extensions: { status: 400 } }] }));
      await refused.catch(() => {});
    });
    expect(drawn().pending?.error).toBe("the engine did not take it");
    expect(drawn().state).toBe("needs");
    resetChanges();

    const gone = answerAsk(H, { id: "p1", approve: true });
    await reached(calls, 3);
    await act(async () => {
      calls[2].answer(200, JSON.stringify({ errors: [{ message: "no such ask: it was answered or cancelled", extensions: { status: 404 } }] }));
      await gone.catch(() => {});
    });
    expect(changesNow()).toHaveLength(0);
  });
});

describe("the host's record states", () => {
  it("reads a question pending on its host, and failed with its reason and a retry that asks the host again", async () => {
    const pend = { kind: "answer", what: "approve", by: you, at: "2026-12-23T10:00:00Z", op: { id: "p1", approve: true } };
    const [p] = asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1", { state: "pending", pending: pend })]);
    expect(p.pending).toEqual({ what: "approve" });
    const [f] = asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1", { state: "failed", pending: { ...pend, error: "the step is gone" } })]);
    expect(f.pending?.error).toBe("the step is gone");
    const calls = heldFetch();
    await act(async () => f.pending!.retry!());
    expect(calls.map((c) => c.body)).toEqual([{ id: "p1", approve: true }]);
  });

  it("reads a chat loading in its shape (its title, its place), marked loading, never as done", async () => {
    const [a] = asksOf([chat("s1", { state: "done" }, { state: "loading" })]);
    expect(a.loading).toBe(true);
    expect(a.state).toBe("working");
    expect(a.title).toBe("Fix the login");
    const [b] = asksOf([chat("s1", { state: "done" })]);
    expect(b.loading).toBeUndefined();
    expect(b.state).toBe("done"); // loaded: as it is
  });

  it("reads a state it does not know as confirmed", () => {
    const [a] = asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1", { state: "frozen" })]);
    expect(a.pending).toBeUndefined();
    expect(a.loading).toBeUndefined();
  });
});

describe("reading the model again", () => {
  const snap = { epoch: "e1", seq: 7, snapshot: true, records: [chat("s1", { state: "working" })] };
  const after7 = { epoch: "e1", seq: 8, deltas: [{ seq: 8, put: chat("s1", { state: "done" }, { version: 2 }) }] };

  it("only when the connection opens again, and from the desk's seq: the query model where the path serves /api/", async () => {
    const asked: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        const b = JSON.parse(String(init?.body));
        asked.push(`${init?.method} ${url} ${JSON.stringify(b.variables)}`);
        return new Response(JSON.stringify({ data: { dun: { v1: { model: gatModel(b.variables.since ? after7 : snap) } } } }), { status: 200 });
      }),
    );
    await modelReconnected(H); // not read yet: nothing to resume
    expect(asked).toEqual([]);
    await readModel(H);
    await modelReconnected(H);
    expect(asked).toEqual(["POST /h/laptop/api/graphql {}", 'POST /h/laptop/api/graphql {"since":"7","epoch":"e1"}']);
    expect(modelOf(H)!.seq).toBe(8);
    expect(modelOf(H)!.recs.get("s1")).toEqual(chat("s1", { state: "done" }, { version: 2 }));
  });

  it("GET /model where the path answers /api/ with 404 (an older host or gateway), and /api/ is not asked again", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        urls.push(url);
        if (url.endsWith("/api/graphql")) return new Response("404 page not found", { status: 404 });
        return new Response(JSON.stringify(url.includes("since=") ? after7 : snap), { status: 200 });
      }),
    );
    await readModel(H);
    await modelReconnected(H);
    expect(urls).toEqual(["/h/laptop/api/graphql", "/h/laptop/model", "/h/laptop/model?since=7&epoch=e1"]);
    expect(modelOf(H)!.seq).toBe(8);
  });
});
