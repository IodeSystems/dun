// @vitest-environment happy-dom
// Report a bug sends on Cmd or Ctrl Enter (aw4: "should auto report on
// cmd+enter"), and not while nothing is written.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

const filed: any[] = [];
vi.mock("./reports", () => ({
  displayName: () => "",
  setDisplayName: () => {},
  info: async () => ({ available: true, label: "dun's tracker", screenshots: true }),
  fileReport: async (r: any) => {
    filed.push(r);
    return { issue: "i_1", url: "" };
  },
}));
vi.mock("./report", () => ({ buildReport: () => ({}), reportJSON: () => "{}" }));
import { frameRegion } from "./capture";
const { BugDialog, openBug } = await import("./BugDialog");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("Report a bug", () => {
  it("sends on Cmd or Ctrl Enter once there is text", async () => {
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    await act(async () => root.render(<BugDialog />));
    await act(async () => openBug());
    await vi.waitFor(() => expect(el.querySelector('button[type="submit"]')?.textContent).toBe("Report to dun's tracker")); // the tracker is known
    const ta = el.querySelector("#bugText") as HTMLTextAreaElement;
    const key = (o: KeyboardEventInit) => act(async () => void ta.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, ...o })));
    await key({ metaKey: true });
    expect(filed).toEqual([]); // nothing written yet
    await act(async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      set.call(ta, "the send button is too big");
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await key({}); // a plain Enter is a new line
    expect(filed).toEqual([]);
    await key({ ctrlKey: true });
    await vi.waitFor(() => expect(filed.length).toBe(1));
    expect(filed[0].text).toBe("the send button is too big");
    root.unmount();
  });

  it("attaches a screenshot of the part picked, or of the whole window", async () => {
    // The browser's media seam, stubbed: a 2000x1000 shared frame, a
    // canvas that records what it draws and returns a fixed JPEG.
    const drawImage = vi.fn();
    const getDisplayMedia = vi.fn(async () => new MediaStream());
    Object.defineProperty(HTMLVideoElement.prototype, "videoWidth", { configurable: true, get: () => 2000 });
    Object.defineProperty(HTMLVideoElement.prototype, "videoHeight", { configurable: true, get: () => 1000 });
    HTMLVideoElement.prototype.play = async () => {};
    Object.defineProperty(navigator, "mediaDevices", { configurable: true, value: { getDisplayMedia } });
    (HTMLCanvasElement.prototype as any).getContext = () => ({ drawImage });
    (HTMLCanvasElement.prototype as any).toDataURL = () => "data:image/jpeg;base64,QUJD";

    const open = async () => {
      filed.length = 0;
      const el = document.createElement("div");
      document.body.append(el);
      const root = createRoot(el);
      await act(async () => root.render(<BugDialog />));
      await act(async () => openBug());
      await vi.waitFor(() => expect(el.querySelector('button[type="submit"]')?.textContent).toBe("Report to dun's tracker"));
      await act(async () => {
        const ta = el.querySelector("#bugText") as HTMLTextAreaElement;
        const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
        set.call(ta, "the panel clips");
        ta.dispatchEvent(new Event("input", { bubbles: true }));
      });
      return { el, root };
    };
    const shotBox = (el: Element) =>
      [...el.querySelectorAll("label")].find((l) => l.textContent?.includes("Attach a screenshot"))!.querySelector('input[type="checkbox"]') as HTMLInputElement;
    const submitBtn = (el: Element) => el.querySelector('button[type="submit"]') as HTMLButtonElement;

    // Part picked: checking the box, choosing "Part of the screen", and
    // submitting opens the overlay; a drag over it files a cropped shot.
    {
      const { el, root } = await open();
      await act(async () => shotBox(el).click());
      await act(async () => (el.querySelector('input[name="shotMode"][value="part"]') as HTMLInputElement).click());
      await act(async () => submitBtn(el).click());
      const overlay = await vi.waitFor(() => {
        const o = el.querySelector(".captureOverlay");
        expect(o).toBeTruthy();
        return o!;
      });
      await act(async () => overlay.dispatchEvent(new PointerEvent("pointerdown", { clientX: 100, clientY: 50, bubbles: true, isPrimary: true })));
      await act(async () => window.dispatchEvent(new PointerEvent("pointermove", { clientX: 300, clientY: 150, bubbles: true, isPrimary: true })));
      await act(async () => window.dispatchEvent(new PointerEvent("pointerup", { clientX: 300, clientY: 150, bubbles: true, isPrimary: true })));
      await vi.waitFor(() => expect(filed.length).toBe(1));
      expect(filed[0].screenshot).toBe("QUJD");
      const src = drawImage.mock.calls.at(-1)!;
      // The drag (100,50)->(300,150) scaled onto the 2000x1000 frame:
      // a whole-frame draw (0,0,2000,1000) or an unscaled rect
      // (100,50,200,100) both fail this.
      const expected = frameRegion(
        { x: 100, y: 50, width: 200, height: 100 },
        { width: window.innerWidth, height: window.innerHeight },
        { width: 2000, height: 1000 },
      );
      expect(expected).not.toBeNull();
      expect(src.slice(1, 5)).toEqual([expected!.x, expected!.y, expected!.width, expected!.height]);
      expect(src[3]).toBeLessThan(2000);
      expect(src[4]).toBeLessThan(1000);
      expect(getDisplayMedia).toHaveBeenCalledTimes(1);
      root.unmount();
    }

    // Whole window: no overlay, no drag — the whole frame is filed.
    {
      drawImage.mockClear();
      getDisplayMedia.mockClear();
      const { el, root } = await open();
      await act(async () => shotBox(el).click());
      await act(async () => (el.querySelector('input[name="shotMode"][value="window"]') as HTMLInputElement).click());
      await act(async () => submitBtn(el).click());
      await vi.waitFor(() => expect(filed.length).toBe(1));
      expect(el.querySelector(".captureOverlay")).toBeNull();
      expect(filed[0].screenshot).toBe("QUJD");
      expect(drawImage.mock.calls.at(-1)!.slice(1, 5)).toEqual([0, 0, 2000, 1000]);
      root.unmount();
    }

    // pointercancel: a drag of MIN_PICK or more that the browser
    // interrupts cancels like Escape/Cancel — no pick, no screenshot.
    {
      drawImage.mockClear();
      getDisplayMedia.mockClear();
      const { el, root } = await open();
      await act(async () => shotBox(el).click());
      await act(async () => (el.querySelector('input[name="shotMode"][value="part"]') as HTMLInputElement).click());
      await act(async () => submitBtn(el).click());
      const overlay = await vi.waitFor(() => {
        const o = el.querySelector(".captureOverlay");
        expect(o).toBeTruthy();
        return o!;
      });
      await act(async () => overlay.dispatchEvent(new PointerEvent("pointerdown", { clientX: 100, clientY: 50, bubbles: true, isPrimary: true })));
      await act(async () => window.dispatchEvent(new PointerEvent("pointermove", { clientX: 300, clientY: 150, bubbles: true, isPrimary: true })));
      await act(async () => window.dispatchEvent(new PointerEvent("pointercancel", { clientX: 300, clientY: 150, bubbles: true, isPrimary: true })));
      await vi.waitFor(() => expect(el.querySelector(".captureOverlay")).toBeNull());
      expect(filed).toEqual([]);
      expect(getDisplayMedia).not.toHaveBeenCalled();
      expect(drawImage).not.toHaveBeenCalled();
      root.unmount();
    }

    // Unchecked: nothing is asked for, nothing is sent.
    {
      getDisplayMedia.mockClear();
      const { el, root } = await open();
      await act(async () => submitBtn(el).click());
      await vi.waitFor(() => expect(filed.length).toBe(1));
      expect(filed[0].screenshot).toBeUndefined();
      expect(getDisplayMedia).not.toHaveBeenCalled();
      root.unmount();
    }
  });
});
