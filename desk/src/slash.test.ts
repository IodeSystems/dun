import { describe, expect, it } from "vitest";
import { toCommand } from "./session";
import { commandIn, matchCommands, slashQuery } from "./slash";

const cmds = [
  { name: "model", description: "Pick the model" },
  { name: "compact", description: "Fold the conversation" },
  { name: "rag-setup", description: "Set up search", hint: "index name" },
  { name: "mcp", description: "Tool servers" },
];

describe("slash commands", () => {
  it("shows the menu only while the name is typed", () => {
    expect(slashQuery("/mo", 3)).toBe("mo");
    expect(slashQuery("/", 1)).toBe("");
    expect(slashQuery("/model x", 8)).toBeNull();
    expect(slashQuery("hi /x", 5)).toBeNull();
    expect(slashQuery("/model x", 3)).toBe("mo");
  });
  it("ranks prefix, word, substring, description", () => {
    expect(matchCommands(cmds, "m").map((c) => c.name)).toEqual(["mcp", "model"]);
    expect(matchCommands(cmds, "mp").map((c) => c.name)).toEqual(["compact"]);
    expect(matchCommands(cmds, "set").map((c) => c.name)).toEqual(["rag-setup"]);
    expect(matchCommands(cmds, "fold").map((c) => c.name)).toEqual(["compact"]);
    expect(matchCommands(cmds, "").length).toBe(4);
  });
  it("finds the command a prompt starts with", () => {
    expect(commandIn("/rag-setup docs", cmds)?.hint).toBe("index name");
    expect(commandIn("rag-setup", cmds)).toBeUndefined();
  });
  it("reads ACP's command shapes", () => {
    expect(toCommand({ name: "plan", description: "d", input: { hint: "what" } })).toEqual({ name: "plan", description: "d", hint: "what" });
    expect(toCommand({ name: "/x" })).toEqual({ name: "x", description: undefined, hint: undefined });
    expect(toCommand({})).toBeNull();
  });
});
