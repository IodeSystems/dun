import { describe, expect, it } from "vitest";
import { applyUpdate, newSession } from "../session";

(globalThis as any).location ??= { host: "test", href: "http://test/" };
const { commandOf, readPath } = await import("./ToolCard");

describe("tool calls", () => {
  it("reads a command from the raw input", () => {
    expect(commandOf({ kind: "execute", rawInput: { command: "go test ./..." } })).toBe("go test ./...");
    expect(commandOf({ kind: "execute", rawInput: { command: ["ls", "-la"] } })).toBe("ls -la");
    expect(commandOf({ kind: "read", rawInput: { path: "a" } })).toBeNull();
    expect(commandOf({ kind: "execute" })).toBeNull();
  });
  it("keeps the raw input and parts through updates", () => {
    let s = newSession("s", "a", "/w");
    s = applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "t", title: "Run", kind: "execute", rawInput: { command: "ls" } });
    s = applyUpdate(s, { sessionUpdate: "tool_call_update", toolCallId: "t", status: "completed", content: [{ type: "content", content: { type: "text", text: "a\nb" } }, { type: "terminal", terminalId: "x" }] });
    expect(s.tools.t.rawInput).toEqual({ command: "ls" });
    expect(s.tools.t.content).toEqual([{ type: "text", text: "a\nb" }, { type: "terminal", terminalId: "x" }]);
  });
  it("colours a read's output as the file it read, and nothing else's", () => {
    expect(readPath({ kind: "read", locations: [{ path: "src/a.go", line: 3 }] }, "/w/p")).toBe("/w/p/src/a.go");
    expect(readPath({ kind: "read", locations: [], rawInput: { file_path: "/x/Dockerfile" } }, "/w")).toBe("/x/Dockerfile");
    expect(readPath({ kind: "read", locations: [{ path: "a" }, { path: "b" }] }, "/w")).toBeNull();
    expect(readPath({ kind: "execute", locations: [{ path: "a.go" }], rawInput: { command: "cat a.go" } }, "/w")).toBeNull(); // output stays plain
  });
});
