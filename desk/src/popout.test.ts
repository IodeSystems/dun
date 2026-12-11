import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

// A Map-backed localStorage, a page's location, and no Web Locks: the
// polling path. Hoisted: the store reads them as it loads.
const mem = vi.hoisted(() => {
  const mem = new Map<string, string>();
  Object.assign(globalThis, {
    localStorage: {
      getItem: (k: string) => mem.get(k) ?? null,
      setItem: (k: string, v: string) => void mem.set(k, String(v)),
      removeItem: (k: string) => void mem.delete(k),
      key: (i: number) => [...mem.keys()][i] ?? null,
      get length() {
        return mem.size;
      },
    },
    location: new URL("http://box:7477/"),
  });
  Object.defineProperty(globalThis, "navigator", { value: { platform: "Linux" }, configurable: true });
  return mem;
});

import * as store from "./store";
import * as wm from "./wm";
import { keptOut, onDeskMsg, popoutFeatures, popoutName, popoutURL, startPopouts } from "./popout";

describe("pop-out addresses", () => {
  it("is the desk's page with ?win=", () => {
    expect(popoutURL("w1", "https://box:7477/?x=1#y")).toBe("https://box:7477/?win=w1");
    expect(popoutURL("a b", "http://h/")).toBe("http://h/?win=a%20b");
  });
  it("names the window by id, so a second pop out reaches the same one", () => {
    expect(popoutName("wab12")).toBe("dun-win-wab12");
    expect(popoutName("a/b")).toBe("dun-win-a_b");
  });
  it("sizes the window as the tile, where it is on the screen", () => {
    expect(popoutFeatures({ x: 300, y: 40, w: 800, h: 600 }, 100, 50, 80)).toBe("popup,width=800,height=600,left=400,top=170");
    expect(popoutFeatures({ x: 0, y: 0, w: 100, h: 90 })).toBe("popup,width=420,height=320,left=0,top=0");
    expect(popoutFeatures(null)).toContain("width=900,height=700");
  });
  it("a desk starting takes as out the windows kept in this browser that it has", () => {
    expect(keptOut([store.POPOUT_KEY + "a", store.POPOUT_KEY + "gone", "other", store.POPOUT_KEY + "b"], { a: 1, b: 1 })).toEqual(["a", "b"]);
  });
});

describe("the desk's side", () => {
  const win = (id: string): store.Win => ({ id, kind: "terminal", host: "box", cwd: "/tmp" });
  beforeAll(() => {
    vi.useFakeTimers();
    let l = wm.open(wm.empty, "a");
    l = wm.open(l, "b", "right");
    store.set({ wins: { a: win("a"), b: win("b") }, layout: l });
    startPopouts();
  });
  afterAll(() => vi.useRealTimers());

  it("marks a window out when its pop-out says so, and keeps its layout", () => {
    onDeskMsg({ t: "out", id: "a" });
    expect(store.get().popped).toEqual({ a: true });
    expect(wm.leafOf(store.get().layout, "a")).toBeTruthy();
  });
  it("takes the pop-out's changes to the window", () => {
    onDeskMsg({ t: "win", win: { ...win("a"), shell: "s1" } as store.Win });
    expect((store.get().wins.a as any).shell).toBe("s1");
    onDeskMsg({ t: "win", win: win("zz") }); // not this desk's
    expect(store.get().wins.zz).toBeUndefined();
  });
  it("a reload (gone, then out again) keeps it out", () => {
    onDeskMsg({ t: "gone", id: "a" });
    vi.advanceTimersByTime(500);
    onDeskMsg({ t: "out", id: "a" });
    vi.advanceTimersByTime(5000);
    expect(store.get().popped.a).toBe(true);
  });
  it("a pop-out that closes brings it back", () => {
    mem.set(store.POPOUT_KEY + "a", "{}");
    onDeskMsg({ t: "gone", id: "a" });
    vi.advanceTimersByTime(5000);
    expect(store.get().popped.a).toBeUndefined();
    expect(mem.has(store.POPOUT_KEY + "a")).toBe(false);
  });
  it("Bring back from the pop-out shows it on the desk, focused", () => {
    onDeskMsg({ t: "out", id: "a" });
    store.layout((l) => wm.focus(l, wm.leafOf(l, "b")!.id));
    onDeskMsg({ t: "back", id: "a", from: "popout" });
    expect(store.get().popped.a).toBeUndefined();
    expect(store.get().layout.focus).toBe(wm.leafOf(store.get().layout, "a")!.id);
  });
  it("without locks, a pop-out that stops answering who is gone", () => {
    onDeskMsg({ t: "out", id: "b" });
    vi.advanceTimersByTime(10_000); // the first who: b answered since the last
    expect(store.get().popped.b).toBe(true);
    vi.advanceTimersByTime(10_000); // no answer to it
    expect(store.get().popped.b).toBeUndefined();
  });
  it("closed in the pop-out, it closes on the desk", () => {
    onDeskMsg({ t: "out", id: "b" });
    onDeskMsg({ t: "close", id: "b", from: "popout" });
    expect(store.get().wins.b).toBeUndefined();
    expect(store.get().popped.b).toBeUndefined();
  });
  it("a window the pop-out opens opens on the desk", () => {
    onDeskMsg({ t: "open", win: win("c") });
    expect(store.get().wins.c).toBeTruthy();
    expect(wm.leafOf(store.get().layout, "c")).toBeTruthy();
  });
  it("an out for a window the desk does not have is not marked", () => {
    onDeskMsg({ t: "out", id: "nope" });
    expect(store.get().popped.nope).toBeUndefined();
  });
});
