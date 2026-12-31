// @vitest-environment happy-dom
// @vitest-environment-options {"url": "https://8d69f274fbd881fa6e81809919718729.dun.example/"}
// The reverse join (docs/relay.md "Either side shows the code"), D1's side
// and the number, through a relay in memory (testdata/fakerelay.ts) with
// the real pairing, CPace and flows: the number in both directions, one
// try; the forward number (increment d) and an older D2's key; Add a
// device's Scan its code (the camera mocked: it reads what the
// test shows it) refusing another relay's code, sending the join link, the
// number typed right or wrong, the approval's words; and D2's waiting
// screen at the system's origin showing the number.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FakeRelay } from "./testdata/fakerelay";
import type { LocalSystem, SysOps } from "./flows";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const HERE = "8d69f274fbd881fa6e81809919718729";
const RELAY = "https://dun.example";
const ORIGIN = `https://${HERE}.dun.example`;

// The camera: Scan its code reads what the test holds up.
let show: (text: string) => boolean = () => false;
let scans = 0;
vi.mock("./scan", async (orig) => ({
  ...(await orig<any>()),
  startScan: async (_v: HTMLVideoElement, onText: (t: string) => boolean) => {
    scans++;
    show = onText;
    return () => {};
  },
}));

const app = await import("./app");
const flows = await import("./flows");
const pair = await import("./pair");
const { waitSlot } = await import("../shell/slot");
const { generate } = await import("./devkey");
const { Dialogs, Onboard } = await import("./ui");

let relay: FakeRelay;
let el: HTMLDivElement;
let root: Root;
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
const buttons = () => [...el.querySelectorAll("button")].map((b) => b.textContent?.trim());
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text && !b.disabled);
const click = async (text: string) => {
  const b = button(text);
  expect(b, `the button ${text}`).toBeTruthy();
  await act(async () => b!.click());
  await flush();
};
const type = async (sel: string, v: string) => {
  const input = el.querySelector(sel) as HTMLInputElement;
  expect(input, sel).toBeTruthy();
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(input, v);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const submit = async () => {
  await act(async () => el.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await flush();
};
const text = () => el.textContent ?? "";
const until = (f: () => boolean) =>
  vi.waitFor(async () => {
    await act(async () => {});
    expect(f()).toBe(true);
  });

const ops: SysOps = { change: async () => ({ approved: {} as any, at: "" }), logAt: async () => ({ entries: [] }), carry: async () => {} };
let sys: LocalSystem;
let d1Keys: Awaited<ReturnType<typeof generate>>["keys"];

beforeEach(async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
  relay = new FakeRelay();
  (globalThis as any).WebSocket = relay.WS;
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("", { status: 200 }));
  d1Keys = (await generate()).keys;
  vi.spyOn(app, "deviceKeys").mockResolvedValue(d1Keys);
  vi.spyOn(app, "memberKey").mockResolvedValue(undefined);
  sys = (await flows.createSystem("Work", "Phone", d1Keys, RELAY, Uint8Array.from({ length: 16 }, (_, i) => i))).sys; // its label is HERE
  const host = (await generate()).keys;
  sys.members.push({ kind: "host", key: btoa(String.fromCharCode(...host.sign.pub)), dh: btoa(String.fromCharCode(...host.dh.pub)), name: "pi5" });
  app.testSet({ on: true, sys, publicURL: RELAY, relaySys: HERE, label: HERE, hosts: [{ label: "pi5" } as any], dialog: null, join: null, create: null });
  scans = 0;
});
afterEach(() => {
  if (root) act(() => root.unmount());
  el?.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
  app.testSet({ on: false, sys: null, dialog: null, join: null, label: "" });
});

/** D2's join to D1's code: a claim, then today's hello (with number). */
async function d2Joins(code: string) {
  const { keys } = await generate();
  const js = new flows.JoinState();
  let shownNumber = "";
  js.numbered = (n) => (shownNumber = n);
  const c = (await import("./system")).parseCode(code)!;
  const ch = await pair.claim(RELAY, c);
  const done = flows.joinAsDevice(ch, keys, "Laptop", HERE, js);
  done.catch(() => {});
  return { keys, done, number: () => shownNumber };
}

/** A newcomer's raw hello on D1's code: a device's without number, or a host's. */
async function rawHello(code: string, kind: "device" | "host") {
  const { keys } = await generate();
  const ch = await pair.claim(RELAY, (await import("./system")).parseCode(code)!);
  await ch.send({ t: "hello", kind, name: kind === "host" ? "h-new" : "Laptop", sign: btoa(String.fromCharCode(...keys.sign.pub)), dh: btoa(String.fromCharCode(...keys.dh.pub)), ...(kind === "device" ? { label: HERE, commit: true } : {}) });
  return { said: ch.recv() };
}

