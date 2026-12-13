// @vitest-environment happy-dom
// Close… (close/CloseAsk.tsx, store.closeSession; docs/dun-acp.md
// "Closing, archiving and deleting sessions"): five reasons, one click or
// 1–5 closes, an optional note, the review toggle's default per reason and
// the person's remembered choice; the gateway is asked to archive and the
// desk drops the session, holding its review; archived sessions are not
// the side bar's and come last, dimmed, in the switcher.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { navModel, runningElsewhere } from "../nav/model";
import { previousRows } from "../Switcher";
import type { Logged } from "../recent";
import { CloseAsk, CloseSession } from "./CloseAsk";
import { REVIEW_DEFAULT, reviewFor, type Reason } from "./close";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let asked: [string, any][] = [];
let answer: any = {};
const fake = {
  state: "open" as const,
  request: async (method: string, params: any) => {
    asked.push([method, params]);
    if (method === "_dunacp/session/archive") return answer;
    if (method === "session/load" && params.sessionId === "r1") {
      // The gateway's replay of the review: its title and its mark.
      store.handleNotifyForTest("box", "fake", "session/update", { sessionId: "r1", update: { sessionUpdate: "session_info_update", title: "Review: Alpha" } });
      store.handleNotifyForTest("box", "fake", "_dunacp/session_mark", { sessionId: "r1", archived: null, reviewOf: "s1" });
    }
    return {};
  },
};

const said = (id: string) => ({ method: "session/update", params: { sessionId: id, update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "fix it" } } } });
const used = (id: string, cwd: string, extra: Partial<Session> = {}): Session => ({ ...applyNotes(newSession(id, "fake", cwd, "box"), [said(id)], 0), ...extra });

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  asked = [];
  answer = { archived: { reason: "done", at: "2026-12-12T10:00:00Z" } };
  localStorage.clear();
  store.setConnForTest("box", "fake", fake);
  const a = used("s1", "/w/alpha", { title: "Alpha" });
  const b = used("s2", "/w/beta");
  const wa: store.Win = { id: "wa", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s1", cwd: "/w/alpha" };
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [a.key]: a, [b.key]: b }, wins: { wa }, layout: wm.open(wm.empty, "wa"), phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const flush = () => act(async () => {});
const opts = () => [...host.querySelectorAll<HTMLElement>('[role="option"]')];
const box = () => host.querySelector<HTMLElement>(".choices")!;
const review = () => host.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
const key = (k: string, el: Element = box()) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true })));
const keys = () => Object.keys(store.get().sessions).map((k) => k.split("/")[2]);

function prompt() {
  const got: [Reason, string, boolean][] = [];
  let cancelled = 0;
  act(() => root.render(<CloseAsk title="Alpha" onClose={(r, n, v) => void got.push([r, n, v])} onCancel={() => cancelled++} />));
  return { got, cancelled: () => cancelled };
}

describe("the Close… prompt", () => {
  it("asks why, with the five reasons stacked, a note row and the review toggle", () => {
    prompt();
    expect(host.querySelector(".chQ")!.textContent).toBe("Close “Alpha” because…");
    expect(opts().map((o) => o.querySelector(".chLabel")!.textContent)).toEqual(["Done", "Abandoned", "Superseded", "Duplicate", "Blocked"]);
    expect(host.querySelector<HTMLInputElement>("input.chFree")!.placeholder).toBe("Note (optional)");
    expect(host.querySelector(".chFoot label")!.textContent).toBe("Review this session");
  });

  it("closes on one click, with the note typed first", () => {
    const p = prompt();
    const input = host.querySelector<HTMLInputElement>("input.chFree")!;
    act(() => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      set.call(input, " merged as #412 ");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => opts()[2].click());
    expect(p.got).toEqual([["superseded", "merged as #412", false]]);
  });

  it("picks a reason with 1–5; Esc cancels", () => {
    const p = prompt();
    key("5");
    expect(p.got).toEqual([["blocked", "", false]]);
    key("Escape");
    expect(p.cancelled()).toBe(1);
  });

  it("ticks review by default for Done and Abandoned, not for the others, as the highlight moves", () => {
    expect(REVIEW_DEFAULT).toEqual({ done: true, abandoned: true, superseded: false, duplicate: false, blocked: false });
    prompt();
    const seen: boolean[] = [];
    for (let i = 0; i < 5; i++) {
      seen.push(review().checked);
      key("ArrowDown");
    }
    expect(seen).toEqual([true, true, false, false, false]);
  });

  it("sends each reason's default when untouched", async () => {
    const p = prompt();
    key("1");
    await flush();
    key("2");
    await flush();
    key("4");
    expect(p.got.map((g) => g[2])).toEqual([true, true, false]);
  });

  it("remembers the person's choice for the reason picked", () => {
    const p = prompt();
    act(() => review().click()); // Done, unticked
    key("1");
    expect(p.got).toEqual([["done", "", false]]);
    expect(reviewFor("done")).toBe(false);
    expect(reviewFor("abandoned")).toBe(true); // the others keep theirs
    act(() => root.unmount());
    root = createRoot(host);
    prompt();
    expect(review().checked).toBe(false); // Done, highlighted first, as last chosen
  });
});

