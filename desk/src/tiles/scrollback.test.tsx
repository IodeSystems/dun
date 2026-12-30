// @vitest-environment happy-dom
// Scrollback loads and lets go both ways (Carl 2026-12-28: "Why can't I
// scroll back -- dun seems to cap my back scrolling (it should dynamically
// load (and unload))"; docs/dun-acp.md "Long sessions"). A long session (600 entries) in
// the real ChatLog, in each frame it is drawn in: the desk's tile, the
// phone's window, and a phone shell's view (a file's chat). Scrolling up
// reaches the first item, paging it in from the gateway; the rows far below
// are let go and come back on the way down; back at the newest, the pages
// held far above are let go. The IntersectionObserver is a fake driven by
// the test, its root the element the log scrolls in. happy-dom has no
// layout: the scroll positions are set by hand.

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { MOST, PAGE } from "../logwin";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { Shell } from "../phone/Shell";
import { ChatLog, SessionTile } from "./SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

type Obs = { cb: IntersectionObserverCallback; on: boolean; root: Element | null; margin: string; el?: Element };
const observers: Obs[] = [];
class FakeIO {
  r: Obs;
  constructor(cb: IntersectionObserverCallback, o?: IntersectionObserverInit) {
    this.r = { cb, on: true, root: (o?.root as Element) ?? null, margin: o?.rootMargin ?? "" };
    observers.push(this.r);
  }
  observe(el: Element) {
    this.r.el = el;
  }
  disconnect() {
    this.r.on = false;
  }
}
(globalThis as any).IntersectionObserver = FakeIO;

// The gateway's log: entry k (1-based seq) is the person's "u.k." when k is
// odd, the agent's "a.k." when even: one item each.
const ALL = 600;
const WINDOW = 200; // the newest window the load answered with
const PAGE_ENTRIES = 100; // what each _dun/session_window gives
const entry = (k: number) => ({
  method: "session/update",
  params: { sessionId: "s1", update: { sessionUpdate: k % 2 ? "user_message_chunk" : "agent_message_chunk", content: { type: "text", text: (k % 2 ? "u." : "a.") + k + "." } } },
});
const range = (lo: number, hi: number) => Array.from({ length: hi - lo }, (_, i) => entry(lo + i)); // [lo, hi)

