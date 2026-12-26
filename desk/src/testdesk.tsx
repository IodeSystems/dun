// For tests: the base desk's proof (docs/product.md principle 12, "Two
// layers"; docs/notes/desk-asks.md "The proof"). One session with a chat,
// a tool call and a tool's live permission, drawn by the whole App on a
// laptop and on a phone; baseproof.test.tsx draws it with the ask layer
// absent, baseproof.throw.test.tsx with every ask part throwing, and each
// checks the same base desk, and the side bar's Pinned, Active and Recent (a pane, searched)
// (tiersWork: two more sessions, one plain and one closed). With the side
// bar grouped by what was asked (nav/grouping.ts) each also checks the
// grouped bar (groupedWorks).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { expect } from "vitest";
import { App } from "./App";
import { newSession, type Session } from "./session";
import * as store from "./store";
import * as wm from "./wm";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

export const H = "hz";
export const TITLE = "fix the login";
export const PLAIN = "write the docs"; // a session not waiting: Active
export const CLOSED = "ship the fix"; // a closed one (Close…): Recent

/** What the chat's permission request answered with, and the prompts sent. */
export const sent: { answers: unknown[]; prompts: string[] } = { answers: [], prompts: [] };

/** The desk's state: one session open in a tab, its chat said something, ran a tool, and waits on the person's permission for another. */
export function seed(phone: boolean) {
  sent.answers = [];
  sent.prompts = [];
  const s: Session = {
    ...newSession("s1", "dun", "/w/login", H),
    title: TITLE,
    items: [
      { kind: "user", text: "make the login work" },
      { kind: "tool", id: "t1" },
      { kind: "agent", text: "the form posts now" },
    ],
    tools: { t1: { id: "t1", title: "dunctl ask the person", kind: "execute", status: "completed", content: [], locations: [], rawInput: { command: "dunctl ask 'which form?'" } } as any },
    ask: {
      method: "session/request_permission",
      rid: "1",
      params: { toolCall: { title: "Run make test" }, options: [{ optionId: "allow", name: "Allow", kind: "allow_once" }, { optionId: "deny", name: "Deny", kind: "reject_once" }] },
      answer: (r: unknown) => sent.answers.push(r),
    },
  };
  const plain: Session = { ...newSession("s2", "dun", "/w/login", H), title: PLAIN };
  const closed: Session = { ...newSession("s3", "dun", "/w/login", H), title: CLOSED, archived: { reason: "done", at: "2026-12-25T10:00:00Z" } as any };
  const w = { id: "w1", kind: "session" as const, host: H, workspace: H, agent: "dun", sessionId: "s1", cwd: "/w/login" };
  store.set({
    authed: true,
    host: H,
    hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [s.key]: s, [plain.key]: plain, [closed.key]: closed },
    wins: { w1: w },
    mru: ["w1"],
    layout: wm.open(wm.empty, "w1"),
    phone,
    popout: null,
    sidenav: true,
    switcher: false,
  });
  store.setConnForTest(H, "dun", {
    state: "open",
    init: {},
    request: (method: string, params: any) => {
      if (method === "session/prompt") sent.prompts.push(params.prompt.map((b: any) => b.text).join(""));
      return new Promise(() => {});
    },
    notify: () => {},
  } as any);
}

let roots: Root[] = [];

/** The whole App, drawn. */
export async function drawn(): Promise<HTMLElement> {
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  roots.push(root);
  await act(async () => root.render(<App />));
  await act(async () => new Promise((r) => setTimeout(r, 0)));
  return el;
}

export function cleanup() {
  act(() => roots.forEach((r) => r.unmount()));
  roots = [];
  document.body.innerHTML = "";
  store.setConnForTest(H, "dun", null);
  localStorage.clear();
}

/**
 * The base desk, whole: no error screen, the session's row in the side bar
 * (a laptop's, or the phone's drawer opened), its tab or head, its chat, the
 * composer that sends, and the tool's permission that answers.
 */
