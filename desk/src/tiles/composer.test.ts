// The composer's row by icon (tiles/composer.ts; docs/dun-acp.md, "The
// composer's bar"): the three-digit numbers, the jobs' lines and the
// parse of dun's _meta.dun.jobs, which icons a session draws, the model's
// type-ahead, Stop for Send.

import { describe, expect, it } from "vitest";
import { applyUpdate, newSession, toJobs, toConfig, type Job } from "../session";
import { layoutConfig } from "../forms/settings";
import { asksFirst, composerIcons, dataLine, dataOf, doneWhen, modeOf, elapsed, endKind, filterChoices, jobDetail, jobLine, noZdr, planIcon, running, shortCost, sig3, usageNums, weightLabel, weightOf } from "./composer";

describe("sig3: tokens to three significant digits", () => {
  it.each([
    [0, "0"],
    [812, "812"],
    [999, "999"],
    [1000, "1k"],
    [1234, "1.23k"],
    [12_000, "12k"],
    [47_234, "47.2k"],
    [262_144, "262k"],
    [263_000, "263k"],
    [999_499, "999k"],
    [999_999, "1M"],
    [1_050_000, "1.05M"],
    [1_000_000, "1M"],
    [12_345_678, "12.3M"],
    [2_500_000_000, "2.5G"],
  ])("%d is %s", (n, s) => expect(sig3(n)).toBe(s));
});

describe("the cost", () => {
  it("has two decimals, more under a cent, ≈ for an estimate", () => {
    expect(shortCost({ amount: 0.3142, currency: "USD", estimate: false })).toBe("$0.31");
    expect(shortCost({ amount: 12.4, currency: "USD", estimate: false })).toBe("$12.40");
    expect(shortCost({ amount: 0.0042, currency: "USD", estimate: false })).toBe("$0.0042");
    expect(shortCost({ amount: 0.31, currency: "USD", estimate: true })).toBe("≈ $0.31");
  });
  it("comes with the whole percent and the tokens used", () => {
    const u = usageNums({ used: 47_234, size: 262_144, cost: { amount: 0.31, currency: "USD", estimate: false } });
    expect(u).toMatchObject({ pct: "18%", used: "47.2k", cost: "$0.31", level: "ok" });
    expect(u.title).toBe("Context 47.2k of 262k (18%) · $0.31 this session");
    expect(usageNums({ used: 199_000, size: 200_000 }).pct).toBe("100%");
    expect(usageNums({ used: 150_000, size: 200_000 }).level).toBe("warn");
    expect(usageNums({ used: 5, size: 0 }).pct).toBe("0%");
  });
});

