import { describe, expect, it } from "vitest";
import { applyUpdate, newSession } from "../session";

(globalThis as any).location ??= { host: "test", href: "http://test/" };
const { commandOf } = await import("./ToolCard");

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
});
