// @vitest-environment happy-dom
// When the person last looked at each session (seen.ts): opened, or the
// focused window while the page is visible; kept in this browser, the
// newest SEEN_MAX. Fake timers: nothing here waits.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { markSeen, parseSeen, resetSeen, SEEN_KEY, SEEN_MAX, seenAt, watchSeen } from "./seen";

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(1_000_000);
  resetSeen();
});
afterEach(() => vi.useRealTimers());

const hidden = (h: boolean) => {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (h ? "hidden" : "visible") });
  document.dispatchEvent(new Event("visibilitychange"));
};

describe("last seen", () => {
  it("keeps the latest look at each, in this browser; what is not a time is dropped", () => {
    markSeen("a", 500);
    markSeen("a", 400); // older: kept as it was
    expect(seenAt("a")).toBe(500);
    expect(seenAt("b")).toBeUndefined();
    expect(parseSeen(localStorage.getItem(SEEN_KEY))).toEqual(new Map([["a", 500]]));
    expect(parseSeen('{"a":1,"b":"x","c":null}')).toEqual(new Map([["a", 1]]));
    expect(parseSeen("not json").size).toBe(0);
  });

  it("keeps the newest SEEN_MAX", () => {
    for (let i = 0; i <= SEEN_MAX; i++) markSeen("k" + i, i + 1);
    const kept = parseSeen(localStorage.getItem(SEEN_KEY));
    expect(kept.size).toBe(SEEN_MAX);
    expect(kept.has("k0")).toBe(false);
  });

  it("the focused window's session is seen now while the page is visible; the one before, until it lost the focus; a hidden page looks at nothing", () => {
    let focused = "a";
    const subs = new Set<() => void>();
    const stop = watchSeen(
      () => focused,
      (f) => {
        subs.add(f);
        return () => subs.delete(f);
      },
    );
    const change = (k: string) => {
      focused = k;
      for (const f of subs) f();
    };
    vi.advanceTimersByTime(5000);
    expect(seenAt("a")).toBe(Date.now()); // looked at now
    change("b");
    expect(seenAt("a")).toBe(1_005_000); // seen until b took the focus
    vi.advanceTimersByTime(5000);
    hidden(true);
    vi.advanceTimersByTime(5000);
    expect(seenAt("b")).toBe(1_010_000); // the page hid then
    hidden(false);
    expect(seenAt("b")).toBe(Date.now());
    stop();
    vi.advanceTimersByTime(1000);
    expect(seenAt("b")).toBe(1_015_000);
  });
});