describe("the jobs", () => {
  const t0 = Date.parse("2026-12-15T10:00:00Z");
  const jobs: Job[] = [
    { id: 1, cmd: "make e2e", state: "running", started: "2026-12-15T10:00:00Z", owner: "main", step: "step 4" },
    { id: 2, cmd: "pnpm build", state: "done", started: "2026-12-15T09:50:00Z", ended: "2026-12-15T09:50:12Z", exit: 0, owner: "child 2" },
    { id: 3, cmd: "go vet", state: "failed", started: "2026-12-15T09:55:00Z", ended: "2026-12-15T09:55:03Z", exit: 1, owner: "main" },
  ];
  it("say their time short", () => {
    expect([elapsed(0), elapsed(41_900), elapsed(4 * 60_000 + 5_000), elapsed(3600_000), elapsed(3900_000)]).toEqual(["0s", "41s", "4m", "1h", "1h 5m"]);
  });
  it("name only the running ones in the middle, one quiet line each", () => {
    expect(running(jobs).map((j) => j.id)).toEqual([1]);
    expect(running(undefined)).toEqual([]);
    expect(jobLine(jobs[0], t0 + 4 * 60_000)).toBe("make e2e · 4m");
  });
  it("list their time, owner, step and a failure's exit", () => {
    expect(jobDetail(jobs[0], t0 + 41_000)).toBe("41s · main · step 4");
    expect(jobDetail(jobs[1], t0)).toBe("12s · child 2");
    expect(jobDetail(jobs[2], t0)).toBe("3s · main · exit 1");
  });

  it("are read from session_info_update's _meta.dun.jobs, the whole list each time", () => {
    const info = (jobs?: unknown) => ({ sessionUpdate: "session_info_update", ...(jobs === undefined ? {} : { _meta: { dun: { jobs } } }) });
    let s = newSession("s", "dun", "/w", "box");
    expect(s.jobs).toBeUndefined();
    s = applyUpdate(s, info([{ id: 1, cmd: "make e2e", state: "running", started: "2026-12-15T10:00:00Z", owner: "main" }]));
    expect(s.jobs).toEqual([{ id: 1, cmd: "make e2e", state: "running", started: "2026-12-15T10:00:00Z", owner: "main" }]);
    // No key: no change.
    s = applyUpdate(s, { sessionUpdate: "session_info_update", title: "t" });
    expect(s.jobs?.length).toBe(1);
    // The full list replaces it.
    s = applyUpdate(s, info([{ id: 1, cmd: "make e2e", state: "done", started: "2026-12-15T10:00:00Z", ended: "2026-12-15T10:04:00Z", exit: 0, owner: "main" }]));
    expect(s.jobs).toEqual([{ id: 1, cmd: "make e2e", state: "done", started: "2026-12-15T10:00:00Z", ended: "2026-12-15T10:04:00Z", exit: 0, owner: "main" }]);
    // An empty array: none.
    s = applyUpdate(s, info([]));
    expect(s.jobs).toEqual([]);
  });
  it("leave out a job they cannot read, and keep the optional fields only when given", () => {
    const got = toJobs({
      _meta: {
        dun: {
          jobs: [
            { id: "1", cmd: "x", state: "running", started: "t", owner: "main" },
            { id: 2, cmd: "y", state: "lost", started: "t", owner: "main" },
            { id: 3, cmd: "z", state: "failed", started: "t", ended: "u", exit: 2, owner: "child 1", step: "lint" },
            null,
            { id: 4, cmd: "w", state: "running", started: "t" },
          ],
        },
      },
    });
    expect(got).toEqual([
      { id: 3, cmd: "z", state: "failed", started: "t", ended: "u", exit: 2, owner: "child 1", step: "lint" },
      { id: 4, cmd: "w", state: "running", started: "t", owner: "main" },
    ]);
    expect(toJobs({ _meta: { "dun/phases": {} } })).toBeUndefined();
  });
});

// dun's options as its bridge sends them (internal/acp/until.go and the
// model and thinking pickers).
const sel = (id: string, name: string, category: string, current: string, values: (string | [string, string, string?])[], meta?: object) => ({
  id,
  name,
  category,
  type: "select",
  currentValue: current,
  options: values.map((v) => (typeof v === "string" ? { value: v, name: v } : { value: v[0], name: v[1], description: v[2] })),
  ...(meta ? { _meta: meta } : {}),
});
const dunConfig = (mode = "goal", cap = "20", meta?: object) =>
  toConfig([
    sel("model", "Model", "model", "q35", [["q35", "local-qwen4-35b-a3b"], ["haiku", "claude-haiku-5-5"], ["sonnet", "claude-sonnet-5-5"]]),
    sel("effort", "Thinking", "thought_level", "medium", ["low", "medium", "high"]),
    sel("mode", "Run until", "mode", mode, ["off", "goal", "plan", "goal+plan"], meta),
    sel("turn_cap", "Turn cap", "_turn_cap", cap, ["off", "5", "10", "20", "50"]),
  ]);

