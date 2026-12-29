// @vitest-environment happy-dom
// Discuss in an ask's full view (Carl 2026-12-29: "each node gets its own
// agent"; docs/asks.md "Closed asks"): one column, the node's own
// discussion below the document, open or closed. It goes through the
// asking session's _dun/discuss, keyed by the step and the ask; the root's
// chat gets nothing.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { PlansWin } from "./PlansWin";
import { resetPlansForTest, setPlansForTest } from "./plans";
import { closedLine } from "./ProposalEdits";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
let listed: object = {}; // GET /plans
globalThis.fetch = (async (url: string) => {
  if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 });
  if (String(url).endsWith("/plans")) return new Response(JSON.stringify(listed), { status: 200 });
  return new Response("", { status: 404 });
}) as any;
const list = (j: { plans: object[]; asks: object[]; closed?: object[] }) => {
  listed = j;
  setPlansForTest("hz", j);
};

let host: HTMLDivElement;
let root: Root;
let calls: [string, any][]; // every request to the agent
const plan = {
  session: "d1",
  agent: "dun",
  sessionId: "d1",
  cwd: "/w/site",
  goal: "Update PR 7",
  closed: 0,
  total: 1,
  spawnedBy: "",
  steps: [{ id: "18", title: "Push the branch", status: "blocked", blockedBy: "you", ask: "approve" }],
};
const push = (more: object = {}) => ({
  id: "pa80",
  session: "d1",
  agent: "dun",
  sessionId: "d1",
  cwd: "/w/site",
  step: "18",
  stepTitle: "Push the branch",
  goal: "Update PR 7",
  kind: "approve",
  question: "Push the branch to update PR 7?",
  use: "push the branch",
  artifacts: [{ label: "command", text: "git push origin pr-7" }],
  spawnedBy: "",
  ...more,
});

beforeEach(() => {
  calls = [];
  localStorage.clear();
  resetPlansForTest();
  const main = applyNotes(newSession("d1", "dun", "/w/site", "hz"), [], 0); // the asking session: loaded, not shown
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: { ...main, connected: true } }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false, pendingQ: {} });
  store.setConnForTest("hz", "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: (m: string, p: any) => {
      calls.push([m, p]);
      if (m === "_dun/discuss") return Promise.resolve(p.start ? { session: "d1-disc", started: true, said: !!p.say } : {});
      return new Promise(() => {}); // a child's session/load: not answered here
    },
    notify: () => {},
  } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});

const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => await Promise.resolve());
};
const button = (t: string) => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t);
const say = async (text: string) => {
  const box = host.querySelector<HTMLTextAreaElement>(".askFullTalk .composer textarea")!;
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, text);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
  act(() => void box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  await flush();
};
const discussCalls = () => calls.filter(([m]) => m === "_dun/discuss").map(([, p]) => p);
const toRoot = () => calls.filter(([m, p]) => (m === "session/prompt" || m === "_session/steering") && p.sessionId === "d1");

describe("Discuss in an ask's full view", () => {
  it("opens the node's own discussion below the document, through the asking session; nothing goes to its chat", async () => {
    list({ plans: [plan], asks: [push()] });
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa80" }} />));
    expect(host.querySelector(".askFullTalk")).toBeNull();
    act(() => button("Discuss")!.click());
    await flush();
    const talk = host.querySelector(".askFull .askFullBody > .askFullTalk")!;
    expect(talk).toBeTruthy(); // in the one column, under the document
    expect(talk.previousElementSibling!.className).toBe("askFullDoc"); // under the document; this step has no Context to fold
    expect(button("Discuss")).toBeUndefined(); // it is open
    expect(discussCalls()).toEqual([{ sessionId: "d1", step: "18", ask: "pa80", start: false }]); // looked up, none started
    await say("will it force-push?");
    expect(discussCalls().at(-1)).toEqual({ sessionId: "d1", step: "18", ask: "pa80", start: true, say: "will it force-push?" });
    expect(toRoot()).toEqual([]);
    expect(host.querySelector(".plFullBar .primary")!.textContent).toBe("Approve"); // the answer stays
  });

  it("quotes a passage selected in the document into the discussion's composer, on a desktop and a phone", async () => {
    for (const phone of [false, true]) {
      localStorage.clear();
      store.set({ phone });
      list({ plans: [plan], asks: [push({ id: "pa8" + (phone ? "p" : "d") })] });
      act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa8" + (phone ? "p" : "d") }} />));
      expect(host.querySelector(".askQuoteLine")).toBeNull(); // nothing selected
      const doc = host.querySelector(".askFullDoc")!;
      const text = [...doc.querySelectorAll("*")].map((e) => e.firstChild).find((n) => n?.nodeType === 3 && n.textContent!.includes("git push origin pr-7"))!;
      const r = document.createRange();
      r.setStart(text, text.textContent!.indexOf("git push"));
      r.setEnd(text, text.textContent!.indexOf("git push") + "git push origin pr-7".length);
      act(() => {
        window.getSelection()!.removeAllRanges();
        window.getSelection()!.addRange(r);
        document.dispatchEvent(new Event("selectionchange"));
      });
      const q = host.querySelector<HTMLButtonElement>(".askQuoteLine button")!;
      expect(q.textContent).toBe("Quote “git push origin pr-7”");
      act(() => q.click());
      await flush();
      expect(host.querySelector<HTMLTextAreaElement>(".askFullTalk .composer textarea")!.value).toBe("> git push origin pr-7\n\n");
      expect(host.querySelector(".askQuoteLine")).toBeNull();
      expect(toRoot()).toEqual([]);
    }
  });

  it("works on an answered proposal that ran and failed: its record under the question, the discussion asked for by the same step and ask", async () => {
    const rec = push({ status: "answered", answer: { by: "", at: "2026-12-29T14:02:00Z", words: "step 18: you approved proposal pa80 (push the branch): command" }, outcome: { status: "dropped", account: "push rejected: non-fast-forward" } });
    list({ plans: [{ ...plan, steps: [{ id: "18", title: "Push the branch", status: "dropped" }] }], asks: [], closed: [rec] });
    act(() => root.render(<PlansWin view={{ host: "hz", ask: "pa80" }} />));
    expect([...host.querySelectorAll(".plRecord p")].map((p) => p.textContent)).toEqual([
      "Answered by you · Tue 29 Dec, 14:02",
      "step 18: you approved proposal pa80 (push the branch): command",
      "Then: the step is dropped: push rejected: non-fast-forward",
    ]);
    act(() => button("Discuss")!.click());
    await flush();
    await say("rebase and push again?");
    expect(discussCalls().at(-1)).toEqual({ sessionId: "d1", step: "18", ask: "pa80", start: true, say: "rebase and push again?" });
    expect(toRoot()).toEqual([]);
  });

  it("a resource tab's one line for an answered proposal says the answer, not dropped", () => {
    expect(closedLine({ status: "answered", answer: { words: "step 18: you approved proposal pa80 (push the branch): command" } })).toBe("Answered: you approved proposal pa80 (push the branch): command");
  });
});
