// @vitest-environment happy-dom
// The phone's drawer reaches Report a bug: the side bar's footer has it,
// and a phone has no Ctrl K (2026-12-14: no way to report from a phone).

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

const opened: unknown[] = [];
vi.mock("../debug/BugDialog", () => ({ openBug: (r?: unknown) => opened.push(r ?? "opened"), BugDialog: () => null }));
const { Drawer } = await import("./Drawer");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("the phone's drawer", () => {
  it("has Report a bug, which closes it and opens the report", async () => {
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    let closed = 0;
    await act(async () => root.render(<Drawer open onOpen={() => {}} onClose={() => closed++} />));
    const b = [...el.querySelectorAll("button")].find((x) => x.textContent === "Report a bug");
    expect(b).toBeDefined();
    await act(async () => b!.click());
    expect(closed).toBe(1);
    expect(opened).toEqual(["opened"]);
    root.unmount();
  });
});
