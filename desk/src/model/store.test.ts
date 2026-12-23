// @vitest-environment happy-dom
// The hosts' models in the desk (model/store.ts, model/asks.ts; docs/model.md
// "The desk's store").
import { describe, expect, it } from "vitest";
import { asksFromModels } from "./asks";
import { applyAnswer, type Answer, type HostModel, type Rec } from "./store";
import { pendingRows, type Fresh } from "../asks/data";
import type { Context } from "../asks/model";
import { sessionKey } from "../hosts";
import { traceAsks, type TraceRow } from "./trace";

const H = "laptop";
const greet: Context = { host: H, path: "/home/sam/greet", title: "greet" };
const you = { kind: "person", id: "you" };
const agent = (id: string) => ({ kind: "agent", id });

const chat = (id: string, version: number, ask: any, x: any = {}): Rec => ({
  id,
  type: "chat",
  version,
  owner: you,
  by: agent(id),
  at: "2026-12-23T10:00:00Z",
  body: { title: "Fix the login", cwd: greet.path, agent: "dun", light: { run: "idle" }, ask: { tree: [id], ...ask }, updated: "2026-12-23T10:00:0" + version + "Z", ...x },
});

const question = (id: string, session: string): Rec => ({
  id: "q:" + id,
  type: "artifact",
  kind: "question",
  version: 1,
  owner: agent(session),
  by: agent(session),
  at: "2026-12-23T10:00:00Z",
  body: { title: "Which cookie scope?", size: "direction", state: "open", asking: { chat: session }, ask: { id, session, step: "1", kind: "choose", question: "Which cookie scope?", options: [{ label: "host" }, { label: "domain" }] } },
});

const put = (seq: number, r: Rec) => ({ seq, put: r });

/** Applies answers in order, as the store does, and the state each leaves the ask in. */
function play(answers: Answer[]): { model: HostModel | undefined; states: string[]; snapshots: number } {
  let m: HostModel | undefined;
  const states: string[] = [];
  let snapshots = 0;
  for (const a of answers) {
    const r = applyAnswer(m, a);
    m = r.model;
    if (r.snapshot) snapshots++;
    const [ask] = m ? asksFromModels([greet], { [H]: m }) : [];
    if (ask) states.push(ask.state);
  }
  return { model: m, states, snapshots };
}

