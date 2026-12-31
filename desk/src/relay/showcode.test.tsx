// @vitest-environment happy-dom
// @vitest-environment-options {"url": "https://dun.example/"}
// The reverse join, D2's side on the landing page (docs/relay.md "Either
// side shows the code", reverse steps 1, 2, 5; O6): Join one I have offers
// Show a code to scan; a relay without pair_for says so; the QR is the
// link naming its relay, drawn only once the slot waits; the drop asks
// "Join <system>?", Cancel left, Join right; Join keeps the name and goes
// to the system's origin with the code, joining at once with the number;
// a dead slot draws a new code while someone looks, else says it expired;
// a drop for an address not on this relay joins nothing. A #pair= link
// opened here hands nothing on and says where to scan it.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderSVG } from "uqr";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FakeRelay } from "./testdata/fakerelay";
import { sendSlot } from "./pair";
import { parseSlotLink } from "../shell/slot";
import { ShowCode } from "../shell/ShowCode";
import { Landing } from "../shell/Landing";
import { known } from "../shell/systems";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const RELAY = "https://dun.example";
const HERE = "8d69f274fbd881fa6e81809919718729";
const ORIGIN = `https://${HERE}.dun.example`;
const CODE = "7-guitar-orbit-velvet";

let relay: FakeRelay;
let info: any;
let el: HTMLDivElement;
let root: Root;
let closed = 0;
let went: string[] = [];
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => {});
};
const shown = async (node: React.ReactNode) => {
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
  await act(async () => root.render(node));
  await flush();
};
const text = () => el.textContent ?? "";
const button = (t: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === t);
const row = () => [...el.querySelectorAll(".sysButtons button")].map((b) => b.textContent);
const until = (f: () => boolean) =>
  vi.waitFor(async () => {
    await act(async () => {});
    expect(f()).toBe(true);
  });
const path = (html: string) => /<path[^>]* d="([^"]+)"/.exec(html)![1];
const drawn = () => path(el.querySelector('[aria-label="The code to scan"]')!.innerHTML);
const qrLink = () => parseSlotLink(lastWait());
let links: string[] = [];
const lastWait = () => links[links.length - 1];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
  relay = new FakeRelay();
  (globalThis as any).WebSocket = relay.WS;
  info = { hostless: true, pair_for: true };
  links = [];
  closed = 0;
  went = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (u: any) => {
    expect(String(u)).toBe(`${RELAY}/relay/info`);
    return new Response(JSON.stringify(info), { status: 200, headers: { "Content-Type": "application/json" } });
  });
});
afterEach(() => {
  if (root) act(() => root.unmount());
  el?.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
  localStorage.clear();
});

/** The QR shows: the link it draws. */
async function qr(): Promise<string> {
  await until(() => !!el.querySelector('[aria-label="The code to scan"] svg'));
  return lastWait();
}

const show = () => shown(<ShowCode relay={RELAY} close={() => closed++} go={(h) => went.push(h)} />);

// The waiter's link, as ShowCode drew it: waitSlot is wrapped to record it.
vi.mock("../shell/slot", async (orig) => {
  const real: any = await orig();
  return {
    ...real,
    waitSlot: async (...a: any[]) => {
      const w = await real.waitSlot(...a);
      links.push(w.link);
      return w;
    },
  };
});