export async function baseWorks(el: HTMLElement, phone: boolean) {
  expect(el.querySelector(".boundary"), el.querySelector(".boundary")?.textContent ?? "").toBeNull();
  if (phone) {
    expect(el.querySelector(".phone")).not.toBeNull();
    expect(el.querySelector(".pHead")?.textContent).toContain(TITLE);
  } else {
    expect(el.querySelector(".tile .tab.on")?.textContent).toContain(TITLE);
  }
  const chat = el.querySelector(phone ? ".pWin" : ".tile .body")!;
  expect(chat.textContent).toContain("make the login work");
  expect(chat.textContent).toContain("the form posts now");
  // The permission: answered with its own button.
  const allow = [...chat.querySelectorAll<HTMLButtonElement>("button[role=option]")].filter((b) => b.querySelector(".chLabel")?.textContent === "Allow");
  expect(allow.length).toBeGreaterThan(0);
  // The composer sends.
  const box = chat.querySelector("textarea")!;
  expect(box).not.toBeNull();
  await act(async () => {
    const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    set.call(box, "and the logout");
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const send = chat.querySelector<HTMLButtonElement>("button.cSend.ready")!;
  expect(send, "a Send button").toBeTruthy();
  await act(async () => send.click());
  await act(async () => new Promise((r) => setTimeout(r, 0)));
  expect(sent.prompts).toContain("and the logout");
  await act(async () => allow[0].click());
  expect(sent.answers.length).toBe(1);
  // The side bar: the session's row (the drawer's, on a phone).
  if (phone) {
    const menu = el.querySelector<HTMLButtonElement>(".pMenu")!;
    await act(async () => menu.click());
  }
  const nav = document.querySelector(".navBody")!;
  expect(nav, "the side bar").not.toBeNull();
  expect(nav.textContent).toContain(TITLE);
  expect(document.querySelector(".boundary"), document.querySelector(".boundary")?.textContent ?? "").toBeNull();
}

const labels = (box: Element | null) => [...(box?.querySelectorAll(".navSessItem") ?? [])].map((li) => li.querySelector(".navSess")?.textContent ?? "");

/**
 * The side bar's sessions with the layer off, after baseWorks
 * (docs/product.md principle 12, "Pinned, active, recent"): the waiting
 * session in Waiting on you, the plain one in Active, the closed one in
 * Recent, a pane (no fold), dimmed; no Today or Earlier. Recent's search
 * works (recentSearchWorks).
 */
export async function tiersWork() {
  const nav = document.querySelector(".navBody")!;
  expect(nav.querySelector('[data-sec="today"]')).toBeNull();
  expect(nav.querySelector('[data-sec="earlier"]')).toBeNull();
  expect(labels(nav.querySelector('[data-sec="asks"]')).join("\n")).toContain(TITLE);
  const active = labels(nav.querySelector('[data-sec="active"]'));
  expect(active.some((t) => t.includes(PLAIN))).toBe(true);
  expect(active.some((t) => t.includes(TITLE) || t.includes(CLOSED))).toBe(false);
  expect(nav.querySelector('[data-sec="active"] .navSort')?.textContent).toBe("last seen");
  const recent = nav.querySelector('[data-sec="recent"]');
  expect(labels(recent).some((t) => t.includes(CLOSED))).toBe(true);
  expect(recent?.querySelector(".navSess.dim")).toBeTruthy();
  await recentSearchWorks();
}

/**
 * The side bar grouped by what was asked (nav/grouping.ts), after
 * baseWorks: the session's row in Needs you (its permission waits on the
 * person) and in its folder's group, under the folder's header, the plain
 * one after it; the closed one in Recent's pane, under the folder's name;
 * no Today or Earlier. Recent's search works (recentSearchWorks).
 */
export async function groupedWorks() {
  const nav = document.querySelector(".navBody")!;
  expect(nav.querySelector('[data-sec="needs"]')?.textContent).toContain(TITLE);
  expect(nav.querySelector('[data-sec="today"]')).toBeNull();
  const g = [...nav.querySelectorAll<HTMLElement>(".navGroup")].find((e) => e.dataset.folder === H + "\n/w/login");
  expect(g, "the folder's group").toBeTruthy();
  expect(g!.querySelector(".navGroupBtn")?.textContent).toBe("login");
  expect(g!.querySelector(".navSess")?.textContent).toContain(TITLE);
  expect(nav.querySelector('[data-sec="earlier"]')).toBeNull();
  const rows = labels(g!);
  expect(rows.findIndex((t) => t.includes(PLAIN))).toBeGreaterThan(0);
  expect(rows.some((t) => t.includes(CLOSED))).toBe(false);
  expect(nav.querySelector('[data-sec="active"] .navSort')?.textContent).toBe("last seen");
  const recent = nav.querySelector('[data-sec="recent"]')!;
  expect(recent.querySelector(".navPaneFolder")?.textContent).toBe("login");
  expect(labels(recent).some((t) => t.includes(CLOSED))).toBe(true);
  expect(recent.querySelector(".navSess.dim")).toBeTruthy();
  await recentSearchWorks();
}

/** Recent is a pane with a search (no fold): a word not in it shows none, its title's word finds it (case aside), and Escape clears it. */
async function recentSearchWorks() {
  const recent = document.querySelector('.navBody [data-sec="recent"]')!;
  expect(recent.querySelector(".navSecBtn"), "Recent does not fold").toBeNull();
  const q = recent.querySelector<HTMLInputElement>("input.navSearch")!;
  expect(q, "Recent's search").toBeTruthy();
  const type = (v: string) =>
    act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(q, v);
      q.dispatchEvent(new Event("input", { bubbles: true }));
    });
  await type("nothing like it");
  expect(labels(recent)).toEqual([]);
  expect(recent.textContent).toContain("None match.");
  await type(CLOSED.split(" ")[1].toUpperCase());
  expect(labels(recent).some((t) => t.includes(CLOSED))).toBe(true);
  await act(async () => void q.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(q.value).toBe("");
  expect(labels(recent).some((t) => t.includes(CLOSED))).toBe(true);
  expect(document.querySelector(".boundary"), document.querySelector(".boundary")?.textContent ?? "").toBeNull();
}