let host: HTMLDivElement;
let root: Root;
let skey: string;
let asked: number;
beforeEach(() => {
  observers.length = 0;
  asked = 0;
  store.setConnForTest("box", "fake", {
    state: "open",
    request: async (method: string, p: any) => {
      if (method !== "_dun/session_window") return {};
      asked++;
      const lo = Math.max(1, p.before - PAGE_ENTRIES);
      return { entries: range(lo, p.before), first: lo, hasOlder: lo > 1 };
    },
  } as any);
  const first = ALL - WINDOW + 1;
  const s = { ...applyNotes(newSession("s1", "fake", "/w", "box"), range(first, ALL + 1), 0), connected: true, firstSeq: first, hasOlder: true };
  skey = s.key;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const log = () => host.querySelector<HTMLDivElement>(".log")!;
const rendered = () => (log().textContent?.match(/[ua]\.\d+\./g) ?? []).length;
const shows = (k: number) => log().textContent!.includes((k % 2 ? "u." : "a.") + k + ".");
const live = (margin: string) => observers.filter((o) => o.on && o.margin === margin).at(-1);
const TOP = "400px 0px 0px 0px";
const BOTTOM = "0px 0px 400px 0px";
// The person scrolls by dy (column-reverse: up is negative), then the line
// at that end is in view.
async function scroll(dy: number, margin: string) {
  act(() => {
    log().scrollTop = Math.min(0, log().scrollTop + dy);
    log().dispatchEvent(new Event("scroll"));
  });
  const io = live(margin);
  if (!io) return false;
  expect(io.root).toBe(log()); // observed against the element that scrolls
  await act(async () => io.cb([{ isIntersecting: true, boundingClientRect: { bottom: 20 } } as any], io as any));
  return true;
}

const frames: [string, () => void][] = [
  [
    "the desk's tile",
    () => {
      const s = store.get().sessions[skey];
      store.set({ host: "box", hosts: [], conns: {}, sessions: { [skey]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true });
      act(() => root.render(<SessionTile skey={skey} />));
    },
  ],
  [
    "the phone",
    () => {
      const s = store.get().sessions[skey];
      store.set({ host: "box", hosts: [], conns: {}, sessions: { [skey]: s }, wins: {}, layout: wm.empty, phone: true, popout: null, sidenav: false });
      act(() => root.render(<SessionTile skey={skey} />));
    },
  ],
  [
    "a phone shell's view",
    () => {
      const s = store.get().sessions[skey];
      store.set({ host: "box", hosts: [], conns: {}, sessions: { [skey]: s }, wins: {}, layout: wm.empty, phone: true, popout: null, sidenav: false });
      act(() => root.render(<Shell title="notes.md" views={[{ id: "chat", label: "Chat", body: <ChatLog skey={skey} discussion /> }]} first="chat" />));
    },
  ],
];

describe("scrollback", () => {
  for (const [name, draw] of frames) {
    it(`reaches the first item and lets go both ways: ${name}`, async () => {
      const first = ALL - WINDOW + 1;
      const s0 = { ...applyNotes(newSession("s1", "fake", "/w", "box"), range(first, ALL + 1), 0), connected: true, firstSeq: first, hasOlder: true };
      store.set({ sessions: { [skey]: s0 } });
      draw();
      expect(shows(ALL)).toBe(true);
      expect(rendered()).toBe(PAGE);
      // Up, all the way: every page comes from the gateway, and never more
      // than MOST rows (and the step being made) are drawn.
      let most = 0;
      for (let i = 0; i < 200 && !shows(1); i++) {
        expect(await scroll(-500, TOP)).toBe(true);
        most = Math.max(most, rendered());
      }
      expect(shows(1)).toBe(true);
      expect(asked).toBe((ALL - WINDOW) / PAGE_ENTRIES);
      expect(store.get().sessions[skey].hasOlder).toBe(false);
      expect(shows(ALL)).toBe(false); // the newest were let go
      expect(log().textContent).toMatch(/\d+ later/);
      expect(most).toBeLessThanOrEqual(MOST + PAGE_ENTRIES);
      // Down again: the rows below come back, and the top goes.
      for (let i = 0; i < 200 && !shows(ALL); i++) expect(await scroll(500, BOTTOM)).toBe(true);
      expect(shows(ALL)).toBe(true);
      expect(shows(1)).toBe(false);
      expect(log().textContent).not.toMatch(/\d+ later/);
      expect(rendered()).toBeLessThanOrEqual(MOST);
      // At the newest, new items come: the pages held far above are let go,
      // and "earlier" asks for them again.
      act(() => {
        log().scrollTop = 0;
        log().dispatchEvent(new Event("scroll"));
      });
      for (let k = 0; k < 2 * MOST; k += PAGE) {
        act(() => {
          const st = store.get();
          store.set({ sessions: { ...st.sessions, [skey]: applyNotes(st.sessions[skey], range(ALL + k + 1, ALL + k + PAGE + 1), 0) } });
        });
      }
      const s = store.get().sessions[skey];
      expect(s.items.length).toBe(WINDOW + 2 * MOST); // every older page let go: the newest window and what came
      expect(s.pages).toEqual([]);
      expect(s.hasOlder).toBe(true);
      expect(shows(ALL + 2 * MOST)).toBe(true);
    }, 60_000); // a few hundred rows rendered per step: seconds on a busy box, not a hang
  }

  // Carl 2026-12-30: "As I'm scrolling, the bar jumps around ... I can
  // infinitely scroll up or down." MOST counted items: a chat of tool
  // calls (a run of 20 folded to its line is one row) let its bottom go
  // after a dozen rows, so every few wheel ticks up the window was cut
  // again, the scrollbar jumped, and it never reached an end.
  it("counts rows, not items: a run of calls folded to its line is one row", async () => {
    const upd = (u: object) => ({ method: "session/update", params: { sessionId: "s1", update: u } });
    const notes: object[] = [];
    const TURNS = 40;
    const CALLS = 20;
    for (let i = 0; i < TURNS; i++) {
      notes.push(upd({ sessionUpdate: "user_message_chunk", content: { type: "text", text: `u.${i}.` } }));
      for (let j = 0; j < CALLS; j++) {
        const id = `t${i}.${j}`;
        notes.push(upd({ sessionUpdate: "tool_call", toolCallId: id, title: "cat f", kind: "read", status: "pending", rawInput: { command: "cat f" } }));
        notes.push(upd({ sessionUpdate: "tool_call_update", toolCallId: id, status: "completed", content: [{ type: "content", content: { type: "text", text: "ok" } }], rawOutput: { exitCode: 0 } }));
      }
      notes.push(upd({ sessionUpdate: "agent_message_chunk", messageId: `m${i}`, content: { type: "text", text: `a.${i}.` } }));
    }
    const s0 = { ...applyNotes(newSession("s1", "fake", "/w", "box"), notes as any, 0), connected: true };
    expect(s0.items.length).toBe(TURNS * (CALLS + 2)); // 880 items: far past MOST
    store.set({ host: "box", hosts: [], conns: {}, sessions: { [skey]: s0 }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true });
    act(() => root.render(<SessionTile skey={skey} />));
    const has = (t: string) => log().textContent!.includes(t);
    expect(has(`a.${TURNS - 1}.`)).toBe(true);
    // Up to the first turn: 120 rows in all, under MOST, so nothing below is let go.
    for (let i = 0; i < 100 && !has("u.0."); i++) expect(await scroll(-500, TOP)).toBe(true);
    expect(has("u.0.")).toBe(true);
    expect(log().textContent).not.toMatch(/\d+ later/);
    expect(has(`a.${TURNS - 1}.`)).toBe(true);
  });

  it("lets go of whole pages only, and none past the last /clear", () => {
    const s0 = { ...applyNotes(newSession("s1", "fake", "/w", "box"), range(1, 301), 0), firstSeq: 1, hasOlder: false, pages: [{ seq: 101, n: 100 }, { seq: 201, n: 100 }] };
    store.set({ sessions: { [skey]: s0 } });
    store.letGoOlder(skey, 150); // the first page only: the second ends past 150
    let s = store.get().sessions[skey];
    expect(s.items.length).toBe(200);
    expect(s).toMatchObject({ firstSeq: 101, hasOlder: true, pages: [{ seq: 201, n: 100 }] });
    store.set({ sessions: { [skey]: { ...s0, clearedAt: 150 } } });
    store.letGoOlder(skey, 250);
    s = store.get().sessions[skey];
    expect(s).toMatchObject({ firstSeq: 101, clearedAt: 50 });
  });

  it("the log is the element that scrolls, in every frame's stylesheet", () => {
    const rule = (css: string, sel: string) => css.match(new RegExp("(^|\\n)" + sel.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "\\s*\\{([^}]*)\\}"))?.[2] ?? "";
    const base = readFileSync("src/styles.css", "utf8");
    expect(rule(base, ".log")).toMatch(/overflow:\s*auto/);
    expect(rule(base, ".log")).toMatch(/flex:\s*1 1 auto/);
    const shell = readFileSync("src/phone/shell.css", "utf8");
    // The shell's view is a flex column that may shrink: the log in it scrolls, not the view.
    expect(rule(shell, ".viewPanel")).toMatch(/min-height:\s*0/);
    expect(rule(shell, ".viewPanel")).toMatch(/flex-direction:\s*column/);
    for (const f of ["src/phone/phone.css", "src/phone/shell.css"]) expect(readFileSync(f, "utf8")).not.toMatch(/\.log\s*\{[^}]*overflow:\s*(hidden|visible)/);
  });
});
