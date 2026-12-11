import { describe, expect, it } from "vitest";
import { classify, decodeText, MAX_FILE, textBlock } from "./attach";

describe("classify", () => {
  it("takes images only from agents that take them", () => {
    expect(classify("a.png", "image/png", 10, { image: true })).toBe("image");
    expect(classify("a.png", "image/png", 10, {})).toMatch(/takes no images/);
  });
  it("takes text by type, by name and without an extension", () => {
    expect(classify("x.go", "", 10, {})).toBe("text");
    expect(classify("notes", "", 10, {})).toBe("text");
    expect(classify("a.json", "application/json", 10, {})).toBe("text");
    expect(classify("a.svg", "image/svg+xml", 10, { image: true })).toBe("text");
  });
  it("refuses the rest and the too large", () => {
    expect(classify("a.zip", "application/zip", 10, { image: true })).toMatch(/not text or an image/);
    expect(classify("big.png", "image/png", MAX_FILE + 1, { image: true })).toMatch(/larger/);
  });
});

describe("text", () => {
  it("decodes UTF-8 and refuses binary", () => {
    expect(decodeText(new TextEncoder().encode("héllo"))).toBe("héllo");
    expect(decodeText(new Uint8Array([104, 0, 105]))).toBeNull();
    expect(decodeText(new Uint8Array([0xff, 0xfe, 0x41]))).toBeNull();
  });
  it("embeds when the agent takes context, else inlines with a fence", () => {
    expect(textBlock("a b.md", "", "x", { embeddedContext: true })).toEqual({ type: "resource", resource: { uri: "attachment:///a%20b.md", mimeType: "text/plain", text: "x" } });
    expect(textBlock('a"b.md', "", "x", {}).text).toBe(`<attachment name="a'b.md">\nx\n</attachment>`);
  });
});
