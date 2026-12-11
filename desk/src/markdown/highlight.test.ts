import { describe, expect, it } from "vitest";
import { highlight } from "./highlight";

describe("highlight", () => {
  it("colours a known language and keeps every character", async () => {
    const code = 'func A() int {\n\treturn 1 // one\n}';
    const p = await highlight(code, "go");
    expect(p).not.toBeNull();
    expect(p!.map((x) => x.text).join("")).toBe(code);
    expect(p!.some((x) => x.cls.includes("tok-keyword") && x.text === "func")).toBe(true);
    expect(p!.some((x) => x.cls.includes("tok-comment"))).toBe(true);
  });
  it("finds languages by their usual fence names", async () => {
    for (const l of ["ts", "python", "sh", "json"]) expect(await highlight("x", l), l).not.toBeNull();
  });
  it("leaves unknown or unnamed languages plain", async () => {
    expect(await highlight("x", "")).toBeNull();
    expect(await highlight("x", "no-such-language")).toBeNull();
  });
});
