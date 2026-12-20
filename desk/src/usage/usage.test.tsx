// @vitest-environment happy-dom
// The Usage & Cost window (usage.ts, UsageWin.tsx): a chosen session, run
// or period shows that figure's tokens and cost as /usage reported them,
// and draws no figure the route did not send — no cost becomes
// "not reported", never $0, and an unreported cache_write has no row.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import * as store from "../store";
import { UsageWin } from "./UsageWin";
import { costText, figureRows, toUsageTotals, usageQuery } from "./usage";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement;
let root: Root;
let answers: Record<string, unknown> = {};

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const text = () => host.textContent ?? "";

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  answers = {};
  store.set({
    wins: {},
    hosts: [{ name: "hz", reachable: true, agents: [], self: true } as any],
    sessions: {
      "hz/dun/s1": { id: "s1", host: "hz", agent: "dun", cwd: "/w/site", title: "Site" } as any,
      "hz/dun/s2": { id: "s2", host: "hz", agent: "dun", cwd: "/w/api" } as any,
    },
  });
  globalThis.fetch = (async (url: string) => {
    const q = new URL(String(url), "http://x").searchParams.toString();
    const key = q;
    if (key in answers) return new Response(JSON.stringify(answers[key]), { status: 200 });
    return new Response("no figure", { status: 404 });
  }) as any;
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function render() {
  act(() => root.render(<UsageWin host="hz" />));
  await flush();
}

const click = async (label: string) => {
  const el = [...host.querySelectorAll("button")].find((b) => b.textContent === label)!;
  await act(async () => el.click());
  await flush();
};

const setInput = async (label: string, value: string) => {
  const el = host.querySelector(`[aria-label="${label}"]`) as HTMLInputElement;
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    setter.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await flush();
};

describe("UsageWin", () => {
  it("shows a chosen session's, run's and period's tokens and cost", async () => {
    answers[usageQuery({ kind: "session", session: "s1" })] = { session: "s1", rounds: 3, prompt: 600, cached: 40, cache_write: 5, completion: 60, cost: 0.04, currency: "USD", costed: 2 };
    answers[usageQuery({ kind: "run", session: "s1", turn: 1 })] = { session: "s1", turn: 1, rounds: 2, prompt: 300, cached: 0, completion: 30, cost: 0.01, currency: "USD", costed: 1 };
    answers[usageQuery({ kind: "period", since: new Date("2026-12-18T00:00").toISOString(), until: new Date("2026-12-19T00:00").toISOString() })] = { rounds: 4, prompt: 650, cached: 40, completion: 65, cost: 0.54, currency: "USD", costed: 3 };

    await render();
    // Session (first known session, s2 "api" sorts before "Site"? names: api < Site, so default is s2 -> no answer -> error; pick s1 explicitly)
    await setInput("Session id", "s1");
    expect(text()).toContain("Prompt tokens");
    expect(text()).toContain("600");
    expect(text()).toContain("Cache write tokens");
    expect(text()).toContain("0.04 USD");
    expect(text()).toContain("Costed rounds");

    await click("Run");
    await setInput("Turn", "1");
    expect(text()).toContain("Run 1 of session s1");
    expect(text()).toContain("300");
    expect(text()).toContain("0.01 USD");
    expect(text()).not.toContain("Cache write tokens"); // run answer sent none

    await click("Period");
    await setInput("Since", "2026-12-18T00:00");
    await setInput("Until", "2026-12-19T00:00");
    expect(text()).toContain("650");
    expect(text()).toContain("0.54 USD");
  });

  it('reads "not reported" where the ledger has none', async () => {
    answers[usageQuery({ kind: "session", session: "s1" })] = { session: "s1", rounds: 1, prompt: 100, cached: 0, completion: 10 };
    await render();
    await setInput("Session id", "s1");
    expect(text()).toContain("100");
    expect(text()).toContain("not reported");
    expect(text()).not.toContain("$");
    expect(text()).not.toContain("0 USD");
    expect(text()).not.toContain("Costed rounds");
  });

  it("draws no figure the route did not send", async () => {
    // Mixed currencies: cost is the USD rounds only, flagged; the EUR cost is not folded in.
    answers[usageQuery({ kind: "run", session: "mixed", turn: 1 })] = { session: "mixed", turn: 1, rounds: 2, prompt: 20, cached: 0, completion: 2, cost: 1, currency: "USD", costed: 2, mixed: true };
    await render();
    await setInput("Session id", "mixed");
    await click("Run");
    expect(text()).toContain("1 USD");
    expect(text()).toContain("one currency only");
    expect(text()).not.toContain("3 USD");
    expect(text()).not.toContain("EUR");
    // An unknown session: the route's empty figure, not an invented one.
    answers[usageQuery({ kind: "session", session: "nope" })] = { session: "nope", rounds: 0, prompt: 0, cached: 0, completion: 0 };
    await click("Session");
    await setInput("Session id", "nope");
    expect(text()).toContain("not reported");
    expect(text()).not.toContain("0 USD");
  });

  it("opens one window per host", () => {
    store.openUsage("hz");
    const w = store.get().wins[store.usageWinId("hz")];
    expect(w).toEqual({ id: "usage:hz", kind: "usage", host: "hz" });
  });
});

describe("usage model", () => {
  it("keeps absent optional fields absent", () => {
    const t = toUsageTotals({ rounds: 1, prompt: 10, cached: 0, completion: 1 })!;
    expect(t).toEqual({ rounds: 1, prompt: 10, cached: 0, completion: 1 });
    expect("cost" in t).toBe(false);
    expect(costText(t)).toBe("not reported");
    expect(figureRows(t).map((r) => r.label)).not.toContain("Cache write tokens");
    expect(toUsageTotals({ prompt: 1 })).toBeUndefined();
    expect(toUsageTotals("nope")).toBeUndefined();
  });
});
