// @vitest-environment happy-dom
// Your asks (yourasks.ts, YourAsksView.tsx, AskItemView.tsx; docs/asks.md
// "Your questions and requests: the other direction"): the list grouped by
// session, its dots, meta lines, filters and counts; one item's window,
// with the person's Accept, Drop and Reopen sent to the host; Archive
// answered; the journal a day at a time, newest first; the search over
// words, resolutions and session names, open and archived.

import { existsSync, readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import * as wm from "../wm";
import { PlansWin } from "../plans/PlansWin";
import { SideNav } from "../nav/SideNav";
import { YourAsksLink } from "../plans/ChatAsks";
import { askRows } from "../Switcher";
import { resetFolds } from "../nav/fold";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { resetGql } from "../gql/client";
import { applyNotes, newSession } from "../session";

import { bySession, dotOf, inChat, inView, journalDays, leftOf, marks, matches, metaOf, openCount, resetYoursForTest, setYoursForTest, toYourAsk, yoursNow } from "./yourasks";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const NOW = Date.parse("2026-12-18T15:06:00Z");
const msg = { id: "m1", at: "2026-12-18T15:02:00Z", text: "why is CI red on dev? and fix it" };
const row = (id: string, more: object = {}) => ({
  id,
  session: "d1",
  name: "api · Write the parser",
  workspace: "/w/api",
  kind: "question",
  words: "why is CI red on dev?",
  message: msg,
  state: "heard",
  done_when: "answered",
  history: [{ at: "2026-12-18T15:02:00Z", state: "heard", by: "agent" }],
  created: "2026-12-18T15:02:00Z",
  open: { agent: "dun", sessionId: "d1", cwd: "/w/api" },
  ...more,
});
const answered = (id: string, more: object = {}) =>
  row(id, {
    state: "answered",
    resolution: "poly-lsp test lost /lsp to a second engine restart after /login",
    history: [
      { at: "2026-12-18T15:02:00Z", state: "heard", by: "agent" },
      { at: "2026-12-18T15:02:00Z", state: "answered", by: "agent" },
    ],
    ...more,
  });
const fixIt = row("ya2", { kind: "request", words: "and fix it", state: "working", from: "ya1", steps: ["3", "4"], agents: ["3"], done_when: "merged to dev and deployed on prod", progress: "merged, not yet deployed", created: "2026-12-18T15:02:01Z" });
const desk = row("ya3", { session: "d2", name: "desk · Plan sheet", workspace: "/w/desk", words: "the composer plan button has a bad sheet", kind: "request", state: "working", agents: ["1"], done_when: "merged to dev", open: { agent: "dun", sessionId: "d2", cwd: "/w/desk" }, created: "2026-12-18T14:00:00Z" });
const waits = row("ya4", { kind: "request", words: "keep the error format readable in logs", state: "working", steps: ["3"], waiting: "step 3 asks: which format", done_when: "merged to dev", created: "2026-12-18T15:03:00Z" });
const sub = row("ya5", { session: "d1.2", chain: ["d1"], words: "is it red on the rc too?", created: "2026-12-18T15:04:00Z", open: { agent: "dun", sessionId: "d1.2", cwd: "/w/api" } });
const accepted = answered("ya6", { words: "how is the relay holding up on hz?", session: "d9", name: "homelab", workspace: "/w/homelab", state: "accepted", resolution: "healthy, none on the relay", archived: "2026-12-18T17:40:00Z", open: { agent: "dun", sessionId: "d9", cwd: "/w/homelab" } });
const dropped = row("ya7", { words: "move the relay to the VPS", kind: "request", session: "d9", name: "homelab", workspace: "/w/homelab", state: "dropped", archived: "2026-12-17T16:30:00Z", history: [{ at: "2026-12-17T16:00:00Z", state: "heard", by: "agent" }, { at: "2026-12-17T16:30:00Z", state: "dropped", by: "you", what: "hz has the capacity" }], open: { agent: "dun", sessionId: "d9", cwd: "/w/homelab" } });
const deployed = answered("ya8", { kind: "request", words: "deploy the relay on hz", state: "accepted", session: "d9", name: "homelab · Relay deploy", workspace: "/w/homelab", resolution: "relay v0.26 on hz, behind the TLS proxy", archived: "2026-12-17T21:15:00Z", open: { agent: "dun", sessionId: "d9", cwd: "/w/homelab" } });
const rows = [answered("ya1"), fixIt, desk, waits, sub, accepted, dropped, deployed];
const items = () => rows.map((r) => toYourAsk("hz", r)!);

describe("the list's model", () => {
  it("dots each item: grey heard, green working, blue waiting on you, amber answered or done; none archived", () => {
    expect(items().map(dotOf)).toEqual(["check", "working", "working", "you", "heard", "", "", ""]);
  });
  it("says kind · state, what is on it, where it came from, and the done when while it is not met", () => {
    const all = items();
    expect(metaOf(all[0], NOW, all)).toBe("question · answered 4m ago");
    expect(metaOf(all[1], NOW, all)).toBe("request · working · 2 steps, sub-agent 3 · merged, not yet deployed · from the question above · done when: merged to dev and deployed on prod");
    expect(metaOf(all[3], NOW, all)).toBe("request · waiting on you · step 3 asks: which format · done when: merged to dev");
    expect(metaOf(toYourAsk("hz", row("x", { kind: "request", state: "done", done_when: "merged" }))!, NOW, all)).toBe("request · done · check it");
  });
  it("shows its step's watch status line and the time left to its deadline, while it is open (F23)", () => {
    const watched = toYourAsk("hz", row("w", { kind: "request", state: "working", steps: ["3"], watch: "running: build 41", deadline: "2026-12-18T17:16:00Z", done_when: "green" }))!;
    expect(metaOf(watched, NOW)).toBe("request · working · step 3 · running: build 41 · 2h 10m left · done when: green");
    const passed = toYourAsk("hz", row("p", { kind: "request", state: "working", steps: ["3"], deadline: "2026-12-18T15:00:00Z", deadline_did: "escalated", done_when: "green" }))!;
    expect(metaOf(passed, NOW)).toBe("request · working · step 3 · deadline passed · escalated · done when: green");
    const done = toYourAsk("hz", row("d", { kind: "request", state: "done", watch: "green", deadline: "2026-12-18T17:16:00Z", done_when: "green" }))!;
    expect(metaOf(done, NOW)).toBe("request · done · check it");
    expect(leftOf("2026-12-18T15:26:00Z", "", NOW)).toBe("due in 20m");
    expect(leftOf("2026-12-21T15:06:00Z", "", NOW)).toBe("3 days left");
    expect(leftOf("", "", NOW)).toBe("");
  });
  it("groups by session, the latest session first, each session's items in the order asked", () => {
    const g = bySession(inView(items(), "open"));
    expect(g.map((x) => x.label)).toEqual(["api · Write the parser", "desk · Plan sheet"]); // a sub-agent's under its parent's
    expect(g[0].items.map((i) => i.id)).toEqual(["ya1", "ya2", "ya4", "ya5"]);
  });
  it("groups by the root session: an ask heard in a session d1 spawned, or in its child, sits under d1", () => {
    const spawned = toYourAsk("hz", row("ya9", { session: "o7", chain: ["d1"], name: "api · Owner of step 3", created: "2026-12-18T15:05:00Z", open: { agent: "dun", sessionId: "o7", cwd: "/w/api" } }))!;
    const deeper = toYourAsk("hz", row("ya10", { session: "o7.1", chain: ["o7", "d1"], created: "2026-12-18T15:05:30Z", open: { agent: "dun", sessionId: "o7.1", cwd: "/w/api" } }))!;
    const g = bySession([...inView(items(), "open"), spawned, deeper]);
    expect(g.map((x) => [x.root, x.label])).toEqual([
      ["d1", "api · Write the parser"],
      ["d2", "desk · Plan sheet"],
    ]);
    expect(g[0].items.map((i) => i.id)).toEqual(["ya1", "ya2", "ya4", "ya5", "ya9", "ya10"]);
    expect([spawned, deeper].filter((i) => inChat(i, "hz/dun/d1")).map((i) => i.id)).toEqual(["ya9", "ya10"]);
    expect(inChat(deeper, "hz/dun/o7")).toBe(true);
    expect(inChat(spawned, "hz/dun/d2")).toBe(false);
  });
  it("filters to one chat and its sub-agents, and counts its open items", () => {
    const all = items();
    expect(all.filter((i) => inChat(i, "hz/dun/d1")).map((i) => i.id)).toEqual(["ya1", "ya2", "ya4", "ya5"]);
    expect(openCount(all, "hz/dun/d1")).toBe(4);
    expect(openCount(all, "hz/dun/d2")).toBe(1);
    expect(openCount(all, "hz/dun/d9")).toBe(0);
    expect(inView(all, "archived").map((i) => i.id)).toEqual(["ya6", "ya7", "ya8"]);
    expect(inView(all, "all")).toHaveLength(8);
  });
  it("groups the journal by day, newest first, today named", () => {
    const d = journalDays(items(), NOW, "UTC");
    expect(d.map((x) => [x.day, x.items.map((i) => i.id)])).toEqual([
      ["Today · Friday 18 December", ["ya6"]],
      ["Thursday 17 December", ["ya8", "ya7"]],
    ]);
  });
  it("searches the words, resolutions and session names, and marks the matches", () => {
    const all = items();
    expect(all.filter((i) => matches(i, "relay")).map((i) => i.id)).toEqual(["ya6", "ya7", "ya8"]);
    expect(all.filter((i) => matches(i, "PLAN SHEET")).map((i) => i.id)).toEqual(["ya3"]);
    expect(all.filter((i) => matches(i, "lsp")).map((i) => i.id)).toEqual(["ya1"]);
    expect(marks("deploy the relay on the Relay", "relay")).toEqual([
      { t: "deploy the ", on: false },
      { t: "relay", on: true },
      { t: " on the ", on: false },
      { t: "Relay", on: true },
    ]);
  });
});

let host: HTMLDivElement;
let root: Root;
let posts: { url: string; body: any }[] = [];
beforeEach(() => {
  resetPlansForTest();
  resetYoursForTest();
  resetFolds();
  posts = [];
  globalThis.fetch = (async (url: string, init?: RequestInit) => {
    if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
    if (init?.method === "POST") {
      const body = JSON.parse(String(init.body));
      posts.push({ url: String(url), body });
      const it = rows.find((r) => r.id === body.item) ?? rows[0];
      const state = body.op === "accept" ? "accepted" : body.op === "drop" ? "dropped" : body.op === "reopen" ? "heard" : it.state;
      return new Response(JSON.stringify({ items: [{ ...it, state, archived: body.op === "reopen" ? undefined : "2026-12-18T15:10:00Z" }] }), { status: 200 });
    }
    return new Response("", { status: 404 });
  }) as any;
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  setYoursForTest("hz", rows);
  // A connection of the test's own: an item's discussion asks its session's
  // agent, and a real one left from a test would close in a later one.
  store.setConnForTest("hz", "dun", { state: "open", init: { agentCapabilities: { _meta: {} } }, request: async () => ({}), notify: () => {} } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => await Promise.resolve());
};
const button = (text: string) => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === text);

describe("the list", () => {
  it("shows each session's open items with their dots and resolutions; Archive answered goes to the host", async () => {
    act(() => root.render(<PlansWin view={{ yours: "open" }} />));
    expect([...host.querySelectorAll(".yaSess")].map((s) => s.firstChild!.textContent)).toEqual(["api · Write the parser", "desk · Plan sheet"]);
    expect(host.querySelector(".yaBar")!.textContent).toContain("2 sessions · 5 open");
    const first = host.querySelector(".yaRow")!;
    expect(first.querySelector(".yaWords")!.textContent).toBe('"why is CI red on dev?"');
    expect(first.querySelector(".yaDot.check")).not.toBeNull();
    expect(first.querySelector(".yaRes")!.textContent).toContain("second engine restart");
    act(() => button("Archive answered")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "archive_answered" }]);
  });
  it("each root session's Answered: the asks put to you that closed in its tree, folded, newest first; a row opens the ask's record (docs/asks.md \"Closed asks\")", () => {
    const closedAsk = (id: string, session: string, at: string, more: object = {}) => ({
      id, session, agent: "dun", sessionId: session, cwd: "/w/api", step: id.slice(2), goal: "Write the parser", kind: "choose", question: "Q " + id, spawnedBy: "",
      status: "answered", answer: { by: "", at, words: `step ${id.slice(2)}: you chose "A"` }, ...more,
    });
    setPlansForTest("hz", {
      plans: [{ session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", goal: "Write the parser", closed: 0, total: 1, spawnedBy: "", steps: [] },
        { session: "d4", agent: "dun", sessionId: "d4", cwd: "/w/api", goal: "lexer", closed: 0, total: 1, spawnedBy: "d1", steps: [] }],
      asks: [],
      closed: [
        closedAsk("pa18", "d1", "2026-12-18T14:00:00Z"),
        closedAsk("pa19", "d4", "2026-12-18T15:00:00Z", { status: "withdrawn", answer: undefined, edits: [{ kind: "withdrawn", version: 1, by: "agent", at: "2026-12-18T15:00:00Z", reason: "not needed" }] }), // a session d1 spawned
        closedAsk("pa20", "d1.2", "2026-12-18T14:30:00Z"), // its sub-agent's
        closedAsk("pa30", "d9", "2026-12-18T13:00:00Z", { cwd: "/w/homelab", goal: "Relay" }), // a root with nothing open in Your asks
      ],
    });
    act(() => root.render(<PlansWin view={{ yours: "open" }} />));
    const api = host.querySelector('[aria-label="api · Write the parser"]')!;
    const fold = [...api.querySelectorAll<HTMLButtonElement>(".yaFold")];
    expect(fold.map((b) => [b.textContent, b.getAttribute("aria-expanded")])).toEqual([["Answered 3", "false"]]);
    expect(api.querySelector('[aria-label="Answered"]')).toBeNull(); // folded
    act(() => fold[0].click());
    const rows = [...api.querySelectorAll('[aria-label="Answered"] .yaRow')];
    expect(rows.map((r) => r.querySelector(".yaWords")!.textContent)).toEqual(["Q pa19", "Q pa20", "Q pa18"]); // newest first
    expect(rows.map((r) => r.querySelector(".yaRes")!.textContent)).toEqual(["withdrawn", 'you chose "A"', 'you chose "A"']);
    expect(rows[2].querySelector(".yaMeta")!.textContent).toBe("step 18 · Fri 18 Dec, 14:00");
    expect(host.querySelector('[aria-label="homelab · Relay"] .yaFold')!.textContent).toBe("Answered 1");
    act(() => (rows[2] as HTMLButtonElement).click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ host: "hz", ask: "pa18" });
  });
  it("each root session's Decided for you: the calls made for you in its tree, folded, newest first; a row opens to its reasoning, and Reverse sends your words (docs/asks.md \"Decided for you\")", async () => {
    const decision = (id: string, session: string, at: string, more: object = {}) => ({
      id, session, agent: "dun", sessionId: session, cwd: "/w/api", name: "parser", question: "Q " + id, choice: "C " + id, why: "W " + id, at, source: "agent", ...more,
    });
    const listing = {
      plans: [{ session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", goal: "Write the parser", closed: 0, total: 1, spawnedBy: "", steps: [] },
        { session: "d4", agent: "dun", sessionId: "d4", cwd: "/w/api", goal: "lexer", closed: 0, total: 1, spawnedBy: "d1", steps: [] }],
      asks: [],
      closed: [{ id: "pa18", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", step: "18", goal: "Write the parser", kind: "choose", question: "cards or a list?", spawnedBy: "", status: "decided", account: "cards" }],
      decisions: [
        decision("pad3", "d4", "2026-12-18T15:00:00Z", { step: "2", evidence: ["internal/export/csv.go"] }), // a session d1 spawned
        decision("pad2", "d1", "2026-12-18T14:00:00Z", { source: "ask", ask: "pa18", step: "18", question: "cards or a list?", choice: "cards", why: "" }),
        decision("pad1", "d1", "2026-12-18T13:00:00Z", { reversed: { by: "unix:1000", at: "2026-12-18T13:30:00Z", words: "use US dates" } }),
        decision("pad9", "d9", "2026-12-18T12:00:00Z", { cwd: "/w/homelab", name: "Relay" }), // a root with nothing open in Your asks
      ],
    };
    setPlansForTest("hz", listing);
    act(() => root.render(<PlansWin view={{ yours: "open" }} />));
    const api = host.querySelector('[aria-label="api · Write the parser"]')!;
    const fold = [...api.querySelectorAll<HTMLButtonElement>(".yaFold")];
    expect(fold.map((b) => b.textContent)).toEqual(["Decided for you 3"]); // the decided question is not in Answered too
    act(() => fold[0].click());
    const rows = [...api.querySelectorAll<HTMLButtonElement>('[aria-label="Decided for you"] .yaRow')];
    expect(rows.map((r) => [r.querySelector(".yaWords")!.textContent, r.querySelector(".yaRes")!.textContent])).toEqual([["Q pad3", "C pad3"], ["cards or a list?", "cards"], ["Q pad1", "reversed"]]);
    expect(rows[0].querySelector(".yaMeta")!.textContent).toBe("step 2 · Fri 18 Dec, 15:00");
    expect(host.querySelector('[aria-label="homelab · Relay"] .yaFold')!.textContent).toBe("Decided for you 1");
    act(() => rows[2].click());
    expect(api.querySelector('[aria-label="Its reasoning"]')!.textContent).toContain('You reversed it Fri 18 Dec, 13:30: "use US dates"');
    act(() => rows[0].click()); // one open at a time
    const why = api.querySelector('[aria-label="Its reasoning"]')!;
    expect([...why.querySelectorAll("p")].map((p) => p.textContent)).toEqual(["Chose: C pad3", "Why: W pad3", "Went by: internal/export/csv.go", "parser: its own call", "Open the chat"]);
    const reverse = [...why.querySelectorAll("button")].find((b) => b.textContent === "Reverse")!;
    expect(reverse.disabled).toBe(true); // your words first
    let sent: any;
    globalThis.fetch = (async (url: string, init?: RequestInit) => {
      if (String(url).endsWith("/api/graphql")) {
        sent = JSON.parse(String(init!.body));
        return new Response(JSON.stringify({ data: { dun: { v1: { reverseDecision: { sent: "[dun] The person reverses decision pad3 (step 2)." } } } } }), { status: 200 });
      }
      if (String(url).endsWith("/plans")) { // the host's next read: the record, reversed
        const ds = listing.decisions.map((d) => (d.id === "pad3" ? { ...d, reversed: { by: "unix:1000", at: "2026-12-18T16:00:00Z", words: "use US dates" } } : d));
        return new Response(JSON.stringify({ ...listing, decisions: ds }), { status: 200 });
      }
      return new Response("", { status: 404 });
    }) as any;
    resetGql();
    const input = why.querySelector<HTMLInputElement>("input")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "use US dates");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => reverse.click());
    await flush();
    expect(sent.variables).toEqual({ body: { id: "pad3", words: "use US dates" } });
    const now = api.querySelector('[aria-label="Its reasoning"]')!;
    expect(now.textContent).toContain('You reversed it Fri 18 Dec, 16:00: "use US dates"');
    expect(now.querySelector("input")).toBeNull();
    expect(rows[0].querySelector(".yaRes")!.textContent).toBe("reversed");
  });
  it("a decision that was a question opens the question; another opens the chat that decided", () => {
    setPlansForTest("hz", {
      plans: [{ session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", goal: "Write the parser", closed: 0, total: 1, spawnedBy: "", steps: [] }],
      asks: [],
      decisions: [
        { id: "pad2", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", question: "cards or a list?", choice: "cards", at: "2026-12-18T14:00:00Z", source: "ask", ask: "pa18" },
        { id: "pad1", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", question: "Which date format?", choice: "ISO", at: "2026-12-18T13:00:00Z", source: "agent" },
      ],
    });
    act(() => root.render(<PlansWin view={{ yours: "open" }} />));
    const api = host.querySelector('[aria-label="api · Write the parser"]')!;
    act(() => api.querySelector<HTMLButtonElement>(".yaFold")!.click());
    const rows = [...api.querySelectorAll<HTMLButtonElement>('[aria-label="Decided for you"] .yaRow')];
    act(() => rows[0].click());
    act(() => button("Open the question")!.click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ host: "hz", ask: "pa18" });
    act(() => root.render(<PlansWin view={{ yours: "open" }} />));
    const again = host.querySelector('[aria-label="api · Write the parser"]')!;
    if (!again.querySelector('[aria-label="Decided for you"]')) act(() => again.querySelector<HTMLButtonElement>(".yaFold")!.click());
    act(() => again.querySelectorAll<HTMLButtonElement>('[aria-label="Decided for you"] .yaRow')[1].click());
    expect(button("Open the question")).toBeUndefined();
    act(() => button("Open the chat")!.click());
    expect(Object.keys(store.get().sessions)).toContain("hz/dun/d1");
  });
  it("a group's Archive answered names its root session, though its first item was heard in a child", async () => {
    setYoursForTest("hz", [answered("ya5", { session: "d1.2", chain: ["d1"], created: "2026-12-18T15:01:00Z", open: { agent: "dun", sessionId: "d1.2", cwd: "/w/api" } }), answered("ya1")]);
    act(() => root.render(<PlansWin view={{ yours: "open" }} />));
    const group = host.querySelector(".yaSess")!.querySelector("button")!;
    expect(group.textContent).toBe("Archive answered");
    act(() => group.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "archive_answered", of: "d1" }]);
  });
  it("filtered to a chat: its items and its sub-agents', and Show all", () => {
    act(() => root.render(<PlansWin view={{ yours: "open", of: "hz/dun/d1" }} />));
    expect(host.querySelectorAll(".yaRow")).toHaveLength(4);
    expect(host.querySelector(".yaScope")!.textContent).toContain("and its sub-agents");
  });
  it("the journal: a day at a time, the search marks its matches and counts them", () => {
    act(() => root.render(<PlansWin view={{ yours: "archived" }} />));
    expect([...host.querySelectorAll(".yaDayHead")].map((d) => d.textContent!.replace(/^Today · /, ""))).toEqual(["Friday 18 December", "Thursday 17 December"]);
    const dropRow = [...host.querySelectorAll(".yaRow")].find((r) => r.textContent!.includes("VPS"))!;
    expect(dropRow.classList.contains("gone")).toBe(true);
    expect(dropRow.querySelector(".yaRes")!.textContent).toBe("dropped: hz has the capacity");
    const input = host.querySelector<HTMLInputElement>(".yaSearch input")!;
    act(() => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      set.call(input, "VPS");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(host.querySelectorAll(".yaRow")).toHaveLength(1);
    expect(host.querySelector(".yaSearch .yaMeta")!.textContent).toBe("1 of 3 archived match");
    expect(host.querySelector(".yaRow mark")!.textContent).toBe("VPS");
  });
  it("is no section of the side bar (phase h): it opens from the foot's line, a chat's title bar, filtered to the chat, and from the switcher, with its journal", () => {
    act(() => root.render(<SideNav variant="rail" />));
    expect(host.querySelector('[data-sec="yours"]')).toBeNull();
    expect(host.querySelector(".navBottom")!.textContent).not.toContain("Your asks");
    // A chat's title bar: its open items and its sub-agents', to the window filtered to it.
    act(() => root.render(<YourAsksLink skey="hz/dun/d1" />));
    const link = host.querySelector<HTMLButtonElement>(".waitLink")!;
    expect(link.textContent).toBe("Your asks 4");
    act(() => link.click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "open", of: "hz/dun/d1" });
    // The switcher: Your asks, its count of open items, and the journal.
    const rows = askRows({ plans: [], asks: [], askSteps: [] }, inView(items(), "open").length);
    const mine = rows.find((r) => r.label === "Your asks")!;
    expect(mine.detail).toBe("5 open: what you asked, to accept, drop or reopen");
    act(() => mine.run("new"));
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "open" });
    act(() => rows.find((r) => r.label === "Your asks: the journal")!.run("new"));
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "archived" });
  });
});

