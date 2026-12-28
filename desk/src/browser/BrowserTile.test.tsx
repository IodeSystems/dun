// @vitest-environment happy-dom
// The browser tile holds the picture it was last given: a frame whose
// picture is the same one is not assigned to the img again, so a still page
// that keeps producing frames does not repaint and flicker (the owner's
// report: borders jumping and fuzzing on a page that is not changing). The
// metadata still updates, and a frame with a different picture is shown.
// Fed over a fake socket, as the gateway's serveViewer feeds it.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import { BrowserTile } from "./BrowserTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// The socket the tile dials, and what the test pushes into it.
let sockets: FakeWS[] = [];
class FakeWS {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  readyState = 1;
  onopen: ((ev: any) => void) | null = null;
  onclose: ((ev: any) => void) | null = null;
  onmessage: ((ev: { data: any }) => void) | null = null;
  sent: string[] = [];
  constructor(public url: string) {
    sockets.push(this);
  }
  send(m: string) {
    this.sent.push(m);
  }
  close() {
    this.readyState = 3;
    this.onclose?.({});
  }
}

vi.mock("../net", () => ({
  gwSocket: (url: string) => new FakeWS(url),
  gwFetch: async () => new Response("", { status: 404 }),
}));
vi.mock("../hosts", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../hosts")>()),
  hostPath: (host: string, route: string) => `/h/${host}/${route}`,
  wsURL: (path: string) => `wss://desk.test${path}`,
  sessionKey: (host: string, agent: string, sid: string) => `${host}/${agent}/${sid}`,
  winSessionKey: (w: any) => (w.kind === "session" ? `${w.host}/${w.agent}/${w.sessionId}` : ""),
}));
vi.mock("./open", () => ({
  pageTitles: new Map<string, string>(),
  openIn: () => {},
  reopen: () => {},
  browserWins: () => [],
  namedOf: (i: { browser?: string; profile?: string }) => i.browser || i.profile || undefined,
  namedWin: (w: { named?: string; profile?: string }) => w.named ?? w.profile,
}));

// The picture the img was given, counted by assignment: a tile that
// repaints a duplicate fails the count. happy-dom has no object URLs; the
// binary path only needs one to exist.
let srcSets = 0;
let blobs = 0;
const srcProto = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, "src")!;
const createObj = URL.createObjectURL;
const revokeObj = URL.revokeObjectURL;
beforeEach(() => {
  sockets = [];
  srcSets = 0;
  blobs = 0;
  (URL as any).createObjectURL = () => `blob:test/${++blobs}`;
  (URL as any).revokeObjectURL = () => {};
  Object.defineProperty(HTMLImageElement.prototype, "src", {
    configurable: true,
    get(this: HTMLImageElement) {
      return srcProto.get!.call(this);
    },
    set(this: HTMLImageElement, v: string) {
      srcSets++;
      srcProto.set!.call(this, v);
    },
  });
  store.set({
    host: "desk",
    hosts: [],
    conns: {},
    sessions: {},
    wins: { w1: { id: "w1", kind: "browser", host: "box", browser: "b1" } },
    phone: false,
    popout: null,
    sidenav: true,
    authed: true,
    auth: { oidc: false, session: false },
  });
});
afterEach(() => {
  Object.defineProperty(HTMLImageElement.prototype, "src", srcProto);
  (URL as any).createObjectURL = createObj;
  (URL as any).revokeObjectURL = revokeObj;
});

const WIN = { id: "w1", kind: "browser" as const, host: "box", browser: "b1" };
const META = { deviceWidth: 800, deviceHeight: 600, pageScaleFactor: 1, offsetTop: 0 };

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

/** Mounts the tile and returns its window socket. */
async function mount() {
  await act(async () => root.render(<BrowserTile win={WIN} focused={false} />));
  const ws = sockets[0];
  expect(ws).toBeTruthy();
  expect(ws.url).toContain("browser/windows/b1/ws");
  return ws;
}

/** The img inside the picture's box. */
const imgOf = () => host.querySelector(".bScreen img") as HTMLImageElement;

