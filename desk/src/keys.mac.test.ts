import { beforeEach, describe, expect, it, vi } from "vitest";

// A Map-backed localStorage, a page's location, a document with no dialog
// open: the desk's keys on a Mac. Hoisted: the store reads them as it loads.
vi.hoisted(() => {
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
    document: { querySelector: () => null },
  });
  Object.defineProperty(globalThis, "navigator", { value: { platform: "MacIntel" }, configurable: true });
});

import * as keys from "./keys";
import * as prefs from "./keymap/prefs";
import * as store from "./store";
import * as wm from "./wm";

interface Ev {
  key: string;
  code: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  repeat: boolean;
  target: unknown;
  defaultPrevented: boolean;
  preventDefault(): void;
  stopPropagation(): void;
}

const field = (tag = "INPUT", value = "") => ({
  tagName: tag,
  type: "text",
  value,
  selectionStart: value.length,
  selectionEnd: value.length,
  setSelectionRange(a: number, b: number) {
    this.selectionStart = a;
    this.selectionEnd = b;
  },
  setRangeText(t: string, a: number, b: number) {
    this.value = this.value.slice(0, a) + t + this.value.slice(b);
  },
  dispatchEvent: () => true,
  closest: () => null,
});
const body = { tagName: "BODY", closest: () => null };

function press(k: string, m: Partial<Ev> = {}): Ev {
  const e: Ev = {
    key: k,
    code: /^[a-z]$/i.test(k) ? "Key" + k.toUpperCase() : k,
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    repeat: false,
    target: body,
    defaultPrevented: false,
    preventDefault() {
      this.defaultPrevented = true;
    },
    stopPropagation() {},
    ...m,
  };
  keys.onKeyDown(e as unknown as KeyboardEvent);
  keys.afterKeyDown(e as unknown as KeyboardEvent);
  return e;
}

/** Two tiles side by side, the left focused. */
function twoTiles() {
  let l = wm.open(wm.empty, "a");
  l = wm.open(l, "b", "right");
  l = wm.focus(l, wm.leafOf(l, "a")!.id);
  store.set({ layout: l, switcher: false, mode: null, phone: false });
}
const focused = () => keys.focusedWin();

beforeEach(() => {
  twoTiles();
  keys.setPaletteQuery("");
  prefs.setEmacs(true);
  prefs.setOptionMeta(true);
});

describe("a Mac's keys", () => {
  it("⌘K opens the palette from inside a text box; ⌘K ⌘K is keyboard mode", () => {
    expect(prefs.mac).toBe(true);
    press("k", { metaKey: true, target: field("TEXTAREA", "x") });
    expect(store.get().switcher).toBe(true);
    press("k", { metaKey: true, target: field() });
    expect(store.get().mode).toBe("window");
    press("l");
    expect(focused()).toBe("b");
    press("Escape");
    expect(store.get().mode).toBeNull();
  });
  it("Option as Meta: ⌥X (≈) is the palette, ⌥B (∫) a word back", () => {
    const f = field("INPUT", "one two");
    press("∫", { altKey: true, code: "KeyB", target: f });
    expect(f.selectionStart).toBe(4);
    press("≈", { altKey: true, code: "KeyX", target: f });
    expect(store.get().switcher).toBe(true);
  });
  it("Option as Meta off: Option types its characters; Esc, then the letter, is Meta", () => {
    prefs.setOptionMeta(false);
    const f = field("INPUT", "one two");
    const opt = press("∫", { altKey: true, code: "KeyB", target: f });
    expect(opt.defaultPrevented).toBe(false); // the browser types ∫
    expect(f.selectionStart).toBe(7);
    press("Escape", { target: f });
    const b = press("b", { target: f });
    expect(b.defaultPrevented).toBe(true);
    expect(f.selectionStart).toBe(4);
    const plain = press("b", { target: f }); // the Esc is spent: b types b
    expect(plain.defaultPrevented).toBe(false);
    press("Escape", { target: f });
    press("x", { target: f });
    expect(store.get().switcher).toBe(true);
  });
  it("Esc, then x, does not open the palette while Option is Meta", () => {
    const f = field("INPUT", "");
    press("Escape", { target: f });
    const x = press("x", { target: f });
    expect(x.defaultPrevented).toBe(false);
    expect(store.get().switcher).toBe(false);
  });
});

