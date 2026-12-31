// @vitest-environment happy-dom
// A sub-agent in its parent's chat (docs/product.md "The person works with
// plan nodes, asks, proposals and watches"; docs/graphs/plan-card.yaml
// increment 1): no card, row or count line of its own; its ask or
// proposal is a card of its own in the parent's chat; a done or dropped
// sub-agent leaves nothing there.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, applyNotes } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec } from "../model/testrecs";
import { resetPlansForTest, setPlansForTest } from "./plans";
import { resetChatAsksForTest } from "./ChatAsks";
import { SessionTile } from "../tiles/SessionTile";
import { toCard } from "./ChatAsks";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const H = "hz";
const main = applyNotes(newSession("s1", "dun", "/w/api", H), [], 0);
let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetModels();
  resetPlansForTest();
  resetChatAsksForTest();
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

/** s1, an ask, with its sub-agents s1.2 (light given) and s1.3 (working). */
const model = (light: Record<string, any>) =>
  applyTo(H, {
    epoch: "e1",
    seq: 1,
    snapshot: true,
    records: [
      chatRec("s1", "/w/api", { title: "Fix the login bug in api", ask: { state: "working", tree: ["s1", "s1.2", "s1.3"] } }),
      chatRec("s1.2", "/w/api", { title: "Write the tests", parent: { id: "s1" }, light }),
      chatRec("s1.3", "/w/api", { title: "Trim the password", parent: { id: "s1" }, light: { run: "working" } }),
    ],
  });
const proposal = { id: "p1", session: "s1.2", agent: "dun", sessionId: "s1.2", cwd: "/w/api", step: "2", stepTitle: "Merge", goal: "", kind: "approve", question: "Approve PR #41 for merge", use: "merge", artifacts: [{ label: "PR #41", link: "https://example.com/pr/41" }], at: "2026-12-21T10:01:00Z" };
const lines = () => [...el.querySelectorAll(".askLine")].map((l) => l.textContent).sort();
const draw = () => act(() => root.render(<SessionTile skey={main.key} />));

describe("a sub-agent in its parent's chat", () => {
  it("has no card and no count line; its proposal is a card of its own, a stop of the title bar's jump", () => {
    model({ run: "asking" });
    setPlansForTest(H, { asks: [proposal] as any });
    draw();
    expect(el.querySelector(".subCard, .subsLine")).toBeNull();
    expect(el.textContent).not.toContain("sub-agents:");
    expect(el.textContent).not.toContain("Write the tests");
    expect(lines()).toEqual(["Sub-agent 2 proposed: Approve PR #41 for mergeReview"]);
    expect(toCard(main.key)).toBe(true);
    expect(el.querySelector(".askLine.askLineMark")!.textContent).toContain("Approve PR #41");
  });

  it("done, dropped or working sub-agents with nothing for the person leave no line", () => {
    model({ run: "idle", outcome: "done" });
    draw();
    expect(lines()).toEqual([]);
    expect(el.textContent).not.toContain("sub-agent");
  });

  it("no model (an old host): the same card", () => {
    setPlansForTest(H, { asks: [proposal] as any });
    draw();
    expect(lines()).toEqual(["Sub-agent 2 proposed: Approve PR #41 for mergeReview"]);
  });
});
