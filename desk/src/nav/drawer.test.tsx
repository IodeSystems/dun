// @vitest-environment happy-dom
// The phone's drawer no longer carries Report a bug in the side bar's
// foot: the floating ReportFab (App.tsx, above every scrim) carries it,
// reachable while the drawer itself is open.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";

const { Drawer } = await import("./Drawer");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("the phone's drawer", () => {
  it("has no Report a bug: the floating button above it carries it", async () => {
    const el = document.createElement("div");
    document.body.appendChild(el);
    const root = createRoot(el);
    await act(async () => root.render(<Drawer open onOpen={() => {}} onClose={() => {}} />));
    expect([...el.querySelectorAll("button")].find((x) => x.textContent === "Report a bug")).toBeUndefined();
    root.unmount();
  });
});
