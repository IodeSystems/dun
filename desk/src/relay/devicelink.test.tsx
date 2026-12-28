// @vitest-environment happy-dom
// @vitest-environment-options {"url": "https://beta.dun.example/"}
// Add a device on a page that is not the system's own origin (docs/relay.md
// "Joining from the app's address"): the apex that still keeps a system,
// and a gateway's own address. The link and its QR are the system's
// origin, from its label and its relay, never the page's address.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderSVG } from "uqr";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const LABEL = "0123456789abcdef0123456789abcdef";
const CODE = "7-guitar-orbit-velvet";

vi.mock("./pair", async (orig) => {
  const real: any = await orig();
  return { ...real, issue: async () => ({ code: CODE, nameplate: 7, expires: Date.now() + 10 * 60_000, accept: () => new Promise(() => {}), cancel: () => {} }) };
});

const app = await import("./app");
const flows = await import("./flows");
const { generate } = await import("./devkey");
const { Dialogs } = await import("./ui");

let el: HTMLDivElement;
let root: Root;
const shown = async () => {
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
  app.openDialog({ kind: "addDevice" });
  await act(async () => root.render(<Dialogs />));
  for (let i = 0; i < 6; i++) await act(async () => {});
};
const at = (label: string) => el.querySelector(`[aria-label="${label}"]`);
const qr = (html: string) => /<path[^>]* d="([^"]+)"/.exec(html)![1];

async function withSystem(relay: string) {
  const { keys } = await generate();
  vi.spyOn(app, "deviceKeys").mockResolvedValue(keys);
  vi.spyOn(app, "memberKey").mockResolvedValue(undefined);
  const made = await flows.createSystem("Personal", "Laptop", keys, relay);
  app.testSet({ on: true, sys: made.sys, relaySys: LABEL, label: "", hosts: [{ label: "pi5" } as any], dialog: null, join: null, create: null });
}

beforeEach(() => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("", { status: 200 }));
});
afterEach(() => {
  if (root) act(() => root.unmount());
  el?.remove();
  vi.restoreAllMocks();
  app.testSet({ on: false, sys: null, dialog: null, join: null, label: "" });
});

describe("Add a device off the system's origin", () => {
  it("on the apex: the system's own link and its QR, not the apex", async () => {
    await withSystem(location.origin);
    await shown();
    const link = `https://${LABEL}.beta.dun.example/#join=${CODE}`;
    expect(at("The link to open")!.textContent).toBe(link);
    expect(qr(at("The link's QR code")!.innerHTML)).toBe(qr(renderSVG(link + "&scan=1", { ecc: "M", border: 2 }))); // the QR's joins at once
    expect(at("The address to open")!.textContent).toBe(`https://${LABEL}.beta.dun.example`);
    expect(at("The code")!.textContent).toBe(CODE);
    expect(el.textContent).not.toContain("Join with a code");
  });

  it("on a gateway's own address: the same link, from the system's relay", async () => {
    (window as any).happyDOM.setURL("http://192.168.1.5:7477/");
    await withSystem("https://beta.dun.example");
    await shown();
    expect(at("The link to open")!.textContent).toBe(`https://${LABEL}.beta.dun.example/#join=${CODE}`);
    expect(at("The link's QR code")).toBeTruthy();
  });

  it("a relay at an IP address has no system address: it says why, and shows the address and the code", async () => {
    (window as any).happyDOM.setURL("http://192.168.1.5:7477/");
    await withSystem("http://192.168.1.5:7477");
    await shown();
    expect(at("The link to open")).toBeNull();
    expect(at("The link's QR code")).toBeNull();
    expect(el.textContent).toContain("This system's relay is at an IP address (http://192.168.1.5:7477), so the system has no address of its own");
    expect(at("The address to open")!.textContent).toBe("http://192.168.1.5:7477");
    expect(at("The code")!.textContent).toBe(CODE);
  });
});
