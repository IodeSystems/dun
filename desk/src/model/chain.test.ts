// A chat's chain up from the host's records (model/chain.ts): by each
// record's parent, hosted or spawned, its ask's main chat first; found by
// the chat's id, its id behind a rebuilt log, or "<agent>:<session>".
import { describe, expect, it } from "vitest";
import { chainOf, descendantsOf, kidsOf } from "./chain";
import { applyAnswer, type Rec } from "./store";
import { chatRec } from "./testrecs";

const recsOf = (rs: Rec[]) => applyAnswer(undefined, { epoch: "e", seq: 1, snapshot: true, records: rs }).model!.recs;

describe("a chat's chain up", () => {
  it("is each chat above it, the ask's main chat first", () => {
    const recs = recsOf([
      chatRec("r1", "/w", { title: "Fix the login bug" }),
      chatRec("k1", "/w/fix-login", { parent: { id: "r1" }, spawned: true }),
      chatRec("k1.2", "/w/fix-login", {
        title: "Check it",
        parent: { id: "k1" },
      }),
    ]);
    expect(chainOf(recs, "dun", "k1.2").map((u) => [u.title, u.sessionId])).toEqual([
      ["Fix the login bug", "r1"],
      ["fix-login", "k1"],
    ]);
    expect(chainOf(recs, "dun", "r1")).toEqual([]);
    expect(chainOf(recs, "dun", "nobody")).toEqual([]);
    expect(chainOf(undefined, "dun", "k1")).toEqual([]);
  });

  it("finds a chat by its id behind a rebuilt log or as another agent's, and opens each by its own", () => {
    const recs = recsOf([
      chatRec("claude:a1", "/w", {
        agent: "claude",
        title: "Ask",
        open_id: "a1",
      }),
      chatRec("d9", "/w/sub", {
        open_id: "desk9",
        parent: { id: "claude:a1" },
        spawned: true,
      }),
    ]);
    expect(chainOf(recs, "dun", "desk9")).toEqual([
      {
        id: "claude:a1",
        title: "Ask",
        agent: "claude",
        sessionId: "a1",
        cwd: "/w",
      },
    ]);
  });

  it("ends at a loop in the records", () => {
    const recs = recsOf([chatRec("a", "/w", { parent: { id: "b" } }), chatRec("b", "/w", { parent: { id: "a" } })]);
    expect(chainOf(recs, "dun", "a").map((u) => u.id)).toEqual(["b"]);
  });

  // The hierarchy from one parent field (6a): a grandchild's chain to its
  // root; a coordinator's children counted, a spawned child and a legacy
  // in-process child (an older host's record names no parent: its id does,
  // through chatParent, the one loader).
  it("reads a grandchild's chain and a coordinator's children, a legacy one's by its id", () => {
    const recs = recsOf([
      chatRec("c1", "/w", { title: "Coordinate" }),
      chatRec("o1", "/w/api", { title: "Own the API", parent: { id: "c1" } }),
      chatRec("g1", "/w/api", { title: "Write it", parent: { id: "o1" } }),
      chatRec("c1.2", "/w", { title: "Check the readme" }),
    ]);
    expect(chainOf(recs, "dun", "g1").map((u) => u.id)).toEqual(["c1", "o1"]);
    expect(chainOf(recs, "dun", "c1.2").map((u) => u.id)).toEqual(["c1"]);
    expect(kidsOf(recs, "dun", "c1")).toBe(2);
    expect(kidsOf(recs, "dun", "o1")).toBe(1);
    expect(kidsOf(recs, "dun", "g1")).toBe(0);
    expect(kidsOf(undefined, "dun", "c1")).toBe(0);
    // Every level under it, deepest first: what a close or a delete takes with it.
    expect(descendantsOf(recs, "dun", "c1").map((u) => u.id)).toEqual(["g1", "o1", "c1.2"]);
    expect(descendantsOf(recs, "dun", "o1").map((u) => u.id)).toEqual(["g1"]);
    expect(descendantsOf(recs, "dun", "g1")).toEqual([]);
  });
});
