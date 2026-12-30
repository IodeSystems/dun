// @vitest-environment happy-dom
// One window per thing across window kinds (docs/ux-desk.md "One window
// per thing"; Carl 2026-12-30, the case he hit): the queue's pane draws
// the asking session's chat inside the Plans window, so opening that
// session comes to the pane and pulses it; no second tab of the chat.
// Back to the chat still opens the chat's own window.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession } from "./session";
import * as store from "./store";
import * as wm from "./wm";
import { PlansWin } from "./plans/PlansWin";
import { resetPlansForTest, setPlansForTest } from "./plans/plans";
import { resetLaterForTest } from "./plans/QueueView";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const ask = { id: "a", session: "d1", agent: "dun", sessionId: "d7", cwd: "/w/site", step: "2", goal: "", kind: "choose", question: "Which parser?", options: [{ label: "A" }, { label: "B" }], at: "2026-12-16T14:00:00Z" };
const owner = applyNotes(newSession("d7", "dun", "/w/site", "hz"), [], 0);
const chatWins = () => Object.values(store.get().wins).filter((w) => w.kind === "session");

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetPlansForTest();
  resetLaterForTest();
  const plans: store.Win = { id: store.PLANS_WIN, kind: "plans", view: { queue: "" } };
  const other: store.Win = { id: "o", kind: "overview" };
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [owner.key]: owner }, wins: { [plans.id]: plans, o: other }, layout: wm.open(wm.open(wm.empty, plans.id), "o", "right"), phone: false, popout: null, popped: {}, flash: undefined, sidenav: true, switcher: false });
  setPlansForTest("hz", { plans: [], asks: [ask] });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  // The Plans window's tile, as App draws it: data-win names the window.
  act(() => root.render(<section data-win={store.PLANS_WIN}><PlansWin view={{ queue: "" }} /></section>));
});
afterEach(() => {
  vi.useRealTimers();
  act(() => root.unmount());
  host.remove();
});

describe("a session drawn in the queue's pane", () => {
  it("opening it again comes to the pane and pulses it", () => {
    expect(host.querySelector(".chatPane .pane.session")).not.toBeNull(); // the owner's chat, drawn
    vi.useFakeTimers();
    act(() => store.reopenSession(owner.key));
    expect(chatWins()).toHaveLength(0);
    expect(wm.focusedTab(store.get().layout)).toBe(store.PLANS_WIN);
    expect(store.get().flash).toBe(store.PLANS_WIN);
    act(() => vi.advanceTimersByTime(store.FLASH_MS));
    expect(store.get().flash).toBeUndefined();
    act(() => store.resumeSession("hz", "dun", "d7", "/w/site"));
    expect(chatWins()).toHaveLength(0);
  });

  it("opens a window once the pane no longer draws it", () => {
    act(() => root.render(<section data-win={store.PLANS_WIN} />));
    act(() => store.reopenSession(owner.key));
    expect(chatWins()).toHaveLength(1);
  });

  it("Back to the chat opens the chat's own window", () => {
    act(() => store.backToChat(owner.key));
    expect(chatWins()).toHaveLength(1);
    act(() => store.backToChat(owner.key));
    expect(chatWins()).toHaveLength(1);
  });
});
