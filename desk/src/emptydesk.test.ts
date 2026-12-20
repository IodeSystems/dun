// @vitest-environment happy-dom
// The start screen's New session rows (EmptyDesk.tsx): the agent and its
// host lead, its build is a quiet line under them (docs/decisions.md "What
// opens: the signal of the thing in focus"; the walks found the version the
// loudest words on the row).
import { describe, expect, it } from "vitest";
import { buildOf, nameOf } from "./EmptyDesk";

describe("a New session row's label", () => {
  it("leads with the agent's name; the build goes under it", () => {
    expect(nameOf("dun v0.26.0-rc.2-285")).toBe("dun");
    expect(buildOf("dun v0.26.0-rc.2-285")).toBe("v0.26.0-rc.2-285");
    expect(nameOf("dun unstable v0.24.3-dev.394 · a723f97")).toBe("dun");
    expect(buildOf("dun unstable v0.24.3-dev.394 · a723f97")).toBe("unstable v0.24.3-dev.394 · a723f97");
  });

  it("keeps a label with no build as it is", () => {
    expect(nameOf("Claude Code")).toBe("Claude Code");
    expect(buildOf("Claude Code")).toBe("");
  });
});
