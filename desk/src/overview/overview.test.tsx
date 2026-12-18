// @vitest-environment happy-dom
// The overview's owned-items model and the Overview window (overview.ts,
// OverviewWin.tsx; docs/dun-acp.md "Plans and asks in the desk"): the asks
// and outbox items across every plan and host, oldest first, each one line
// naming its step and its task. Nothing expands until opened.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import * as store from "../store";
import { SideNav } from "../nav/SideNav";
import { resetFolds } from "../nav/fold";
import { setFavoritesForTest } from "../nav/favorites";
import { resetPlansForTest, setPlansForTest, toAsk, type PlanAsk } from "../plans/plans";
import { OverviewWin } from "./OverviewWin";
import { ownedItems } from "./overview";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  resetFolds();
  setFavoritesForTest([]);
  resetPlansForTest();
  store.set({ wins: {}, layout: store.get().layout, sessions: {}, hosts: [{ name: "hz", reachable: true, agents: [], self: true } as any] });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

const askRow = (kind: string, more: object = {}) => ({
  id: "pa_" + kind,
  session: "d1",
  agent: "dun",
  sessionId: "d1",
  cwd: "/w/site",
  step: "5",
  stepTitle: "Landing hero image",
  goal: "Launch the beta site",
  kind,
  question: "Q " + kind,
  at: "2026-12-16T14:02:00Z",
  spawnedBy: "d0",
  origin: { agent: "dun", sessionId: "d0", cwd: "/w/dun" },
  ...more,
});

describe("ownedItems", () => {
  it("lists asks and outbox items across every plan and host, oldest first", () => {
    const asks: PlanAsk[] = [
      toAsk("hz", askRow("choose", { id: "a1", at: "2026-12-16T14:02:00Z" }))!,
      toAsk("hz", askRow("approve", { id: "a2", at: "2026-12-16T13:00:00Z", inReplyTo: "the message about the hero" }))!, // outbox item, older
      toAsk("other", askRow("clarify", { id: "a3", at: "2026-12-16T15:00:00Z" }))!,
    ];
    const items = ownedItems(asks);
    expect(items).toHaveLength(3);
    // Oldest first: a2 (13:00), a1 (14:02), a3 (15:00)
    expect(items.map((i) => i.id)).toEqual(["a2", "a1", "a3"]);
    // The outbox item is identified
    expect(items[0].outbox).toBe(true);
    expect(items[1].outbox).toBe(false);
    expect(items[2].outbox).toBe(false);
  });

  it("names each item's step and task", () => {
    const asks: PlanAsk[] = [toAsk("hz", askRow("choose"))!];
    const items = ownedItems(asks);
    expect(items[0].step).toBe("Landing hero image");
    expect(items[0].task).toBe("Launch the beta site");
  });

  it("handles empty asks", () => {
    expect(ownedItems([])).toEqual([]);
  });
});

describe("the Overview window", () => {
  it("shows one line per item, naming its step and its task, nothing expanded", async () => {
    setPlansForTest("hz", {
      plans: [],
      asks: [
        askRow("choose", { id: "a1", stepTitle: "Step one", goal: "Task A" }),
        askRow("approve", { id: "a2", stepTitle: "Step two", goal: "Task B", inReplyTo: "a message" }),
      ],
    });
    await flush();
    act(() => root.render(<OverviewWin />));
    await flush();
    const rows = [...host.querySelectorAll(".ovRow")];
    expect(rows).toHaveLength(2);
    // Each row is one line: step and task named, nothing expanded
    expect(rows[0].querySelector(".ovStep")!.textContent).toBe("Step one");
    expect(rows[0].querySelector(".ovTask")!.textContent).toBe("Task A");
    expect(rows[1].querySelector(".ovStep")!.textContent).toBe("Step two");
    expect(rows[1].querySelector(".ovTask")!.textContent).toBe("Task B");
    // Nothing expanded: no expanded container inside the row
    expect(rows[0].querySelector("[class*='Expand'], [class*='expanded'], details[open]")).toBeNull();
    expect(rows[1].querySelector("[class*='Expand'], [class*='expanded'], details[open]")).toBeNull();
    // The outbox item has the marker
    expect(rows[1].querySelector(".ovOutbox")).toBeTruthy();
    expect(rows[0].querySelector(".ovOutbox")).toBeNull();
  });

  it("renders a live ask with the question as the visible label", async () => {
    setPlansForTest("hz", {
      plans: [],
      asks: [
        { ...askRow("approve", { id: "live:dun:123", step: "", stepTitle: "", goal: "", question: "Allow file write?" }), live: { method: "session/request_permission", params: {} } },
      ],
    });
    await flush();
    act(() => root.render(<OverviewWin />));
    await flush();
    const rows = [...host.querySelectorAll(".ovRow")];
    expect(rows).toHaveLength(1);
    // The visible line names something (the question as fallback), not empty
    expect(rows[0].textContent!.trim()).not.toBe("");
  });

  it("shows nothing you own when there are no asks", async () => {
    setPlansForTest("hz", { plans: [], asks: [] });
    await flush();
    act(() => root.render(<OverviewWin />));
    await flush();
    expect(host.querySelector(".ovList")).toBeNull();
    expect(host.querySelector(".muted")!.textContent).toBe("Nothing you own right now.");
  });
});

describe("the nav overview entry", () => {
  it("shows the count of owned items (asks and outbox items)", async () => {
    setPlansForTest("hz", {
      plans: [],
      asks: [
        askRow("choose", { id: "a1" }),
        askRow("approve", { id: "a2", inReplyTo: "a message" }),
      ],
    });
    await flush();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    // The Overview entry shows the count
    const overviewBtn = [...host.querySelectorAll<HTMLButtonElement>(".navB")].find((b) => b.querySelector(".navT")?.textContent === "Overview");
    expect(overviewBtn).toBeTruthy();
    expect(overviewBtn!.querySelector(".navM")!.textContent).toBe("2");
  });

  it("opens the overview window on click", async () => {
    setPlansForTest("hz", { plans: [], asks: [] });
    await flush();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    const overviewBtn = [...host.querySelectorAll<HTMLButtonElement>(".navB")].find((b) => b.querySelector(".navT")?.textContent === "Overview");
    act(() => overviewBtn!.click());
    const w = store.get().wins[store.OVERVIEW_WIN];
    expect(w).toEqual({ id: "overview", kind: "overview" });
  });
});