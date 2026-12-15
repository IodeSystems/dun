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
  info: async () => ({ available: true, label: "dun's tracker" }),
  fileReport: async (r: any) => {
    filed.push(r);
    return { issue: "i_1", url: "" };
  },
}));
vi.mock("./report", () => ({ buildReport: () => ({}), reportJSON: () => "{}" }));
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
});
