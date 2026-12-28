// @vitest-environment happy-dom
// The side bar grouped by responsibility (grouped.ts, rowstate.ts,
// askrows.ts, SideNav.tsx; docs/product.md principle 12, "Grouped by
// responsibility, the folder as context"; Carl 2026-12-26): Needs you,
// Pinned, Working, Waiting on others, each but Pinned ending with its
// Recent (N), which opens its Recent window (RecentWin.tsx); no header per
// folder: each row's folder is at the right of its second line, after its
// state. A row is in one section (a pinned one that needs the person in
// Pinned and Needs you); it changes section only when its state does, and
// keeps its side of Working and Waiting on others while the bar is in use.
// A Recent window's search, by title, line or folder.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec, questionRec } from "../model/testrecs";
import { setPinnedForTest } from "../pinned";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { resetFolds } from "./fold";
import { setFavoritesForTest } from "./favorites";
import { groupedNav, HeldOrder, splitHold, SplitHold } from "./grouped";
import { agoText, rowCtxs, stateWords } from "./rowstate";
import { setActiveCount, tiers, Tiers } from "./tiers";
import { navModel, type NavSession } from "./model";
import { SideNav } from "./SideNav";
import { RecentWin } from "./RecentWin";

/** The bar and its three Recent windows beside it. */
const Bar = () => (
  <>
    <SideNav variant="rail" />
    <RecentWin section="needs" />
    <RecentWin section="working" />
    <RecentWin section="waiting" />
  </>
);

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;
vi.useFakeTimers({ toFake: ["Date"] });
vi.setSystemTime(new Date("2026-12-21T12:00:00Z"));

const H = "hz";
const sess = (id: string, cwd: string, title: string, more: Partial<Session> = {}): Session => ({ ...newSession(id, "dun", cwd, H), title, ...more });

