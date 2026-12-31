// @vitest-environment happy-dom
// @vitest-environment-options {"url": "https://8d69f274fbd881fa6e81809919718729.corp.example/"}
// Joining a system the person has, from another desk (docs/relay.md
// "Joining a device"): Add a device offers one link (the system's own
// origin with the code in the fragment) and its QR; that origin takes the
// code from the address at once and goes into the join with it filled; a
// code at another system's address joins nothing; the switcher's and the
// landing page's "Join one I have" keep only a name and an address and go
// to the system's own origin, under any apex. And the code is nowhere it
// must not be: no query, no request, no log, no other origin's storage,
// not in the address once taken.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderSVG } from "uqr";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const HERE = "8d69f274fbd881fa6e81809919718729"; // this page's system (corp)
const OTHER = "0123456789abcdef0123456789abcdef"; // the personal one, under another apex
const OTHER_URL = `https://${OTHER}.beta.dun.example`;
const CODE = "7-guitar-orbit-velvet";
const ARRIVAL = new Uint8Array(32).fill(3); // the arriving device's key

// ---- the relay's pairing: a code issued, a claim made (each test drives it)

let ctl: { accept: (v: any) => void };
const claims: [string, { nameplate: number; code: string }][] = [];
/** Each claim's channel: what this device sent on it, and whether it closed. */
const chans: { sent: any[]; closed: boolean }[] = [];
vi.mock("./pair", async (orig) => {
  const real: any = await orig();
  return {
    ...real,
    issue: async () => {
      let accept!: (v: any) => void;
      const p = new Promise((res) => (accept = res));
      ctl = { accept };
      return { code: CODE, nameplate: 7, expires: Date.now() + 10 * 60_000, accept: () => p, cancel: () => {} };
    },
    claim: async (relay: string, c: { nameplate: number; code: string }) => {
      claims.push([relay, c]);
      const ch = { sent: [] as any[], closed: false, send: async (v: any) => void ch.sent.push(v), close: () => void (ch.closed = true) };
      chans.push(ch);
      return ch;
    },
  };
});

// The issuer's side and the joiner's: real (the label checks are tested
// on them below) unless a test swaps them.
let fakeIssuer = false;
const joins: [string, string | undefined][] = [];
let refuseJoin: (e: Error) => void = () => {};
let leave: (why: string) => void = () => {}; // the arriving device gives up (the fake issuer's gone)
let joining: any = null; // the fake join's JoinState
vi.mock("./flows", async (orig) => {
  const real: any = await orig();
  return {
    ...real,
    issuerPending: (...a: any[]) =>
      fakeIssuer
        ? Promise.resolve({ hello: { t: "hello", kind: "device", name: "Chrome at work", sign: btoa(String.fromCharCode(...ARRIVAL)), dh: "", label: HERE }, first: false, ask: () => ({ op: "add", kind: "device", key: "a2V5", dh: "ZGg=", name: "Chrome at work" }), admit: async () => {}, refuse: async () => {}, gone: new Promise<string>((res) => (leave = res)) })
        : real.issuerPending(...a),
    joinAsDevice: (...a: any[]) => {
      if (!fakeIssuer) return real.joinAsDevice(...a);
      joins.push([a[2], a[3]]);
      joining = a[4];
      return new Promise((_, rej) => (refuseJoin = rej)); // waits for the issuer's approval (or its refusal)
    },
  };
});

const app = await import("./app");
const flows = await import("./flows");
const { keyPrint, relaySystemID } = await import("./system");
const { generate } = await import("./devkey");
const { scanOrigin } = await import("./isolation");
const { Dialogs, Onboard } = await import("./ui");
const { SystemSwitch } = await import("../nav/SystemSwitch");
const { Landing } = await import("../shell/Landing");
const systems = await import("../shell/systems");

// ---- what leaves the page: every request, socket and log line, recorded

