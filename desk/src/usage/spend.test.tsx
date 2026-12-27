// @vitest-environment happy-dom
// Spend partitioned by chat (docs/product.md "Spend is partitioned by
// chat"; spend.ts, spendwindow.ts, SpendViews.tsx): one window for every
// figure, today by default and kept on the device; each figure names it;
// a chat's composer shows its spend with its sub-chats rolled up, read
// again on each usage_update (push, no timer), and tapped breaks it down
// by chat, each line opening that chat; the report partitions the host's
// window by context, then ask, then chat. Run with TZ=UTC.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "../tiles/SessionTile";
import { UsageWin } from "./UsageWin";
import { resetSpendReads, spendCost, spendText, toChatSpend, toHostSpend } from "./spend";
import { applyTo, resetModels } from "../model/store";
import { chatRec } from "../model/testrecs";
import { resetSpendWindow, setSpendWindow, spendWindow, toWindow, windowBounds, windowName } from "./spendwindow";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let asked: string[];
let answer: (q: URLSearchParams) => unknown;

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const usd = (cost: number, rounds = 1, extra: object = {}) => ({ rounds, prompt: 10, cached: 0, completion: 1, cost, currency: "USD", costed: rounds, ...extra });
const none = { rounds: 0, prompt: 0, cached: 0, completion: 0 };

beforeEach(() => {
  localStorage.clear();
  resetSpendWindow();
  resetSpendReads();
  asked = [];
  answer = () => undefined;
  globalThis.fetch = (async (url: string) => {
    if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
    const u = new URL(String(url), "http://x");
    if (u.pathname.endsWith("/model")) return new Response("no", { status: 404 }); // the window's chain up (model/chain.ts): no model here
    asked.push(u.search.slice(1));
    const a = answer(u.searchParams);
    return a === undefined ? new Response("no", { status: 404 }) : new Response(JSON.stringify(a), { status: 200 });
  }) as any;
  store.setConnForTest("box", "dun", { state: "open", request: async () => ({}) as any });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "dun", null);
});

describe("the spend window", () => {
  const now = new Date("2026-12-23T15:30:00Z"); // TZ=UTC: the device's day is Dec 23

  it("is today by default, from the device's midnight, and names itself", () => {
    expect(spendWindow()).toEqual({ kind: "today" });
    expect(windowBounds({ kind: "today" }, now)).toEqual({ since: "2026-12-23T00:00:00.000Z" });
    expect(windowName({ kind: "today" })).toBe("today");
  });

  it("counts 7 and 30 days with today in them; all time has no bounds", () => {
    expect(windowBounds({ kind: "days", days: 7 }, now)).toEqual({ since: "2026-12-17T00:00:00.000Z" });
    expect(windowBounds({ kind: "days", days: 30 }, now)).toEqual({ since: "2026-11-24T00:00:00.000Z" });
    expect(windowBounds({ kind: "all" }, now)).toEqual({});
    expect(windowName({ kind: "days", days: 7 })).toBe("7 days");
    expect(windowName({ kind: "all" })).toBe("all time");
  });

  it("takes a range's days whole, its last day to its end", () => {
    expect(windowBounds({ kind: "range", from: "2026-12-01", to: "2026-12-05" }, now)).toEqual({ since: "2026-12-01T00:00:00.000Z", until: "2026-12-06T00:00:00.000Z" });
    expect(windowName({ kind: "range", from: "2026-12-01", to: "2026-12-05" })).toBe("Dec 1–5");
    expect(windowName({ kind: "range", from: "2026-11-28", to: "2026-12-03" })).toBe("Nov 28 – Dec 3");
    expect(windowName({ kind: "range", from: "2026-12-04", to: "2026-12-04" })).toBe("Dec 4");
    expect(toWindow({ kind: "range", from: "2026-12-05", to: "2026-12-01" })).toBeUndefined();
    expect(toWindow({ kind: "days", days: 9 })).toBeUndefined();
  });

  it("is one choice, kept on the device", () => {
    setSpendWindow({ kind: "days", days: 30 });
    resetSpendWindow(); // a reload: read back from localStorage
    expect(spendWindow()).toEqual({ kind: "days", days: 30 });
    setSpendWindow({ kind: "today" });
    resetSpendWindow();
    expect(spendWindow()).toEqual({ kind: "today" });
  });
});

