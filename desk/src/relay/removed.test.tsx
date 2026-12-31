// @vitest-environment happy-dom
// A system the relay does not admit still gets its desk (docs/relay.md "An
// id the relay does not admit gets the app"): not admitted, the side bar
// and the System dialog offer Redeem an invite; revoked, they say it was
// removed from this relay and offer Forget, which deletes the system and
// this device's keys from this origin and goes to the app's page.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

const deleted: string[] = [];
vi.mock("./devkey", async (orig) => ({ ...(await orig<typeof import("./devkey")>()), idbDelete: async (k: string) => void deleted.push(k) }));

const app = await import("./app");
const { Admission, SystemNav } = await import("./ui");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
const text = (html: string) => html.replace(/<[^>]+>/g, "").replace(/&#x27;/g, "'").replace(/\s+/g, " ");
const L = "8d69f274fbd881fa6e81809919718729";
const sys = { id: new Uint8Array(16), name: "Personal", relay: "https://beta.dun.example", deviceName: "Chrome", entries: [], members: [] };

describe("a system the relay does not admit", () => {
  it("not admitted: the side bar and the System dialog offer Redeem an invite, no Forget", () => {
    app.testSet({ on: true, invite: true, sys: sys as any, relaySys: L, admission: { invite: true, admitted: false }, admissionError: "" });
    expect(text(renderToStaticMarkup(<SystemNav done={(f) => f} />))).toContain("Not admitted: redeem an invite");
    const t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("this system is not admitted");
    expect(t).toContain("Redeem an invite");
    expect(t).not.toContain("Forget");
  });

  it("revoked: says it was removed from this relay and offers Forget, which forgets it here and goes to the app's page", async () => {
    app.testSet({ on: true, invite: true, sys: sys as any, relaySys: L, admission: { invite: true, admitted: false, revoked: true }, admissionError: "" });
    const nav = text(renderToStaticMarkup(<SystemNav done={(f) => f} />));
    expect(nav).toContain("Removed from this relay: forget it");
    expect(nav).not.toContain("redeem");
    const t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("This system was removed from this relay");
    expect(t).not.toContain("Redeem an invite");

    const went: string[] = [];
    app.testSet({ sys: null }); // mounted, Admission asks the relay again; with no system it does not
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    await act(async () => root.render(<Admission />));
    const btn = [...el.querySelectorAll("button")].find((b) => b.textContent === "Forget")!;
    expect(btn.className).toContain("primary");
    // Off a system's origin (happy-dom's page) Forget reloads at the root; on one, the apex.
    const assign = vi.spyOn(location, "assign").mockImplementation((h) => void went.push(String(h)));
    await act(async () => btn.click());
    await vi.waitFor(() => expect(went).toEqual(["/"]));
    expect(deleted).toEqual(["system", "device"]);
    expect(app.get().sys).toBeNull();
    expect(app.get().admission).toBeNull();
    assign.mockRestore();
    act(() => root.unmount());
  });

  it("Forget on a system's origin goes to its apex", async () => {
    deleted.length = 0;
    const went: string[] = [];
    const real = window.location.href;
    (window as any).happyDOM.setURL(`https://${L}.beta.dun.example/`);
    try {
      await app.forgetHere((h) => went.push(h));
    } finally {
      (window as any).happyDOM.setURL(real);
    }
    expect(went).toEqual(["https://beta.dun.example/"]);
    expect(deleted).toEqual(["system", "device"]);
  });
});
