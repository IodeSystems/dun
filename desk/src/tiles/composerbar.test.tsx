// @vitest-environment happy-dom
// The composer's row by icon, drawn (tiles/Composer.tsx, SessionTile.tsx;
// docs/dun-acp.md, "The composer's bar"): the icons a session has and
// what they say, nothing open by itself, the phone's computer menu with
// tool calls and MCP in it, Stop in Send's place while a turn runs, and
// the model picked by typing.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession, toConfig, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "./SessionTile";
import { configRow } from "../forms/Settings";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
let sent: [string, any][];
beforeEach(() => {
  localStorage.clear();
  sent = [];
  store.setConnForTest("box", "dun", { state: "open", request: async (m: string, p: any) => (sent.push([m, p]), {}) as any });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "dun", null);
});

const sel = (id: string, name: string, category: string, current: string, values: [string, string, string?][]) => ({
  id,
  name,
  category,
  type: "select",
  currentValue: current,
  // ACP's groups: { name, options } for a choice with a group.
  options: values.map(([value, name, group]) => (group ? { name: group, options: [{ value, name }] } : { value, name })),
});
const dun = () =>
  toConfig([
    sel("model", "Model", "model", "q35", [
      ["q35", "local-qwen4-35b-a3b", "Local"],
      ["haiku", "claude-haiku-5-5", "Anthropic"],
      ["sonnet", "claude-sonnet-5-5", "Anthropic"],
    ]),
    sel("effort", "Thinking", "thought_level", "medium", [
      ["low", "low"],
      ["medium", "medium"],
      ["high", "high"],
    ]),
    sel("mode", "Run until", "mode", "goal", [
      ["off", "off"],
      ["goal", "goal"],
    ]),
    sel("turn_cap", "Turn cap", "_turn_cap", "20", [
      ["off", "off"],
      ["20", "20"],
    ]),
  ]);

function show(over: Partial<Session> = {}, phone = false) {
  const s = { ...applyNotes(newSession("s1", "dun", "/w/dun", "box"), [], 0), ...over };
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  act(() => root.render(<SessionTile skey={s.key} />));
  return s.key;
}

const bar = () => host.querySelector<HTMLElement>(".cBar")!;
const labels = () => [...bar().querySelectorAll<HTMLElement>("[aria-label]")].map((e) => e.getAttribute("aria-label")!);
const byLabel = (start: string) => [...bar().querySelectorAll<HTMLElement>("[aria-label]")].find((e) => e.getAttribute("aria-label")!.startsWith(start));
const keyOn = (el: Element, k: string) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true })));
const typeIn = (el: HTMLInputElement | HTMLTextAreaElement, v: string) =>
  act(() => {
    const proto = el instanceof HTMLInputElement ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, v);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });

const full: Partial<Session> = {
  config: dun(),
  plan: [
    { content: "write the test", status: "completed" },
    { content: "make it pass", status: "in_progress" },
  ],
  usage: { used: 47_234, size: 262_144, cost: { amount: 0.31, currency: "USD", estimate: false } },
  jobs: [{ id: 1, cmd: "make e2e", state: "running", started: new Date(Date.now() - 4 * 60_000).toISOString(), owner: "main" }],
};

