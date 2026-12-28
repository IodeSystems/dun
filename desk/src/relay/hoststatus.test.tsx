// The way in is never hidden (Carl 2026-12-11: "my host exists but is
// disabled, and I cannot get to the invite"): when the relay's admission
// check throws, the System dialog says why and still offers Redeem an
// invite; a host the relay refuses shows "Not admitted — Redeem an invite"
// on its own row, and an offline one its last seen and Details.

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { HostView } from "./app";

(globalThis as any).location ??= { host: "test", href: "http://test/", origin: "http://test", hostname: "test" };
const mem = new Map<string, string>();
(globalThis as any).localStorage ??= {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
};
const app = await import("./app");
const { Admission, SystemNav } = await import("./ui");
const { HostStatusNote } = await import("./hoststatus");

const text = (html: string) => html.replace(/<[^>]+>/g, "").replace(/&#x27;/g, "'").replace(/&quot;/g, '"').replace(/\s+/g, " ");

function view(p: Partial<HostView> = {}): HostView {
  return {
    label: "desktop",
    ref: { name: "desktop", key: new Uint8Array(32) as any, dh: new Uint8Array(32) as any, mailbox: "0123456789abcdef0123456789abcdef" },
    state: "offline",
    why: "",
    path: "relay",
    direct: { addr: "", state: "none", why: "", at: 0 },
    rtc: { state: "none", why: "", kind: "", at: 0, fails: 0, ms: 0 },
    rtcOffered: false,
    handshakeMs: {},
    preferRelay: false,
    version: "",
    release: false,
    cause: "",
    os: "",
    old: false,
    lastReached: 0,
    wasOpen: false,
    slowMs: 0,
    ...p,
  };
}

const sys = { name: "Personal", relay: "https://app.example", deviceName: "Chrome on Mac", entries: [] };

describe("the way in", () => {
  it("is offered when the admission check throws: the error, Ask again and Redeem an invite", async () => {
    app.testSet({ on: true, invite: true, relaySys: "8d69f274fbd881fa6e81809919718729" });
    await app.takeAdmission(Promise.reject(new Error("the relay answered 502")));
    expect(app.get().admission).toBeNull();
    expect(app.get().admissionError).toBe("the relay answered 502");
    const t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("The relay did not say whether it admits this system (the relay answered 502)");
    expect(t).toContain("Redeem an invite");
    expect(t).toContain("Ask again");
    expect(t).toContain("8d69f274fbd881fa6e81809919718729");
    // Opened from the palette or a host's row: the form is there at once.
    expect(text(renderToStaticMarkup(<Admission startOpen />))).toContain("Invite code");
    // The side bar says so too.
    app.testSet({ sys: sys as any });
    expect(text(renderToStaticMarkup(<SystemNav done={(f) => f} />))).toContain("Relay check failed: redeem an invite?");
    // A check that answers puts it right.
    await app.takeAdmission(Promise.resolve({ invite: true, admitted: true }));
    expect(app.get().admissionError).toBe("");
    expect(text(renderToStaticMarkup(<SystemNav done={(f) => f} />))).not.toContain("redeem");
  });

  it("is on the disabled host's row when the system is not admitted", () => {
    app.testSet({ on: true, invite: true, admission: { invite: true, admitted: false }, admissionError: "", hosts: [view({ cause: "not_admitted" })] });
    const t = text(renderToStaticMarkup(<HostStatusNote name="desktop" />));
    expect(t).toContain("Not admitted — Redeem an invite");
    expect(t).toContain("Details…");
    expect(text(renderToStaticMarkup(<SystemNav done={(f) => f} />))).toContain("Not admitted: redeem an invite");
  });

  it("shows an offline host's last seen, its fix and Details; nothing for one that is on", () => {
    app.testSet({ admission: { invite: true, admitted: true }, hosts: [view({ cause: "offline", lastReached: Date.now() - 2 * 3600_000, os: "linux" })] });
    const t = text(renderToStaticMarkup(<HostStatusNote name="desktop" />));
    expect(t).toMatch(/Offline: last seen 2 h ago/);
    expect(t).toContain("How to restart it");
    app.testSet({ hosts: [view({ state: "open" })] });
    expect(renderToStaticMarkup(<HostStatusNote name="desktop" />)).toBe("");
  });
});