describe("one item", () => {
  it("shows the words, the done when, the message, the resolution and what it led to; Accept goes to the host and archives it", async () => {
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya1" }} />));
    expect(host.querySelector(".yaBig")!.textContent).toBe('"why is CI red on dev?"');
    expect(host.textContent).toContain("done when: answered");
    expect(host.textContent).toContain('from your message at 15:02: "why is CI red on dev? and fix it"');
    expect(host.textContent).toContain('led to: "and fix it" · request · working · 2 steps, sub-agent 3');
    const acts = [...host.querySelectorAll(".yaActs button")].map((b) => b.textContent);
    expect(acts).toEqual(["Reopen", "Accept"]); // the primary on the right
    act(() => button("Accept")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "accept", item: "ya1" }]);
    expect(yoursNow().find((i) => i.id === "ya1")!.state).toBe("accepted");
  });
  it("a working request: no Accept; Drop with a reason goes to the host", async () => {
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya2" }} />));
    expect(host.textContent).toContain("done when: merged to dev and deployed on prod");
    expect(button("Accept")).toBeUndefined();
    act(() => button("drop")!.click());
    act(() => button("Drop")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "drop", item: "ya2", note: "" }]);
  });
  it("a meeting lists its items; an investigation's report opens (docs/notes/intake.md)", async () => {
    const meeting = row("ya9", { kind: "meeting", words: "Weekly sync with ACME", state: "working", done_when: "each of its items is accepted or dropped", items: ["ask:ya3", "ask:ya10"] });
    const inv = row("ya10", { kind: "investigation", words: "Why refunds doubled in December", state: "done", from: "ya9", done_when: "the report is in front of the person", report: "/w/billing/refunds.md", resolution: "a batch job ran twice", evidence: ["the report: /w/billing/refunds.md"] });
    setYoursForTest("hz", [meeting, inv, desk]);
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya9" }} />));
    expect(host.textContent).toContain('item: "the composer plan button has a bad sheet" · request · working');
    expect(host.textContent).toContain('item: "Why refunds doubled in December" · investigation · done');
    expect(metaOf(toYourAsk("hz", inv)!, NOW, [toYourAsk("hz", meeting)!])).toContain("from the meeting above");
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya10" }} />));
    expect(button("refunds.md")).toBeDefined();
  });
  it("an investigation's findings, each with its fix, its measure and its fix's ask, done or not with the check's result (F20)", () => {
    const inv = row("ya10", {
      kind: "investigation", words: "Why refunds doubled in December", state: "done", report: "/w/billing/refunds.md",
      findings: [
        { id: "f1", claim: "the refund job runs twice a night", evidence: ["crontab.txt"], fix: "drop the second cron line", measure: "grep -c refund crontab.txt" },
        { id: "f2", claim: "no test runs the job twice", evidence: ["refund/"], fix: "a test", measure: "test -f twice_test.go", lesson: "untested-job", seen: { item: "ask:ya4", finding: "f3", claim: "the export job has no test" } },
      ],
      lessons: [{ key: "untested-job", finding: "f2", state: "started", file: "/w/billing/AGENTS.md", line: "- untested-job: a test", item: "ask:ya13" }],
    });
    const fix = row("ya11", { kind: "request", words: "f1 of Why refunds doubled in December: drop the second cron line", state: "done", from: "ya10", fixes: "f1", evidence: ["`grep -c refund crontab.txt` passed"] });
    const fix2 = row("ya12", { kind: "request", words: "f2 of Why refunds doubled in December: a test", state: "working", from: "ya10", fixes: "f2", progress: "the test is written, not yet green" });
    setYoursForTest("hz", [inv, fix, fix2]);
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya10" }} />));
    const fs = [...host.querySelectorAll(".yaFinding")].map((f) => [...f.querySelectorAll("p")].map((p) => p.textContent));
    expect(fs).toEqual([
      ["f1: the refund job runs twice a night", "fix: drop the second cron line · measure: grep -c refund crontab.txt", "the fix: done · `grep -c refund crontab.txt` passed"],
      ["f2: no test runs the job twice", "fix: a test · measure: test -f twice_test.go", "the fix: not done · the test is written, not yet green", "lesson untested-job, found before: the export job has no test (ask:ya4 f3); its rule's fix: ask:ya13"],
    ]);
    expect(host.textContent).toContain('led to: "f1 of Why refunds doubled in December: drop the second cron line" · request · done');
    act(() => button("the fix: done")!.click());
    expect((store.get().wins[store.PLANS_WIN] as any).view.yourAsk).toBe("ya11");
  });
  it("dund's acts: a fix's ask by its act, an act not started says so, a lesson's rule refused (F20)", () => {
    const inv = row("ya10", {
      kind: "investigation", words: "Why refunds doubled", state: "done", report: "/w/billing/refunds.md",
      findings: [
        { id: "f1", claim: "the job runs twice", evidence: ["crontab.txt"], fix: "drop a line", measure: "grep -c refund crontab.txt" },
        { id: "f2", claim: "no test", evidence: ["refund/"], fix: "a test", measure: "test -f t_test.go" },
      ],
      acts: [
        { approval: "pa3", line: "f1", kind: "fix", ask: "ya11", state: "started" },
        { approval: "pa3", line: "f2", kind: "fix", state: "unknown", why: "its spawner is gone: see whether it started" },
        { approval: "pa4", line: "dup-cron", kind: "rule", state: "refused", why: "the rule line has a backtick" },
      ],
    });
    const fix = row("ya11", { kind: "request", words: "f1: drop a line", state: "working", from: "ya10", progress: "half" });
    setYoursForTest("hz", [inv, fix]);
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya10" }} />));
    const fs = [...host.querySelectorAll(".yaFinding")].map((f) => [...f.querySelectorAll("p")].map((p) => p.textContent));
    expect(fs).toEqual([
      ["f1: the job runs twice", "fix: drop a line · measure: grep -c refund crontab.txt", "the fix: not done · half"],
      ["f2: no test", "fix: a test · measure: test -f t_test.go", "the fix: unknown: its spawner is gone: see whether it started"],
    ]);
    expect(host.textContent).toContain("rule dup-cron: refused: the rule line has a backtick");
  });
  it("a refused start says why, on the investigation and on the meeting (F19, F20)", () => {
    const inv = row("ya10", { kind: "investigation", words: "Why refunds doubled", state: "done", report: "/w/billing/refunds.md", refused: "nothing started: dund's ask:ya10 has no step 4" });
    const meeting = row("ya9", { kind: "meeting", words: "Weekly sync", state: "heard", refused: "nothing started: dund has no approval of ask pa1 on step 2" });
    setYoursForTest("hz", [inv, meeting]);
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya10" }} />));
    expect(host.textContent).toContain("refused: nothing started: dund's ask:ya10 has no step 4");
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya9" }} />));
    expect(host.textContent).toContain("refused: nothing started: dund has no approval of ask pa1 on step 2");
  });
  it("an intake list's ask, closed: the meeting's items with their states, an investigation's report (F19)", () => {
    const meeting = row("ya9", { kind: "meeting", words: "Weekly sync with ACME", state: "working", steps: ["2"], items: ["ask:ya3", "ask:ya10"] });
    const inv = row("ya10", { kind: "investigation", words: "Why refunds doubled in December", state: "done", from: "ya9", report: "/w/billing/refunds.md" });
    setYoursForTest("hz", [meeting, inv, desk]);
    const list = { id: "pa5", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/api", step: "2", goal: "intake", kind: "approve", question: "Approve the list?", doc: "/w/api/intake-1.md", docText: "- new: refunds", docFormat: "text", spawnedBy: "",
      status: "answered", answer: { by: "", at: "2026-12-18T15:00:00Z", words: "step 2: you approved intake-1.md" }, outcome: { status: "done", account: "2 started" } };
    setPlansForTest("hz", { plans: [], asks: [], closed: [list] });
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa5" }} />));
    const m = host.querySelector('[aria-label="The meeting\'s items"]')!;
    expect(m.querySelector(".plCtxLabel")!.textContent).toBe('From the meeting "Weekly sync with ACME": 2 items');
    expect([...m.querySelectorAll(".plRecLine")].map((p) => p.textContent)).toEqual(['"the composer plan button has a bad sheet" · request · working', '"Why refunds doubled in December" · investigation · done · report (refunds.md)']);
    expect(host.querySelector(".plRecord")!.textContent).toContain("Then: the step is done: 2 started");
  });
  it("an archived item reopens", async () => {
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya6" }} />));
    expect(button("Accept")).toBeUndefined();
    act(() => button("Reopen")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "reopen", item: "ya6" }]);
  });
});

