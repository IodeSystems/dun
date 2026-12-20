// @vitest-environment happy-dom
import { describe, expect, it } from "vitest";
import { frameRegion, normalizeSelection } from "./capture";

describe("capture regions", () => {
  it("normalizes a drag in either direction", () => {
    expect(normalizeSelection({ x: 100, y: 80 }, { x: 40, y: 30 })).toEqual({ x: 40, y: 30, width: 60, height: 50 });
    expect(normalizeSelection({ x: 40, y: 30 }, { x: 100, y: 80 })).toEqual({ x: 40, y: 30, width: 60, height: 50 });
  });

  it("maps a viewport part onto the shared frame and clamps to it", () => {
    expect(frameRegion({ x: 100, y: 50, width: 200, height: 100 }, { width: 1000, height: 500 }, { width: 2000, height: 1000 })).toEqual({
      x: 200,
      y: 100,
      width: 400,
      height: 200,
    });
    expect(frameRegion({ x: 900, y: 450, width: 200, height: 100 }, { width: 1000, height: 500 }, { width: 2000, height: 1000 })).toEqual({
      x: 1800,
      y: 900,
      width: 200,
      height: 100,
    });
    expect(frameRegion({ x: 0, y: 0, width: 0, height: 10 }, { width: 1000, height: 500 }, { width: 2000, height: 1000 })).toBeNull();
    expect(frameRegion({ x: 1200, y: 0, width: 10, height: 10 }, { width: 1000, height: 500 }, { width: 2000, height: 1000 })).toBeNull();
  });
});
