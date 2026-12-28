// @vitest-environment happy-dom
// Devices offers the way in (Carl 2026-12-28: "when I click on devices,
// there's no route to add them or instructions"): on a gateway's own desk,
// no system, it says so and offers New host.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const openNewHost = vi.fn();
vi.mock("../store", async (orig) => ({ ...(await orig<object>()), openNewHost: () => openNewHost() }));

import { Devices } from "./Devices";

describe("Devices", () => {
  it("on a gateway's own desk says there is no system and offers New host", async () => {
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    await act(async () => root.render(<Devices />));
    expect(el.textContent).toContain("it has no system");
    const btn = [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === "New host");
    expect(btn).toBeTruthy();
    await act(async () => btn!.click());
    expect(openNewHost).toHaveBeenCalledOnce();
    act(() => root.unmount());
  });
});
