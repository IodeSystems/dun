// @vitest-environment happy-dom
// The settings' Notifications row (NotifySettings.tsx, notify.ts): one row,
// Off then On (this device) on the right, Show titles only once on; the
// permission is asked from the click, never on load.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { NotifySettings } from "./NotifySettings";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const asked = vi.fn(async () => "granted" as NotificationPermission);
class FakeNotification {
  static permission: NotificationPermission = "default";
  static requestPermission = asked;
}
(globalThis as any).Notification = FakeNotification;

afterEach(() => {
  document.body.innerHTML = "";
  localStorage.clear();
});

describe("NotifySettings", () => {
  it("asks for the permission only from On's click, then offers Show titles", async () => {
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    await act(async () => root.render(<NotifySettings />));
    expect(asked).not.toHaveBeenCalled();
    const labels = [...el.querySelectorAll(".notifyLine label")].map((l) => l.textContent?.trim());
    expect(labels).toEqual(["Off", "On (this device)"]); // the action on the right
    expect(el.textContent).not.toContain("Show titles");
    const on = el.querySelectorAll<HTMLInputElement>('input[name="notify"]')[1];
    await act(async () => on.click());
    expect(asked).toHaveBeenCalledTimes(1);
    expect(el.textContent).toContain("Show titles");
    expect(JSON.parse(localStorage.getItem("dun-acp.notify") ?? "{}")).toMatchObject({ on: true, titles: false });
    const off = el.querySelectorAll<HTMLInputElement>('input[name="notify"]')[0];
    await act(async () => off.click());
    expect(el.textContent).not.toContain("Show titles");
    root.unmount();
  });
});
