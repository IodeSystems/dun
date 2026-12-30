// @vitest-environment happy-dom
// The duplicates went, their parts homed (docs/notes/desk-asks.md phase h,
// "The duplicates go"; docs/product.md principle 12, "One surface for each
// thing"): the side bar has no Your asks or Tasks section; what only they
// or the Plans window's list did is reachable from its new home. A live
// permission of a session that is no ask is its row in Needs you; a queue
// item no row holds is a row there, pinned; the queue, Your asks and each
// plan are switcher rows; a change the person made that its host has not
// confirmed is on its row, sending, and refused with its reason and Retry.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec, questionRec } from "../model/testrecs";
import { begin, fail, resetChanges, settle } from "../model/changes";
import { setPinnedForTest } from "../pinned";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { askRows } from "../Switcher";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { splitHold } from "./grouped";
import { tiers } from "./tiers";
import { SideNav } from "./SideNav";
import { setSnippetMode } from "./snippet";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-26T12:00:00Z"));

const H = "hz";
const sess = (id: string, cwd: string, title: string, more: Partial<Session> = {}): Session => ({ ...newSession(id, "dun", cwd, H), title, ...more });

function desk(ss: Session[]) {
  store.set({
    host: H,
    hosts: [{ name: H, self: true, reachable: true, home: "/home/me", agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: Object.fromEntries(ss.map((s) => [s.key, s])),
    wins: {},
    mru: [],
    layout: wm.empty,
    phone: false,
    popout: null,
    sidenav: true,
    switcher: false,
  });
}

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetFolds();
  resetModels();
  resetPlansForTest();
  resetChanges();
  tiers.reset();
  splitHold.reset();
  setFavoritesForTest([]);
  setPinnedForTest([]);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const needs = () => el.querySelector('[data-sec="needs"]')!;
const rowOf = (key: string) => el.querySelector<HTMLElement>(`[data-sec="needs"] .navSessItem[data-skey="${key}"]`)!;

describe("the side bar, its duplicates gone", () => {
  it("has no Your asks or Tasks section, on the laptop or in the phone's drawer: the bottom is Background and Hosts, Your asks one line at the foot", () => {
    desk([sess("s1", "/w/web", "Summarize the work")]);
    setPlansForTest(H, { plans: [{ session: "d1", agent: "dun", sessionId: "s1", cwd: "/w/web", goal: "Ship it", closed: 1, total: 3, asks: 0, steps: [] }], asks: [] });
    for (const variant of ["rail", "drawer"] as const) {
      act(() => root.render(<SideNav variant={variant} />));
      expect(el.querySelector('[data-sec="yours"], [data-sec="plans"]')).toBeNull();
      expect(el.querySelector(".navTop")!.textContent).not.toMatch(/Your asks|Tasks|tasks ·/);
      expect(el.querySelector(".navBottom")!.textContent).not.toMatch(/Your asks|Tasks|tasks ·/);
      expect(el.querySelector(".navFoot .navYours")!.textContent).toMatch(/^Your asks/); // its one line at the foot, no rows (docs/product.md "One surface for each thing")
    }
  });

  it("puts a live permission of a session that is no ask in Needs you, as its row", () => {
    const perm = sess("s-perm", "/w/ops", "Rotate the keys", { ask: { method: "session/request_permission", params: {}, answer: () => {} } } as Partial<Session>);
    desk([perm, sess("s2", "/w/web", "Summarize the work")]);
    act(() => root.render(<SideNav variant="rail" />));
    expect(rowOf(perm.key).querySelector(".navLabel")!.textContent).toBe("Rotate the keys");
    expect(rowOf(perm.key).querySelector(".navState")!.textContent).toBe("needs you");
    expect(needs().querySelector(".navSecCount")!.textContent).toBe("1");
  });

  it("puts a queue item no row holds in Needs you, its pin there; a click opens its card in the chat that asked", () => {
    desk([]);
    const ask = (id: string, question: string) => ({ id, session: "x" + id, agent: "dun", sessionId: "x" + id, cwd: "/w/site", step: "1", kind: "text", question, at: "2026-12-26T10:00:00Z" });
    setPlansForTest(H, { plans: [], asks: [ask("a", "First?"), ask("b", "Second?")] });
    setPinnedForTest([{ section: "asks", key: H + "\nb", host: H }]);
    act(() => root.render(<SideNav variant="rail" />));
    const rows = [...needs().querySelectorAll<HTMLElement>(".navQItem")];
    expect(rows.map((r) => r.querySelector(".navT")!.textContent)).toEqual(["site asks: Second?", "site asks: First?"]); // the pinned one first
    expect(rows[0].querySelector(".navPin")!.getAttribute("aria-pressed")).toBe("true");
    act(() => rows[1].querySelector<HTMLButtonElement>(".navQ")!.click());
    const wins = Object.values(store.get().wins) as any[];
    expect(wins.filter((w) => w.kind === "session").map((w) => w.sessionId)).toEqual(["xa"]); // the chat that asked
    expect(wins.filter((w) => w.kind === "artifact").map((w) => w.ask)).toEqual(["a"]); // its Full Ask View
    expect(store.get().wins[store.PLANS_WIN]).toBeUndefined(); // never the queue
  });
});

describe("the switcher's rows for what the side bar no longer lists", () => {
  it("opens the queue, first among the windows while anything waits", () => {
    desk([]);
    const q = askRows({ plans: [], asks: [{} as any, {} as any], askSteps: [] }, 0).find((r) => r.label === "Waiting on you, one at a time")!;
    expect(q.detail).toBe("2 waiting: each with its briefing, Later and Next");
    expect(q.rank).toBeLessThan(5);
    act(() => q.run("new"));
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { queue: "" } });
    expect(askRows({ plans: [], asks: [], askSteps: [] }, 0).find((r) => r.label === "Waiting on you, one at a time")!.detail).toBe("nothing waits on you");
  });
});

