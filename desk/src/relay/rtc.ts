// The direct path over WebRTC, the browser's side (docs/relay.md "As built
// (direct: WebRTC)"): an RTCPeerConnection with one data channel (ordered,
// reliable) to the host, its offer and answer carried inside the host's
// tunnel (the host's /_sys/rtc), so the relay never sees an address. ICE
// tries every candidate both sides have (LAN, VPN, public addresses, and
// the server-reflexive one when a STUN server is configured); there is no
// TURN, so a pair that cannot connect stays on the relay. The channel is a
// MsgSocket: the tunnel runs its own Noise_IK handshake on it, exactly as
// on a WebSocket, and DTLS is only the carrier.

import type { MsgSocket } from "./tunnel";
import { netKind, type NetKind } from "./pathplan";

/** The data channel's label: the tunnel's version on it (rtcpath.Label). */
export const RTC_LABEL = "dun-tunnel-v1";

export interface RTCOffer {
  v: number;
  sdp: string;
}
export interface RTCAnswer {
  v: number;
  sdp: string;
  /** The host's addresses, each with its network's kind (lan, vpn, loopback, internet). */
  nets?: Record<string, string>;
}

/** Why a WebRTC attempt failed, as the app says it. */
export type RTCCause = "unsupported" | "no_candidates" | "ice_failed" | "refused" | "timeout" | "closed";

export class RTCFailure extends Error {
  constructor(
    readonly cause: RTCCause,
    message: string,
  ) {
    super(message);
  }
}

export interface RTCOptions {
  /** STUN servers (stun:host:port); none: host candidates only. */
  stun: string[];
  /** Carries the offer to the host inside its tunnel and returns its answer. */
  signal: (o: RTCOffer) => Promise<RTCAnswer>;
  /** How long to gather candidates before the offer goes (default 2 s). */
  gatherMs?: number;
  /** How long ICE, DTLS and SCTP may take once the answer is in (default 10 s). */
  connectMs?: number;
  /** The constructor (tests); the browser's by default. */
  RTCPeerConnection?: typeof RTCPeerConnection;
}

/** The number of candidates an SDP carries. */
export function candidates(sdp: string): number {
  return (sdp.match(/^a=candidate:/gm) ?? []).length;
}

/** Whether this browser has WebRTC. */
export function supported(): boolean {
  return typeof RTCPeerConnection === "function";
}

/** Bytes the channel may buffer before the socket queues instead (Chrome closes a channel whose buffer overflows). */
const HIGH_WATER = 4 << 20;
/**
 * How long ICE may stay "disconnected", with no message received on the
 * channel meanwhile, before the channel counts as gone and the tunnel
 * falls back. A channel still delivering is kept, whatever ICE says (a
 * busy page or host is slow, not lost: docs/relay.md "What counts as lost").
 */
export const DISCONNECTED_MS = 3000;

/** A data channel as the tunnel's socket. */
export class RTCSocket implements MsgSocket {
  binaryType: BinaryType = "arraybuffer";
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: ((ev: { code: number; reason?: string }) => void) | null = null;
  /** What network the connected pair runs over. */
  kind: NetKind = "";
  /** Why it ended ("" while it has not). */
  ended = "";
  private queue: Uint8Array[] = [];
  private done = false;
  private lostTimer: ReturnType<typeof setTimeout> | undefined;
  private heardAt = 0; // when the last message arrived (Date.now)

  constructor(
    readonly pc: RTCPeerConnection,
    readonly dc: RTCDataChannel,
  ) {
    dc.binaryType = "arraybuffer";
    dc.bufferedAmountLowThreshold = HIGH_WATER / 4;
    dc.onmessage = (ev) => {
      if (typeof ev.data === "string") return this.end("a text message on the tunnel");
      this.heardAt = Date.now();
      this.onmessage?.(ev);
    };
    dc.onbufferedamountlow = () => this.drain();
    dc.onclose = () => this.end("the direct connection (WebRTC) closed");
    dc.onerror = () => this.end("the direct connection (WebRTC) failed");
    pc.addEventListener("connectionstatechange", () => {
      const s = pc.connectionState;
      if (s === "failed" || s === "closed") this.end("the direct connection (WebRTC) failed");
    });
    pc.addEventListener("iceconnectionstatechange", () => {
      const s = pc.iceConnectionState;
      clearTimeout(this.lostTimer);
      if (s === "failed" || s === "closed") this.end("the direct connection (WebRTC) stopped answering");
      // A moment without answers may pass (a busy radio); longer, and the
      // tunnel falls back to the relay rather than wait for ICE's own verdict.
      else if (s === "disconnected") this.watchSilence(Date.now());
    });
  }

  /** ICE says disconnected since since: the channel is gone once nothing has arrived for DISCONNECTED_MS. */
  private watchSilence(since: number) {
    const quiet = Date.now() - Math.max(since, this.heardAt);
    if (quiet < DISCONNECTED_MS) {
      this.lostTimer = setTimeout(() => this.pc.iceConnectionState === "disconnected" && this.watchSilence(since), DISCONNECTED_MS - quiet);
      return;
    }
    this.end("the direct connection (WebRTC) stopped answering");
  }

  get readyState(): number {
    return this.done ? 3 : this.dc.readyState === "open" ? 1 : this.dc.readyState === "connecting" ? 0 : 3;
  }

