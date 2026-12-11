import { describe, expect, it } from "vitest";
import { rank, score, splitLine } from "./fuzzy";
import { incoming, insertedRanges, textOf } from "./merge";

const apply = (mine: string, r: ReturnType<typeof incoming>) => (r.kind === "apply" ? r.changes.apply(textOf(mine)).toString() : null);

describe("incoming text", () => {
  const base = "one\ntwo\nthree\nfour\n";
  it("is nothing when the buffer has it", () => {
    expect(incoming(base, "x", "x").kind).toBe("same");
  });
  it("applies to a clean buffer, which stays clean", () => {
    const theirs = "one\nTWO\nthree\nfour\nfive\n";
    const r = incoming(base, base, theirs);
    expect(r.kind).toBe("apply");
    expect(apply(base, r)).toBe(theirs);
    expect(r.kind === "apply" && r.dirtyAfter).toBe(false);
    expect(r.kind === "apply" && insertedRanges(r.changes).length).toBeGreaterThan(0);
  });
  it("merges into unsaved changes on other lines, which stay unsaved", () => {
    const mine = "ONE\ntwo\nthree\nfour\n";
    const theirs = "one\ntwo\nthree\nFOUR\n";
    const r = incoming(base, mine, theirs);
    expect(r.kind).toBe("apply");
    expect(apply(mine, r)).toBe("ONE\ntwo\nthree\nFOUR\n");
    expect(r.kind === "apply" && r.dirtyAfter).toBe(true);
  });
  it("clashes on the same line", () => {
    expect(incoming(base, "one\ntwo!\nthree\nfour\n", "one\n!two\nthree\nfour\n").kind).toBe("clash");
  });
  it("clashes on insertions at the same place", () => {
    expect(incoming(base, "one\nA\ntwo\nthree\nfour\n", "one\nB\ntwo\nthree\nfour\n").kind).toBe("clash");
  });
  it("clashes when the file was emptied under unsaved changes", () => {
    expect(incoming(base, base + "more\n", "").kind).toBe("clash");
  });
});

describe("the finder's matching", () => {
  it("matches subsequences, not others", () => {
    expect(score("abc", "a/b/c.ts")).not.toBeNull();
    expect(score("cba", "a/b/c.ts")).toBeNull();
    expect(score("", "x")).toBe(0);
  });
  it("ranks the file's name and runs first", () => {
    const paths = ["internal/acpgw/server.go", "desk/src/Switcher.tsx", "docs/serve.md", "internal/server/x.go"];
    expect(rank("server", paths)[0]).toBe("internal/acpgw/server.go");
    expect(rank("swi", paths)[0]).toBe("desk/src/Switcher.tsx");
    expect(rank("agw", paths)).toContain("internal/acpgw/server.go");
  });
  it("takes a line after a colon", () => {
    expect(splitLine("a.go:12")).toEqual({ query: "a.go", line: 12 });
    expect(splitLine("a.go")).toEqual({ query: "a.go" });
  });
});
