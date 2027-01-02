import { describe, expect, it } from "vitest";
import { boxOf, shortDur } from "./box";

describe("a running step's box", () => {
  it("renders a 30m box past its end as one duration, not '30m 0m'", () => {
    const s = { started: "2026-12-21T11:30:00Z", boxAt: "2026-12-21T12:00:00Z" };
    expect(boxOf(s, Date.parse("2026-12-21T12:00:00Z"))).toEqual({ text: "over 30m", past: true });
    expect(boxOf(s, Date.parse("2026-12-21T12:17:00Z"))).toEqual({ text: "over 30m", past: true });
  });

  it("renders a 30m box before its end as elapsed of one duration", () => {
    const s = { started: "2026-12-21T11:30:00Z", boxAt: "2026-12-21T12:00:00Z" };
    expect(boxOf(s, Date.parse("2026-12-21T11:45:00Z"))).toEqual({ text: "15m of 30m", past: false });
    expect(boxOf(s, Date.parse("2026-12-21T11:30:00Z"))).toEqual({ text: "0s of 30m", past: false });
  });

  it("is nothing without a started and a boxAt", () => {
    expect(boxOf(undefined, Date.now())).toBeUndefined();
    expect(boxOf({}, Date.now())).toBeUndefined();
    expect(boxOf({ started: "2026-12-21T11:30:00Z" }, Date.now())).toBeUndefined();
    expect(boxOf({ started: "not a date", boxAt: "2026-12-21T12:00:00Z" }, Date.now())).toBeUndefined();
  });
});

describe("shortDur", () => {
  it("says a whole number of minutes as one unit", () => {
    expect(shortDur(12 * 60_000)).toBe("12m");
    expect(shortDur(20 * 60_000)).toBe("20m");
    expect(shortDur(30 * 60_000)).toBe("30m");
    expect(shortDur(59 * 60_000)).toBe("59m");
  });

  it("says whole hours without a zero minutes part", () => {
    expect(shortDur(60 * 60_000)).toBe("1h");
    expect(shortDur(2 * 3600_000)).toBe("2h");
    expect(shortDur(3599 * 1000)).toBe("1h"); // rounds to 60m: one hour, not "60m" or "1h00m"
  });

  it("says hours and minutes, minutes padded, when both are non-zero", () => {
    expect(shortDur(65 * 60_000)).toBe("1h05m");
    expect(shortDur(90 * 60_000)).toBe("1h30m");
    expect(shortDur(61 * 60_000)).toBe("1h01m");
  });

  it("says seconds under two minutes", () => {
    expect(shortDur(0)).toBe("0s");
    expect(shortDur(40_000)).toBe("40s");
    expect(shortDur(119_000)).toBe("119s");
    expect(shortDur(-5_000)).toBe("0s");
  });
});