describe("a figure", () => {
  it("is only what the ledger reported, currencies apart", () => {
    expect(spendText({ kind: "today" }, usd(1.2))).toBe("today $1.20");
    expect(spendCost(none)).toBe("none");
    expect(spendCost({ rounds: 3, prompt: 1, cached: 0, completion: 1 })).toBe("not reported");
    expect(spendCost(usd(1.2, 2, { mixed: true, costs: { USD: 1.2, EUR: 3 } }))).toBe("$1.20 · 3.00 EUR");
    expect(spendCost(usd(42))).toBe("$42");
  });
});

// A main chat s1 with sub-agent s1.1 and s1.2 (nested s1.2.1 is not drawn
// in it; none was spent).
const tree = (own: number, sub: number) => ({
  chat: "s1",
  own: usd(own),
  all: usd(own + sub + 0.25, 3),
  chats: [
    { chat: "s1", own: usd(own), all: usd(own + sub + 0.25, 3) },
    { chat: "s1.1", parent: "s1", own: usd(sub), all: usd(sub) },
    { chat: "s1.2", parent: "s1", own: usd(0.25), all: usd(0.25) },
  ],
});

function showChat(over: Partial<Session> = {}) {
  const s: Session = {
    ...applyNotes(newSession("s1", "dun", "/w/dun", "box"), [], 0),
    title: "Fix the build",
    usage: { used: 47_234, size: 262_144, cost: { amount: 99, currency: "USD", estimate: false } },
    ...over,
  };
  const sub = { ...applyNotes(newSession("s1.1", "dun", "/w/dun", "box"), [], 0), title: "find the cause" };
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s, [sub.key]: sub }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  act(() => root.render(<SessionTile skey={s.key} />));
  return s.key;
}

const usageButton = () => host.querySelector<HTMLButtonElement>("button.cUsage")!;

describe("the composer's spend", () => {
  it("shows the chat's spend for the window with its sub-chats, not the session's lifetime", async () => {
    let own = 0.5;
    answer = (q) => (q.get("kind") === "chat" && q.get("session") === "s1" ? tree(own, 0.45) : undefined);
    showChat();
    await flush();
    expect(usageButton().textContent).toBe("47.2ktoday $1.20");
    expect(usageButton().title).toBe("Context 47.2k of 262k · today $1.20 with sub-chats, $0.50 its own");
    expect(usageButton().textContent).not.toContain("99");
    expect(asked.at(-1)).toBe(`kind=chat&session=s1&since=${encodeURIComponent(new Date(new Date().setHours(0, 0, 0, 0)).toISOString())}`);

    // A round ends: its usage_update moves the figure, read again then.
    const n = asked.length;
    own = 1.5;
    const k = "box/dun/s1";
    act(() =>
      store.set((st) => ({
        sessions: { ...st.sessions, [k]: applyNotes(st.sessions[k], [{ method: "session/update", params: { sessionId: "s1", update: { sessionUpdate: "usage_update", used: 48_000, size: 262_144, cost: { amount: 100, currency: "USD" } } } } as any], 0) },
      })),
    );
    await flush();
    expect(asked.length).toBe(n + 1);
    expect(usageButton().textContent).toBe("48ktoday $2.20");
  });

  it("is read again for a new window, every figure at once, and names it", async () => {
    answer = (q) => (q.get("kind") === "chat" ? { ...tree(0.5, 0.45), all: usd(q.has("since") ? 1.2 : 30, 3) } : undefined);
    showChat();
    await flush();
    expect(usageButton().textContent).toContain("today $1.20");
    act(() => setSpendWindow({ kind: "all" }));
    await flush();
    expect(asked.at(-1)).toBe("kind=chat&session=s1");
    expect(usageButton().textContent).toContain("all time $30");
  });

  it("breaks down by chat when tapped, each line opening its chat", async () => {
    answer = (q) => (q.get("kind") === "chat" ? tree(0.5, 0.45) : undefined);
    showChat();
    await flush();
    await act(async () => usageButton().click());
    const pop = host.querySelector<HTMLElement>('[role="dialog"][aria-label="Spend"]')!;
    expect(pop).toBeTruthy();
    expect(pop.textContent).toContain("Spend · today");
    expect(pop.textContent).toContain("today $1.20 with sub-chats · $0.50 its own");
    const lines = [...pop.querySelectorAll<HTMLButtonElement>(".spendLine")].map((b) => b.textContent);
    expect(lines).toEqual(["Fix the build$0.50", "find the cause$0.45", "sub-agent 2$0.25"]);
    // The window choice is in it: one choice for every figure.
    const radios = [...pop.querySelectorAll<HTMLButtonElement>('[role="radio"]')].map((b) => b.textContent + (b.getAttribute("aria-checked") === "true" ? "*" : ""));
    expect(radios).toEqual(["Today*", "7 days", "30 days", "All time", "Range"]);
    // A line opens its chat: the sub-agent's session, held, comes up.
    const line = [...pop.querySelectorAll<HTMLButtonElement>(".spendLine")][1];
    await act(async () => line.click());
    expect(Object.values(store.get().wins).some((w: any) => w.kind === "session" && w.sessionId === "s1.1")).toBe(true);
  });

  it("is on a discussion's composer too", async () => {
    answer = (q) => (q.get("kind") === "chat" && q.get("session") === "s1" ? tree(0.5, 0.45) : undefined);
    const s: Session = { ...applyNotes(newSession("s1", "dun", "/w/dun", "box"), [], 0), usage: { used: 1000, size: 262_144 } };
    store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
    act(() => root.render(<SessionTile skey={s.key} discussion />));
    await flush();
    expect(usageButton().textContent).toBe("1ktoday $1.20");
  });
});