// Carl 2026-12-28: "I constantly go through my asks, they disappear, and
// I can't get back to the list again"; "it's not clear that I don't have
// any open asks". The window as the store turns it: list, item, act, list.
function Win() {
  const w = store.useStore((s) => s.wins[store.PLANS_WIN]) as any;
  return w ? <PlansWin view={w.view} /> : null;
}
const rowWords = () => [...host.querySelectorAll(".yaRow .yaWords")].map((w) => w.textContent);
const rowOf = (words: string) => [...host.querySelectorAll<HTMLButtonElement>(".yaRow")].find((r) => r.querySelector(".yaWords")!.textContent === `"${words}"`)!;
describe("going through your asks", () => {
  it("an item opened from the list has Back to it, its chat's filter kept", () => {
    store.openYourAsks("open", "new", "hz/dun/d1");
    act(() => root.render(<Win />));
    act(() => rowOf("and fix it").click());
    expect(host.querySelector(".yaBig")!.textContent).toBe('"and fix it"');
    act(() => button("‹ Your asks")!.click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "open", of: "hz/dun/d1" });
    expect(host.querySelectorAll(".yaRow")).toHaveLength(4);
  });
  it("Accept returns to the list; the row stays in its place, accepted, until the person leaves the list", async () => {
    store.openYourAsks("open");
    act(() => root.render(<Win />));
    const before = rowWords();
    act(() => rowOf("why is CI red on dev?").click());
    act(() => button("Accept")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "accept", item: "ya1" }]);
    expect(host.querySelector(".yaBig")).toBeNull(); // back on the list
    expect(rowWords()).toEqual(before); // nothing moved, nothing went
    const r = rowOf("why is CI red on dev?");
    expect(r.classList.contains("was")).toBe(true);
    expect(r.querySelector(".yaMeta")!.textContent).toMatch(/^question · accepted /);
    expect(host.querySelector(".yaBar")!.textContent).toContain("4 open");
    // Another item, and back: the accepted row is still in its place.
    act(() => rowOf("and fix it").click());
    act(() => button("‹ Your asks")!.click());
    expect(rowWords()).toEqual(before);
    // Leaving the list (another view): it goes.
    act(() => button("All")!.click());
    act(() => button("Open")!.click());
    expect(rowWords()).not.toContain('"why is CI red on dev?"');
  });
  it("Drop returns to the list, the row in its place, dropped", async () => {
    store.openYourAsks("open");
    act(() => root.render(<Win />));
    const before = rowWords();
    act(() => rowOf("and fix it").click());
    act(() => button("drop")!.click());
    act(() => button("Drop")!.click());
    await flush();
    expect(rowWords()).toEqual(before);
    expect(rowOf("and fix it").querySelector(".yaMeta")!.textContent).toMatch(/^request · dropped /);
  });
  it("Reopen from the journal returns to it, the row in its day, reopened", async () => {
    store.openYourAsks("archived");
    act(() => root.render(<Win />));
    const before = rowWords();
    act(() => rowOf("how is the relay holding up on hz?").click());
    act(() => button("Reopen")!.click());
    await flush();
    expect((store.get().wins[store.PLANS_WIN] as any).view.yours).toBe("archived");
    expect(rowWords()).toEqual(before);
    expect(rowOf("how is the relay holding up on hz?").textContent).toContain("reopened");
  });
  it("on the phone, Back after an act goes where the list came from, not to the item", async () => {
    store.set({ phone: true });
    store.openQueue("", "tab");
    store.openYourAsks("open", "tab");
    act(() => root.render(<Win />));
    act(() => rowOf("why is CI red on dev?").click());
    act(() => button("Accept")!.click());
    await flush();
    expect((store.get().wins[store.PLANS_WIN] as any).view.yours).toBe("open");
    expect(store.plansBack()).toBe(true);
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ queue: "" });
  });
  it("with nothing open, says so and offers the journal; acting on the last open item leaves that, not a blank", async () => {
    setYoursForTest("hz", [answered("ya1"), accepted, dropped, deployed]);
    store.openYourAsks("open");
    act(() => root.render(<Win />));
    act(() => rowOf("why is CI red on dev?").click());
    act(() => button("Accept")!.click());
    await flush();
    expect(store.get().wins[store.PLANS_WIN]).toBeDefined();
    expect(rowWords()).toEqual(['"why is CI red on dev?"']); // kept, accepted
    const none = host.querySelector(".yaNone")!;
    expect(none.querySelector("p")!.textContent).toBe("Nothing you asked is open.");
    act(() => button("Done: 4")!.click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "archived" });
    // Opened afresh: the line, no rows.
    store.openYourAsks("open");
    await flush();
    expect(host.querySelectorAll(".yaRow")).toHaveLength(0);
    expect(host.querySelector(".yaNone p")!.textContent).toBe("Nothing you asked is open.");
  });
  it("the side bar's foot line: always there, the open count, 'none open' at 0; it opens the window, and keeps the person's place", () => {
    act(() => root.render(<SideNav variant="rail" />));
    const line = () => host.querySelector<HTMLButtonElement>(".navFoot .navYours")!;
    expect(line().textContent).toBe("Your asks 5");
    act(() => line().click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "open" });
    store.openYourAsk("hz", "ya2", "new", { yours: "open" });
    act(() => line().click());
    expect((store.get().wins[store.PLANS_WIN] as any).view.yourAsk).toBe("ya2"); // focused, not turned
    store.openQueue("");
    act(() => line().click());
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ yours: "open" });
    act(() => setYoursForTest("hz", [accepted]));
    expect(line().textContent).toBe("Your asks: none open");
  });
});

