import { describe, expect, it } from "vitest";
import { advance, due, INTRO_KEY, markDone, start, STEPS, type Intro, type IntroEvent } from "./intro";

const run = (evs: IntroEvent[], s: Intro = start()) => evs.reduce(advance, s);

describe("the keyboard intro's steps", () => {
  it("each moves on when its key is pressed", () => {
    expect(run(["palette-open"]).step).toBe(1);
    expect(run(["palette-open", "mode-on", "mode-move", "mode-off"]).step).toBe(2);
    expect(run(["palette-open", "mode-on", "mode-off", "emacs"]).step).toBe(3);
    expect(run(["palette-open", "mode-on", "mode-off", "emacs", "help-open"]).done).toBe(true);
  });
  it("other keys do not move it", () => {
    expect(run(["emacs", "mode-off", "help-open"]).step).toBe(0);
    expect(run(["palette-open", "mode-off"]).step).toBe(1); // left keyboard mode without entering it
    const s = run(["palette-open", "mode-on", "mode-move"]);
    expect([s.step, s.entered, s.moved]).toEqual([1, true, true]);
  });
  it("Next skips a step; Next on the last finishes; Skip ends it", () => {
    expect(run(["next"]).step).toBe(1);
    expect(run(Array(STEPS).fill("next")).done).toBe(true);
    expect(run(["skip"]).done).toBe(true);
    const done = run(["skip"]);
    expect(advance(done, "next")).toBe(done);
  });
});

describe("the intro's flag", () => {
  const mem = () => {
    const m = new Map<string, string>();
    return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), m };
  };
  it("is due on a device that has not finished or skipped it, then never again", () => {
    const st = mem();
    expect(due(st)).toBe(true);
    markDone(st);
    expect(st.m.get(INTRO_KEY)).toBe("done");
    expect(due(st)).toBe(false);
  });
  it("is not due where there is no storage (a sandboxed frame)", () => {
    expect(due(null)).toBe(false);
  });
});