describe("a reverse join requires the number (O3)", () => {
  for (const kind of ["device", "host"] as const) {
    it(`a ${kind} hello without number: refused in reverse, before anything is offered; shown as today in forward`, async () => {
      const iss = await pair.issue(RELAY);
      const accepted = iss.accept();
      const d2 = await rawHello(iss.code, kind);
      await expect(flows.issuerPending(await accepted, sys, d1Keys, ops, async () => {}, undefined, () => true)).rejects.toThrow("didn't show a number; refused. Nothing was added.");
      expect(await d2.said).toEqual({ t: "refuse", error: flows.NO_NUMBER });

      const fwd = await pair.issue(RELAY);
      const acc2 = fwd.accept();
      await rawHello(fwd.code, kind);
      const p = await flows.issuerPending(await acc2, sys, d1Keys, ops, async () => {}, undefined, () => false);
      expect(p.hello.kind).toBe(kind);
      expect(p.reverse).toBe(false);
      expect(p.needsNumber).toBe(false);
      await p.refuse();
    });
  }
});

describe("the join number", () => {
  it("is HKDF of the CPace key, both keys and N, mod 100", async () => {
    const key = Uint8Array.from({ length: 32 }, (_, i) => i);
    expect(await pair.joinNumber(key, new Uint8Array(32).fill(1), new Uint8Array(32).fill(2), 7)).toBe("77");
  });

  it("D2 shows the number D1 expects; the approval waits for it; right lets it go", async () => {
    const iss = await pair.issue(RELAY);
    const accepted = iss.accept();
    const d2 = await d2Joins(iss.code);
    const p = await flows.issuerPending(await accepted, sys, d1Keys, ops, async () => {});
    expect(p.needsNumber).toBe(true);
    await until(() => /^\d\d$/.test(d2.number()));
    await expect(p.commit()).rejects.toThrow("Type the number");
    expect(await p.checkNumber(d2.number())).toBe(true);
    await expect(p.commit()).resolves.toBeTypeOf("function");
    await p.refuse();
    await expect(d2.done).rejects.toThrow();
  });

  it("a wrong number refuses D2 in its words; one try", async () => {
    const iss = await pair.issue(RELAY);
    const accepted = iss.accept();
    const d2 = await d2Joins(iss.code);
    const p = await flows.issuerPending(await accepted, sys, d1Keys, ops, async () => {});
    await until(() => d2.number() !== "");
    const wrong = String((Number(d2.number()) + 1) % 100).padStart(2, "0");
    expect(await p.checkNumber(wrong)).toBe(false);
    await expect(d2.done).rejects.toThrow(flows.NUMBER_MISMATCH);
    expect(await p.checkNumber(d2.number())).toBe(false);
  });

  it("an older desk's hello, without number, joins as today in forward: no number sent or asked", async () => {
    const iss = await pair.issue(RELAY);
    const accepted = iss.accept();
    const d2 = await rawHello(iss.code, "device");
    const p = await flows.issuerPending(await accepted, sys, d1Keys, ops, async () => {});
    expect(p.needsNumber).toBe(false);
    expect(await p.checkNumber("")).toBe(true);
    await p.refuse();
    expect(await d2.said).toEqual({ t: "refuse", error: "the person refused it in the app" });
  });
});