describe("the row by icon", () => {
  it("draws dun's icons, each saying its value, with nothing open", () => {
    show(full);
    expect(byLabel("This computer: files, terminal in /w/dun")).toBeTruthy();
    expect(byLabel("Tool calls")).toBeTruthy();
    expect(byLabel("Servers and rules")).toBeTruthy();
    expect(byLabel("Background jobs: 1 running: make e2e · 4m")).toBeTruthy();
    expect(byLabel("Done when: Run until goal · 20 turns")!.textContent).toBe("20");
    expect(byLabel("Model and thinking: local-qwen4-35b-a3b · medium")).toBeTruthy();
    const plan = byLabel("Plan: 1 of 2 done")!;
    expect(plan.textContent).toBe("1/2");
    expect(plan.querySelector(".cDot")).toBeNull(); // nothing waits on the person
    const u = bar().querySelector<HTMLElement>(".cUsage")!;
    // The spend is the window's, from the host (usage/spend.test.tsx); this
    // host answers none, so no figure stands in for it: not the session's
    // lifetime cost.
    expect(u.textContent).toBe("47.2k");
    expect(u.title).toBe("Context 47.2k of 262k");
    expect(host.querySelector('[role="dialog"], [role="menu"]')).toBeNull();
    expect(byLabel("Send")).toBeTruthy();
  });

  it("draws only what has something behind it for an agent with no settings", () => {
    show();
    const ls = labels();
    expect(ls.some((l) => l.startsWith("This computer"))).toBe(true);
    expect(ls.some((l) => l.startsWith("Done when") || l.startsWith("Model") || l.startsWith("Plan") || l.startsWith("Background"))).toBe(false);
    expect(bar().querySelector(".cUsage")).toBeNull();
  });

  it("marks the plan with a dot when the agent asks", () => {
    show({ ...full, ask: { method: "session/request_permission", params: { toolCall: { title: "Run rm" }, options: [] }, answer: () => {} } });
    expect(byLabel("Plan: 1 of 2 done, the agent asks you")!.querySelector(".cDot")).toBeTruthy();
  });

  it("opens the computer's menu with files and a terminal, and on the phone tool calls and MCP", () => {
    show(full, true);
    expect(byLabel("Tool calls")).toBeUndefined();
    expect(byLabel("Servers and rules")).toBeUndefined();
    act(() => byLabel("This computer")!.click());
    const menu = host.querySelector<HTMLElement>('[role="menu"][aria-label="This computer"]')!;
    const rows = [...menu.querySelectorAll("button")].map((b) => b.textContent);
    expect(rows).toEqual(["Files/w/dun", "Terminalnew, in /w/dun", "Tool calls: grouped›", "MCP servers & rules"]);
    // The phone's jobs are a count.
    expect(byLabel("Background jobs")!.textContent).toBe("◐ 1");
  });

  it("opens the done-when menu with Run until's choices and the cap a step in", () => {
    show(full);
    act(() => byLabel("Done when")!.click());
    const menu = host.querySelector<HTMLElement>('[role="menu"][aria-label="Done when"]')!;
    const on = [...menu.querySelectorAll('[aria-checked="true"]')].map((b) => b.textContent);
    expect(on).toEqual(["●goal"]);
    expect(menu.querySelector('[aria-label="Turn cap: 20"]')).toBeTruthy();
    keyOn(document.activeElement!, "Escape");
    expect(host.querySelector('[role="menu"]')).toBeNull();
  });
});

describe("Stop and Send", () => {
  it("shows Stop, not Send, while a turn runs; typing brings Send back to queue", () => {
    show({ ...full, working: true });
    expect(byLabel("Stop")).toBeTruthy();
    expect(byLabel("Send")).toBeUndefined();
    expect(byLabel("Queue")).toBeUndefined();
    typeIn(host.querySelector("textarea")!, "and then this");
    expect(byLabel("Stop")).toBeUndefined();
    expect(byLabel("Queue")).toBeTruthy();
  });
  it("shows Send alone while idle", () => {
    show(full);
    expect(byLabel("Stop")).toBeUndefined();
    expect(byLabel("Send")).toBeTruthy();
  });
});

const tab = (name: string) => [...host.querySelectorAll<HTMLElement>('[role="dialog"] [role="tab"]')].find((t) => t.textContent === name)!;
const panelOf = (t: HTMLElement) => host.querySelector<HTMLElement>("#" + t.getAttribute("aria-controls"))!;

