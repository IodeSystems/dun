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
import { applyTo, resetModels } from "../model/store";
import { chatRec } from "../model/testrecs";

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
  resetModels();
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

// A stream another chat started in another folder (dun_subproject; the
// gateway's starter, docs/notes/stream-children.md phase b): its window
// leads up by the host's model, not by its id's shape. The chain to any
// depth on a desktop, its ask's main chat first; the parent only on a
// phone, "‹ <parent>". A host whose model does not know the chat: no
// link, as before (rollback: the id-shaped link of a sub-agent is back).
describe("a stream's window, by the model's parent", () => {
  const stream = newSession("k1", "dun", "/w/api/fix-login", "box");
  const deeper = newSession("k2", "dun", "/w/api/fix-login/db", "box");
  const model = (recs: any[]) => act(() => applyTo("box", { epoch: "e1", seq: 1, snapshot: true, records: recs }));
  const recs = [
    chatRec("r1", "/w/api", { title: "Fix the login bug in api", ask: { state: "working", tree: ["r1", "k1", "k2"] } }),
    chatRec("k1", "/w/api/fix-login", { title: "Fix the login bug in api: sign-in fails", parent: { id: "r1" }, spawned: true }),
    chatRec("k2", "/w/api/fix-login/db", { title: "Check the users table", parent: { id: "k1" }, spawned: true }),
  ];
  const put = () => store.set({ sessions: { ...store.get().sessions, [stream.key]: stream, [deeper.key]: deeper } });

  it("leads up to its ask and opens it in one step", () => {
    put();
    model(recs);
    act(() => root.render(<SessionTile skey={stream.key} />));
    const up = host.querySelector<HTMLElement>('nav[aria-label="Up"]')!;
    expect(up.textContent).toBe("Fix the login bug in api › 1 child"); // k2 is its child (6a: the children count)
    act(() => up.querySelector<HTMLButtonElement>('button[aria-label="Up to Fix the login bug in api"]')!.click());
    const w = Object.values(store.get().wins).filter((x) => x.kind === "session" && x.sessionId === "r1");
    expect(w).toEqual([expect.objectContaining({ host: "box", agent: "dun" })]);
  });

  it("shows the chain to any depth on a desktop, the parent only on a phone", () => {
    put();
    model(recs);
    act(() => root.render(<SessionTile skey={deeper.key} />));
    expect(host.querySelector('nav[aria-label="Up"]')!.textContent).toBe("Fix the login bug in api › Fix the login bug in api: sign-in fails ›");
    act(() => store.set({ phone: true }));
    expect(host.querySelector('nav[aria-label="Up"]')!.textContent).toBe("‹ Fix the login bug in api: sign-in fails");
  });

  it("has no link where the model names no parent, and a sub-agent keeps its id-shaped one", () => {
    put();
    act(() => root.render(<SessionTile skey={stream.key} />));
    expect(host.querySelector(".subOf")).toBeNull(); // no model: a root, as before
    model([chatRec("k1", "/w/api/fix-login", { title: "fix-login", ask: { state: "done", tree: ["k1"] } })]);
    expect(host.querySelector(".subOf")).toBeNull(); // a root in the model
    act(() => root.render(<SessionTile skey={sub.key} />));
    expect(host.querySelector(".subOf")!.textContent).toBe("sub-agent of Ship the parser");
  });
});