// A stream the ask started in another folder (dun_subproject; docs/notes/
// stream-children.md, phase c): the host rolls its spend into the ask's
// (the gateway's /usage, by its model's tree). The ask's composer shows
// the total with its own part beside it; tapped, the stream is a line
// under the ask, named as its record names it, opening its own chat in
// its folder; a round in the stream reads the ask's figure again.
describe("an ask's spend with the stream it started", () => {
  afterEach(() => resetModels());
  const withStream = {
    chat: "s1",
    own: usd(0.5),
    all: usd(1.25, 3),
    chats: [
      { chat: "s1", own: usd(0.5), all: usd(1.25, 3) },
      { chat: "k1", parent: "s1", own: usd(0.5), all: usd(0.75, 2) },
      { chat: "k1.1", parent: "k1", own: usd(0.25), all: usd(0.25) },
    ],
  };
  const model = () =>
    act(() =>
      applyTo("box", {
        epoch: "e1",
        seq: 1,
        snapshot: true,
        records: [chatRec("s1", "/w/dun", { title: "Fix the build" }), chatRec("k1", "/w/dun/fix-login", { title: "Fix the login bug", parent: { id: "s1" }, spawned: true })],
      }),
    );

  it("shows the total with its own part, the stream a line under the ask opening its chat in its folder", async () => {
    answer = (q) => (q.get("kind") === "chat" && q.get("session") === "s1" ? withStream : undefined);
    model();
    showChat();
    await flush();
    expect(usageButton().title).toBe("Context 47.2k of 262k · today $1.25 with sub-chats, $0.50 its own");
    await act(async () => usageButton().click());
    const pop = host.querySelector<HTMLElement>('[role="dialog"][aria-label="Spend"]')!;
    const lines = [...pop.querySelectorAll<HTMLButtonElement>(".spendLine")];
    expect(lines.map((b) => b.textContent)).toEqual(["Fix the build$0.50", "fix-login: Fix the login bug$0.50", "sub-agent 1$0.25"]);
    expect(lines.map((b) => b.style.paddingLeft)).toEqual(["8px", "22px", "36px"]);
    await act(async () => lines[1].click());
    const w = Object.values(store.get().wins).find((x: any) => x.kind === "session" && x.sessionId === "k1") as any;
    expect(w).toEqual(expect.objectContaining({ agent: "dun", cwd: "/w/dun/fix-login" }));
  });

  it("is read again when the stream spends", async () => {
    answer = (q) => (q.get("kind") === "chat" ? withStream : undefined);
    model();
    showChat();
    const kid: Session = applyNotes(newSession("k1", "dun", "/w/dun/fix-login", "box"), [], 0);
    act(() => store.set((st) => ({ sessions: { ...st.sessions, [kid.key]: kid } })));
    await flush();
    const n = asked.filter((q) => q.includes("session=s1")).length;
    act(() =>
      store.set((st) => ({
        sessions: { ...st.sessions, [kid.key]: applyNotes(st.sessions[kid.key], [{ method: "session/update", params: { sessionId: "k1", update: { sessionUpdate: "usage_update", used: 1000, size: 262_144, cost: { amount: 1, currency: "USD" } } } } as any], 0) },
      })),
    );
    await flush();
    expect(asked.filter((q) => q.includes("session=s1")).length).toBe(n + 1);
  });
});

