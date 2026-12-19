// @vitest-environment happy-dom
// Your asks (yourasks.ts, YourAsksView.tsx, AskItemView.tsx; docs/asks.md
// "Your questions and requests: the other direction"): the list grouped by
// session, its dots, meta lines, filters and counts; one item's window,
// with the person's Accept, Drop and Reopen sent to the host; Archive
// answered; the journal a day at a time, newest first; the search over
// words, resolutions and session names, open and archived.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import * as store from "../store";
import * as wm from "../wm";
import { PlansWin } from "../plans/PlansWin";
import { SideNav } from "../nav/SideNav";
import { resetFolds } from "../nav/fold";
import { resetPlansForTest } from "../plans/plans";
import { bySession, dotOf, inChat, inView, journalDays, marks, matches, metaOf, openCount, resetYoursForTest, setYoursForTest, toYourAsk, yoursNow } from "./yourasks";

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
const sub = row("ya5", { session: "d1.2", words: "is it red on the rc too?", created: "2026-12-18T15:04:00Z", open: { agent: "dun", sessionId: "d1.2", cwd: "/w/api" } });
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
  it("groups by session, the latest session first, each session's items in the order asked", () => {
    const g = bySession(inView(items(), "open"));
    expect(g.map((x) => x.label)).toEqual(["api · Write the parser", "desk · Plan sheet"]); // a sub-agent's under its parent's
    expect(g[0].items.map((i) => i.id)).toEqual(["ya1", "ya2", "ya4", "ya5"]);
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
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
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
  it("the side bar: Your asks beside Waiting on you, a row and a count per session", () => {
    act(() => root.render(<SideNav variant="rail" />));
    const sec = host.querySelector('[data-sec="yours"]')!;
    expect(sec.textContent).toContain("Your asks");
    expect([...sec.querySelectorAll(".navB")].map((b) => b.textContent)).toEqual(["api · Write the parser4", "desk · Plan sheet1", "All your asks"]);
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
  it("an archived item reopens", async () => {
    act(() => root.render(<PlansWin view={{ host: "hz", yourAsk: "ya6" }} />));
    expect(button("Accept")).toBeUndefined();
    act(() => button("Reopen")!.click());
    await flush();
    expect(posts.map((p) => p.body)).toEqual([{ op: "reopen", item: "ya6" }]);
  });
});
