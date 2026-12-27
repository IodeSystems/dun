// For tests: the base desk's proof (docs/product.md principle 12, "Two
// layers"; docs/notes/desk-asks.md "The proof"). One session with a chat,
// a tool call and a tool's live permission, drawn by the whole App on a
// laptop and on a phone; baseproof.test.tsx draws it with the ask layer
// absent, baseproof.throw.test.tsx with every ask part throwing, and each
// checks the same base desk, and the side bar grouped by responsibility:
// Needs you, Working and Recent (a pane, searched), the folder on each row
// (barWorks: two more sessions, one plain in another folder and one
// closed).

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
export const PLAIN = "write the docs"; // a session not waiting: Working, in a long folder
export const PLAIN_CWD = "/w/homelab-horizon";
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
  const plain: Session = { ...newSession("s2", "dun", PLAIN_CWD, H), title: PLAIN };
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
 * The side bar grouped by responsibility, after baseWorks (docs/product.md
 * principle 12, "Grouped by responsibility, the folder as context" and
 * "Pinned, active, recent"): the waiting session in Needs you only, the
 * plain one in Working, the closed one in Recent, a pane (no fold),
 * dimmed; each row's folder at the right of its second line, no folder
 * header; Working's sort. Recent's search works, by title and by folder
 * (recentSearchWorks).
 */
export async function barWorks() {
  const nav = document.querySelector(".navBody")!;
  expect(nav.querySelector(".navGroup, .navPaneFolder"), "no folder header").toBeNull();
  for (const gone of ["today", "earlier", "asks", "active"]) expect(nav.querySelector(`[data-sec="${gone}"]`)).toBeNull();
  const needs = labels(nav.querySelector('[data-sec="needs"]'));
  expect(needs.join("\n")).toContain(TITLE);
  const working = labels(nav.querySelector('[data-sec="working"]'));
  expect(working.some((t) => t.includes(PLAIN))).toBe(true);
  expect(working.some((t) => t.includes(TITLE) || t.includes(CLOSED))).toBe(false);
  expect(nav.querySelector('[data-sec="working"] .navSort')?.textContent).toBe("last seen");
  const ctx = (title: string) => [...nav.querySelectorAll(".navSessItem")].find((li) => li.textContent?.includes(title))?.querySelector(".navCtx");
  expect(ctx(TITLE)?.textContent).toBe("login");
  expect(ctx(PLAIN)?.textContent).toBe("homelab-horizon");
  expect(ctx(PLAIN)?.getAttribute("title")).toBe(PLAIN_CWD + " @ " + H);
  const recent = nav.querySelector('[data-sec="recent"]');
  expect(labels(recent).some((t) => t.includes(CLOSED))).toBe(true);
  expect(recent?.querySelector(".navSess.dim")).toBeTruthy();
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
  await type("horizon"); // a folder's name: the row in it
  expect(labels(recent).map((t) => t.includes(PLAIN))).toEqual([true]);
  await act(async () => void q.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(q.value).toBe("");
  expect(labels(recent).some((t) => t.includes(CLOSED))).toBe(true);
  expect(document.querySelector(".boundary"), document.querySelector(".boundary")?.textContent ?? "").toBeNull();
}