describe("BrowserTile frames", () => {
  it("a still page: the same frame message twice repaints once, box and attributes as they were", async () => {
    const ws = await mount();
    const img = imgOf();
    const box = img.parentElement!;
    const frame = { t: "frame", meta: META, data: "QUJD" };
    await act(async () => ws.onmessage!({ data: JSON.stringify(frame) }));
    expect(srcSets).toBe(1);
    expect(img.src).toBe("data:image/jpeg;base64,QUJD");
    // The picture's box (.bScreen, object-fit: contain) and the img's
    // attributes, as the first frame left them: duplicates change nothing.
    const held = { src: img.src, className: img.className, alt: img.alt, boxClass: box.className, boxStyle: box.getAttribute("style") };
    await act(async () => ws.onmessage!({ data: JSON.stringify(frame) }));
    await act(async () => ws.onmessage!({ data: JSON.stringify(frame) }));
    expect(srcSets).toBe(1); // the still page shows no flicker: no second paint
    expect(img.className).toBe(held.className);
    expect(img.alt).toBe(held.alt);
    expect(box.className).toBe(held.boxClass);
    expect(box.getAttribute("style")).toBe(held.boxStyle);
    expect(img.src).toBe(held.src);
  });

  it("a changed page: a frame with different data is shown, and its metadata is kept", async () => {
    const ws = await mount();
    const img = imgOf();
    const meta2 = { deviceWidth: 1024, deviceHeight: 768, pageScaleFactor: 2, offsetTop: 5 };
    // A state message so the person drives: the click below maps through
    // the metadata the tile kept.
    await act(async () => ws.onmessage!({ data: JSON.stringify({ t: "state", id: "b1", url: "https://x/", title: "X", loading: false, canGoBack: false, canGoForward: false, driver: "person", asks: [], acts: 0, acting: false, width: 800, height: 600 }) }));
    await act(async () => ws.onmessage!({ data: JSON.stringify({ t: "frame", meta: META, data: "QUJD" }) }));
    await act(async () => ws.onmessage!({ data: JSON.stringify({ t: "frame", meta: meta2, data: "REZH" }) }));
    expect(srcSets).toBe(2);
    expect(img.src).toBe("data:image/jpeg;base64,REZH");
    // The metadata still updates: the kept one is the last frame's, not the
    // first's — a click maps through it (toPage, input.ts). With meta2:
    // scale 1 over 1024x768, click at (0,10) is (0 - 0)/1 = 0 across,
    // (10 - 5 offsetTop) / 2 zoom = 2.5 down. With the first frame's meta
    // (800x600, zoom 1) the y would be 10.
    img.getBoundingClientRect = () => ({ left: 0, top: 0, width: 1024, height: 768, right: 1024, bottom: 768, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
    await act(async () => img.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, clientX: 0, clientY: 10, button: 0 })));
    const mouse = ws.sent.map((s) => JSON.parse(s)).find((m) => m.t === "mouse");
    expect(mouse).toBeTruthy();
    expect([mouse.x, mouse.y]).toEqual([0, 2.5]);
  });

  it("a binary frame whose JPEG is the same bytes is not painted twice either", async () => {
    const ws = await mount();
    const jpeg = new Uint8Array([1, 2, 3, 4, 5]);
    const buf = new ArrayBuffer(5 + 4 + jpeg.length);
    const dv = new DataView(buf);
    dv.setUint8(0, 1);
    dv.setUint32(1, 4);
    new Uint8Array(buf, 5, 4).set(new TextEncoder().encode("{}"));
    new Uint8Array(buf, 9).set(jpeg);
    await act(async () => ws.onmessage!({ data: buf }));
    await act(async () => ws.onmessage!({ data: buf }));
    expect(srcSets).toBe(1);
    expect(imgOf().src).toMatch(/^blob:/);
  });
});

describe("BrowserTile asks", () => {
  const state = (extra: object) => ({ t: "state", id: "b1", url: "https://x.example/", title: "X", loading: false, canGoBack: false, canGoForward: false, driver: "agent", agent: "fake", sessionId: "s1", asks: [], acts: 0, acting: false, width: 800, height: 600, ...extra });
  const rows = () => [...host.querySelectorAll(".bAsk .chRow .chLabel")].map((e) => e.textContent);

  it("script: Allow once first, then this site, all sites in this window, Refuse last; the third sends window", async () => {
    const ws = await mount();
    await act(async () => ws.onmessage!({ data: JSON.stringify(state({ asks: [{ id: "q1", kind: "script", origin: "https://x.example", detail: "1+1" }] })) }));
    expect(rows()).toEqual(["Allow once", "Allow for this site", "Allow all sites in this window", "Refuse"]);
    const all = [...host.querySelectorAll(".bAsk .chRow")].find((e) => e.textContent?.includes("Allow all sites")) as HTMLButtonElement;
    await act(async () => all.click());
    expect(ws.sent.map((s) => JSON.parse(s)).find((m) => m.t === "answer")).toEqual({ t: "answer", id: "q1", choice: "window" });
  });

  it("post: no all-sites answer", async () => {
    const ws = await mount();
    await act(async () => ws.onmessage!({ data: JSON.stringify(state({ asks: [{ id: "q2", kind: "post", origin: "https://y.example", detail: "POST https://y.example/" }] })) }));
    expect(rows()).toEqual(["Allow once", "Allow for this site", "Refuse"]);
  });

  it("a script run unasked over a filled password field: one line on the strip", async () => {
    const ws = await mount();
    await act(async () => ws.onmessage!({ data: JSON.stringify(state({ scriptNote: "Script ran on https://x.example with a filled password field on the page" })) }));
    expect(host.querySelector(".bWho .bScriptNote")?.textContent).toBe("Script ran on https://x.example with a filled password field on the page");
  });
});
