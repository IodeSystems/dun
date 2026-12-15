// @vitest-environment happy-dom
// The composer's history (history.ts): Up and Down as a shell's.

import { beforeEach, describe, expect, it } from "vitest";
import { remember, Walk } from "./history";

beforeEach(() => localStorage.clear());

describe("the composer's history", () => {
  it("walks back and forth, and gives back what was typed", () => {
    ["run the tests", "fix the build", "run make"].forEach(remember);
    const w = new Walk("");
    expect(w.up()).toBe("run make");
    expect(w.up()).toBe("fix the build");
    expect(w.up()).toBe("run the tests");
    expect(w.up()).toBeNull(); // the oldest
    expect(w.down()).toBe("fix the build");
    expect(w.down()).toBe("run make");
    expect(w.home).toBe(false);
    expect(w.down()).toBe("");
    expect(w.home).toBe(true);
    expect(w.down()).toBeNull();
  });

  it("narrows to what was typed, as fish does", () => {
    ["run the tests", "fix the build", "run make"].forEach(remember);
    const w = new Walk("run");
    expect(w.up()).toBe("run make");
    expect(w.up()).toBe("run the tests");
    expect(w.up()).toBeNull();
    expect(w.down()).toBe("run make");
    expect(w.down()).toBe("run"); // what was typed, as typed
  });

  it("keeps a message once, newest last, and not a blank one", () => {
    ["a", "b", "a", "  ", ""].forEach(remember);
    const w = new Walk("");
    expect(w.up()).toBe("a");
    expect(w.up()).toBe("b");
    expect(w.up()).toBeNull();
  });
});
