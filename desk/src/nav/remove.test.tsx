// @vitest-environment happy-dom
// Removing sessions from the side bar (SessRows.tsx, store.releaseSessions;
// docs/dun-acp.md "Removing sessions from the side bar"): the × and the
// menu's Remove from list let go of a session without ending it (its
// gateway is told _dunacp/session/leave and keeps the log, so Previous
// sessions has it), asking first while it works (a choice list: Remove
// first, Cancel last and muted); Close… and Delete… in the menu (close.test.tsx
// has Close… itself); Remove N and its Undo; the menu by right-click,
// Shift+F10 and the Menu key; the swipe on touch.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { navModel, type NavSession } from "./model";
import { getUi, SessMenu, SessRow, setUi, useUi } from "./SessRows";
import { setSnippetMode } from "./snippet";
import { favorites, setFavoritesForTest } from "./favorites";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
// The host's list asked again after a removal (recent.ts): no gateway here.
globalThis.fetch = async () => new Response("", { status: 404 });

// A gateway connection that answers and remembers what it was asked.
let asked: [string, any][] = [];
let emptyAnswer: any = { closed: false, kept: "it has messages" };
const fake = {
  state: "open" as const,
  request: async (method: string, params: any) => {
    asked.push([method, params]);
    if (method === "_dunacp/session/close_empty") return emptyAnswer;
    return {};
  },
};

const chunk = (id: string, sessionUpdate: string, text: string) => ({ method: "session/update", params: { sessionId: id, update: { sessionUpdate, content: { type: "text", text } } } });
// Asked "fix the build", the agent answered "on it": the row is named by the
// ask and its line is the answer (a line that only echoes the ask is not shown).
function used(id: string, cwd: string, extra: Partial<Session> = {}): Session {
  return { ...applyNotes(newSession(id, "fake", cwd, "box"), [chunk(id, "user_message_chunk", "fix the build"), chunk(id, "agent_message_chunk", "on it")], 0), ...extra };
}

function desk() {
  const a = used("s1", "/w/alpha", { title: "Alpha" });
  const b = used("s2", "/w/beta", { working: true });
  const c = used("s3", "/w/gamma");
  const d = used("s4", "/w/delta", { ended: "the agent exited" });
  const wa: store.Win = { id: "wa", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s1", cwd: "/w/alpha" };
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [a.key]: a, [b.key]: b, [c.key]: c, [d.key]: d }, wins: { wa }, layout: wm.open(wm.empty, "wa"), phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
}
const keys = () => Object.keys(store.get().sessions).map((k) => k.split("/")[2]);
const flush = () => act(async () => {});

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  asked = [];
  emptyAnswer = { closed: false, kept: "it has messages" };
  store.setConnForTest("box", "fake", fake);
  desk();
  setUi({ ask: null, swiped: null, menu: null });
  setFavoritesForTest([]);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

describe("removing a session from the list (the store)", () => {
  it("drops it and its window, tells its gateway it lets go, and keeps the log (no session/close)", async () => {
    const r = store.releaseSessions(["box/fake/s1"]);
    await flush();
    expect(keys()).toEqual(["s2", "s3", "s4"]);
    expect(store.get().wins.wa).toBeUndefined();
    expect(wm.leafOf(store.get().layout, "wa")).toBeFalsy();
    expect(asked).toEqual([["_dunacp/session/leave", { sessionId: "s1" }]]);
    expect(r?.hadWin).toEqual(["box/fake/s1"]);
    expect(store.get().toast).toMatch(/^Removed “Alpha” from the list\. All sessions… has it\.$/);
    expect(store.get().toastAction?.label).toBe("Undo");
  });

  it("Undo brings it back where it was in the list, with its window; one with a window is reattached, the others when opened", async () => {
    store.releaseSessions(["box/fake/s1", "box/fake/s3"]);
    await flush();
    expect(keys()).toEqual(["s2", "s4"]);
    expect(store.get().toast).toBe("Removed 2 sessions from the list. All sessions… has them.");
    asked = [];
    store.runToastAction();
    await flush();
    expect(keys()).toEqual(["s1", "s2", "s3", "s4"]);
    expect(asked.map(([m, p]) => [m, p.sessionId])).toEqual([["session/load", "s1"]]);
    expect(store.get().sessions["box/fake/s3"].detached).toBe(true); // attached when a window shows it (store.ts "Attaching")
    expect(store.get().toast).toBeUndefined();
    const w = Object.values(store.get().wins).find((x) => x.kind === "session" && x.sessionId === "s1");
    expect(w && wm.leafOf(store.get().layout, w.id)).toBeTruthy();
  });

  it("one with nothing in it goes as closing its last window would: deleted, and Undo leaves it gone", async () => {
    const e = newSession("s9", "fake", "/w/empty", "box");
    store.set((st) => ({ sessions: { ...st.sessions, [e.key]: e } }));
    emptyAnswer = { closed: true, deleted: true, removed: ["s9.jsonl"] };
    store.releaseSessions([e.key]);
    await flush();
    expect(asked).toEqual([["_dunacp/session/close_empty", { sessionId: "s9" }]]);
    store.runToastAction();
    await flush();
    expect(keys()).not.toContain("s9");
  });

  it("an ended one is only forgotten by the desk: nothing to tell its gateway", async () => {
    store.releaseSessions(["box/fake/s4"]);
    await flush();
    expect(asked).toEqual([]);
    expect(keys()).toEqual(["s1", "s2", "s3"]);
  });

  it("removing several, Undo puts them all back", async () => {
    store.releaseSessions(["box/fake/s3", "box/fake/s4"]);
    await flush();
    expect(keys()).toEqual(["s1", "s2"]);
    store.runToastAction();
    await flush();
    expect(keys()).toEqual(["s1", "s2", "s3", "s4"]);
  });
});

