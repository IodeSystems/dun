// @vitest-environment happy-dom
// Nothing on a clock (docs/product.md phase 0: "the Asks view runs on the
// store with no polling of its own; nothing polls"; that view is gone, and
// the desk's ask layer reads the same models): the hosts' models, which
// their pushes keep; the lists other views still
// read (plans, sessions, the person's asks, the projects) are read again
// when a host's model changes, an event, and on no timer.

import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { onModelChange, onModelNote, readModel, resetModels } from "./store";
import { refreshPlans, resetPlansForTest, STALE_GAP_MS } from "../plans/plans";
import { chatRec } from "./testrecs";

const H = "laptop";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  resetModels();
  resetPlansForTest();
});

describe("a host's model changing", () => {
  it("is told once per change that applies, with its host; a stale push tells nothing", async () => {
    const told: string[] = [];
    const off = onModelChange((h) => told.push(h));
    onModelNote(H, { epoch: "e1", seq: 1, snapshot: true, records: [chatRec("s1", "/w", { ask: { state: "working", tree: ["s1"] } })] });
    onModelNote(H, { epoch: "e1", seq: 2, deltas: [{ seq: 2, put: chatRec("s1", "/w", { ask: { state: "done", tree: ["s1"] } }) }] });
    onModelNote(H, { epoch: "e1", seq: 2, deltas: [{ seq: 2, put: chatRec("s1", "/w", { ask: { state: "done", tree: ["s1"] } }) }] }); // stale
    off();
    expect(told).toEqual([H, H]);
  });

  it("reads the plans of a host read before again, and only of such a host", async () => {
    const reads: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
        reads.push(String(url).replace(/^.*\/h\/[^/]+\//, ""));
        if (String(url).includes("/model")) return new Response(JSON.stringify({ epoch: "e1", seq: 1, snapshot: true, records: [] }), { status: 200 });
        return new Response(JSON.stringify({ plans: [], asks: [] }), { status: 200 });
      }),
    );
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] }); // a stale read waits out STALE_GAP_MS (plansStale)
    const plansRead = () => reads.filter((r) => r === "plans").length;
    await refreshPlans(H, true);
    await readModel(H, true);
    await vi.advanceTimersByTimeAsync(STALE_GAP_MS);
    expect(plansRead()).toBe(2); // the snapshot is a change
    onModelNote(H, { epoch: "e1", seq: 2, deltas: [{ seq: 2, put: chatRec("s1", "/w") }] });
    await vi.advanceTimersByTimeAsync(STALE_GAP_MS);
    expect(plansRead()).toBe(3);
    onModelNote("other", { epoch: "e9", seq: 1, snapshot: true, records: [] });
    await vi.advanceTimersByTimeAsync(STALE_GAP_MS);
    expect(reads.filter((r) => r === "plans")).toHaveLength(3); // a host whose plans no one read: none
  });
});

describe("the ask layer's data path", () => {
  // vitest runs in desk/
  const files = ["asks/data.ts", "model/asks.ts", "model/store.ts", "model/changes.ts", "plans/plans.ts", "recent.ts", "yourasks/yourasks.ts", "projects/api.ts", "plans/QueueView.tsx", "plans/AskFullView.tsx", "notify.ts"];
  it("has no timer reading anything", () => {
    for (const f of files) expect(readFileSync("src/" + f, "utf8"), f).not.toMatch(/setInterval|POLL_MS|LIVE_MS|setTimeout\(\(\) => void refresh/);
  });
});
