// openRTC and RTCSocket against a stand-in RTCPeerConnection (node has
// none): why an attempt fails, the network a connection runs over, the
// send queue under a full buffer, and giving up on a silent path. The real
// thing runs in the end to end (headless Chrome against a pion host).

import { afterEach, describe, expect, it, vi } from "vitest";
import { candidates, DISCONNECTED_MS, openRTC, RTCFailure, RTCSocket } from "./rtc";

const SDP = "v=0\r\na=candidate:1 1 udp 2122260223 abc.local 50000 typ host\r\n";
const ANSWER = "v=0\r\na=candidate:1 1 udp 2122260223 192.168.1.76 40000 typ host\r\n";

class FakeDC extends EventTarget {
  readyState: RTCDataChannelState = "connecting";
  binaryType = "blob";
  bufferedAmount = 0;
  bufferedAmountLowThreshold = 0;
  sent: Uint8Array[] = [];
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onbufferedamountlow: (() => void) | null = null;
  send(b: Uint8Array) {
    if (this.readyState !== "open") throw new Error("not open");
    this.sent.push(b);
  }
  close() {
    if (this.readyState === "closed") return;
    this.readyState = "closed";
    this.onclose?.();
  }
  open() {
    this.readyState = "open";
    this.dispatchEvent(new Event("open"));
  }
}

let last: FakePC | null = null;
class FakePC extends EventTarget {
  static localSDP = SDP;
  static onRemote: (pc: FakePC) => void = (pc) => queueMicrotask(() => pc.dc!.open());
  iceGatheringState: RTCIceGatheringState = "new";
  connectionState: RTCPeerConnectionState = "new";
  iceConnectionState: RTCIceConnectionState = "new";
  localDescription: { sdp: string } | null = null;
  dc: FakeDC | null = null;
  closed = false;
  constructor(readonly config: RTCConfiguration) {
    super();
    last = this;
  }
  createDataChannel() {
    this.dc = new FakeDC();
    return this.dc;
  }
  async createOffer() {
    return { type: "offer", sdp: FakePC.localSDP };
  }
  async setLocalDescription(d: { sdp: string }) {
    this.localDescription = d;
    queueMicrotask(() => {
      this.iceGatheringState = "complete";
      this.dispatchEvent(new Event("icegatheringstatechange"));
    });
  }
  async setRemoteDescription() {
    FakePC.onRemote(this);
  }
  async getStats() {
    return new Map<string, any>([
      ["T", { type: "transport", selectedCandidatePairId: "P" }],
      ["P", { type: "candidate-pair", remoteCandidateId: "R" }],
      ["R", { type: "remote-candidate", candidateType: "host", address: "10.100.0.4" }],
    ]);
  }
  close() {
    this.closed = true;
    this.connectionState = "closed";
  }
  setState(c: RTCPeerConnectionState, ice: RTCIceConnectionState) {
    this.connectionState = c;
    this.iceConnectionState = ice;
    this.dispatchEvent(new Event("iceconnectionstatechange"));
    this.dispatchEvent(new Event("connectionstatechange"));
  }
}

const PC = FakePC as unknown as typeof RTCPeerConnection;
const answer = async () => ({ v: 1, sdp: ANSWER, nets: { "10.100.0.4": "vpn" } });

afterEach(() => {
  FakePC.localSDP = SDP;
  FakePC.onRemote = (pc) => queueMicrotask(() => pc.dc!.open());
  vi.useRealTimers();
});

const why = async (p: Promise<unknown>) => {
  try {
    await p;
  } catch (e) {
    expect(e).toBeInstanceOf(RTCFailure);
    return (e as RTCFailure).cause;
  }
  return "opened";
};