describe("which icons the row draws", () => {
  const base = { config: [], modes: [], plan: [] };
  it("draws the computer, tool calls and MCP for an agent with nothing else behind them", () => {
    expect(composerIcons(base, false)).toEqual(["pc", "tools", "mcp"]);
  });
  it("puts tool calls and MCP in the computer on the phone", () => {
    expect(composerIcons(base, true)).toEqual(["pc"]);
  });
  it("draws everything for dun with a plan, a running job and usage", () => {
    const s = {
      config: dunConfig(),
      modes: [],
      plan: [{ content: "a", status: "completed" }, { content: "b", status: "pending" }],
      jobs: [{ id: 1, cmd: "make", state: "running", started: "t", owner: "main" } as Job],
      usage: { used: 1, size: 10 },
    };
    expect(composerIcons(s, false)).toEqual(["pc", "tools", "mcp", "jobs", "check", "weight", "plan", "usage"]);
    expect(composerIcons(s, true)).toEqual(["pc", "jobs", "check", "weight", "plan", "usage"]);
  });
  it("draws no jobs while none runs, no plan while it is empty", () => {
    const s = { config: [], modes: [], plan: [], jobs: [{ id: 1, cmd: "make", state: "done", started: "t", owner: "main" } as Job] };
    expect(composerIcons(s, false)).toEqual(["pc", "tools", "mcp"]);
  });
  it("draws the mode for an agent's own modes, beside dun's done when; the weight for a model alone", () => {
    expect(composerIcons({ ...base, modes: [{ id: "ask", name: "Ask" }] }, false)).toEqual(["pc", "tools", "mcp", "mode"]);
    expect(composerIcons({ ...base, config: dunConfig(), modes: [{ id: "research", name: "Research" }], mode: "research" }, false)).toEqual(["pc", "tools", "mcp", "mode", "check", "weight"]);
    const m = toConfig([sel("model", "Model", "model", "a", ["a", "b"])]);
    expect(composerIcons({ ...base, config: m }, false)).toEqual(["pc", "tools", "mcp", "weight"]);
  });
});

describe("what the icons say", () => {
  it("mode: the current one's name, its description in the tooltip; none without modes", () => {
    const ms = [
      { id: "research", name: "Research", description: "finding out" },
      { id: "execute", name: "Execute" },
    ];
    expect(modeOf(ms, "research")).toEqual({ name: "Research", label: "Mode: Research — finding out" });
    expect(modeOf(ms, "execute")).toEqual({ name: "Execute", label: "Mode: Execute" });
    expect(modeOf([], "x")).toBeNull();
  });
  it("done when: Run until and the cap, the cap's turns as its count", () => {
    const d = doneWhen(layoutConfig(dunConfig()))!;
    expect(d.on).toBe(true);
    expect(d.count).toBe("20");
    expect(d.label).toBe("Done when: Run until goal · 20 turns");
    const off = doneWhen(layoutConfig(dunConfig("off", "off")))!;
    expect(off.on).toBe(false);
    expect(off.count).toBeUndefined();
    expect(off.label).toBe("Done when: Run until off · Turn cap off");
    // A cap with Run until off still runs that many turns: it is on.
    expect(doneWhen(layoutConfig(dunConfig("off", "5")))).toMatchObject({ on: true, count: "5" });
    expect(doneWhen(layoutConfig([]))).toBeNull();
  });
  it("done when: a goal waiting for the next message", () => {
    const d = doneWhen(layoutConfig(dunConfig("goal", "off", { dun: { goalPending: true } })))!;
    expect(d.pending).toBe(true);
    expect(d.label).toContain("the goal is the next message");
  });
  it("weight: the model and thinking's values", () => {
    const w = weightOf(layoutConfig(dunConfig()))!;
    expect(w.label).toBe("Model and thinking: local-qwen4-35b-a3b · medium");
    expect(w.models.map((o) => o.id)).toEqual(["model"]);
    expect(w.levels.map((o) => o.id)).toEqual(["effort"]);
    expect(weightOf(layoutConfig([]))).toBeNull();
  });
  it("weight: what answered the last turn, when it is not the model asked for", () => {
    const w = weightOf(layoutConfig(dunConfig()))!;
    expect(weightLabel(w, { used: 1, size: 2, answeredBy: "qwen-big" })).toBe("Model and thinking: local-qwen4-35b-a3b · medium · answered by qwen-big");
    expect(weightLabel(w, { used: 1, size: 2 })).toBe(w.label);
    expect(weightLabel(w)).toBe(w.label);
  });
  it("plan: done of total, and whether the agent asks", () => {
    const plan = [
      { content: "a", status: "completed" },
      { content: "b", status: "in_progress" },
      { content: "c", status: "pending" },
    ];
    expect(planIcon(plan, false)).toEqual({ count: "1/3", label: "Plan: 1 of 3 done" });
    expect(planIcon(plan, true)?.label).toBe("Plan: 1 of 3 done, the agent asks you");
    expect(planIcon([], true)).toBeNull();
  });
});

