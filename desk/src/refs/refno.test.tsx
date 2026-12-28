// @vitest-environment happy-dom
// A path the host will not open (refs/RefLink.tsx NoOpen): its reason shows
// on hover, on focus and after a long press on touch, and hides again.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
vi.mock("../net", () => ({ gwFetch: () => new Promise(() => {}), gwSocket: () => ({}) }));

const { Markdown } = await import("../markdown/Markdown");
const { putAnswer, resetAnswers } = await import("./resolve");
const { parseCand } = await import("./scan");

let root: Root;
let el: HTMLDivElement;
beforeEach(() => {
  vi.useFakeTimers();
  resetAnswers();
  putAnswer("VAY", "/w", parseCand("/w/gone.go:9")!, { ok: false, why: "not found", path: "/w/gone.go" });
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
  act(() => root.render(<Markdown text="see `/w/gone.go:9`" cwd="/w" host="VAY" />));
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  vi.useRealTimers();
});

const span = () => el.querySelector(".refNo") as HTMLElement;
const tip = () => el.querySelector(".refWhy") as HTMLElement;

describe("a path the host will not open", () => {
  it("is quiet text, not a link", () => {
    expect(el.querySelector("a")).toBeNull();
    expect(span().textContent).toContain("/w/gone.go:9");
    expect(tip().hidden).toBe(true);
    expect(span().getAttribute("aria-describedby")).toBe(tip().id);
  });
  it("shows the reason on hover and on focus", () => {
    act(() => void span().dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    expect(tip().hidden).toBe(false);
    expect(tip().textContent).toBe("Not found on VAY");
    act(() => void span().dispatchEvent(new MouseEvent("mouseout", { bubbles: true })));
    expect(tip().hidden).toBe(true);
    act(() => span().focus());
    expect(tip().hidden).toBe(false);
    act(() => span().blur());
    expect(tip().hidden).toBe(true);
  });
  it("shows the reason after a long press on touch, not a tap", () => {
    const down = () => span().dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, pointerType: "touch" }));
    const up = () => span().dispatchEvent(new PointerEvent("pointerup", { bubbles: true, pointerType: "touch" }));
    act(() => void down());
    act(() => void up());
    act(() => void vi.advanceTimersByTime(1000));
    expect(tip().hidden).toBe(true);
    act(() => void down());
    act(() => void vi.advanceTimersByTime(1000));
    expect(tip().hidden).toBe(false);
  });
});
