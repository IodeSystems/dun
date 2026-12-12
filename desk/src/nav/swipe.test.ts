// A session row's swipe (swipe.ts): it locks to sideways only once the
// move is clearly sideways, takes only a leftward swipe on a closed row
// (a rightward one stays the drawer's), and never removes by itself.

import { describe, expect, it } from "vitest";
import { ACTION_W, claims, LOCK, lockAxis, rowOffset, rowSettle } from "./swipe";

describe("the row's swipe", () => {
  it("is nothing until it moved past LOCK, then the axis it moved more on", () => {
    expect(lockAxis(LOCK, 0)).toBe("none");
    expect(lockAxis(-LOCK, LOCK)).toBe("none");
    expect(lockAxis(-LOCK - 1, 3)).toBe("x");
    expect(lockAxis(-12, 14)).toBe("y"); // more down than sideways: a scroll
    expect(lockAxis(12, -12)).toBe("y"); // a tie is a scroll
  });

  it("is the row's to the left on a closed row, either way on an open one; never a scroll", () => {
    expect(claims("x", -20, false)).toBe(true);
    expect(claims("x", 20, false)).toBe(false); // the drawer's, or nothing
    expect(claims("x", 20, true)).toBe(true);
    expect(claims("y", -20, false)).toBe(false);
    expect(claims("none", -20, false)).toBe(false);
  });

  it("follows the finger between closed and open, resisting past the button", () => {
    expect(rowOffset(30, false)).toBe(0);
    expect(rowOffset(-40, false)).toBe(-40);
    expect(rowOffset(-ACTION_W, false)).toBe(-ACTION_W);
    const far = rowOffset(-400, false);
    expect(far).toBeLessThan(-ACTION_W);
    expect(far).toBeGreaterThanOrEqual(-ACTION_W - 24);
    expect(rowOffset(40, true)).toBe(-ACTION_W + 40);
  });

  it("settles open past half the button or on a flick left, closed otherwise", () => {
    expect(rowSettle(-30, 0, false)).toBe(false);
    expect(rowSettle(-50, 0, false)).toBe(true);
    expect(rowSettle(-20, -0.8, false)).toBe(true); // a flick
    expect(rowSettle(20, 0, true)).toBe(true); // a little back: still open
    expect(rowSettle(60, 0, true)).toBe(false);
    expect(rowSettle(10, 0.9, true)).toBe(false); // a flick back
  });

  it("a long swipe only shows the button: settling is open, never more", () => {
    const r = rowSettle(-600, -3, false);
    expect(r).toBe(true); // a boolean: open or closed; removing is the button's
  });
});
