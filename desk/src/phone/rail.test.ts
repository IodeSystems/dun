import { describe, expect, it } from "vitest";
import type { PlanAsk } from "../plans/plans";
import { newSession } from "../session";
import { pipsOf, railStack, type RailAsk } from "./rail";

const planAsk = (o: Partial<RailAsk> & Pick<RailAsk, "id">): RailAsk => ({
  host: "hz",
  agent: "dun",
  sessionId: "s-plan",
  cwd: "/w/plan",
  question: "Proceed?",
  ...o,
});

describe("pipsOf", () => {
  it("one pip per live thing — ask, running job, finished verdict, log — grip last", () => {
    const askSession = {
      ...newSession("s-ask", "dun", "/w/ask", "hz"),
      ask: { method: "elicitation/create", params: { message: "Pick one" }, answer: () => {} },
    };
    const jobSession = {
      ...newSession("s-job", "dun", "/w/job", "hz"),
      jobs: [
        { id: 1, cmd: "make test", state: "running" as const, started: "2026-12-17T00:00:00Z", owner: "main" },
        { id: 2, cmd: "old job", state: "done" as const, started: "2026-12-17T00:00:00Z", owner: "main" },
      ],
    };
    const logSession = { ...newSession("s-log", "dun", "/w/log", "hz"), items: [{ kind: "agent" as const, text: "Done." }] };
    const st = {
      sessions: { [askSession.key]: askSession, [jobSession.key]: jobSession, [logSession.key]: logSession },
      answered: [planAsk({ id: "a-done", question: "Ship it?" })],
    };
    expect(pipsOf(st).map((p) => p.kind)).toEqual(["ask", "job", "verdict", "log"]);
    expect(pipsOf(st)).toHaveLength(4);
    const stack = railStack(st);
    expect(stack.map((p) => p.kind)).toEqual(["ask", "job", "verdict", "log", "grip"]);
    expect(stack.at(-1)).toEqual({ kind: "grip", key: "grip" });
  });

  it("returns the empty list when nothing is live — grip alone in the stack", () => {
    const idle = { ...newSession("s-idle", "dun", "/w/idle", "hz"), jobs: [{ id: 1, cmd: "old", state: "failed" as const, started: "2026-12-17T00:00:00Z", owner: "main" }] };
    expect(pipsOf({ sessions: { [idle.key]: idle } })).toEqual([]);
    expect(pipsOf({ sessions: {}, asks: [], answered: [] })).toEqual([]);
    expect(railStack({ sessions: {} })).toEqual([{ kind: "grip", key: "grip" }]);
  });

  it("a plan ask awaiting the person is an ask pip", () => {
    const pips = pipsOf({ sessions: {}, asks: [planAsk({ id: "a-1" })] });
    expect(pips.map((p) => p.kind)).toEqual(["ask"]);
    expect(pips[0]).toMatchObject({ askId: "a-1", host: "hz", title: "Proceed?" });
  });

  it("a live plan ask is its session's open ask, counted once", () => {
    const s = {
      ...newSession("s1", "dun", "/w", "hz"),
      ask: { method: "session/request_permission", params: { toolCall: { title: "Run make?" } }, answer: () => {} },
    };
    const pips = pipsOf({
      sessions: { [s.key]: s },
      asks: [planAsk({ id: "live:1", sessionId: "s1", live: { method: "session/request_permission", params: {} } as PlanAsk["live"] })],
    });
    expect(pips.map((p) => p.kind)).toEqual(["ask"]);
    expect(pips[0]).toMatchObject({ sessionKey: s.key, title: "Run make?" });
  });

  it("an ask in both asks and answered is one verdict pip, not an ask plus a verdict", () => {
    // plansNow() holds the same host/id in both lists between
    // markAnswered and the next host read; answered is the fact.
    const pips = pipsOf({
      sessions: {},
      asks: [planAsk({ id: "a-dup", question: "Ship it?" })],
      answered: [planAsk({ id: "a-dup", question: "Ship it?" })],
    });
    expect(pips).toHaveLength(1);
    expect(pips[0]).toMatchObject({ kind: "verdict", host: "hz", askId: "a-dup", title: "Ship it?" });
  });

  it("an ended session's log is gone, not a pip", () => {
    const s = { ...newSession("s-end", "dun", "/w", "hz"), ended: "closed", items: [{ kind: "agent" as const, text: "Bye." }] };
    expect(pipsOf({ sessions: { [s.key]: s } })).toEqual([]);
  });
});