describe("closing through the store", () => {
  it("asks its gateway to archive it with the reason, note, review, name and folder, and drops it and its window", async () => {
    act(() => root.render(<CloseSession skey="box/fake/s1" done={() => {}} />));
    key("1");
    await flush();
    expect(asked).toEqual([["_dunacp/session/archive", { sessionId: "s1", reason: "done", note: undefined, review: true, title: "Alpha", cwd: "/w/alpha" }]]);
    expect(keys()).toEqual(["s2"]);
    expect(store.get().wins.wa).toBeUndefined();
    expect(store.get().toast).toBe("Closed “Alpha” · Done.");
  });

  it("holds the review session it started, attached, with no window", async () => {
    answer = { archived: { reason: "done", at: "x", review: "r1" }, review: { sessionId: "r1", title: "Review: Alpha" } };
    expect(await store.closeSession("box/fake/s1", "done", "", true)).toBe(true);
    await flush();
    const r = store.get().sessions["box/fake/r1"];
    expect(r?.title).toBe("Review: Alpha");
    expect(r?.reviewOf).toBe("s1");
    expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "r1")).toBe(false);
    expect(asked.map(([m, p]) => [m, p.sessionId])).toContainEqual(["session/load", "r1"]);
    expect(store.get().toast).toBe("Closed “Alpha” · Done. Its review started.");
  });

  it("keeps it when the gateway refuses", async () => {
    store.setConnForTest("box", "fake", { state: "open", request: async () => Promise.reject(new Error("no")) });
    expect(await store.closeSession("box/fake/s2", "blocked", "", false)).toBe(false);
    expect(keys()).toContain("s2");
    expect(store.get().toast).toBe("Could not close the session: no");
  });
});

describe("archived sessions", () => {
  it("are not the side bar's", () => {
    const s3 = applyNotes(used("s3", "/w/c"), [{ method: "_dunacp/session_mark", params: { sessionId: "s3", archived: { reason: "done", at: "x" } } }]);
    expect(s3.archived?.reason).toBe("done");
    store.set((st) => ({ sessions: { ...st.sessions, [s3.key]: s3 } }));
    expect(navModel(store.get()).sessions.map((n) => n.s.id)).toEqual(["s1", "s2"]);
    const live = (id: string, archived?: any): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/w", updated: "2026-12-12T10:00:00Z", size: 1, live: false, dund: true, status: "live", archived });
    expect(runningElsewhere({ box: [live("d1"), live("d2", { reason: "done", at: "x" })] }, {}).map((l) => l.sessionId)).toEqual(["d1"]);
  });

  it("come last in the switcher, dimmed, their reason before the snippet", () => {
    const l = (id: string, archived?: any): Logged => ({ host: "box", agent: "fake", sessionId: id, cwd: "/w", updated: "2026-12-12T10:00:00Z", size: 1, live: false, last: "the end", archived });
    const rows = previousRows({ box: [l("p1", { reason: "done", note: "shipped", at: "x" }), l("p2")] }, {});
    expect(rows.map((r) => [r.l.sessionId, r.detail, r.dim])).toEqual([
      ["p1", "Done · shipped · the end", true],
      ["p2", "the end", false],
    ]);
    expect(rows[0].rank).toBeGreaterThan(rows[1].rank);
  });

  it("another desk's close drops it here too", async () => {
    store.handleNotifyForTest("box", "fake", "_dunacp/session_mark", { sessionId: "s2", archived: { reason: "duplicate", at: "x" } });
    expect(keys()).toEqual(["s1"]);
    store.handleNotifyForTest("box", "fake", "_dunacp/session_mark", { sessionId: "s1", archived: null, reviewOf: "s0" });
    expect(store.get().sessions["box/fake/s1"].reviewOf).toBe("s0");
  });
});
