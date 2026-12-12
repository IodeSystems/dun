import { describe, expect, it } from "vitest";
import { applyNotes, newSession, type Item } from "../session";
import { hold, measured, minHeight, reset, restoreTop, seen, turnStart } from "./hold";
import { thoughtMeta } from "./think";

describe("no bounce: a block of the turn is held", () => {
  it("never gets shorter while its turn runs", () => {
    let h = hold(true);
    const heights = [26, 26, 180, 340, 26, 26, 200, 26];
    const shown: number[] = [];
    for (const x of heights) {
      h = measured(h, Math.max(x, minHeight(h) ?? 0)); // the element is at least its min-height
      shown.push(Math.max(x, minHeight(h) ?? 0));
    }
    for (let i = 1; i < shown.length; i++) expect(shown[i]).toBeGreaterThanOrEqual(shown[i - 1]);
    expect(minHeight(h)).toBe(340);
  });
  it("lets go after its turn only out of view", () => {
    let h = measured(hold(true), 340);
    h = seen(h, false, true); // the turn ended; the person is looking at it
    expect(h.held).toBe(true);
    expect(minHeight(h)).toBe(340);
    h = seen(h, false, false); // scrolled out of view
    expect(h.held).toBe(false);
    expect(minHeight(h)).toBeUndefined();
  });
  it("is held again when a turn starts", () => {
    let h = seen(measured(hold(true), 300), false, false);
    h = seen(h, true, false);
    expect(h.held).toBe(true);
    expect(h.max).toBe(0);
  });
  it("is not held from a replay (no turn running)", () => {
    expect(measured(hold(false), 500).max).toBe(0);
    expect(minHeight(measured(hold(false), 500))).toBeUndefined();
  });
  it("the person's toggle is theirs: its own height at once, held from there", () => {
    let h = measured(hold(true), 400);
    h = reset(h);
    expect(minHeight(h)).toBeUndefined();
    h = measured(h, 26);
    expect(minHeight(h)).toBe(26);
  });
  it("let go above the view, the scroll gives back what it gave up", () => {
    expect(restoreTop(1000, 340, 26, true)).toBe(686);
    expect(restoreTop(1000, 340, 26, false)).toBe(1000); // below: nothing in view moves
    expect(restoreTop(100, 340, 26, true)).toBe(0);
  });
});

describe("the turn and its thoughts", () => {
  it("the turn begins after the person's last message", () => {
    const items: Item[] = [
      { kind: "user", text: "a" },
      { kind: "agent", text: "b" },
      { kind: "user", text: "c" },
      { kind: "thought", text: "d" },
    ];
    expect(turnStart(items)).toBe(3);
    expect(turnStart([])).toBe(0);
  });
  it("a thought seen live is timed from its first chunk to its last", () => {
    let s = newSession("s", "a", "/w");
    const th = (text: string, now?: number) => (s = applyNotes(s, [{ method: "session/update", params: { update: { sessionUpdate: "agent_thought_chunk", content: { type: "text", text } } } }], now));
    th("**Reading** ", 1000);
    th("the logs", 9400);
    const t = s.items[0] as { started?: number; ended?: number; text: string };
    expect(t.text).toBe("**Reading** the logs");
    expect([t.started, t.ended]).toEqual([1000, 9400]);
    let r = newSession("r", "a", "/w");
    r = applyNotes(r, [{ method: "session/update", params: { update: { sessionUpdate: "agent_thought_chunk", content: { type: "text", text: "x" } } } }]);
    expect((r.items[0] as { started?: number }).started).toBeUndefined();
  });
  it("its line says how long and how much", () => {
    expect(thoughtMeta("a b c", 1000, undefined, true, 5200)).toBe("4s · 3 words");
    expect(thoughtMeta("a b c", 1000, 9000, false)).toBe("thought for 8s · 3 words");
    expect(thoughtMeta("one", undefined, undefined, false)).toBe("1 word");
    expect(thoughtMeta("", 0, 300, false)).toBe("thought for <1s");
    expect(thoughtMeta("x", 0, 75000, false)).toBe("thought for 1m15s · 1 word");
  });
});