// The weight's two tabs (docs/dun-acp.md "The weight"): one scroll each.
describe("the weight's tabs", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());
  it("opens on Model, the search focused and the settings hidden", () => {
    show(full);
    act(() => byLabel("Model and thinking")!.click());
    expect([...host.querySelectorAll('[role="tablist"] [role="tab"]')].map((t) => [t.textContent, t.getAttribute("aria-selected")])).toEqual([
      ["Model", "true"],
      ["Settings", "false"],
    ]);
    expect(panelOf(tab("Model")).hidden).toBe(false);
    expect(panelOf(tab("Model")).contains(document.activeElement)).toBe(true);
    expect((document.activeElement as HTMLElement).getAttribute("role")).toBe("combobox");
    const settings = panelOf(tab("Settings"));
    expect(settings.hidden).toBe(true);
    expect(settings.querySelector('[role="radiogroup"][aria-label="Thinking"]')).toBeTruthy();
  });
  it("shows the settings on a click, and opens on Model again", () => {
    show(full);
    act(() => byLabel("Model and thinking")!.click());
    act(() => tab("Settings").click());
    expect(tab("Settings").getAttribute("aria-selected")).toBe("true");
    expect(panelOf(tab("Settings")).hidden).toBe(false);
    expect(panelOf(tab("Model")).hidden).toBe(true);
    keyOn(document.activeElement!, "Escape");
    expect(host.querySelector('[role="dialog"]')).toBeNull();
    act(() => byLabel("Model and thinking")!.click());
    expect(tab("Model").getAttribute("aria-selected")).toBe("true"); // the tab is per open
  });
  it("moves between the tabs with ← →, Home and End", () => {
    show(full);
    act(() => byLabel("Model and thinking")!.click());
    act(() => tab("Model").focus());
    expect([tab("Model").tabIndex, tab("Settings").tabIndex]).toEqual([0, -1]);
    keyOn(tab("Model"), "ArrowRight");
    expect(document.activeElement).toBe(tab("Settings"));
    expect(panelOf(tab("Settings")).hidden).toBe(false);
    keyOn(tab("Settings"), "ArrowRight");
    expect(document.activeElement).toBe(tab("Model"));
    keyOn(tab("Model"), "ArrowLeft");
    expect(document.activeElement).toBe(tab("Settings"));
    keyOn(tab("Settings"), "Home");
    expect(tab("Model").getAttribute("aria-selected")).toBe("true");
    keyOn(tab("Model"), "End");
    expect(tab("Settings").getAttribute("aria-selected")).toBe("true");
  });
});

describe("the model's type-ahead", () => {
  it("filters as typed, moves with ↓, picks with Enter, closes with Esc", async () => {
    show(full);
    act(() => byLabel("Model and thinking")!.click());
    const input = host.querySelector<HTMLInputElement>('[role="dialog"] input[role="combobox"]')!;
    expect(document.activeElement).toBe(input);
    const opts = () => [...host.querySelectorAll('[role="option"]')].map((o) => o.querySelector(".cModelName")!.textContent);
    expect(opts()).toEqual(["local-qwen4-35b-a3b", "claude-haiku-5-5", "claude-sonnet-5-5"]);
    typeIn(input, "anthropic");
    expect(opts()).toEqual(["claude-haiku-5-5", "claude-sonnet-5-5"]);
    keyOn(input, "ArrowDown");
    expect(host.querySelector('[role="option"][aria-selected="true"]')!.textContent).toContain("sonnet");
    keyOn(input, "Enter");
    await act(async () => {});
    expect(sent).toContainEqual(["session/set_config_option", { sessionId: "s1", configId: "model", value: "sonnet" }]);
    keyOn(input, "Escape");
    expect(host.querySelector('[role="dialog"]')).toBeNull();
  });
  it("lists the thinking choices on the Settings tab", () => {
    show(full);
    act(() => byLabel("Model and thinking")!.click());
    act(() => tab("Settings").click());
    const g = host.querySelector<HTMLElement>('[role="radiogroup"][aria-label="Thinking"]')!;
    expect([...g.querySelectorAll('[role="radio"]')].map((b) => [b.textContent, b.getAttribute("aria-checked")])).toEqual([
      ["low", "false"],
      ["medium", "true"],
      ["high", "false"],
    ]);
  });
});