describe("the store", () => {
  it("applies a snapshot, then the deltas in order, and skips a stale one", () => {
    const { model, snapshots } = play([
      { epoch: "e1", seq: 2, snapshot: true, records: [chat("s1", 1, { state: "working" })] },
      { epoch: "e1", seq: 4, deltas: [put(3, chat("s1", 2, { state: "working", signal: "Step 1 of 2 · Read" })), { seq: 4, gone: "nothing" }] },
      { epoch: "e1", seq: 3, deltas: [put(3, chat("s1", 9, { state: "done" }))] }, // stale: seq 3 is applied
    ]);
    expect(snapshots).toBe(0);
    expect(model!.seq).toBe(4);
    expect(model!.recs.get("s1")!.version).toBe(2);
    expect(model!.recs.get("s1")!.body.ask.signal).toBe("Step 1 of 2 · Read");
  });

  it("reads a snapshot on a gap, another epoch, a reset or another schema", () => {
    const m = applyAnswer(undefined, { epoch: "e1", seq: 1, snapshot: true, records: [chat("s1", 1, { state: "working" })] }).model!;
    const gap = applyAnswer(m, { epoch: "e1", seq: 5, deltas: [put(5, chat("s1", 3, { state: "done" }))] });
    expect(gap.snapshot).toBe(true);
    expect(gap.model!.recs.get("s1")!.version).toBe(1); // nothing past the gap applied
    expect(applyAnswer(m, { epoch: "e2", seq: 2, deltas: [put(2, chat("s1", 2, {}))] }).snapshot).toBe(true);
    expect(applyAnswer(m, { epoch: "e1", seq: 1, reset: true }).snapshot).toBe(true);
    expect(applyAnswer(m, { epoch: "e1", schema: 2, seq: 2, deltas: [put(2, chat("s1", 2, {}))] }).snapshot).toBe(true);
    expect(applyAnswer(undefined, { epoch: "e1", seq: 2, deltas: [put(2, chat("s1", 2, {}))] }).snapshot).toBe(true); // nothing to apply them to
  });

  it("keeps an ask in Working, then Needs you, across the deltas of a turn's end: never Done between", () => {
    // The host's changes as they come: the turn runs on its plan; the turn
    // ends and the plan's step asks (the chat's state and its needs in one
    // change, the question itself a change later); a push repeated.
    const { states } = play([
      { epoch: "e1", seq: 1, snapshot: true, records: [chat("s1", 1, { state: "working", signal: "Step 1 of 2 · Read" }, { light: { run: "working" } })] },
      { epoch: "e1", seq: 2, deltas: [put(2, chat("s1", 2, { state: "needs", need: "choose", needs: ["q:p1"], signal: "Step 1 of 2 · Read" }))] },
      { epoch: "e1", seq: 2, deltas: [put(2, chat("s1", 2, { state: "needs", need: "choose", needs: ["q:p1"] }))] },
      { epoch: "e1", seq: 3, deltas: [put(3, question("p1", "s1"))] },
    ]);
    expect(states).toEqual(["working", "needs", "needs", "needs"]);
  });

  it("draws the host's state, its need, and the question as the panes answer it", () => {
    const m = applyAnswer(undefined, { epoch: "e1", seq: 2, snapshot: true, records: [chat("s1", 1, { state: "needs", need: "choose", needs: ["q:p1"] }, { open_id: "acp-7" }), question("p1", "s1")] }).model!;
    const [a] = asksFromModels([greet], { [H]: m });
    expect(a.state).toBe("needs");
    expect(a.need).toBe("choose");
    expect(a.context).toEqual(greet);
    expect(a.root.open.sessionId).toBe("acp-7");
    expect(a.needs).toHaveLength(1);
    const n = a.needs[0];
    expect(n.kind === "ask" && n.ask.options.map((o) => o.label)).toEqual(["host", "domain"]);
    expect(n.kind === "ask" && n.ask.sessionId).toBe("acp-7"); // answered on the session the desk holds
  });
});

describe("a new ask's pending row", () => {
  it("keeps the time it was started: the rows do not reorder at each read", () => {
    const f: Fresh = { host: H, agent: "dun", sessionId: "n1", cwd: greet.path, at: "2026-12-23T09:00:00.000Z" };
    const sessions: any = { [sessionKey(H, "dun", "n1")]: { items: [{ kind: "user", text: "fix the login" }] } };
    const first = pendingRows([f], new Set(), sessions);
    expect(first).toHaveLength(1);
    expect(first[0].updated).toBe(f.at);
    expect(pendingRows([f], new Set(), sessions)[0].updated).toBe(f.at);
    expect(pendingRows([f], new Set([H + "\n" + "n1"]), sessions)).toHaveLength(0); // listed: no pending row
  });
});

describe("the Asks list's trace", () => {
  it("records an ask's state only when it changes", () => {
    const into: TraceRow[] = [];
    const seen = new Map<string, string>();
    traceAsks([{ key: "a", title: "A", state: "working" }], into, seen, 1);
    traceAsks([{ key: "a", title: "A", state: "working" }], into, seen, 2);
    traceAsks([{ key: "a", title: "A", state: "needs" }, { key: "b", title: "B", state: "done" }], into, seen, 3);
    traceAsks([{ key: "b", title: "B", state: "done" }], into, seen, 4);
    expect(into.map((r) => [r.t, r.key, r.state])).toEqual([
      [1, "a", "working"],
      [3, "a", "needs"],
      [3, "b", "done"],
      [4, "a", "gone"],
    ]);
  });
});
