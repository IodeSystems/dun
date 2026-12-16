// @vitest-environment happy-dom
// The switcher's session rows (Switcher.tsx): found by name, folder, agent,
// host and last message; folders cut from the left (ClipPath.tsx).

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { ClipPath } from "./ClipPath";
import { rowMatches } from "./Switcher";
import { readFileSync } from "node:fs";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("the switcher's search", () => {
  const sess = { kind: "session" as const, label: "dun", detail: "Fixed the relay's idle tunnels.", find: "/home/me/src/iodesystems/dun fake box" };
  it("matches a session's name, folder, agent and host fuzzily", () => {
    expect(rowMatches("dun", sess)).toBe(true);
    expect(rowMatches("iodes", sess)).toBe(true);
    expect(rowMatches("fake", sess)).toBe(true);
    expect(rowMatches("box", sess)).toBe(true);
  });
  it("matches a session by its id, as a log or a link names it", () => {
    const withId = { ...sess, find: sess.find + " 20261214-182324" };
    expect(rowMatches("20261214-182324", withId)).toBe(true);
    expect(rowMatches("182324", withId)).toBe(true);
    // Both kinds of session row put the id in what is searched.
    const src = readFileSync("src/Switcher.tsx", "utf8");
    expect(src).toContain("${s.agent} ${s.host} ${s.id}`");
    expect(src).toContain("${l.host} ${l.sessionId}");
  });
  it("matches its last message by what it contains, not by scattered letters", () => {
    expect(rowMatches("idle tunnels", sess)).toBe(true);
    expect(rowMatches("zq", sess)).toBe(false);
    expect(rowMatches("frt", { ...sess, find: "" })).toBe(false); // f…r…t is in the message, scattered
  });
  it("matches other rows on their label and detail", () => {
    expect(rowMatches("hst", { kind: "window", label: "Hosts & agents", detail: "" })).toBe(true);
    // The desk's help is one row, found by name (or by ? alone: Switcher's filter).
    const help = { kind: "window" as const, label: "Keyboard shortcuts", detail: "every key, and the settings" };
    expect(rowMatches("shortcuts", help)).toBe(true);
  });
});

describe("ClipPath", () => {
  it("shows the path from home, cut from the left, the whole path its tooltip", () => {
    const el = document.createElement("div");
    act(() => createRoot(el).render(<ClipPath path="/home/me/src/iodesystems/dun" home="/home/me" className="where" />));
    const span = el.querySelector("span.clipL.where")!;
    expect(span.getAttribute("title")).toBe("/home/me/src/iodesystems/dun");
    expect(span.querySelector("bdi")!.textContent).toBe("~/src/iodesystems/dun");
  });
  it("cuts from the left in CSS: right to left outside, the path left to right inside", () => {
    const css = readFileSync("src/styles.css", "utf8"); // vitest runs in desk/
    const rule = css.match(/\.clipL \{([^}]*)\}/)![1];
    expect(rule).toMatch(/direction: rtl/);
    expect(rule).toMatch(/text-overflow: ellipsis/);
    expect(css).toMatch(/\.clipL > bdi \{[^}]*direction: ltr/);
  });
});
