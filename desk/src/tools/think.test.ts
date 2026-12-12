import { existsSync, readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { boldTitle, demoteStepHeads, thinkHeadline, thinkTitle } from "./think";
import own from "./thinktitle.json";

// A thought's title cases: the TUI's (internal/tui/thinkfold_test.go,
// TestThinkHeadline) as they were, the plain-heading rule's (USER
// 2026-12-11), one JSON shape: [{name, text, live, want}] with want the
// folded line (thinkHeadline). The TUI's own file, when it is there, is
// held to the same rules, so the terminal and the desk cannot drift.
interface Case {
  name: string;
  text: string;
  live: boolean;
  want: string;
}
const tuiFile = new URL("../../../internal/tui/testdata/thinktitle.json", import.meta.url);
const tui: Case[] = existsSync(tuiFile) ? JSON.parse(readFileSync(tuiFile, "utf8")) : [];

describe("a thought's title (thinktitle.json)", () => {
  it.each((own as Case[]).map((c) => [c.name, c] as const))("%s", (_n, c) => {
    expect(thinkHeadline(c.text, c.live)).toBe(c.want);
  });
  it.skipIf(tui.length === 0).each(tui.map((c) => [c.name, c] as const))("the TUI's: %s", (_n, c) => {
    expect(thinkHeadline(c.text, c.live)).toBe(c.want);
  });
  it("thinkTitle is empty when the thought names no step", () => {
    expect(thinkTitle("Let me look", true)).toBe("");
    expect(thinkTitle("#### Plan\nbody", false)).toBe("");
  });
  it("boldTitle: a line that is only a bold span", () => {
    expect(boldTitle("**Read  the\tconfig**")).toBe("Read the config");
    expect(boldTitle("__Plan:__")).toBe("Plan");
    expect(boldTitle("**open")).toBe("");
    expect(boldTitle("plain")).toBe("");
  });
});

describe("a reply's leaked step headings (the TUI's demoteStepHeads case)", () => {
  it("are plain italic lines, fenced code and real headings kept", () => {
    const src = "# Thinking: Found a live port\nthe default is `9000`\n\n# Summary: `bin/report` uses it\n\n```\n# Thinking: in code\n```\n\n# Real heading";
    const got = demoteStepHeads(src);
    for (const want of ["*Thinking:* Found a live port", "*Summary:* `bin/report` uses it", "# Thinking: in code", "# Real heading"]) expect(got).toContain(want);
    expect(got).not.toContain("# Thinking: Found");
    expect(demoteStepHeads("no headings")).toBe("no headings");
  });
});
