// @vitest-environment happy-dom
// Reconnecting is quick (acp.ts): a short backoff capped at RETRY_MAX_MS,
// a hung dial dropped, and a dial at once when the tab or network returns.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AcpConn, DIAL_TIMEOUT_MS, dialBound, nextRetry, RETRY_FIRST_MS, RETRY_MAX_MS } from "./acp";

class FakeWS {
  static all: FakeWS[] = [];
  static CONNECTING = 0;
  static OPEN = 1;
  readyState = 0;
  onopen: any;
  onclose: any;
  private ls: Record<string, (() => void)[]> = {};
  constructor(public url: string) {
    FakeWS.all.push(this);
  }
  addEventListener(t: string, f: () => void) {
    (this.ls[t] ??= []).push(f);
  }
  sent: any[] = [];
  onmessage: any;
  send(s: string) {
    this.sent.push(JSON.parse(s));
  }
  close() {
    this.readyState = 3;
    for (const f of this.ls.close ?? []) f();
    this.onclose?.();
  }
}

describe("reconnect", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    FakeWS.all = [];
    vi.stubGlobal("WebSocket", FakeWS);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("the wait doubles from RETRY_FIRST_MS to at most RETRY_MAX_MS", () => {
    let ms = RETRY_FIRST_MS;
    const seen = [ms];
    for (let i = 0; i < 8; i++) seen.push((ms = nextRetry(ms)));
    expect(seen[0]).toBe(250);
    expect(Math.max(...seen)).toBe(RETRY_MAX_MS);
    expect(seen.slice(0, 5)).toEqual([250, 500, 1000, 2000, 4000]);
  });

  it("a hung dial is dropped and dialled again; the tab coming back dials at once", () => {
    const c = new AcpConn("fake @ box", { state: () => {}, notify: () => {}, request: async () => null } as any, "ws://x/acp");
    c.start();
    expect(FakeWS.all.length).toBe(1);
    vi.advanceTimersByTime(DIAL_TIMEOUT_MS); // never opened: closed
    expect(c.state).toBe("closed");
    vi.advanceTimersByTime(RETRY_FIRST_MS);
    expect(FakeWS.all.length).toBe(2);
    FakeWS.all[1].close(); // fails again: waits 500 ms
    expect(FakeWS.all.length).toBe(2);
    window.dispatchEvent(new Event("online")); // the network came back: now
    expect(FakeWS.all.length).toBe(3);
    c.stop();
  });

  it("initialize asks for the host-wide pushes as pushes() says; askPushes asks again when it changes (model/live.ts)", async () => {
    let want = true;
    const c = new AcpConn("fake @ box", { state: () => {}, notify: () => {}, request: async () => null } as any, "ws://x/acp", () => want);
    c.start();
    const ws = FakeWS.all[0];
    const answer = async () => {
      const m = ws.sent.at(-1);
      ws.onmessage({ data: JSON.stringify({ jsonrpc: "2.0", id: m.id, result: { protocolVersion: 1 } }) });
      for (let i = 0; i < 5; i++) await Promise.resolve();
      return m;
    };
    ws.readyState = 1;
    ws.onopen();
    const first = await answer();
    expect(first.method).toBe("initialize");
    expect(first.params.clientCapabilities._meta).toEqual({ "dunacp/sessions": true });
    expect(c.state).toBe("open");
    await c.askPushes(); // nothing changed: nothing sent
    expect(ws.sent).toHaveLength(1);
    want = false;
    const asked = c.askPushes();
    const second = await answer();
    await asked;
    expect(second.method).toBe("initialize");
    expect(second.params.clientCapabilities._meta).toEqual({});
    c.stop();
  });

  // Carl 2026-12-28, "delayed messages and slowness when reloading
  // sessions": a host whose gateway answers an ACP WebSocket in 12 s (a
  // big session replay ahead of it in the tunnel). With the 8 s dial bound
  // on a tunnel stream it never connected: each dial was dropped at 8 s
  // and made again, every one more work for the host. Inside a tunnel the
  // tunnel says when the host is lost; the stream waits for its answer.
  it("a stream inside a host's tunnel waits for a slow host: one dial, then open", async () => {
    class TunnelWS extends FakeWS {
      readonly tunneled = true;
    }
    vi.stubGlobal("WebSocket", TunnelWS);
    expect(dialBound(new TunnelWS("tunnel:/a") as unknown as WebSocket)).toBe(0);
    expect(dialBound(new FakeWS("ws://x") as unknown as WebSocket)).toBe(DIAL_TIMEOUT_MS);
    FakeWS.all = [];
    const states: string[] = [];
    const c = new AcpConn("fake @ slow", { state: (s: string) => states.push(s), notify: () => {}, request: async () => null } as any, "ws://x/acp");
    c.start();
    vi.advanceTimersByTime(12_000); // the host answers at 12 s
    expect(FakeWS.all).toHaveLength(1);
    const ws = FakeWS.all[0];
    ws.readyState = 1;
    ws.onopen();
    const m = ws.sent.at(-1);
    ws.onmessage({ data: JSON.stringify({ jsonrpc: "2.0", id: m.id, result: { protocolVersion: 1 } }) });
    for (let i = 0; i < 5; i++) await Promise.resolve();
    expect(c.state).toBe("open");
    expect(states.filter((s) => s === "closed")).toHaveLength(0); // never dropped: no session reload
    c.stop();
  });
});
