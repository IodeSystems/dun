// The hosts' plans, read one at a time per host (plans.ts refreshPlans):
// a forced read is never skipped, and an older read never lands after a
// newer one; every view reads the one snapshot.
import { afterEach, beforeEach, expect, it } from "vitest";
import { markAnswered, plansNow, refreshPlans, resetPlansForTest, setPlansForTest } from "./plans";

const ask = (id: string) => ({ id, session: "d1", agent: "dun", sessionId: "d7", cwd: "/w/site", step: "2", goal: "", kind: "choose", question: "Which?", options: [{ label: "A" }, { label: "B" }] });

let gates: ((body: unknown) => void)[] = [];
beforeEach(() => {
  resetPlansForTest();
  gates = [];
  globalThis.fetch = (() => new Promise((res) => gates.push((b) => res(new Response(JSON.stringify(b), { status: 200 }))))) as any;
});
afterEach(() => resetPlansForTest());
const flush = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

it("runs a forced read once the one under way is done, never two at once", async () => {
  const first = refreshPlans("hz", true);
  void refreshPlans("hz", true); // while the first runs: after it
  void refreshPlans("hz", true); // the same one
  void refreshPlans("hz"); // fresh: nothing more
  await flush();
  expect(gates).toHaveLength(1);
  gates[0]({ asks: [ask("a")] }); // the older read, from before the answer
  await flush();
  expect(gates).toHaveLength(2);
  gates[1]({ asks: [] });
  await first;
  expect(plansNow().asks).toEqual([]); // the newer read is the last word
});

it("takes an answered ask out of the queue at once, and back when a later read still has it", async () => {
  setPlansForTest("hz", { asks: [ask("a")] });
  markAnswered("hz", "a");
  expect(plansNow().answered.map((a) => a.id)).toEqual(["a"]);
  expect(plansNow().asks.map((a) => a.id)).toEqual(["a"]); // the list is the host's until it reads
  const r = refreshPlans("hz", true);
  await flush();
  gates[0]({ asks: [ask("a")] }); // read after the mark, still open: the answer did not take
  await r;
  expect(plansNow().answered).toEqual([]);
});