// ---- the rows

function Rows({ onOpen = () => {} }: { onOpen?: (n: NavSession) => void }) {
  const st = store.useStore((s) => s);
  const ui = useUi();
  const m = navModel(st);
  return (
    <ul>
      {m.sessions.map((n) => (
        <SessRow key={n.key} n={n} onOpen={() => onOpen(n)} ask={ui.ask} />
      ))}
      <SessMenu sessions={m.sessions} onOpen={onOpen} />
    </ul>
  );
}

const row = (id: string) => host.querySelector<HTMLElement>(`li[data-skey="box/fake/${id}"]`)!;
const rowBtn = (id: string) => row(id).querySelector<HTMLButtonElement>(".navSess")!;
const more = (id: string) => row(id).querySelector<HTMLButtonElement>('.navActs button[aria-haspopup="menu"]')!;
const menu = () => document.querySelector<HTMLElement>('[role="menu"]');
const items = () => [...(menu()?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])].map((e) => e.textContent);
const key = (el: Element, k: string, shift = false) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, shiftKey: shift, bubbles: true })));
const click = (el: Element) => act(() => (el as HTMLElement).click());

describe("a row shows signals only", () => {
  it("its status icon, its title, its cost at the right; under it its state, its last message, and its folder at the right", () => {
    act(() => root.render(<Rows />));
    expect(rowBtn("s3").querySelector(".navLabel")!.textContent).toBe("fix build"); // no title: named by what it was asked
    expect(rowBtn("s1").querySelector(".navLabel")!.textContent).toBe("Alpha");
    expect(rowBtn("s1").querySelector(".navCtx")!.textContent).toBe("alpha"); // its folder: on its second line, not in its name
    expect(rowBtn("s1").querySelector(".navCtx")!.getAttribute("title")).toBe("/w/alpha @ box");
    expect(rowBtn("s3").querySelector(".navState")!.textContent).toBe("idle");
    expect(rowBtn("s3").querySelector(".navSnip")!.textContent).toBe("on it");
    expect(rowBtn("s2").querySelector(".navLine2")!.textContent).toBe("runningon itbeta");
    expect([...rowBtn("s2").children].map((e) => e.getAttribute("class"))).toEqual(["navSt working", "navName", "navCost", "navLine2"]); // the icon first, in the chevron's column
    expect([...rowBtn("s2").querySelector(".navLine2")!.children].map((e) => e.getAttribute("class"))).toEqual(["navState working", "navSnip", "navCtx"]); // the state first, what it last did, the folder last
    expect(rowBtn("s3").querySelector(".navSt")!.getAttribute("class")).toBe("navSt your-turn");
    expect(rowBtn("s3").className).toContain("quiet");
    expect(rowBtn("s3").querySelector(".navSub, svg.ident, .navSpin, .navWait, .navDot")).toBeNull(); // no agent · path line, no identicon, no badge
    expect(rowBtn("s3").getAttribute("aria-label")).toBe("gamma · fake @ box · closed, your turn");
    expect(rowBtn("s3").querySelector(".navCost")!.textContent).toBe(""); // no cost known
    const k = "box/fake/s3";
    act(() => store.set((st) => ({ sessions: { ...st.sessions, [k]: { ...st.sessions[k], usage: { used: 1, size: 2, cost: { amount: 0.4412, currency: "USD", estimate: true } } } } })));
    expect(rowBtn("s3").querySelector(".navCost")!.textContent).toBe("$0.44");
    expect(rowBtn("s3").getAttribute("aria-label")).toBe("gamma · fake @ box · closed, your turn · ≈ $0.4412 (estimated)");
  });

  it("has pin and ⋯ in the cost's place on hover or focus, both labelled; the pin pins it", async () => {
    let kept: unknown[] = []; // the gateway's favorites
    const was = globalThis.fetch;
    globalThis.fetch = (async (u: any, init?: RequestInit) => {
      if (!String(u).endsWith("/favorites")) return new Response("", { status: 404 });
      if (init?.method === "PUT") kept = JSON.parse(String(init.body)).favorites;
      return new Response(JSON.stringify({ favorites: kept }), { headers: { "Content-Type": "application/json" } });
    }) as typeof fetch;
    act(() => root.render(<Rows />));
    const acts = row("s3").querySelector(".navActs")!;
    expect([...acts.querySelectorAll("button")].map((b) => b.getAttribute("aria-label"))).toEqual(["Pin gamma", "gamma: more"]);
    click(more("s3"));
    expect(getUi().menu?.key).toBe("box/fake/s3");
    expect(items()).toEqual(["Open", "Pin", "Remove from list", "Rename…", "Close…", "Delete…"]);
    act(() => setUi({ menu: null }));
    click(acts.querySelector(".navPin")!);
    await flush();
    expect(favorites().map((f) => f.sessionId)).toEqual(["s3"]);
    expect(row("s3").querySelector(".navPin")!.getAttribute("aria-label")).toBe("Unpin gamma");
    click(row("s3").querySelector(".navPin")!);
    await flush();
    expect(favorites()).toEqual([]);
    globalThis.fetch = was;
  });

  it("shows what it last did after its state as the setting says: always (the default), while active, never; the state and folder always", () => {
    const snips = () => ["s1", "s2", "s3"].map((id) => rowBtn(id).querySelector(".navSnip")?.textContent ?? null);
    act(() => root.render(<Rows />));
    expect(snips()).toEqual(["on it", "on it", "on it"]);
    act(() => setSnippetMode("active"));
    expect(snips()).toEqual([null, "on it", null]); // s2 works; s1 and s3 are idle
    act(() => setSnippetMode("names"));
    expect(snips()).toEqual([null, null, null]);
    expect(rowBtn("s1").querySelector(".navLine2")!.textContent).toBe("idlealpha"); // its state and its folder still
    expect(localStorage.getItem("dun-acp.navSnippet")).toBe("names");
    act(() => setSnippetMode("always"));
    expect(localStorage.getItem("dun-acp.navSnippet")).toBeNull(); // the default is not stored
  });
});