let sent: string[] = [];
let logged: string[] = [];
let went: string[] = [];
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
/** The join waits for the other device: words, this device's key and name, Cancel; no field and no Join. */
async function waiting() {
  // The join reaches the other device after this device's key is made: more than a flush on a busy box.
  // Each look renders first (act); the test's deadline ends the wait (testsetup.ts).
  await vi.waitFor(async () => {
    await act(async () => {});
    expect(joins.length > 0 && !!el.querySelector(".sysJoinWait .mono")).toBe(true);
  });
  const mine = await keyPrint((await app.deviceKeys()).sign.pub);
  expect(mine).toMatch(/^[0-9a-f]{4} [0-9a-f]{4} [0-9a-f]{4} [0-9a-f]{4}$/);
  const w = el.querySelector(".sysJoinWait") as HTMLElement;
  expect(w, "the waiting view").toBeTruthy();
  expect([...w.querySelectorAll("p")].map((p) => p.textContent)).toEqual([
    "Waiting for the other device to approve.",
    `It shows this device's key: ${mine}. If it doesn't, don't approve.`,
    `This device: ${joins[0][0]}. You can rename it in Devices later.`, // the name it joins under
  ]);
  expect(el.querySelector("input, form")).toBeNull();
  expect(button("Join")).toBeUndefined();
  expect(button("Cancel")).toBeTruthy();
}

/** Nothing that left the page, or was logged, or is kept at this origin (but the list's address) carries the code or its words. */
async function codeNowhere() {
  const needles = [CODE, ...CODE.split("-").slice(1)];
  for (const s of [...sent, ...logged]) for (const n of needles) expect(s, "a request or a log line").not.toContain(n);
  expect(await scanOrigin(needles)).toEqual([]);
  expect(location.href).not.toContain(CODE);
}

beforeEach(async () => {
  sent = [];
  logged = [];
  went = [];
  claims.length = 0;
  chans.length = 0;
  joins.length = 0;
  fakeIssuer = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (u: any, init?: any) => {
    sent.push(String(u) + " " + JSON.stringify(init ?? {}));
    return new Response("", { status: 200 });
  });
  (globalThis as any).WebSocket = class {
    constructor(u: string) {
      sent.push("ws " + u);
      throw new Error("no sockets here");
    }
  };
  for (const k of ["log", "info", "warn", "error", "debug"] as const) vi.spyOn(console, k).mockImplementation((...a: unknown[]) => void logged.push(a.map(String).join(" ")));
  vi.spyOn(location, "assign").mockImplementation((h: string | URL) => void went.push(String(h)));
  const { keys } = await generate();
  vi.spyOn(app, "deviceKeys").mockResolvedValue(keys);
  vi.spyOn(app, "memberKey").mockResolvedValue(undefined);
  const made = await flows.createSystem("Work", "Chrome at work", keys, location.origin);
  app.testSet({ on: true, sys: made.sys, relaySys: HERE, label: HERE, hosts: [{ label: "pi5" } as any], dialog: null, join: null, create: null });
});
afterEach(() => {
  if (root) act(() => root.unmount());
  el?.remove();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
  app.testSet({ on: false, sys: null, dialog: null, join: null, label: "" });
});

describe("Add a device: one link, its QR, and the address and code apart", () => {
  it("the link is this system's origin with the code in the fragment, never a query", () => {
    const link = systems.joinLink(location.origin, CODE);
    expect(link).toBe(`https://${HERE}.corp.example/#join=${CODE}`);
    const u = new URL(link);
    expect(u.search).toBe("");
    expect(u.pathname).toBe("/");
    expect(u.hash).toBe(`#join=${CODE}`);
    // Spaces or capitals as typed are the same code; not a system's address, or not a code, is none.
    expect(systems.joinLink(location.origin + "/some/path?x=1", " 7 Guitar orbit-velvet ")).toBe(link);
    expect(() => systems.joinLink("https://corp.example", CODE)).toThrow();
    expect(() => systems.joinLink(location.origin, "guitar-orbit")).toThrow();
  });

  it("shows the link, the QR of that link marked scan, the address and the code; then the device asks to be approved here, its key shown; if it gives up, the dialog says so and offers Close only", async () => {
    app.openDialog({ kind: "addDevice" });
    await shown(<Dialogs />);
    const link = `https://${HERE}.corp.example/#join=${CODE}`;
    expect(el.querySelector('[aria-label="The link to open"]')!.textContent).toBe(link);
    const qr = (html: string) => /<path[^>]* d="([^"]+)"/.exec(html)![1];
    // The QR's link joins at once (scan=1); the link shown and copied, which a mail or chat scanner may open, does not.
    expect(qr(el.querySelector('[aria-label="The link\'s QR code"]')!.innerHTML)).toBe(qr(renderSVG(`${link}&scan=1`, { ecc: "M", border: 2 })));
    expect(el.querySelector('[aria-label="The address to open"]')!.textContent).toBe(location.origin);
    expect(el.querySelector('[aria-label="The code"]')!.textContent).toBe(CODE);
    expect(el.textContent).toContain("The code works once and expires in");
    expect(button("Copy the link")).toBeTruthy();
    // The new device arrives: the person approves it here (the authenticator or a passkey), or refuses it.
    fakeIssuer = true;
    await act(async () => ctl.accept({}));
    await flush();
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(el.textContent).toContain("Chrome at work wants to join Work");
      expect(el.textContent).toContain(`Its key: ${await keyPrint(ARRIVAL)}. The new device shows the same`);
    });
    expect(button("Refuse")).toBeTruthy();
    expect([...el.querySelectorAll("button")].some((b) => b.textContent?.trim() === "Add the device")).toBe(true);
    // It gives up while the person decides: the dialog says so, Close only, nothing to approve.
    await act(async () => leave(flows.GAVE_UP));
    await flush();
    expect(el.querySelector('.sysDialog [role="status"]')!.textContent).toBe("Chrome at work gave up the join.");
    expect([...el.querySelectorAll(".sysDialog button")].map((b) => b.textContent?.trim())).toEqual(["Close"]);
    expect(el.querySelector("#approveCode")).toBeNull();
    // The code went nowhere: the issue is the relay's (mocked here), nothing else was asked.
    for (const s of sent) expect(s).not.toContain(CODE);
    for (const s of logged) expect(s).not.toContain(CODE);
  });
});