// Zero data retention (docs/dun-acp.md "The data policy"): dun marks the
// models that cannot honour it; picking one asks first, and the session
// running without it shows on the weight icon and in the Data line.
const zdrModel = (data: "zdr" | "off", current = "q35") =>
  toConfig([
    {
      id: "model",
      name: "Model",
      category: "model",
      type: "select",
      currentValue: current,
      _meta: { dun: { data } },
      options: [
        { value: "q35", name: "local-qwen4-35b-a3b" },
        { value: "free", name: "free-model", _meta: { dun: { noZdr: "no ZDR", warn: "free-model can't honour zero data retention: openrouter may keep this session's data" } } },
      ],
    },
  ]);

describe("zero data retention in the weight popover", () => {
  it("marks a no-ZDR model and asks before using it; Cancel leaves it", () => {
    show({ config: zdrModel("zdr") });
    act(() => byLabel("Model and thinking")!.click());
    const rows = [...host.querySelectorAll<HTMLElement>('[role="option"]')];
    expect(rows[0].querySelector(".cNoZdr")).toBeNull();
    expect(rows[1].querySelector(".cNoZdr")!.textContent).toBe("no ZDR");
    act(() => rows[1].click());
    expect(sent).toEqual([]); // nothing without the person's click
    const ask = host.querySelector<HTMLElement>('[role="alertdialog"]')!;
    expect(ask.textContent).toContain("free-model can't honour zero data retention: openrouter may keep this session's data");
    const btns = [...ask.querySelectorAll("button")].map((b) => b.textContent);
    expect(btns).toEqual(["Cancel", "Use it without ZDR"]); // the primary on the right
    expect(panelOf(tab("Model")).contains(ask)).toBe(true); // in place of the Model tab's list
    expect(panelOf(tab("Model")).querySelector('[role="listbox"]')).toBeNull();
    act(() => ask.querySelectorAll("button")[0].click());
    expect(host.querySelector('[role="alertdialog"]')).toBeNull();
    expect(sent).toEqual([]);
    act(() => tab("Settings").click());
    expect(panelOf(tab("Settings")).querySelector(".cPopData")!.textContent).toBe("Data: zero retention");
  });

  it("uses it without ZDR on the person's confirmation, saying so on the request", () => {
    show({ config: zdrModel("zdr") });
    act(() => byLabel("Model and thinking")!.click());
    act(() => host.querySelectorAll<HTMLElement>('[role="option"]')[1].click());
    act(() => host.querySelector<HTMLElement>('[role="alertdialog"] button.primary')!.click());
    expect(sent).toContainEqual(["session/set_config_option", { sessionId: "s1", configId: "model", value: "free", _meta: { dun: { withoutZdr: true } } }]);
  });

  it("picks a model that honours ZDR at once", () => {
    show({ config: zdrModel("zdr", "free") });
    act(() => byLabel("Model and thinking")!.click());
    act(() => host.querySelectorAll<HTMLElement>('[role="option"]')[0].click());
    expect(sent).toContainEqual(["session/set_config_option", { sessionId: "s1", configId: "model", value: "q35" }]);
  });

  it("asks in the phone's ⋮ model row too: one step in, Cancel then Use it without ZDR", async () => {
    const key = show({ config: zdrModel("zdr") });
    const o = store.get().sessions[key].config.find((x) => x.id === "model")!;
    const row = configRow(o, key, false);
    if (row.kind !== "sub") throw new Error("not a sub row");
    const [plain, free] = row.rows;
    expect(plain.kind).toBe("check"); // a model that honours ZDR: picked at once
    if (free.kind !== "sub") throw new Error("no ZDR: not asked");
    expect(free.value).toBe("no ZDR");
    expect(free.rows.map((r) => ("label" in r ? r.label : ""))).toEqual([
      "free-model can't honour zero data retention: openrouter may keep this session's data",
      "Cancel",
      "Use it without ZDR", // the primary last
    ]);
    const [, cancel, use] = free.rows;
    if (cancel.kind !== "action" || use.kind !== "action") throw new Error("not actions");
    act(() => cancel.onSelect());
    expect(sent).toEqual([]);
    await act(async () => use.onSelect());
    expect(sent).toContainEqual(["session/set_config_option", { sessionId: "s1", configId: "model", value: "free", _meta: { dun: { withoutZdr: true } } }]);
  });

  it("marks the weight icon while the session runs without ZDR", () => {
    show({ config: zdrModel("off", "free") });
    const w = byLabel("Model and thinking")!;
    expect(w.getAttribute("aria-label")).toBe("Model and thinking: free-model · no ZDR");
    expect(w.querySelector(".cDot")).toBeTruthy();
    act(() => w.click());
    act(() => tab("Settings").click());
    expect(host.querySelector(".cPopData.off")!.textContent).toBe("Data: not zero retention, on free-model (your choice)");
  });

  it("draws no mark while ZDR holds", () => {
    show({ config: zdrModel("zdr") });
    expect(byLabel("Model and thinking")!.querySelector(".cDot")).toBeNull();
  });
});

