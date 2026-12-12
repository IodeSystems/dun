// @vitest-environment happy-dom
// Reconnecting is quick (acp.ts): a short backoff capped at RETRY_MAX_MS,
// a hung dial dropped, and a dial at once when the tab or network returns.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AcpConn, DIAL_TIMEOUT_MS, nextRetry, RETRY_FIRST_MS, RETRY_MAX_MS } from "./acp";

class FakeWS {
  static all: FakeWS[] = [];
  static CONNECTING = 0;
  static OPEN = 1;
  readyState = 0;
  onopen: any;
  onclose: any;
  onmessage: any;
  private ls: Record<string, (() => void)[]> = {};
  constructor(public url: string) {
    FakeWS.all.push(this);
  }
  addEventListener(t: string, f: () => void) {
    (this.ls[t] ??= []).push(f);
  }
  send() {}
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
});