describe("a change not confirmed yet, on its row", () => {
  function asked() {
    desk([sess("s-web", "/w/web", "Summarize the work")]);
    applyTo(H, {
      epoch: "e1",
      seq: 1,
      snapshot: true,
      records: [
        chatRec("s-web", "/w/web", { title: "Summarize the work", ask: { state: "needs", signal: "Proposal: the post for #team", need: "review", needs: ["q:p1"], tree: ["s-web"] } }),
        questionRec({ id: "p1", session: "s-web", step: "1", kind: "approve", question: "the post for #team" }),
      ],
    });
  }
  const key = () => sess("s-web", "/w/web", "").key;
  const snip = () => rowOf(key()).querySelector(".navSnip")!;
  const act_ = () => rowOf(key()).querySelector<HTMLButtonElement>(".navRowAct button");

  it("says it is sending in its line, with no act; refused, why and Retry; settled, the row is as before", () => {
    asked();
    act(() => root.render(<SideNav variant="rail" />));
    expect(act_()!.textContent).toBe("Review");
    let n = 0;
    act(() => void (n = begin({ host: H, id: "q:p1", kind: "answer", what: "approve" })));
    expect(snip().textContent).toBe("Approve · sending…");
    expect(snip().classList.contains("navPending")).toBe(true);
    expect(act_()).toBeNull(); // nothing to do while it sends
    const retry = vi.fn();
    act(() => fail(n, "the step is closed", retry));
    expect(snip().textContent).toBe("Not done: approve · the step is closed");
    expect(snip().classList.contains("failed")).toBe(true);
    expect(act_()!.textContent).toBe("Retry");
    act(() => act_()!.click());
    expect(retry).toHaveBeenCalledTimes(1);
    act(() => settle(n));
    expect(snip().textContent).toBe("Proposal: the post for #team");
    expect(act_()!.textContent).toBe("Review");
  });

  it("shows whatever the row's setting for what it last did says", () => {
    setSnippetMode("names");
    try {
      asked();
      act(() => root.render(<SideNav variant="rail" />));
      act(() => void begin({ host: H, id: "q:p1", kind: "answer", what: "approve" }));
      expect(snip().textContent).toBe("Approve · sending…");
    } finally {
      setSnippetMode("always");
    }
  });
});
