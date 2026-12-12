// @vitest-environment happy-dom
// The failure marker of a run of tool calls (docs/dun-acp.md, "Tool call
// groups"): "✕ N failed" on the run's line, counted from failed statuses
// and non-zero exits, kept after the turn; a click opens the run with the
// last failed call open; ‹ › and [ ] / Alt+↑ ↓ step through the others,
// stopping at the ends; a card opened by a step folds when it is left.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyUpdate, newSession, type ToolCall } from "../session";
import * as fold from "./fold";
import { failedIds, failStep, failText, isFailed, summarize } from "./groups";
import { nearestTop, showIn } from "./hold";
import { ToolRun, type Entry } from "./ToolRun";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const call = (id: string, status = "completed", extra: Partial<ToolCall> = {}): ToolCall => ({
  id,
  title: "T " + id,
  kind: "execute",
  status,
  content: [{ type: "text", text: `out of ${id}\nsecond line\n` }],
  locations: [],
  ...extra,
});

describe("what failed", () => {
  it("counts failed statuses and non-zero exits, not exit 0 or a running call", () => {
    const cs = [call("a"), call("b", "failed"), call("c", "completed", { exit: 2 }), call("d", "completed", { exit: 0 }), call("e", "in_progress", { exit: 1 })];
    expect(cs.map(isFailed)).toEqual([false, true, true, false, false]);
    expect(summarize(cs).failed).toBe(2);
    expect(failedIds(cs)).toEqual(["b", "c"]);
    expect(failText(cs[1])).toBe("failed");
    expect(failText(cs[2])).toBe("exit 2");
  });
  it("reads the exit from the agent's rawOutput", () => {
    let s = newSession("k", "a", "/w", "h");
    const u = (x: object) => void (s = applyUpdate(s, { sessionUpdate: "tool_call_update", toolCallId: "x", ...x }));
    s = applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "x", title: "Run", kind: "execute", status: "in_progress" });
    u({ status: "completed", rawOutput: { exit_code: 3 } });
    expect(s.tools.x.exit).toBe(3);
    expect(isFailed(s.tools.x)).toBe(true);
    u({ rawOutput: { exitStatus: { exitCode: 0 } } });
    expect(s.tools.x.exit).toBe(0);
    u({ title: "Run again" }); // no rawOutput: the exit stays
    expect(s.tools.x.exit).toBe(0);
  });
  it("steps from the last, and stops at the ends", () => {
    const ids = ["a", "b", "c"];
    expect(failStep(ids, null, -1)).toBe("c");
    expect(failStep(ids, null, 1)).toBe("c");
    expect(failStep(ids, "c", -1)).toBe("b");
    expect(failStep(ids, "b", -1)).toBe("a");
    expect(failStep(ids, "a", -1)).toBeUndefined();
    expect(failStep(ids, "c", 1)).toBeUndefined();
    expect(failStep([], null, -1)).toBeUndefined();
  });
  it("scrolls a box only as far as it must", () => {
    const box = { top: 100, bottom: 400 };
    expect(showIn(50, box, { top: 150, bottom: 200 })).toBe(50); // in view: unchanged
    expect(showIn(50, box, { top: 500, bottom: 560 })).toBe(50 + 400 - 4); // below: its top at the box's top
    expect(showIn(50, box, { top: 60, bottom: 120 })).toBe(50 - 40 - 4); // above
    expect(showIn(10, box, { top: 200, bottom: 900 })).toBe(10 + 100 - 4); // taller than the box: its head
    const view = { top: 0, bottom: 700 };
    expect(nearestTop(300, view, { top: 100, bottom: 500 })).toBe(300); // in view: the log does not move
    expect(nearestTop(300, view, { top: 600, bottom: 900 })).toBe(500); // its bottom into view
    expect(nearestTop(300, view, { top: 200, bottom: 1200 })).toBe(500); // taller: its top
    expect(nearestTop(300, view, { top: -50, bottom: 100 })).toBe(250);
  });
});

