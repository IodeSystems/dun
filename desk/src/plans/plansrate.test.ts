// @vitest-environment happy-dom
// GET /plans on a busy model stream (Carl 2026-12-30: opening anything was
// slow while he reviewed): every model push marked the host's lists stale
// and forced a read, so reads ran back to back. A push now marks the host
// stale; one read runs at a time, one more owed after it, and an owed read
// waits until STALE_GAP_MS after the last one started. A person's forced
// read (opening an ask, an answer) does not wait.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { plansStale, refreshPlans, resetPlansForTest, STALE_GAP_MS } from "./plans";

const READ_MS = 50; // how long the gateway takes to answer GET /plans
let gets = 0;
globalThis.fetch = (async (url: string) => {
  if (String(url).endsWith("/plans")) {
    gets++;
    await new Promise((r) => setTimeout(r, READ_MS)); // the gateway's answer time, under test
    return new Response(JSON.stringify({ plans: [], asks: [] }), { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

beforeEach(() => {
  vi.useFakeTimers();
  gets = 0;
  resetPlansForTest();
});
afterEach(() => vi.useRealTimers());

describe("GET /plans on a busy model stream", () => {
  it("is read at most once per STALE_GAP_MS for pushes every 100 ms, a forced read at once", async () => {
    void refreshPlans("hz", true);
    await vi.advanceTimersByTimeAsync(READ_MS + 1);
    gets = 0;
    for (let t = 0; t < 60_000; t += 100) {
      plansStale("hz"); // a model push
      await vi.advanceTimersByTimeAsync(100);
    }
    await vi.advanceTimersByTimeAsync(STALE_GAP_MS + READ_MS);
    const perMin = gets; // 600 before plansStale: one read per push
    expect(perMin).toBeLessThanOrEqual(60_000 / STALE_GAP_MS + 1);
    expect(perMin).toBeGreaterThanOrEqual(60_000 / STALE_GAP_MS - 1); // still read: a new ask shows within the gap and a read
    // A person's read does not wait on the gap: it runs once the one under way ends.
    plansStale("hz");
    await vi.advanceTimersByTimeAsync(1);
    const n = gets;
    void refreshPlans("hz", true);
    await vi.advanceTimersByTimeAsync(READ_MS * 2 + 2);
    expect(gets).toBeGreaterThan(n);
  });
});
