// @vitest-environment happy-dom
// The side bar's Pinned, Active and Recent, drawn (tiers.ts, SideNav.tsx;
// docs/product.md principle 12, "Pinned, active, recent"): Active's count
// is a setting; a row cleared while the bar is in use stays where it is
// until the bar is at rest (REST_MS after the pointer leaves); a row the
// person opens comes back to Active at once, as the newest. Fake timers:
// nothing here waits.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { SideNav } from "./SideNav";
import { SideBarSettings } from "./SideBarSettings";
import { ACTIVE_KEY, activeCount, REST_MS, setActiveCount, tiers } from "./tiers";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const H = "box";
const sess = (id: string, more: Partial<Session> = {}): Session => ({ ...newSession(id, "fake", "/w/" + id, H), title: id, ...more });
const done = { plan: [{ content: "it", status: "completed", priority: "medium" }] } as Partial<Session>;

function desk(over: Record<string, Partial<Session>> = {}) {
  const ss = ["a", "b", "c"].map((id) => sess(id, over[id]));
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "fake", running: true }] } as any], conns: {}, sessions: Object.fromEntries(ss.map((s) => [s.key, s])), wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
}

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.useFakeTimers();
  tiers.reset();
  resetFolds();
  setFavoritesForTest([]);
  setActiveCount(2);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  setActiveCount(10);
  vi.useRealTimers();
});

const names = (id: string) => [...el.querySelectorAll(`[data-sec="${id}"] .navLabel`)].map((e) => e.textContent);
const body = () => el.querySelector<HTMLElement>(".navBody")!;
const pointer = (type: "pointerover" | "pointerout") => act(() => void body().dispatchEvent(new PointerEvent(type, { bubbles: true })));

describe("Pinned, active, recent, drawn", () => {
  it("Active holds the latest, Active's count of them; Recent the rest", () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    expect(names("active")).toEqual(["a", "b"]);
    expect(names("recent")).toEqual(["c"]);
  });

  it("a row cleared while the bar is in use keeps its place, marked; it goes to Recent once the bar rests", () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    pointer("pointerover"); // the pointer is on the bar
    act(() => desk({ b: done }));
    expect(names("active")).toEqual(["a", "b"]); // under the finger: not moved
    expect(el.querySelector('[data-sec="active"] .navSessItem[data-skey="box/fake/b"] .navSt')?.getAttribute("class")).toBe("navSt done");
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS - 1));
    expect(names("active")).toEqual(["a", "b"]);
    act(() => vi.advanceTimersByTime(1));
    expect(names("active")).toEqual(["a", "c"]); // c back from Recent, at Active's end
    expect(names("recent")).toEqual(["b"]);
  });

  it("the pointer back before the bar rests holds it again", () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    pointer("pointerover");
    act(() => desk({ b: done }));
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS / 2));
    pointer("pointerover");
    act(() => vi.advanceTimersByTime(REST_MS * 2));
    expect(names("active")).toEqual(["a", "b"]);
  });

  it("a cleared row drawn from rest is in Recent at once", () => {
    desk({ b: done });
    act(() => root.render(<SideNav variant="rail" />));
    expect(names("active")).toEqual(["a", "c"]);
    expect(names("recent")).toEqual(["b"]);
  });

  it("a row opened from Recent comes back to Active as the newest, at once; the oldest of the count goes to Recent at rest", () => {
    desk();
    act(() => root.render(<SideNav variant="rail" />));
    pointer("pointerover");
    act(() => el.querySelector<HTMLButtonElement>('[data-sec="recent"] .navSess')!.click());
    expect(names("active")).toEqual(["c", "a", "b"]); // in use: c at the top, none pushed out under the finger
    pointer("pointerout");
    act(() => vi.advanceTimersByTime(REST_MS));
    expect(names("active")).toEqual(["c", "a"]);
    expect(names("recent")).toEqual(["b"]);
  });
});

describe("Active's count, a setting", () => {
  it("is 10 by default, kept in this browser, and set in the side bar's settings", () => {
    setActiveCount(10);
    expect(localStorage.getItem(ACTIVE_KEY)).toBeNull();
    expect(activeCount()).toBe(10);
    act(() => root.render(<SideBarSettings />));
    const box = el.querySelector<HTMLInputElement>('input[type="number"]')!;
    expect(box.value).toBe("10");
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(box, "3");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(activeCount()).toBe(3);
    expect(localStorage.getItem(ACTIVE_KEY)).toBe("3");
    localStorage.setItem(ACTIVE_KEY, "lots");
    expect(activeCount()).toBe(10); // what is not a count is the default
  });
});