// Carl 2026-12-19: "Your asks UI on mobile is very bad." On the phone the
// list, the item and the journal are one column: no fixed width wider than
// the screen, the controls kept and 44px to tap.
describe("on the phone", () => {
  const at = ["src/yourasks/yourasks.css", "desk/src/yourasks/yourasks.css"].find((p) => existsSync(p))!; // run from desk/ or the repo
  const css = readFileSync(at, "utf8");
  const phoneRules = [...css.matchAll(/^\.phone [^{]+\{[^}]*\}/gm)].map((m) => m[0]);
  const rule = (sel: string) => phoneRules.find((r) => r.startsWith(sel + " {")) ?? "";
  it("overrides every fixed width: nothing wider than a 360px screen", () => {
    for (const r of phoneRules) for (const px of r.matchAll(/(\d+)px/g)) expect(Number(px[1]), r).toBeLessThanOrEqual(60);
    // The desktop's fixed columns and widths are each replaced.
    expect(css).toMatch(/\.yaRow \{[^}]*260px/);
    expect(rule(".phone .yaRow")).toMatch(/grid-template-columns: 12px minmax\(0, 1fr\)/);
    expect(rule(".phone .yaRow.yaJ")).toMatch(/grid-template-columns: minmax\(0, 1fr\)/);
    expect(rule(".phone .yaSearch input")).toMatch(/width: 100%.*max-width: none/);
    expect(rule(".phone .yaBody")).toMatch(/padding: var\(--sp-4\) var\(--sp-3\)/);
    expect(rule(".phone .yaWin")).toMatch(/overflow-x: hidden/);
    expect(rule(".phone .yaBar")).toMatch(/flex-wrap: wrap/);
    for (const sel of [".phone .yaBar > button", ".phone .yaViews > button", ".phone .yaActs button", ".phone .yaSearch input"]) expect(rule(sel)).toMatch(/min-height: 44px/);
  });
  it("keeps the controls: the views, the search, the kind in the journal's line, Accept on the right", () => {
    store.set({ phone: true });
    act(() => root.render(<PlansWin view={{ yours: "archived" }} />));
    expect(["Open", "Archived", "All"].every((v) => button(v))).toBe(true);
    expect(host.querySelector(".yaSearch input")).not.toBeNull();
    expect([...host.querySelectorAll(".yaRow.yaJ .yaKindIn")].map((k) => k.textContent)).toEqual(["question · ", "request · ", "request · "]);
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya1" }} />));
    expect([...host.querySelectorAll(".yaBody > .yaActs button")].map((b) => b.textContent)).toEqual(["Reopen", "Accept"]);
    expect(host.querySelector(".yaBar .yaClip")!.textContent).toBe("api · Write the parser");
  });
});