/** The desk: three asks in two folders (one needs the person, one works), a plain session, and a session in a long folder. */
function desk() {
  const ss = [sess("s-web", "/w/web", "Summarize the work"), sess("s-rate", "/w/api", "Add rate limits"), sess("s-login", "/w/api", "Fix the login"), sess("s-log", "/w/build", "build log"), sess("s-hz", "/w/homelab-horizon", "Port testwait to std")];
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

/** The host's records: s-web needs the person (a proposal), s-rate too (a question), s-login as loginView says. */
function records(loginView: Record<string, any> = { state: "working", signal: "Step 2 of 3 · the form", tree: ["s-login"] }, seq = 1) {
  applyTo(H, {
    epoch: "e1",
    seq,
    snapshot: true,
    records: [
      chatRec("s-web", "/w/web", { title: "Summarize the work", ask: { state: "needs", signal: "Proposal: the post for #team", need: "review", needs: ["q:p1"], tree: ["s-web"] } }),
      questionRec({ id: "p1", session: "s-web", step: "1", kind: "approve", question: "the post for #team" }),
      chatRec("s-rate", "/w/api", { title: "Add rate limits", ask: { state: "needs", signal: "Which limit?", need: "answer", needs: ["q:q2"], tree: ["s-rate"] } }),
      questionRec({ id: "q2", session: "s-rate", step: "1", kind: "choose", question: "Which limit?" }),
      chatRec("s-login", "/w/api", { title: "Fix the login", updated: "2026-12-21T11:48:00Z", ask: loginView }),
      chatRec("s-fix", "/w/fix-login", { title: "Trim the password", parent: { id: "s-login" }, spawned: true, light: { run: "working" } }),
    ],
  });
}

let el: HTMLDivElement;
let root: Root;
const flush = () => act(async () => {});
beforeEach(() => {
  resetFolds();
  resetModels();
  resetPlansForTest();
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
  setActiveCount(10);
});

const headings = () => [...el.querySelectorAll(".navSecBtn > span[id]")].map((e) => e.textContent);
const sec = (id: string) => el.querySelector(`[data-sec="${id}"]`);
const rowsOf = (box: Element | null | undefined) =>
  [...(box?.querySelectorAll<HTMLElement>(".navSessItem") ?? [])].map((li) => ({
    name: li.querySelector(".navLabel")?.textContent,
    mark: li.querySelector(".navSt")?.getAttribute("class")?.replace("navSt ", ""),
    state: [li.querySelector(".navState")?.textContent, li.querySelector(".navSnip")?.textContent].filter(Boolean).join(" · "),
    ctx: li.querySelector(".navCtx")?.textContent ?? "",
    act: li.querySelector(".navRowAct")?.textContent ?? "",
  }));
const names = (id: string) => rowsOf(sec(id)).map((r) => r.name);

describe("the side bar grouped by responsibility", () => {
  it("Needs you, then Working; no folder header; each row's state first and its folder last; Review opens the proposal", async () => {
    desk();
    records();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(headings()).toEqual(["Needs you", "Working", "Hosts"]); // no Pinned (none); no Waiting on others (nothing waits on another, its Recent empty); no Recent pane; no Your asks or Tasks (phase h)
    expect(el.querySelector('[data-sec="recent"], input.navSearch')).toBeNull(); // no pane, no search: Ctrl+K is the search
    expect(el.querySelector(".navGroup, .navPaneFolder")).toBeNull();
    expect(sec("needs")!.querySelector(".navSecCount")?.textContent).toBe("2");
    expect(rowsOf(sec("needs"))).toEqual([
      { name: "Summarize the work", mark: "waiting", state: "asks you to approve · Proposal: the post for #team", ctx: "web", act: "Review" },
      { name: "Add rate limits", mark: "waiting", state: "question · Which limit?", ctx: "api", act: "Answer" },
    ]);
    // Working: dun's move; a row in Needs you is not repeated here.
    expect(rowsOf(sec("working"))).toEqual([
      { name: "Fix the login", mark: "working", state: "running 12m · Step 2 of 3 · the form", ctx: "api", act: "" },
      { name: "build log", mark: "your-turn", state: "idle", ctx: "build", act: "" },
      { name: "Port testwait to std", mark: "your-turn", state: "idle", ctx: "homelab-horizon", act: "" },
    ]);
    // Its folder's whole path and host in its hover title.
    expect(sec("working")!.querySelector('[data-skey="hz/dun/s-hz"] .navCtx')!.getAttribute("title")).toBe("/w/homelab-horizon @ hz");
    // Each section a quiet container; Needs you warmer while it holds anything.
    expect(sec("needs")!.className).toContain("navBox");
    expect(sec("needs")!.className).toContain("wait");
    await act(async () => [...el.querySelectorAll<HTMLButtonElement>(".navRowAct button")].find((b) => b.textContent === "Review")!.click());
    expect(Object.values(store.get().wins).some((w) => w.kind === "artifact" && w.ask === "p1")).toBe(true);
  });

  it("Waiting on others: an ask idle on what it started, in the ask layer's words; back in Working when it runs again", async () => {
    desk();
    records({ state: "working", signal: "waiting on its stream", tree: ["s-login", "s-fix"], waits: ["s-fix"] });
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(headings()).toEqual(["Needs you", "Working", "Waiting on others", "Hosts"]);
    expect(rowsOf(sec("waiting"))).toEqual([{ name: "Fix the login", mark: "working", state: "waiting on fix-login · waiting on its stream", ctx: "api", act: "" }]);
    expect(names("working")).not.toContain("Fix the login");
    // Its own run starts: Working (a state change, at rest).
    const k = sess("s-login", "/w/api", "").key;
    act(() => store.set({ sessions: { ...store.get().sessions, [k]: { ...store.get().sessions[k], working: true } } }));
    expect(names("working")).toContain("Fix the login");
    expect(names("waiting")).toEqual([]);
  });

  it("Waiting on others with the ask layer absent: what dund's plan waits on", async () => {
    desk();
    setPlansForTest(H, { plans: [{ session: "d1", agent: "dun", sessionId: "s-log", cwd: "/w/build", goal: "Ship the build", waitingOn: "Fix the login form", closed: 1, total: 3, asks: 0, steps: [] }] as any });
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(rowsOf(sec("waiting"))).toEqual([{ name: "build log", mark: "your-turn", state: "waiting on Fix the login", ctx: "build", act: "" }]);
    expect(names("needs")).toEqual([]);
  });

  it("a state change moves a row between sections, and only that: needs you, back to Working, done to Working's Recent", async () => {
    desk();
    records();
    act(() => root.render(<Bar />));
    await flush();
    const working = names("working");
    act(() => records({ state: "needs", signal: "Which form?", tree: ["s-login"] }, 2));
    expect(names("needs")).toEqual(["Fix the login", "Summarize the work", "Add rate limits"]); // new to Needs you: its top
    expect(names("working")).toEqual(working.filter((n) => n !== "Fix the login"));
    // A turn's activity (the session working while it needs the person) does not move it.
    const k = sess("s-rate", "/w/api", "").key;
    act(() => store.set({ sessions: { ...store.get().sessions, [k]: { ...store.get().sessions[k], working: true } } }));
    expect(names("needs")).toContain("Add rate limits");
    act(() => records(undefined, 3));
    expect(names("working")).toEqual(working);
    // Done is cleared: at rest it goes to the Recent of the section it left, Working (held while in use: tiers.test.tsx).
    act(() => records({ state: "done", signal: "Done: the form posts", tree: ["s-login"] }, 4));
    expect(names("working")).not.toContain("Fix the login");
    expect(rowsOf(sec("recent-working"))).toEqual([{ name: "Fix the login", mark: "done", state: "done 12m · Done: the form posts", ctx: "api", act: "PinPull back" }]);
    expect(names("recent-needs")).toEqual([]);
    expect(sec("working")!.querySelector(".navRecentLine")?.textContent).toBe("Recent (1)");
  });

  it("a pinned row that needs the person is in Pinned and in Needs you; every other row in one section", async () => {
    desk();
    records();
    setFavoritesForTest([{ host: H, agent: "dun", sessionId: "s-rate", cwd: "/w/api" }]);
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(headings().slice(0, 3)).toEqual(["Needs you", "Pinned", "Working"]);
    expect(names("pinned")).toEqual(["Add rate limits"]);
    expect(names("needs")).toContain("Add rate limits");
    expect(names("working")).not.toContain("Add rate limits");
    const every = [...el.querySelectorAll<HTMLElement>(".navTop .navSessItem")].map((li) => li.dataset.skey);
    expect(every.filter((k) => k === "hz/dun/s-rate")).toHaveLength(2);
    expect(every.filter((k) => k === "hz/dun/s-web")).toHaveLength(1);
  });

  it("a Recent window's search: by title, line or folder, case aside, over that section's Recent only; Escape clears it", async () => {
    desk();
    records();
    setActiveCount(0); // only what needs the person is Active: the rest in Recent
    act(() => root.render(<Bar />));
    await flush();
    const win = sec("recent-working")!;
    expect(win.querySelector(".recentName")?.textContent).toBe("Working · Recent");
    const q = win.querySelector<HTMLInputElement>("input.navSearch")!;
    const type = (v: string) =>
      act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(q, v);
        q.dispatchEvent(new Event("input", { bubbles: true }));
      });
    const found = () => rowsOf(win).map((r) => r.name);
    expect(found()).toEqual(["Fix the login", "build log", "Port testwait to std"]);
    type("HORIZON"); // a folder's name
    expect(found()).toEqual(["Port testwait to std"]);
    type("the form"); // the ask's line
    expect(found()).toEqual(["Fix the login"]);
    type("api"); // a folder: Add rate limits (in Needs you) is not this window's
    expect(found()).toEqual(["Fix the login"]);
    type("nothing like it");
    expect(found()).toEqual([]);
    expect(win.textContent).toContain("None match.");
    act(() => void q.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(q.value).toBe("");
    expect(found()).toEqual(["Fix the login", "build log", "Port testwait to std"]);
  });
});