describe("the failure marker", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    fold.resetFolds();
    host = document.createElement("div");
    host.className = "log";
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });
  // Seven calls, three failed: 1 (status), 3 (exit 2), 5 (status).
  const calls = () => [call("0"), call("1", "failed"), call("2"), call("3", "completed", { exit: 2 }), call("4"), call("5", "failed"), call("6")];
  const entries = (cs: ToolCall[]): Entry[] => cs.map((t, i) => ({ at: i + 1, t }));
  const draw = (cs: ToolCall[], p: { live?: boolean; active?: boolean } = {}) =>
    act(() => root.render(<ToolRun skey="k" entries={entries(cs)} cwd="/w" host="h" live={!!p.live} active={!!p.active} />));
  const $ = (sel: string) => host.querySelector<HTMLElement>(sel);
  const marker = () => $(".tfailMark")!;
  const click = (el: HTMLElement | null) => act(() => el!.click());
  const key = (k: string, alt = false) => act(() => void $(".trun")!.dispatchEvent(new KeyboardEvent("keydown", { key: k, altKey: alt, bubbles: true })));
  const cards = () => [...host.querySelectorAll<HTMLElement>(".tool[data-call]")].map((e) => e.dataset.call);
  const focused = () => $(".tfocus")?.dataset.call;
  const prev = () => $('[aria-label="Previous failed call"]') as HTMLButtonElement | null;
  const next = () => $('[aria-label="Next failed call"]') as HTMLButtonElement | null;

  it("shows the count on the run's line, during the turn and after it", () => {
    draw(calls(), { live: true, active: true });
    expect(marker().textContent).toBe("✕ 3 failed");
    expect(marker().closest(".trunHead")).not.toBeNull(); // on the one line
    draw(calls()); // the turn over
    expect(marker().textContent).toBe("✕ 3 failed");
    draw(calls().map((t) => ({ ...t, status: "completed", exit: undefined })));
    expect($(".tfailMark")).toBeNull();
  });
  it("opens the run at the last failed call, open and outlined", () => {
    draw(calls());
    expect($(".trunRows")).toBeNull();
    click(marker());
    expect($(".trunRows")).not.toBeNull(); // the run's box
    expect(cards()).toEqual(["5"]); // only the last failed call is a card
    expect(focused()).toBe("5");
    expect($(".tool.tfocus")!.closest(".trunRows")).not.toBeNull();
    expect($(".trunRows")!.dataset.nofollow).toBe("1"); // the box stays at the call, not its bottom
    expect(marker().textContent).toBe("✕ failed 3 of 3");
    expect(next()!.disabled).toBe(true);
    expect(prev()!.disabled).toBe(false);
  });
  it("steps to the earlier and later ones, folding the card it leaves, and stops at the ends", () => {
    draw(calls());
    click(marker());
    click(prev());
    expect(focused()).toBe("3");
    expect(cards()).toEqual(["3"]); // 5, opened by the marker, folded again
    expect(marker().textContent).toBe("✕ failed 2 of 3");
    click(prev());
    expect(focused()).toBe("1");
    expect(prev()!.disabled).toBe(true);
    click(prev()); // at the first: nothing
    expect(focused()).toBe("1");
    click(next());
    click(next());
    expect(focused()).toBe("5");
    expect(next()!.disabled).toBe(true);
  });
  it("leaves a card the person opened open", () => {
    draw(calls());
    act(() => fold.setOpen("k", "call:3", true)); // the person's own
    click(marker());
    click(prev());
    click(prev());
    expect(focused()).toBe("1");
    expect(cards()).toEqual(["1", "3"]);
  });
  it("walks with [ ] and Alt+↑ ↓ in the run; Esc ends the walk; the marker again is the last", () => {
    draw(calls());
    key("[");
    expect(focused()).toBe("5"); // no walk yet: the last
    key("[");
    expect(focused()).toBe("3");
    key("ArrowUp", true);
    expect(focused()).toBe("1");
    key("ArrowDown", true);
    expect(focused()).toBe("3");
    key("]");
    expect(focused()).toBe("5");
    key("Escape");
    expect(focused()).toBeUndefined();
    expect($(".trunRows")!.dataset.nofollow).toBeUndefined(); // the box follows again
    expect(marker().textContent).toBe("✕ 3 failed");
    expect(prev()).toBeNull(); // the steps go with the walk
    click(marker());
    expect(focused()).toBe("5");
  });
  it("ends the walk when the run is folded", () => {
    draw(calls());
    click(marker());
    click($(".trunMain"));
    expect($(".trunRows")).toBeNull();
    expect(marker().textContent).toBe("✕ 3 failed");
  });
  it("has no steps for one failure; a call alone shows the same marker", () => {
    draw([call("0"), call("1", "completed", { exit: 1 }), call("2")]);
    click(marker());
    expect(marker().textContent).toBe("✕ 1 failed");
    expect(prev()).toBeNull();
    expect(focused()).toBe("1");
    draw([call("9", "failed")]);
    expect($(".tline.alone .tbad")!.textContent).toBe("✕ failed");
    draw([call("8", "completed", { exit: 127 })]);
    expect($(".tline.alone.failed .tbad")!.textContent).toBe("✕ exit 127");
  });
});
