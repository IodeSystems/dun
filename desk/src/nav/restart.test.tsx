// @vitest-environment happy-dom
// Restart engine… in a session's menu (SessRows.tsx, store.restartEngine;
// docs/dun-acp.md "Restarting a session's engine"): only for a dun
// session; asked inline, Cancel on the left and Restart on the right; Restart
// sends _dunacp/session/restart_engine and loads the session again; a
// refusal stays, in the host's words.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { navModel, type NavSession } from "./model";
import { RESTART_TEXT, SessMenu, SessRow, setUi, useUi } from "./SessRows";
import { setFavoritesForTest } from "./favorites";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let asked: [string, any][] = [];
let refuse = "";
const fake = {
  state: "open" as const,
  request: async (method: string, params: any) => {
    asked.push([method, params]);
    if (method === "_dunacp/session/restart_engine" && refuse) throw new Error(refuse);
    return {} as any;
  },
};

function desk(kind: string) {
  const a = newSession("s1", "fake", "/w/alpha", "box");
  store.set({
    host: "box",
    hosts: [{ name: "box", agents: [{ name: "fake", kind }] } as any],
    conns: {},
    sessions: { [a.key]: a },
    wins: {},
    layout: wm.empty,
    phone: false,
    popout: null,
    sidenav: true,
    toast: undefined,
    toastAction: undefined,
  });
}

function Rows() {
  const st = store.useStore((s) => s);
  const ui = useUi();
  const m = navModel(st);
  return (
    <ul>
      {m.sessions.map((n: NavSession) => (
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
  refuse = "";
  store.setConnForTest("box", "fake", fake);
  setUi({ ask: null, swiped: null, menu: null });
  setFavoritesForTest([]);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const row = () => host.querySelector<HTMLElement>('li[data-skey="box/fake/s1"]')!;
const more = () => row().querySelector<HTMLButtonElement>('.navActs button[aria-haspopup="menu"]')!;
const items = () => [...document.querySelectorAll<HTMLElement>('[role="menu"] [role="menuitem"]')];
const click = (el: Element) => act(() => (el as HTMLElement).click());
const flush = () => act(async () => {});

describe("Restart engine…", () => {
  it("is in a dun session's menu, and asks inline: the text, Cancel left, Restart right", () => {
    desk("dun");
    act(() => root.render(<Rows />));
    click(more());
    const it = items().find((e) => e.textContent === "Restart engine…");
    expect(it).toBeTruthy();
    click(it!);
    const ask = row().querySelector<HTMLElement>('[role="group"]')!;
    expect(ask.textContent).toContain(RESTART_TEXT);
    expect([...ask.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Cancel", "Restart"]);
    click(ask.querySelector("button")!); // Cancel
    expect(row().querySelector('[role="group"]')).toBeNull();
    expect(asked).toEqual([]);
  });

  it("is not offered for another agent's session", () => {
    desk("claude");
    act(() => root.render(<Rows />));
    click(more());
    expect(items().map((e) => e.textContent)).not.toContain("Restart engine…");
  });

  it("Restart sends the request, then loads the session again", async () => {
    desk("dun");
    act(() => root.render(<Rows />));
    click(more());
    click(items().find((e) => e.textContent === "Restart engine…")!);
    const restart = [...row().querySelectorAll<HTMLButtonElement>('[role="group"] button')].find((b) => b.textContent === "Restart")!;
    click(restart);
    await flush();
    expect(asked[0]).toEqual(["_dunacp/session/restart_engine", { sessionId: "s1" }]);
    expect(asked.map(([m]) => m)).toContain("session/load");
    expect(row().querySelector('[role="group"]')).toBeNull();
  });

  it("a refusal stays in the row, in the host's words", async () => {
    desk("dun");
    refuse = "dund is not running, so no engine runs session s1";
    act(() => root.render(<Rows />));
    click(more());
    click(items().find((e) => e.textContent === "Restart engine…")!);
    click([...row().querySelectorAll<HTMLButtonElement>('[role="group"] button')].find((b) => b.textContent === "Restart")!);
    await flush();
    expect(row().querySelector('[role="alert"]')?.textContent).toBe(refuse);
  });
});
