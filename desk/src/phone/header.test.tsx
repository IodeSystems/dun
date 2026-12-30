// @vitest-environment happy-dom
// The phone's top bar is one row (Carl 2026-12-27: "The mobile header is
// dumb, why not use an icon next to the right sidebar icon instead of
// using two lines of crazy high padding items?"; docs/dun-acp.md "Phone"):
// the menu, the title on one line, search, +, About, the chat's details at
// the far right. The folder, the agent and its state, what waits on you
// and Your asks are in About's menu, not a second line or rows under the
// bar. happy-dom applies no stylesheet: the 44px row is phone.css's rule.

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any; // the plans' and the host's reads: none here

vi.mock("../tiles/SessionTile", () => ({
  SessionTile: () => <div className="pComposerProbe">composer</div>,
}));

const store = await import("../store");
const { resetPlansForTest, setPlansForTest } = await import("../plans/plans");
const { resetChatAsksForTest } = await import("../plans/ChatAsks");
const { newSession } = await import("../session");
const { Phone } = await import("./Phone");

const css = readFileSync("src/phone/phone.css", "utf8"); // vitest runs in desk/

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  resetPlansForTest();
  resetChatAsksForTest();
  host.remove();
  vi.useRealTimers();
});

const sessionWin = { id: "w1", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "s1", cwd: "/home/sam/homelab-horizon" };

function show(asking: boolean, hosts: any[] = [], agent = "dun") {
  const s = {
    ...newSession("s1", agent, "/home/sam/homelab-horizon", "hz"),
    title: "Get the site ready for the launch on Friday",
    connected: true,
    items: [{ kind: "agent" as const, text: "hi" }],
    ...(asking ? { ask: { method: "elicitation/create", params: { message: "Pick one" }, answer: () => {} } } : {}),
  };
  store.set({ host: "hz", hosts, conns: {}, sessions: { [s.key]: s } as any, wins: { w1: { ...sessionWin, agent } } as any, mru: ["w1"], phone: true, switcher: false });
  act(() => root.render(<Phone />));
}

const bar = () => [...host.querySelector(".pHead")!.children].map((e) => e.getAttribute("aria-label") ?? e.querySelector("button")?.getAttribute("aria-label") ?? e.textContent);

describe("the phone's top bar", () => {
  it("is one row: menu, the title alone, search, +, About, then the details at the far right", () => {
    show(false);
    const labels = bar();
    expect(labels.length).toBe(6);
    expect(labels[0]).toMatch(/^Menu/);
    expect(labels[1]).toBe("Get the site ready for the launch on Friday: settings and usage");
    expect(labels[2]).toBe("Search windows and sessions");
    expect(labels[3]).toBe("New session");
    expect(labels[4]).toMatch(/^About this chat: dun @ hz, idle, in \/home\/sam\/homelab-horizon$/);
    expect(labels[5]).toMatch(/^This chat's details/);
    // The title is one line: no path under it, no status dot or icon beside it.
    const title = host.querySelector(".pHead .pTitle")!;
    expect(title.children.length).toBe(1);
    expect(host.querySelector(".pHead")!.textContent).not.toContain("/home/sam");
    expect(host.querySelector(".pHead > .dot, .pHead > svg")).toBeNull();
    // An idle chat's About has no mark.
    expect(host.querySelector(".pHead .pMark")).toBeNull();
  });

  it("About's menu says the agent, its state and the folder", () => {
    show(false);
    const about = host.querySelector<HTMLButtonElement>("[aria-label^='About this chat']")!;
    act(() => about.click());
    const menu = host.querySelector(".pHead [role=menu]")!;
    expect(menu.getAttribute("aria-label")).toBe("About this chat");
    expect(menu.textContent).toContain("dun @ hz · idle");
    expect(menu.textContent).toContain("/home/sam/homelab-horizon");
  });

  it("the agent's line is one line: its short name @ host and state; the full label is its title", () => {
    show(false, [{ name: "hz", reachable: true, agents: [{ name: "dun.managed", title: "dun", running: true, label: "dun v0.26.0-rc.2-684 · managed" }] }], "dun.managed");
    expect(bar()[4]).toMatch(/^About this chat: dun @ hz, idle, in /);
    act(() => host.querySelector<HTMLButtonElement>("[aria-label^='About this chat']")!.click());
    const who = host.querySelector(".pHead .pAboutWho")!;
    expect(who.textContent).toBe("dun @ hz · idle");
    expect(who.getAttribute("title")).toBe("dun v0.26.0-rc.2-684 · managed");
  });

  it("the chat's own question marks About with the wait dot", () => {
    show(true);
    expect(host.querySelector("[aria-label^='About this chat']")!.getAttribute("aria-label")).toContain("waiting on you");
    expect(host.querySelector(".pHead .pMark.dot.waiting")).toBeTruthy();
  });

  it("an item in Waiting on you: the details button has the wait dot, About has none", () => {
    setPlansForTest("hz", { asks: [{ id: "pa1", session: "s1", agent: "dun", sessionId: "s1", cwd: "/home/sam/homelab-horizon", step: "1", stepTitle: "Post", goal: "", kind: "approve", question: "Post the note", use: "post it", artifacts: [], options: [], at: "2026-12-27T09:00:00Z" }] as any });
    show(true);
    expect(host.querySelector(".pHead .pDetailsBtn .detailsDot")).toBeTruthy();
    expect(host.querySelector(".pHead .pMark.waiting")).toBeNull();
  });

  it("is a 44px row plus the safe-area inset, with no gap and no border", () => {
    const i = css.indexOf(".pHead {");
    const rule = css.slice(i, css.indexOf("}", i));
    expect(rule).toContain("height: calc(44px + env(safe-area-inset-top))");
    expect(rule).toContain("gap: 0");
    expect(rule).not.toMatch(/border|min-height: calc\(52px/);
  });

  // docs/asks.md increment c on the phone: About's "waiting on you" closes the menu and goes to the card.
  it("About's waiting on you closes the menu, scrolls the chat to its open card and marks it; no window opens", () => {
    setPlansForTest("hz", { asks: [{ id: "pa1", session: "s1", agent: "dun", sessionId: "s1", cwd: "/home/sam/homelab-horizon", step: "1", stepTitle: "Post", goal: "", kind: "approve", question: "Post the note", use: "post it", artifacts: [{ label: "the note", text: "hi" }], options: [], at: "2026-12-27T09:00:00Z" }] as any });
    show(false);
    const log = document.createElement("div"); // the chat's log as SessionTile draws it (mocked here)
    log.className = "log";
    log.dataset.chat = "hz/dun/s1";
    log.innerHTML = '<div class="msg askLine waiting" data-ask="hz\npa1"></div>';
    let scrolled = 0;
    (log.firstElementChild as HTMLElement).scrollIntoView = () => void scrolled++;
    document.body.append(log);
    const wins = { ...store.get().wins };
    act(() => host.querySelector<HTMLButtonElement>("[aria-label^='About this chat']")!.click());
    const go = host.querySelector<HTMLButtonElement>("[role=menu] .waitLink, [role=menu] .waitWhat")!;
    act(() => go.click());
    expect(host.querySelector("[role=menu]")).toBeNull(); // the menu closed
    expect(log.firstElementChild!.classList.contains("askLineMark")).toBe(true);
    expect(scrolled).toBe(1);
    expect(store.get().wins).toEqual(wins);
    log.remove();
  });
});

