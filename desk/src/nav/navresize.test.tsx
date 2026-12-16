// @vitest-environment happy-dom
// The side bar is shown at its width or hidden; no icon rail (NavResize.tsx;
// Carl 2026-12-15). Its edge drags it wider (at least NAV_MIN, at most
// navMax), drags it away under NAV_HIDE, and, hidden, shows it on a click.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import * as store from "../store";
import { NAV_HIDE, NAV_MIN, NavResize, navMax, widthAt } from "./NavResize";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  store.set({ sidenav: true, sidenavW: NAV_MIN });
  host = document.createElement("div");
  host.innerHTML = '<nav id="sidenav"></nav>';
  document.body.appendChild(host);
  root = createRoot(host.appendChild(document.createElement("div")));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const edge = () => host.querySelector<HTMLDivElement>(".navEdge")!;
const ptr = (type: string, x: number) =>
  act(() => {
    const e = new PointerEvent(type, { clientX: x, button: 0, pointerId: 1, bubbles: true });
    edge().dispatchEvent(e);
  });
const render = () => act(() => root.render(<NavResize open={store.get().sidenav} />));

describe("the side bar's edge", () => {
  it("keeps a width between the minimum and the maximum, and hides under the threshold", () => {
    expect(widthAt(NAV_HIDE - 1)).toBeNull();
    expect(widthAt(NAV_HIDE + 10)).toBe(NAV_MIN);
    expect(widthAt(400)).toBe(Math.min(400, navMax()));
    expect(widthAt(5000)).toBe(navMax());
  });

  it("drags it wider, and away", () => {
    render();
    ptr("pointerdown", NAV_MIN);
    ptr("pointermove", 330);
    expect(document.getElementById("sidenav")!.style.getPropertyValue("--navW")).toBe(Math.min(330, navMax()) + "px");
    ptr("pointerup", 330);
    expect(store.get()).toMatchObject({ sidenav: true, sidenavW: Math.min(330, navMax()) });
    ptr("pointerdown", 330);
    ptr("pointermove", 60);
    ptr("pointerup", 60);
    expect(store.get().sidenav).toBe(false);
    expect(store.get().sidenavW).toBe(Math.min(330, navMax())); // kept for next time
  });

  it("hidden, shows it on a click", () => {
    store.set({ sidenav: false });
    render();
    expect(edge().getAttribute("aria-label")).toBe("Show the side bar");
    ptr("pointerdown", 2);
    ptr("pointerup", 2);
    expect(store.get().sidenav).toBe(true);
  });
});