describe("the report", () => {
  const hostAnswer = {
    since: "2026-12-23T00:00:00Z",
    total: usd(1.85, 6, { mixed: true, costs: { USD: 1.85, EUR: 2 } }),
    contexts: [
      {
        context: "/w/api",
        total: usd(2, 1, { currency: "EUR" }),
        asks: [{ root: "t1", agent: "dun", total: usd(2, 1, { currency: "EUR" }), chats: [{ chat: "t1", own: usd(2, 1, { currency: "EUR" }), all: usd(2, 1, { currency: "EUR" }) }] }],
      },
      {
        context: "/w/site",
        total: usd(1.75, 4),
        asks: [
          {
            root: "s1",
            agent: "dun",
            title: "Fix the build",
            total: usd(1.75, 4),
            chats: [
              { chat: "s1", own: usd(0.25), all: usd(1.75, 4) },
              { chat: "s1.1", parent: "s1", own: usd(0.5, 2), all: usd(0.5, 2) },
              { chat: "s1.2", parent: "s1", own: usd(1), all: usd(1) },
            ],
          },
          { root: "s9", agent: "dun", total: { rounds: 1, prompt: 30, cached: 0, completion: 3 }, chats: [{ chat: "s9", own: { rounds: 1, prompt: 30, cached: 0, completion: 3 }, all: { rounds: 1, prompt: 30, cached: 0, completion: 3 } }] },
        ],
      },
    ],
  };

  it("partitions the window's total by context, then ask, then chat", async () => {
    answer = (q) => (q.get("kind") === "spend" ? hostAnswer : undefined);
    store.set({ wins: {}, hosts: [{ name: "box", reachable: true, agents: [], self: true } as any], sessions: {} });
    act(() => root.render(<UsageWin host="box" />));
    await flush();
    const rep = host.querySelector<HTMLElement>('[aria-label="Spend by context"]')!;
    expect(rep.querySelector(".spendTotal")!.textContent).toBe("today $1.85 · 2.00 EUR");
    const ctx = [...rep.querySelectorAll<HTMLElement>(".spendCtx")].map((c) => c.querySelector(".spendRow")!.textContent);
    expect(ctx).toEqual(["api2.00 EUR", "site$1.75"]);
    const site = rep.querySelectorAll<HTMLElement>(".spendCtx")[1];
    expect([...site.querySelectorAll(".spendAsk")].map((b) => b.textContent)).toEqual(["Fix the build$1.75", "s9not reported"]);
    expect([...site.querySelectorAll(".spendList .spendList .spendLine")].map((b) => b.textContent)).toEqual(["Fix the build$0.25", "sub-agent 1$0.50", "sub-agent 2$1.00"]);
    expect(asked).toContain(`kind=spend&since=${encodeURIComponent(new Date(new Date().setHours(0, 0, 0, 0)).toISOString())}`);
  });

  it("opens an ask's chat from its line", async () => {
    answer = (q) => (q.get("kind") === "spend" ? hostAnswer : undefined);
    store.set({ wins: {}, layout: wm.empty, hosts: [{ name: "box", reachable: true, agents: [], self: true } as any], sessions: {} });
    act(() => root.render(<UsageWin host="box" />));
    await flush();
    const ask = [...host.querySelectorAll<HTMLButtonElement>(".spendAsk")].find((b) => b.textContent!.startsWith("Fix the build"))!;
    await act(async () => ask.click());
    expect(Object.keys(store.get().sessions)).toContain("box/dun/s1");
  });

  it("checks what the host sent", () => {
    expect(toHostSpend({ nope: 1 })).toBeUndefined();
    expect(toChatSpend({ chat: 1 })).toBeUndefined();
    const c = toChatSpend({ chat: "s1", own: none, all: none })!;
    expect(c.chats).toEqual([]);
  });
});
