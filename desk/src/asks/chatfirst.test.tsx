// @vitest-environment happy-dom
// The Asks view, chat first (Carl 2026-12-22: "there is NO chat view that
// I can tell", "I haven't found a way to interact with the llm. Even
// clicking discuss", "let's go back to what WORKS. chat with a context").
// Every way into an ask ends at a focused composer that sends and gets a
// reply: the ask opened (its own chat), and Discuss on a step, on a
// proposal and on an artifact (that discussion's chat in the same pane,
// "‹ <ask>" back). The discussion is looked up only once its owner's
// session is loaded: looked up before, "no discussions" was the answer
// and the owner's chat stood in for it (the phone's Discuss sent to the
// ask's chat). An artifact the person adds is kept on the gateway.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { toAsk, toPlan } from "../plans/plans";
import type { Logged } from "../recent";
import { AddRef } from "../refs/RefLink";
import { applyNotes, newSession } from "../session";
import { dragWidth } from "../Splitter";
import * as store from "../store";
import * as wm from "../wm";
import { AskPanel } from "./AskPane";
import { AskMain } from "./AsksView";
import { addArtifact, addedSection, go, routeNow } from "./data";
import { asksOf, type Ask, type Context } from "./model";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const H = "hz";
const greet: Context = { host: H, path: "/w/greet", title: "greet" };
let reqs: [string, any][];
let host: HTMLDivElement;
let root: Root;
let puts: any[];

const row = (sessionId: string, x: Partial<Logged> = {}): Logged => ({ host: H, agent: "dun", sessionId, cwd: greet.path, updated: "2026-12-22T10:00:00Z", size: 1, live: true, ...x });

/** An ask "Ship" on session sid: a step with a file, a proposal waiting on it. */
function shipOn(sid: string): Ask {
  const p = toPlan(H, { agent: "dun", sessionId: sid, session: sid, cwd: greet.path, goal: "", closed: 0, total: 1, asks: 1, steps: [{ id: "1", title: "Add the line", status: "doing", files: ["README.md"] }] })!;
  const prop = toAsk(H, { id: "p1", session: sid, agent: "dun", sessionId: sid, cwd: greet.path, step: "1", kind: "approve", question: "Add 'ship it'?", artifacts: [{ text: "ship it", name: "README.md" }] })!;
  return asksOf({ contexts: [greet], logged: [row(sid, { title: "Ship" })], plans: [p], asks: [prop], yours: [] })[0];
}

beforeEach(() => {
  reqs = [];
  puts = [];
  let agents = 1;
  const main = applyNotes(newSession("d7", "dun", greet.path, H), [], 0);
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  const known: Record<string, number> = {};
  store.setConnForTest(H, "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: async (m: string, p: any) => {
      reqs.push([m, p]);
      if (m === "_dun/discuss") {
        if (!known[p.step] && p.start) known[p.step] = ++agents;
        return { agent: known[p.step] ?? 0, started: false };
      }
      if (m === "session/prompt") {
        const said = p.prompt.map((b: any) => b.text).join("");
        store.handleNotifyForTest(H, "dun", "session/update", { sessionId: p.sessionId, update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: `You said “${said}”.` } } });
        return { stopReason: "end_turn" };
      }
      return {};
    },
    notify: () => {},
  } as any);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (String(url).endsWith("/pinned") && init?.method === "PUT") puts.push(JSON.parse(String(init.body)));
      return new Response(JSON.stringify({ pinned: puts.at(-1)?.pinned ?? [] }), { status: 200 });
    }),
  );
  go({ ask: "", open: "", discuss: "", sheet: false, fresh: "" });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest(H, "dun", null);
  vi.unstubAllGlobals();
});

const settle = () => act(async () => new Promise((r) => setTimeout(r, 0)));
const button = (name: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === name);
const focused = () => document.activeElement as HTMLTextAreaElement | null;

/** Types words into the focused composer and presses Enter. */
async function sendFromFocus(words: string) {
  const box = focused()!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, words);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  await settle();
}

/** The ask's main pane and its panel, as the laptop draws them side by side. */
function Both({ a }: { a: Ask }) {
  return (
    <>
      <AskMain a={a} panel onPanel={() => {}} />
      <AskPanel a={a} />
    </>
  );
}

