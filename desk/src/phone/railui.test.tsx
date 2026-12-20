// @vitest-environment happy-dom
// The rail (Rail.tsx over rail.ts's pipsOf): the pip stack in the gutter,
// the grip tap collapsing it to the grip alone and reopening it, and a
// grip drag moving the rail to the other edge.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { Rail } from "./Rail";
import type { Pip } from "./rail";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const pips: Pip[] = [
  { kind: "ask", key: "ask:hz/s1", host: "hz", sessionKey: "hz/s1", title: "Pick one?" },
  { kind: "job", key: "job:hz/s1:1", host: "hz", sessionKey: "hz/s1", jobId: 1, title: "make test" },
  { kind: "verdict", key: "verdict:hz/a1", host: "hz", askId: "a1", title: "Ship it?" },
  { kind: "log", key: "log:hz/s2", host: "hz", sessionKey: "hz/s2", title: "Parked chat" },
];

const railEl = () => host.querySelector<HTMLElement>(".rail")!;
const pipEls = () => [...host.querySelectorAll<HTMLElement>("[data-pip]")];
const grip = () => host.querySelector<HTMLElement>("[data-grip]")!;

const press = (el: Element, type: string, x: number, y = 100) =>
  act(() => void el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, pointerType: "touch", pointerId: 7, clientX: x, clientY: y })));

function dragGrip(from: number, to: number) {
  press(grip(), "pointerdown", from);
  press(grip(), "pointermove", to);
  press(grip(), "pointerup", to);
  // A browser fires the click a release ends in; a drag's must be swallowed.
  act(() => grip().click());
}

describe("the pip stack", () => {
  it("renders the pips in order, the grip last, on the right edge", () => {
    act(() => root.render(<Rail pips={pips} />));
    expect(railEl().dataset.side).toBe("right");
    expect(railEl().style.getPropertyValue("--pip")).toBe("44px");
    expect(railEl().style.getPropertyValue("--rw")).toBe("var(--pip)");
    expect(pipEls().map((e) => e.dataset.kind)).toEqual(["ask", "job", "verdict", "log"]);
    expect(pipEls().map((e) => e.getAttribute("aria-label"))).toEqual(["Pick one?", "make test", "Ship it?", "Parked chat"]);
    // Slim, coloured icons only: a glyph, no text label.
    expect(pipEls().map((e) => e.textContent)).toEqual(["?", "▶", "✓", "☰"]);
    const children = [...railEl().children];
    expect(children.at(-1)).toBe(grip());
    expect(grip().getAttribute("aria-label")).toBe("Collapse rail");
    expect(grip().getAttribute("aria-expanded")).toBe("true");
    // Bottom inside corner only on the right rail: bottom-left.
    expect(pipEls()[0].style.borderBottomLeftRadius).toBe("3px");
    expect(pipEls()[0].style.borderBottomRightRadius).toBe("0px");
    expect(pipEls()[0].style.borderTopLeftRadius).toBe("0px");
  });

  it("tapping the grip collapses the stack to the grip alone, and a second tap reopens it", () => {
    act(() => root.render(<Rail pips={pips} />));
    act(() => grip().click());
    expect(pipEls()).toEqual([]);
    expect(host.querySelector('[aria-label="Pick one?"]')).toBeNull();
    expect(grip()).toBeTruthy();
    expect(railEl().dataset.collapsed).toBe("true");
    expect(grip().getAttribute("aria-label")).toBe("Expand rail");
    expect(grip().getAttribute("aria-expanded")).toBe("false");
    act(() => grip().click());
    expect(pipEls().map((e) => e.dataset.kind)).toEqual(["ask", "job", "verdict", "log"]);
    expect(railEl().dataset.collapsed).toBe("false");
    expect(grip().getAttribute("aria-label")).toBe("Collapse rail");
  });

  it("with no pips renders the grip alone and stays open", () => {
    act(() => root.render(<Rail pips={[]} />));
    expect(pipEls()).toEqual([]);
    expect(grip()).toBeTruthy();
    act(() => grip().click()); // nothing to collapse
    expect(railEl().dataset.collapsed).toBe("false");
    // A pip that arrives after that tap shows without a second tap.
    act(() => root.render(<Rail pips={pips} />));
    expect(pipEls().map((e) => e.dataset.kind)).toEqual(["ask", "job", "verdict", "log"]);
  });

  it("a pip tap reports the pip", () => {
    const seen: Pip[] = [];
    act(() => root.render(<Rail pips={pips} onPip={(p) => seen.push(p)} />));
    act(() => pipEls()[1].click());
    expect(seen).toEqual([pips[1]]);
  });
});

describe("dragging the grip", () => {
  it("moves the rail to the other edge and back, rounding the inside corner with it", () => {
    act(() => root.render(<Rail pips={pips} />));
    dragGrip(300, 240); // leftwards, across
    expect(railEl().dataset.side).toBe("left");
    expect(pipEls()[0].style.borderBottomRightRadius).toBe("3px");
    expect(pipEls()[0].style.borderBottomLeftRadius).toBe("0px");
    // The stack is still showing: a drag is not a collapse.
    expect(pipEls()).toHaveLength(4);
    dragGrip(100, 160); // rightwards, across
    expect(railEl().dataset.side).toBe("right");
    expect(pipEls()[0].style.borderBottomLeftRadius).toBe("3px");
    expect(pipEls()[0].style.borderBottomRightRadius).toBe("0px");
  });

  it("a short move is a tap, not a drag: it collapses and does not move", () => {
    act(() => root.render(<Rail pips={pips} />));
    dragGrip(300, 294);
    expect(railEl().dataset.side).toBe("right");
    // The release's click still lands (no drag was started).
    expect(railEl().dataset.collapsed).toBe("true");
  });

  it("reports a drag through onSide when the caller holds the side", () => {
    const seen: string[] = [];
    act(() => root.render(<Rail pips={pips} side="right" onSide={(s) => seen.push(s)} />));
    dragGrip(300, 240);
    expect(seen).toEqual(["left"]);
    expect(railEl().dataset.side).toBe("right"); // controlled: the caller re-renders
    act(() => root.render(<Rail pips={pips} side="left" onSide={(s) => seen.push(s)} />));
    expect(railEl().dataset.side).toBe("left");
    expect(pipEls()[0].style.borderBottomRightRadius).toBe("3px");
    expect(pipEls()[0].style.borderBottomLeftRadius).toBe("0px");
  });
});