describe("the system's origin, opened with the link", () => {
  it("takes the code from the address at once, history included, and opens the join with it filled", async () => {
    const before = history.length;
    history.replaceState(null, "", `/#join=${CODE}`);
    expect(location.hash).toBe(`#join=${CODE}`);
    const c = systems.takeJoin();
    expect(c).toEqual({ code: CODE, scan: false });
    expect(location.hash).toBe("");
    expect(location.href).toBe(`https://${HERE}.corp.example/`);
    expect(history.length).toBe(before); // replaced, not pushed: no entry keeps it
    expect(JSON.stringify(history.state)).not.toContain(CODE);
    // A second look finds nothing; a fragment that is not a code is still taken away.
    expect(systems.takeJoin()).toBeNull();
    history.replaceState(null, "", "/#join=not-a-code");
    expect(systems.takeJoin()).toBeNull();
    expect(location.hash).toBe("");

    // No system in this browser yet, at its own origin: Join, the code filled, Join focused.
    app.testSet({ sys: null, phase: "setup", join: c });
    await shown(<Onboard />);
    expect(el.textContent).toContain("Join this system");
    expect((el.querySelector("#joinCode") as HTMLInputElement).value).toBe(CODE);
    expect(el.textContent).toContain("The code came with the link");
    expect(document.activeElement?.textContent?.trim()).toBe("Join");
    fakeIssuer = true;
    await click("Join");
    await waiting();
    // Claimed at this origin's own relay, as this origin's label: the issuer checks it.
    expect(claims).toEqual([[location.origin, { nameplate: 7, words: ["guitar", "orbit", "velvet"], code: CODE }]]);
    expect(joins.map((j) => j[1])).toEqual([HERE]);
    expect(app.get().join).toBeNull(); // used once
    await codeNowhere();
  });

  it("from the QR (scan=1) joins at once, no Join press, and shows this device's key to match", async () => {
    history.replaceState(null, "", `/#join=${CODE}&scan=1`);
    const c = systems.takeJoin();
    expect(c).toEqual({ code: CODE, scan: true });
    expect(location.hash).toBe("");
    app.testSet({ sys: null, phase: "setup", join: c });
    fakeIssuer = true;
    await shown(<Onboard />);
    await waiting();
    expect(claims).toEqual([[location.origin, { nameplate: 7, words: ["guitar", "orbit", "velvet"], code: CODE }]]);
    expect(joins.map((j) => j[1])).toEqual([HERE]);
    expect(app.get().join).toBeNull();
    await codeNowhere();
  });

  it("Cancel while it waits tells the other device, closes the pairing, and shows the form again", async () => {
    history.replaceState(null, "", `/#join=${CODE}&scan=1`);
    app.testSet({ sys: null, phase: "setup", join: systems.takeJoin() });
    fakeIssuer = true;
    await shown(<Onboard />);
    await waiting();
    await click("Cancel");
    expect(chans[0].sent).toEqual([{ t: "error", error: "the new device gave up the join" }]);
    expect(chans[0].closed).toBe(true);
    expect((el.querySelector("#joinCode") as HTMLInputElement).value).toBe(CODE);
    expect(button("Join")).toBeTruthy();
    expect(el.querySelector(".err")).toBeNull();
    // The refusal that the closed channel brings after is not shown: the person gave it up.
    await act(async () => refuseJoin(new Error("the other side left")));
    await flush();
    expect(el.querySelector(".err")).toBeNull();
  });

  it("while the other device is approving, the view says so and offers no Cancel; when it waits again, Cancel is back", async () => {
    history.replaceState(null, "", `/#join=${CODE}&scan=1`);
    app.testSet({ sys: null, phase: "setup", join: systems.takeJoin() });
    fakeIssuer = true;
    await shown(<Onboard />);
    await waiting();
    await act(async () => {
      joining.state = "approving";
      joining.changed("approving");
    });
    expect(el.querySelector('.sysJoinWait [role="status"]')!.textContent).toBe("The other device is approving.");
    expect(button("Cancel")).toBeUndefined();
    expect(joining.cancel()).toBe(false); // refused: the approval may be at the host already
    expect(chans[0].sent).toEqual([]);
    await act(async () => {
      joining.state = "waiting";
      joining.changed("waiting");
    });
    expect(el.querySelector('.sysJoinWait [role="status"]')!.textContent).toBe("Waiting for the other device to approve.");
    await click("Cancel");
    expect(chans[0].sent).toEqual([{ t: "error", error: "the new device gave up the join" }]);
    expect(button("Join")).toBeTruthy();
  });

  it("a refusal shows the form again with the reason", async () => {
    history.replaceState(null, "", `/#join=${CODE}&scan=1`);
    app.testSet({ sys: null, phase: "setup", join: systems.takeJoin() });
    fakeIssuer = true;
    await shown(<Onboard />);
    await waiting();
    await act(async () => refuseJoin(new Error("the other device refused")));
    await flush();
    expect(el.querySelector(".err")!.textContent).toBe("the other device refused");
    expect(button("Join")).toBeTruthy();
    expect(el.querySelector("#joinCode")).toBeTruthy();
  });

  it("the copied link, without scan, waits for the Join press", async () => {
    history.replaceState(null, "", `/#join=${CODE}`);
    app.testSet({ sys: null, phase: "setup", join: systems.takeJoin() });
    fakeIssuer = true;
    await shown(<Onboard />);
    expect(claims).toEqual([]);
    expect(joins).toEqual([]);
    expect(button("Join")).toBeTruthy();
  });

  it("a pasted link marked scan goes on without it: a pasted code keeps the Join press", () => {
    const got = systems.parseJoin(`${OTHER_URL}/#join=${CODE}&scan=1`);
    expect(got).toEqual({ url: OTHER_URL, code: CODE });
    const to: string[] = [];
    systems.joinAt("Personal", OTHER_URL, CODE, (h) => to.push(h));
    expect(to).toEqual([`${OTHER_URL}/#join=${CODE}`]);
  });
});