describe("an ask, opened", () => {
  it("is its own chat, the session window's, with the composer focused; a message sent gets its reply", async () => {
    const a = shipOn("d7");
    go({ ask: a.key });
    await act(async () => root.render(<AskMain a={a} />));
    await settle();
    expect(focused()?.id).toBe(`p-${H}/dun/d7`); // the root session's composer, focused
    await sendFromFocus("What happens next?");
    expect(reqs.some(([m, p]) => m === "session/prompt" && p.sessionId === "d7")).toBe(true);
    expect(host.textContent).toContain("You said “What happens next?”.");
    expect(host.querySelector(".asksPlan, .asksItems")).toBeNull(); // no scraped list in its place
  });
  // The trial approve-proposal: the chat asked for an approval and showed no Approve.
  it("holds what waits on the person over the chat, Approve on the right", async () => {
    const a = shipOn("d7");
    go({ ask: a.key });
    await act(async () => root.render(<AskMain a={a} />));
    await settle();
    const bar = host.querySelector("[aria-label='Needs you']")!;
    expect(bar.textContent).toContain("Needs you");
    const names = [...bar.querySelectorAll("button")].map((b) => b.textContent?.trim());
    expect(names.at(-1)).toBe("Approve");
    expect(focused()?.id).toBe(`p-${H}/dun/d7`); // the composer keeps the focus
  });

  // Carl 2026-12-22: "No way to start a new context or chat with one?" An
  // item opened sits beside the chat on a laptop; the chat stays, and talks.
  it("keeps its chat with an item open beside it (the laptop's): the composer there sends to the ask's agent", async () => {
    const a = shipOn("d7");
    go({ ask: a.key, open: "item:file:/w/greet/README.md" });
    await act(async () => root.render(<AskMain a={a} beside panel onPanel={() => {}} />));
    await settle();
    expect(host.querySelector(".asksOpenItem")).toBeNull(); // the item is the panel's, not in the chat's place
    expect(button("‹ Ship")).toBeUndefined();
    expect(focused()?.id).toBe(`p-${H}/dun/d7`);
    await sendFromFocus("And after that?");
    expect(reqs.some(([m, p]) => m === "session/prompt" && p.sessionId === "d7")).toBe(true);
    expect(host.textContent).toContain("You said “And after that?”.");
    expect(button("Hide plan")).toBeTruthy(); // its toggle closes the item
  });

  for (const [what, line] of [
    ["a step", "Add the line"],
    ["a proposal", "README.md · needs you"],
    ["an artifact", "README.md · wrote"],
  ] as const) {
    it(`Discuss on ${what} opens that discussion's chat in the same pane, its composer focused and answering; ‹ Ship goes back`, async () => {
      const a = shipOn("d7");
      go({ ask: a.key });
      await act(async () => root.render(<Both a={a} />));
      await settle();
      const li = [...host.querySelectorAll(".asksLine")].find((l) => l.querySelector(".asksLineText")?.textContent === line)!;
      expect(li).toBeTruthy();
      await act(async () => [...li.querySelectorAll("button")].find((b) => b.textContent === "Discuss")!.click());
      await settle();
      await settle();
      expect(routeNow().discuss).not.toBe("");
      const box = focused()!;
      expect(box.id).toMatch(new RegExp(`^p-${H}/dun/d7\\.\\d+$`)); // the discussion's own session, not the ask's
      await sendFromFocus("Why this?");
      expect(reqs.some(([m, p]) => m === "session/prompt" && p.sessionId === box.id.split("/").pop())).toBe(true);
      expect(host.textContent).toContain("You said “Why this?”.");
      await act(async () => button("‹ Ship")!.click());
      await settle();
      expect(routeNow().discuss).toBe("");
      expect(focused()?.id).toBe(`p-${H}/dun/d7`); // back at the ask's chat, ready to type
    });
  }

  it("looks its discussion up once the owner's session is loaded, not before (the owner's chat stood in for it)", async () => {
    const a = shipOn("d9"); // its session not loaded yet
    go({ ask: a.key, discuss: "step:1" });
    await act(async () => root.render(<AskMain a={a} />));
    await settle();
    await settle();
    const looked = reqs.filter(([m]) => m === "_dun/discuss").map(([, p]) => [p.sessionId, p.step, p.start]);
    expect(looked).toEqual([
      ["d9", "1", false],
      ["d9", "1", true], // Discuss was pressed: started
    ]);
    expect(focused()?.id).toMatch(new RegExp(`^p-${H}/dun/d9\\.\\d+$`));
  });

  it("on a phone: ‹ All asks back to the list, and the head opens the plan and artifacts", async () => {
    store.set({ phone: true });
    const a = shipOn("d7");
    go({ ask: a.key });
    let sheet = false;
    await act(async () => root.render(<AskMain a={a} onPanel={() => (sheet = true)} />));
    await settle();
    expect(focused()?.id).toBe(`p-${H}/dun/d7`);
    await act(async () => button("Plan & artifacts ›")!.click());
    expect(sheet).toBe(true);
    await act(async () => button("‹ All asks")!.click());
    expect(routeNow().ask).toBe("");
    store.set({ phone: false });
  });
});

describe("+ artifacts", () => {
  it("adds a file the chat named to the ask's artifacts, kept on the gateway (the pins: state, not config)", async () => {
    const a = shipOn("d7");
    await addArtifact(a, "/w/greet/docs/notes.md");
    expect(puts.at(-1).pinned).toEqual([expect.objectContaining({ section: addedSection(a), key: "/w/greet/docs/notes.md", host: H })]);
    expect(addedSection(a)).toBe(`ask-artifacts:${H}/d7`);
    const added: string[] = [];
    await act(async () => root.render(<AddRef adder={{ add: (r) => added.push(r), has: () => false }} refPath="/w/greet/x.md" />));
    await act(async () => button("+ artifacts")!.click());
    expect(added).toEqual(["/w/greet/x.md"]);
    await act(async () => root.render(<AddRef adder={{ add: () => {}, has: () => true }} refPath="/w/greet/x.md" />));
    expect(host.textContent).toBe(" · in artifacts");
  });
});

describe("a column's edge", () => {
  it("drags within its bounds and folds under half its least width", () => {
    expect(dragWidth(200, 50, 140, 400)).toBe(250);
    expect(dragWidth(200, 400, 140, 400)).toBe(400);
    expect(dragWidth(200, -100, 140, 400)).toBe(140);
    expect(dragWidth(200, -140, 140, 400)).toBeNull(); // 60 < 70: folded
  });
});
