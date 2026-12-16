// @vitest-environment happy-dom
// A session's loop in the side bar (SessRows.tsx; docs/dun-acp.md "Loops"):
// a ↻ at the row's right edge before its status, its tooltip what the
// loop sends and how often, and
// Stop loop in the row's menu, which asks its gateway (_dunacp/loop/stop).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { navModel } from "./model";
import { SessMenu, SessRow, setUi, useUi } from "./SessRows";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let asked: [string, any][] = [];
const fake = {
  state: "open" as const,
  request: async (method: string, params: any): Promise<any> => {
    asked.push([method, params]);
    return method === "_dunacp/loop/stop" ? { stopped: true } : {};
  },
};

function Rows() {
  const st = store.useStore((s) => s);
  const ui = useUi();
  const m = navModel(st);
  return (
    <ul>
      {m.sessions.map((n) => (
        <SessRow key={n.key} n={n} onOpen={() => {}} ask={ui.ask} />
      ))}
      <SessMenu sessions={m.sessions} onOpen={() => {}} />
    </ul>
  );
}

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  asked = [];
  store.setConnForTest("box", "fake", fake);
  const a = { ...newSession("s1", "fake", "/w/alpha", "box"), loop: { every: "5m", prompt: "check CI" } };
  const b = newSession("s2", "fake", "/w/beta", "box");
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [a.key]: a, [b.key]: b }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  setUi({ ask: null, swiped: null, menu: null });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const row = (id: string) => host.querySelector<HTMLElement>(`li[data-skey="box/fake/${id}"]`)!;
const menuOf = (id: string) => {
  act(() => void row(id).querySelector(".navSess")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 1, clientY: 1 })));
  return [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
};

describe("a session's loop in its row", () => {
  it("shows ↻ at the right edge, before the status, its tooltip the loop; none on a session with no loop", () => {
    act(() => root.render(<Rows />));
    const mark = row("s1").querySelector<HTMLElement>(".navLoop")!;
    expect(mark.textContent?.trim()).toBe("↻");
    expect(mark.title).toBe("Loops every 5m: check CI");
    expect(row("s1").querySelector(".navLine")?.textContent).toBe("alpha"); // the name alone
    expect(mark.parentElement?.className).toBe("navEnd");
    expect(mark.nextElementSibling === null || mark.nextElementSibling.classList.contains("navDot")).toBe(true); // the status after it
    expect(row("s2").querySelector(".navLoop")).toBeNull();
  });

  it("names the gate in the tooltip", () => {
    const k = Object.keys(store.get().sessions)[0];
    store.set({ sessions: { ...store.get().sessions, [k]: { ...store.get().sessions[k], loop: { every: "5m", prompt: "check CI", gate: "make check" } } } });
    act(() => root.render(<Rows />));
    expect(row("s1").querySelector<HTMLElement>(".navLoop")!.title).toBe("Loops every 5m, if `make check` passes: check CI");
  });

  it("offers Stop loop in the menu, which asks the gateway and drops the mark", async () => {
    act(() => root.render(<Rows />));
    expect(menuOf("s2").map((e) => e.textContent)).toEqual(["Open", "Favorite", "Remove from list", "Rename…", "Close…", "Delete…"]);
    act(() => setUi({ menu: null }));
    const items = menuOf("s1");
    expect(items.map((e) => e.textContent)).toEqual(["Open", "Favorite", "Remove from list", "Stop loop", "Rename…", "Close…", "Delete…"]);
    act(() => items[3].click());
    await act(async () => {});
    expect(asked).toEqual([["_dunacp/loop/stop", { sessionId: "s1" }]]);
    expect(row("s1").querySelector(".navLoop")).toBeNull();
  });
});
