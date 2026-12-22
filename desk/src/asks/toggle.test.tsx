// @vitest-environment happy-dom
// The Asks view's switch (toggle.ts): off by default, kept in this
// browser, reachable from Sessions (the side bar's first row, Asks; the
// empty screen's Switch to Asks) and from the Asks view (its rail's
// Sessions, the phone's head too). Its two sides are Asks and Sessions,
// never "desk" (Carl 2026-12-22: it collides with desktop and mobile).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, it } from "vitest";
import { EmptyDesk } from "../EmptyDesk";
import * as store from "../store";
import { AsksView } from "./AsksView";
import { asksViewOn, reloadAsksViewForTest, setAsksView } from "./toggle";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let roots: Root[] = [];
afterEach(() => {
  act(() => roots.forEach((r) => r.unmount())); // nothing renders after the test's window is gone
  roots = [];
  document.body.innerHTML = "";
  localStorage.clear();
  reloadAsksViewForTest();
  store.set({ phone: false });
});

async function shown(node: React.ReactNode) {
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  roots.push(root);
  await act(async () => root.render(node));
  return el;
}

const button = (el: HTMLElement, name: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === name);

describe("the Asks view's switch", () => {
  it("is off by default and kept in this browser", () => {
    expect(asksViewOn()).toBe(false);
    setAsksView(true);
    expect(localStorage.getItem("dun-acp.asksView")).toBe("on");
    reloadAsksViewForTest();
    expect(asksViewOn()).toBe(true);
    setAsksView(false);
    reloadAsksViewForTest();
    expect(asksViewOn()).toBe(false);
  });

  it("turns on from the empty screen (Switch to Asks) and off from the Asks view (Sessions), on a laptop and a phone", async () => {
    for (const phone of [false, true]) {
      store.set({ phone });
      const empty = await shown(<EmptyDesk />);
      await act(async () => button(empty, "Switch to Asks")!.click());
      expect(asksViewOn()).toBe(true);
      const view = await shown(<AsksView />);
      await act(async () => button(view, "Sessions")!.click());
      expect(asksViewOn()).toBe(false);
      act(() => roots.forEach((r) => r.unmount()));
      roots = [];
      document.body.innerHTML = "";
    }
  });
});
