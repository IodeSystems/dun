// @vitest-environment happy-dom
// A running task's time against its box (docs/product.md "Every task is
// time-boxed"): the plan's step row and the ask's row say "12m of 20m"
// from the record's clock, and past it "past its 20m" in the warning
// colour. Small text, no chip.

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { AskPanel } from "./AskPane";
import { AskGroups } from "./AsksView";
import { boxOf, shortDur } from "./box";
import type { Context } from "./model";
import { chatRec, planRec, asksOfRecs } from "../model/testrecs";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const H = "hz";
const greet: Context = { host: H, path: "/w/greet", title: "greet" };
let host: HTMLDivElement;
let root: Root;

const T0 = Date.parse("2026-12-24T10:00:00Z");

/** An ask whose step 1 runs since T0 with a 20m box; step 2 waits. */
function running() {
  const p = planRec("d7", greet.path, [
    { id: "1", title: "Build it", status: "doing", started: "2026-12-24T10:00:00Z", box_at: "2026-12-24T10:20:00Z" },
    { id: "2", title: "Test it", status: "todo" },
  ]);
  return asksOfRecs([greet], [chatRec("d7", greet.path, { title: "Ship", plan: "plan:d7", ask: { state: "working", signal: "Step 1 of 2: Build it", tree: ["d7"] } }), p])[0];
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  const main = applyNotes(newSession("d7", "dun", greet.path, H), [], 0);
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("a running step's time against its box", () => {
  it("reads the record's clock: inside it, then past it", () => {
    const s = { started: "2026-12-24T10:00:00Z", boxAt: "2026-12-24T10:20:00Z" };
    expect(boxOf(s, T0 + 12 * 60_000)).toEqual({ text: "12m of 20m", past: false });
    expect(boxOf(s, T0 + 25 * 60_000)).toEqual({ text: "past its 20m", past: true });
    expect(boxOf({}, T0)).toBeUndefined(); // not running: nothing
    expect(shortDur(65 * 60_000)).toBe("1h05m");
    expect(shortDur(40_000)).toBe("40s");
  });

  it("shows on the plan's step row and the ask's row, small text, and in the warning colour once past", async () => {
    vi.setSystemTime(T0 + 12 * 60_000);
    const a = running();
    await act(async () => root.render(<AskGroups asks={[a]} />));
    expect(host.querySelector(".asksRow .asksRowSignal")!.textContent).toBe("Step 1 of 2: Build it · 12m of 20m");
    await act(async () => root.render(<AskPanel a={a} />));
    const lines = [...host.querySelectorAll(".asksStep .asksLineText")].map((l) => l.textContent);
    expect(lines).toEqual(["Build it · 12m of 20m", "Test it"]); // a waiting step has no box shown
    expect(host.querySelector(".asksBox.past")).toBeNull();

    vi.setSystemTime(T0 + 25 * 60_000);
    await act(async () => root.render(<AskGroups asks={[running()]} />));
    const past = host.querySelector(".asksRow .asksBox")!;
    expect(past.textContent).toBe(" · past its 20m");
    expect(past.classList.contains("past")).toBe(true);
    await act(async () => root.render(<AskPanel a={running()} />));
    expect(host.querySelector(".asksStep .asksBox.past")!.textContent).toBe(" · past its 20m");
    const css = readFileSync("src/asks/asks.css", "utf8"); // vitest runs in desk/
    expect(css).toMatch(/\.asksBox\.past \{ color: var\(--wait\); \}/);
  });
});
