// @vitest-environment happy-dom
import { describe, expect, it } from "vitest";
import { moreAbove } from "./SessionTile";

// The queue's chat fades its top only when there is more above (plans.css
// .log.moreAbove): at the very top no line is faded (Carl 2026-12-28).
function box(scrollHeight: number, clientHeight: number, scrollTop: number) {
  const el = document.createElement("div");
  Object.defineProperty(el, "scrollHeight", { value: scrollHeight });
  Object.defineProperty(el, "clientHeight", { value: clientHeight });
  el.scrollTop = scrollTop;
  Object.defineProperty(el, "scrollTop", { value: scrollTop });
  return el;
}

describe("moreAbove", () => {
  it("is off at the very top of a column-reverse log", () => {
    const el = box(1000, 400, -600);
    moreAbove(el);
    expect(el.classList.contains("moreAbove")).toBe(false);
  });
  it("is on at the bottom of a long log", () => {
    const el = box(1000, 400, 0);
    moreAbove(el);
    expect(el.classList.contains("moreAbove")).toBe(true);
  });
  it("is off when the log fits", () => {
    const el = box(300, 400, 0);
    moreAbove(el);
    expect(el.classList.contains("moreAbove")).toBe(false);
  });
});