describe("Remove from list and its question", () => {
  const removeVia = (id: string) => {
    click(more(id));
    click([...menu()!.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((e) => e.textContent === "Remove from list")!);
  };
  it("removes an idle row at once", async () => {
    act(() => root.render(<Rows />));
    removeVia("s3");
    await flush();
    expect(keys()).toEqual(["s1", "s2", "s4"]);
    expect(row("s3")).toBeNull();
  });

  it("asks first while a turn runs: Remove first, Cancel last and muted", async () => {
    act(() => root.render(<Rows />));
    removeVia("s2");
    const ask = row("s2").querySelector<HTMLElement>('[role="group"]')!;
    expect(ask.textContent).toContain("It is working. Remove it from the list? It keeps running on box");
    const opts = [...ask.querySelectorAll<HTMLElement>('[role="option"]')];
    expect(opts.map((b) => [b.querySelector(".chLabel")!.textContent, b.className])).toEqual([
      ["Remove", "chRow on"],
      ["Cancel", "chRow muted"],
    ]);
    expect(keys()).toContain("s2");
    click(opts[1]);
    expect(row("s2").querySelector('[role="group"]')).toBeNull();
    removeVia("s2");
    click(row("s2").querySelectorAll<HTMLElement>('[role="option"]')[0]);
    await flush();
    expect(keys()).not.toContain("s2");
    expect(asked).toEqual([["_dunacp/session/leave", { sessionId: "s2" }]]);
  });

  it("a click on the row still opens it", () => {
    const got: string[] = [];
    act(() => root.render(<Rows onOpen={(n) => got.push(n.s.id)} />));
    click(rowBtn("s3"));
    expect(got).toEqual(["s3"]);
  });
});

describe("the row's menu", () => {
  it("opens on a right-click with Open, Remove from list, Close…, Delete…", () => {
    act(() => root.render(<Rows />));
    act(() => void rowBtn("s3").dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })));
    expect(items()).toEqual(["Open", "Pin", "Remove from list", "Rename…", "Close…", "Delete…"]);
    expect(document.activeElement?.textContent).toBe("Open");
  });

  it("opens on Shift+F10 and the Menu key; arrows move, Esc closes and gives the row the focus back", () => {
    act(() => root.render(<Rows />));
    rowBtn("s1").focus();
    key(rowBtn("s1"), "F10", true);
    expect(items()).toEqual(["Show", "Pin", "Remove from list", "Rename…", "Close…", "Delete…"]); // s1 has a window
    key(document.activeElement!, "ArrowDown");
    expect(document.activeElement?.textContent).toBe("Pin");
    key(document.activeElement!, "End");
    expect(document.activeElement?.textContent).toBe("Delete…");
    key(document.activeElement!, "ArrowDown");
    expect(document.activeElement?.textContent).toBe("Open".replace("Open", "Show")); // wraps
    key(document.activeElement!, "Escape");
    expect(menu()).toBeNull();
    expect(document.activeElement).toBe(rowBtn("s1"));
    key(rowBtn("s1"), "ContextMenu");
    expect(menu()).not.toBeNull();
  });

  it("Remove from list removes; Delete… confirms (Delete first, Cancel last), says the agent's files stay, and deletes", async () => {
    act(() => root.render(<Rows />));
    act(() => void rowBtn("s3").dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 1, clientY: 1 })));
    click([...menu()!.querySelectorAll("button")].find((b) => b.textContent === "Delete…")!);
    expect(menu()).toBeNull();
    const ask = row("s3").querySelector<HTMLElement>('[role="group"]')!;
    expect(ask.getAttribute("aria-label")).toBe("Delete gamma?");
    expect(ask.textContent).toContain("The agent's own files (Claude Code's transcripts, dun's session files) stay.");
    const opts = [...ask.querySelectorAll<HTMLElement>('[role="option"]')];
    expect(opts.map((b) => b.querySelector(".chLabel")!.textContent)).toEqual(["Delete", "Cancel"]);
    key(ask.querySelector(".choices")!, "Escape");
    expect(row("s3").querySelector('[role="group"]')).toBeNull();
    expect(asked).toEqual([]);
    act(() => void rowBtn("s3").dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 1, clientY: 1 })));
    click([...menu()!.querySelectorAll("button")].find((b) => b.textContent === "Delete…")!);
    click(row("s3").querySelectorAll<HTMLElement>('[role="option"]')[0]);
    await flush();
    expect(asked).toEqual([["_dunacp/session/delete", { sessionId: "s3" }]]);
    expect(keys()).not.toContain("s3");

    act(() => void rowBtn("s4").dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 1, clientY: 1 })));
    click([...menu()!.querySelectorAll("button")].find((b) => b.textContent === "Remove from list")!);
    await flush();
    expect(keys()).toEqual(["s1", "s2"]);
  });
});

