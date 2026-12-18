// @vitest-environment happy-dom
// A sub-agent's own session window (<parent>.<n>; docs/sessions.md
// "Sub-agents are sessions") links back to its parent session, quiet, as
// the tool window links back to whoever made a call (tools/maker.tsx).
// A top-level session has no such link.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "../tiles/SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
const parent = { ...newSession("s1", "dun", "/w/api", "box"), title: "Ship the parser" };
const sub = newSession("s1.2", "dun", "/w/api", "box");

beforeEach(() => {
  localStorage.clear();
  store.setConnForTest("box", "dun", { state: "open", request: async () => ({}) as any, notify: () => {} } as any);
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [parent.key]: parent, [sub.key]: sub }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "dun", null);
});

describe("a sub-agent's window", () => {
  it("names its parent session and opens it", () => {
    act(() => root.render(<SessionTile skey={sub.key} />));
    const link = host.querySelector<HTMLButtonElement>(".subOf .twMaker")!;
    expect(host.querySelector(".subOf")!.textContent).toBe("sub-agent of Ship the parser");
    act(() => link.click());
    const w = Object.values(store.get().wins).filter((x) => x.kind === "session" && x.sessionId === "s1");
    expect(w).toEqual([expect.objectContaining({ host: "box", agent: "dun" })]);
  });

  it("is not on a top-level session's", () => {
    act(() => root.render(<SessionTile skey={parent.key} />));
    expect(host.querySelector(".subOf")).toBeNull();
  });
});
