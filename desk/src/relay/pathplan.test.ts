import { describe, expect, it } from "vitest";
import { afterAttempt, afterDrop, afterNetworkChange, connectionChanged, freshRTC, idleRTC, kindOfAddress, netKind, pathLabel, rtcBackoff, rtcWhyNot, rtcWords, STABLE_MS, type RTCInput } from "./pathplan";

const input = (p: Partial<RTCInput> = {}): RTCInput => ({ open: true, path: "relay", preferRelay: false, offered: true, supported: true, rtc: freshRTC(), now: 1_000_000, ...p });

describe("when to try WebRTC", () => {
  it("tries a relayed host that offers it", () => {
    expect(rtcWhyNot(input())).toBeNull();
  });
  it("not while the tunnel is down, on loopback (shorter), on WebRTC already, or off", () => {
    expect(rtcWhyNot(input({ open: false }))).toMatch(/not open/);
    expect(rtcWhyNot(input({ path: "direct" }))).toMatch(/loopback/);
    expect(rtcWhyNot(input({ path: "webrtc" }))).toMatch(/already/);
    expect(rtcWhyNot(input({ preferRelay: true }))).toMatch(/relay/);
    expect(rtcWhyNot(input({ offered: false }))).toMatch(/offers none/);
    expect(rtcWhyNot(input({ supported: false }))).toMatch(/no WebRTC/);
    expect(rtcWhyNot(input({ rtc: { ...freshRTC(), state: "trying" } }))).toBe("busy");
  });
  it("backs off after failures: 5 s doubling to 5 min; a click goes past it", () => {
    expect([0, 1, 2, 3, 7, 20].map(rtcBackoff)).toEqual([0, 5000, 10000, 20000, 300000, 300000]);
    const failed = afterAttempt(freshRTC(), { ok: false, why: "ICE failed", ms: 10000 }, 1_000_000);
    expect(failed.fails).toBe(1);
    expect(rtcWhyNot(input({ rtc: failed, now: 1_000_000 + 4000 }))).toBe("backing off");
    expect(rtcWhyNot(input({ rtc: failed, now: 1_000_000 + 5000 }))).toBeNull();
    expect(rtcWhyNot(input({ rtc: failed, now: 1_000_000 + 1 }), true)).toBeNull();
    const twice = afterAttempt(failed, { ok: false, why: "ICE failed", ms: 10000 }, 1_000_000);
    expect(rtcWhyNot(input({ rtc: twice, now: 1_000_000 + 9000 }))).toBe("backing off");
  });
  it("a success keeps the network, and the failures until it has stayed up STABLE_MS", () => {
    const failed = afterAttempt(freshRTC(), { ok: false, why: "x", ms: 1 }, 1);
    const ok = afterAttempt(failed, { ok: true, why: "", ms: 180 }, 2, "lan");
    expect(ok).toMatchObject({ state: "connected", fails: 1, kind: "lan", ms: 180 });
    expect(rtcWords(ok)).toBe("connected (LAN, 180 ms)");
    expect(afterDrop(ok, "", 2 + STABLE_MS).fails).toBe(1); // it held: one drop, 5 s
  });
  it("a path that forms and drops backs off: each short connection adds a failure (the re-form loop, 2026-12-28)", () => {
    let v = freshRTC();
    let now = 1_000_000;
    const waits: number[] = [];
    for (let i = 0; i < 5; i++) {
      v = afterAttempt(v, { ok: true, why: "", ms: 150 }, now, "lan");
      now += 20_000; // up 20 s, then ICE stops answering
      v = afterDrop(v, "the direct connection (WebRTC) stopped answering", now);
      waits.push(rtcBackoff(v.fails));
      expect(rtcWhyNot(input({ rtc: v, now: now + rtcBackoff(v.fails) - 1 }))).toBe("backing off");
      now += rtcBackoff(v.fails);
    }
    expect(waits).toEqual([5000, 10000, 20000, 40000, 80000]);
  });
  it("a network change is a change of connection.type, not of its estimates", () => {
    expect(connectionChanged(undefined, undefined)).toBe(false); // desktop Chrome: no type, rtt and downlink only
    expect(connectionChanged("wifi", "wifi")).toBe(false);
    expect(connectionChanged("wifi", "cellular")).toBe(true);
    expect(connectionChanged(undefined, "wifi")).toBe(true);
  });
  it("a drop under a live session falls back and tries again soon, and a network change at once", () => {
    const ok = afterAttempt(freshRTC(), { ok: true, why: "", ms: 100 }, 1, "vpn");
    const dropped = afterDrop(ok, "the direct connection (WebRTC) stopped answering", 10_000);
    expect(dropped).toMatchObject({ state: "failed", fails: 1, kind: "vpn" });
    expect(rtcWhyNot(input({ rtc: dropped, now: 10_000 + 5000 }))).toBeNull();
    expect(rtcWhyNot(input({ rtc: afterNetworkChange(dropped), now: 10_001 }))).toBeNull();
  });
});

describe("what the app shows", () => {
  it("why WebRTC is not up", () => {
    const base = { path: "relay" as const, preferRelay: false, offered: true, supported: true, rtc: freshRTC() };
    expect(idleRTC({ ...base, preferRelay: true }).state).toBe("off");
    expect(idleRTC({ ...base, supported: false }).state).toBe("unsupported");
    expect(idleRTC({ ...base, offered: false })).toMatchObject({ state: "none", why: expect.stringMatching(/webrtc=false/) });
    expect(idleRTC({ ...base, path: "direct" }).state).toBe("standby");
    expect(idleRTC({ ...base, rtc: { ...freshRTC(), state: "failed", why: "ICE failed: no pair" } })).toEqual({ state: "failed", why: "ICE failed: no pair" });
    expect(idleRTC(base).state).toBe("untried");
  });
  it("labels: local on loopback, direct on WebRTC, relayed", () => {
    expect(pathLabel("direct")).toBe("local");
    expect(pathLabel("webrtc")).toBe("direct");
    expect(pathLabel("relay")).toBe("relayed");
  });
  it("the network of the connected pair: the host's word first, then the candidate", () => {
    const nets = { "192.168.1.76": "lan", "10.100.0.4": "vpn" };
    expect(netKind({ type: "host", address: "10.100.0.4" }, nets)).toBe("vpn");
    expect(netKind({ type: "host", address: "192.168.1.76" }, nets)).toBe("lan");
    expect(netKind({ type: "srflx", address: "203.0.113.5" }, nets)).toBe("internet");
    expect(netKind({ type: "host", address: "203.0.113.5" })).toBe("internet");
    expect(netKind({ type: "host", address: "10.1.2.3" })).toBe("lan");
    expect(netKind({ type: "host", address: "100.88.1.2" })).toBe("vpn");
    expect(netKind({ type: "host", address: "127.0.0.1" })).toBe("loopback");
    expect(kindOfAddress("fe80::1")).toBe("lan");
    expect(kindOfAddress("2001:db8::1")).toBe("internet");
    expect(kindOfAddress("")).toBe("");
  });
});
