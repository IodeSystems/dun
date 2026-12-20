// @vitest-environment happy-dom
// The report control is a floating button (ReportFab.tsx), not the side
// bar's last line: a dialog's scrim covers the side bar, and the person
// still has to be able to file what it did.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const opened: unknown[] = [];
vi.mock("../debug/BugDialog", () => ({ openBug: (...a: unknown[]) => opened.push(a), BugDialog: () => null }));
const { ReportFab, FAB_KEY, FAB_Z, FAB_CLEAR, defaultFabPos } = await import("./ReportFab");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("the floating report button", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    localStorage.clear();
    opened.length = 0;
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });
  const fab = () => host.querySelector<HTMLButtonElement>('[aria-label="Report a bug"]')!;
  const pe = (el: Element, type: string, x: number, y: number) =>
    act(() => {
      const e = new PointerEvent(type, { clientX: x, clientY: y, button: 0, pointerId: 1, bubbles: true });
      el.dispatchEvent(e);
    });

  it("starts at the right, above the composer: not over its Send", () => {
    const p = defaultFabPos();
    expect(p.x).toBe(window.innerWidth - 48 - 16);
    expect(window.innerHeight - p.y - 48).toBe(FAB_CLEAR);
  });

  it("the floating report button opens the report over a dialog, and sits where it was put", () => {
    localStorage.setItem(FAB_KEY, JSON.stringify({ x: 200, y: 200 }));
    act(() => root.render(<><div className="scrim" style={{ zIndex: 50 }} /><ReportFab /></>));
    const scrim = host.querySelector(".scrim")!;
    expect(fab().style.zIndex).toBe(String(FAB_Z));
    expect(Number(fab().style.zIndex)).toBeGreaterThan(50);
    expect(scrim.compareDocumentPosition(fab()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(fab().style.left).toBe("200px");
    expect(fab().style.top).toBe("200px");

    act(() => fab().click());
    expect(opened).toHaveLength(1); // a click opens the report

    pe(fab(), "pointerdown", 100, 100);
    pe(fab(), "pointermove", 160, 150);
    expect(fab().style.left).toBe("260px");
    expect(fab().style.top).toBe("250px");
    pe(fab(), "pointerup", 160, 150);
    expect(localStorage.getItem(FAB_KEY)).toBe(JSON.stringify({ x: 260, y: 250 }));
    act(() => fab().click());
    expect(opened).toHaveLength(1); // the click that ends a drag does not open it

    act(() => root.unmount());
    host.innerHTML = "";
    const host2 = document.createElement("div");
    document.body.appendChild(host2);
    const root2 = createRoot(host2);
    act(() => root2.render(<ReportFab />));
    const fab2 = host2.querySelector<HTMLButtonElement>('[aria-label="Report a bug"]')!;
    expect(fab2.style.left).toBe("260px"); // a second mount starts where it was left
    expect(fab2.style.top).toBe("250px");
    act(() => fab2.click());
    expect(opened).toHaveLength(2);
    act(() => root2.unmount());
    host2.remove();
  });
});
