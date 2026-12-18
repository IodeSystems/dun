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
import { resetPlansForTest, setPlansForTest, toAsk, type Plan, type PlanAsk, type PlanStep } from "../plans/plans";
import { OverviewWin } from "./OverviewWin";
import { ownedItems, waitingOnSomeone } from "./overview";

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

describe("waitingOnSomeone", () => {
  const step = (id: string, status: PlanStep["status"], more: Partial<PlanStep> = {}): PlanStep =>
    ({ id, title: "Step " + id, status, needs: [], files: [], ...more });

  const plan = (goal: string, steps: PlanStep[]): Plan => ({
    agent: "dun", sessionId: "d1", cwd: "/w/site", host: "hz", session: "d1",
    goal, closed: 0, total: steps.length, asks: 0, spawnedBy: "", steps, tracked: [],
  });

  it("groups steps blocked by someone under that person or team, naming what frees each", () => {
    const plans = [
      plan("Launch the beta site", [
        step("5", "blocked", { blockedBy: "you", title: "Landing hero image" }),
        step("6", "blocked", { blockedBy: "admin", title: "DNS for beta", readyWhen: "the DNS zone is transferred" }),
        step("7", "blocked", { blockedBy: "infra", title: "TLS cert", readyWhen: "cert is issued" }),
      ]),
    ];
    const groups = waitingOnSomeone(plans);
    // "you" blocked items do NOT appear (they are the person's own list)
    expect(groups.find((g) => g.who === "you")).toBeUndefined();
    // Two groups: admin and infra
    expect(groups).toHaveLength(2);
    expect(groups[0].who).toBe("admin");
    expect(groups[0].items).toHaveLength(1);
    expect(groups[0].items[0].step).toBe("DNS for beta");
    expect(groups[0].items[0].task).toBe("Launch the beta site");
    expect(groups[0].items[0].frees).toBe("the DNS zone is transferred");
    expect(groups[1].who).toBe("infra");
    expect(groups[1].items).toHaveLength(1);
    expect(groups[1].items[0].step).toBe("TLS cert");
    expect(groups[1].items[0].frees).toBe("cert is issued");
  });

  it("collects multiple steps under the same person into one group", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "alice", title: "Review PR", readyWhen: "PR is merged" }),
        step("2", "blocked", { blockedBy: "alice", title: "Approve deploy", readyWhen: "", reason: "deploy window opens" }),
      ]),
    ];
    const groups = waitingOnSomeone(plans);
    expect(groups).toHaveLength(1);
    expect(groups[0].who).toBe("alice");
    expect(groups[0].items).toHaveLength(2);
    expect(groups[0].items[0].step).toBe("Review PR");
    expect(groups[0].items[0].frees).toBe("PR is merged");
    // readyWhen is empty, so reason is used as the fallback
    expect(groups[0].items[1].step).toBe("Approve deploy");
    expect(groups[0].items[1].frees).toBe("deploy window opens");
  });

  it("returns empty when no step is blocked by someone", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "you", title: "My step" }),
        step("2", "todo", { title: "Ready step" }),
        step("3", "done", { title: "Done step" }),
      ]),
    ];
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("returns empty when no plans exist", () => {
    expect(waitingOnSomeone([])).toEqual([]);
  });

  it("excludes step refs (blocked by: step N) — plan work, not someone", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "step 2", title: "Waiting on step 2", reason: "step 2 must finish" }),
      ]),
    ];
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("excludes child refs (blocked by: child N) — plan work, not someone", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "child 3", title: "Waiting on child", reason: "child must finish" }),
      ]),
    ];
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("excludes all-caps blockedBy (system names like CI, not a person)", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "CI", title: "Waiting on CI", reason: "pipeline passes" }),
      ]),
    ];
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("excludes multi-word values (the deploy, not a person name)", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "the deploy", title: "Waiting", reason: "deploy window" }),
        step("2", "blocked", { blockedBy: "Parser step 3", title: "Waiting", reason: "parser" }),
      ]),
    ];
    // Multi-word values are not person names (personName rejects whitespace)
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("excludes case-insensitive step prefix (Step 2, not just 'step 2')", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "Step 2", title: "Waiting", reason: "step" }),
        step("2", "blocked", { blockedBy: "Child 3", title: "Waiting", reason: "child" }),
      ]),
    ];
    // Case-insensitive prefix check (personName uses strings.ToLower)
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("excludes values with characters outside letters -._@", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "admin123", title: "Waiting", reason: "admin" }),
        step("2", "blocked", { blockedBy: "team#1", title: "Waiting", reason: "team" }),
      ]),
    ];
    // Digits and # are not in the allowed set (letters, -, ., _, @)
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("includes single-word names with allowed characters (letters, -, ., _, @)", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "alice", title: "Review", readyWhen: "PR merged" }),
        step("2", "blocked", { blockedBy: "bob-smith", title: "Deploy", readyWhen: "window" }),
        step("3", "blocked", { blockedBy: "carol.j", title: "Test", readyWhen: "env ready" }),
        step("4", "blocked", { blockedBy: "dev_team", title: "Build", readyWhen: "CI pass" }),
        step("5", "blocked", { blockedBy: "ops@company", title: "Access", readyWhen: "granted" }),
      ]),
    ];
    const groups = waitingOnSomeone(plans);
    expect(groups).toHaveLength(5);
    expect(groups.map((g) => g.who).sort()).toEqual(["alice", "bob-smith", "carol.j", "dev_team", "ops@company"]);
  });

  it("excludes child-owned steps with no blockedBy (no one named)", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { owner: "child 2", title: "Blocked with no name", reason: "waiting" }),
      ]),
    ];
    expect(waitingOnSomeone(plans)).toEqual([]);
  });

  it("readyWhen takes precedence over reason", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "alice", title: "Review", readyWhen: "PR merged", reason: "waiting on alice" }),
      ]),
    ];
    const groups = waitingOnSomeone(plans);
    expect(groups).toHaveLength(1);
    expect(groups[0].items[0].frees).toBe("PR merged");
  });

  it("uses reason when readyWhen is absent", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "bob", title: "Deploy", reason: "deploy window" }),
      ]),
    ];
    const groups = waitingOnSomeone(plans);
    expect(groups).toHaveLength(1);
    expect(groups[0].items[0].frees).toBe("deploy window");
  });

  it("frees is empty when neither readyWhen nor reason is set", () => {
    const plans = [
      plan("Task A", [
        step("1", "blocked", { blockedBy: "carol", title: "Check" }),
      ]),
    ];
    const groups = waitingOnSomeone(plans);
    expect(groups).toHaveLength(1);
    expect(groups[0].items[0].frees).toBe("");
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