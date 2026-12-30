// @vitest-environment happy-dom
// The lists read again on a busy model stream (stale.ts; Carl 2026-12-30:
// opening anything was slow while he reviewed): every model push forced a
// read of GET /plans, /asks/yours, /sessions and
// /projects, so reads ran back to back.
// A push now marks each list stale; one read runs at a time, one more owed
// after it, and an owed read waits until STALE_GAP_MS after the last one
// started. A person's forced read does not wait.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { onModelNote, resetModels } from "./model/store";
import { chatRec } from "./model/testrecs";
import { refreshPlans, resetPlansForTest } from "./plans/plans";
import { refreshYours, resetYoursForTest } from "./yourasks/yourasks";
import { refreshLogged, setLoggedForTest } from "./recent";
import { refreshProjects } from "./projects/api";
import { STALE_GAP_MS } from "./stale";

const H = "hz";
const READ_MS = 50; // how long the gateway takes to answer, under test
const gets: Record<string, number> = {};
const route = (url: string) => (url.includes("/plans") ? "plans" : url.includes("/asks/yours") ? "yours" : url.includes("/sessions") ? "sessions" : url.includes("/projects") ? "projects" : "");
globalThis.fetch = (async (url: string) => {
  const r = route(String(url));
  if (!r) return new Response("", { status: 404 });
  gets[r] = (gets[r] ?? 0) + 1;
  await new Promise((res) => setTimeout(res, READ_MS)); // the gateway's answer time, under test
  return new Response(JSON.stringify({ plans: [], asks: [], items: [], sessions: [], projects: [] }), { status: 200 });
}) as any;

beforeEach(() => {
  vi.useFakeTimers();
  for (const k of Object.keys(gets)) delete gets[k];
  resetModels();
  resetPlansForTest();
  resetYoursForTest();
  setLoggedForTest(H, []);
});
afterEach(() => vi.useRealTimers());

describe("the lists on a busy model stream", () => {
  it("are each read at most once per STALE_GAP_MS for a push every 100 ms", async () => {
    void refreshPlans(H, true);
    void refreshYours(H, true);
    void refreshLogged(H, true);
    void refreshProjects(H, true);
    await vi.advanceTimersByTimeAsync(READ_MS + 1);
    for (const k of Object.keys(gets)) gets[k] = 0;
    onModelNote(H, { epoch: "e1", seq: 1, snapshot: true, records: [] });
    for (let seq = 2; seq <= 601; seq++) {
      onModelNote(H, { epoch: "e1", seq, deltas: [{ seq, put: chatRec("s1", "/w") }] }); // a model push
      await vi.advanceTimersByTimeAsync(100);
    }
    await vi.advanceTimersByTimeAsync(STALE_GAP_MS + READ_MS);
    // 600 before the stale rule: one read per push.
    for (const r of ["plans", "yours", "sessions", "projects"]) {
      expect(gets[r], r).toBeLessThanOrEqual(60_000 / STALE_GAP_MS + 1);
      expect(gets[r], r).toBeGreaterThanOrEqual(60_000 / STALE_GAP_MS - 1); // still read: a change shows within the gap and a read
    }
  });

  it("a person's read does not wait on the gap", async () => {
    void refreshPlans(H, true);
    await vi.advanceTimersByTimeAsync(READ_MS + 1);
    onModelNote(H, { epoch: "e1", seq: 1, snapshot: true, records: [] }); // marks it stale: owed, the gap not out
    const n = gets.plans;
    void refreshPlans(H, true);
    await vi.advanceTimersByTimeAsync(READ_MS + 1);
    expect(gets.plans).toBe(n + 1);
  });
});
