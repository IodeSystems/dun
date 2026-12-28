// A tool call's ACP updates as rows (acprows.ts).
import { describe, expect, it } from "vitest";
import { acpRow } from "./acprows";

describe("acpRow", () => {
  it("a tool_call says started and what it set", () => {
    const r = acpRow({ sessionUpdate: "tool_call", toolCallId: "t1", title: "Read unsupervised.go", kind: "read", status: "pending", locations: [{ path: "/w/a.go" }], rawInput: { path: "/w/a.go" } });
    expect(r.what).toBe("started");
    expect(r.parts).toEqual(["pending", 'title "Read unsupervised.go"', "read", "1 location", "input 18 B"]);
  });

  it("an update counts its content by type, with its size", () => {
    const r = acpRow({ sessionUpdate: "tool_call_update", toolCallId: "t1", status: "completed", content: [{ type: "content" }, { type: "content" }, { type: "diff" }], rawOutput: { exitCode: 0 } });
    expect(r.what).toBe("update");
    expect(r.parts[0]).toBe("completed");
    expect(r.parts[1]).toMatch(/^2 content, diff · \d+ B$/);
    expect(r.parts[2]).toBe("output 14 B");
  });

  it("an update with only its id says so", () => {
    expect(acpRow({ sessionUpdate: "tool_call_update", toolCallId: "t1" })).toEqual({ what: "update", parts: ["no fields"] });
  });
});
