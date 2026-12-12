import { beforeEach, describe, expect, it, vi } from "vitest";

// A Map-backed localStorage, a page's location, a document with no dialog
// open: the desk's keys on Linux. Hoisted: the store reads them as it loads.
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
  Object.defineProperty(globalThis, "navigator", { value: { platform: "Linux" }, configurable: true });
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
});

describe("the palette key", () => {
  it("Ctrl+K outside a text box opens the palette; again (empty) is keyboard mode", () => {
    press("k", { ctrlKey: true });
    expect(store.get().switcher).toBe(true);
    press("k", { ctrlKey: true, target: field() }); // the palette's own field has the focus now
    expect(store.get().switcher).toBe(false);
    expect(store.get().mode).toBe("window");
  });
  it("Alt+X from inside a text box opens it; Ctrl+K there is the Emacs kill", () => {
    const f = field("TEXTAREA", "hello");
    f.selectionStart = f.selectionEnd = 0;
    press("k", { ctrlKey: true, target: f });
    expect(store.get().switcher).toBe(false);
    expect(f.value).toBe("");
    press("x", { altKey: true, target: f });
    expect(store.get().switcher).toBe(true);
  });
  it("with a query, the palette key closes the palette, no keyboard mode", () => {
    press("x", { altKey: true });
    keys.setPaletteQuery("ses");
    press("x", { altKey: true });
    expect(store.get().switcher).toBe(false);
    expect(store.get().mode).toBeNull();
  });
  it("typing in the palette always searches: no single letter acts", () => {
    press("x", { altKey: true });
    const before = store.get().layout;
    for (const k of ["h", "l", "f", "r", "o", "q", "1", "d"]) {
      const e = press(k, { target: field() });
      expect(e.defaultPrevented).toBe(false);
    }
    expect(store.get().layout).toBe(before);
    expect(store.get().switcher).toBe(true);
    expect(store.get().mode).toBeNull();
  });
});

describe("keyboard mode", () => {
  const on = () => {
    press("k", { ctrlKey: true });
    press("k", { ctrlKey: true });
    expect(store.get().mode).toBe("window");
  };
  it("is sticky: h and l move the focus, again and again", () => {
    on();
    press("l");
    expect(focused()).toBe("b");
    press("h");
    expect(focused()).toBe("a");
    press("l");
    expect(focused()).toBe("b");
    press("f");
    expect(store.get().layout.zoom).not.toBeNull();
    press("f");
    expect(store.get().mode).toBe("window");
  });
  it("Esc, the palette key, or a click ends it", () => {
    on();
    press("Escape");
    expect(store.get().mode).toBeNull();
    on();
    press("x", { altKey: true });
    expect(store.get().mode).toBeNull();
    expect(store.get().switcher).toBe(false);
    on();
    keys.onPointerDown({ target: body } as unknown as Event);
    expect(store.get().mode).toBeNull();
  });
  it("the bottom bar's button is not a click that ends it", () => {
    on();
    keys.onPointerDown({ target: { closest: (s: string) => (s === "[data-keymode]" ? {} : null) } } as unknown as Event);
    expect(store.get().mode).toBe("window");
  });
  it("r resizes until Esc, which goes back to keyboard mode", () => {
    on();
    press("r");
    expect(store.get().mode).toBe("resize");
    press("Escape");
    expect(store.get().mode).toBe("window");
  });
  it("d toggles the debug panel, and keyboard mode stays on", () => {
    on();
    press("d");
    expect(store.get().wins[store.DEBUG_WIN]?.kind).toBe("debug");
    expect(store.get().mode).toBe("window");
    press("d");
    expect(store.get().wins[store.DEBUG_WIN]).toBeUndefined();
  });
  it("Shift Shift does nothing any more", () => {
    press("Shift", { shiftKey: true });
    press("Shift", { shiftKey: true });
    expect(store.get().mode).toBeNull();
    press("l");
    expect(focused()).toBe("a");
  });
});

describe("the keyboard settings", () => {
  it("Emacs keys are on by default and kept in this browser; off, Ctrl+K in a text box opens the palette again", () => {
    expect(prefs.emacsOn()).toBe(true);
    prefs.setEmacs(false);
    expect(localStorage.getItem(prefs.EMACS_KEY)).toBe("0");
    const f = field("INPUT", "keep");
    press("k", { ctrlKey: true, target: f });
    expect(f.value).toBe("keep");
    expect(store.get().switcher).toBe(true);
    prefs.setEmacs(true);
    expect(localStorage.getItem(prefs.EMACS_KEY)).toBeNull();
  });
  it("Option as Meta: on by default with Emacs keys; off (or Emacs keys off), Option types and Esc is Meta", () => {
    expect(prefs.altIsMeta(true)).toBe(true);
    expect(prefs.escIsMeta(true)).toBe(false);
    prefs.setOptionMeta(false);
    expect(prefs.altIsMeta(true)).toBe(false);
    expect(prefs.escIsMeta(true)).toBe(true);
    expect(prefs.altIsMeta(false)).toBe(true); // Alt is Meta elsewhere, always
    expect(prefs.escIsMeta(false)).toBe(false);
    prefs.setOptionMeta(true);
    prefs.setEmacs(false);
    expect(prefs.altIsMeta(true)).toBe(false);
    prefs.setEmacs(true);
  });
});