describe("openRTC", () => {
  it("opens, with the STUN servers given and the pair's network from the host's word", async () => {
    let offered = "";
    const s = await openRTC({ stun: ["stun:app.example.org:3478", "https://not-stun"], RTCPeerConnection: PC, signal: async (o) => ((offered = o.sdp), answer()) });
    expect(offered).toBe(SDP);
    expect(last!.config.iceServers).toEqual([{ urls: "stun:app.example.org:3478" }]);
    expect(s.readyState).toBe(1);
    expect(s.kind).toBe("vpn");
  });
  it("says why it failed", async () => {
    expect(await why(openRTC({ stun: [], signal: answer, RTCPeerConnection: undefined }))).toBe(typeof RTCPeerConnection === "function" ? "opened" : "unsupported");
    FakePC.localSDP = "v=0\r\n";
    expect(await why(openRTC({ stun: [], signal: answer, RTCPeerConnection: PC }))).toBe("no_candidates");
    expect(last!.closed).toBe(true);
    FakePC.localSDP = SDP;
    expect(await why(openRTC({ stun: [], signal: async () => ({ v: 1, sdp: "v=0\r\n" }), RTCPeerConnection: PC }))).toBe("no_candidates");
    expect(await why(openRTC({ stun: [], signal: async () => Promise.reject(new Error("the direct path over WebRTC is off on this host")), RTCPeerConnection: PC }))).toBe("refused");
    FakePC.onRemote = (pc) => queueMicrotask(() => pc.setState("failed", "failed"));
    expect(await why(openRTC({ stun: [], signal: answer, RTCPeerConnection: PC }))).toBe("ice_failed");
    FakePC.onRemote = () => {};
    expect(await why(openRTC({ stun: [], signal: answer, RTCPeerConnection: PC, connectMs: 20 }))).toBe("timeout");
    expect(last!.closed).toBe(true);
  });
  it("counts candidates", () => {
    expect(candidates(SDP + ANSWER)).toBe(2);
    expect(candidates("v=0")).toBe(0);
  });
});

describe("RTCSocket", () => {
  const open = () => {
    const pc = new FakePC({});
    const dc = pc.createDataChannel();
    dc.open();
    return { pc, dc, s: new RTCSocket(pc as unknown as RTCPeerConnection, dc as unknown as RTCDataChannel) };
  };
  it("queues while the channel's buffer is full, in order, and drains when it empties", () => {
    const { dc, s } = open();
    s.send(new Uint8Array([1]));
    dc.bufferedAmount = 5 << 20;
    s.send(new Uint8Array([2]));
    s.send(new Uint8Array([3]));
    expect(dc.sent.map((b) => b[0])).toEqual([1]);
    dc.bufferedAmount = 0;
    dc.onbufferedamountlow!();
    expect(dc.sent.map((b) => b[0])).toEqual([1, 2, 3]);
  });
  it("a text message is a protocol error; binary goes through", () => {
    const { dc, s } = open();
    const got: unknown[] = [];
    let closed: { code: number } | null = null;
    s.onmessage = (ev) => got.push(ev.data);
    s.onclose = (ev) => (closed = ev);
    dc.onmessage!(new MessageEvent("message", { data: new ArrayBuffer(3) }));
    expect(got.length).toBe(1);
    dc.onmessage!(new MessageEvent("message", { data: "text" }));
    expect(closed).toMatchObject({ code: 1006 });
    expect(s.readyState).toBe(3);
  });
  it("gives a silent path up after 3 s of ICE disconnected, not at once; a recovery keeps it", () => {
    vi.useFakeTimers();
    const { pc, s } = open();
    let reason = "";
    s.onclose = (ev) => (reason = ev.reason ?? "");
    pc.setState("connected", "disconnected");
    vi.advanceTimersByTime(2000);
    pc.setState("connected", "connected"); // it came back
    vi.advanceTimersByTime(5000);
    expect(reason).toBe("");
    pc.setState("connected", "disconnected");
    vi.advanceTimersByTime(3000);
    expect(reason).toMatch(/stopped answering/);
    expect(pc.closed).toBe(true);
  });
  it("keeps a channel that still delivers while ICE says disconnected: a busy host is slow, not lost", () => {
    vi.useFakeTimers();
    const { pc, dc, s } = open();
    let reason = "";
    let got = 0;
    s.onclose = (ev) => (reason = ev.reason ?? "");
    s.onmessage = () => got++;
    pc.setState("connected", "disconnected");
    for (let i = 0; i < 5; i++) {
      vi.advanceTimersByTime(2000); // a message every 2 s: inside DISCONNECTED_MS each time
      dc.onmessage!(new MessageEvent("message", { data: new ArrayBuffer(8) }));
    }
    expect(got).toBe(5);
    expect(reason).toBe("");
    vi.advanceTimersByTime(DISCONNECTED_MS); // then silence: gone
    expect(reason).toMatch(/stopped answering/);
  });
});
