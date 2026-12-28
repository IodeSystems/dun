// @vitest-environment happy-dom
// A tab's menu (TabMenu.tsx; docs/dun-acp.md "A tab's menu"; Carl
// 2026-12-28): it opens on a right-click and on Shift+F10; Rename… on a
// chat's tab renames the session (recent.ts renameSession), on another
// window's tab sets the desk's label; Close other tabs and Close tabs to
// the right close those; Escape closes the menu and gives the tab the
// focus back.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { Tile } from "../App";
import { renameSession } from "../recent";
import { setTabUi } from "./TabMenu";

vi.mock("../recent", async (orig) => ({ ...(await orig<typeof import("../recent")>()), renameSession: vi.fn(async () => {}) }));

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.mocked(renameSession).mockClear();
  setTabUi({ menu: null, renaming: null });
  const s = newSession("d0", "dun", "/w/site", "hz");
  s.title = "Release note";
  const wins: Record<string, store.Win> = {
    f1: { id: "f1", kind: "files", host: "hz", root: "/w/site", path: "/w/site" },
    c1: { id: "c1", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "d0", cwd: "/w/site" },
    f2: { id: "f2", kind: "files", host: "hz", root: "/w/site", path: "/w/site/docs" },
    f3: { id: "f3", kind: "files", host: "hz", root: "/w/site", path: "/w/site/src" },
  };
  let l = wm.open(wm.empty, "f1");
  for (const id of ["c1", "f2", "f3"]) l = wm.open(l, id, "tab");
  l = wm.activate(l, "f1");
  store.set({
    host: "hz",
    hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [s.key]: s },
    wins,
    layout: l,
    phone: false,
    popout: null,
    popped: {},
    sidenav: true,
    switcher: false,
    mru: [],
  });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  const leaf = wm.leaves(store.get().layout.root)[0];
  act(() => root.render(<Tile leaf={leaf} />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const tab = (id: string) => host.querySelector<HTMLElement>(`.tab[data-tab="${id}"]`)!;
const menu = () => document.querySelector<HTMLElement>('[role="menu"]');
const items = () => [...(menu()?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])].map((e) => e.textContent);
const pick = (label: string) => act(() => [...menu()!.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((e) => e.textContent === label)!.click());
const rightClick = (el: HTMLElement) => act(() => void el.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 20 })));
const key = (el: Element, k: string, shift = false) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, shiftKey: shift, bubbles: true, cancelable: true })));
const rerender = () => act(() => root.render(<Tile leaf={wm.leaves(store.get().layout.root)[0]} />));
const typeIn = (el: HTMLInputElement, v: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, v);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
const flush = () => act(async () => await new Promise((r) => setTimeout(r, 0)));

describe("a tab's menu", () => {
  it("opens on a right-click with what applies to the window, closing last", () => {
    rightClick(tab("f2"));
    expect(menu()?.getAttribute("aria-label")).toBe("Files: docs: tab");
    expect(items()).toEqual(["Rename…", "Copy path", "Pop out", "Maximize", "Move to a new column", "Close", "Close other tabs", "Close tabs to the right"].filter((x) => x !== "Copy path" || !!navigator.clipboard));
    rightClick(tab("f3"));
    expect(items()).not.toContain("Close tabs to the right"); // the last tab: nothing to its right
  });

  it("opens on Shift+F10; Escape closes it and gives the tab the focus back", () => {
    tab("c1").focus();
    key(tab("c1"), "F10", true);
    expect(menu()).not.toBeNull();
    expect(items()).toContain("Pin");
    expect(document.activeElement?.getAttribute("role")).toBe("menuitem");
    key(document.activeElement!, "Escape");
    expect(menu()).toBeNull();
    expect(document.activeElement).toBe(tab("c1"));
  });

  it("Rename… on a chat's tab renames its session", async () => {
    rightClick(tab("c1"));
    pick("Rename…");
    const field = host.querySelector<HTMLInputElement>('input[aria-label="Rename Release note"]')!;
    expect(field.value).toBe("Release note");
    typeIn(field, "  Launch note ");
    key(field, "Enter");
    await flush();
    expect(renameSession).toHaveBeenCalledWith("hz", "dun", "d0", "Launch note");
    expect(store.get().wins.c1.label).toBeUndefined();
    expect(host.querySelector(".tabRename")).toBeNull();
  });

  it("Rename… on a files tab sets the desk's label", async () => {
    rightClick(tab("f2"));
    pick("Rename…");
    const field = host.querySelector<HTMLInputElement>(".tabRename input")!;
    typeIn(field, "Docs");
    key(field, "Enter");
    await flush();
    expect(renameSession).not.toHaveBeenCalled();
    expect(store.get().wins.f2.label).toBe("Docs");
    rerender();
    expect(tab("f2").textContent).toContain("Docs");
  });

  it("Close other tabs closes every tab of the tile but this one", () => {
    rightClick(tab("c1"));
    pick("Close other tabs");
    expect(Object.keys(store.get().wins)).toEqual(["c1"]);
    expect(wm.leaves(store.get().layout.root)[0].tabs).toEqual(["c1"]);
  });

  it("Close tabs to the right closes those after it", () => {
    rightClick(tab("c1"));
    pick("Close tabs to the right");
    expect(wm.leaves(store.get().layout.root)[0].tabs).toEqual(["f1", "c1"]);
    expect(store.get().wins.f2).toBeUndefined();
  });

  it("offers a move to the tile beside it, and makes it", () => {
    store.set({ layout: wm.moveTab(store.get().layout, "f3", { kind: "edge", side: "right" }) });
    rerender();
    rightClick(tab("f2"));
    expect(items()).toContain("Move to the tile on the right");
    expect(items()).not.toContain("Move to the tile on the left");
    pick("Move to the tile on the right");
    expect(wm.leafOf(store.get().layout, "f2")!.tabs).toEqual(["f3", "f2"]);
  });
});
