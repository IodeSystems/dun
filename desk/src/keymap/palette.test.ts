import { describe, expect, it } from "vitest";
import type { KeyLike } from "./emacs";
import { deskCtrl, modeAction, onPaletteKey, paletteKeyOf, type Where } from "./palette";

const key = (k: string, m: Partial<KeyLike> = {}): KeyLike => ({ key: k, code: /^[a-z]$/i.test(k) ? "Key" + k.toUpperCase() : k, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...m });
const linux: Where = { mac: false, inText: false, emacs: true, altMeta: true, ours: false };
const mac: Where = { ...linux, mac: true };

describe("the palette's key", () => {
  it("Alt+X anywhere, in a text box too", () => {
    expect(paletteKeyOf(key("x", { altKey: true }), linux)).toBe("alt-x");
    expect(paletteKeyOf(key("x", { altKey: true }), { ...linux, inText: true })).toBe("alt-x");
  });
  it("a Mac's Option+X by its physical key (it types ≈), unless Option types its characters", () => {
    const optX = { key: "≈", code: "KeyX", ctrlKey: false, metaKey: false, altKey: true, shiftKey: false };
    expect(paletteKeyOf(optX, { ...mac, inText: true })).toBe("alt-x");
    expect(paletteKeyOf(optX, { ...mac, inText: true, altMeta: false })).toBeNull();
  });
  it("Ctrl+K outside a text box; in one it is the Emacs kill, unless Emacs keys are off", () => {
    expect(paletteKeyOf(key("k", { ctrlKey: true }), linux)).toBe("ctrl-k");
    expect(paletteKeyOf(key("k", { ctrlKey: true }), { ...linux, inText: true })).toBeNull();
    expect(paletteKeyOf(key("k", { ctrlKey: true }), { ...linux, inText: true, emacs: false })).toBe("ctrl-k");
  });
  it("Ctrl+K in the palette's own field, or in keyboard mode, is still its key (twice: keyboard mode; again: off)", () => {
    expect(paletteKeyOf(key("k", { ctrlKey: true }), { ...linux, inText: true, ours: true })).toBe("ctrl-k");
  });
  it("⌘K on a Mac anywhere; not the Windows key elsewhere", () => {
    expect(paletteKeyOf(key("k", { metaKey: true }), { ...mac, inText: true })).toBe("cmd-k");
    expect(paletteKeyOf(key("k", { metaKey: true }), linux)).toBeNull();
  });
  it("not with Shift, nor other letters", () => {
    expect(paletteKeyOf(key("K", { ctrlKey: true, shiftKey: true }), linux)).toBeNull();
    expect(paletteKeyOf(key("x", { ctrlKey: true }), linux)).toBeNull();
    expect(paletteKeyOf(key("x"), linux)).toBeNull();
  });
});

describe("find a file and the side bar", () => {
  it("Ctrl outside a text box; ⌘ on a Mac anywhere; in a text box, the field's", () => {
    expect(deskCtrl(key("p", { ctrlKey: true }), "p", linux)).toBe(true);
    expect(deskCtrl(key("p", { ctrlKey: true }), "p", { ...linux, inText: true })).toBe(false);
    expect(deskCtrl(key("p", { ctrlKey: true }), "p", { ...linux, inText: true, emacs: false })).toBe(true);
    expect(deskCtrl(key("b", { metaKey: true }), "b", { ...mac, inText: true })).toBe(true);
    expect(deskCtrl(key("b", { metaKey: true }), "b", linux)).toBe(false);
    expect(deskCtrl(key("b", { ctrlKey: true, shiftKey: true }), "b", linux)).toBe(false);
  });
});

describe("the palette key, pressed again", () => {
  const s = { open: false, query: "", mode: false, phone: false };
  it("opens the palette, then (empty) turns on keyboard mode", () => {
    expect(onPaletteKey(s)).toBe("open");
    expect(onPaletteKey({ ...s, open: true })).toBe("keyboard-mode");
  });
  it("with a query, closes it; on the phone, no keyboard mode", () => {
    expect(onPaletteKey({ ...s, open: true, query: "x" })).toBe("close");
    expect(onPaletteKey({ ...s, open: true, phone: true })).toBe("close");
  });
  it("in keyboard mode, ends it", () => {
    expect(onPaletteKey({ ...s, mode: true })).toBe("mode-off");
  });
});

describe("keyboard mode's keys", () => {
  const a = (k: string, m: Partial<KeyLike> = {}) => modeAction(key(k, m), "window", 2);
  it("h j k l and arrows focus; Shift moves", () => {
    expect(a("h")).toEqual({ t: "focus", d: "h" });
    expect(a("ArrowRight")).toEqual({ t: "focus", d: "l" });
    expect(a("L", { shiftKey: true })).toEqual({ t: "move", d: "l" });
    expect(a("ArrowDown", { shiftKey: true })).toEqual({ t: "move", d: "j" });
  });
  it("f r o d, a digit; nothing ends it but Esc (sticky)", () => {
    expect(a("f")).toEqual({ t: "zoom" });
    expect(a("r")).toEqual({ t: "resize" });
    expect(a("o")).toEqual({ t: "own" });
    expect(a("d")).toEqual({ t: "debug" });
    expect(a("2")).toEqual({ t: "pick", i: 1 });
    expect(a("3")).toEqual({ t: "none" }); // no third mode
    expect(a("Escape")).toEqual({ t: "off" });
    expect(a("Enter")).toEqual({ t: "none" });
  });
  it("leaves the browser's chords alone", () => {
    expect(a("l", { ctrlKey: true })).toEqual({ t: "none" });
  });
  it("resize: h j k l, Esc back to keyboard mode", () => {
    expect(modeAction(key("l"), "resize", 2)).toEqual({ t: "grow", d: "l" });
    expect(modeAction(key("Escape"), "resize", 2)).toEqual({ t: "back" });
  });
});