describe("the row's swipe", () => {
  const pe = (el: Element, type: string, x: number, y = 100) =>
    act(() => void el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, pointerType: "touch", pointerId: 7, clientX: x, clientY: y })));

  it("left shows Remove and removes nothing; Remove removes it", async () => {
    act(() => root.render(<Rows />));
    const b = rowBtn("s3");
    pe(b, "pointerdown", 200);
    pe(b, "pointermove", 190);
    pe(b, "pointermove", 140);
    pe(b, "pointerup", 140);
    expect(getUi().swiped).toBe("box/fake/s3");
    expect(row("s3").className).toContain("swiped");
    expect(keys()).toContain("s3");
    const act_ = row("s3").querySelector<HTMLButtonElement>(".navSwipeAct")!;
    expect(act_.textContent).toBe("Remove");
    pe(act_, "pointerdown", 330); // a tap on it
    pe(act_, "pointerup", 330);
    click(act_);
    await flush();
    expect(keys()).not.toContain("s3");
  });

  it("a very long swipe still only shows the button", () => {
    act(() => root.render(<Rows />));
    const b = rowBtn("s3");
    pe(b, "pointerdown", 380);
    pe(b, "pointermove", 360);
    pe(b, "pointermove", 0);
    pe(b, "pointerup", 0);
    expect(getUi().swiped).toBe("box/fake/s3");
    expect(keys()).toContain("s3");
  });

  it("only one row is open; a tap elsewhere or a swipe back closes it", () => {
    act(() => root.render(<Rows />));
    for (const id of ["s3", "s4"]) {
      pe(rowBtn(id), "pointerdown", 200);
      pe(rowBtn(id), "pointermove", 140);
      pe(rowBtn(id), "pointerup", 140);
    }
    expect(getUi().swiped).toBe("box/fake/s4");
    act(() => void document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    expect(getUi().swiped).toBeNull();
    pe(rowBtn("s4"), "pointerdown", 200);
    pe(rowBtn("s4"), "pointermove", 140);
    pe(rowBtn("s4"), "pointerup", 140);
    pe(rowBtn("s4"), "pointerdown", 140);
    pe(rowBtn("s4"), "pointermove", 160);
    pe(rowBtn("s4"), "pointermove", 210);
    pe(rowBtn("s4"), "pointerup", 210);
    expect(getUi().swiped).toBeNull();
  });

  it("a vertical move is a scroll, and a rightward swipe on a closed row is the drawer's", () => {
    let parentMoves = 0;
    act(() =>
      root.render(
        <div onPointerMove={() => parentMoves++}>
          <Rows />
        </div>,
      ),
    );
    const b = rowBtn("s3");
    pe(b, "pointerdown", 200, 100);
    pe(b, "pointermove", 195, 130);
    pe(b, "pointerup", 195, 130);
    expect(getUi().swiped).toBeNull();
    parentMoves = 0;
    pe(b, "pointerdown", 100);
    pe(b, "pointermove", 150);
    pe(b, "pointerup", 150);
    expect(getUi().swiped).toBeNull();
    expect(parentMoves).toBe(1); // the drawer saw it
    parentMoves = 0;
    pe(b, "pointerdown", 200);
    pe(b, "pointermove", 150);
    expect(parentMoves).toBe(0); // the row's: the drawer does not close
    pe(b, "pointerup", 150);
  });
});