describe("groupedNav", () => {
  const st = () => store.get();
  it("holds Needs you's order: a row seen first takes the top, then keeps its rank", () => {
    desk();
    const held = new HeldOrder();
    const needs = new Set(["hz/dun/s-web", "hz/dun/s-rate"]);
    const first = groupedNav(navModel(st(), {}, [], {}, Date.now()), needs, new Set(), { held, tiers: new Tiers() }).needs.map((n) => n.s.id);
    const logged = { [H]: [{ host: H, agent: "dun", sessionId: first[1], cwd: "/w/api", updated: new Date().toISOString(), size: 1, live: true, state: "busy" as const }] };
    const again = groupedNav(navModel(st(), logged, [], {}, Date.now()), needs, new Set(), { held, tiers: new Tiers() }).needs.map((n) => n.s.id);
    expect(again).toEqual(first);
  });

  it("one count for Working and Waiting on others; the rest in Recent, newest first", () => {
    desk();
    const ago = (m: number) => new Date(Date.now() - m * 60_000).toISOString();
    const log = (id: string, cwd: string, m: number) => ({ host: H, agent: "dun", sessionId: id, cwd, updated: ago(m), size: 1, live: false });
    const logged = { [H]: [log("s-web", "/w/web", 1), log("s-rate", "/w/api", 2), log("s-login", "/w/api", 3), log("s-log", "/w/build", 4), log("s-hz", "/w/homelab-horizon", 5)] };
    const g = groupedNav(navModel(st(), logged, [], {}, Date.now()), new Set(["hz/dun/s-web"]), new Set(["hz/dun/s-rate"]), { tiers: new Tiers(), split: new SplitHold(), count: 2 });
    const ids = (ns: NavSession[]) => ns.map((n) => n.s.id);
    expect([ids(g.needs), ids(g.waiting), ids(g.working), ids(g.recent)]).toEqual([["s-web"], ["s-rate"], ["s-login"], ["s-log", "s-hz"]]);
  });

  it("while the bar is in use a row keeps its side of Working and Waiting on others; at rest it moves", () => {
    desk();
    const split = new SplitHold();
    const t = new Tiers();
    const m = () => navModel(st(), {}, [], {}, Date.now());
    const side = (waits: string[], inUse: boolean) => {
      const g = groupedNav(m(), new Set(), new Set(waits), { tiers: t, split, inUse });
      return { working: g.working.map((n) => n.s.id).sort(), waiting: g.waiting.map((n) => n.s.id) };
    };
    expect(side([], false).waiting).toEqual([]);
    expect(side(["hz/dun/s-log"], true).waiting).toEqual([]); // under the pointer: held in Working
    expect(side(["hz/dun/s-log"], false).waiting).toEqual(["s-log"]); // at rest: moved
    expect(side([], true).waiting).toEqual(["s-log"]); // held again, now in Waiting
    expect(side([], false).waiting).toEqual([]);
  });
});

