import { afterEach, describe, expect, it } from "vitest";

(globalThis as any).location ??= { host: "test", href: "http://test/" };
const { acquire, ImageError, resetCaches, setBudgets, stats } = await import("./load");

// A base64 "image" of n bytes (the cache does not decode it; node has no canvas).
const img = (n: number, seed: number) => ({ kind: "data" as const, mime: "image/png", data: btoa(String.fromCharCode(...Array.from({ length: n }, (_, i) => (i * seed + seed) & 255))) });

describe("the image cache", () => {
  afterEach(() => {
    resetCaches();
    setBudgets();
  });
  it("shares one object URL per image, and lets go of idle ones past its budget", async () => {
    setBudgets(1000, 1000);
    const a = img(300, 3);
    const l1 = await acquire(a, "h", "full");
    const l2 = await acquire({ ...a }, "h", "full"); // the same bytes, another ref
    expect(l2.url).toBe(l1.url);
    expect(l1.url.startsWith("blob:")).toBe(true);
    const held = [];
    for (let i = 0; i < 6; i++) held.push(await acquire(img(300, 5 + i), "h", "full"));
    // All held: nothing can go, though over budget.
    expect(stats().full).toBe(7);
    for (const h of held) h.release();
    // Released: the oldest idle go until it fits; the held one stays.
    expect(stats().fullBytes).toBeLessThanOrEqual(1000);
    l1.release();
    l2.release();
    expect(stats().fullBytes).toBeLessThanOrEqual(1000);
    const again = await acquire(a, "h", "full");
    expect(again.url).toBe(l1.url); // still cached: held longest, so not the oldest idle
    again.release();
  });
  it("draws a thumbnail from the same bytes", async () => {
    const t = await acquire(img(200, 7), "h", "thumb");
    expect(stats()).toMatchObject({ full: 1, thumbs: 1 });
    t.release();
  });
  it("refuses an image over 20 MB without decoding it", async () => {
    const big = { kind: "data" as const, mime: "image/png", data: "A".repeat(28 << 20) };
    await expect(acquire(big, "h", "thumb")).rejects.toThrow(ImageError);
    await expect(acquire(big, "h", "thumb")).rejects.toThrow(/too large \(21\.0 MB\)/);
  });
});