  send(data: ArrayBufferLike | ArrayBufferView) {
    if (this.done) return;
    const b = ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : new Uint8Array(data as ArrayBuffer);
    if (this.queue.length || this.dc.bufferedAmount > HIGH_WATER) {
      this.queue.push(b);
      return;
    }
    try {
      this.dc.send(b as Uint8Array<ArrayBuffer>);
    } catch (e) {
      this.end("the direct connection (WebRTC) refused a message: " + String(e));
    }
  }

  private drain() {
    while (this.queue.length && !this.done && this.dc.bufferedAmount <= HIGH_WATER) {
      try {
        this.dc.send(this.queue.shift()! as Uint8Array<ArrayBuffer>);
      } catch (e) {
        return this.end("the direct connection (WebRTC) refused a message: " + String(e));
      }
    }
  }

  close() {
    this.end("closed", 1000);
  }

  private end(reason: string, code = 1006) {
    if (this.done) return;
    this.done = true;
    this.ended = reason;
    clearTimeout(this.lostTimer);
    this.queue = [];
    try {
      this.dc.close();
    } catch {
      /* closed */
    }
    try {
      this.pc.close();
    } catch {
      /* closed */
    }
    this.onclose?.({ code, reason });
  }
}

function waitGathered(pc: RTCPeerConnection, ms: number): Promise<void> {
  if (pc.iceGatheringState === "complete") return Promise.resolve();
  return new Promise((resolve) => {
    const t = setTimeout(done, ms);
    function done() {
      clearTimeout(t);
      pc.removeEventListener("icegatheringstatechange", check);
      resolve();
    }
    function check() {
      if (pc.iceGatheringState === "complete") done();
    }
    pc.addEventListener("icegatheringstatechange", check);
  });
}

/** What network the connected pair runs over, from the browser's stats and the host's word on its addresses. */
export async function pairKind(pc: RTCPeerConnection, nets: Record<string, string> = {}): Promise<NetKind> {
  try {
    const stats = await pc.getStats();
    let pairId = "";
    stats.forEach((r: any) => {
      if (r.type === "transport" && r.selectedCandidatePairId) pairId = r.selectedCandidatePairId;
    });
    if (!pairId)
      stats.forEach((r: any) => {
        if (r.type === "candidate-pair" && r.nominated && r.state === "succeeded") pairId = r.id;
      });
    const pair: any = pairId ? stats.get(pairId) : null;
    const remote: any = pair ? stats.get(pair.remoteCandidateId) : null;
    if (!remote) return "";
    return netKind({ type: remote.candidateType ?? "", address: remote.address ?? remote.ip ?? "" }, nets);
  } catch {
    return "";
  }
}

/**
 * Opens a data channel to the host: the offer (with this browser's
 * candidates) goes through signal, the answer comes back with the host's.
 * Resolves with the open channel; rejects with an RTCFailure saying why.
 */
export async function openRTC(o: RTCOptions): Promise<RTCSocket> {
  const PC = o.RTCPeerConnection ?? (typeof RTCPeerConnection === "function" ? RTCPeerConnection : null);
  if (!PC) throw new RTCFailure("unsupported", "this browser has no WebRTC");
  const pc = new PC({ iceServers: o.stun.filter((u) => /^stuns?:/.test(u)).map((u) => ({ urls: u })) });
  const dc = pc.createDataChannel(RTC_LABEL, { ordered: true });
  const sock = new RTCSocket(pc, dc);
  const fail = (cause: RTCCause, why: string): never => {
    sock.onclose = null;
    sock.close();
    throw new RTCFailure(cause, why);
  };
  try {
    await pc.setLocalDescription(await pc.createOffer());
    await waitGathered(pc, o.gatherMs ?? 2000);
    const sdp = pc.localDescription?.sdp ?? "";
    if (!candidates(sdp)) fail("no_candidates", "no candidates: this browser offered no address");
    let ans: RTCAnswer;
    try {
      ans = await o.signal({ v: 1, sdp });
    } catch (e) {
      return fail("refused", "the host did not answer the offer: " + (e instanceof Error ? e.message : String(e)));
    }
    if (ans.v !== 1 || typeof ans.sdp !== "string") fail("refused", "the host answered another WebRTC version");
    if (!candidates(ans.sdp)) fail("no_candidates", "no candidates: the host offered no address");
    await pc.setRemoteDescription({ type: "answer", sdp: ans.sdp });
    const iceFailed = () => new RTCFailure("ice_failed", pc.iceConnectionState === "failed" || pc.connectionState === "failed" ? "ICE failed: no pair of addresses answered (no network in common, or a firewall)" : sock.ended || "the direct connection (WebRTC) closed");
    await new Promise<void>((resolve, reject) => {
      if (sock.ended) return reject(iceFailed());
      if (dc.readyState === "open") return resolve();
      const t = setTimeout(() => reject(new RTCFailure("timeout", "ICE failed: no pair of addresses answered in time (no network in common, or a firewall)")), o.connectMs ?? 10000);
      dc.addEventListener("open", () => (clearTimeout(t), resolve()));
      sock.onclose = () => (clearTimeout(t), reject(iceFailed()));
    });
    sock.onclose = null;
    sock.kind = await pairKind(pc, ans.nets);
    return sock;
  } catch (e) {
    if (e instanceof RTCFailure) {
      sock.onclose = null;
      sock.close();
      throw e;
    }
    return fail("ice_failed", "WebRTC: " + (e instanceof Error ? e.message : String(e)));
  }
}