describe("the model's type-ahead", () => {
  const cs = [
    { value: "a", name: "claude-sonnet-5-5", group: "Anthropic" },
    { value: "b", name: "claude-haiku-5-5", group: "Anthropic" },
    { value: "c", name: "local-qwen4-35b-a3b", group: "Local" },
    { value: "d", name: "gpt-x" },
  ];
  it("keeps every choice for nothing typed", () => expect(filterChoices(cs, "  ")).toEqual(cs));
  it("matches any part of the name, any case", () => {
    expect(filterChoices(cs, "SON").map((c) => c.value)).toEqual(["a"]);
    expect(filterChoices(cs, "5-5").map((c) => c.value)).toEqual(["a", "b"]);
    expect(filterChoices(cs, "35b").map((c) => c.value)).toEqual(["c"]);
  });
  it("matches the group too", () => {
    expect(filterChoices(cs, "anthr").map((c) => c.value)).toEqual(["a", "b"]);
    expect(filterChoices(cs, "loc").map((c) => c.value)).toEqual(["c"]);
  });
  it("finds nothing for what no name or group holds", () => expect(filterChoices(cs, "zzz")).toEqual([]));
});

describe("Stop and Send", () => {
  it("Stop stands where Send is while a turn runs and nothing is typed", () => {
    expect(endKind(true, false)).toBe("stop");
    expect(endKind(true, true)).toBe("send"); // typed: Send queues
    expect(endKind(false, false)).toBe("send");
    expect(endKind(false, true)).toBe("send");
  });
});

describe("zero data retention marks", () => {
  const model = (data?: string) => toConfig([{ id: "model", name: "Model", category: "model", type: "select", currentValue: "a", _meta: data ? { dun: { data } } : undefined, options: [{ value: "a", name: "a" }] }]);
  it("reads a choice's no-ZDR mark and its question", () => {
    expect(noZdr({ value: "x", name: "x", meta: { dun: { noZdr: "no ZDR", warn: "x can't honour zero data retention: p may keep this session's data" } } })).toEqual({
      mark: "no ZDR",
      warn: "x can't honour zero data retention: p may keep this session's data",
      blessed: false,
    });
    const b = { value: "x", name: "x", meta: { dun: { noZdr: "no ZDR · blessed", blessed: true, warn: "w" } } };
    expect(noZdr(b)).toEqual({ mark: "no ZDR · blessed", warn: "w", blessed: true });
    expect(asksFirst(b)).toBeNull(); // blessed: used unasked
    expect(asksFirst({ value: "y", name: "y", meta: { dun: { noZdr: "no ZDR" } } })).not.toBeNull();
    expect(noZdr({ value: "x", name: "x", meta: { dun: { noZdr: "no ZDR" } } })!.warn).toBe("x can't honour zero data retention");
    expect(noZdr({ value: "x", name: "x" })).toBeNull();
  });
  it("reads the session's data state off the model option", () => {
    expect(dataOf(model("zdr"))).toBe("zdr");
    expect(dataOf(model("off"))).toBe("off");
    expect(dataOf(model())).toBeUndefined();
    expect(weightOf(layoutConfig(model("off")))!.label).toBe("Model and thinking: a · no ZDR");
    expect(weightOf(layoutConfig(model("off")))!.data).toBe("off");
    expect(weightOf(layoutConfig(model("zdr")))!.label).toBe("Model and thinking: a");
  });
  it("says the Data line", () => {
    expect(dataLine("zdr", "m")).toBe("Data: zero retention");
    expect(dataLine("off", "m")).toBe("Data: not zero retention, on m (your choice)");
    expect(dataLine("off", "m", true)).toBe("Data: not zero retention, on m (blessed)");
    // A blessed model in use: the weight still marks it off (the dot), and says it was blessed.
    const blessed = toConfig([{ id: "model", name: "Model", category: "model", type: "select", currentValue: "a", _meta: { dun: { data: "off", blessed: true } }, options: [{ value: "a", name: "a" }] }]);
    const w = weightOf(layoutConfig(blessed))!;
    expect([w.data, w.blessed, w.label]).toEqual(["off", true, "Model and thinking: a · no ZDR · blessed"]);
  });
});
