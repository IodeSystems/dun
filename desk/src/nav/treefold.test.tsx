// @vitest-environment happy-dom
// A tree folds its finished items (Carl 2026-12-28; docs/dun-acp.md "A
// tree folds its finished items"; tree.ts splitTree, TreeRows.tsx
// TreeList): each level shows what needs the person and what works, in
// order; the rest in one "N more" line at its end, shut, opened in
// place, last update first; a nested level by the same rule, its own line.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { resetTreesForTest, toggleTree, TreeList } from "./TreeRows";
import { isLive, splitTree, type TreeItem } from "./tree";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const H = "hz";
const step = (key: string, status: TreeItem["status"], more: Partial<TreeItem> = {}): TreeItem => ({ key, kind: "step", host: H, title: key, full: key, status, plan: "p", step: key, children: [], ...more });
const chat = (key: string, activity: TreeItem["activity"], more: Partial<TreeItem> = {}): TreeItem => ({ key, kind: "agent", host: H, title: key, full: key, worker: key, activity, children: [], ...more });

// A plan of seven: two done and one dropped at known times, one not started, one doing, one on the person's move, and an idle sub-agent.
const items = (): TreeItem[] => [
  step("Read the code", "done", { at: 100 }),
  step("Fix the check", "doing"),
  step("Write the tests", "done", { at: 300 }),
  step("Pick a name", "blocked", { move: "you" }),
  step("Update the docs", "todo"),
  step("Post it", "dropped", { at: 200 }),
  chat("Audit helper", "your-turn"),
];

describe("splitTree", () => {
  it("shows what works and what needs the person, in order; folds the rest, last update first", () => {
    const { shown, folded } = splitTree(items());
    expect(shown.map((i) => i.title)).toEqual(["Fix the check", "Pick a name"]);
    // Timed first, newest first; then those with no time, later in the tree first.
    expect(folded.map((i) => i.title)).toEqual(["Write the tests", "Post it", "Read the code", "Audit helper", "Update the docs"]);
  });

  it("shows a finished item with live work under it", () => {
    const done = step("Ship", "done", { children: [chat("Deploy", "working")] });
    expect(isLive(done)).toBe(true);
    expect(isLive(step("Ship", "done", { children: [step("x", "done")] }))).toBe(false);
    expect(isLive(step("Later", "blocked", { move: "someone" }))).toBe(false); // waits on neither the person nor the agent
    expect(isLive(chat("Asks", "waiting"))).toBe(true);
  });
});

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  resetTreesForTest();
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const names = () => [...el.querySelectorAll<HTMLButtonElement>(".navTreeRow")].map((b) => b.querySelector(".navT")!.textContent);
const lines = () => [...el.querySelectorAll<HTMLButtonElement>(".navTreeFold")];
const draw = (its: TreeItem[]) => {
  act(() => toggleTree("t")); // "t" is no ask's tree: it starts shut
  act(() => root.render(<TreeList tkey="t" items={its} onOpen={() => {}} />));
};

describe("a tree's N more line", () => {
  it("shows only the working and the needs-you items, then its N more line, shut; opened, the rest in place, last update first", () => {
    draw(items());
    expect(names()).toEqual(["Fix the check", "Pick a name", "5 more, 2 done"]);
    const line = lines()[0];
    expect(line.getAttribute("aria-expanded")).toBe("false");
    expect(line.getAttribute("aria-label")).toBe("Show 5 more: done, not started or idle, 2 done");
    act(() => line.click());
    expect(line.getAttribute("aria-expanded")).toBe("true");
    expect(names()).toEqual(["Fix the check", "Pick a name", "5 more, 2 done", "Write the tests", "Post it", "Read the code", "Audit helper", "Update the docs"]);
    // At the same depth as the level's other rows: in place, not a level of its own.
    const depths = [...el.querySelectorAll<HTMLElement>(".navTree > .navTreeItem")].map((li) => li.style.getPropertyValue("--depth"));
    expect(new Set(depths)).toEqual(new Set(["1"]));
    act(() => line.click());
    expect(names()).toEqual(["Fix the check", "Pick a name", "5 more, 2 done"]);
  });

  it("a tree with nothing working or waiting is only its N more line", () => {
    draw([step("Read the code", "done"), step("Update the docs", "todo"), chat("Audit helper", "your-turn")]);
    expect(names()).toEqual(["3 more, 1 done"]);
  });

  it("has no line when everything is live", () => {
    draw([step("Fix the check", "doing"), chat("Asks", "waiting")]);
    expect(names()).toEqual(["Fix the check", "Asks"]);
    expect(lines()).toEqual([]);
  });

  it("a nested working step's children follow the rule, with their own line", () => {
    const owner = step("Fix the check", "doing", {
      children: [step("Read the handler", "done", { at: 50 }), chat("Run the tests", "working"), step("Trim input", "todo"), step("Ask about the limit", "todo", { move: "you" })],
    });
    draw([step("Read the code", "done"), owner]);
    expect(names()).toEqual(["Fix the check", "1 more, 1 done"]); // nested levels start shut, as before
    act(() => el.querySelector<HTMLButtonElement>(".navTreeItem .navTreeBtn")!.click());
    expect(names()).toEqual(["Fix the check", "Run the tests", "Ask about the limit", "2 more, 1 done", "1 more, 1 done"]);
    act(() => lines()[0].click()); // the nested level's
    expect(names()).toEqual(["Fix the check", "Run the tests", "Ask about the limit", "2 more, 1 done", "Read the handler", "Trim input", "1 more, 1 done"]);
    expect(lines()[1].getAttribute("aria-expanded")).toBe("false"); // the top level's is its own
  });

  it("an item that finishes moves into the line; the line's open or shut stays as the person left it", () => {
    draw([step("Fix the check", "doing"), step("Read the code", "done")]);
    act(() => lines()[0].click());
    act(() => root.render(<TreeList tkey="t" items={[step("Fix the check", "done", { at: 10 }), step("Read the code", "done")]} onOpen={() => {}} />));
    expect(names()).toEqual(["2 more, 2 done", "Fix the check", "Read the code"]);
  });
});