// Carl 2026-12-19: "when reviewing an ask, it should also have the chat
// interface (lazy subagent off of the parent session again) - to allow
// the user to discuss, refine, or correct it. Owner convo gets notified of
// the correction or confirmation (if any)".
describe("an ask's discussion", () => {
  let reqs: [string, any][];
  let has: Record<string, number>;
  beforeEach(() => {
    reqs = [];
    has = {};
    const main = applyNotes(newSession("d1", "dun", "/w/api", "hz"), [], 0);
    store.set({ sessions: { [main.key]: main } });
    store.setConnForTest("hz", "dun", {
      state: "open",
      init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
      request: async (m: string, p: any) => {
        reqs.push([m, p]);
        if (m !== "_dun/discuss") return {};
        if (!has[p.yours] && p.start) has[p.yours] = 2 + Object.keys(has).length;
        return { agent: has[p.yours] ?? 0, started: false };
      },
      notify: () => {},
    } as any);
  });
  afterEach(() => store.setConnForTest("hz", "dun", null));
  const discusses = () => reqs.filter(([m]) => m === "_dun/discuss").map(([, p]) => p);
  const say = async (text: string) => {
    const box = host.querySelector<HTMLTextAreaElement>(".yaDisc .composer textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, text);
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  };
  const item = async (id: string) => {
    await act(async () => root.render(<PlansWin view={{ host: "hz", yourAsk: id }} />));
    await flush();
    // Its lookup answered (an archived ask has none to look up).
    await vi.waitFor(async () => {
      await act(async () => await Promise.resolve()); // its answer lands outside act: flush it
      expect(!host.querySelector(".yaDisc") || !!host.querySelector(".yaDisc .composer textarea")).toBe(true);
    });
  };

  it("is lazy: opening the ask looks it up and starts nothing; the first message starts it, off the session it was heard in", async () => {
    await item("ya1");
    expect(discusses()).toEqual([{ sessionId: "d1", yours: "ya1", start: false }]);
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toBeNull(); // the heading, no discussion yet
    expect(host.querySelector(".plQAsk")).toBeNull(); // the chat's own composer, no box of its own
    expect(host.querySelector<HTMLTextAreaElement>(".yaDisc .composer textarea")!.placeholder).toBe("Ask about your ask…");
    expect(posts).toEqual([]);
    await say("it was the watcher, not the restart");
    await flush();
    expect(discusses().at(-1)).toEqual({ sessionId: "d1", yours: "ya1", start: true, say: "it was the watcher, not the restart" });
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
    const sub = store.get().sessions["hz/dun/d1.2"];
    expect([...sub.queued.map((q: any) => q.text), ...sub.items.filter((i: any) => i.kind === "user").map((i: any) => i.text)]).toContain("it was the watcher, not the restart");
    expect(store.get().sessions["hz/dun/d1"].queued).toEqual([]); // nothing to the owner's chat
    expect(posts).toEqual([]); // talking accepts, drops or tells nothing
  });

  it("is one per ask, found again when the ask is opened again; another ask has its own", async () => {
    has = { ya1: 2 };
    await item("ya1");
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
    act(() => root.unmount());
    root = createRoot(host);
    reqs = [];
    await item("ya1");
    expect(discusses()).toEqual([{ sessionId: "d1", yours: "ya1", start: false }]);
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toContain("a chat of the session that asked");
    await item("ya2");
    expect(discusses().at(-1)).toEqual({ sessionId: "d1", yours: "ya2", start: false });
    expect(host.querySelector(".yaDisc .composer textarea")).not.toBeNull(); // looked up: none for this ask
    expect(host.querySelector(".plQDisc")!.getAttribute("title")).toBeNull();
  });

  it("an archived ask has none: it is reopened first", async () => {
    await item("ya6");
    expect(discusses()).toEqual([]);
    expect(host.querySelector(".yaDisc")).toBeNull();
  });

  it("a suggestion is the discussion's; applying it is the person's click, Dismiss on the left; their words go with it", async () => {
    setYoursForTest("hz", [answered("ya1", { suggestion: { resolution: "the config watcher fired twice", why: "they said so", agent: "2" } }), ...rows.slice(1)]);
    has = { ya1: 2 };
    const disc = applyNotes(newSession("d1.2", "dun", "/w/api", "hz"), [], 0);
    store.set({ sessions: { ...store.get().sessions, [disc.key]: { ...disc, items: [{ kind: "user", text: "it was the watcher" }, { kind: "agent", text: "I suggested it." }, { kind: "user", text: "[dun] restarted", auto: true }] } } });
    await item("ya1");
    const sugg = host.querySelector(".yaSugg")!;
    expect(sugg.textContent).toContain("answer: the config watcher fired twice");
    expect([...sugg.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Dismiss", "Apply"]);
    expect(posts).toEqual([]); // nothing applied by itself
    act(() => button("Apply")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "apply", item: "ya1", said: ["it was the watcher"] }]);
  });

  it("the confirmation carries the person's words; with no discussion, none", async () => {
    has = { ya1: 2 };
    const disc = applyNotes(newSession("d1.2", "dun", "/w/api", "hz"), [], 0);
    store.set({ sessions: { ...store.get().sessions, [disc.key]: { ...disc, items: [{ kind: "user", text: "yes, that's it" }] } } });
    await item("ya1");
    act(() => button("Accept")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "accept", item: "ya1", said: ["yes, that's it"] }]);
    has = {};
    posts = [];
    setYoursForTest("hz", rows);
    act(() => root.unmount());
    root = createRoot(host);
    const main = applyNotes(newSession("d1", "dun", "/w/api", "hz"), [], 0);
    store.set({ sessions: { [main.key]: main } }); // the page's held sessions after the unmount: the owner's again, connected (no discussion)
    await item("ya1");
    act(() => button("Accept")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "accept", item: "ya1" }]);
  });

  // Carl 2026-12-26: "It should be a chat layout, with a scroll collapsible
  // header"; "The ask itself should be an item in the chat history"; "It
  // should have a good scroll experience (not a UI that is split and
  // various dead scroll areas)".
  it("is a chat: the ask is the first item of the discussion's log, its actions on it, the composer under the log", async () => {
    await item("ya2");
    const log = host.querySelector(".yaDisc .log")!;
    const ask = host.querySelector(".yaBody")!;
    expect(ask.closest(".log")).toBe(log);
    expect(log.lastElementChild!.contains(ask)).toBe(true); // column-reverse: the last is the top
    expect(log.lastElementChild!.querySelector(".plQDisc")!.textContent).toBe("Discuss, refine or correct this ask");
    for (const b of ["re-word", "split", "merge", "drop"]) expect([...ask.querySelectorAll("button")].map((x) => x.textContent)).toContain(b);
    expect(log.contains(host.querySelector(".composer"))).toBe(false);
    act(() => button("re-word")!.click());
    expect(ask.querySelector<HTMLInputElement>('input[aria-label="Your words"]')!.value).toBe("and fix it");
  });

  it("scrolls in one place: the log; nothing else on the page scrolls or holds a fixed height", async () => {
    // The desk's own rules, cascaded by the page (the phone's too).
    const sheets = ["styles.css", "phone/phone.css", "plans/plans.css", "artifact/artifact.css", "yourasks/yourasks.css"].map((f) => readFileSync(["src/", "desk/src/"].map((d) => d + f).find((p) => existsSync(p))!, "utf8"));
    expect(sheets[4]).not.toMatch(/min-height: \d+(em|vh)|flex-basis: \d+vh|flex: 1 0 \d/); // no band held open
    const style = document.createElement("style");
    style.textContent = sheets.join("\n");
    document.head.appendChild(style);
    try {
      for (const phone of [false, true]) {
        store.set({ phone });
        host.className = phone ? "phone" : "";
        has = { ya1: 2 };
        const disc = applyNotes(newSession("d1.2", "dun", "/w/api", "hz"), [], 0);
        store.set({ sessions: { ...store.get().sessions, [disc.key]: { ...disc, items: [{ kind: "user", text: "it was the watcher" }, { kind: "agent", text: "Then it is the config watcher." }] } } });
        await item("ya1");
        const scrolls = [...host.querySelectorAll<HTMLElement>("*")].filter((el) => {
          const cs = getComputedStyle(el);
          return /auto|scroll/.test(cs.overflowY || cs.overflow.split(" ").at(-1) || "") && !el.matches("textarea");
        });
        expect(scrolls.map((el) => el.className), phone ? "phone" : "desk").toEqual(["log"]);
        act(() => root.unmount());
        root = createRoot(host);
      }
    } finally {
      style.remove();
      host.className = "";
    }
  });

  it("read up past the ask, the bar names it in one line; a tap scrolls the log back to it", async () => {
    const ios: { el?: Element; cb: IntersectionObserverCallback; root?: Element | null }[] = [];
    const was = (globalThis as any).IntersectionObserver;
    (globalThis as any).IntersectionObserver = class {
      r: (typeof ios)[number];
      constructor(cb: IntersectionObserverCallback, o?: IntersectionObserverInit) {
        this.r = { cb, root: o?.root as Element | null };
        ios.push(this.r);
      }
      observe(el: Element) {
        this.r.el = el;
      }
      disconnect() {}
      unobserve() {}
    };
    const by: number[] = [];
    const sb = vi.spyOn(HTMLElement.prototype, "scrollBy").mockImplementation(function (this: HTMLElement, o: any) {
      if (this.classList.contains("log")) by.push(o.top);
    } as any);
    try {
      has = { ya1: 2 };
      const disc = applyNotes(newSession("d1.2", "dun", "/w/api", "hz"), [], 0);
      store.set({ sessions: { ...store.get().sessions, [disc.key]: { ...disc, items: [{ kind: "user", text: "it was the watcher" }] } } });
      await item("ya1");
      const ask = host.querySelector(".yaBody")!;
      const io = ios.filter((o) => o.el === ask).at(-1)!;
      expect(io.root).toBe(host.querySelector(".yaDisc .log"));
      expect(host.querySelector(".yaNow")).toBeNull(); // in view: the bar names the session
      expect(host.querySelector(".yaBar .yaClip")!.textContent).toBe("api · Write the parser");
      act(() => io.cb([{ isIntersecting: false } as any], io as any));
      const line = host.querySelector<HTMLButtonElement>(".yaBar .yaNow")!;
      expect(line.textContent).toBe('"why is CI red on dev?"');
      expect(line.classList.contains("yaClip")).toBe(true); // one line, ellipsized
      by.length = 0;
      act(() => line.click());
      expect(by).toHaveLength(1);
      act(() => io.cb([{ isIntersecting: true } as any], io as any));
      expect(host.querySelector(".yaNow")).toBeNull();
    } finally {
      sb.mockRestore();
      (globalThis as any).IntersectionObserver = was;
    }
  });

  it("with nothing said yet, its chat opens at the ask's top; with a discussion, at the latest", async () => {
    const tops: string[] = [];
    const sb = vi.spyOn(HTMLElement.prototype, "scrollBy").mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains("log")) tops.push("ask");
    } as any);
    try {
      await item("ya2");
      expect(tops).toEqual(["ask"]);
      act(() => root.unmount());
      root = createRoot(host);
      tops.length = 0;
      has = { ya1: 2 };
      const disc = applyNotes(newSession("d1.2", "dun", "/w/api", "hz"), [], 0);
      store.set({ sessions: { ...store.get().sessions, [disc.key]: { ...disc, items: [{ kind: "user", text: "it was the watcher" }, { kind: "agent", text: "I see." }] } } });
      await item("ya1");
      expect(tops).toEqual(["ask"]); // the pending chat's, before its lookup answered; then none
    } finally {
      sb.mockRestore();
    }
  });

  it("says when the session it was heard in was not told", async () => {
    setYoursForTest("hz", [answered("ya1", { untold: "not told: the session to tell (d1) is gone" }), ...rows.slice(1)]);
    await item("ya1");
    expect(host.textContent).toContain("not told: the session to tell (d1) is gone");
  });
});
