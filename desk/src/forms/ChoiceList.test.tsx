// @vitest-environment happy-dom
// The choice list (ChoiceList.tsx): the question in bold, the answers
// stacked with their number keys; the recommended (else the first) starts
// highlighted; 1–9 and a click answer at once, Enter the highlighted, ↑ ↓
// move it, Esc cancels; digits typed in the free-text row are text.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ChoiceList, startIndex, type Choice } from "./ChoiceList";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let picked: string[];
let cancelled: number;
beforeEach(() => {
  picked = [];
  cancelled = 0;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const abc: Choice[] = [
  { id: "a", label: "Alpha" },
  { id: "b", label: "Beta", detail: "the second", recommended: true },
  { id: "c", label: "Gamma", muted: true },
];

function render(choices = abc, extra: Partial<Parameters<typeof ChoiceList>[0]> = {}) {
  act(() => root.render(<ChoiceList question="Which one?" choices={choices} onPick={(id) => picked.push(id)} onCancel={() => cancelled++} {...extra} />));
}
const rows = () => [...host.querySelectorAll<HTMLElement>('[role="option"]')];
const on = () => rows().findIndex((r) => r.getAttribute("aria-selected") === "true");
const key = (k: string, el: Element = host.querySelector(".choices")!) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true })));

describe("the choice list", () => {
  it("draws the question in bold, then each answer with its number, detail and recommended; no who line", () => {
    render();
    expect(host.querySelector(".chQ")!.textContent).toBe("Which one?");
    expect(host.querySelector(".chWho")).toBeNull();
    expect(rows().map((r) => r.querySelector(".chNum")!.textContent)).toEqual(["1", "2", "3"]);
    expect(rows()[1].querySelector(".chDetail")!.textContent).toBe("the second");
    expect(rows()[1].querySelector(".chRec")!.textContent).toBe("recommended");
    expect(rows()[2].className).toContain("muted");
    expect(host.querySelector(".chEsc")!.textContent).toBe("Esc cancel");
  });

  it("starts on the recommended answer, else the first", () => {
    render();
    expect(on()).toBe(1);
    expect(startIndex([{}, {}])).toBe(0);
  });

  it("focuses itself, so its keys work at once", () => {
    render();
    expect(document.activeElement).toBe(host.querySelector(".choices"));
  });

  it("answers a number key at once", () => {
    render();
    key("3");
    expect(picked).toEqual(["c"]);
    key("9"); // no ninth
    expect(picked).toEqual(["c"]);
  });

  it("moves the highlight with the arrows and Enter picks it", () => {
    render();
    key("ArrowDown");
    expect(on()).toBe(2);
    key("ArrowDown");
    expect(on()).toBe(0); // wraps
    key("ArrowUp");
    expect(on()).toBe(2);
    key("Enter");
    expect(picked).toEqual(["c"]);
  });

  it("highlights on hover, and a click answers at once", () => {
    render();
    act(() => void rows()[0].dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    expect(on()).toBe(0);
    act(() => rows()[2].click());
    expect(picked).toEqual(["c"]);
  });

  it("cancels on Esc and on Esc cancel", () => {
    render();
    key("Escape");
    act(() => host.querySelector<HTMLButtonElement>(".chEsc")!.click());
    expect(cancelled).toBe(2);
    expect(picked).toEqual([]);
  });

  it("takes digits as text in the free-text row; Enter there picks the highlighted", () => {
    let text = "";
    render(abc, { text: { label: "Note (optional)", value: "", onChange: (v) => (text = v) } });
    const input = host.querySelector<HTMLInputElement>("input.chFree")!;
    expect(input.placeholder).toBe("Note (optional)");
    key("2", input);
    expect(picked).toEqual([]);
    key("Enter", input);
    expect(picked).toEqual(["b"]);
    expect(text).toBe("");
  });

  it("does nothing while busy", () => {
    render(abc, { busy: true });
    key("1");
    act(() => rows()[0].click());
    expect(picked).toEqual([]);
  });

  it("tells which answer is highlighted", () => {
    const seen: string[] = [];
    render(abc, { onHighlight: (id) => seen.push(id) });
    key("ArrowDown");
    expect(seen).toEqual(["b", "c"]);
  });
});
