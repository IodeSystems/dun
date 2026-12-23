// @vitest-environment happy-dom
// A change is drawn at once and holds only when the host says so
// (model/changes.ts, model/asks.ts, asks/AsksView.tsx AskRow; docs/model.md
// "Pending and loading"; docs/product.md phase 0 step 8): the desk's own
// change pending from the click until the host acknowledges it, refused
// failed in place with Retry; a host's record pending, failed or loading
// drawn as such, a loading one in its shape and never as done. Nothing
// here polls: the desk reads the model again only when its connection
// opens again, from its seq.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { asksFromModels } from "./asks";
import { changesNow, resetChanges } from "./changes";
import { applyAnswer, modelOf, modelReconnected, readModel, resetModels, type Rec } from "./store";
import { overlayChanges } from "../asks/data";
import { AskRow } from "../asks/AsksView";
import { answerAsk } from "../plans/plans";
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

let roots: Root[] = [];
async function shown(node: React.ReactNode) {
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  roots.push(root);
  await act(async () => root.render(node));
  return el;
}
const button = (el: HTMLElement, name: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === name);

/** A fetch whose answers the test gives, one call at a time. */
function heldFetch() {
  const calls: { url: string; body: any; answer: (status: number, body: string) => void }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(
      (url: string, init?: RequestInit) =>
        new Promise<Response>((resolve) => {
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
  act(() => roots.forEach((r) => r.unmount()));
  roots = [];
  document.body.innerHTML = "";
  resetChanges();
  resetModels();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("the desk's own change", () => {
  it("is pending from the click until the host acknowledges it, then gone", async () => {
    const calls = heldFetch();
    const sent = answerAsk(H, { id: "p1", approve: true });
    expect(drawn().pending).toEqual({ what: "approve", error: undefined, retry: undefined });
    const row = await shown(<ul><AskRow a={drawn()} now={Date.parse("2026-12-23T10:00:00Z")} /></ul>);
    expect(row.textContent).toContain("Approve · sending…");
    expect(row.textContent).not.toContain("Approve ›"); // the need's act is not offered again meanwhile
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
    await act(async () => {
      calls[0].answer(500, "the engine did not take it");
      await sent.catch(() => {});
    });
    const a = drawn();
    expect(a.pending?.error).toBe("the engine did not take it");
    expect(a.state).toBe("needs"); // in place: still where it was
    const row = await shown(<ul><AskRow a={a} now={0} /></ul>);
    expect(row.textContent).toContain("Not done: approve · the engine did not take it");
    const retry = button(row, "Retry")!;
    expect(retry).toBeTruthy();
    expect(retry.closest("li")!.lastElementChild).toBe(retry); // on the right
    await act(async () => retry.click());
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
    await act(async () => {
      calls[0].answer(404, "already answered");
      await sent.catch(() => {});
    });
    expect(changesNow()).toHaveLength(0);
  });
});

describe("the host's record states", () => {
  it("draws a question pending on its host with a quiet mark, and failed with its reason and a Retry that asks the host again", async () => {
    const pend = { kind: "answer", what: "approve", by: you, at: "2026-12-23T10:00:00Z", op: { id: "p1", approve: true } };
    const [p] = asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1", { state: "pending", pending: pend })]);
    expect(p.pending).toEqual({ what: "approve" });
    const [f] = asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1", { state: "failed", pending: { ...pend, error: "the step is gone" } })]);
    expect(f.pending?.error).toBe("the step is gone");
    const calls = heldFetch();
    const row = await shown(<ul><AskRow a={f} now={0} /></ul>);
    await act(async () => button(row, "Retry")!.click());
    expect(calls.map((c) => c.body)).toEqual([{ id: "p1", approve: true }]);
  });

  it("draws a chat loading in its shape (its title, its place), marked loading, never as done", async () => {
    const [a] = asksOf([chat("s1", { state: "done" }, { state: "loading" })]);
    expect(a.loading).toBe(true);
    expect(a.state).toBe("working");
    expect(a.title).toBe("Fix the login");
    const row = await shown(<ul><AskRow a={a} now={0} /></ul>);
    expect(row.textContent).toContain("Fix the login");
    expect(row.textContent).toContain("loading…");
    expect(row.textContent).not.toContain("done");
    const [b] = asksOf([chat("s1", { state: "done" })]);
    expect(b.loading).toBeUndefined();
    expect(b.state).toBe("done"); // loaded: as it is
  });

  it("draws a state it does not know as confirmed", () => {
    const [a] = asksOf([chat("s1", { state: "needs", need: "approve", needs: ["q:p1"] }), question("p1", "s1", { state: "frozen" })]);
    expect(a.pending).toBeUndefined();
    expect(a.loading).toBeUndefined();
  });
});

describe("reading the model again", () => {
  it("only when the connection opens again, and from the desk's seq", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        urls.push(url);
        const snap = !url.includes("since=");
        return new Response(JSON.stringify(snap ? { epoch: "e1", seq: 7, snapshot: true, records: [chat("s1", { state: "working" })] } : { epoch: "e1", seq: 8, deltas: [{ seq: 8, put: chat("s1", { state: "done" }, { version: 2 }) }] }), { status: 200 });
      }),
    );
    await modelReconnected(H); // not read yet: nothing to resume
    expect(urls).toEqual([]);
    await readModel(H);
    await modelReconnected(H);
    expect(urls).toEqual(["/h/laptop/model", "/h/laptop/model?since=7&epoch=e1"]);
    expect(modelOf(H)!.seq).toBe(8);
  });
});
