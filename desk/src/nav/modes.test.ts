import { describe, expect, it } from "vitest";
import { modeIndexOf, restoredMode } from "./modekeys";

const k = (key: string, m: Partial<{ ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean }> = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...m });

describe("the side bar's mode keys", () => {
  it("a digit (in keyboard mode) picks the mode at that place", () => {
    expect(modeIndexOf(k("1"), 2)).toBe(0);
    expect(modeIndexOf(k("2"), 2)).toBe(1);
  });
  it("leaves other keys alone", () => {
    expect(modeIndexOf(k("3"), 2)).toBeNull(); // no third mode
    expect(modeIndexOf(k("2", { ctrlKey: true }), 2)).toBeNull(); // the browser's tab keys
    expect(modeIndexOf(k("2", { metaKey: true }), 2)).toBeNull();
    expect(modeIndexOf(k("2", { shiftKey: true }), 2)).toBeNull();
    expect(modeIndexOf(k("2", { altKey: true }), 2)).toBeNull();
    expect(modeIndexOf(k("0"), 2)).toBeNull();
    expect(modeIndexOf(k("k"), 2)).toBeNull();
  });
  it("restores a remembered mode that still exists", () => {
    expect(restoredMode("projects", ["main", "projects"])).toBe("projects");
    expect(restoredMode("inbox", ["main", "projects"])).toBe("main");
    expect(restoredMode(null, ["main", "projects"])).toBe("main");
  });
});
