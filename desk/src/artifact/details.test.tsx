// @vitest-environment happy-dom
// The chat's details (ChatDetails.tsx; Carl 2026-12-26: "a right drawer for
// chat details that open other windows for those resources", "resources
// shouldn't be auto added, if we click them, they get added";
// docs/decisions.md "The chat's details drawer"). Behind one button at the
// right of the chat's title bar: a panel beside the chat on a desktop that
// stays open, a drawer from the right on a phone. What needs you first,
// the button's dot when it does; Resources only what the person opened
// from the chat (a prose mention and a tool's write add nothing, a click
// does, a reload keeps it), newest first, folded, a search past eight, a
// quiet remove that leaves "Removed · Undo" in place. The phone's windows
// are the menu's Windows · N. The "In this chat" row is gone.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { Tile } from "../App";
import { Phone } from "../phone/Phone";
import { focusedOf } from "../phone/model";
import { resetChatAsksForTest } from "../plans/ChatAsks";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { putAnswer, resetAnswers } from "../refs/resolve";
import { parseCand } from "../refs/scan";
import { ChatDetails, FIRST, SEARCH_AT } from "./ChatDetails";
import { OPEN_KEY, reloadDetailsOpenForTest } from "./detailsopen";
import { LOCAL_KEY, openedOf, reloadOpenedForTest, setOpenedForTest, type Opened } from "./opened";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const MAIN = "hz/dun/d0";
let gw: Opened[] = []; // the gateway's /opened
let puts: Opened[][] = [];
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  const u = new URL(String(url), "http://x");
  if (u.pathname.endsWith("/opened")) {
    if (init?.method === "PUT") {
      gw = JSON.parse(String(init.body)).opened;
      puts.push(gw);
    }
    return new Response(JSON.stringify({ opened: gw }), { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

const proposal = {
  id: "pa1",
  session: "d0",
  agent: "dun",
  sessionId: "d0",
  cwd: "/w/site",
  step: "2",
  stepTitle: "Post to #team",
  goal: "",
  kind: "approve",
  question: "Post the note to #team",
  use: "post it to #team",
  artifacts: [{ label: "the post", text: "Lumen is live" }],
  options: [],
  at: "2026-12-24T09:00:00Z",
};

/** The chat: it wrote announce.md with a tool, names links.json in prose, runs a job. */
function mainChat(): Session {
  const s = newSession("d0", "dun", "/w/site", "hz");
  s.title = "Release note";
  s.items = [
    { kind: "user", text: "tighten the note" },
    { kind: "tool", id: "t1" },
    { kind: "agent", text: "Draft is `/w/site/announce.md`; the links are in `/w/site/links.json`." },
  ];
  s.tools = { t1: { id: "t1", title: "Write announce.md", kind: "edit", status: "completed", content: [], locations: [{ path: "/w/site/announce.md" }], ended: Date.parse("2026-12-24T09:58:00Z") } };
  s.jobs = [{ id: 14, cmd: "make build", state: "running", started: "2026-12-24T09:57:00Z", owner: "main" }];
  return s;
}

let host: HTMLDivElement;
let root: Root;
const flush = () => act(async () => {});

function seed(phone: boolean) {
  const main = mainChat();
  store.set({
    host: "hz",
    hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [main.key]: main },
    wins: { w0: { id: "w0", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "d0", cwd: "/w/site" } },
    layout: wm.open(wm.empty, "w0"),
    phone,
    popout: null,
    sidenav: true,
    switcher: false,
    mru: ["w0"],
  });
}

beforeEach(() => {
  localStorage.clear();
  reloadDetailsOpenForTest();
  gw = [];
  puts = [];
  setOpenedForTest([]);
  resetPlansForTest();
  resetChatAsksForTest();
  resetAnswers();
  setPlansForTest("hz", { asks: [] });
  for (const p of ["/w/site/announce.md", "/w/site/links.json"]) putAnswer("hz", "/w/site", parseCand(p, true)!, { ok: true, kind: "text", path: p });
  seed(false);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const tile = () => <Tile leaf={wm.leafOf(store.get().layout, "w0")!} />;
const button = () => host.querySelector<HTMLButtonElement>(".detailsBtn")!;
const panel = () => host.querySelector(".chatDetails");
const group = (name: string) => host.querySelector<HTMLElement>(`.cdGroup[aria-label="${name}"]`);
const rowsOf = (name: string) => [...(group(name)?.querySelectorAll(".cdRow") ?? [])].map((r) => r.querySelector(".cdText")!.textContent);
/** The person's opened list, on the gateway and here, as a device that read it has it. */
const given = (v: Opened[]) => {
  gw = v;
  setOpenedForTest(v);
};
const opened = (n: number, chat = MAIN): Opened[] => Array.from({ length: n }, (_, i) => ({ chat, key: `file:/w/site/f${i}.md`, kind: "file", name: `f${i}.md`, at: `2026-12-24T10:${String(i).padStart(2, "0")}:00Z` }));

describe("the desktop's panel", () => {
  it("one button in the title bar opens the details beside the chat, closes them, and a reload keeps them open", () => {
    act(() => root.render(tile()));
    expect(panel()).toBeNull();
    expect(button().getAttribute("aria-expanded")).toBe("false");
    act(() => button().click());
    expect(host.querySelector(".withDetails > .pane.session + .chatDetails")).toBeTruthy(); // beside the chat, the chat still there
    expect(JSON.parse(localStorage.getItem(OPEN_KEY)!)).toEqual(["w0"]);
    act(() => root.unmount());
    root = createRoot(host);
    reloadDetailsOpenForTest();
    act(() => root.render(tile()));
    expect(panel()).toBeTruthy();
    act(() => button().click());
    expect(panel()).toBeNull();
    act(() => button().click());
    act(() => host.querySelector<HTMLButtonElement>(".cdClose")!.click());
    expect(panel()).toBeNull();
  });

  it("has no In this chat row", () => {
    act(() => root.render(tile()));
    act(() => button().click());
    expect(host.querySelector(".inChat")).toBeNull();
    expect(host.textContent).not.toContain("In this chat");
  });
});

describe("Resources: only what the person opened from the chat", () => {
  it("a prose mention and a tool's write add nothing; a click in the message adds it, kept on the gateway and across a reload", async () => {
    act(() => root.render(tile()));
    act(() => button().click());
    await flush();
    expect(rowsOf("Resources")).toEqual([]);
    expect(group("Resources")!.querySelector(".cdNone")).toBeTruthy();
    expect(host.querySelector(".cdGroup")!.textContent).not.toContain("announce.md"); // the tool wrote it: not listed
    const link = [...host.querySelectorAll<HTMLAnchorElement>(".log a.refLink")].find((a) => a.textContent?.includes("links.json"))!;
    act(() => link.click());
    await flush();
    expect(rowsOf("Resources")).toEqual(["links.json"]);
    expect(gw).toEqual([expect.objectContaining({ chat: MAIN, key: "file:/w/site/links.json", kind: "file", name: "links.json", host: "hz" })]);
    // Opened again: listed once, in its place.
    act(() => link.click());
    await flush();
    expect(rowsOf("Resources")).toEqual(["links.json"]);
    expect(puts).toHaveLength(1);
    // A reload: this browser's copy shows it at once, the gateway's agrees.
    reloadOpenedForTest();
    expect(JSON.parse(localStorage.getItem(LOCAL_KEY)!).opened.map((o: Opened) => o.key)).toEqual(["file:/w/site/links.json"]);
    expect(openedOf(MAIN).map((o) => o.name)).toEqual(["links.json"]);
  });

  it("each row opens its resource as a tab beside the chat; newest first, and opening one again does not move it", async () => {
    given(opened(3));
    act(() => root.render(<ChatDetails skey={MAIN} />));
    expect(rowsOf("Resources")).toEqual(["f2.md", "f1.md", "f0.md"]);
    act(() => group("Resources")!.querySelectorAll<HTMLButtonElement>(".cdOpen")[2].click());
    await flush();
    expect(Object.values(store.get().wins)).toContainEqual(expect.objectContaining({ kind: "artifact", of: MAIN, path: "/w/site/f0.md" }));
    expect(rowsOf("Resources")).toEqual(["f2.md", "f1.md", "f0.md"]);
  });

  it("folds below its first few, and has a search past eight", () => {
    given(opened(SEARCH_AT + 2));
    act(() => root.render(<ChatDetails skey={MAIN} />));
    const g = group("Resources")!;
    expect(g.querySelector(".cdCount")!.textContent).toBe(String(SEARCH_AT + 2));
    expect(rowsOf("Resources")).toHaveLength(FIRST);
    const more = g.querySelector<HTMLButtonElement>(".cdMore")!;
    expect(more.textContent).toBe(`${SEARCH_AT + 2 - FIRST} more`);
    act(() => more.click());
    expect(rowsOf("Resources")).toHaveLength(SEARCH_AT + 2);
    const q = g.querySelector<HTMLInputElement>(".cdSearch")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(q, "f7");
      q.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(rowsOf("Resources")).toEqual(["f7.md"]);
  });

  it("no search at eight or fewer", () => {
    given(opened(SEARCH_AT));
    act(() => root.render(<ChatDetails skey={MAIN} />));
    expect(group("Resources")!.querySelector(".cdSearch")).toBeNull();
  });

  it("a remove takes it off the list and leaves Removed · Undo in its place; Undo puts it back", async () => {
    given(opened(3));
    act(() => root.render(<ChatDetails skey={MAIN} />));
    act(() => group("Resources")!.querySelector<HTMLButtonElement>('[aria-label="Remove f1.md from this list"]')!.click());
    await flush();
    expect(openedOf(MAIN).map((o) => o.name)).toEqual(["f2.md", "f0.md"]);
    expect(gw.map((o) => o.name)).toEqual(["f0.md", "f2.md"]);
    expect(rowsOf("Resources")).toEqual(["f2.md", "Removed · f1.md", "f0.md"]); // the rows below did not move
    act(() => [...group("Resources")!.querySelectorAll<HTMLButtonElement>(".cdAct")].find((b) => b.textContent === "Undo")!.click());
    await flush();
    expect(rowsOf("Resources")).toEqual(["f2.md", "f1.md", "f0.md"]);
  });

  it("another chat's are not this one's", () => {
    given(opened(2, "hz/dun/other"));
    act(() => root.render(<ChatDetails skey={MAIN} />));
    expect(rowsOf("Resources")).toEqual([]);
  });
});

describe("what needs you comes first", () => {
  it("the chat's proposal is the first group, Review at the right, and the button carries the wait dot", () => {
    setPlansForTest("hz", { asks: [proposal] });
    act(() => root.render(tile()));
    expect(button().querySelector(".detailsDot")).toBeTruthy();
    expect(button().getAttribute("aria-label")).toBe("This chat's details: 1 need you");
    act(() => button().click());
    const groups = [...host.querySelectorAll(".cdGroup")].map((g) => g.getAttribute("aria-label"));
    expect(groups[0]).toBe("Needs you");
    const row = group("Needs you")!.querySelector(".cdRow")!;
    expect(row.querySelector(".cdText")!.textContent).toBe("Post the note to #team");
    expect(row.lastElementChild!.textContent).toBe("Review"); // the act at the right
    // Review opens the proposal as its tab, as the side bar's Needs you does; opened from here, it is a resource of the chat now.
    act(() => (row.lastElementChild as HTMLButtonElement).click());
    expect(Object.values(store.get().wins)).toContainEqual(expect.objectContaining({ kind: "artifact", of: MAIN, ask: "pa1" }));
    expect(rowsOf("Resources")).toEqual(["the post"]);
  });

  it("nothing waiting: no dot, no Needs you group", () => {
    act(() => root.render(tile()));
    expect(button().querySelector(".detailsDot")).toBeNull();
    act(() => button().click());
    expect(group("Needs you")).toBeNull();
  });

  it("lists the jobs it started, each opening its window, and not as a resource", async () => {
    act(() => root.render(<ChatDetails skey={MAIN} />));
    expect(rowsOf("Sub-agents and jobs")).toEqual(["make build"]);
    act(() => group("Sub-agents and jobs")!.querySelector<HTMLButtonElement>(".cdOpen")!.click());
    await flush();
    expect(Object.values(store.get().wins)).toContainEqual(expect.objectContaining({ kind: "tool", call: "job:main:14" }));
    expect(openedOf(MAIN)).toEqual([]);
  });
});

describe("the phone", () => {
  it("the details button is the title bar's far right; it opens a drawer from the right, closed by the scrim and by Esc", () => {
    seed(true);
    act(() => root.render(<Phone />));
    const head = host.querySelector(".pHead")!;
    expect(head.lastElementChild!.classList.contains("detailsBtn")).toBe(true);
    expect(head.querySelector('[aria-label^="Windows"]')).toBeNull(); // the count moved into the menu
    act(() => button().click());
    expect(host.querySelector('.pDetails[role="dialog"] .chatDetails')).toBeTruthy();
    // No class of the phone's own root in it: ".phone" is position: fixed, full width, and drew the drawer over the whole screen.
    expect(host.querySelector(".pDetails .phone")).toBeNull();
    act(() => host.querySelector<HTMLElement>(".pScrim")!.click());
    expect(host.querySelector(".pDetails")).toBeNull();
    act(() => button().click());
    act(() => void document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(host.querySelector(".pDetails")).toBeNull();
  });

  it("opening a resource from the drawer closes it, the resource the one screen", async () => {
    seed(true);
    given(opened(1));
    act(() => root.render(<Phone />));
    act(() => button().click());
    act(() => host.querySelector<HTMLButtonElement>(".pDetails .cdOpen")!.click());
    await flush();
    expect(host.querySelector(".pDetails")).toBeNull();
    expect(store.get().wins[focusedOf(store.get().layout) ?? ""]).toMatchObject({ kind: "artifact", path: "/w/site/f0.md" });
  });

  it("the menu holds Windows · N, which opens the open windows", () => {
    seed(true);
    act(() => root.render(<Phone />));
    act(() => host.querySelector<HTMLButtonElement>(".pMenu")!.click());
    const w = host.querySelector<HTMLButtonElement>(".pDrawer .navWindows")!;
    expect(w.getAttribute("aria-label")).toBe("Windows: 1");
    act(() => w.click());
    expect(host.querySelector(".pDrawer:not(.leaving)")).toBeNull();
    expect(host.querySelector('[role="dialog"][aria-label="Open windows"]')).toBeTruthy();
  });

  it("the report control is not floating over the chat: it is in the details' options", () => {
    seed(true);
    act(() => root.render(<Phone />));
    expect(host.querySelector(".reportFab")).toBeNull();
    act(() => button().click());
    expect([...host.querySelectorAll(".pDetails .cdOpt")].map((b) => b.textContent)).toContain("Report a bug");
  });

  it("says the chat's folder in full, its host after it (the side bar's row cuts it)", () => {
    seed(true);
    act(() => root.render(<Phone />));
    act(() => button().click());
    expect(host.querySelector(".pDetails .cdFolder")!.textContent).toBe("/w/site @ hz");
  });
});
