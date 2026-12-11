import { describe, expect, it } from "vitest";
import { colourable, guessLanguage, highlight, highlightLines, languageOfPath, MAX_CODE, MAX_LINES, splitLines } from "./highlight";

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
  it("leaves code over the size caps plain", async () => {
    expect(colourable("a\n".repeat(MAX_LINES - 1))).toBe(true);
    expect(colourable("a\n".repeat(MAX_LINES))).toBe(false);
    expect(colourable("a".repeat(MAX_CODE + 1))).toBe(false);
    expect(await highlight("x\n".repeat(MAX_LINES), "go")).toBeNull();
  });
});

describe("languageOfPath", () => {
  it("knows a file by its extension or its name", async () => {
    expect(await languageOfPath("/w/p/internal/a.go")).toBe("Go");
    expect(await languageOfPath("src/App.tsx")).toBe("TSX");
    expect(await languageOfPath("desk/src/store.ts")).toBe("TypeScript");
    expect(await languageOfPath("x/y.py")).toBe("Python");
    expect(await languageOfPath("/r/Dockerfile")).toBe("Dockerfile");
    expect(await languageOfPath("/r/Dockerfile.dev")).toBe("Dockerfile");
    expect(await languageOfPath("Containerfile")).toBe("Dockerfile");
    expect(await languageOfPath("/home/u/.bashrc")).toBe("Shell");
    expect(await languageOfPath("tsconfig.app.json")).toBe("JSON");
    expect(await languageOfPath("release/deps.json")).toBe("JSON");
    expect(await languageOfPath("CMakeLists.txt")).toBe("CMake");
  });
  it("is null for what it does not know", async () => {
    expect(await languageOfPath("Makefile")).toBeNull(); // language-data has no make mode
    expect(await languageOfPath("notes.unknownext")).toBeNull();
    expect(await languageOfPath("/w/dir/")).toBeNull();
  });
  it("colours a file's text line by line", async () => {
    const l = await highlightLines("package a\n\nfunc A() {}\n", "a.go");
    expect(l).toHaveLength(4);
    expect(l![0].some((p) => p.cls.includes("tok-keyword") && p.text === "package")).toBe(true);
    expect(l![1]).toEqual([]);
    expect(await highlightLines("all: x", "Makefile")).toBeNull();
    expect(splitLines([{ text: "a", cls: "" }, { text: "\n", cls: "\n" }, { text: "b", cls: "x" }])).toEqual([[{ text: "a", cls: "" }], [{ text: "b", cls: "x" }]]);
  });
});

describe("guessLanguage", () => {
  it("reads a shebang", () => {
    expect(guessLanguage("#!/bin/bash\nset -e")).toBe("sh");
    expect(guessLanguage("#!/usr/bin/env python3\nprint(1)")).toBe("python");
    expect(guessLanguage("#!/usr/bin/env -S node --flag\n1")).toBe("javascript");
    expect(guessLanguage("#!/usr/bin/weird\n")).toBe("");
  });
  it("takes JSON only when it parses", () => {
    expect(guessLanguage('{"a": [1, 2]}')).toBe("json");
    expect(guessLanguage("[1, 2]\n")).toBe("json");
    expect(guessLanguage("{ a: 1 }")).toBe("");
    expect(guessLanguage("[x] done")).toBe("");
  });
  it("leaves anything else plain", () => {
    expect(guessLanguage("func A() {}")).toBe("");
    expect(guessLanguage("")).toBe("");
    expect(guessLanguage("42")).toBe("");
  });
});
