// @vitest-environment happy-dom
// The side bar grouped by what was asked (grouping.ts, grouped.ts,
// askrows.ts, SideNav.tsx; docs/product.md principle 12, "Grouping labels,
// it does not move"; docs/notes/desk-asks.md phase b): off, today's
// sections; on, Needs you, Pinned, a group per folder (pinned folders
// first, then by name) with its active rows (Active's count across the
// whole folder set), then Recent's one pane, each folder's recent rows
// under its name, one search over all. A row's mark, line and act are the host's
// AskView's; a state change changes the mark, never the row's place; an
// ask that needs the person is in Needs you with its act and in its folder
// as its name alone. Folder headers fold at a click, and are remembered.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec, questionRec } from "../model/testrecs";
import { setPinnedForTest } from "../pinned";
import { FOLD_KEY, resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { GROUPING_KEY, setGrouping } from "./grouping";
import { FOLDER_PINS, groupedNav, HeldOrder } from "./grouped";
import { setActiveCount, Tiers } from "./tiers";
import { navModel } from "./model";
import { SideNav } from "./SideNav";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-21T12:00:00Z"));

const H = "hz";
const sess = (id: string, cwd: string, title: string, more: Partial<Session> = {}): Session => ({ ...newSession(id, "dun", cwd, H), title, ...more });

/** The desk: three asks in two folders (one needs the person, one works), a plain session, and one pinned folder with no session today. */
function desk() {
  const ss = [sess("s-web", "/w/web", "Summarize the work"), sess("s-rate", "/w/api", "Add rate limits"), sess("s-login", "/w/api", "Fix the login"), sess("s-log", "/w/build", "build log")];
  store.set({
    host: H,
    hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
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

/** The host's records: s-web needs the person (a proposal), s-rate too (a question), s-login works. */
function records(loginState = "working", seq = 1) {
  applyTo(H, {
    epoch: "e1",
    seq,
    snapshot: true,
    records: [
      chatRec("s-web", "/w/web", { title: "Summarize the work", ask: { state: "needs", signal: "Proposal: the post for #team", need: "review", needs: ["q:p1"], tree: ["s-web"] } }),
      questionRec({ id: "p1", session: "s-web", step: "1", kind: "approve", question: "the post for #team" }),
      chatRec("s-rate", "/w/api", { title: "Add rate limits", ask: { state: "needs", signal: "Which limit?", need: "answer", needs: ["q:q2"], tree: ["s-rate"] } }),
      questionRec({ id: "q2", session: "s-rate", step: "1", kind: "choose", question: "Which limit?" }),
      chatRec("s-login", "/w/api", { title: "Fix the login", updated: "2026-12-21T11:48:00Z", ask: { state: loginState, signal: loginState === "done" ? "Done: the form posts" : "Step 2 of 3 · the form", tree: ["s-login"] } }),
    ],
  });
}

let el: HTMLDivElement;
let root: Root;
const flush = () => act(async () => {});
beforeEach(() => {
  resetFolds();
  resetModels();
  setFavoritesForTest([]);
  setPinnedForTest([]);
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  setGrouping(false);
  setActiveCount(10);
});

const headings = () => [...el.querySelectorAll(".navSecBtn > span[id], .navGroupBtn")].map((e) => e.textContent);
const group = (name: string) => [...el.querySelectorAll<HTMLElement>(".navGroup")].find((g) => g.querySelector(".navGroupBtn")?.textContent === name);
const rowsOf = (box: Element | null | undefined) =>
  [...(box?.querySelectorAll<HTMLElement>(".navSessItem") ?? [])].map((li) => ({
    name: li.querySelector(".navLabel")?.textContent,
    mark: li.querySelector(".navSt")?.getAttribute("class")?.replace("navSt ", ""),
    line: li.querySelector(".navSnip")?.textContent ?? "",
    meta: li.querySelector(".navCost")?.textContent ?? "",
    act: li.querySelector(".navRowAct")?.textContent ?? "",
  }));

describe("the side bar grouped by what was asked", () => {
  it("off (the default): today's sections, nothing grouped", async () => {
    desk();
    records();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(localStorage.getItem(GROUPING_KEY)).toBeNull();
    expect(headings()).toEqual(["Waiting on you", "Active", "Your asks", "Tasks", "Hosts"]); // Recent: a pane, below; Your asks and Tasks docked, first under the line
    expect(el.querySelector(".navGroup")).toBeNull();
  });

  it("on: Needs you, then a group per folder by name, a pinned folder first; each row's mark, line and act", async () => {
    desk();
    records();
    setPinnedForTest([{ section: FOLDER_PINS, key: H + "\n/w/docs", host: H, title: "docs" }]);
    setGrouping(true);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(headings()).toEqual(["Needs you", "Active", "docs", "api", "build", "web", "Your asks", "Tasks", "Hosts"]); // the folders under Active, Your asks and Tasks docked, first under the line; no Earlier: each folder's recent rows are in Recent's pane
    expect([...el.querySelectorAll('.navBottom > [data-sec]')].slice(0, 2).map((e) => e.getAttribute("data-sec"))).toEqual(["yours", "plans"]); // docked, first under the line
    expect(el.querySelector('[data-sec="needs"] .navSecCount')?.textContent).toBe("2");
    // Needs you: each with its folder, the host's signal, and its act on the right; in the order first seen.
    expect(rowsOf(el.querySelector('[data-sec="needs"]'))).toEqual([
      { name: "web · Summarize the work", mark: "waiting", line: "Proposal: the post for #team", meta: "", act: "Review" },
      { name: "api · Add rate limits", mark: "waiting", line: "Which limit?", meta: "", act: "Answer" },
    ]);
    // In its folder: its name alone, its mark, a word on the right; one that needs the person has no line (it is in Needs you).
    expect(rowsOf(group("api"))).toEqual([
      { name: "Add rate limits", mark: "waiting", line: "", meta: "needs you", act: "" },
      { name: "Fix the login", mark: "working", line: "Step 2 of 3 · the form", meta: "12m", act: "" },
    ]);
    expect(rowsOf(group("build"))).toEqual([{ name: "build log", mark: "your-turn", line: "", meta: "", act: "" }]);
    expect(rowsOf(group("docs"))).toEqual([]); // pinned, nothing today: its header and its +
    // A context header: no chevron, its rows at its edge.
    expect(group("api")!.querySelector(".navChev")).toBeNull();
    // Review opens the proposal's tab beside its chat.
    await act(async () => [...el.querySelectorAll<HTMLButtonElement>(".navRowAct button")].find((b) => b.textContent === "Review")!.click());
    expect(Object.values(store.get().wins).some((w) => w.kind === "artifact" && w.ask === "p1")).toBe(true);
  });

  it("a state change changes the row's mark, never its place", async () => {
    desk();
    records("working");
    setGrouping(true);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    const before = rowsOf(group("api")).map((r) => r.name);
    act(() => records("needs", 2));
    expect(rowsOf(group("api")).map((r) => r.name)).toEqual(before);
    expect(rowsOf(group("api"))[1]).toMatchObject({ name: "Fix the login", mark: "waiting", meta: "needs you" });
    expect(rowsOf(el.querySelector('[data-sec="needs"]')).map((r) => r.name)).toContain("api · Fix the login");
    // A turn's activity on the base side (the session working) does not move it either.
    act(() => store.set({ sessions: { ...store.get().sessions, [sess("s-rate", "/w/api", "").key]: { ...store.get().sessions[sess("s-rate", "/w/api", "").key], working: true } } }));
    expect(rowsOf(group("api")).map((r) => r.name)).toEqual(before);
    // Done is cleared: at rest it goes to Recent's pane, under its folder's name (held while in use: tiers.test.tsx).
    act(() => records("done", 3));
    expect(rowsOf(group("api")).map((r) => r.name)).toEqual(["Add rate limits"]);
    expect(rowsOf(el.querySelector('[data-sec="recent"]'))).toEqual([{ name: "Fix the login", mark: "done", line: "Done: the form posts", meta: "", act: "" }]);
  });

  it("a folder's header folds at a click, remembered; nothing folds it by itself", async () => {
    desk();
    records();
    setGrouping(true);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    const btn = group("api")!.querySelector<HTMLButtonElement>(".navGroupBtn")!;
    expect(btn.getAttribute("aria-expanded")).toBe("true");
    act(() => btn.click());
    expect(rowsOf(group("api"))).toEqual([]);
    expect(JSON.parse(localStorage.getItem(FOLD_KEY)!)).toEqual({ ["folder:" + H + "\n/w/api"]: false });
    act(() => records("needs", 2)); // a state change: still folded
    expect(rowsOf(group("api"))).toEqual([]);
    act(() => group("api")!.querySelector<HTMLButtonElement>(".navGroupBtn")!.click());
    expect(rowsOf(group("api")).length).toBe(2);
  });
});

describe("groupedNav", () => {
  const st = () => store.get();
  it("holds each row's place: a row seen first takes the top, then keeps its rank", () => {
    desk();
    const held = new HeldOrder();
    const tiers = new Tiers();
    const m = navModel(st(), {}, [], {}, Date.now());
    const first = groupedNav(m, new Set(), [], held, { tiers }).folders.find((f) => f.cwd === "/w/api")!.rows.map((n) => n.s.id);
    // The other session works now (its log says so, newer): its place holds.
    const logged = { [H]: [{ host: H, agent: "dun", sessionId: first[1], cwd: "/w/api", updated: new Date().toISOString(), size: 1, live: true, state: "busy" as const }] };
    const again = groupedNav(navModel(st(), logged, [], {}, Date.now()), new Set(), [], held, { tiers }).folders.find((f) => f.cwd === "/w/api")!.rows.map((n) => n.s.id);
    expect(again).toEqual(first);
  });

  it("names two hosts' folders of one name apart", () => {
    desk();
    const x = newSession("s-x", "dun", "/other/web", "box");
    store.set({ sessions: { ...st().sessions, [x.key]: x } });
    const g = groupedNav(navModel(st(), {}, [], {}, Date.now()), new Set(), [], new HeldOrder());
    expect(g.folders.map((f) => f.label)).toEqual(["api", "build", "web · box", "web · hz"]);
  });

  it("counts Active across the whole folder set, not each folder; the rest in its folder's recent, newest first", () => {
    desk();
    const ago = (m: number) => new Date(Date.now() - m * 60_000).toISOString();
    const log = (id: string, cwd: string, m: number) => ({ host: H, agent: "dun", sessionId: id, cwd, updated: ago(m), size: 1, live: false });
    const logged = { [H]: [log("s-web", "/w/web", 1), log("s-rate", "/w/api", 2), log("s-login", "/w/api", 3), log("s-log", "/w/build", 4), log("old-api", "/w/api", 50), log("old-web", "/w/web", 40)] };
    const g = groupedNav(navModel(st(), logged, [], {}, Date.now()), new Set(), [], new HeldOrder(), { tiers: new Tiers(), count: 3 });
    const by = (cwd: string) => g.folders.find((f) => f.cwd === cwd)!;
    const ids = (ns: { s: Session }[]) => ns.map((n) => n.s.id);
    expect([ids(by("/w/web").rows), ids(by("/w/web").recent)]).toEqual([["s-web"], ["old-web"]]);
    expect([ids(by("/w/api").rows), ids(by("/w/api").recent)]).toEqual([["s-rate", "s-login"], ["old-api"]]);
    expect([ids(by("/w/build").rows), ids(by("/w/build").recent)]).toEqual([[], ["s-log"]]); // past the count: its folder stays, its row in Recent
  });
});

describe("the grouped bar's Recent", () => {
  it("is one pane after the folders: each folder's recent rows under its name, dimmed; one search over every row on the bar", async () => {
    desk();
    records();
    setActiveCount(0); // only what needs the person is Active: the ask layer's two
    setGrouping(true);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(rowsOf(group("api")).map((r) => r.name)).toEqual(["Add rate limits"]);
    expect(group("build")).toBeUndefined(); // no active rows, not pinned: only in Recent
    const pane = el.querySelector<HTMLElement>('[data-sec="recent"]')!;
    expect(pane.querySelector(".navSecBtn")).toBeNull(); // no fold
    const lines = () => [...pane.querySelectorAll(".navPaneFolder, .navSessItem")].map((e) => (e.classList.contains("navPaneFolder") ? "# " + e.textContent : e.querySelector(".navLabel")?.textContent));
    expect(lines()).toEqual(["# api", "Fix the login", "# build", "build log"]);
    expect([...pane.querySelectorAll(".navSess")].every((b) => b.classList.contains("dim"))).toBe(true);
    const q = pane.querySelector<HTMLInputElement>("input.navSearch")!;
    const type = (v: string) =>
      act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(q, v);
        q.dispatchEvent(new Event("input", { bubbles: true }));
      });
    type("API"); // a folder's name: its group's header, not searched while grouped
    expect(lines()).toEqual([]);
    expect(pane.textContent).toContain("None match.");
    type("the form"); // its line: the whole name, no folder's header above it
    expect(lines()).toEqual(["api Fix the login"]);
    type("RATE"); // every row on the bar: an active one too, first, not dimmed
    expect(lines()).toEqual(["api Add rate limits"]);
    expect(pane.querySelector(".navSess.dim")).toBeNull();
    act(() => void q.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(q.value).toBe("");
    expect(lines()).toEqual(["# api", "Fix the login", "# build", "build log"]);
  });
});
