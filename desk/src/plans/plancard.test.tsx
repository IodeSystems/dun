// @vitest-environment happy-dom
// The plan as one card in the chat (docs/asks.md "The plan is one card in
// the chat"; docs/graphs/plan-card.yaml increment 2): at the call that made
// the plan; condensed, its head and the nodes that wait on the person with
// their asks' cards under them; expanded, every open node with its state
// word and its worker folded; done and dropped one count line. A
// sub-agent is never a row of its own.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type PlanEntry } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { applyTo, resetModels } from "../model/store";
import { chatRec, planRec } from "../model/testrecs";
import { resetPlansForTest, setPlansForTest } from "./plans";
import { resetChatAsksForTest, toCard } from "./ChatAsks";
import { resetPlanCardForTest } from "./PlanCard";
import { planHead, rowsOfEntries } from "./plancard";
import { SessionTile } from "../tiles/SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const H = "hz";
const upd = (u: object) => ({ method: "session/update", params: { sessionId: "s1", update: u } });
const said = (text: string, id: string) => upd({ sessionUpdate: "agent_message_chunk", messageId: id, content: { type: "text", text } });
const entries: PlanEntry[] = [
  { content: "Check the README", status: "completed" },
  { content: "Add the changelog line", status: "in_progress" },
  { content: "Waiting on you: Pick the version number", status: "pending", priority: "high", _meta: { dun: { status: "blocked", waitingOn: "you", step: "3" } } },
];
const session = (plan: PlanEntry[]) => {
  const s = applyNotes(
    newSession("s1", "dun", "/w/greet", H),
    [
      said("Before the plan.", "m.1"),
      upd({ sessionUpdate: "tool_call", toolCallId: "t1", title: "dunctl plan import", kind: "execute", status: "pending", rawInput: { command: "dunctl plan import - <<'EOF'" } }),
      upd({ sessionUpdate: "tool_call_update", toolCallId: "t1", status: "completed", rawOutput: { exitCode: 0 } }),
      said("After the plan.", "m.2"),
    ],
    0,
  );
  return { ...s, plan };
};
const stepAsk = { id: "pa_3", session: "s1", agent: "dun", sessionId: "s1", cwd: "/w/greet", step: "3", stepTitle: "Pick the version number", goal: "", kind: "choose", question: "Which version should Friday's release be?", options: [{ label: "v1.1.0" }, { label: "v2.0.0" }], at: "2026-12-21T10:01:00Z" };

let el: HTMLDivElement;
let root: Root;
const put = (s: ReturnType<typeof session>) => store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [s.key]: s }, wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
const draw = (key: string) => act(() => root.render(<SessionTile skey={key} />));
const card = () => el.querySelector<HTMLElement>(".planCard");
const nodes = () => [...(card()?.querySelectorAll(":scope > .planNodes > .planNode") ?? [])].map((n) => n.querySelector(".planNodeHead")!.textContent);

beforeEach(() => {
  resetModels();
  resetPlansForTest();
  resetChatAsksForTest();
  resetPlanCardForTest();
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("the plan's rows", () => {
  it("say each node's state in words, the entries' text without its prefix", () => {
    const r = rowsOfEntries([...entries, { content: "Blocked on CI: Ship it", status: "pending", _meta: { dun: { status: "blocked", waitingOn: "CI" } } }, { content: "Write it", status: "pending" }], "s1");
    expect(r.rows.map((x) => `${x.title}: ${x.word}`)).toEqual(["Check the README: done", "Add the changelog line: working", "Pick the version number: waiting on you", "Ship it: waiting on CI", "Write it: to do"]);
    expect(planHead(r.rows)).toEqual({ count: "Plan: 1 of 5", open: "1 waiting on you, 1 working, 1 waiting on others, 1 to do", closed: "1 done" });
  });
});

describe("the plan card in the chat", () => {
  it("sits after the call that made the plan; condensed, the node on you with its ask's card under it, drawn there only", () => {
    const s = session(entries);
    put(s);
    setPlansForTest(H, { asks: [stepAsk] as any });
    draw(s.key);
    const kids = [...el.querySelector(".log")!.children];
    const at = (f: (c: Element) => boolean) => kids.findIndex(f);
    const c = at((k) => k.classList.contains("planCard"));
    expect(at((k) => k.textContent === "After the plan.")).toBeLessThan(c); // column-reverse: the newer first
    expect(c).toBeLessThan(at((k) => k.textContent === "Before the plan."));
    expect(card()!.querySelector(".planHead")!.textContent).toBe("Plan: 1 of 3 · 1 waiting on you, 1 workingExpand");
    expect(nodes()).toEqual(["Pick the version numberwaiting on you"]);
    expect(card()!.querySelector(".planNode .askLine.waiting")!.textContent).toBe("Asked you: Which version should Friday's release be?Answer");
    expect(el.querySelectorAll(".askLine.waiting:not(.planHead)")).toHaveLength(1); // not again at its own anchor
    expect(toCard(s.key)).toBe(true); // the title bar's jump finds it in the card
  });

  it("expanded: every open node; done ones in one quiet count line that opens them", () => {
    const s = session(entries);
    put(s);
    draw(s.key);
    act(() => card()!.querySelector<HTMLButtonElement>(".planToggle")!.click());
    expect(nodes()).toEqual(["Add the changelog lineworking", "Pick the version numberwaiting on you"]);
    const closed = card()!.querySelector<HTMLButtonElement>(".planClosedGo")!;
    expect(closed.textContent).toBe("1 done");
    act(() => closed.click());
    expect(card()!.querySelector(".planClosed .planNode")!.textContent).toBe("Check the READMEdone");
  });

  it("from the host's model: a worker is folded under its node, show work opens its chat; no sub-agent row; dropped in the count line", () => {
    const s = session([]);
    put(s);
    applyTo(H, {
      epoch: "e1",
      seq: 1,
      snapshot: true,
      records: [
        chatRec("s1", "/w/greet", { title: "Friday's release", plan: "plan:s1", ask: { state: "working", tree: ["s1", "s1.1"] } }),
        planRec("s1", "/w/greet", [
          { id: "1", title: "Check the README and go.mod", status: "doing", owner: "child 1" },
          { id: "2", title: "Post to the team", status: "dropped", reason: "not needed" },
          { id: "3", title: "Tag it", status: "done" },
        ]),
        chatRec("s1.1", "/w/greet", { title: "Check the README and go.mod", parent: { id: "s1" }, light: { run: "working" } }),
      ],
    });
    draw(s.key);
    act(() => card()!.querySelector<HTMLButtonElement>(".planToggle")!.click());
    expect(card()!.querySelector(".planHead")!.textContent).toBe("Plan: 1 of 2 · 1 workingCollapse");
    expect(nodes()).toEqual(["Check the README and go.modworking"]);
    expect(card()!.querySelector(".planWorker")!.textContent).toBe("worked by sub-agent 1 · show work");
    expect(card()!.querySelector(".planClosedGo")!.textContent).toBe("1 done, 1 dropped");
    expect(el.textContent).not.toContain("sub-agents:");
    act(() => card()!.querySelector<HTMLButtonElement>(".planWorker button")!.click());
    const wins = Object.values(store.get().wins).filter((w) => w.kind === "session") as any[];
    expect(wins.map((w) => w.sessionId)).toContain("s1.1");
  });

  it("no plan, no card", () => {
    const s = session([]);
    put(s);
    draw(s.key);
    expect(card()).toBeNull();
  });
});
