// @vitest-environment happy-dom
import { act, useRef } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { useZoomWheel, zoomDir } from "./zoomwheel";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("zoomDir", () => {
  it("only with Ctrl or ⌘; up zooms in", () => {
    expect(zoomDir({ ctrlKey: false, metaKey: false, deltaY: -1 })).toBe(0);
    expect(zoomDir({ ctrlKey: true, metaKey: false, deltaY: -3 })).toBe(1);
    expect(zoomDir({ ctrlKey: false, metaKey: true, deltaY: 4 })).toBe(-1);
  });
});

// The test DOM's WheelEvent drops its init's keys; the fields set by hand.
function wheel(deltaY: number, ctrlKey: boolean) {
  const e = new Event("wheel", { cancelable: true });
  Object.assign(e, { deltaY, ctrlKey, metaKey: false });
  return e;
}

describe("useZoomWheel", () => {
  it("prevents the page's zoom on Ctrl+wheel and leaves a plain scroll alone", () => {
    const got: number[] = [];
    function T() {
      const r = useRef<HTMLDivElement>(null);
      useZoomWheel(r, (d) => got.push(d));
      return <div ref={r} id="z" />;
    }
    const host = document.createElement("div");
    document.body.appendChild(host);
    act(() => createRoot(host).render(<T />));
    const el = host.querySelector("#z")!;
    const pinch = wheel(-2, true);
    el.dispatchEvent(pinch);
    expect(pinch.defaultPrevented).toBe(true);
    const scroll = wheel(5, false);
    el.dispatchEvent(scroll);
    expect(scroll.defaultPrevented).toBe(false);
    expect(got).toEqual([1]);
  });
});