// A blessed model (docs/dun-acp.md "The data policy"): still marked, "no
// ZDR · blessed", picked at once (no question), and while it runs the
// weight icon's dot shows, as for a confirmed pick.
const blessedModel = (data: "zdr" | "off", current = "q35") =>
  toConfig([
    {
      id: "model",
      name: "Model",
      category: "model",
      type: "select",
      currentValue: current,
      _meta: { dun: data === "off" ? { data, blessed: true } : { data } },
      options: [
        { value: "q35", name: "local-qwen4-35b-a3b" },
        { value: "rx", name: "remote-x", _meta: { dun: { noZdr: "no ZDR · blessed", blessed: true, warn: "remote-x can't honour zero data retention; you blessed it" } } },
      ],
    },
  ]);

describe("a blessed model", () => {
  it("is marked no ZDR · blessed and picked at once, with no question", () => {
    show({ config: blessedModel("zdr") });
    act(() => byLabel("Model and thinking")!.click());
    const rows = [...host.querySelectorAll<HTMLElement>('[role="option"]')];
    expect(rows[1].querySelector(".cNoZdr")!.textContent).toBe("no ZDR · blessed");
    act(() => rows[1].click());
    expect(host.querySelector('[role="alertdialog"]')).toBeNull();
    expect(sent).toContainEqual(["session/set_config_option", { sessionId: "s1", configId: "model", value: "rx" }]);
  });

  it("in the ⋮ model row: a plain pick that keeps its mark", () => {
    const key = show({ config: blessedModel("zdr") });
    const o = store.get().sessions[key].config.find((x) => x.id === "model")!;
    const row = configRow(o, key, false);
    if (row.kind !== "sub") throw new Error("not a sub row");
    const rx = row.rows[1];
    if (rx.kind !== "check") throw new Error("a blessed model was asked about");
    expect(rx.hint).toBe("no ZDR · blessed");
  });

  it("marks the weight icon while it runs, and says it was blessed", () => {
    show({ config: blessedModel("off", "rx") });
    const w = byLabel("Model and thinking")!;
    expect(w.getAttribute("aria-label")).toBe("Model and thinking: remote-x · no ZDR · blessed");
    expect(w.querySelector(".cDot")).toBeTruthy();
    act(() => w.click());
    act(() => tab("Settings").click());
    expect(host.querySelector(".cPopData.off")!.textContent).toBe("Data: not zero retention, on remote-x (blessed)");
  });
});
