// @vitest-environment happy-dom
// A sub-agent's light card in its parent's chat (docs/asks.md "Where an
// ask renders", increment d): one per sub-agent, its state in the side
// bar's words (nav/tree.ts AgentState), Open at the right opening its own
// chat; its asks are never copied up. With no model (an old host, the ask
// layer absent): the lines as before.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, applyNotes } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec } from "../model/testrecs";
import { resetPlansForTest, setPlansForTest } from "./plans";
import { resetChatAsksForTest } from "./ChatAsks";
import { SessionTile } from "../tiles/SessionTile";
import { toCard } from "./ChatAsks";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const H = "hz";
const main = applyNotes(newSession("s1", "dun", "/w/api", H), [], 0);
let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetModels();
  resetPlansForTest();
  resetChatAsksForTest();
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

/** s1, an ask, with its sub-agents s1.2 (light given) and s1.3 (working). */
const model = (light: Record<string, any>) =>
  applyTo(H, {
    epoch: "e1",
    seq: 1,
    snapshot: true,
    records: [
      chatRec("s1", "/w/api", { title: "Fix the login bug in api", ask: { state: "working", tree: ["s1", "s1.2", "s1.3"] } }),
      chatRec("s1.2", "/w/api", { title: "Write the tests", parent: { id: "s1" }, light }),
      chatRec("s1.3", "/w/api", { title: "Trim the password", parent: { id: "s1" }, light: { run: "working" } }),
    ],
  });
const proposal = { id: "p1", session: "s1.2", agent: "dun", sessionId: "s1.2", cwd: "/w/api", step: "2", stepTitle: "Merge", goal: "", kind: "approve", question: "Approve PR #41 for merge", use: "merge", artifacts: [{ label: "PR #41", link: "https://example.com/pr/41" }], at: "2026-12-21T10:01:00Z" };
const lines = () => [...el.querySelectorAll(".askLine")].map((l) => l.textContent).sort();
const draw = () => act(() => root.render(<SessionTile skey={main.key} />));

describe("a sub-agent's card in its parent's chat", () => {
  it("one per sub-agent, its state in the side bar's words, Open on the right; its proposal is not copied up", () => {
    model({ run: "asking" });
    setPlansForTest(H, { asks: [proposal] as any });
    draw();
    expect(lines()).toEqual(["Sub-agent 2: Write the tests · waiting on youOpen", "Sub-agent 3: Trim the password · workingOpen"]);
    expect(el.textContent).not.toContain("Approve PR #41"); // in its own chat
    const card = el.querySelector<HTMLElement>(".subCard.waiting")!;
    expect(card.lastElementChild!.textContent).toBe("Open");
    expect(el.querySelectorAll(".subCard.waiting")).toHaveLength(1); // only the one waiting on you is a stop of the title bar's jump
    expect(toCard(main.key)).toBe(true);
    expect(card.classList.contains("askLineMark")).toBe(true);
  });

  it("Open opens the sub-agent's own chat", () => {
    model({ run: "idle", outcome: "done" });
    draw();
    expect(lines()[0]).toBe("Sub-agent 2: Write the tests · doneOpen");
    const card = [...el.querySelectorAll(".subCard")].find((c) => c.textContent!.startsWith("Sub-agent 2"))!;
    act(() => card.querySelector<HTMLButtonElement>(".askLineAct")!.click());
    const wins = Object.values(store.get().wins).filter((w) => w.kind === "session") as any[];
    expect(wins.map((w) => w.sessionId)).toEqual(["s1.2"]);
  });

  it("its state follows the model: working, then stopped", () => {
    model({ run: "working" });
    draw();
    expect(lines()[0]).toBe("Sub-agent 2: Write the tests · workingOpen");
    act(() => model({ run: "stopped" }));
    expect(lines()[0]).toBe("Sub-agent 2: Write the tests · stoppedOpen");
  });

  it("no model (an old host): the sub-agent's item is a line, as before", () => {
    setPlansForTest(H, { asks: [proposal] as any });
    draw();
    expect(lines()).toEqual(["Sub-agent 2 proposed: Approve PR #41 for mergeReview"]);
  });

  it("is drawn under the call that started it, not where the chat first saw it", () => {
    const upd = (u: object) => ({ method: "session/update", params: { sessionId: "s1", update: u } });
    const said = (text: string, id: string) => upd({ sessionUpdate: "agent_message_chunk", messageId: id, content: { type: "text", text } });
    const s = applyNotes(
      newSession("s1", "dun", "/w/api", H),
      [
        said("Before it.", "m.1"),
        upd({ sessionUpdate: "tool_call", toolCallId: "t1", title: "dunctl agent run", kind: "execute", status: "pending", rawInput: { command: "dunctl agent run --step 2" } }),
        upd({ sessionUpdate: "tool_call_update", toolCallId: "t1", status: "completed", content: [{ type: "content", content: { type: "text", text: "Started child tests (s1.2) on step 2: a session of its own." } }], rawOutput: { exitCode: 0 } }),
        said("After it.", "m.2"),
        said("Later still.", "m.3"),
      ],
      0,
    );
    store.set((st) => ({ sessions: { ...st.sessions, [s.key]: s } }));
    model({ run: "working" });
    draw();
    const kids = [...el.querySelector(".log")!.children];
    const at = (f: (c: Element) => boolean) => kids.findIndex(f);
    const card = at((c) => c.textContent!.startsWith("Sub-agent 2"));
    const before = at((c) => c.textContent === "Before it.");
    const after = at((c) => c.textContent === "After it.");
    expect(card).toBeGreaterThan(-1);
    expect(after).toBeLessThan(card); // column-reverse: the newer first
    expect(card).toBeLessThan(before);
  });
});