describe("a finished plan's row", () => {
  it("has the done icon and a quiet name, from its state, not its status", () => {
    const k = "box/fake/s3";
    store.set((st) => ({ sessions: { ...st.sessions, [k]: { ...st.sessions[k], plan: [{ content: "a", status: "completed" }] } } }));
    act(() => root.render(<Rows />));
    expect(rowBtn("s3").querySelector(".navSt")!.getAttribute("class")).toBe("navSt done");
    expect(rowBtn("s3").className).toContain("quiet");
    expect(rowBtn("s3").getAttribute("aria-label")).toBe("gamma · fake @ box · closed, done");
    expect(rowBtn("s1").querySelector(".navSt")!.getAttribute("class")).toBe("navSt your-turn");
  });
});

describe("renaming a session from its menu", () => {
  it("makes its name a field: Enter renames it on its host, Esc leaves it as it was", async () => {
    const posted: any[] = [];
    const was = globalThis.fetch;
    globalThis.fetch = (async (u: any, init?: RequestInit) => {
      if (String(u).includes("sessions/rename")) {
        posted.push(JSON.parse(String(init?.body)));
        return new Response('{"title":"x"}', { status: 200 });
      }
      return new Response("", { status: 404 });
    }) as typeof fetch;
    try {
      act(() => root.render(<Rows />));
      click(more("s3"));
      click([...menu()!.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((e) => e.textContent === "Rename…")!);
      const field = () => row("s3").querySelector<HTMLInputElement>('input[aria-label="Rename gamma"]');
      expect(field()).not.toBeNull();
      expect(field()!.value).toBe("gamma");
      key(field()!, "Escape");
      expect(field()).toBeNull();
      expect(posted).toEqual([]);

      click(more("s3"));
      click([...menu()!.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((e) => e.textContent === "Rename…")!);
      act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field()!, "  Gamma work ");
        field()!.dispatchEvent(new Event("input", { bubbles: true }));
      });
      key(field()!, "Enter");
      await flush();
      expect(posted).toEqual([{ agent: "fake", sessionId: "s3", title: "Gamma work" }]);
      expect(field()).toBeNull();
    } finally {
      globalThis.fetch = was;
    }
  });
});
