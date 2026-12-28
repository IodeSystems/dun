// How long the host has been silent on what the desk sent (Session.waiting):
// the tunnel's measure of a slow host (docs/relay.md "What counts as lost").

import { afterEach, describe, expect, it, vi } from "vitest";
import { encodeFrame, FRAME_ACK, FRAME_DATA, Session } from "./session";

afterEach(() => {
  vi.useRealTimers();
});

describe("a slow host", () => {
  it("is measured from the oldest unacknowledged frame, reset by any frame the host sends, and nothing once all is acknowledged", () => {
    vi.useFakeTimers();
    const s = new Session();
    let pending = 0;
    s.onPending = () => pending++;
    s.attach({ send: () => {} }, 0);
    expect(s.waiting(Date.now())).toBe(0);
    s.send(new Uint8Array([1]));
    s.send(new Uint8Array([2]));
    expect(pending).toBe(1); // once, when the first frame starts waiting
    vi.advanceTimersByTime(12_000);
    expect(s.waiting(Date.now())).toBe(12_000);
    // The host sends a frame of its own (a replay's data) and acks the first only: heard from, so 0 again.
    s.receive(encodeFrame(FRAME_DATA, 1, 1, new Uint8Array([9])));
    expect(s.waiting(Date.now())).toBe(0);
    vi.advanceTimersByTime(3000);
    expect(s.waiting(Date.now())).toBe(3000);
    s.receive(encodeFrame(FRAME_ACK, 0, 2));
    expect(s.waiting(Date.now())).toBe(0);
    s.send(new Uint8Array([3]));
    expect(pending).toBe(2);
  });
});
