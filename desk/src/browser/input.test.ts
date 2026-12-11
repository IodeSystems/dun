import { describe, expect, it } from "vitest";
import { fitted, keyDown, leaveToField, modifiers, toPage, typedURL } from "./input";

const key = (key: string, more: Partial<Parameters<typeof keyDown>[0]> = {}) => ({ key, code: "", keyCode: 0, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...more });

describe("toPage", () => {
  const meta = { deviceWidth: 800, deviceHeight: 600 };
  it("maps 1:1 when the tile is the page's size", () => {
    expect(toPage(110, 220, { left: 10, top: 20, width: 800, height: 600 }, meta)).toEqual({ x: 100, y: 200 });
  });
  it("maps a frame scaled down and centred (another desk set the size)", () => {
    // 400x600 box: the 800x600 frame shows at half size, 150px from the top.
    const box = { left: 0, top: 0, width: 400, height: 600 };
    expect(fitted(box, meta)).toMatchObject({ top: 150, height: 300, scale: 0.5 });
    expect(toPage(200, 300, box, meta)).toEqual({ x: 400, y: 300 });
    expect(toPage(200, 100, box, meta)).toBeNull(); // the bar above the frame
  });
  it("unzooms a page the phone shows zoomed out", () => {
    const phone = { deviceWidth: 390, deviceHeight: 693, pageScaleFactor: 390 / 980 };
    expect(toPage(39.8, 57.3, { left: 0, top: 0, width: 390, height: 693 }, phone)).toEqual({ x: 100, y: 144 });
  });
  it("is null with no frame yet", () => {
    expect(toPage(1, 1, { left: 0, top: 0, width: 10, height: 10 }, null)).toBeNull();
  });
});

describe("keys", () => {
  it("types characters with their text", () => {
    expect(keyDown(key("a", { code: "KeyA", keyCode: 65 }))).toMatchObject({ type: "keyDown", text: "a", modifiers: 0 });
    expect(keyDown(key("A", { code: "KeyA", keyCode: 65, shiftKey: true }))).toMatchObject({ type: "keyDown", text: "A", modifiers: 8 });
  });
  it("sends Enter as a carriage return, so forms submit", () => {
    expect(keyDown(key("Enter", { code: "Enter", keyCode: 13 }))).toMatchObject({ type: "keyDown", text: "\r" });
  });
  it("sends shortcuts and named keys raw, with no text", () => {
    const k = keyDown(key("a", { code: "KeyA", keyCode: 65, ctrlKey: true }));
    expect(k).toMatchObject({ type: "rawKeyDown", modifiers: 2 });
    expect(k?.text).toBeUndefined();
    expect(keyDown(key("Backspace", { keyCode: 8 }))).toMatchObject({ type: "rawKeyDown", keyCode: 8 });
  });
  it("leaves composition to the IME's input", () => {
    expect(keyDown(key("Process"))).toBeNull();
    expect(keyDown(key("a", { isComposing: true }))).toBeNull();
    expect(keyDown(key("Unidentified"))).toBeNull(); // a phone's keyboard
  });
  it("leaves paste and copy to the field", () => {
    expect(leaveToField(key("v", { ctrlKey: true }))).toBe(true);
    expect(leaveToField(key("v", { metaKey: true }))).toBe(true);
    expect(leaveToField(key("a", { ctrlKey: true }))).toBe(false);
  });
  it("sets the modifier bits", () => {
    expect(modifiers({ altKey: true, ctrlKey: true, metaKey: true, shiftKey: true })).toBe(15);
  });
});

describe("typedURL", () => {
  it("adds a scheme as the gateway does", () => {
    expect(typedURL("example.com")).toBe("https://example.com");
    expect(typedURL("localhost:5173")).toBe("http://localhost:5173");
    expect(typedURL("http://x")).toBe("http://x");
    expect(typedURL(" about:blank ")).toBe("about:blank");
  });
});