describe("D1: Add a device, Scan its code", () => {
  async function opened() {
    app.openDialog({ kind: "addDevice" });
    await shown(<Dialogs />);
    await until(() => !!button("Scan its code"));
  }

  it("is offered beside the link; it opens the camera, and goes back to the link", async () => {
    await opened();
    expect(el.querySelector('[aria-label="The link to open"]')).toBeTruthy();
    expect(buttons()).toEqual(["Copy the link", "Cancel", "Scan its code"]);
    await click("Scan its code");
    expect(scans).toBe(1);
    expect(el.querySelector("video")).toBeTruthy();
    expect(text()).toContain("Point this device's camera at the code the new device shows.");
    expect(el.querySelector('[aria-label="The link to open"]')).toBeNull();
    const row = [...el.querySelectorAll(".sysButtons")].pop()!;
    expect([...row.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Cancel", "Show this device's code"]);
    await click("Show this device's code");
    expect(el.querySelector('[aria-label="The link to open"]')).toBeTruthy();
  });

  it("refuses another relay's code, and a link that is no code, in words", async () => {
    await opened();
    await click("Scan its code");
    await act(async () => void expect(show("https://other.example/#pair=AAECAwQFBgcICQoLDA0ODw")).toBe(false));
    expect(text()).toContain("This code is for the relay at other.example. This system is on dun.example, so it can't add that device.");
    await act(async () => void expect(show(`${ORIGIN}/#join=7-guitar-orbit-velvet`)).toBe(false));
    expect(text()).toContain("That is not a code a new device shows.");
    expect(relay.said.some((m) => m.for)).toBe(false);
  });

  it("refuses a code for the same host on another scheme", async () => {
    await opened();
    await click("Scan its code");
    await act(async () => void expect(show("http://dun.example/#pair=AAECAwQFBgcICQoLDA0ODw")).toBe(false));
    expect(text()).toContain("This code is for the relay at http://dun.example. This system is on https://dun.example, so it can't add that device.");
  });

  it("a relay at an IP address: says why, and the camera keeps reading", async () => {
    app.testSet({ sys: { ...sys, relay: "https://192.0.2.1" }, publicURL: "https://192.0.2.1" });
    await opened();
    await click("Scan its code");
    await act(async () => void expect(show("https://192.0.2.1/#pair=AAECAwQFBgcICQoLDA0ODw")).toBe(false));
    expect(text()).toContain("This system's relay is at an IP address (https://192.0.2.1)");
    expect(el.querySelector("video")).toBeTruthy();
  });

  it("after the drop, a hello without the number is refused: no approval, no reverse words", async () => {
    const w = await waitSlot(RELAY);
    const drop = w.recv();
    await opened();
    await click("Scan its code");
    await act(async () => void show(w.link));
    const d2 = await rawHello((await drop).link.slice("#join=".length), "device");
    expect(await d2.said).toEqual({ t: "refuse", error: flows.NO_NUMBER });
    await until(() => text().includes("Laptop didn't show a number; refused. Nothing was added."));
    expect(text()).not.toContain("This device showed you its code");
    expect(el.querySelector("#joinNumber, #approveCode")).toBeNull();
  });

  it("a dead slot: the relay's words, and it scans again", async () => {
    const w = await waitSlot(RELAY);
    w.cancel();
    await flush();
    await opened();
    await click("Scan its code");
    await act(async () => void show(w.link));
    await until(() => text().includes("This code expired: show a new one on the other device."));
    expect(el.querySelector("video")).toBeTruthy();
  });

  it("dropped: D2 gets the join link; the number typed right; the approval's words", async () => {
    const w = await waitSlot(RELAY);
    const drop = w.recv();
    await opened();
    await click("Scan its code");
    await act(async () => void expect(show(w.link)).toBe(true));
    const d = await drop;
    expect(d.name).toBe("Work");
    expect(d.origin).toBe(ORIGIN);
    expect(d.link).toMatch(/^#join=\d+-[a-z]+-[a-z]+-[a-z]+$/);
    await until(() => text().includes("Sent. On the new device, choose Join."));
    const d2 = await d2Joins(d.link.slice("#join=".length));
    await until(() => !!el.querySelector("#joinNumber"));
    expect(text()).toContain("This device showed you its code. Type the number shown on Laptop.");
    const row = [...el.querySelectorAll(".sysButtons")].pop()!;
    expect([...row.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Refuse", "Next"]);
    await until(() => d2.number() !== "");
    await type("#joinNumber", d2.number());
    await submit();
    await until(() => text().includes("Add Laptop to Work? This device showed you its code."));
    expect(el.querySelector("#joinNumber")).toBeNull();
  });

  it("the number typed wrong: refused here and on D2", async () => {
    const w = await waitSlot(RELAY);
    const drop = w.recv();
    await opened();
    await click("Scan its code");
    await act(async () => void show(w.link));
    const d2 = await d2Joins((await drop).link.slice("#join=".length));
    await until(() => !!el.querySelector("#joinNumber") && d2.number() !== "");
    await type("#joinNumber", String((Number(d2.number()) + 1) % 100).padStart(2, "0"));
    await submit();
    await until(() => text().includes("The number did not match. Start again on the other device."));
    await expect(d2.done).rejects.toThrow("The number did not match.");
    expect(text()).not.toContain("This device showed you its code.");
  });

  it("Refuse at the number: D2 is told", async () => {
    const w = await waitSlot(RELAY);
    const drop = w.recv();
    await opened();
    await click("Scan its code");
    await act(async () => void show(w.link));
    const d2 = await d2Joins((await drop).link.slice("#join=".length));
    await until(() => !!el.querySelector("#joinNumber"));
    await click("Refuse");
    await expect(d2.done).rejects.toThrow("refused");
  });
});

describe("the forward number (increment d): D1 shows the code, D2 types it", () => {
  async function opened() {
    app.openDialog({ kind: "addDevice" });
    await shown(<Dialogs />);
    await until(() => !!el.querySelector('[aria-label="The code"]'));
    return el.querySelector('[aria-label="The code"]')!.textContent!;
  }

  it("today's D2: D1 asks for the number, not the key; right lets the approval go", async () => {
    const d2 = await d2Joins(await opened());
    await until(() => !!el.querySelector("#joinNumber") && d2.number() !== "");
    expect(text()).toContain("Type the number shown on Laptop.");
    expect(text()).not.toContain("This device showed you its code");
    expect(text()).not.toContain("Its key:");
    await type("#joinNumber", d2.number());
    await submit();
    await until(() => text().includes("Device Laptop wants to join Work."));
    expect(text()).not.toContain("Its key:");
  });

  it("an older D2 (no number in its hello): the key to compare, no number asked", async () => {
    const d2 = await rawHello(await opened(), "device");
    d2.said.catch(() => {}); // the dialog closes the pairing at the test's end
    await until(() => text().includes("Device Laptop wants to join Work."));
    await until(() => text().includes("Its key:"));
    expect(el.querySelector("#joinNumber")).toBeNull();
  });
});

describe("D1: Add a host, Scan its code (increment c: dun-acp pair with no code)", () => {
  /** A host's hello with number, as dun-acp pair sends it; the number it shows once D1 sends its key. */
  async function hostJoins(code: string) {
    const { keys } = await generate();
    const ch = await pair.claim(RELAY, (await import("./system")).parseCode(code)!);
    await ch.send({ t: "hello", kind: "host", name: "box", sign: btoa(String.fromCharCode(...keys.sign.pub)), dh: btoa(String.fromCharCode(...keys.dh.pub)), number: true });
    const said = ch.recv<{ t: string; sign?: string }>().then(async (m) => (m.t === "number" ? await ch.number(Uint8Array.from(atob(m.sign!), (c) => c.charCodeAt(0)), keys.sign.pub) : ""));
    return { number: said, next: () => ch.recv() };
  }

  it("the first host: the scan, the number, then the authenticator's code", async () => {
    app.testSet({ sys: { ...sys, members: sys.members.filter((m) => m.kind !== "host") }, hosts: [] });
    const w = await waitSlot(RELAY);
    const drop = w.recv();
    app.openDialog({ kind: "addHost" });
    await shown(<Dialogs />);
    await until(() => !!button("Scan its code"));
    await click("Scan its code");
    expect(el.querySelector('[aria-label="The install line"]')).toBeNull();
    await act(async () => void expect(show(w.link)).toBe(true));
    const d = await drop;
    await until(() => text().includes("Sent. On the host, answer y."));
    const h = await hostJoins(d.link.slice("#join=".length));
    const n = await h.number;
    expect(n).toMatch(/^\d\d$/);
    await until(() => !!el.querySelector("#joinNumber"));
    expect(text()).toContain("This device showed you its code. Type the number shown on box.");
    expect(el.querySelector("#addTotp")).toBeNull();
    await type("#joinNumber", n);
    await submit();
    await until(() => !!el.querySelector("#addTotp"));
    expect(text()).toContain("Host box wants to join Work: its first host.");
  });
});

describe("D2: the join at the system's origin shows the number", () => {
  it("in place of the key; a wrong number on D1 shows here", async () => {
    app.testSet({ sys: null, label: HERE, relaySys: "", hosts: [] });
    vi.spyOn(app, "deviceKeys").mockResolvedValue((await generate()).keys); // D2's own
    const iss = await pair.issue(RELAY);
    const accepted = iss.accept();
    app.setJoin({ code: iss.code, scan: true, number: true });
    await shown(<Onboard />);
    const p = await flows.issuerPending(await accepted, sys, d1Keys, ops, async () => {});
    await until(() => !!el.querySelector('[aria-label="The number to type on the other device"]'));
    const n = el.querySelector('[aria-label="The number to type on the other device"] .mono')!.textContent!;
    expect(n).toMatch(/^\d\d$/);
    expect(text()).toContain(`Type this number on the other device: ${n}`);
    expect(text()).not.toContain("It shows this device's key");
    expect(await p.checkNumber(String((Number(n) + 1) % 100).padStart(2, "0"))).toBe(false);
    await until(() => text().includes("The number did not match."));
  });
});
