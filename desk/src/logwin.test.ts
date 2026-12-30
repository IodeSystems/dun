import { describe, expect, it } from "vitest";
import { earlier, endOf, grown, later, nextFrom, nextWin, shifted, trimmed, type Win } from "./logwin";

describe("logwin", () => {
  it("starts at the tail of a log that was empty or rebuilt shorter", () => {
    expect(nextFrom({ len: 0, from: null }, 0, true, 10)).toBe(0);
    expect(nextFrom({ len: 0, from: 0 }, 2000, true, 10)).toBe(1990);
    expect(nextFrom({ len: 0, from: 0 }, 2000, false, 10)).toBe(1990);
    expect(nextFrom({ len: 5, from: 0 }, 5, true, 10)).toBe(0);
    expect(nextFrom({ len: 2000, from: 1500 }, 1800, false, 10)).toBe(1790);
  });

  it("keeps the top still while scrolled up, and lets it go at the bottom", () => {
    expect(nextFrom({ len: 100, from: 90 }, 150, false, 10)).toBe(90); // reading: nothing moves
    expect(nextFrom({ len: 100, from: 90 }, 105, true, 10)).toBe(90); // under two pages
    expect(nextFrom({ len: 100, from: 90 }, 115, true, 10)).toBe(105); // past two pages: the tail
    expect(nextFrom({ len: 100, from: 40 }, 100, false, 10)).toBe(40); // loaded earlier: kept
    expect(nextFrom({ len: 100, from: 40 }, 100, true, 10)).toBe(40); // at the bottom, no new items: kept
  });

  it("lets go of the top only when items came, down to the tail the log needed", () => {
    const w: Win = { len: 100, from: 70, tail: 30 };
    expect(nextFrom(w, 150, true, 10)).toBe(120); // past two tails: the tail it needed
    expect(nextFrom(w, 120, true, 10)).toBe(70); // under two tails
  });

  // Carl 2026-12-11, "MASSIVE flashing": a log whose tail does not fill it
  // (a long run of tool calls is one folded line). The top in view renders
  // earlier ones; the next render let go of them; the top was in view
  // again: every frame. Here the tile's loop: a render, then the observer
  // steps up while the top is within its margin.
  it("settles when the tail does not fill the log", () => {
    const n = 10;
    const len = 300;
    const fills = (from: number) => len - from >= 1000; // nothing short of all of it fills
    let w: Win = { len: 0, from: null };
    const seen: number[] = [];
    for (let frame = 0; frame < 200; frame++) {
      w = { ...w, len, from: nextFrom(w, len, true, n) }; // render
      seen.push(w.from!);
      if (w.from === 0 || fills(w.from!)) break;
      w = grown(w, true, n); // the observer: the top is in view
    }
    expect(seen[seen.length - 1]).toBe(0);
    expect(seen).toEqual([...seen].sort((a, b) => b - a)); // only ever up
    expect(seen.length).toBe(len / n);
    // Then a new item: the top is not let go (it is all the tail needed).
    expect(nextFrom(w, len + 1, true, n)).toBe(0);
  });

  it("learns the tail a short log needs, and keeps it as items come", () => {
    const n = 10;
    // 40 items fill the log; the tail starts with 10.
    let w: Win = { len: 0, from: null };
    let len = 200;
    const step = () => {
      for (let i = 0; i < 50; i++) {
        w = { ...w, len, from: nextFrom(w, len, true, n) };
        if (len - w.from! >= 40) return i;
        w = grown(w, true, n);
      }
      return -1;
    };
    expect(step()).toBe(3); // three steps up, once
    expect(w.tail).toBe(40);
    for (let k = 0; k < 100; k++) {
      len++;
      expect(step()).toBe(0); // each new item: no step up, no flash
    }
  });

  it("does not learn a tail from scrolling up", () => {
    const w = grown({ len: 100, from: 40 }, false, 10);
    expect(w).toEqual({ len: 100, from: 30 });
  });

  it("steps up a page at a time, down to the first", () => {
    expect(earlier(130, 60)).toBe(70);
    expect(earlier(30, 60)).toBe(0);
  });

  // Carl 2026-12-28: "it should dynamically load (and unload)". Scrolled
  // far up, the rows far below go; they come back on the way down.
  it("lets go of the far end past the most rows, and brings it back", () => {
    const w: Win = { len: 1000, from: 500 };
    expect(trimmed(w, true, false, 100)).toEqual({ len: 1000, from: 500, to: 600 }); // after a step up: the bottom goes
    expect(trimmed(w, true, true, 100)).toBe(w); // at the newest: nextFrom's, not this
    expect(trimmed({ len: 1000, from: 950 }, true, false, 100)).toEqual({ len: 1000, from: 950 }); // under the most: nothing
    const up = { len: 1000, from: 500, to: 600 };
    expect(endOf(up)).toBe(600);
    expect(later(up, 60)).toEqual({ len: 1000, from: 500, to: 660 });
    expect(trimmed(later(up, 60), false, false, 100)).toEqual({ len: 1000, from: 560, to: 660 }); // after a step down: the top goes
    expect(later({ len: 1000, from: 500, to: 960 }, 60)).toEqual({ len: 1000, from: 500, to: undefined }); // the newest again
  });

  // Carl 2026-12-30: the bar jumped and never reached an end. A row is a drawn block: a run of 20 calls is one.
  it("counts drawn rows, not items, when a row is more than one item", () => {
    const starts = Array.from({ length: 50 }, (_, i) => i * 20); // 50 rows of 20 items: 1000 items
    const w: Win = { len: 1000, from: 0 };
    expect(trimmed(w, true, false, 100, starts)).toBe(w); // 50 rows, under the most: nothing goes
    expect(trimmed(w, true, false, 10, starts)).toEqual({ len: 1000, from: 0, to: 200 }); // after a step up: rows past the 10th go
    expect(trimmed({ len: 1000, from: 0, to: 1000 }, false, false, 10, starts)).toEqual({ len: 1000, from: 800, to: 1000 }); // after a step down: the top goes
    expect(trimmed({ len: 1000, from: 105 }, true, false, 10, starts)).toEqual({ len: 1000, from: 105, to: 300 }); // a run begun above from is the first row
  });

  it("keeps a let-go end still as items come, and drops it when the log is rebuilt", () => {
    const w: Win = { len: 1000, from: 500, to: 600 };
    expect(nextWin(w, 1010, false)).toEqual({ len: 1010, from: 500, to: 600 });
    expect(nextWin(w, 1010, true)).toEqual({ len: 1010, from: 500, to: 600 }); // even at its own bottom
    expect(nextWin(w, 400, false).to).toBeUndefined(); // rebuilt shorter: the tail
    expect(shifted(w, 50)).toEqual({ len: 1000, from: 500, to: 650 }); // a page landed above
    expect(shifted({ len: 1000, from: 0 }, 50)).toEqual({ len: 1000, from: 0 });
  });
});