describe("D2: Show a code", () => {
  it("a relay without pair_for: says so, no QR, no wait", async () => {
    info = { hostless: true };
    await show();
    await until(() => text().includes("This relay can't take a code from this device. Type the code from the device already in."));
    expect(el.querySelector("svg")).toBeNull();
    expect(relay.said).toEqual([]);
    expect(row()).toEqual(["Back"]);
  });

  it("offered: waits first, then the QR of the link naming its relay, and the relay's name", async () => {
    await show();
    await qr();
    expect(relay.said.map((m) => m.t)).toEqual(["wait"]);
    const link = lastWait();
    expect(link).toMatch(/^https:\/\/dun\.example\/#pair=[A-Za-z0-9_-]{22}$/);
    expect(drawn()).toBe(path(renderSVG(link, { ecc: "M", border: 2 })));
    expect(el.querySelector('[aria-label="The relay"]')!.textContent).toContain("Relay: dun.example.");
    expect(text()).toContain("On a device already in the system: Add a device, Scan its code.");
    expect(row()).toEqual(["Cancel"]);
    await act(async () => button("Cancel")!.click());
    expect(closed).toBe(1);
  });

  it("dropped, then confirm: Join <system>?, Cancel left, Join right; Join keeps it and goes to join with the number", async () => {
    await show();
    await qr();
    await sendSlot(RELAY, qrLink()!.secret, { name: "Work", origin: ORIGIN, link: `#join=${CODE}` }, undefined);
    await until(() => text().includes("Join Work?"));
    expect(text()).toContain(ORIGIN);
    expect(row()).toEqual(["Cancel", "Join"]);
    await act(async () => button("Join")!.click());
    expect(went).toEqual([`${ORIGIN}/#join=${CODE}&scan=1&number=1`]);
    expect(known()).toEqual([{ name: "Work", url: ORIGIN }]);
  });

  it("dropped, then Cancel: nothing kept, nowhere gone", async () => {
    await show();
    await qr();
    await sendSlot(RELAY, qrLink()!.secret, { name: "Work", origin: ORIGIN, link: `#join=${CODE}` }, undefined);
    await until(() => text().includes("Join Work?"));
    await act(async () => button("Cancel")!.click());
    expect(closed).toBe(1);
    expect(went).toEqual([]);
    expect(known()).toEqual([]);
  });

  it("a drop for an address not on this relay joins nothing", async () => {
    await show();
    await qr();
    await sendSlot(RELAY, qrLink()!.secret, { name: "Work", origin: `https://${HERE}.evil.example`, link: `#join=${CODE}` }, undefined);
    await until(() => text().includes("The other device sent a link that is not its system's address on this relay. Nothing was joined."));
    expect(row()).toEqual(["Cancel", "New code"]);
  });

  it("the slot dies while someone looks: a new code at once", async () => {
    await show();
    await qr();
    const first = lastWait();
    relay.drop([...relay.slots.keys()][0]);
    await until(() => links.length === 2 && !!el.querySelector('[aria-label="The code to scan"] svg'));
    expect(lastWait()).not.toBe(first);
    expect(drawn()).toBe(path(renderSVG(lastWait(), { ecc: "M", border: 2 })));
  });

  it("the slot expires on an unattended screen: This code expired, New code", async () => {
    await show();
    await qr();
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    relay.expire([...relay.slots.keys()][0]);
    await until(() => text().includes("This code expired."));
    expect(el.querySelector("svg")).toBeNull();
    expect(row()).toEqual(["Cancel", "New code"]);
    await act(async () => button("New code")!.click());
    await until(() => links.length === 2 && !!el.querySelector('[aria-label="The code to scan"] svg'));
  });
});

describe("the landing page", () => {
  it("Join one I have offers Show a code to scan, and back", async () => {
    await shown(<Landing apex="dun.example" />);
    await act(async () => button("Join one I have")!.click());
    await act(async () => button("Show a code to scan")!.click());
    await qr();
    await act(async () => button("Cancel")!.click());
    expect(el.querySelector("#joinLink")).toBeTruthy();
  });

  it("a #pair= link opened here (a phone camera) hands nothing on and says where to scan it", async () => {
    await shown(<Landing apex="dun.example" pair />);
    expect(el.querySelector('[role="note"]')!.textContent).toBe("Open your system on this phone, then Add a device, Scan its code.");
    expect(relay.said).toEqual([]);
    expect(globalThis.fetch).not.toHaveBeenCalled();
  });
});
