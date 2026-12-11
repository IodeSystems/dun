import { describe, expect, it, vi } from "vitest";
vi.mock("./store", () => ({ get: () => ({ sessions: {}, wins: {}, layout: {} }), subscribe: () => () => {} }));
import { changes } from "./chime";

describe("chime", () => {
  it("rings when a turn ends or a question appears, not on attach", () => {
    const w = { working: true };
    expect(changes({ a: w }, { a: { working: false } })).toEqual([{ key: "a", kind: "done" }]);
    expect(changes({ a: w }, { a: { working: true, ask: {} } })).toEqual([{ key: "a", kind: "ask" }]);
    expect(changes({}, { a: { working: false } })).toEqual([]);
    expect(changes({ a: { working: false } }, { a: { working: false } })).toEqual([]);
  });
  it("does not ring for an agent that exited", () => {
    expect(changes({ a: { working: true } }, { a: { working: false, ended: "the agent exited" } })).toEqual([]);
  });
});
