// @vitest-environment happy-dom
// A port forwarded to this machine (preview/forward.ts): this machine's
// dun-acp listens, and the desk pipes each connection to the remote port.

import { afterEach, describe, expect, it, vi } from "vitest";

class FakeWS {
  static all: FakeWS[] = [];
  readyState = 0;
  binaryType = "blob";
  sent: unknown[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(public url: string) {
    FakeWS.all.push(this);
  }
  send(d: unknown) {
    if (this.readyState !== 1) throw new Error("not open");
    this.sent.push(d);
  }
  close() {
    if (this.readyState === 3) return;
    this.readyState = 3;
    this.onclose?.();
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  recv(data: unknown) {
    this.onmessage?.({ data });
  }
}
const sock = (part: string) => FakeWS.all.filter((w) => w.url.includes(part));

vi.mock("../net", () => ({ gwSocket: (u: string) => new FakeWS(u) }));
vi.mock("../relay/app", () => ({
  active: () => true,
  get: () => ({ hosts: [{ label: "box" }, { label: "laptop" }] }),
  hostByLabel: (h: string) => ({ direct: { state: h === "laptop" ? "connected" : "none" } }),
}));
const fwd = await import("./forward");

afterEach(() => {
  for (const f of fwd.forwards()) fwd.closeForward(f.key);
  FakeWS.all = [];
  vi.useRealTimers();
});

const bytes = (s: string) => new TextEncoder().encode(s).buffer;

describe("forwarding a port", () => {
  it("listens on this machine's dun-acp and pipes each connection to the remote port", async () => {
    expect(fwd.localHost()).toBe("laptop");
    expect(fwd.canForward("box")).toBe(true);
    expect(fwd.canForward("laptop")).toBe(false); // its own ports open directly (local.ts)
    const p = fwd.forwardPort("box", 5173);
    const [ln] = sock("/forward/listen");
    expect(ln.url).toContain("/h/laptop/forward/listen?any=1&port=5173");
    ln.open();
    ln.recv(JSON.stringify({ port: 5174 })); // 5173 was taken here
    expect(await p).toBe(5174);
    expect(fwd.forwardOf("box", 5173)).toMatchObject({ bound: 5174, local: "laptop", conns: 0 });

    ln.recv(JSON.stringify({ conn: "c1" }));
    const [near] = sock("/h/laptop/forward/conn?id=c1");
    const [far] = sock("/h/box/forward/dial?port=5173");
    expect(near.binaryType).toBe("arraybuffer");
    near.open();
    near.recv(bytes("GET / HTTP/1.1\r\n")); // before the far end opens: held
    expect(far.sent).toEqual([]);
    far.open();
    expect(far.sent.length).toBe(1);
    far.recv(bytes("HTTP/1.1 200 OK\r\n"));
    expect(near.sent.length).toBe(1);
    expect(fwd.forwardOf("box", 5173)!.conns).toBe(1);

    far.close(); // the app's server hung up: so does the browser's side
    expect(near.readyState).toBe(3);
    expect(fwd.forwardOf("box", 5173)!.conns).toBe(0);
  });

  it("is reused, and closes on its own after a while with no connection", async () => {
    vi.useFakeTimers();
    const p = fwd.forwardPort("box", 3000);
    const again = fwd.forwardPort("box", 3000);
    expect(sock("/forward/listen").length).toBe(1);
    const [ln] = sock("/forward/listen");
    ln.open();
    ln.recv(JSON.stringify({ port: 3000 }));
    expect(await p).toBe(3000);
    expect(await again).toBe(3000);
    vi.advanceTimersByTime(fwd.forwardIdle - 1);
    expect(fwd.forwardOf("box", 3000)).toBeTruthy();
    vi.advanceTimersByTime(1);
    expect(fwd.forwardOf("box", 3000)).toBeUndefined();
    expect(ln.readyState).toBe(3);
  });

  it("fails when this machine's dun-acp cannot listen", async () => {
    const p = fwd.forwardPort("box", 80);
    sock("/forward/listen")[0].close();
    await expect(p).rejects.toThrow("could not listen for localhost:80");
    expect(fwd.forwards()).toEqual([]);
  });

  it("opens the tab at once and sends it to the port", async () => {
    const tab = { opener: 1, location: { href: "about:blank" }, close: vi.fn() };
    const opened = vi.spyOn(window, "open").mockImplementation(() => tab as any);
    const p = fwd.openForwarded("box", 8080, "/admin");
    expect(opened).toHaveBeenCalledTimes(1); // in the click, before any await
    const [ln] = sock("/forward/listen");
    ln.open();
    ln.recv(JSON.stringify({ port: 8080 }));
    await p;
    expect(tab.opener).toBeNull();
    expect(tab.location.href).toBe("http://localhost:8080/admin");
    opened.mockRestore();
  });
});

describe("a page from the host's browser, in this one", () => {
  it("is direct for the web and this machine's ports, forwarded for another host's", () => {
    expect(fwd.mineHow("box", "https://maps.example.com/x")).toBe("direct");
    expect(fwd.mineHow("laptop", "http://localhost:5173/")).toBe("direct"); // laptop is this machine
    expect(fwd.mineHow("box", "http://127.0.0.1:5173/a?b=1")).toBe("forward");
    expect(fwd.mineHow("box", "chrome://settings")).toBe("");
    expect(fwd.mineHow("box", "not a url")).toBe("");
  });

  it("forwards a port with its path, query and hash", async () => {
    const tab = { opener: 1, location: { href: "" }, close: vi.fn() };
    const opened = vi.spyOn(window, "open").mockImplementation(() => tab as any);
    const p = fwd.openMine("box", "http://localhost:4000/app?x=1#map");
    const [ln] = sock("/forward/listen");
    expect(ln.url).toContain("port=4000");
    ln.open();
    ln.recv(JSON.stringify({ port: 4000 }));
    await p;
    expect(tab.location.href).toBe("http://localhost:4000/app?x=1#map");
    opened.mockRestore();
  });
});
