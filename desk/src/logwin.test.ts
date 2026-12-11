import { describe, expect, it } from "vitest";
import { earlier, nextFrom } from "./logwin";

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
  });

  it("steps up a page at a time, down to the first", () => {
    expect(earlier(130, 60)).toBe(70);
    expect(earlier(30, 60)).toBe(0);
  });
});