describe("a code at another system's address joins nothing", () => {
  /** Two ends of a pairing channel, in memory. */
  function pair() {
    const q: [any[], any[]] = [[], []];
    const w: [(() => void)[], (() => void)[]] = [[], []];
    const end = (me: 0 | 1) => ({
      /** What this end sent (unread by the other). */
      outbox: q[1 - me],
      async send(v: unknown) {
        q[1 - me].push(JSON.parse(JSON.stringify(v)));
        w[1 - me].splice(0).forEach((f) => f());
      },
      async recv() {
        while (!q[me].length) await new Promise<void>((r) => w[me].push(r));
        return q[me].shift();
      },
      /** The join number: one for both ends (PairChannel.number). */
      number: async () => "42",
      close() {},
    });
    return [end(0), end(1)] as const;
  }

  it("the issuer sees a device that gives up while the person decides; not one it refused, nor one that joined", async () => {
    const sys = app.get().sys!;
    const keys = await app.deviceKeys();
    const hello = (n: number) => ({ t: "hello", kind: "device", name: "Chrome at work", sign: btoa(String.fromCharCode(...new Uint8Array(32).fill(n))), dh: btoa(String.fromCharCode(...new Uint8Array(32).fill(n + 1))), label: "" });
    const [iss, dev] = pair();
    await dev.send(hello(5));
    const p = await flows.issuerPending(iss as any, sys, keys, app.sysOps, async () => {});
    await dev.send({ t: "error", error: flows.GAVE_UP });
    expect(await p.gone).toBe(flows.GAVE_UP);
    // Refused here: what follows is no news.
    const [iss2, dev2] = pair();
    await dev2.send(hello(7));
    const p2 = await flows.issuerPending(iss2 as any, sys, keys, app.sysOps, async () => {});
    let said = "";
    void p2.gone.then((w) => (said = w));
    await p2.refuse();
    await dev2.send({ t: "error", error: flows.GAVE_UP });
    await flush();
    expect(said).toBe("");
  });

  describe("a cancel and an approval at once: the new device decides (docs/relay.md P8)", () => {
    /** A system with a host (a device is approved at it), a joiner on the other end, and a fake host that records each change it makes. */
    async function setup() {
      const base = app.get().sys!;
      const sys = { ...base, members: [...base.members, { kind: "host" as const, key: btoa(String.fromCharCode(...new Uint8Array(32).fill(9))), dh: btoa(String.fromCharCode(...new Uint8Array(32).fill(10))), name: "pi5" }] };
      const made: unknown[] = [];
      const ops = {
        async change(ask: unknown, _a: unknown, gate?: () => Promise<unknown>) {
          if (gate) await gate(); // the approval leaves for the host after this
          made.push(ask);
          return { approved: { hash: "", summary: "", method: "totp" }, at: "mbox" };
        },
        logAt: async () => ({ entries: [] }),
        carry: async () => {},
      };
      const { keys: dk } = await generate();
      const [iss, dev] = pair();
      const js = new flows.JoinState();
      const states: string[] = [];
      let seen: (s: string) => void = () => {};
      js.changed = (s) => {
        states.push(s);
        seen(s);
      };
      const became = (s: string) => new Promise<void>((res) => (states.includes(s) ? res() : (seen = (x) => x === s && res())));
      const joined = flows.joinAsDevice(dev as any, dk, "phone", undefined, js);
      joined.catch(() => {});
      const p = await flows.issuerPending(iss as any, sys, await app.deviceKeys(), ops as any, async () => {});
      expect(p.needsNumber).toBe(true); // today's joiner shows the number (increment d)
      expect(await p.checkNumber("42")).toBe(true);
      return { p, js, made, joined, became };
    }

    it("the joiner cancels, then the approval comes: refused, the host is not asked, nothing is added", async () => {
      const { p, js, made } = await setup();
      expect(p.hello.commit).toBe(true);
      expect(js.cancel()).toBe(true);
      expect(await p.gone).toBe(flows.GAVE_UP);
      await expect(p.confirm({ totp: "123456" })).rejects.toThrow("phone gave up the join: nothing was added.");
      expect(made).toEqual([]);
      expect(js.state).toBe("cancelled");
    });

    it("the joiner cancels as the approval starts, before the issuer has read it: refused, nothing is added", async () => {
      const { p, js, made } = await setup();
      expect(js.cancel()).toBe(true);
      await expect(p.confirm({ totp: "123456" })).rejects.toThrow(/gave up the join: nothing was added/);
      expect(made).toEqual([]);
    });

    it("the approval asks first: the joiner's Cancel is refused from then, and it joins", async () => {
      const { p, js, made, joined, became } = await setup();
      const done = p.confirm({ totp: "123456" });
      await became("approving");
      expect(js.cancel()).toBe(false);
      expect(js.state).toBe("approving");
      const sys = await done;
      expect(made).toHaveLength(1);
      expect((await joined).id).toBe(sys.id);
    });

    it("the host refuses the approval (the gate's release, refused): the joiner waits again, and its Cancel works", async () => {
      const { p, js, made, became } = await setup();
      const release = await p.commit();
      expect(js.state).toBe("approving");
      expect(js.cancel()).toBe(false);
      await release(true);
      await became("waiting");
      expect(js.state).toBe("waiting");
      expect(js.cancel()).toBe(true);
      expect(await p.gone).toBe(flows.GAVE_UP);
      expect(made).toEqual([]);
    });

    it("the approval's outcome is unknown (the gate's release, not refused): the pairing closes, and no retry says nothing was added", async () => {
      const { p } = await setup();
      const release = await p.commit();
      await release(false);
      await expect(p.commit()).rejects.toThrow("This pairing is closed: start again with a new code.");
    });
  });

  it("the issuer refuses a device whose page is another system's", async () => {
    const sys = app.get().sys!;
    const [iss, dev] = pair();
    await dev.send({ t: "hello", kind: "device", name: "Chrome at work", sign: "a2V5", dh: "ZGg=", label: OTHER });
    await expect(flows.issuerPending(iss as any, sys, await app.deviceKeys(), app.sysOps, async () => {})).rejects.toThrow(/another system's address: nothing was added/);
    expect(await dev.recv()).toEqual({ t: "refuse", error: expect.stringMatching(/another system/) });
  });

  it("the joining device refuses a system that is not its page's", async () => {
    const sys = app.get().sys!;
    expect(await relaySystemID(sys.id)).not.toBe(OTHER);
    const { keys } = await generate();
    const [iss, dev] = pair();
    const me = { kind: "device", key: btoa(String.fromCharCode(...keys.sign.pub)), dh: btoa(String.fromCharCode(...keys.dh.pub)), name: "phone" };
    await iss.send({ t: "join", relay: location.origin, system: { id: sys.id, name: sys.name, members: [...sys.members, me] } });
    await expect(flows.joinAsDevice(dev as any, keys, "phone", OTHER)).rejects.toThrow(/for another system/);
    expect(dev.outbox.map((m) => m.t)).toEqual(["hello", "error"]); // never "done": nothing joined
    expect(dev.outbox[0].label).toBe(OTHER);
  });
});

describe("Join one I have: from the switcher and from the landing page", () => {
  it("the switcher asks Join or Make; Join keeps a name and an address only, under another apex, and goes there", async () => {
    await shown(<SystemSwitch />);
    await act(async () => (el.querySelector(".sysSwitchCur") as HTMLButtonElement).click());
    await flush();
    await click("Add a system…");
    expect(button("Join one I have")).toBeTruthy();
    await vi.waitFor(() => expect(button("Make a new one")).toBeTruthy()); // the apex makes its own origins (asked once)
    const asked = [...sent];
    await click("Join one I have");
    await type("#joinLink", `${OTHER_URL}/some/where?q=1#join=${CODE}`);
    await type("#joinName", "Personal");
    await submit();
    // To the system's own origin, the code in the fragment only.
    expect(went).toEqual([`${OTHER_URL}/#join=${CODE}`]);
    expect(systems.known()).toEqual([{ name: "Personal", url: OTHER_URL }]);
    expect(sent).toEqual(asked); // nothing was sent from here for the join
    // The other system's label only in the list; the code nowhere at this origin.
    expect(await scanOrigin([OTHER], [{ where: "localStorage[dun.systems]", needles: [OTHER] }])).toEqual([]);
    await codeNowhere();

    // Kept in this switcher: switching back is one plain navigation, carrying nothing.
    await act(async () => (el.querySelector(".sysSwitchCur") as HTMLButtonElement).click());
    await act(async () => (el.querySelector(".sysSwitchCur") as HTMLButtonElement).click());
    await flush();
    await click("Personal");
    expect(went[1]).toBe(`${OTHER_URL}/`);
  });

  it("the landing page's Join takes the address and the code apart", async () => {
    await shown(<Landing apex="corp.example" />);
    expect(button("Make a new one")).toBeTruthy();
    await click("Join one I have");
    await type("#joinLink", `${OTHER}.beta.dun.example`); // no scheme: this page's
    await type("#joinCodeHere", "7 Guitar Orbit Velvet");
    await type("#joinName", "Personal");
    await submit();
    expect(went).toEqual([`${OTHER_URL}/#join=${CODE}`]);
    expect(systems.known()).toEqual([{ name: "Personal", url: OTHER_URL }]);
    await codeNowhere();
  });

  it("says what is wrong, and keeps and sends nothing", async () => {
    await shown(<Landing apex="corp.example" />);
    await click("Join one I have");
    await type("#joinName", "Personal");
    for (const [link, code, says] of [
      ["https://evil.example/#join=" + CODE, "", "That is the app's address. Open Add a device on a device already in the system"],
      ["beta.dun.example", CODE, "That is the app's address"], // the apex and a code: no lookup at the relay
      [OTHER_URL, "", "The code too"],
      [OTHER_URL, "guitar orbit", "A code is a number and three words"],
      [`${OTHER_URL}/?join=${CODE}`, "", "The code too"], // a query is not where a code goes
      [location.origin + "/#join=" + CODE, "", "this system's own address"],
    ]) {
      await type("#joinLink", link);
      await type("#joinCodeHere", code);
      await submit();
      expect(el.querySelector(".err")?.textContent).toContain(says);
    }
    expect(went).toEqual([]);
    expect(systems.known()).toEqual([]);
    await codeNowhere(); // the apex's refusal asked the relay nothing
  });
});