describe("a row's second line", () => {
  const now = Date.parse("2026-12-21T12:00:00Z");
  const n = (activity: NavSession["activity"], more: Partial<NavSession> = {}) => ({ activity, status: "idle" as const, at: now - 2 * 3600_000, ...more });
  it("its state in a few plain words", () => {
    const approve = { needs: true, act: { label: "Review", ask: { kind: "approve" } as any, key: "k" } };
    const question = { needs: true, act: { label: "Answer", ask: { kind: "choose" } as any, key: "k" } };
    expect(stateWords(n("waiting"), approve, undefined, true, now)).toBe("asks you to approve");
    expect(stateWords(n("your-turn"), question, undefined, true, now)).toBe("question");
    expect(stateWords(n("waiting"), undefined, undefined, true, now)).toBe("needs you"); // a permission: no ask
    expect(stateWords(n("your-turn"), undefined, "fix-login", false, now)).toBe("waiting on fix-login");
    expect(stateWords(n("working"), { needs: false, mark: "working", meta: "4m" }, undefined, false, now)).toBe("running 4m");
    expect(stateWords(n("working"), undefined, undefined, false, now)).toBe("running");
    expect(stateWords(n("done"), undefined, undefined, false, now)).toBe("done 2h");
    expect(stateWords(n("your-turn"), { needs: false, mark: "done" }, undefined, false, now)).toBe("done 2h"); // the ask is done
    expect(stateWords(n("scheduled"), undefined, undefined, false, now)).toBe("scheduled");
    expect(stateWords(n("stopped"), undefined, undefined, false, now)).toBe("stopped");
    expect(stateWords(n("your-turn"), undefined, undefined, false, now)).toBe("idle");
    expect(stateWords(n("working", { status: "disconnected" }), undefined, undefined, false, now)).toBe("reconnecting");
    expect([agoText(now - 20_000, now), agoText(now - 5 * 60_000, now), agoText(now - 3 * 86400_000, now), agoText(undefined, now)]).toEqual(["", "5m", "3d", ""]);
  });

  it("its folder: its name, ~ for the host's home, the host after it only where two hosts share the name", () => {
    const r = (key: string, host: string, cwd: string) => ({ key, s: { host, cwd } as Session });
    const c = rowCtxs([r("a", "hz", "/w/dun"), r("b", "box", "/src/dun"), r("c", "hz", "/home/me"), r("d", "hz", "/w/openai-claude-api-shim/")], (h) => (h === "hz" ? "/home/me" : undefined));
    expect(c.get("a")).toEqual({ name: "dun", host: "hz", title: "/w/dun @ hz" });
    expect(c.get("b")).toEqual({ name: "dun", host: "box", title: "/src/dun @ box" });
    expect(c.get("c")).toEqual({ name: "~", title: "/home/me @ hz" });
    expect(c.get("d")).toEqual({ name: "openai-claude-api-shim", title: "/w/openai-claude-api-shim/ @ hz" }); // whole: the row's width cuts it, with an end ellipsis
  });
});
